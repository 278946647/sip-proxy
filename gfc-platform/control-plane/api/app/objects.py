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
import ipaddress
import json
import re
from typing import Any

from fastapi import APIRouter, Depends, HTTPException
from fastapi.responses import Response
from pydantic import BaseModel, Field
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession
from sqlalchemy.orm import selectinload

from .auth_deps import get_current_user
from .db import get_session
from .models import ClientDevice, ObjectGroup, OperationLog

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
    # 客户端订阅引用（仅 Admin 列表接口填充）
    ref_count: int = 0
    ref_clients: list[str] = Field(default_factory=list)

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
    dry_run: bool = False  # true=仅预校验，不写库


class ObjectGroupBatchIn(BaseModel):
    action: str  # enable / disable / delete
    ids: list[int] = Field(default_factory=list)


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


_DOMAIN_RE = re.compile(r"^(\*\.)?([A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,}$")


def _entry_error(group_type: str, entry: Any) -> str | None:
    """返回条目格式错误信息；合法返回 None。"""
    if group_type == "app":
        if not isinstance(entry, dict):
            return f"app 条目必须是对象: {entry!r}"
        kind = entry.get("type")
        value = str(entry.get("value") or "").strip()
        if kind not in ("domain", "ip"):
            return f"app 条目 type 仅支持 domain/ip: {entry!r}"
        if not value:
            return f"app 条目 value 为空: {entry!r}"
        return _entry_error("ip" if kind == "ip" else "domain", value)
    if not isinstance(entry, str) or not entry.strip():
        return f"条目为空或不是字符串: {entry!r}"
    value = entry.strip()
    if group_type == "ip":
        try:
            ipaddress.ip_network(value, strict=False)
        except ValueError:
            return f"无效 IP/网段: {value}"
        return None
    if group_type == "domain":
        if not _DOMAIN_RE.match(value):
            return f"无效域名: {value}"
        return None
    return None  # geosite / geoip 仅要求非空字符串


def _normalize_items(group_type: str, items: list[Any]) -> list[Any]:
    """条目格式校验 + 组内去重（保持顺序）；非法条目抛 ValueError。"""
    out: list[Any] = []
    seen: set[str] = set()
    for entry in items or []:
        err = _entry_error(group_type, entry)
        if err:
            raise ValueError(err)
        key = (
            entry
            if isinstance(entry, str)
            else json.dumps(entry, ensure_ascii=False, sort_keys=True)
        )
        if key in seen:
            continue
        seen.add(key)
        out.append(entry)
    return out


async def _object_group_references(session: AsyncSession) -> dict[int, list[str]]:
    """统计每个对象组被哪些客户端订阅（subscribed_object_group_ids 为 JSON 数组）。"""
    refs: dict[int, list[str]] = {}
    rows = (
        await session.execute(
            select(ClientDevice.id, ClientDevice.name, ClientDevice.subscribed_object_group_ids)
        )
    ).all()
    for device_id, name, raw in rows:
        if not raw:
            continue
        try:
            ids = json.loads(raw)
        except (json.JSONDecodeError, TypeError):
            continue
        if not isinstance(ids, list):
            continue
        for gid in ids:
            try:
                gid_int = int(gid)
            except (TypeError, ValueError):
                continue
            refs.setdefault(gid_int, []).append(name or f"#{device_id}")
    return refs


async def _log_op(session: AsyncSession, username: str, action: str, detail: str) -> None:
    session.add(
        OperationLog(
            username=username, action=action, target="object_groups", detail=detail[:512]
        )
    )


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
    refs = await _object_group_references(session)
    out: list[ObjectGroupOut] = []
    for g in rows:
        item = ObjectGroupOut.from_model(g)
        clients = refs.get(g.id, [])
        item.ref_count = len(clients)
        item.ref_clients = clients[:5]
        out.append(item)
    return out


@admin_router.post("/groups")
async def admin_create_group(
    body: ObjectGroupIn,
    session: AsyncSession = Depends(get_session),
) -> ObjectGroupOut:
    body.validate()
    try:
        items = _normalize_items(body.group_type, body.items)
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc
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
        items_json=json.dumps(items, ensure_ascii=False),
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
    operator: str = "admin",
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
    await _log_op(
        session,
        operator,
        "export_object_groups",
        f"rows={len(rows)} include_disabled={include_disabled}",
    )
    await session.commit()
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
    operator: str = "admin",
) -> dict[str, Any]:
    """按模板 CSV 批量导入；同名默认跳过，可选覆盖更新；dry_run=true 仅预校验不写库。"""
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
            items = _normalize_items(group_type, _parse_items_text(group_type, items_text))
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
                updated += 1
                if not body.dry_run:
                    existing.group_type = group_type
                    existing.description = description
                    existing.is_enabled = is_enabled
                    if existing.items_json != items_json:
                        existing.version = int(existing.version or 0) + 1
                    existing.items_json = items_json
                    existing.updated_at = now
                    session.add(existing)
                    await session.commit()
            else:
                created += 1
                if not body.dry_run:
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
                    await session.commit()
        except Exception as exc:  # 单行失败不影响其他行
            await session.rollback()
            errors.append({"line": line_no, "name": name, "message": str(exc)})

    if not body.dry_run:
        await _log_op(
            session,
            operator,
            "import_object_groups",
            f"created={created} updated={updated} skipped={skipped} "
            f"errors={len(errors)} duplicate={body.duplicate}",
        )
        await session.commit()
    return {
        "created": created,
        "updated": updated,
        "skipped": skipped,
        "errors": errors,
        "dry_run": body.dry_run,
    }


@admin_router.post("/groups/batch")
async def admin_batch_groups(
    body: ObjectGroupBatchIn,
    session: AsyncSession = Depends(get_session),
    operator: str = "admin",
) -> dict[str, Any]:
    """批量启用/禁用/删除对象组。"""
    if body.action not in ("enable", "disable", "delete"):
        raise HTTPException(status_code=400, detail="action 必须是 enable/disable/delete")
    if not body.ids:
        raise HTTPException(status_code=400, detail="ids 不能为空")

    done = 0
    errors: list[dict[str, Any]] = []
    now = dt.datetime.now(dt.timezone.utc)
    for gid in body.ids:
        g = await session.get(ObjectGroup, gid)
        if not g:
            errors.append({"id": gid, "message": "对象组不存在"})
            continue
        if body.action == "delete":
            await session.delete(g)
        else:
            g.is_enabled = body.action == "enable"
            g.version = int(g.version or 0) + 1
            g.updated_at = now
            session.add(g)
        done += 1
    await session.commit()
    await _log_op(
        session,
        operator,
        "batch_object_groups",
        f"action={body.action} ids={body.ids} done={done} errors={len(errors)}",
    )
    await session.commit()
    return {"done": done, "errors": errors}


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
        try:
            normalized = _normalize_items(body.group_type or g.group_type, body.items)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc
        new_json = json.dumps(normalized, ensure_ascii=False)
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
