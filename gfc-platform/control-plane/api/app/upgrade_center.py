"""固件/运行时升级中心：版本矩阵、升级路径推演、按路径下发。

两段式模型：
- 制品仓库（RuntimeArtifact）：runtime 可 OTA、firmware 整机镜像、base 底包。
- 版本矩阵（VersionRelease）：由 docs/releases/VERSION_MATRIX.json 导入，
  平台可覆盖 status / channels / requires_base / is_recommended。

平台是唯一事实源：路径推演只在这里计算，盒子通过 /clients/me/upgrade-plan 拉取。
"""
from __future__ import annotations

import json
import logging
import re
from pathlib import Path
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Query
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from .artifacts import queue_device_upgrade
from .auth_deps import get_current_user, require_action
from .db import get_session
from .models import ClientDevice, PlatformUser, RuntimeArtifact, VersionRelease
from .schemas import (
    UpgradePlanOut,
    UpgradePlanStepOut,
    VersionReleaseOut,
    VersionReleaseUpdateIn,
)
from .timeutil import utc_now

logger = logging.getLogger(__name__)

admin_router = APIRouter(prefix="/admin/upgrade", tags=["upgrade-center"])

# 随镜像打包的矩阵种子；发版权威仍是仓库 docs/releases/VERSION_MATRIX.json。
MATRIX_SEED = Path(__file__).resolve().parent / "data" / "version_matrix.json"

_VER_RE = re.compile(r"^v?(\d+)\.(\d+)\.(\d+)(?:-r(\d+))?(?:[-+].*)?$")


def parse_version(v: str | None) -> tuple[int, int, int] | None:
    if not v:
        return None
    m = _VER_RE.match(str(v).strip())
    if not m:
        return None
    return int(m.group(1)), int(m.group(2)), int(m.group(3))


def norm_version(v: str | None) -> str | None:
    parsed = parse_version(v)
    if not parsed:
        return None
    return ".".join(str(x) for x in parsed)


def _release_to_out(row: VersionRelease) -> VersionReleaseOut:
    def load(raw: str | None) -> dict[str, Any]:
        if not raw:
            return {}
        try:
            data = json.loads(raw)
        except json.JSONDecodeError:
            return {}
        return data if isinstance(data, dict) else {}

    return VersionReleaseOut(
        id=row.id,
        version=row.version,
        status=row.status,
        git_tag=row.git_tag,
        released=row.released,
        components=load(row.components_json),
        floors=load(row.floors_json),
        upgrade_path=load(row.upgrade_path_json),
        channels=load(row.channels_json),
        requires_base=row.requires_base,
        is_recommended=bool(row.is_recommended),
        source=row.source,
        notes=row.notes,
        updated_at=row.updated_at,
        updated_by=row.updated_by,
    )


async def ensure_seed(session: AsyncSession) -> None:
    """首次启动时用打包的矩阵种子填充，避免平台空白。"""
    exists = (
        await session.execute(select(VersionRelease.id).limit(1))
    ).scalars().first()
    if exists or not MATRIX_SEED.is_file():
        return
    try:
        data = json.loads(MATRIX_SEED.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        logger.exception("upgrade-center: matrix seed unreadable")
        return
    await _import_matrix(session, data, "system")


async def _import_matrix(
    session: AsyncSession, data: dict[str, Any], operator: str
) -> int:
    releases = data.get("releases")
    if not isinstance(releases, list):
        raise HTTPException(400, "matrix JSON must contain a releases array")
    existing = {
        row.version: row
        for row in (await session.execute(select(VersionRelease))).scalars().all()
    }
    changed = 0
    for item in releases:
        if not isinstance(item, dict):
            continue
        version = norm_version(str(item.get("version") or ""))
        if not version:
            continue
        row = existing.get(version)
        if row is None:
            row = VersionRelease(version=version, source="imported")
            session.add(row)
        # 平台手工覆盖过的行：保留运营字段，只刷新矩阵事实字段。
        manual = row.source == "manual"
        if not manual:
            row.status = str(item.get("status") or "supported")
        row.git_tag = item.get("git_tag") or row.git_tag
        row.released = item.get("released") or row.released
        row.components_json = json.dumps(
            item.get("components") or {}, ensure_ascii=False
        )
        row.floors_json = json.dumps(item.get("floors") or {}, ensure_ascii=False)
        row.upgrade_path_json = json.dumps(
            item.get("upgrade_path") or {}, ensure_ascii=False
        )
        row.channels_json = json.dumps(
            item.get("channels") or {}, ensure_ascii=False
        )
        row.updated_at = utc_now()
        row.updated_by = operator
        changed += 1
    await session.commit()
    return changed


async def _load_artifacts(
    session: AsyncSession, arch: str | None
) -> list[dict[str, Any]]:
    stmt = select(RuntimeArtifact).where(RuntimeArtifact.is_enabled.is_(True))
    if arch:
        stmt = stmt.where(RuntimeArtifact.arch == arch)
    rows = (await session.execute(stmt)).scalars().all()
    return [
        {
            "id": r.id,
            "version": r.version,
            "product_version": r.product_version,
            "kind": r.kind or "runtime",
            "arch": r.arch,
            "channel": r.channel or "stable",
            "requires_base": r.requires_base,
        }
        for r in rows
    ]


def _pick_artifact(
    artifacts: list[dict[str, Any]],
    version: str,
    channel: str | None,
    kind: str = "runtime",
) -> dict[str, Any] | None:
    def score(a: dict[str, Any]) -> tuple[int, int, int]:
        pv = a.get("product_version") or ""
        build = a.get("version") or ""
        match = 2 if pv == version else (1 if build == version else 0)
        chan = 1 if channel and a.get("channel") == channel else 0
        return match, chan, a["id"]

    cands = [a for a in artifacts if a.get("kind") == kind]
    if not cands:
        return None
    best = max(cands, key=score)
    return best if score(best)[0] > 0 else None


def _walk_path(
    releases: dict[str, dict[str, Any]], start: str, target: str
) -> list[str] | None:
    """返回从 start 到 target 必须经过的版本序列（不含 start）。

    规则：同 Major 直达；跨 Major 必须经过目标版本 upgrade_path.bridge。
    """
    seq: list[str] = []

    def walk(a: str, b: str, depth: int) -> bool:
        if depth > 8:
            return False
        pa, pb = parse_version(a), parse_version(b)
        if not pa or not pb or pa >= pb:
            return False
        if pa[0] == pb[0]:
            seq.append(b)
            return True
        row = releases.get(b)
        if not row:
            return False
        bridge = norm_version((row.get("upgrade_path") or {}).get("bridge"))
        if not bridge:
            return False
        if bridge == a:
            seq.append(b)
            return True
        if not walk(a, bridge, depth + 1):
            return False
        seq.append(b)
        return True

    return seq if walk(start, target, 0) else None


def build_plan(
    releases: dict[str, dict[str, Any]],
    artifacts: list[dict[str, Any]],
    from_version: str | None,
    to_version: str | None,
    base_version: str | None,
    arch: str | None,
    channel: str | None = None,
) -> UpgradePlanOut:
    src = norm_version(from_version)
    dst = norm_version(to_version)
    if not src:
        return UpgradePlanOut(
            from_version=from_version or "",
            to_version=to_version or "",
            allowed=False,
            reason="无法识别当前版本（需形如 2.1.0 或 2.1.0-r1）",
            base_version=base_version,
            arch=arch,
        )
    if not dst:
        return UpgradePlanOut(
            from_version=src,
            to_version=to_version or "",
            allowed=False,
            reason="目标版本格式不合法",
            base_version=base_version,
            arch=arch,
        )
    if src == dst:
        return UpgradePlanOut(
            from_version=src,
            to_version=dst,
            allowed=True,
            reason="已是最新目标版本",
            base_version=base_version,
            arch=arch,
        )
    if parse_version(src) > parse_version(dst):
        return UpgradePlanOut(
            from_version=src,
            to_version=dst,
            allowed=False,
            reason="不支持降级；如确需回退请走固件/人工流程",
            base_version=base_version,
            arch=arch,
        )

    target_row = releases.get(dst)
    if not target_row:
        return UpgradePlanOut(
            from_version=src,
            to_version=dst,
            allowed=False,
            reason=f"目标版本 {dst} 不在版本矩阵中，先在「版本矩阵」导入或添加",
            base_version=base_version,
            arch=arch,
        )
    if target_row.get("status") == "eol":
        return UpgradePlanOut(
            from_version=src,
            to_version=dst,
            allowed=False,
            reason=f"目标版本 {dst} 已 EOL",
            base_version=base_version,
            arch=arch,
        )
    if target_row.get("status") == "planned":
        return UpgradePlanOut(
            from_version=src,
            to_version=dst,
            allowed=False,
            reason=f"目标版本 {dst} 尚未发布（planned）",
            base_version=base_version,
            arch=arch,
        )
    if target_row.get("status") == "archived":
        return UpgradePlanOut(
            from_version=src,
            to_version=dst,
            allowed=False,
            reason=f"目标版本 {dst} 已归档（archived），不再作为升级目标；如需启用请在版本矩阵中恢复为 supported/current",
            base_version=base_version,
            arch=arch,
        )

    seq = _walk_path(releases, src, dst)
    if seq is None:
        path = target_row.get("upgrade_path") or {}
        bridge = path.get("bridge")
        doc = path.get("migration_doc")
        hint = []
        if bridge:
            hint.append(f"需先升级到桥接版本 {bridge}")
        if doc:
            hint.append(f"迁移文档 {doc}")
        return UpgradePlanOut(
            from_version=src,
            to_version=dst,
            allowed=False,
            reason="跨大版本不能直跳；" + ("；".join(hint) if hint else "矩阵未配置 bridge/migration_doc"),
            base_version=base_version,
            arch=arch,
        )

    base = parse_version(base_version)
    steps: list[UpgradePlanStepOut] = []
    prev = src
    for hop in seq:
        row = releases.get(hop) or {}
        channels = row.get("channels") or {}
        runtime_art = _pick_artifact(artifacts, hop, channel, "runtime")
        firmware_art = _pick_artifact(artifacts, hop, channel, "firmware")
        requires_base = norm_version(row.get("requires_base")) or norm_version(
            (runtime_art or {}).get("requires_base")
        )
        base_too_old = bool(
            requires_base and base and base < (parse_version(requires_base) or base)
        )
        firmware_by_channel = str(channels.get("client_runtime") or "ota") != "ota"

        if base_too_old:
            mode = "firmware"
            reason = f"底包 {base_version} 低于要求 {requires_base}，必须先刷固件"
        elif firmware_by_channel:
            mode = "firmware"
            reason = "该版本客户端通道为固件，需整机刷新"
        elif runtime_art is None:
            mode = "manual"
            reason = "缺少对应架构的 runtime 制品，请先上传"
        else:
            mode = "ota"
            reason = "同 Major 直升（或不跨底的路径段）"

        if requires_base and not base_version:
            reason = (reason or "") + "；设备未上报底包版本，建议先确认"
        prev_major = parse_version(prev)
        hop_major = parse_version(hop)
        if prev_major and hop_major and prev_major[0] != hop_major[0]:
            reason = f"跨 Major：经桥接版本 {prev} 跳转"

        steps.append(
            UpgradePlanStepOut(
                from_version=prev,
                to_version=hop,
                mode=mode,
                artifact_id=(runtime_art or {}).get("id") if mode == "ota" else None,
                requires_base=base_too_old or bool(requires_base),
                firmware_artifact_id=(firmware_art or {}).get("id"),
                firmware_download_path=(
                    f"/clients/artifacts/{firmware_art['id']}/download"
                    if firmware_art
                    else None
                ),
                reason=reason,
            )
        )
        prev = hop

    return UpgradePlanOut(
        from_version=src,
        to_version=dst,
        allowed=True,
        steps=steps,
        firmware_required=any(s.mode == "firmware" for s in steps),
        base_version=base_version,
        arch=arch,
    )


def _release_rows_to_map(rows: list[VersionRelease]) -> dict[str, dict[str, Any]]:
    out: dict[str, dict[str, Any]] = {}
    for row in rows:
        def load(raw: str | None) -> dict[str, Any]:
            try:
                return json.loads(raw) if raw else {}
            except json.JSONDecodeError:
                return {}

        out[row.version] = {
            "status": row.status,
            "requires_base": row.requires_base,
            "upgrade_path": load(row.upgrade_path_json),
            "channels": load(row.channels_json),
            "floors": load(row.floors_json),
            "is_recommended": bool(row.is_recommended),
            "released": row.released,
        }
    return out


async def recommend_for_device(
    session: AsyncSession, device: ClientDevice
) -> str | None:
    """按矩阵 + 设备架构给出推荐目标版本（同 Major 优先，推荐标记优先）。"""
    await ensure_seed(session)
    rows = (await session.execute(select(VersionRelease))).scalars().all()
    if not rows:
        return None
    cur = parse_version(device.agent_version)
    arch = device.device_arch
    arts = await _load_artifacts(session, arch)
    candidates = []
    for row in rows:
        if row.status in ("eol", "planned"):
            continue
        pv = parse_version(row.version)
        if not pv:
            continue
        if cur and pv[0] != cur[0]:
            # 默认不把设备推向跨 Major（需人工走桥接/固件）
            continue
        if not _pick_artifact(arts, row.version, None, "runtime"):
            continue
        candidates.append(row)
    if not candidates:
        return None
    recommended = [r for r in candidates if r.is_recommended]
    pool = recommended or candidates
    pool.sort(key=lambda r: parse_version(r.version) or (0, 0, 0), reverse=True)
    best = pool[0]
    if cur and parse_version(best.version) == cur:
        return None
    return best.version


async def plan_for_device(
    session: AsyncSession, device: ClientDevice, target_version: str | None
) -> UpgradePlanOut:
    await ensure_seed(session)
    rows = (await session.execute(select(VersionRelease))).scalars().all()
    target = target_version or await recommend_for_device(session, device)
    if not target:
        raise HTTPException(400, "没有可用目标版本（版本矩阵或制品为空）")
    arts = await _load_artifacts(session, device.device_arch)
    return build_plan(
        _release_rows_to_map(rows),
        arts,
        device.agent_version,
        target,
        device.base_version,
        device.device_arch,
    )


async def queue_plan_step(
    session: AsyncSession, device: ClientDevice, target_version: str
) -> dict[str, Any]:
    """按路径排下一步：仅 ota 步可自动排队，其余返回阻塞原因。"""
    plan = await plan_for_device(session, device, target_version)
    if not plan.allowed:
        return {"queued": False, "done": False, "plan": plan.model_dump(), "reason": plan.reason}
    if not plan.steps:
        return {"queued": False, "done": True, "plan": plan.model_dump(), "reason": "已是最新"}
    step = plan.steps[0]
    if step.mode != "ota" or not step.artifact_id:
        return {
            "queued": False,
            "done": False,
            "plan": plan.model_dump(),
            "reason": step.reason or "该步骤不能通过 OTA 完成",
        }
    artifact = await session.get(RuntimeArtifact, step.artifact_id)
    if not artifact:
        raise HTTPException(404, "artifact not found")
    await queue_device_upgrade(session, device, artifact, "platform-plan")
    # 续跑标记：心跳 ack 后继续推下一步（跨 Major / 多步路径）。
    cmd = json.loads(device.pending_device_command_json or "{}")
    cmd["planTarget"] = plan.to_version
    device.pending_device_command_json = json.dumps(cmd, ensure_ascii=False)
    return {
        "queued": True,
        "done": False,
        "plan": plan.model_dump(),
        "reason": None,
    }


@admin_router.get(
    "/releases",
    response_model=list[VersionReleaseOut],
    dependencies=[Depends(require_action("read"))],
)
async def list_releases(session: AsyncSession = Depends(get_session)) -> list[VersionReleaseOut]:
    await ensure_seed(session)
    rows = (await session.execute(select(VersionRelease))).scalars().all()
    rows.sort(key=lambda r: parse_version(r.version) or (0, 0, 0), reverse=True)
    return [_release_to_out(r) for r in rows]


@admin_router.post(
    "/releases/import",
    dependencies=[Depends(require_action("write_safe"))],
)
async def import_matrix(
    body: dict[str, Any],
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """从仓库 docs/releases/VERSION_MATRIX.json 导入（发版权威）。"""
    count = await _import_matrix(session, body, operator.username)
    return {"ok": True, "imported": count}


@admin_router.patch(
    "/releases/{release_id}",
    response_model=VersionReleaseOut,
    dependencies=[Depends(require_action("write_safe"))],
)
async def update_release(
    release_id: int,
    body: VersionReleaseUpdateIn,
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> VersionReleaseOut:
    row = await session.get(VersionRelease, release_id)
    if not row:
        raise HTTPException(404, "release not found")
    data = body.model_dump(exclude_unset=True)
    if "status" in data and data["status"]:
        row.status = data["status"]
    if "channels" in data and data["channels"] is not None:
        row.channels_json = json.dumps(data["channels"], ensure_ascii=False)
    if "requires_base" in data:
        row.requires_base = norm_version(data["requires_base"]) or None
    if "is_recommended" in data and data["is_recommended"] is not None:
        row.is_recommended = bool(data["is_recommended"])
    if "notes" in data:
        row.notes = data["notes"]
    row.source = "manual"
    row.updated_at = utc_now()
    row.updated_by = operator.username
    session.add(row)
    await session.commit()
    await session.refresh(row)
    return _release_to_out(row)


@admin_router.get(
    "/plan",
    response_model=UpgradePlanOut,
    dependencies=[Depends(require_action("read"))],
)
async def plan_generic(
    from_version: str = Query(...),
    to_version: str = Query(...),
    arch: str | None = Query(None),
    base_version: str | None = Query(None),
    channel: str | None = Query(None),
    session: AsyncSession = Depends(get_session),
) -> UpgradePlanOut:
    """路径推演器：手填当前/目标版本即可推演，不依赖设备。"""
    await ensure_seed(session)
    rows = (await session.execute(select(VersionRelease))).scalars().all()
    arts = await _load_artifacts(session, arch)
    return build_plan(
        _release_rows_to_map(rows),
        arts,
        from_version,
        to_version,
        base_version,
        arch,
        channel,
    )


@admin_router.get(
    "/plan/device/{device_id}",
    response_model=UpgradePlanOut,
    dependencies=[Depends(require_action("read"))],
)
async def plan_device(
    device_id: int,
    target_version: str | None = Query(None),
    session: AsyncSession = Depends(get_session),
) -> UpgradePlanOut:
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    return await plan_for_device(session, device, target_version)


@admin_router.post(
    "/plan/device/{device_id}/apply",
    dependencies=[Depends(require_action("write_safe"))],
)
async def apply_plan_device(
    device_id: int,
    body: dict[str, Any],
    session: AsyncSession = Depends(get_session),
    operator: PlatformUser = Depends(get_current_user),
) -> dict[str, Any]:
    """按路径升级：排队首个 ota 步骤；需刷固件时返回计划与镜像下载链接。"""
    device = await session.get(ClientDevice, device_id)
    if not device:
        raise HTTPException(404, "client device not found")
    target = str(body.get("target_version") or "").strip()
    if not target:
        raise HTTPException(400, "target_version required")
    result = await queue_plan_step(session, device, target)
    if not result["queued"] and not result["done"]:
        result["ok"] = False
    else:
        result["ok"] = True
    await session.commit()
    return result
