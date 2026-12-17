"""已退库设备（tombstone）管理策略：离线强制删除的超时配置。

持久化到 platform_settings KV 表，key=tombstone_policy，JSON blob。

语义：
  - 默认 force_offline_purge.enabled = false：离线的退库设备禁止删除（必须等设备上线，
    确认在控后才能清理），防止误删仍在客户现场、运维无法物理接触的设备。
  - 开启后：退库时间超过 after_days（默认 90）仍未上线的离线设备，允许管理员带 force
    二次确认删除（视为设备已确认失联/损毁）。after_days = 0 或关闭 enabled 即禁用该后门。
"""
from __future__ import annotations

import json
import time
from typing import Any

from sqlalchemy.ext.asyncio import AsyncSession

from .models import PlatformSetting
from .timeutil import utc_now

SETTINGS_KEY = "tombstone_policy"
DEFAULT_FORCE_AFTER_DAYS = 90
# 允许配置的上下界，避免误填导致永远删不掉或秒删。
MIN_FORCE_AFTER_DAYS = 1
MAX_FORCE_AFTER_DAYS = 3650

DEFAULT_POLICY: dict[str, Any] = {
    "force_offline_purge": {
        "enabled": False,
        "after_days": DEFAULT_FORCE_AFTER_DAYS,
    }
}

_cache: dict[str, Any] = {}
_cache_at = 0.0
_CACHE_TTL_SECONDS = 30.0


def _normalize(data: dict[str, Any] | None) -> dict[str, Any]:
    out: dict[str, Any] = {
        "force_offline_purge": dict(DEFAULT_POLICY["force_offline_purge"])
    }
    if isinstance(data, dict):
        fop = data.get("force_offline_purge")
        if isinstance(fop, dict):
            if isinstance(fop.get("enabled"), bool):
                out["force_offline_purge"]["enabled"] = fop["enabled"]
            try:
                days = int(fop.get("after_days"))
                if MIN_FORCE_AFTER_DAYS <= days <= MAX_FORCE_AFTER_DAYS:
                    out["force_offline_purge"]["after_days"] = days
            except (TypeError, ValueError):
                pass
    return out


async def load_policy(
    session: AsyncSession, *, use_cache: bool = True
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


async def save_policy(session: AsyncSession, data: dict[str, Any]) -> dict[str, Any]:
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


def force_offline_allowed(policy: dict[str, Any]) -> tuple[bool, int]:
    """返回 (是否开启离线强制删除, 超时天数)。"""
    fop = policy.get("force_offline_purge") or {}
    enabled = bool(fop.get("enabled"))
    days = int(fop.get("after_days") or DEFAULT_FORCE_AFTER_DAYS)
    return enabled, days
