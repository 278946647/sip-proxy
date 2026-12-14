from __future__ import annotations

import datetime as dt
import json
from typing import Any

from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .client_health import device_resource_alert_items
from .models import ClientDevice, DeviceEgress, Line, Node, SocksProfile
from .node_health_settings import load_health_thresholds
from .node_online import node_is_online
from .node_traffic import (
    TRAFFIC_QUOTA_CRITICAL_PERCENT,
    TRAFFIC_QUOTA_WARN_PERCENT,
    build_node_traffic_overview,
)
from .settings import settings
from .socks_parse import format_socks_address
from .timeutil import ensure_utc, seconds_ago, utc_now
from .tunnel_health import evaluate_tunnel

# 出口漂移需持续该时长才告警，过滤切换 awg/vless 时的短暂抖动。
EGRESS_DRIFT_ALERT_SECONDS = 120


def egress_drift_alert_minutes(
    drift_since: dt.datetime | None,
    *,
    now: dt.datetime | None = None,
) -> int | None:
    """返回已持续分钟数；未达到告警阈值（或尚未开始漂移）返回 None。"""
    if drift_since is None:
        return None
    elapsed = seconds_ago(drift_since, now=now)
    if elapsed is None or elapsed < EGRESS_DRIFT_ALERT_SECONDS:
        return None
    return int(elapsed // 60)


def _alert_id(
    alert_type: str,
    node_id: int | None = None,
    line_id: int | None = None,
    device_id: int | None = None,
) -> int:
    key = f"{alert_type}:{node_id}:{line_id}:{device_id}"
    return abs(hash(key)) % 2_000_000_000


def _resource_alert_items(
    node: Node,
    system: dict[str, Any],
    thresholds: dict[str, Any],
    now: dt.datetime,
) -> list[dict[str, Any]]:
    """当前 CPU/内存/磁盘/inode 超过阈值的实时告警（用于告警中心展示）。"""

    def num(value: Any) -> float | None:
        try:
            return None if value is None else float(value)
        except (TypeError, ValueError):
            return None

    disk_pct: float | None = None
    inode_pct: float | None = None
    disk_label: str | None = None
    for key, default_path in (("disk_root", "/"), ("disk_var", "/var")):
        disk = system.get(key)
        if not isinstance(disk, dict):
            continue
        pct = num(disk.get("percent"))
        if pct is not None and (disk_pct is None or pct > disk_pct):
            disk_pct = pct
            disk_label = str(disk.get("path") or default_path)
        inode = num(disk.get("inode_percent"))
        if inode is not None and (inode_pct is None or inode > inode_pct):
            inode_pct = inode

    checks = [
        (
            "cpu",
            "CPU",
            num(system.get("cpu_percent")),
            int(thresholds["cpu_warn_percent"]),
            int(thresholds["cpu_critical_percent"]),
            "",
        ),
        (
            "mem",
            "内存",
            num(system.get("mem_percent")),
            int(thresholds["mem_warn_percent"]),
            int(thresholds["mem_critical_percent"]),
            "",
        ),
        (
            "disk",
            "磁盘",
            disk_pct,
            int(thresholds["disk_warn_percent"]),
            int(thresholds["disk_critical_percent"]),
            f"（{disk_label}）" if disk_label else "",
        ),
        (
            "inode",
            "inode",
            inode_pct,
            int(thresholds["inode_warn_percent"]),
            int(thresholds["inode_critical_percent"]),
            "",
        ),
    ]

    items: list[dict[str, Any]] = []
    for key, label, value, warn, critical, suffix in checks:
        if value is None:
            continue
        if value >= critical:
            level, threshold = "critical", critical
        elif value >= warn:
            level, threshold = "warn", warn
        else:
            continue
        alert_type = f"node_{key}_{level}"
        items.append(
            {
                "id": _alert_id(alert_type, node.id),
                "node_id": node.id,
                "line_id": None,
                "level": level,
                "type": alert_type,
                "message": (
                    f"Node {node.name}(#{node.id}) {label}使用率 {value:.1f}%{suffix} "
                    f"超过阈值 {threshold}%"
                ),
                "created_at": now,
            }
        )
    return items


def _egress_runtime(row: DeviceEgress) -> dict[str, Any]:
    """心跳写入的出口运行态快照；缺失或损坏时为空。"""
    if not row.runtime_json:
        return {}
    try:
        raw = json.loads(row.runtime_json)
    except json.JSONDecodeError:
        return {}
    return raw if isinstance(raw, dict) else {}


def _egress_alert_items(
    device: ClientDevice,
    rows: list[DeviceEgress],
    lines: dict[int, Line],
    now: dt.datetime,
) -> list[dict[str, Any]]:
    """分流出口故障：隧道不通 / orphan（平台已解绑但本地策略仍引用）。"""
    items: list[dict[str, Any]] = []
    for row in rows:
        line = lines.get(row.line_id)
        if line is None or not line.is_enabled:
            continue
        runtime = _egress_runtime(row)
        status = str(runtime.get("status") or "").strip()
        runtime_ago = seconds_ago(row.runtime_at)
        if runtime_ago is None or runtime_ago > settings.client_offline_threshold_seconds:
            # 从未上报或上报已过期（老固件 / 盒子已停报）：不推断出口故障。
            continue
        if row.orphan or status in ("orphan", "conflict"):
            items.append(
                {
                    "id": _alert_id("egress_orphan", line.node_id, line.id, device.id),
                    "node_id": line.node_id,
                    "line_id": line.id,
                    "device_id": device.id,
                    "level": "warn",
                    "type": "egress_orphan",
                    "message": (
                        f"设备 {device.name}(#{device.id}) 分流出口 线路 "
                        f"{line.name}(#{line.id}) 平台已解绑，但盒子策略仍引用（orphan）；"
                        "请到盒子删除相关策略后执行强制清理"
                    ),
                    "created_at": now,
                }
            )
        elif row.is_enabled and status in ("down", "invalid"):
            detail = str(runtime.get("message") or "").strip() or "无握手"
            items.append(
                {
                    "id": _alert_id("egress_down", line.node_id, line.id, device.id),
                    "node_id": line.node_id,
                    "line_id": line.id,
                    "device_id": device.id,
                    "level": "warn",
                    "type": "egress_down",
                    "message": (
                        f"设备 {device.name}(#{device.id}) 分流出口 线路 "
                        f"{line.name}(#{line.id}) 隧道不可用：{detail}"
                    ),
                    "created_at": now,
                }
            )
    return items


async def compute_active_alerts(session: AsyncSession) -> list[dict[str, Any]]:
    """Return alerts for faults that exist right now (not historical log)."""
    now = utc_now()
    out: list[dict[str, Any]] = []
    health_thresholds = await load_health_thresholds(session)

    nodes = (await session.execute(select(Node).order_by(Node.id))).scalars().all()
    for node in nodes:
        if not node.is_active:
            continue
        if not node_is_online(node):
            seen = ensure_utc(node.last_seen_at)
            last = seen.isoformat() if seen else "never"
            out.append(
                {
                    "id": _alert_id("node_offline", node.id),
                    "node_id": node.id,
                    "line_id": None,
                    "level": "critical",
                    "type": "node_offline",
                    "message": f"Node {node.name}(#{node.id}) offline — last heartbeat {last}",
                    "created_at": now,
                }
            )

        metrics: dict[str, Any] = {}
        if node.last_metrics_json:
            try:
                raw = json.loads(node.last_metrics_json)
                if isinstance(raw, dict):
                    metrics = raw
            except json.JSONDecodeError:
                metrics = {}

        if metrics.get("control_plane_reachable") is False:
            out.append(
                {
                    "id": _alert_id("control_plane_unreachable", node.id),
                    "node_id": node.id,
                    "line_id": None,
                    "level": "warn",
                    "type": "control_plane_unreachable",
                    "message": f"Node {node.name} reports control plane unreachable from agent",
                    "created_at": now,
                }
            )

        for svc, info in (metrics.get("services") or {}).items():
            if svc == "nftables" or not isinstance(info, dict):
                continue
            if info.get("active", True):
                continue
            status = info.get("status") or info.get("message") or "not running"
            out.append(
                {
                    "id": _alert_id(f"service_down_{svc}", node.id),
                    "node_id": node.id,
                    "line_id": None,
                    "level": "critical",
                    "type": f"service_down_{svc}",
                    "message": f"Node {node.name}: service {svc} {status}",
                    "created_at": now,
                }
            )

        system = metrics.get("system")
        if isinstance(system, dict) and health_thresholds.get("enabled", True):
            out.extend(_resource_alert_items(node, system, health_thresholds, now))

        traffic = await build_node_traffic_overview(session, node)
        quota_gb = traffic.get("monthly_quota_gb")
        pct = traffic.get("quota_used_percent")
        if quota_gb and pct is not None:
            pct_int = int(pct)
            if pct_int >= TRAFFIC_QUOTA_CRITICAL_PERCENT:
                out.append(
                    {
                        "id": _alert_id("traffic_quota_critical_95", node.id),
                        "node_id": node.id,
                        "line_id": None,
                        "level": "critical",
                        "type": "traffic_quota_critical_95",
                        "message": (
                            f"Node {node.name}(#{node.id}) monthly traffic quota at {pct_int}% "
                            f"({quota_gb} GB limit)"
                        ),
                        "created_at": now,
                    }
                )
            elif pct_int >= TRAFFIC_QUOTA_WARN_PERCENT:
                out.append(
                    {
                        "id": _alert_id("traffic_quota_warn_85", node.id),
                        "node_id": node.id,
                        "line_id": None,
                        "level": "warn",
                        "type": "traffic_quota_warn_85",
                        "message": (
                            f"Node {node.name}(#{node.id}) monthly traffic quota at {pct_int}% "
                            f"({quota_gb} GB limit)"
                        ),
                        "created_at": now,
                    }
                )

    devices = (
        await session.execute(
            select(ClientDevice)
            .where(ClientDevice.is_active.is_(True))
            .options(selectinload(ClientDevice.line).selectinload(Line.node))
        )
    ).scalars().all()
    egress_rows = (
        await session.execute(
            select(DeviceEgress).where(
                DeviceEgress.device_id.in_([d.id for d in devices])
            )
        )
    ).scalars().all()
    egress_by_device: dict[int, list[DeviceEgress]] = {}
    for row in egress_rows:
        egress_by_device.setdefault(row.device_id, []).append(row)
    egress_line_ids = {row.line_id for row in egress_rows}
    egress_lines: dict[int, Line] = {}
    if egress_line_ids:
        egress_lines = {
            ln.id: ln
            for ln in (
                await session.execute(select(Line).where(Line.id.in_(egress_line_ids)))
            ).scalars().all()
        }
    for device in devices:
        line = device.line
        seen_ago = seconds_ago(device.last_seen_at)
        online = (
            seen_ago is not None
            and seen_ago <= settings.client_offline_threshold_seconds
        )
        device_metrics: dict[str, Any] = {}
        if device.last_metrics_json:
            try:
                raw_metrics = json.loads(device.last_metrics_json)
                if isinstance(raw_metrics, dict):
                    device_metrics = raw_metrics
            except json.JSONDecodeError:
                device_metrics = {}

        # 资源阈值只对在线设备判定：离线后 metrics 会长期停在最后一帧，避免持续误报
        if online:
            out.extend(
                device_resource_alert_items(device, device_metrics, health_thresholds, now)
            )

        # 客户端离线 / 隧道不通：仅对「已绑线且线路启用」的设备判定，
        # 未绑线或被主动关停的设备不产生业务级告警。
        if device.line_id is not None and line is not None and line.is_enabled:
            if not online:
                seen = ensure_utc(device.last_seen_at)
                last = seen.isoformat() if seen else "never"
                out.append(
                    {
                        "id": _alert_id("client_offline", device_id=device.id),
                        "node_id": line.node_id,
                        "line_id": line.id,
                        "device_id": device.id,
                        "level": "critical",
                        "type": "client_offline",
                        "message": f"设备 {device.name}(#{device.id}) 离线 — 最后心跳 {last}",
                        "created_at": now,
                    }
                )
            elif line.node is not None and node_is_online(line.node):
                tunnel = evaluate_tunnel(line, line.node, device)
                if tunnel.status in ("critical", "degraded"):
                    alert_type = (
                        "tunnel_down" if tunnel.status == "critical" else "tunnel_degraded"
                    )
                    out.append(
                        {
                            "id": _alert_id(
                                alert_type, line.node_id, line.id, device.id
                            ),
                            "node_id": line.node_id,
                            "line_id": line.id,
                            "device_id": device.id,
                            "level": "critical" if tunnel.status == "critical" else "warn",
                            "type": alert_type,
                            "message": (
                                f"设备 {device.name}(#{device.id}) 到节点 "
                                f"{line.node.name} 隧道"
                                f"{'不通' if tunnel.status == 'critical' else '异常'}："
                                f"{tunnel.detail}"
                            ),
                            "created_at": now,
                        }
                    )

            if online and egress_by_device.get(device.id):
                out.extend(
                    _egress_alert_items(
                        device,
                        egress_by_device[device.id],
                        egress_lines,
                        now,
                    )
                )

        if device.egress_drift_since is None:
            continue
        if not online:
            # 离线设备不产生漂移告警（离线已有独立状态）
            continue
        if line is None or not line.is_enabled or line.transport != "awg":
            # 仅 AWG 出口线路存在期望/实际出口的概念
            continue
        drift_minutes = egress_drift_alert_minutes(device.egress_drift_since, now=now)
        if drift_minutes is None:
            continue
        egress = (
            device_metrics.get("egress")
            if isinstance(device_metrics.get("egress"), dict)
            else {}
        )
        desired = str(egress.get("desired_iface") or egress.get("desired") or "-")
        actual = str(egress.get("actual_iface") or egress.get("actual") or "")
        detail = (
            f"期望 {desired} / 实际 {actual}"
            if actual
            else f"期望 {desired} / 未取到策略路由默认路由"
        )
        out.append(
            {
                "id": _alert_id("client_egress_drift", device_id=device.id),
                "node_id": line.node_id,
                "line_id": line.id,
                "device_id": device.id,
                "level": "warn",
                "type": "client_egress_drift",
                "message": (
                    f"设备 {device.name}(#{device.id}) 出口漂移 "
                    f"{drift_minutes} 分钟：{detail}"
                ),
                "created_at": now,
            }
        )

    socks_rows = (await session.execute(select(SocksProfile).order_by(SocksProfile.id))).scalars().all()
    for sp in socks_rows:
        if sp.is_healthy:
            continue
        addr = format_socks_address(sp.host, sp.port, sp.username, sp.password)
        out.append(
            {
                "id": _alert_id(f"socks_down_{sp.id}"),
                "node_id": None,
                "line_id": None,
                "level": "warn",
                "type": f"socks_down_{sp.id}",
                "message": f"SOCKS {sp.name} ({addr}) unhealthy or unreachable",
                "created_at": now,
            }
        )

    out.sort(key=lambda a: (0 if str(a["type"]).startswith("socks_down_") else 1, a["type"]))
    return out
