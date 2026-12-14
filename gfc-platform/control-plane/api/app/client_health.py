"""客户端设备（gfc 盒子）资源告警：CPU/内存占用与连接数阈值。

节点侧的资源告警在 node_health.py；盒子心跳上报的 metrics 结构与节点不同
（camelCase 字段 + system.memory 嵌套），这里统一提取后再做阈值判断。
"""
from __future__ import annotations

import datetime as dt
from typing import Any

from sqlalchemy.ext.asyncio import AsyncSession

from .alerts import notify_alert
from .models import ClientDevice
from .node_health import emit_alert
from .node_health_settings import load_health_thresholds
from .timeutil import utc_now

# 连续超阈计数（设备 id + 指标名），与节点侧计数分开维护，避免 id 冲突
_streaks: dict[tuple[int, str], int] = {}


def _to_float(value: Any) -> float | None:
    try:
        return None if value is None else float(value)
    except (TypeError, ValueError):
        return None


def _first_num(*values: Any) -> float | None:
    for value in values:
        num = _to_float(value)
        if num is not None:
            return num
    return None


def client_metric_values(metrics: dict[str, Any] | None) -> dict[str, float | None]:
    """提取 CPU%、内存%、连接数，兼容平台存下来的多种上报格式。"""
    if not isinstance(metrics, dict):
        return {"cpu": None, "mem": None, "conn": None}
    system = metrics.get("system") if isinstance(metrics.get("system"), dict) else {}
    memory = system.get("memory") if isinstance(system.get("memory"), dict) else {}
    tunnel = (
        metrics.get("tunnel_traffic")
        if isinstance(metrics.get("tunnel_traffic"), dict)
        else {}
    )

    cpu = _first_num(
        system.get("cpu_percent"),
        metrics.get("cpu_percent"),
        metrics.get("cpuPercent"),
    )
    mem = _first_num(
        memory.get("used_percent"),
        metrics.get("memory_percent"),
        metrics.get("memoryPercent"),
    )
    if mem is None:
        used_bytes = _to_float(memory.get("used_bytes"))
        total_bytes = _to_float(memory.get("total_bytes"))
        if used_bytes is not None and total_bytes:
            mem = used_bytes / total_bytes * 100
    if mem is None:
        used_mb = _to_float(metrics.get("memory_used_mb"))
        total_mb = _to_float(metrics.get("memory_total_mb"))
        if used_mb is not None and total_mb:
            mem = used_mb / total_mb * 100

    conn = _first_num(
        metrics.get("connection_count"),
        metrics.get("connectionCount"),
        tunnel.get("active_conns"),
    )
    return {"cpu": cpu, "mem": mem, "conn": conn}


def _checks(
    values: dict[str, float | None], thresholds: dict[str, Any]
) -> list[tuple[str, str, float, int, int]]:
    """返回 (key, label, value, warn, critical)；只包含已启用且有上报值的指标。"""
    out: list[tuple[str, str, float, int, int]] = []
    if thresholds.get("enabled", True):
        for key, label, warn_key, critical_key in (
            ("cpu", "CPU", "cpu_warn_percent", "cpu_critical_percent"),
            ("mem", "内存", "mem_warn_percent", "mem_critical_percent"),
        ):
            value = values.get(key)
            if value is None:
                continue
            out.append(
                (
                    key,
                    label,
                    value,
                    int(thresholds[warn_key]),
                    int(thresholds[critical_key]),
                )
            )
    # 连接数：不同型号基线差异大，默认关闭，需在系统设置显式开启
    if thresholds.get("client_conn_enabled", False):
        conn = values.get("conn")
        if conn is not None:
            out.append(
                (
                    "conn",
                    "连接数",
                    conn,
                    int(thresholds["client_conn_warn_count"]),
                    int(thresholds["client_conn_critical_count"]),
                )
            )
    return out


def _level(value: float, warn: int, critical: int) -> tuple[str, int] | None:
    if value >= critical:
        return "critical", critical
    if value >= warn:
        return "warn", warn
    return None


def _fmt(key: str, value: float) -> str:
    return f"{int(value)} 个" if key == "conn" else f"{value:.1f}%"


def _alert_id(
    alert_type: str,
    node_id: int | None,
    line_id: int | None,
    device_id: int,
) -> int:
    return abs(hash(f"{alert_type}:{node_id}:{line_id}:{device_id}")) % 2_000_000_000


def device_resource_alert_items(
    device: ClientDevice,
    metrics: dict[str, Any] | None,
    thresholds: dict[str, Any],
    now: dt.datetime | None = None,
) -> list[dict[str, Any]]:
    """当前时刻的盒子资源告警，用于「健康与告警」实时视图。"""
    at = now or utc_now()
    values = client_metric_values(metrics)
    line = device.line
    node_id = line.node_id if line is not None else None
    items: list[dict[str, Any]] = []
    for key, label, value, warn, critical in _checks(values, thresholds):
        hit = _level(value, warn, critical)
        if hit is None:
            continue
        level, threshold = hit
        alert_type = f"client_{key}_{level}"
        items.append(
            {
                "id": _alert_id(alert_type, node_id, device.line_id, device.id),
                "node_id": node_id,
                "line_id": device.line_id,
                "device_id": device.id,
                "level": level,
                "type": alert_type,
                "message": (
                    f"设备 {device.name}(#{device.id}) {label} {_fmt(key, value)} "
                    f"超过阈值 {_fmt(key, float(threshold))}"
                ),
                "created_at": at,
            }
        )
    return items


async def check_device_resource_alerts(
    session: AsyncSession,
    device: ClientDevice,
    metrics: dict[str, Any] | None,
) -> None:
    """心跳时判定资源阈值：连续 N 次超阈才落库并通知，回落即清零。"""
    if not isinstance(metrics, dict):
        return
    thresholds = await load_health_thresholds(session)
    values = client_metric_values(metrics)
    checks = _checks(values, thresholds)
    sustain = int(thresholds.get("sustain_samples") or 3)
    active_keys = {key for key, *_ in checks}

    for streak_key in [k for k in _streaks if k[0] == device.id]:
        if streak_key[1] not in active_keys:
            _streaks.pop(streak_key, None)

    for key, label, value, warn, critical in checks:
        streak_key = (device.id, key)
        hit = _level(value, warn, critical)
        if hit is None:
            _streaks[streak_key] = 0
            continue
        level, threshold = hit
        streak = _streaks.get(streak_key, 0) + 1
        _streaks[streak_key] = streak
        if streak < sustain:
            continue

        alert_type = f"client_{key}_{level}"
        severity = "严重" if level == "critical" else "警告"
        msg = (
            f"设备 {device.name}(#{device.id}) {label} {_fmt(key, value)}，"
            f"连续 {streak} 次心跳超过{severity}阈值 {_fmt(key, float(threshold))}"
        )
        created = await emit_alert(
            session,
            line_id=device.line_id,
            device_id=device.id,
            level=level,
            alert_type=alert_type,
            message=msg,
        )
        if created:
            notify_alert(
                subject=f"[GFC] 设备 {level}: {device.name} {label} {_fmt(key, value)}",
                body=msg,
                level=level,
                alert_type=alert_type,
            )
