"""Runtime OTA artifact storage and admin/client download APIs."""
from __future__ import annotations

import hashlib
import json
import logging
import re
import uuid
from pathlib import Path
from typing import Any

from fastapi import APIRouter, Depends, File, Form, Header, HTTPException, Query, UploadFile
from fastapi.responses import FileResponse
from pydantic import BaseModel, Field
from sqlalchemy import select
from sqlalchemy.exc import IntegrityError
from sqlalchemy.ext.asyncio import AsyncSession

from .auth_deps import get_current_user, require_action
from .db import get_session
from .models import ClientDevice, PlatformUser, RuntimeArtifact
from .permissions import role_allows
from .schemas import (
    ClientDeviceDetailOut,
    ClientDeviceUpgradeIn,
    RuntimeArtifactMetaOut,
    RuntimeArtifactOut,
    RuntimeArtifactUpdateIn,
)
from .server_url_util import public_server_urls_for_role
from .settings import settings
from .timeutil import utc_now

logger = logging.getLogger(__name__)

admin_router = APIRouter(prefix="/admin/artifacts", tags=["artifacts"])
# Client artifact routes are mounted under /clients in clients.py helpers.

# Keep in sync with upload_artifact size check and web-ui nginx client_max_body_size.
MAX_ARTIFACT_BYTES = 512 * 1024 * 1024


def artifacts_root() -> Path:
    root = Path(settings.artifacts_dir)
    root.mkdir(parents=True, exist_ok=True)
    return root


def _artifact_to_out(row: RuntimeArtifact) -> RuntimeArtifactOut:
    return RuntimeArtifactOut(
        id=row.id,
        version=row.version,
        arch=row.arch,
        filename=row.filename,
        sha256=row.sha256,
        size_bytes=row.size_bytes or 0,
        kind=row.kind or "runtime",
        product_version=row.product_version,
        release_tag=row.release_tag,
        channel=row.channel or "stable",
        requires_base=row.requires_base,
        notes=row.notes,
        is_enabled=bool(row.is_enabled),
        created_by=row.created_by or "admin",
        created_at=row.created_at,
    )


def _guess_arch(filename: str, explicit: str | None) -> str:
    if explicit:
        a = explicit.strip().lower()
        if a in ("amd64", "x86_64", "x64"):
            return "amd64"
        if a in ("arm64", "aarch64"):
            return "arm64"
        raise HTTPException(400, f"unsupported arch: {explicit}")
    name = filename.lower()
    if "arm64" in name or "aarch64" in name:
        return "arm64"
    if "amd64" in name or "x86_64" in name:
        return "amd64"
    raise HTTPException(400, "cannot detect arch from filename; pass arch=amd64|arm64")


def _sanitize_version(version: str) -> str:
    v = version.strip()
    if not v or len(v) > 64:
        raise HTTPException(400, "invalid version")
    if not re.match(r"^[\w.\-+]+$", v):
        raise HTTPException(400, "version contains invalid characters")
    return v


async def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


@admin_router.get("", response_model=list[RuntimeArtifactOut], dependencies=[Depends(require_action("read"))])
async def list_artifacts(
    session: AsyncSession = Depends(get_session),
    arch: str | None = Query(None),
    kind: str | None = Query(None),
    enabled_only: bool = Query(False),
) -> list[RuntimeArtifactOut]:
    stmt = select(RuntimeArtifact).order_by(RuntimeArtifact.id.desc())
    if arch:
        stmt = stmt.where(RuntimeArtifact.arch == arch.strip().lower())
    if kind:
        stmt = stmt.where(RuntimeArtifact.kind == kind.strip().lower())
    if enabled_only:
        stmt = stmt.where(RuntimeArtifact.is_enabled.is_(True))
    rows = (await session.execute(stmt)).scalars().all()
    return [_artifact_to_out(r) for r in rows]


@admin_router.get("/meta", response_model=RuntimeArtifactMetaOut, dependencies=[Depends(require_action("read"))])
async def artifacts_meta() -> RuntimeArtifactMetaOut:
    """Expose configured storage directory for admin UI (not per-upload editable)."""
    return RuntimeArtifactMetaOut(
        storage_dir=str(artifacts_root()),
        max_size_bytes=MAX_ARTIFACT_BYTES,
    )


@admin_router.post("", response_model=RuntimeArtifactOut, dependencies=[Depends(require_action("write_safe"))])
async def upload_artifact(
    file: UploadFile = File(...),
    version: str = Form(...),
    arch: str | None = Form(None),
    kind: str = Form("runtime"),
    product_version: str | None = Form(None),
    release_tag: str | None = Form(None),
    channel: str = Form("stable"),
    requires_base: str | None = Form(None),
    notes: str | None = Form(None),
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> RuntimeArtifactOut:
    filename = (file.filename or "package.tar.gz").strip()
    kind_norm = (kind or "runtime").strip().lower()
    if kind_norm not in ("runtime", "firmware", "base"):
        raise HTTPException(400, "kind must be runtime | firmware | base")
    allowed_ext = (
        (".tar.gz", ".tgz")
        if kind_norm == "runtime"
        else (".tar.gz", ".tgz", ".img", ".img.gz", ".bin")
    )
    if not filename.lower().endswith(allowed_ext):
        raise HTTPException(
            400,
            "runtime 只接受 .tar.gz/.tgz；firmware/base 还接受 .img/.img.gz/.bin",
        )
    chan = (channel or "stable").strip().lower()
    if chan not in ("stable", "beta", "lab"):
        raise HTTPException(400, "channel must be stable | beta | lab")
    ver = _sanitize_version(version)
    arch_norm = _guess_arch(filename, arch)
    product_ver = _sanitize_version(product_version) if product_version else None
    release = _sanitize_version(release_tag) if release_tag else None
    min_base = _sanitize_version(requires_base) if requires_base else None

    root = artifacts_root()
    suffix = Path(filename).suffix.lower()
    if filename.lower().endswith(".img.gz"):
        suffix = ".img.gz"
    storage_name = f"{ver}_{arch_norm}_{uuid.uuid4().hex[:10]}{suffix}"
    dest = root / storage_name
    size = 0
    try:
        with dest.open("wb") as out:
            while True:
                chunk = await file.read(1024 * 1024)
                if not chunk:
                    break
                size += len(chunk)
                if size > MAX_ARTIFACT_BYTES:
                    raise HTTPException(400, "artifact too large (max 512MB)")
                out.write(chunk)
        digest = await sha256_file(dest)
    except HTTPException:
        dest.unlink(missing_ok=True)
        raise
    except Exception as exc:
        dest.unlink(missing_ok=True)
        raise HTTPException(500, f"failed to store artifact: {exc}") from exc

    row = RuntimeArtifact(
        version=ver,
        arch=arch_norm,
        filename=filename,
        sha256=digest,
        size_bytes=size,
        storage_name=storage_name,
        kind=kind_norm,
        product_version=product_ver,
        release_tag=release,
        channel=chan,
        requires_base=min_base,
        notes=(notes or "").strip() or None,
        is_enabled=True,
        created_by=operator.username,
        created_at=utc_now(),
    )
    session.add(row)
    try:
        await session.commit()
    except IntegrityError as exc:
        await session.rollback()
        dest.unlink(missing_ok=True)
        raise HTTPException(409, f"artifact version+arch already exists: {ver}/{arch_norm}") from exc
    await session.refresh(row)
    return _artifact_to_out(row)


class ArtifactBatchIn(BaseModel):
    action: str  # enable / disable / delete
    ids: list[int] = Field(default_factory=list)


@admin_router.post("/batch", dependencies=[Depends(require_action("write_safe"))])
async def batch_artifacts(
    body: ArtifactBatchIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """批量启用/停用/删除制品；删除需 delete 权限。"""
    if body.action not in ("enable", "disable", "delete"):
        raise HTTPException(400, "action must be enable | disable | delete")
    if not body.ids:
        raise HTTPException(400, "ids required")
    if body.action == "delete" and not role_allows(operator.role, "delete"):
        raise HTTPException(403, "permission denied")

    done = 0
    errors: list[dict[str, Any]] = []
    paths: list[Path] = []
    for aid in body.ids:
        row = await session.get(RuntimeArtifact, aid)
        if not row:
            errors.append({"id": aid, "message": "制品不存在"})
            continue
        if body.action == "delete":
            paths.append(artifacts_root() / row.storage_name)
            await session.delete(row)
        else:
            row.is_enabled = body.action == "enable"
            session.add(row)
        done += 1
    await session.commit()
    for p in paths:
        p.unlink(missing_ok=True)
    return {"done": done, "errors": errors}


@admin_router.patch("/{artifact_id}", response_model=RuntimeArtifactOut, dependencies=[Depends(require_action("write_safe"))])
async def update_artifact(
    artifact_id: int,
    body: RuntimeArtifactUpdateIn,
    session: AsyncSession = Depends(get_session),
) -> RuntimeArtifactOut:
    row = await session.get(RuntimeArtifact, artifact_id)
    if not row:
        raise HTTPException(404, "artifact not found")
    data = body.model_dump(exclude_unset=True)
    for k, v in data.items():
        setattr(row, k, v)
    session.add(row)
    await session.commit()
    await session.refresh(row)
    return _artifact_to_out(row)


@admin_router.delete("/{artifact_id}", dependencies=[Depends(require_action("delete"))])
async def delete_artifact(
    artifact_id: int,
    session: AsyncSession = Depends(get_session),
) -> dict[str, bool]:
    row = await session.get(RuntimeArtifact, artifact_id)
    if not row:
        raise HTTPException(404, "artifact not found")
    path = artifacts_root() / row.storage_name
    await session.delete(row)
    await session.commit()
    path.unlink(missing_ok=True)
    return {"ok": True}


@admin_router.get("/{artifact_id}/download", dependencies=[Depends(require_action("read"))])
async def admin_download_artifact(
    artifact_id: int,
    session: AsyncSession = Depends(get_session),
) -> FileResponse:
    row = await session.get(RuntimeArtifact, artifact_id)
    if not row:
        raise HTTPException(404, "artifact not found")
    path = artifacts_root() / row.storage_name
    if not path.is_file():
        raise HTTPException(404, "artifact file missing on disk")
    return FileResponse(path, filename=row.filename, media_type="application/gzip")


def build_upgrade_command(
    artifact: RuntimeArtifact, request_id: str, base_url: str = ""
) -> dict[str, Any]:
    # OTA 下载地址必须与盒子心跳同源：用 platform_public_urls 的 client 角色地址
    # （DB 单一事实源），DB 未配置时由 public_server_urls_for_role 回退 legacy env。
    base = (base_url or "").rstrip("/")
    return {
        "action": "runtime_upgrade",
        "requestId": request_id,
        "artifactId": artifact.id,
        "version": artifact.version,
        "arch": artifact.arch,
        "sha256": artifact.sha256,
        "filename": artifact.filename,
        "downloadPath": f"/clients/artifacts/{artifact.id}/download",
        "downloadUrl": f"{base}/clients/artifacts/{artifact.id}/download" if base else "",
    }


async def queue_device_upgrade(
    session: AsyncSession,
    device: ClientDevice,
    artifact: RuntimeArtifact,
    operator: str,
) -> ClientDevice:
    if not artifact.is_enabled:
        raise HTTPException(400, "artifact is disabled")
    request_id = str(uuid.uuid4())
    base_urls = await public_server_urls_for_role(session, "client")
    base_url = base_urls[0] if base_urls else ""
    cmd = build_upgrade_command(artifact, request_id, base_url)
    device.pending_device_command_json = json.dumps(cmd, ensure_ascii=False)
    device.last_upgrade_json = json.dumps(
        {
            "status": "queued",
            "version": artifact.version,
            "artifact_id": artifact.id,
            "request_id": request_id,
            "message": f"queued by {operator}",
            "at": utc_now().isoformat(),
        },
        ensure_ascii=False,
    )
    session.add(device)
    return device
