"""设备分组与批量运维（平台侧组织维度）。

分组只是平台的管理单元，不下发给盒子；批量改代理模式 / 对象组订阅仍落在
client_devices 字段上，由盒子下一次轮询（约 3s）自动生效。
"""
from __future__ import annotations

from typing import Any

from fastapi import APIRouter, Depends, HTTPException
from sqlalchemy import delete, select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .admin import _client_device_list_item, _device_group_map, _log_op
from .auth_deps import get_current_user, require_action
from .db import get_session
from .models import (
    ClientDevice,
    ClientDeviceGroup,
    ClientDeviceGroupMember,
    Line,
    PlatformUser,
)
from .schemas import (
    ClientDeviceGroupDetailOut,
    ClientDeviceGroupIn,
    ClientDeviceGroupMembersIn,
    ClientDeviceGroupOut,
    ClientDeviceGroupUpdateIn,
    ClientDeviceListItem,
)
from .timeutil import utc_now

router = APIRouter(
    prefix="/admin/device-groups",
    tags=["admin", "device-groups"],
    dependencies=[Depends(get_current_user)],
)


def _group_stats(items: list[ClientDeviceListItem]) -> dict[str, Any]:
    online = sum(1 for i in items if i.online)
    routing: dict[str, int] = {"split": 0, "global": 0, "direct": 0}
    versions: dict[str, int] = {}
    for item in items:
        routing[item.routing_scheme] = routing.get(item.routing_scheme, 0) + 1
        version = (item.agent_version or "").strip() or "unknown"
        versions[version] = versions.get(version, 0) + 1
    return {
        "member_count": len(items),
        "online_count": online,
        "offline_count": len(items) - online,
        "degraded_count": sum(1 for i in items if i.service_state == "degraded"),
        "suspended_count": sum(1 for i in items if i.service_state == "suspended"),
        "routing_counts": routing,
        "version_counts": versions,
    }


def _group_out(
    group: ClientDeviceGroup, items: list[ClientDeviceListItem]
) -> ClientDeviceGroupOut:
    return ClientDeviceGroupOut(
        id=group.id,
        name=group.name,
        description=group.description,
        color=group.color,
        created_by=group.created_by,
        created_at=group.created_at,
        updated_at=group.updated_at,
        **_group_stats(items),
    )


async def _load_devices(
    session: AsyncSession, device_ids: list[int]
) -> list[ClientDevice]:
    if not device_ids:
        return []
    stmt = (
        select(ClientDevice)
        .where(ClientDevice.id.in_(device_ids))
        .options(selectinload(ClientDevice.line).selectinload(Line.node))
        .order_by(ClientDevice.name)
    )
    return list((await session.execute(stmt)).scalars().all())


async def _items_for_group(
    session: AsyncSession, group_id: int
) -> list[ClientDeviceListItem]:
    device_ids = list(
        (
            await session.execute(
                select(ClientDeviceGroupMember.device_id).where(
                    ClientDeviceGroupMember.group_id == group_id
                )
            )
        ).scalars().all()
    )
    devices = await _load_devices(session, device_ids)
    group_map = await _device_group_map(session, device_ids)
    return [
        _client_device_list_item(d, group_ids=group_map.get(d.id)) for d in devices
    ]


@router.get("", response_model=list[ClientDeviceGroupOut])
async def list_device_groups(
    session: AsyncSession = Depends(get_session),
) -> list[ClientDeviceGroupOut]:
    groups = (
        await session.execute(select(ClientDeviceGroup).order_by(ClientDeviceGroup.name))
    ).scalars().all()
    members = (
        await session.execute(select(ClientDeviceGroupMember))
    ).scalars().all()
    device_ids = sorted({m.device_id for m in members})
    devices = await _load_devices(session, device_ids)
    by_device = {d.id: d for d in devices}
    group_map = await _device_group_map(session, device_ids)

    items_by_group: dict[int, list[ClientDeviceListItem]] = {}
    for member in members:
        device = by_device.get(member.device_id)
        if device is None:
            continue
        items_by_group.setdefault(member.group_id, []).append(
            _client_device_list_item(device, group_ids=group_map.get(device.id))
        )
    return [_group_out(g, items_by_group.get(g.id, [])) for g in groups]


@router.get("/{group_id}", response_model=ClientDeviceGroupDetailOut)
async def get_device_group(
    group_id: int,
    session: AsyncSession = Depends(get_session),
) -> ClientDeviceGroupDetailOut:
    group = await session.get(ClientDeviceGroup, group_id)
    if not group:
        raise HTTPException(404, "device group not found")
    items = await _items_for_group(session, group_id)
    return ClientDeviceGroupDetailOut(
        **_group_out(group, items).model_dump(),
        items=items,
    )


@router.post(
    "",
    response_model=ClientDeviceGroupOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def create_device_group(
    body: ClientDeviceGroupIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ClientDeviceGroupOut:
    name = body.name.strip()
    if not name:
        raise HTTPException(400, "device group name cannot be empty")
    existing = (
        await session.execute(
            select(ClientDeviceGroup).where(ClientDeviceGroup.name == name)
        )
    ).scalars().first()
    if existing:
        raise HTTPException(409, f"device group '{name}' already exists")

    now = utc_now()
    group = ClientDeviceGroup(
        name=name,
        description=(body.description or "").strip() or None,
        color=body.color,
        created_by=operator.username,
        created_at=now,
        updated_at=now,
    )
    session.add(group)
    await session.flush()
    await _log_op(
        session, operator.username, "create_device_group", name, f"id={group.id}"
    )
    await session.commit()
    await session.refresh(group)
    return _group_out(group, [])


@router.patch(
    "/{group_id}",
    response_model=ClientDeviceGroupOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def update_device_group(
    group_id: int,
    body: ClientDeviceGroupUpdateIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> ClientDeviceGroupOut:
    group = await session.get(ClientDeviceGroup, group_id)
    if not group:
        raise HTTPException(404, "device group not found")

    data = body.model_dump(exclude_unset=True)
    if "name" in data:
        name = str(data["name"]).strip()
        if not name:
            raise HTTPException(400, "device group name cannot be empty")
        duplicate = (
            await session.execute(
                select(ClientDeviceGroup).where(
                    ClientDeviceGroup.name == name,
                    ClientDeviceGroup.id != group_id,
                )
            )
        ).scalars().first()
        if duplicate:
            raise HTTPException(409, f"device group '{name}' already exists")
        data["name"] = name
    if "description" in data:
        data["description"] = (data["description"] or "").strip() or None

    for key, value in data.items():
        setattr(group, key, value)
    group.updated_at = utc_now()
    session.add(group)
    await _log_op(
        session,
        operator.username,
        "update_device_group",
        group.name,
        f"fields={sorted(data)}",
    )
    await session.commit()
    await session.refresh(group)
    return _group_out(group, await _items_for_group(session, group_id))


@router.delete(
    "/{group_id}",
    dependencies=[Depends(require_action("delete"))],
)
async def delete_device_group(
    group_id: int,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    group = await session.get(ClientDeviceGroup, group_id)
    if not group:
        raise HTTPException(404, "device group not found")
    name = group.name
    await session.execute(
        delete(ClientDeviceGroupMember).where(
            ClientDeviceGroupMember.group_id == group_id
        )
    )
    await session.delete(group)
    await _log_op(
        session, operator.username, "delete_device_group", name, f"id={group_id}"
    )
    await session.commit()
    return {
        "ok": True,
        "message": f"分组「{name}」已删除，设备本身与线路绑定不受影响。",
    }


@router.post(
    "/{group_id}/members",
    dependencies=[Depends(require_action("write_safe"))],
)
async def add_device_group_members(
    group_id: int,
    body: ClientDeviceGroupMembersIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    group = await session.get(ClientDeviceGroup, group_id)
    if not group:
        raise HTTPException(404, "device group not found")

    wanted = list(dict.fromkeys(int(i) for i in body.device_ids))
    existing_devices = set(
        (
            await session.execute(
                select(ClientDevice.id).where(ClientDevice.id.in_(wanted))
            )
        ).scalars().all()
    )
    missing = [i for i in wanted if i not in existing_devices]
    already: set[int] = set()
    if existing_devices:
        already = set(
            (
                await session.execute(
                    select(ClientDeviceGroupMember.device_id).where(
                        ClientDeviceGroupMember.group_id == group_id,
                        ClientDeviceGroupMember.device_id.in_(list(existing_devices)),
                    )
                )
            ).scalars().all()
        )

    added = 0
    for device_id in wanted:
        if device_id not in existing_devices or device_id in already:
            continue
        session.add(
            ClientDeviceGroupMember(
                group_id=group_id,
                device_id=device_id,
                added_by=operator.username,
                added_at=utc_now(),
            )
        )
        added += 1

    await _log_op(
        session,
        operator.username,
        "add_device_group_members",
        group.name,
        f"added={added} requested={len(wanted)}",
    )
    await session.commit()
    msg = f"已加入 {added} 台设备。"
    if already:
        msg += f" {len(already)} 台已在组内。"
    if missing:
        msg += f" {len(missing)} 台设备不存在。"
    return {
        "ok": True,
        "added": added,
        "already": len(already),
        "missing": missing,
        "message": msg,
    }


@router.post(
    "/{group_id}/members/remove",
    dependencies=[Depends(require_action("write_safe"))],
)
async def remove_device_group_members(
    group_id: int,
    body: ClientDeviceGroupMembersIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    group = await session.get(ClientDeviceGroup, group_id)
    if not group:
        raise HTTPException(404, "device group not found")

    wanted = list(dict.fromkeys(int(i) for i in body.device_ids))
    result = await session.execute(
        delete(ClientDeviceGroupMember).where(
            ClientDeviceGroupMember.group_id == group_id,
            ClientDeviceGroupMember.device_id.in_(wanted),
        )
    )
    removed = int(result.rowcount or 0)
    await _log_op(
        session,
        operator.username,
        "remove_device_group_members",
        group.name,
        f"removed={removed} requested={len(wanted)}",
    )
    await session.commit()
    return {
        "ok": True,
        "removed": removed,
        "message": f"已从分组移除 {removed} 台设备。",
    }
