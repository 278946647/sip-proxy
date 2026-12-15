"""Platform public URL settings (角色化：客户端设备 vs 转发节点)。

持久化到 platform_settings KV 表，key=platform_public_urls，JSON blob。
env 变量 (GFC_PUBLIC_URL_CLIENT / GFC_PUBLIC_URL_NODE / ...) 仍有最高优先级，
便于容器编排里临时覆盖。

历史兼容：老的 public_url / public_url_fallback / public_ip / public_port 仍在
settings.py 里读，这里的 load_platform_urls 会把它们作为 client 角色的默认值。
"""
from __future__ import annotations

import json
import os
import time
from typing import Any

from sqlalchemy.ext.asyncio import AsyncSession

from .models import PlatformSetting
from .timeutil import utc_now

SETTINGS_KEY = "platform_public_urls"
DEFAULT_API_PORT = 8181

# 角色 → 含义
ROLE_CLIENT = "client"  # 客户端设备（gfc 盒子）心跳出口，通常走国内 NAT
ROLE_NODE = "node"  # 转发节点心跳出口，通常走国际 NAT

ROLE_LABEL = {
    ROLE_CLIENT: "客户端设备（盒子）",
    ROLE_NODE: "转发节点",
}

DEFAULT_PATTERN = {
    ROLE_CLIENT: {
        "primary": "",
        "fallback": "",
        "fallback_ip": "",
        "fallback_port": DEFAULT_API_PORT,
    },
    ROLE_NODE: {
        "primary": "",
        "fallback": "",
        "fallback_ip": "",
        "fallback_port": DEFAULT_API_PORT,
    },
}


_cache: dict[str, Any] = {}
_cache_at = 0.0
_CACHE_TTL_SECONDS = 30.0


def _normalize_row(data: dict[str, Any] | None, *, legacy_defaults: dict[str, Any]) -> dict[str, Any]:
    out = {k: dict(v) for k, v in DEFAULT_PATTERN.items()}
    if isinstance(data, dict):
        for role in (ROLE_CLIENT, ROLE_NODE):
            row = data.get(role)
            if isinstance(row, dict):
                for key in out[role]:
                    if row.get(key) is not None:
                        out[role][key] = row[key]
    # 空值兜底：如果 DB 里没配 primary，从 legacy_defaults（env / settings.public_url）继承
    for role in (ROLE_CLIENT, ROLE_NODE):
        if not out[role]["primary"]:
            out[role]["primary"] = legacy_defaults.get(role, "") or legacy_defaults.get(
                "primary", ""
            )
        if not out[role]["fallback"] and not out[role]["fallback_ip"]:
            fb_ip = legacy_defaults.get("fallback_ip", "")
            if fb_ip:
                out[role]["fallback_ip"] = fb_ip
            fb = legacy_defaults.get("fallback", "")
            if fb and fb != out[role]["primary"]:
                out[role]["fallback"] = fb
    return out


async def load_platform_urls(
    session: AsyncSession,
    *,
    use_cache: bool = True,
) -> dict[str, Any]:
    global _cache_at
    now = time.monotonic()
    if use_cache and _cache and now - _cache_at < _CACHE_TTL_SECONDS:
        return dict(_cache)

    # legacy defaults 优先从 env 读（已有优先级）
    legacy_primary = (os.getenv("GFC_PUBLIC_URL") or "").strip()
    legacy_fallback = (os.getenv("GFC_PUBLIC_URL_FALLBACK") or "").strip()
    legacy_fallback_ip = (os.getenv("GFC_PUBLIC_IP") or "").strip()
    try:
        legacy_fallback_port = int(
            os.getenv("GFC_PUBLIC_PORT") or DEFAULT_API_PORT
        )
    except ValueError:
        legacy_fallback_port = DEFAULT_API_PORT

    row = await session.get(PlatformSetting, SETTINGS_KEY)
    data: dict[str, Any] = {}
    if row:
        try:
            parsed = json.loads(row.value_json)
            if isinstance(parsed, dict):
                data = parsed
        except (json.JSONDecodeError, TypeError):
            data = {}

    resolved = _normalize_row(
        data,
        legacy_defaults={
            "primary": legacy_primary,
            "fallback": legacy_fallback,
            "fallback_ip": legacy_fallback_ip,
            "fallback_port": legacy_fallback_port,
        },
    )
    _cache.clear()
    _cache.update(resolved)
    _cache_at = now
    return dict(resolved)


async def save_platform_urls(
    session: AsyncSession,
    data: dict[str, Any],
) -> dict[str, Any]:
    resolved = _normalize_row(data, legacy_defaults={})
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
