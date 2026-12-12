#!/usr/bin/env bash
# 控制平台备份：数据库一致性快照 + PKI + 配置 + 反向 SSH；制品默认每周一或 FULL=1 时全量。
# 用法: sudo bash deploy/control/backup.sh
# 可选环境变量:
#   BACKUP_ROOT=/var/lib/gfc/backups     备份目录
#   BACKUP_KEEP_DAYS=14                  保留天数
#   BACKUP_REMOTE=user@host:/backup/gfc  异地同步目标（rsync over ssh）
#   API_CONTAINER=xxx                    指定 API 容器名
#   FULL=1                               全量备份（含制品库）
set -euo pipefail

BACKUP_ROOT="${BACKUP_ROOT:-/var/lib/gfc/backups}"
KEEP_DAYS="${BACKUP_KEEP_DAYS:-14}"
REMOTE="${BACKUP_REMOTE:-}"
COMPOSE_DIR="${COMPOSE_DIR:-/opt/sip-proxy/gfc-platform}"
TS="$(date +%Y%m%d-%H%M%S)"
STAGE="${BACKUP_ROOT}/${TS}"
ARCHIVE="${BACKUP_ROOT}/gfc-backup-${TS}.tar.gz"

container="${API_CONTAINER:-}"
if [[ -z "${container}" ]]; then
  container="$(docker ps --format '{{.Names}}' | grep -m1 'api' || true)"
fi
if [[ -z "${container}" ]]; then
  echo "ERROR: 未找到 API 容器，请用 API_CONTAINER 指定" >&2
  exit 1
fi
echo "==> API 容器: ${container}"

mkdir -p "${STAGE}"
cleanup() { rm -rf "${STAGE}"; }
trap cleanup EXIT

echo "==> 备份数据库（sqlite3 在线一致性快照）"
docker exec "${container}" python - <<'PY'
import sqlite3
src = sqlite3.connect("/data/gfc.db")
dst = sqlite3.connect("/data/.backup-gfc.db")
src.backup(dst)
dst.close()
src.close()
PY
docker cp "${container}:/data/.backup-gfc.db" "${STAGE}/gfc.db"
docker exec "${container}" rm -f /data/.backup-gfc.db

echo "==> 备份平台密钥与反向 SSH 授权"
docker cp "${container}:/data/pki" "${STAGE}/pki" 2>/dev/null || true
docker cp "${container}:/data/reverse-ssh" "${STAGE}/reverse-ssh" 2>/dev/null || true

echo "==> 备份部署配置"
for f in .env docker-compose.yml docker-compose.override.yml; do
  [[ -f "${COMPOSE_DIR}/${f}" ]] && cp -a "${COMPOSE_DIR}/${f}" "${STAGE}/${f}" || true
done

do_artifacts="${FULL:-0}"
if [[ "$(date +%u)" == "1" ]]; then do_artifacts=1; fi
if [[ "${do_artifacts}" == "1" ]]; then
  echo "==> 备份制品库（体积较大）"
  docker cp "${container}:/data/artifacts" "${STAGE}/artifacts" 2>/dev/null || true
fi

echo "==> 打包"
tar -czf "${ARCHIVE}" -C "${BACKUP_ROOT}" "${TS}"
sha256sum "${ARCHIVE}" > "${ARCHIVE}.sha256"
size="$(du -h "${ARCHIVE}" | cut -f1)"

cat > "${BACKUP_ROOT}/last.json" <<JSON
{"time":"$(date -Iseconds)","file":"$(basename "${ARCHIVE}")","size":"${size}","artifacts":${do_artifacts}}
JSON

if [[ -n "${REMOTE}" ]]; then
  echo "==> 异地同步到 ${REMOTE}"
  if command -v rsync >/dev/null 2>&1; then
    rsync -az --timeout=600 "${ARCHIVE}" "${ARCHIVE}.sha256" "${REMOTE}/"
  else
    scp "${ARCHIVE}" "${ARCHIVE}.sha256" "${REMOTE}/"
  fi
fi

echo "==> 清理超过 ${KEEP_DAYS} 天的备份"
find "${BACKUP_ROOT}" -maxdepth 1 -name 'gfc-backup-*.tar.gz*' -mtime "+${KEEP_DAYS}" -delete

echo "备份完成: ${ARCHIVE} (${size})"
