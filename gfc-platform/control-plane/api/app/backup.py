from __future__ import annotations

import asyncio
import datetime as dt
import json
import os
import re
import socket
from pathlib import Path
from typing import Any

from fastapi import APIRouter, Depends, HTTPException
from fastapi.responses import FileResponse
from pydantic import BaseModel

from .auth_deps import get_current_user, require_admin
from .settings import settings

# 备份 / 还原均为高敏感运维操作，整个路由限管理员。
router = APIRouter(
    prefix="/admin/backups",
    tags=["admin-backups"],
    dependencies=[Depends(get_current_user), Depends(require_admin)],
)

ARCHIVE_RE = re.compile(r"^gfc-backup-\d{8}-\d{6}\.tar\.gz$")


def _backup_root() -> Path:
    return Path(settings.backup_dir)


def _run_dir() -> Path:
    d = _backup_root() / ".run"
    d.mkdir(parents=True, exist_ok=True)
    return d


def _task_file(task_id: str) -> Path:
    return _run_dir() / f"{task_id}.json"


def _log_file(task_id: str) -> Path:
    return _run_dir() / f"{task_id}.log"


def _write_task(task_id: str, data: dict[str, Any]) -> None:
    _task_file(task_id).write_text(json.dumps(data, ensure_ascii=False, default=str))


def _read_task(task_id: str) -> dict[str, Any] | None:
    p = _task_file(task_id)
    if not p.is_file():
        return None
    try:
        return json.loads(p.read_text())
    except Exception:
        return None


def _tail_log(task_id: str, chars: int = 4000) -> str:
    p = _log_file(task_id)
    if not p.is_file():
        return ""
    try:
        return p.read_text(errors="ignore")[-chars:]
    except Exception:
        return ""


def _safe_archive_path(filename: str) -> Path:
    """校验归档文件名（白名单正则 + 解析后必须在备份目录内，防路径穿越）。"""
    if not ARCHIVE_RE.match(filename):
        raise HTTPException(400, "invalid backup filename")
    base = _backup_root().resolve()
    target = (base / filename).resolve()
    try:
        target.relative_to(base)
    except ValueError:
        raise HTTPException(400, "invalid backup filename")
    if not target.is_file():
        raise HTTPException(404, "backup not found")
    return target


async def _current_api_image() -> str:
    """通过 docker.sock 反查当前 API 容器使用的镜像，供还原旁车复用。"""
    cid = socket.gethostname()
    proc = await asyncio.create_subprocess_exec(
        "docker", "inspect", "--format", "{{.Config.Image}}", cid,
        stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE,
    )
    out, err = await proc.communicate()
    if proc.returncode != 0:
        raise HTTPException(500, f"cannot resolve api image: {err.decode(errors='ignore').strip()}")
    image = out.decode().strip()
    if not image:
        raise HTTPException(500, "cannot resolve api image")
    return image


class BackupTriggerIn(BaseModel):
    full: bool = False


@router.get("")
async def list_backups() -> dict[str, Any]:
    base = _backup_root()
    base.mkdir(parents=True, exist_ok=True)
    archives: list[dict[str, Any]] = []
    for p in sorted(base.glob("gfc-backup-*.tar.gz"), reverse=True):
        if not p.is_file():
            continue
        st = p.stat()
        archives.append({
            "filename": p.name,
            "size": st.st_size,
            "modified_at": dt.datetime.fromtimestamp(st.st_mtime, dt.timezone.utc).isoformat(),
            "has_sha256": (base / (p.name + ".sha256")).is_file(),
        })
    last: dict[str, Any] | None = None
    lp = base / "last.json"
    if lp.is_file():
        try:
            last = json.loads(lp.read_text())
        except Exception:
            last = None
    running: list[dict[str, Any]] = []
    for tp in _run_dir().glob("*.json"):
        t = _read_task(tp.stem)
        if t and t.get("status") == "running":
            running.append({"id": t.get("id"), "type": t.get("type"), "archive": t.get("archive")})
    return {"archives": archives, "last": last, "running": running}


@router.post("")
async def trigger_backup(body: BackupTriggerIn) -> dict[str, Any]:
    task_id = dt.datetime.now().strftime("backup-%Y%m%d-%H%M%S")
    _write_task(task_id, {
        "id": task_id, "type": "backup", "status": "running",
        "started_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        "full": body.full,
    })
    log_f = open(_log_file(task_id), "ab")
    env = dict(os.environ)
    env["BACKUP_ROOT"] = settings.backup_dir
    if body.full:
        env["FULL"] = "1"
    script = Path(settings.backup_script_dir) / "backup.sh"
    if not script.is_file():
        log_f.close()
        _write_task(task_id, {
            **(_read_task(task_id) or {}),
            "status": "failed", "error": f"backup.sh not found at {script}",
            "finished_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        })
        raise HTTPException(500, f"backup.sh not found at {script}")
    proc = await asyncio.create_subprocess_exec(
        "bash", str(script),
        stdout=log_f, stderr=asyncio.subprocess.STDOUT, env=env,
    )

    async def _wait() -> None:
        rc = await proc.wait()
        log_f.close()
        task = _read_task(task_id) or {}
        task.update({
            "status": "success" if rc == 0 else "failed",
            "returncode": rc,
            "finished_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        })
        _write_task(task_id, task)

    asyncio.create_task(_wait())
    return {"task_id": task_id, "status": "running"}


@router.get("/tasks/{task_id}")
async def get_task(task_id: str) -> dict[str, Any]:
    t = _read_task(task_id)
    if not t:
        raise HTTPException(404, "task not found")
    t["log_tail"] = _tail_log(task_id)
    return t


@router.get("/{filename}")
async def download_backup(filename: str) -> FileResponse:
    target = _safe_archive_path(filename)
    return FileResponse(str(target), filename=filename, media_type="application/gzip")


@router.post("/{filename}/restore")
async def trigger_restore(filename: str) -> dict[str, Any]:
    target = _safe_archive_path(filename)
    image = await _current_api_image()
    task_id = dt.datetime.now().strftime("restore-%Y%m%d-%H%M%S")
    _write_task(task_id, {
        "id": task_id, "type": "restore", "status": "running",
        "started_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        "archive": filename,
    })
    log_f = open(_log_file(task_id), "ab")
    runner = Path(settings.backup_script_dir) / "restore-runner.py"
    # 还原会 stop/up api 容器，当前进程无法存活到结束，故用旁车容器执行并由其写最终状态。
    cmd = [
        "docker", "run", "--rm", "--network", "host",
        "-v", "/var/run/docker.sock:/var/run/docker.sock",
        "-v", f"{settings.backup_dir}:{settings.backup_dir}",
        "-v", "/opt/sip-proxy/gfc-platform:/opt/sip-proxy/gfc-platform:ro",
        "-e", "GFC_RESTORE_CONFIRM=1",
        "-e", f"BACKUP_ROOT={settings.backup_dir}",
        image, "python", str(runner), task_id, str(target),
    ]
    proc = await asyncio.create_subprocess_exec(
        *cmd, stdout=log_f, stderr=asyncio.subprocess.STDOUT,
    )

    async def _watch() -> None:
        # 仅记录旁车启动即失败的情况；正常还原中本进程会随 api 停止而终止，
        # 最终状态由旁车内 restore-runner.py 写入。
        rc = await proc.wait()
        log_f.close()
        if rc != 0:
            task = _read_task(task_id) or {}
            if task.get("status") == "running":
                task.update({
                    "status": "failed", "returncode": rc,
                    "finished_at": dt.datetime.now(dt.timezone.utc).isoformat(),
                })
                _write_task(task_id, task)

    asyncio.create_task(_watch())
    return {"task_id": task_id, "status": "running"}
