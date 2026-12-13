from __future__ import annotations

import datetime as dt
import json
import os
from dataclasses import dataclass
from typing import Any

from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from .models import PlatformSetting

SMTP_KEY = "smtp"

_cached: dict[str, Any] | None = None

# 告警邮件筛选：级别门槛 + 类型白/黑名单 + 静默时段。
LEVEL_ORDER = {"info": 0, "warn": 1, "critical": 2}
DEFAULT_ALERT_FILTER: dict[str, Any] = {
    "min_level": "info",
    "types_allow": [],
    "types_deny": [],
    "quiet_hours": {"enabled": False, "start": "22:00", "end": "08:00"},
}


@dataclass(frozen=True)
class SmtpConfig:
    host: str
    port: int
    username: str | None
    password: str | None
    mail_from: str
    mail_to: str
    starttls: bool


def _from_env() -> SmtpConfig | None:
    host = os.getenv("GFC_SMTP_HOST")
    if not host:
        return None
    mail_to = os.getenv("GFC_SMTP_TO")
    if not mail_to:
        return None
    return SmtpConfig(
        host=host,
        port=int(os.getenv("GFC_SMTP_PORT") or "25"),
        username=os.getenv("GFC_SMTP_USER") or None,
        password=os.getenv("GFC_SMTP_PASS") or None,
        mail_from=os.getenv("GFC_SMTP_FROM") or "gfc@localhost",
        mail_to=mail_to,
        starttls=os.getenv("GFC_SMTP_STARTTLS") == "1",
    )


def _dict_to_config(data: dict[str, Any]) -> SmtpConfig | None:
    host = (data.get("host") or "").strip()
    mail_to = (data.get("mail_to") or data.get("mailTo") or "").strip()
    if not host or not mail_to:
        return None
    return SmtpConfig(
        host=host,
        port=int(data.get("port") or 25),
        username=(data.get("username") or "").strip() or None,
        password=data.get("password") or None,
        mail_from=(data.get("mail_from") or data.get("mailFrom") or "gfc@localhost").strip(),
        mail_to=mail_to,
        starttls=bool(data.get("starttls")),
    )


def get_smtp_config() -> SmtpConfig | None:
    global _cached
    if _cached:
        cfg = _dict_to_config(_cached)
        if cfg:
            return cfg
    return _from_env()


def set_smtp_cache(data: dict[str, Any] | None) -> None:
    global _cached
    _cached = data


async def load_smtp_settings(session: AsyncSession) -> dict[str, Any] | None:
    row = await session.get(PlatformSetting, SMTP_KEY)
    if not row:
        set_smtp_cache(None)
        return None
    try:
        data = json.loads(row.value_json)
    except json.JSONDecodeError:
        set_smtp_cache(None)
        return None
    if isinstance(data, dict):
        set_smtp_cache(data)
        return data
    set_smtp_cache(None)
    return None


async def save_smtp_settings(session: AsyncSession, data: dict[str, Any]) -> None:
    row = await session.get(PlatformSetting, SMTP_KEY)
    payload = json.dumps(data, ensure_ascii=False)
    if row:
        row.value_json = payload
        session.add(row)
    else:
        session.add(PlatformSetting(key=SMTP_KEY, value_json=payload))
    set_smtp_cache(data)


def _to_str_list(value: Any) -> list[str]:
    if isinstance(value, str):
        value = value.split(",")
    if not isinstance(value, (list, tuple, set)):
        return []
    out: list[str] = []
    for item in value:
        text = str(item).strip()
        if text and text not in out:
            out.append(text)
    return out


def _norm_hm(value: Any, fallback: str) -> str:
    try:
        hour, minute = str(value or "").strip().split(":")[:2]
        h, m = int(hour), int(minute)
    except (ValueError, AttributeError):
        return fallback
    if not (0 <= h <= 23 and 0 <= m <= 59):
        return fallback
    return f"{h:02d}:{m:02d}"


def normalize_alert_filter(raw: Any) -> dict[str, Any]:
    """把任意输入收敛成合法筛选配置，缺省值等价于「全部放行」。"""
    data = raw if isinstance(raw, dict) else {}
    min_level = str(data.get("min_level") or data.get("minLevel") or "info").strip().lower()
    if min_level not in LEVEL_ORDER:
        min_level = "info"
    quiet = data.get("quiet_hours") or data.get("quietHours")
    quiet = quiet if isinstance(quiet, dict) else {}
    return {
        "min_level": min_level,
        "types_allow": _to_str_list(data.get("types_allow") or data.get("typesAllow")),
        "types_deny": _to_str_list(data.get("types_deny") or data.get("typesDeny")),
        "quiet_hours": {
            "enabled": bool(quiet.get("enabled")),
            "start": _norm_hm(quiet.get("start"), "22:00"),
            "end": _norm_hm(quiet.get("end"), "08:00"),
        },
    }


def get_alert_filter() -> dict[str, Any]:
    data = _cached or {}
    return normalize_alert_filter(data.get("alert_filter") or data.get("alertFilter"))


def _type_matches(pattern: str, alert_type: str) -> bool:
    """支持精确匹配、组前缀（node_cpu → node_cpu_warn）与尾星号通配（service_down_*）。"""
    pat = (pattern or "").strip()
    if not pat:
        return False
    if pat.endswith("*"):
        return alert_type.startswith(pat[:-1])
    return alert_type == pat or alert_type.startswith(pat + "_")


def _in_quiet_hours(start: str, end: str, now_hm: str) -> bool:
    if start == end:
        return False
    if start < end:
        return start <= now_hm < end
    return now_hm >= start or now_hm < end


def _local_hm() -> str:
    try:
        from zoneinfo import ZoneInfo

        now = dt.datetime.now(ZoneInfo("Asia/Shanghai"))
    except Exception:  # tzdata 缺失时回退到 UTC+8
        now = dt.datetime.now(dt.timezone(dt.timedelta(hours=8)))
    return now.strftime("%H:%M")


def alert_email_allowed(alert_type: str, level: str, *, flt: dict[str, Any] | None = None) -> bool:
    """判断某条告警是否允许通过邮件/IM 推送。"""
    active = flt or get_alert_filter()
    atype = (alert_type or "").strip()
    if atype:
        if any(_type_matches(p, atype) for p in active.get("types_deny") or []):
            return False
        allow = active.get("types_allow") or []
        if allow and not any(_type_matches(p, atype) for p in allow):
            return False
    min_level = active.get("min_level") or "info"
    if LEVEL_ORDER.get((level or "info").strip().lower(), 0) < LEVEL_ORDER.get(min_level, 0):
        return False
    quiet = active.get("quiet_hours") or {}
    if quiet.get("enabled") and _in_quiet_hours(
        quiet.get("start") or "22:00", quiet.get("end") or "08:00", _local_hm()
    ):
        return False
    return True


def smtp_to_public(data: dict[str, Any] | None) -> dict[str, Any]:
    if not data:
        env = _from_env()
        if not env:
            return {
                "configured": False,
                "source": "none",
                "alertFilter": normalize_alert_filter(None),
            }
        return {
            "configured": True,
            "source": "env",
            "host": env.host,
            "port": env.port,
            "username": env.username,
            "passwordSet": bool(env.password),
            "mailFrom": env.mail_from,
            "mailTo": env.mail_to,
            "starttls": env.starttls,
            "alertFilter": normalize_alert_filter(None),
        }
    return {
        "configured": True,
        "source": "db",
        "host": data.get("host"),
        "port": data.get("port", 25),
        "username": data.get("username"),
        "passwordSet": bool(data.get("password")),
        "mailFrom": data.get("mail_from") or data.get("mailFrom"),
        "mailTo": data.get("mail_to") or data.get("mailTo"),
        "starttls": bool(data.get("starttls")),
        "alertFilter": normalize_alert_filter(
            data.get("alert_filter") or data.get("alertFilter")
        ),
    }
