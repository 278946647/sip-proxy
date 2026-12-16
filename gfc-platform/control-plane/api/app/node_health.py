from __future__ import annotations

import datetime as dt
import json
from typing import Any

from sqlalchemy import delete, func, select
from sqlalchemy.ext.asyncio import AsyncSession

from .alert_handling import is_alert_muted
from .alerts import notify_alert
from .models import AlertEvent, Node, NodeHealthSample
from .node_health_settings import load_health_thresholds
from .node_traffic import (
    TRAFFIC_QUOTA_CRITICAL_PERCENT,
    TRAFFIC_QUOTA_WARN_PERCENT,
    build_node_traffic_overview,
    record_node_network_traffic,
)
from .settings import settings
from .timeutil import ensure_utc, utc_now

# 健康采样落库间隔与保留时长（趋势图用，10 分钟粒度保留 7 天）
HEALTH_SAMPLE_INTERVAL_SECONDS = 600
HEALTH_RETENTION_DAYS = 7

# 连续超阈计数：避免 CPU 瞬时毛刺触发告警
_resource_streaks: dict[tuple[int, str], int] = {}

# 出口探针降级阈值：节点出口存在间歇性抖动（实测同一节点连续两次探测一次超时一次通），
# 必须连续失败才标记 degraded，避免单次抖动误伤激活；恢复一次成功即解除。
_egress_fail_streak: dict[int, int] = {}
EGRESS_DEGRADE_AFTER = 2


def _as_float(value: Any) -> float | None:
    try:
        if value is None:
            return None
        return float(value)
    except (TypeError, ValueError):
        return None


def _as_int(value: Any) -> int | None:
    try:
        if value is None:
            return None
        return int(float(value))
    except (TypeError, ValueError):
        return None


def _disk_peaks(system: dict[str, Any]) -> tuple[float | None, float | None, str | None]:
    """取根分区与 /var 中更高的磁盘/inode 使用率，返回 (disk%, inode%, 磁盘挂载点)。"""
    best_disk: float | None = None
    best_inode: float | None = None
    disk_label: str | None = None
    for key, default_path in (("disk_root", "/"), ("disk_var", "/var")):
        disk = system.get(key)
        if not isinstance(disk, dict):
            continue
        pct = _as_float(disk.get("percent"))
        if pct is not None and (best_disk is None or pct > best_disk):
            best_disk = pct
            disk_label = str(disk.get("path") or default_path)
        inode = _as_float(disk.get("inode_percent"))
        if inode is not None and (best_inode is None or inode > best_inode):
            best_inode = inode
    return best_disk, best_inode, disk_label


def _reset_streaks(node_id: int) -> None:
    for key in [k for k in _resource_streaks if k[0] == node_id]:
        _resource_streaks.pop(key, None)


async def _record_health_sample(
    session: AsyncSession,
    node: Node,
    system: dict[str, Any],
) -> None:
    now = utc_now()
    last = (
        await session.execute(
            select(func.max(NodeHealthSample.sampled_at)).where(
                NodeHealthSample.node_id == node.id
            )
        )
    ).scalar_one_or_none()
    last_at = ensure_utc(last) if last is not None else None
    if last_at is not None and (now - last_at).total_seconds() < HEALTH_SAMPLE_INTERVAL_SECONDS:
        return

    disk_pct, inode_pct, _ = _disk_peaks(system)
    root = system.get("disk_root") if isinstance(system.get("disk_root"), dict) else {}
    session.add(
        NodeHealthSample(
            node_id=node.id,
            sampled_at=now,
            cpu_percent=_as_float(system.get("cpu_percent")),
            mem_percent=_as_float(system.get("mem_percent")),
            swap_percent=_as_float(system.get("swap_percent")),
            disk_percent=disk_pct,
            inode_percent=inode_pct,
            load1=_as_float(system.get("load1")),
            mem_used_bytes=_as_int(system.get("mem_used_bytes")),
            mem_total_bytes=_as_int(system.get("mem_total_bytes")),
            disk_used_bytes=_as_int(root.get("used_bytes")),
            disk_total_bytes=_as_int(root.get("total_bytes")),
            uptime_seconds=_as_int(system.get("uptime_seconds")),
        )
    )
    cutoff = now - dt.timedelta(days=HEALTH_RETENTION_DAYS)
    await session.execute(
        delete(NodeHealthSample).where(NodeHealthSample.sampled_at < cutoff)
    )


async def _check_resource_alerts(
    session: AsyncSession,
    node: Node,
    system: dict[str, Any],
) -> None:
    thresholds = await load_health_thresholds(session)
    if not thresholds.get("enabled", True):
        _reset_streaks(node.id)
        return

    disk_pct, inode_pct, disk_label = _disk_peaks(system)
    checks: list[tuple[str, str, float | None, int, int, str]] = [
        (
            "cpu",
            "CPU",
            _as_float(system.get("cpu_percent")),
            int(thresholds["cpu_warn_percent"]),
            int(thresholds["cpu_critical_percent"]),
            "",
        ),
        (
            "mem",
            "内存",
            _as_float(system.get("mem_percent")),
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
    sustain = int(thresholds.get("sustain_samples") or 3)

    for key, label, value, warn, critical, suffix in checks:
        if value is None:
            continue
        if value >= critical:
            level = "critical"
        elif value >= warn:
            level = "warn"
        else:
            level = None

        streak_key = (node.id, key)
        if level is None:
            _resource_streaks[streak_key] = 0
            continue
        streak = _resource_streaks.get(streak_key, 0) + 1
        _resource_streaks[streak_key] = streak
        if streak < sustain:
            continue

        threshold = critical if level == "critical" else warn
        severity = "严重" if level == "critical" else "警告"
        alert_type = f"node_{key}_{level}"
        msg = (
            f"Node {node.name}(#{node.id}) {label}使用率 {value:.1f}%{suffix}，"
            f"连续 {streak} 次心跳超过{severity}阈值 {threshold}%"
        )
        created = await emit_alert(
            session,
            node_id=node.id,
            level=level,
            alert_type=alert_type,
            message=msg,
        )
        if created:
            notify_alert(
                subject=f"[GFC] Node {level}: {node.name} {label} {value:.0f}%",
                body=msg,
                level=level,
                alert_type=alert_type,
            )


async def _check_traffic_quota_alerts(session: AsyncSession, node: Node) -> None:
    overview = await build_node_traffic_overview(session, node)
    quota_gb = overview.get("monthly_quota_gb")
    pct = overview.get("quota_used_percent")
    if not quota_gb or pct is None:
        return

    pct_int = int(pct)
    if pct_int >= TRAFFIC_QUOTA_CRITICAL_PERCENT:
        level = "critical"
        alert_type = "traffic_quota_critical_95"
        subject = f"[GFC] Traffic quota critical ({pct_int}%): {node.name}"
    elif pct_int >= TRAFFIC_QUOTA_WARN_PERCENT:
        level = "warn"
        alert_type = "traffic_quota_warn_85"
        subject = f"[GFC] Traffic quota warning ({pct_int}%): {node.name}"
    else:
        return

    msg = (
        f"Node {node.name}(#{node.id}) monthly traffic quota at {pct_int}% "
        f"({quota_gb} GB billing period limit)"
    )
    created = await emit_alert(
        session,
        node_id=node.id,
        level=level,
        alert_type=alert_type,
        message=msg,
    )
    if created:
        notify_alert(subject=subject, body=msg, level=level, alert_type=alert_type)


async def emit_alert(
    session: AsyncSession,
    *,
    node_id: int | None = None,
    line_id: int | None = None,
    device_id: int | None = None,
    level: str,
    alert_type: str,
    message: str,
) -> bool:
    """Insert alert if no duplicate of same type within dedup window. Returns True if created."""
    if await is_alert_muted(
        session,
        alert_type=alert_type,
        node_id=node_id,
        line_id=line_id,
        device_id=device_id,
    ):
        # 已确认/挂起/延后的告警：不再重复入库与发信，故障恢复后标记会自动清理。
        return False

    cutoff = utc_now() - dt.timedelta(minutes=settings.alert_dedup_minutes)
    stmt = (
        select(AlertEvent.id)
        .where(AlertEvent.type == alert_type)
        .where(AlertEvent.created_at >= cutoff)
        .limit(1)
    )
    if node_id is not None:
        stmt = stmt.where(AlertEvent.node_id == node_id)
    if line_id is not None:
        stmt = stmt.where(AlertEvent.line_id == line_id)
    if device_id is not None:
        stmt = stmt.where(AlertEvent.device_id == device_id)
    existing = (await session.execute(stmt)).scalar_one_or_none()
    if existing is not None:
        return False

    session.add(
        AlertEvent(
            node_id=node_id,
            line_id=line_id,
            device_id=device_id,
            level=level,
            type=alert_type,
            message=message[:512],
        )
    )
    return True


async def process_heartbeat_metrics(
    session: AsyncSession,
    node: Node,
    metrics: dict[str, Any] | None,
) -> None:
    if not metrics:
        return

    node.last_metrics_json = json.dumps(metrics, ensure_ascii=False)
    session.add(node)

    await record_node_network_traffic(session, node, metrics.get("network_traffic"))
    await _check_traffic_quota_alerts(session, node)

    system = metrics.get("system")
    if isinstance(system, dict):
        await _record_health_sample(session, node, system)
        await _check_resource_alerts(session, node, system)

    services = metrics.get("services") or {}
    for svc, info in services.items():
        if svc == "nftables":
            continue
        if not isinstance(info, dict):
            continue
        active = info.get("active", True)
        if active:
            continue
        status = info.get("status") or info.get("message") or "not running"
        msg = f"Node {node.name}: service {svc} {status}"
        alert_type = f"service_down_{svc}"
        created = await emit_alert(
            session,
            node_id=node.id,
            level="critical",
            alert_type=alert_type,
            message=msg,
        )
        if created:
            notify_alert(
                subject=f"[GFC] Service down on {node.name}: {svc}",
                body=msg,
                level="critical",
                alert_type=alert_type,
            )

    dns = metrics.get("dns")
    if isinstance(dns, dict):
        active = [str(tag) for tag in (dns.get("fallback_active") or [])]
        if active:
            # 探测链：SOCKS 主 → WAN 主 → WAN 备 → local，按降级原因区分告警归属。
            entries = dns.get("ok") or {}
            details: list[str] = []
            upstream_down = False
            tunnel_down = False
            for tag in active:
                entry = entries.get(tag) if isinstance(entries.get(tag), dict) else {}
                level = str(entry.get("level") or "?")
                reason = str(entry.get("reason") or "")
                if reason == "socks-dns-down":
                    tunnel_down = True
                    details.append(f"{tag}: SOCKS 出口 DoH 失败 → {level}")
                elif reason in ("upstream-down", "primary-upstream-down"):
                    upstream_down = True
                    details.append(f"{tag}: DNS 上游不可用 → {level}")
                else:
                    details.append(f"{tag} → {level}")
            scope = [name for name, hit in (("DNS 上游", upstream_down), ("隧道/链路", tunnel_down)) if hit]
            msg = (
                f"Node {node.name}: DNS 已降级（{'/'.join(scope) or '原因未明'}）"
                f"[{'; '.join(details)}]；累计切换={int(dns.get('fallback_total') or 0)}"
            )
            created = await emit_alert(
                session,
                node_id=node.id,
                level="warn",
                alert_type="dns_fallback_active",
                message=msg,
            )
            if created:
                notify_alert(
                    subject=f"[GFC] DNS degraded on {node.name}",
                    body=msg,
                    level="warn",
                    alert_type="dns_fallback_active",
                )

    if metrics.get("control_plane_reachable") is False:
        await emit_alert(
            session,
            node_id=node.id,
            level="warn",
            alert_type="control_plane_unreachable",
            message=f"Node {node.name} reports control plane unreachable from agent",
        )

    egress = metrics.get("egress")
    if isinstance(egress, dict):
        await apply_egress_health(session, node, egress)


async def apply_egress_health(
    session: AsyncSession,
    node: Node,
    egress: dict[str, Any],
) -> None:
    """把 node-agent 的出口探针结果落到 nodes.egress_*，并做告警。

    判定只看真实 HTTPS/HTTP 204：
    - ok=False（境外 reset/timeout）→ 节点 degraded，平台拒绝新激活；
    - 恢复 ok=True → 清空原因，下次激活自动放行。
    """
    ok = bool(egress.get("ok"))
    reason = str(egress.get("degraded_reason") or "")

    streak = 0 if ok else _egress_fail_streak.get(node.id, 0) + 1
    _egress_fail_streak[node.id] = streak

    node.egress_checked_at = utc_now()
    node.egress_reason = (None if ok else reason[:128]) or None
    if ok:
        node.egress_ok = True
        session.add(node)
        return
    if streak < EGRESS_DEGRADE_AFTER:
        # 首次失败只记录原因，不翻转 egress_ok，也不告警
        session.add(node)
        return
    node.egress_ok = False
    session.add(node)

    overseas = egress.get("overseas") if isinstance(egress.get("overseas"), dict) else {}
    cn = egress.get("cn") if isinstance(egress.get("cn"), dict) else {}
    parts: list[str] = []
    for name, item in (("境外", overseas), ("国内", cn)):
        if not isinstance(item, dict) or item.get("ok"):
            continue
        kind = str(item.get("error_kind") or "failed")
        ms = item.get("ms")
        url = str(item.get("url") or "")
        parts.append(f"{name} {kind}（{ms}ms, {url}）")
    detail = "；".join(parts) or reason or "unknown"
    msg = (
        f"Node {node.name}(#{node.id}) 出口不可用[{reason}]：{detail}；"
        "该节点上的线路会表现为可解析但请求被重置，已暂停新设备激活"
    )
    created = await emit_alert(
        session,
        node_id=node.id,
        level="critical",
        alert_type="node_egress_blocked",
        message=msg,
    )
    if created:
        notify_alert(
            subject=f"[GFC] Node egress blocked on {node.name}",
            body=msg,
            level="critical",
            alert_type="node_egress_blocked",
        )
