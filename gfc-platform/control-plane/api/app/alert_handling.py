from __future__ import annotations

import datetime as dt
from typing import Any

from sqlalchemy import delete, select
from sqlalchemy.ext.asyncio import AsyncSession

from .models import AlertHandling
from .timeutil import ensure_utc, utc_now

VALID_ACTIONS = ("ack", "snooze", "defer", "resume")
STATUS_BY_ACTION = {"ack": "ack", "snooze": "snoozed", "defer": "deferred"}


def alert_dedup_key(
    alert_type: str,
    node_id: int | None = None,
    line_id: int | None = None,
    device_id: int | None = None,
) -> str:
    """实时告警的稳定标识（不使用 Python hash，避免跨进程不一致）。"""
    return f"{alert_type}:{node_id or 0}:{line_id or 0}:{device_id or 0}"


def _expired(row: AlertHandling, now: dt.datetime) -> bool:
    if row.expires_at is None:
        return False
    return ensure_utc(row.expires_at) <= now


def handling_public(row: AlertHandling | None) -> dict[str, Any] | None:
    if row is None:
        return None
    return {
        "status": row.status,
        "handled_by": row.handled_by,
        "handled_at": ensure_utc(row.updated_at),
        "expires_at": ensure_utc(row.expires_at) if row.expires_at else None,
    }


async def load_handlings(session: AsyncSession) -> dict[str, AlertHandling]:
    """读取全部未过期的处理标记（已到期的视为已解除，由 monitor 统一清理）。"""
    now = utc_now()
    rows = (await session.execute(select(AlertHandling))).scalars().all()
    return {row.dedup_key: row for row in rows if not _expired(row, now)}


async def is_alert_muted(
    session: AsyncSession,
    *,
    alert_type: str,
    node_id: int | None = None,
    line_id: int | None = None,
    device_id: int | None = None,
) -> bool:
    """该告警是否已被确认/挂起/延后（抑制重复入库与邮件）。"""
    key = alert_dedup_key(alert_type, node_id, line_id, device_id)
    row = (
        await session.execute(select(AlertHandling).where(AlertHandling.dedup_key == key))
    ).scalar_one_or_none()
    if row is None:
        return False
    return not _expired(row, utc_now())


async def set_handling(
    session: AsyncSession,
    *,
    alert_type: str,
    node_id: int | None,
    line_id: int | None,
    device_id: int | None,
    action: str,
    minutes: int | None,
    operator: str,
) -> dict[str, Any] | None:
    key = alert_dedup_key(alert_type, node_id, line_id, device_id)
    row = (
        await session.execute(select(AlertHandling).where(AlertHandling.dedup_key == key))
    ).scalar_one_or_none()

    if action == "resume":
        if row is not None:
            await session.delete(row)
        return None

    status = STATUS_BY_ACTION[action]
    now = utc_now()
    expires_at: dt.datetime | None = None
    if action != "ack" and minutes:
        expires_at = now + dt.timedelta(minutes=minutes)

    if row is None:
        row = AlertHandling(
            dedup_key=key,
            alert_type=alert_type,
            node_id=node_id,
            line_id=line_id,
            device_id=device_id,
            status=status,
            handled_by=operator,
            created_at=now,
            updated_at=now,
            expires_at=expires_at,
        )
        session.add(row)
    else:
        row.status = status
        row.handled_by = operator
        row.updated_at = now
        row.expires_at = expires_at
        session.add(row)
    return handling_public(row)


async def prune_handlings(session: AsyncSession, active_keys: set[str]) -> int:
    """清理已到期与故障已恢复的处理标记，避免下次复发被误静默。"""
    removed = 0
    now = utc_now()
    expired = await session.execute(
        delete(AlertHandling).where(
            AlertHandling.expires_at.is_not(None), AlertHandling.expires_at <= now
        )
    )
    removed += expired.rowcount or 0
    stmt = delete(AlertHandling)
    if active_keys:
        stmt = stmt.where(AlertHandling.dedup_key.not_in(active_keys))
    result = await session.execute(stmt)
    return removed + (result.rowcount or 0)


async def prune_resolved(session: AsyncSession) -> int:
    """按当前实时告警集合清理已恢复的处理标记（monitor 每轮调用）。"""
    from .active_alerts import compute_active_alerts

    rows = await compute_active_alerts(session)
    keys = {
        alert_dedup_key(
            str(r["type"]), r.get("node_id"), r.get("line_id"), r.get("device_id")
        )
        for r in rows
    }
    return await prune_handlings(session, keys)

