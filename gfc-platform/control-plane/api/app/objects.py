"""Object group routes (platform object catalog for client subscription).

路由:
  GET  /objects/groups              — 盒子拉取所有启用的对象组（client_token 鉴权）
  GET  /admin/objects/groups        — Admin 列表（含禁用）
  POST /admin/objects/groups        — Admin 创建
  GET  /admin/objects/groups/{id}   — Admin 详情
  PUT  /admin/objects/groups/{id}   — Admin 更新（items 变更自动 bump version）
  DEL  /admin/objects/groups/{id}   — Admin 删除
"""
from __future__ import annotations

import datetime as dt
import json
from typing import Any

from fastapi import APIRouter, Depends, HTTPException
from pydantic import BaseModel, Field
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .auth_deps import get_current_user
from .db import get_async_session
from .models import ObjectGroup

# ---------- schemas ----------

VALID_GROUP_TYPES = {"ip", "domain", "app", "geosite", "geoip"}


class ObjectGroupIn(BaseModel):
    name: str = Field(..., min_length=1, max_length=128)
    group_type: str = Field(..., min_length=1, max_length=16)
    description: str | None = None
    items: list[Any] = Field(default_factory=list)
    is_enabled: bool = True

    def validate(self) -> None:
        if self.group_type not in VALID_GROUP_TYPES:
            raise HTTPException(
                status_code=400,
                detail=f"invalid group_type={self.group_type}; must be one of {sorted(VALID_GROUP_TYPES)}",
            )


class ObjectGroupUpdateIn(BaseModel):
    name: str | None = Field(default=None, min_length=1, max_length=128)
    group_type: str | None = Field(default=None, min_length=1, max_length=16)
    description: str | None = None
    items: list[Any] | None = None
    is_enabled: bool | None = None


class ObjectGroupOut(BaseModel):
    id: int
    name: str
    group_type: str
    description: str | None = None
    items: list[Any]
    version: int
    is_enabled: bool
    created_at: str | None = None
    updated_at: str | None = None

    @classmethod
    def from_model(cls, g: ObjectGroup) -> "ObjectGroupOut":
        try:
            items = json.loads(g.items_json)
        except (json.JSONDecodeError, TypeError):
            items = []
        return cls(
            id=g.id,
            name=g.name,
            group_type=g.group_type,
            description=g.description,
            items=items,
            version=g.version,
            is_enabled=g.is_enabled,
            created_at=g.created_at.isoformat() if g.created_at else None,
            updated_at=g.updated_at.isoformat() if g.updated_at else None,
        )


# ---------- routers ----------

# 盒子拉取路由（公开 + client_token 鉴权）
router = APIRouter(prefix="/objects", tags=["objects"])

# Admin CRUD 路由（复用 admin 鉴权）
admin_router = APIRouter(
    prefix="/admin/objects",
    tags=["admin", "objects"],
    dependencies=[Depends(get_current_user)],
)


@router.get("/groups")
async def list_enabled_groups(
    session: AsyncSession = Depends(get_async_session),
) -> list[ObjectGroupOut]:
    """盒子拉取所有启用的对象组。

    鉴权: 由父路由（clients_router / client_token 鉴权）或中间件保证。
    """
    rows = (await session.execute(
        select(ObjectGroup)
        .where(ObjectGroup.is_enabled == True)  # noqa: E712
        .order_by(ObjectGroup.group_type, ObjectGroup.name)
    )).scalars().all()
    return [ObjectGroupOut.from_model(g) for g in rows]


@admin_router.get("/groups")
async def admin_list_groups(
    include_disabled: bool = False,
    session: AsyncSession = Depends(get_async_session),
) -> list[ObjectGroupOut]:
    stmt = select(ObjectGroup)
    if not include_disabled:
        stmt = stmt.where(ObjectGroup.is_enabled == True)  # noqa: E712
    stmt = stmt.order_by(ObjectGroup.group_type, ObjectGroup.name)
    rows = (await session.execute(stmt)).scalars().all()
    return [ObjectGroupOut.from_model(g) for g in rows]


@admin_router.post("/groups")
async def admin_create_group(
    body: ObjectGroupIn,
    session: AsyncSession = Depends(get_async_session),
) -> ObjectGroupOut:
    body.validate()
    existing = (await session.execute(
        select(ObjectGroup).where(ObjectGroup.name == body.name)
    )).scalars().first()
    if existing:
        raise HTTPException(status_code=409, detail=f"group name '{body.name}' already exists")
    now = dt.datetime.now(dt.timezone.utc)
    g = ObjectGroup(
        name=body.name,
        group_type=body.group_type,
        description=body.description,
        items_json=json.dumps(body.items, ensure_ascii=False),
        version=1,
        is_enabled=body.is_enabled,
        created_at=now,
        updated_at=now,
    )
    session.add(g)
    await session.commit()
    await session.refresh(g)
    return ObjectGroupOut.from_model(g)


@admin_router.get("/groups/{group_id}")
async def admin_get_group(
    group_id: int,
    session: AsyncSession = Depends(get_async_session),
) -> ObjectGroupOut:
    g = await session.get(ObjectGroup, group_id)
    if not g:
        raise HTTPException(status_code=404, detail="not found")
    return ObjectGroupOut.from_model(g)


@admin_router.put("/groups/{group_id}")
async def admin_update_group(
    group_id: int,
    body: ObjectGroupUpdateIn,
    session: AsyncSession = Depends(get_async_session),
) -> ObjectGroupOut:
    g = await session.get(ObjectGroup, group_id)
    if not g:
        raise HTTPException(status_code=404, detail="not found")

    # 名称冲突检查
    if body.name is not None and body.name != g.name:
        conflict = (await session.execute(
            select(ObjectGroup).where(ObjectGroup.name == body.name)
        )).scalars().first()
        if conflict:
            raise HTTPException(status_code=409, detail=f"group name '{body.name}' already exists")
        g.name = body.name

    if body.group_type is not None:
        if body.group_type not in VALID_GROUP_TYPES:
            raise HTTPException(
                status_code=400,
                detail=f"invalid group_type={body.group_type}",
            )
        g.group_type = body.group_type

    if body.description is not None:
        g.description = body.description

    items_changed = False
    if body.items is not None:
        new_json = json.dumps(body.items, ensure_ascii=False)
        items_changed = (new_json != g.items_json)
        g.items_json = new_json

    if body.is_enabled is not None:
        g.is_enabled = body.is_enabled

    # 自动 bump version（仅当有效负载有变化时）
    if items_changed or body.group_type is not None or body.is_enabled is not None:
        g.version += 1
        g.updated_at = dt.datetime.now(dt.timezone.utc)

    await session.commit()
    await session.refresh(g)
    return ObjectGroupOut.from_model(g)


@admin_router.delete("/groups/{group_id}")
async def admin_delete_group(
    group_id: int,
    session: AsyncSession = Depends(get_async_session),
) -> dict:
    g = await session.get(ObjectGroup, group_id)
    if not g:
        raise HTTPException(status_code=404, detail="not found")
    await session.delete(g)
    await session.commit()
    return {"ok": True, "id": group_id}
