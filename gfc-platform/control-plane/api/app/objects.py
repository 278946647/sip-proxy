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
import csv
import io
import json
from typing import Any

from fastapi import APIRouter, Depends, HTTPException
from fastapi.responses import Response
from pydantic import BaseModel, Field
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .auth_deps import get_current_user
from .db import get_session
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


class ObjectGroupImportIn(BaseModel):
    csv_text: str
    duplicate: str = "skip"  # skip=同名跳过 / overwrite=同名覆盖更新


OBJECT_GROUP_CSV_COLUMNS = ["name", "group_type", "description", "is_enabled", "items"]


def _items_to_lines(items: list[Any]) -> list[str]:
    lines: list[str] = []
    for item in items or []:
        if isinstance(item, str):
            lines.append(item)
        else:
            lines.append(json.dumps(item, ensure_ascii=False))
    return lines


def _parse_items_text(group_type: str, text: str) -> list[Any]:
    normalized = (text or "").replace("\r\n", "\n").replace("\r", "\n")
    lines = [ln.strip() for ln in normalized.split("\n") if ln.strip()]
    if group_type != "app":
        return lines
    out: list[Any] = []
    for line in lines:
        if line.startswith("{") or line.startswith("["):
            try:
                out.append(json.loads(line))
                continue
            except json.JSONDecodeError:
                pass
        if ":" in line:
            kind, value = line.split(":", 1)
            kind = kind.strip()
            value = value.strip()
            if kind in ("domain", "ip") and value:
                out.append({"type": kind, "value": value})
                continue
        out.append({"type": "domain", "value": line})
    return out


def _parse_enabled(raw: str | None) -> bool:
    s = (raw or "").strip().lower()
    return s not in ("0", "false", "no", "off", "禁用", "disable", "disabled")


def _csv_response(filename: str, rows: list[list[str]]) -> Response:
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(OBJECT_GROUP_CSV_COLUMNS)
    writer.writerows(rows)
    # 带 BOM，保证 Excel 打开中文不乱码
    return Response(
        content="\ufeff" + buf.getvalue(),
        media_type="text/csv; charset=utf-8",
        headers={"Content-Disposition": f'attachment; filename="{filename}"'},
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
    session: AsyncSession = Depends(get_session),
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
    session: AsyncSession = Depends(get_session),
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
    session: AsyncSession = Depends(get_session),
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


@admin_router.get("/groups/export")
async def admin_export_groups(
    include_disabled: bool = True,
    session: AsyncSession = Depends(get_session),
) -> Response:
    """导出全部对象组为 CSV（items 为单元格内多行文本，可直接再导入）。"""
    stmt = select(ObjectGroup)
    if not include_disabled:
        stmt = stmt.where(ObjectGroup.is_enabled == True)  # noqa: E712
    stmt = stmt.order_by(ObjectGroup.group_type, ObjectGroup.name)
    groups = (await session.execute(stmt)).scalars().all()
    rows: list[list[str]] = []
    for g in groups:
        try:
            items = json.loads(g.items_json)
        except (json.JSONDecodeError, TypeError):
            items = []
        rows.append(
            [
                g.name,
                g.group_type,
                g.description or "",
                "true" if g.is_enabled else "false",
                "\n".join(_items_to_lines(items)),
            ]
        )
    return _csv_response("object-groups.csv", rows)


@admin_router.get("/groups/import-template")
async def admin_import_template() -> Response:
    """下载导入模板（含 ip/domain/app/geosite 示例）。"""
    rows = [
        ["GitHub域名", "domain", "GitHub 相关域名", "true", "github.com\n*.github.com"],
        ["公司内网网段", "ip", "办公与内网网段", "true", "10.0.0.0/8\n192.168.0.0/16"],
        [
            "示例应用条目",
            "app",
            "混合条目：每行 JSON 或 domain:/ip: 简写",
            "true",
            '{"type":"domain","value":"example.com"}\nip:1.1.1.1/32',
        ],
        ["示例GeoSite", "geosite", "盒子本地 geosite 标签", "true", "google"],
        ["示例GeoIP（禁用）", "geoip", "国家代码", "false", "CN\nUS"],
    ]
    return _csv_response("object-groups-template.csv", rows)


@admin_router.post("/groups/import")
async def admin_import_groups(
    body: ObjectGroupImportIn,
    session: AsyncSession = Depends(get_session),
) -> dict[str, Any]:
    """按模板 CSV 批量导入；同名默认跳过，可选覆盖更新。"""
    text = (body.csv_text or "").lstrip("\ufeff")
    if not text.strip():
        raise HTTPException(status_code=400, detail="CSV 内容为空")
    reader = csv.DictReader(io.StringIO(text))
    fieldnames = {f.strip() for f in (reader.fieldnames or []) if f}
    if not {"name", "group_type"}.issubset(fieldnames):
        raise HTTPException(
            status_code=400,
            detail="CSV 必须包含 name、group_type 列，请先下载导入模板",
        )

    created = updated = skipped = 0
    errors: list[dict[str, Any]] = []
    for line_no, row in enumerate(reader, start=2):
        name = (row.get("name") or "").strip()
        group_type = (row.get("group_type") or "").strip()
        items_text = row.get("items") or ""
        if not name and not group_type and not items_text.strip():
            continue
        try:
            if not name:
                raise ValueError("name 不能为空")
            if group_type not in VALID_GROUP_TYPES:
                raise ValueError(
                    f"group_type={group_type!r} 无效，可选 {sorted(VALID_GROUP_TYPES)}"
                )
            items = _parse_items_text(group_type, items_text)
            description = (row.get("description") or "").strip() or None
            is_enabled = _parse_enabled(row.get("is_enabled"))
            now = dt.datetime.now(dt.timezone.utc)
            items_json = json.dumps(items, ensure_ascii=False)

            existing = (
                await session.execute(select(ObjectGroup).where(ObjectGroup.name == name))
            ).scalars().first()
            if existing:
                if body.duplicate != "overwrite":
                    skipped += 1
                    continue
                existing.group_type = group_type
                existing.description = description
                existing.is_enabled = is_enabled
                if existing.items_json != items_json:
                    existing.version = int(existing.version or 0) + 1
                existing.items_json = items_json
                existing.updated_at = now
                session.add(existing)
                updated += 1
            else:
                session.add(
                    ObjectGroup(
                        name=name,
                        group_type=group_type,
                        description=description,
                        items_json=items_json,
                        version=1,
                        is_enabled=is_enabled,
                        created_at=now,
                        updated_at=now,
                    )
                )
                created += 1
            await session.commit()
        except Exception as exc:  # 单行失败不影响其他行
            await session.rollback()
            errors.append({"line": line_no, "name": name, "message": str(exc)})

    return {
        "created": created,
        "updated": updated,
        "skipped": skipped,
        "errors": errors,
    }


@admin_router.get("/groups/{group_id}")
async def admin_get_group(
    group_id: int,
    session: AsyncSession = Depends(get_session),
) -> ObjectGroupOut:
    g = await session.get(ObjectGroup, group_id)
    if not g:
        raise HTTPException(status_code=404, detail="not found")
    return ObjectGroupOut.from_model(g)


@admin_router.put("/groups/{group_id}")
async def admin_update_group(
    group_id: int,
    body: ObjectGroupUpdateIn,
    session: AsyncSession = Depends(get_session),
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
    session: AsyncSession = Depends(get_session),
) -> dict:
    g = await session.get(ObjectGroup, group_id)
    if not g:
        raise HTTPException(status_code=404, detail="not found")
    await session.delete(g)
    await session.commit()
    return {"ok": True, "id": group_id}
