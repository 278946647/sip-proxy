#!/usr/bin/env python3
"""还原旁车执行器。

API 容器触发还原时会 `docker run` 启动一个旁车（复用 api 镜像），在旁车里跑
restore.sh。因为 restore.sh 会 stop/up api 容器，api 进程无法存活到结束，
所以由本脚本（在旁车内）把最终状态写回共享的备份目录，供 api 恢复后前端轮询。

用法: python restore-runner.py <task_id> <archive_path>
"""
import datetime as dt
import json
import subprocess
import sys
from pathlib import Path

TASK_ID = sys.argv[1]
ARCHIVE = sys.argv[2]
BACKUP_DIR = Path("/var/lib/gfc/backups")
RUN_DIR = BACKUP_DIR / ".run"
RUN_DIR.mkdir(parents=True, exist_ok=True)
STATUS_FILE = RUN_DIR / f"{TASK_ID}.json"
LOG_FILE = RUN_DIR / f"{TASK_ID}.log"
RESTORE_SH = "/opt/sip-proxy/gfc-platform/deploy/control/restore.sh"


def write_status(status: str, **extra: object) -> None:
    data = {
        "id": TASK_ID,
        "type": "restore",
        "status": status,
        "archive": ARCHIVE,
        "finished_at": dt.datetime.now(dt.timezone.utc).isoformat(),
    }
    data.update(extra)
    STATUS_FILE.write_text(json.dumps(data, ensure_ascii=False))


def main() -> int:
    with open(LOG_FILE, "ab") as lf:
        lf.write(f"=== restore-runner start: {ARCHIVE} ===\n".encode())
        lf.flush()
        proc = subprocess.run(
            ["bash", RESTORE_SH, ARCHIVE],
            stdout=lf, stderr=subprocess.STDOUT,
        )
    write_status("success" if proc.returncode == 0 else "failed", returncode=proc.returncode)
    return proc.returncode


if __name__ == "__main__":
    sys.exit(main())
