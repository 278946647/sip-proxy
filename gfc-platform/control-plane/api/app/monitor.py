from __future__ import annotations

import asyncio
import json
import logging

from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .alert_handling import prune_resolved
from .alerts import notify_alert
from .db import async_session_factory
from .models import ClientDevice, DeviceEgress, Line, Node, SocksProfile
from .node_health import emit_alert
from .node_online import node_is_online
from .settings import settings
from .socks_probe import probe_socks, socks_profile_fields
from .timeutil import ensure_utc, seconds_ago, utc_now
from .tunnel_health import evaluate_tunnel

logger = logging.getLogger(__name__)

# 隧道故障需连续确认的采集轮次（monitor 默认 60s/轮，约 3 分钟）才告警，过滤抖动。
CLIENT_TUNNEL_CONFIRM_TICKS = 3


def _client_online(device: ClientDevice) -> bool:
    ago = seconds_ago(device.last_seen_at)
    return ago is not None and ago <= settings.client_offline_threshold_seconds


async def check_nodes_offline(
    session: AsyncSession,
    online_state: dict[int, bool],
) -> None:
    nodes = (await session.execute(select(Node))).scalars().all()
    for node in nodes:
        online = node_is_online(node)
        prev = online_state.get(node.id)
        online_state[node.id] = online

        if prev is None:
            continue
        if prev and not online:
            seen = ensure_utc(node.last_seen_at)
            last = seen.isoformat() if seen else "never"
            msg = f"Node {node.name}(#{node.id}) offline — last heartbeat {last}"
            created = await emit_alert(
                session,
                node_id=node.id,
                level="critical",
                alert_type="node_offline",
                message=msg,
            )
            if created:
                notify_alert(
                    subject=f"[GFC] Node offline: {node.name}",
                    body=msg,
                    level="critical",
                    alert_type="node_offline",
                )


async def check_clients_offline(
    session: AsyncSession,
    online_state: dict[int, bool],
) -> None:
    """客户端心跳丢失告警（仅针对已绑线且线路启用的设备）。"""
    devices = (
        await session.execute(
            select(ClientDevice)
            .where(ClientDevice.is_active.is_(True))
            .where(ClientDevice.line_id.is_not(None))
            .options(selectinload(ClientDevice.line))
        )
    ).scalars().all()
    for device in devices:
        line = device.line
        if line is None or not line.is_enabled:
            online_state.pop(device.id, None)
            continue

        online = _client_online(device)
        prev = online_state.get(device.id)
        online_state[device.id] = online
        if prev is None or not prev or online:
            continue

        seen = ensure_utc(device.last_seen_at)
        last = seen.isoformat() if seen else "never"
        msg = f"设备 {device.name}(#{device.id}) 离线 — 最后心跳 {last}"
        created = await emit_alert(
            session,
            node_id=line.node_id,
            line_id=line.id,
            device_id=device.id,
            level="critical",
            alert_type="client_offline",
            message=msg,
        )
        if created:
            notify_alert(
                subject=f"[GFC] Client offline: {device.name}",
                body=msg,
                level="critical",
                alert_type="client_offline",
            )


async def check_tunnel_health(
    session: AsyncSession,
    streaks: dict[int, int],
) -> None:
    """客户端 ↔ 转发节点隧道连通告警，连续 N 轮异常才推送。"""
    devices = (
        await session.execute(
            select(ClientDevice)
            .where(ClientDevice.is_active.is_(True))
            .where(ClientDevice.line_id.is_not(None))
            .options(selectinload(ClientDevice.line).selectinload(Line.node))
        )
    ).scalars().all()
    for device in devices:
        line = device.line
        node = line.node if line is not None else None
        if (
            line is None
            or not line.is_enabled
            or node is None
            or not _client_online(device)
            or not node_is_online(node)
        ):
            streaks.pop(device.id, None)
            continue

        tunnel = evaluate_tunnel(line, node, device)
        if tunnel.status not in ("critical", "degraded"):
            streaks.pop(device.id, None)
            continue

        streak = streaks.get(device.id, 0) + 1
        streaks[device.id] = streak
        if streak < CLIENT_TUNNEL_CONFIRM_TICKS:
            continue

        alert_type = "tunnel_down" if tunnel.status == "critical" else "tunnel_degraded"
        level = "critical" if tunnel.status == "critical" else "warn"
        label = "不通" if tunnel.status == "critical" else "异常"
        msg = f"设备 {device.name}(#{device.id}) 到节点 {node.name} 隧道{label}：{tunnel.detail}"
        created = await emit_alert(
            session,
            node_id=line.node_id,
            line_id=line.id,
            device_id=device.id,
            level=level,
            alert_type=alert_type,
            message=msg,
        )
        if created:
            notify_alert(
                subject=f"[GFC] Tunnel {label}: {device.name}",
                body=msg,
                level=level,
                alert_type=alert_type,
            )


async def check_egress_health(
    session: AsyncSession,
    streaks: dict[int, int],
) -> None:
    """分流出口健康告警：隧道不通需连续确认；orphan 立即上报（ADR-0004 阶段 C）。"""
    devices = (
        await session.execute(
            select(ClientDevice)
            .where(ClientDevice.is_active.is_(True))
            .where(ClientDevice.line_id.is_not(None))
            .options(selectinload(ClientDevice.line))
        )
    ).scalars().all()
    if not devices:
        return
    by_id = {d.id: d for d in devices}
    rows = (
        await session.execute(
            select(DeviceEgress).where(DeviceEgress.device_id.in_(list(by_id)))
        )
    ).scalars().all()
    if not rows:
        return
    lines = {
        ln.id: ln
        for ln in (
            await session.execute(
                select(Line).where(Line.id.in_({row.line_id for row in rows}))
            )
        ).scalars().all()
    }
    for row in rows:
        line = lines.get(row.line_id)
        device = by_id.get(row.device_id)
        if (
            line is None
            or not line.is_enabled
            or device is None
            or not _client_online(device)
        ):
            streaks.pop(row.id, None)
            continue
        runtime: dict = {}
        if row.runtime_json:
            try:
                raw = json.loads(row.runtime_json)
                if isinstance(raw, dict):
                    runtime = raw
            except json.JSONDecodeError:
                runtime = {}
        status = str(runtime.get("status") or "").strip()
        ago = seconds_ago(row.runtime_at)
        if ago is None or ago > settings.client_offline_threshold_seconds:
            # 未上报或上报过期（老固件）：不推断出口故障。
            streaks.pop(row.id, None)
            continue

        if row.orphan or status in ("orphan", "conflict"):
            streaks.pop(row.id, None)
            alert_type, level = "egress_orphan", "warn"
            msg = (
                f"设备 {device.name}(#{device.id}) 分流出口 线路 {line.name}(#{line.id}) "
                "平台已解绑，但盒子策略仍引用（orphan）；请清理策略后执行强制清理"
            )
        elif row.is_enabled and status in ("down", "invalid"):
            streak = streaks.get(row.id, 0) + 1
            streaks[row.id] = streak
            if streak < CLIENT_TUNNEL_CONFIRM_TICKS:
                continue
            detail = str(runtime.get("message") or "").strip() or "无握手"
            alert_type, level = "egress_down", "warn"
            msg = (
                f"设备 {device.name}(#{device.id}) 分流出口 线路 {line.name}(#{line.id}) "
                f"隧道不可用：{detail}"
            )
        else:
            streaks.pop(row.id, None)
            continue

        created = await emit_alert(
            session,
            node_id=line.node_id,
            line_id=line.id,
            device_id=device.id,
            level=level,
            alert_type=alert_type,
            message=msg,
        )
        if created:
            notify_alert(
                subject=f"[GFC] Egress {alert_type}: {device.name}",
                body=msg,
                level=level,
                alert_type=alert_type,
            )


async def probe_all_socks(session: AsyncSession) -> None:
    rows = (await session.execute(select(SocksProfile))).scalars().all()
    if not rows:
        return
    # 并发探测：串行时每条不可达的代理都要等满 timeout（默认 12s），
    # 一轮能拖到分钟级，把整个监控周期顶长。
    results = await asyncio.gather(
        *(
            asyncio.to_thread(
                probe_socks,
                sp.host,
                sp.port,
                sp.username,
                sp.password,
                probe_url=settings.socks_probe_url,
                timeout_seconds=settings.socks_probe_timeout_seconds,
            )
            for sp in rows
        )
    )
    for sp, res in zip(rows, results):
        prev = sp.is_healthy
        sp.is_healthy = res.ok
        sp.last_probe_at = utc_now()
        sp.last_probe_ms = res.latency_ms
        sp.last_exit_ip = res.exit_ip
        session.add(sp)
        if prev and not res.ok:
            addr = socks_profile_fields(sp)["address"]
            msg = f"SOCKS {sp.name} ({addr}) unreachable: {res.detail}"
            await emit_alert(
                session,
                level="warn",
                alert_type=f"socks_down_{sp.id}",
                message=msg,
            )
            notify_alert(
                subject=f"[GFC] SOCKS offline: {sp.name}",
                body=msg,
                level="warn",
                alert_type=f"socks_down_{sp.id}",
            )


async def monitor_loop(stop: asyncio.Event) -> None:
    online_state: dict[int, bool] = {}
    client_online_state: dict[int, bool] = {}
    tunnel_streaks: dict[int, int] = {}
    egress_streaks: dict[int, int] = {}
    interval = max(15, settings.monitor_interval_seconds)
    logger.info("monitor loop started (interval=%ss)", interval)
    while not stop.is_set():
        try:
            async with async_session_factory() as session:
                await check_nodes_offline(session, online_state)
                await check_clients_offline(session, client_online_state)
                await check_tunnel_health(session, tunnel_streaks)
                await check_egress_health(session, egress_streaks)
                await probe_all_socks(session)
                await prune_resolved(session)
                await session.commit()
        except Exception:
            logger.exception("monitor tick failed")
        try:
            await asyncio.wait_for(stop.wait(), timeout=interval)
        except asyncio.TimeoutError:
            pass
