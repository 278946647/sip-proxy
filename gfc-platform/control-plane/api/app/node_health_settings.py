"""Node resource health thresholds persisted in platform_settings."""

from __future__ import annotations

import json
import time
from typing import Any

from sqlalchemy.ext.asyncio import AsyncSession

from .models import PlatformSetting
from .timeutil import utc_now

SETTINGS_KEY = "node_health_thresholds"

DEFAULT_THRESHOLDS: dict[str, Any] = {
    "enabled": True,
    "cpu_warn_percent": 85,
    "cpu_critical_percent": 95,
    "mem_warn_percent": 85,
    "mem_critical_percent": 95,
    "disk_warn_percent": 85,
    "disk_critical_percent": 92,
    "inode_warn_percent": 85,
    "inode_critical_percent": 95,
    "sustain_samples": 3,
    # 客户端设备（gfc 盒子）连接数阈值：型号基线差异大，默认关闭避免误报
    "client_conn_enabled": False,
    "client_conn_warn_count": 1500,
    "client_conn_critical_count": 3000,
}

_cache: dict[str, Any] = {}
_cache_at = 0.0
_CACHE_TTL_SECONDS = 30.0


def _normalize(data: dict[str, Any] | None) -> dict[str, Any]:
    out = dict(DEFAULT_THRESHOLDS)
    if isinstance(data, dict):
        for key in DEFAULT_THRESHOLDS:
            if data.get(key) is not None:
                out[key] = data[key]
    out["enabled"] = bool(out.get("enabled", True))
    for metric in ("cpu", "mem", "disk", "inode"):
        for suffix in ("warn_percent", "critical_percent"):
            key = f"{metric}_{suffix}"
            try:
                out[key] = max(1, min(100, int(out[key])))
            except (TypeError, ValueError):
                out[key] = DEFAULT_THRESHOLDS[key]
        # 警告阈值必须低于严重阈值，避免同一指标同时命中两级
        if out[f"{metric}_warn_percent"] >= out[f"{metric}_critical_percent"]:
            out[f"{metric}_warn_percent"] = max(1, out[f"{metric}_critical_percent"] - 5)
    try:
        out["sustain_samples"] = max(1, min(10, int(out["sustain_samples"])))
    except (TypeError, ValueError):
        out["sustain_samples"] = DEFAULT_THRESHOLDS["sustain_samples"]

    out["client_conn_enabled"] = bool(out.get("client_conn_enabled", False))
    for key in ("client_conn_warn_count", "client_conn_critical_count"):
        try:
            out[key] = max(1, min(100_000, int(out[key])))
        except (TypeError, ValueError):
            out[key] = DEFAULT_THRESHOLDS[key]
    if out["client_conn_warn_count"] >= out["client_conn_critical_count"]:
        out["client_conn_warn_count"] = max(1, out["client_conn_critical_count"] - 100)
    return out


async def load_health_thresholds(
    session: AsyncSession,
    *,
    use_cache: bool = True,
) -> dict[str, Any]:
    global _cache_at
    now = time.monotonic()
    if use_cache and _cache and now - _cache_at < _CACHE_TTL_SECONDS:
        return dict(_cache)

    row = await session.get(PlatformSetting, SETTINGS_KEY)
    data: dict[str, Any] = {}
    if row:
        try:
            parsed = json.loads(row.value_json)
            if isinstance(parsed, dict):
                data = parsed
        except (json.JSONDecodeError, TypeError):
            data = {}
    resolved = _normalize(data)
    _cache.clear()
    _cache.update(resolved)
    _cache_at = now
    return dict(resolved)


async def save_health_thresholds(
    session: AsyncSession,
    data: dict[str, Any],
) -> dict[str, Any]:
    resolved = _normalize(data)
    payload = json.dumps(resolved, ensure_ascii=False)
    row = await session.get(PlatformSetting, SETTINGS_KEY)
    if row:
        row.value_json = payload
        row.updated_at = utc_now()
    else:
        row = PlatformSetting(key=SETTINGS_KEY, value_json=payload)
    session.add(row)
    await session.commit()

    global _cache_at
    _cache.clear()
    _cache.update(resolved)
    _cache_at = time.monotonic()
    return resolved
