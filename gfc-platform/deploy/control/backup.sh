#!/usr/bin/env bash
# 控制平台备份：数据库一致性快照 + PKI + 配置 + 反向 SSH；制品按配置频率（默认 30 天）。
#
# 用法:
#   sudo bash deploy/control/backup.sh                  # 执行一次备份
#   sudo bash deploy/control/backup.sh --install-cron   # 按 BACKUP_CRON 安装/更新定时任务
#   FULL=1 sudo -E bash deploy/control/backup.sh        # 强制全量（含制品库）
#
# 配置文件: /etc/gfc/backup.conf（首次运行自动从 backup.conf.example 生成）
# 优先级:   命令行环境变量 > /etc/gfc/backup.conf > 脚本内置默认值
set -euo pipefail

# cron 环境下 PATH 极简，补全以保证 docker/scp/rsync 可用
export PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:${PATH:-}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONF_FILE="${BACKUP_CONF:-/etc/gfc/backup.conf}"

# ---------------------------------------------------------------------------
# 加载配置：首次运行若 /etc/gfc/backup.conf 不存在，则从模板生成一份。
# 模板采用 ${VAR:-default} 写法，故命令行环境变量不会被配置文件覆盖。
# ---------------------------------------------------------------------------
if [[ ! -f "${CONF_FILE}" ]]; then
  mkdir -p "$(dirname "${CONF_FILE}")" 2>/dev/null || true
  if [[ -f "${SCRIPT_DIR}/backup.conf.example" ]]; then
    cp "${SCRIPT_DIR}/backup.conf.example" "${CONF_FILE}" 2>/dev/null || true
    [[ -f "${CONF_FILE}" ]] && echo "==> 已生成默认配置: ${CONF_FILE}（可编辑，改完用 --install-cron 生效）"
  fi
fi
if [[ -f "${CONF_FILE}" ]]; then
  set -a
  # shellcheck disable=SC1090
  # 配置文件若被 Windows 编辑器写成 CRLF，行尾 \r 会被 bash 当成命令名导致
  # 瞬间失败（生产曾因此备份全挂：backup.conf: line N: $'\r': command not found）。
  # source 前剥离所有 CR，做防御纵深；模板已强制 LF，此处兜底历史/手工写入的文件。
  source <(tr -d '\r' < "${CONF_FILE}")
  set +a
fi

# 默认值兜底（配置文件缺失或未定义时）
BACKUP_ROOT="${BACKUP_ROOT:-/var/lib/gfc/backups}"
KEEP_DAYS="${BACKUP_KEEP_DAYS:-14}"
MAX_COUNT="${BACKUP_MAX_COUNT:-30}"
REMOTE="${BACKUP_REMOTE:-}"
COMPOSE_DIR="${COMPOSE_DIR:-/opt/sip-proxy/gfc-platform}"
ARTIFACT_EVERY_DAYS="${ARTIFACT_EVERY_DAYS:-30}"
BACKUP_CRON="${BACKUP_CRON:-30 3 * * *}"

# ---------------------------------------------------------------------------
# 子命令：--install-cron  按 BACKUP_CRON 写入/更新 root crontab（带标记，幂等）
# ---------------------------------------------------------------------------
install_cron() {
  if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
    echo "WARN: 建议用 sudo 运行以写入 root crontab（备份需访问 docker）" >&2
  fi
  local job="${BACKUP_CRON} /bin/bash ${SCRIPT_DIR}/backup.sh >> /var/log/gfc-backup.log 2>&1 # gfc-backup"
  local tmp
  tmp="$(mktemp)"
  # 去掉旧的 gfc-backup 行，避免重复
  crontab -l 2>/dev/null | grep -v '# gfc-backup' > "${tmp}" || true
  echo "${job}" >> "${tmp}"
  crontab "${tmp}"
  rm -f "${tmp}"
  echo "==> 已安装定时备份任务（频率: ${BACKUP_CRON}）"
  echo "    任务行: ${job}"
  echo "    查看: sudo crontab -l | grep gfc-backup"
}

if [[ "${1:-}" == "--install-cron" ]]; then
  install_cron
  exit 0
fi

# ---------------------------------------------------------------------------
# 主备份流程
# ---------------------------------------------------------------------------
mkdir -p "${BACKUP_ROOT}"

container="${API_CONTAINER:-}"
if [[ -z "${container}" ]]; then
  container="$(docker ps --format '{{.Names}}' | grep -m1 'api' || true)"
fi
if [[ -z "${container}" ]]; then
  echo "ERROR: 未找到 API 容器，请用 API_CONTAINER 指定" >&2
  exit 1
fi
echo "==> API 容器: ${container}"

TS="$(date +%Y%m%d-%H%M%S)"
STAGE="${BACKUP_ROOT}/${TS}"
ARCHIVE="${BACKUP_ROOT}/gfc-backup-${TS}.tar.gz"
mkdir -p "${STAGE}"
cleanup() { rm -rf "${STAGE}"; }
trap cleanup EXIT

echo "==> 备份数据库（sqlite3 在线一致性快照）"
docker exec -i "${container}" python - <<'PY'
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

# ---------------------------------------------------------------------------
# 制品库：默认每 ARTIFACT_EVERY_DAYS 天备份一次（不常变 + 体积大）。
# FULL=1 强制本次全量；无历史记录时首次默认带一份制品。
# ---------------------------------------------------------------------------
LAST_ARTIFACT_FILE="${BACKUP_ROOT}/.last-artifact"
now_epoch="$(date +%s)"
do_artifacts="${FULL:-0}"
if [[ "${do_artifacts}" != "1" ]]; then
  if [[ -f "${LAST_ARTIFACT_FILE}" ]]; then
    last_epoch="$(cat "${LAST_ARTIFACT_FILE}" 2>/dev/null || echo 0)"
    [[ "${last_epoch}" =~ ^[0-9]+$ ]] || last_epoch=0
    diff_days=$(( (now_epoch - last_epoch) / 86400 ))
    if [[ "${diff_days}" -ge "${ARTIFACT_EVERY_DAYS}" ]]; then
      do_artifacts=1
    fi
  else
    do_artifacts=1
  fi
fi
if [[ "${do_artifacts}" == "1" ]]; then
  echo "==> 备份制品库（每 ${ARTIFACT_EVERY_DAYS} 天一次，体积较大）"
  docker cp "${container}:/data/artifacts" "${STAGE}/artifacts" 2>/dev/null || true
  echo "${now_epoch}" > "${LAST_ARTIFACT_FILE}"
fi

echo "==> 打包"
tar -czf "${ARCHIVE}" -C "${BACKUP_ROOT}" "${TS}"
sha256sum "${ARCHIVE}" > "${ARCHIVE}.sha256"
size="$(du -h "${ARCHIVE}" | cut -f1)"

cat > "${BACKUP_ROOT}/last.json" <<JSON
{"time":"$(date -Iseconds)","file":"$(basename "${ARCHIVE}")","size":"${size}","artifacts":${do_artifacts},"artifactEveryDays":${ARTIFACT_EVERY_DAYS},"keepDays":${KEEP_DAYS},"maxCount":${MAX_COUNT}}
JSON

if [[ -n "${REMOTE}" ]]; then
  echo "==> 异地同步到 ${REMOTE}"
  if command -v rsync >/dev/null 2>&1; then
    rsync -az --timeout=600 "${ARCHIVE}" "${ARCHIVE}.sha256" "${REMOTE}/"
  else
    scp "${ARCHIVE}" "${ARCHIVE}.sha256" "${REMOTE}/"
  fi
fi

# ---------------------------------------------------------------------------
# 保留策略（双条件）：1) 超过 KEEP_DAYS 天；2) 超过 MAX_COUNT 份的最旧备份。
# ---------------------------------------------------------------------------
echo "==> 清理超过 ${KEEP_DAYS} 天的备份"
find "${BACKUP_ROOT}" -maxdepth 1 -name 'gfc-backup-*.tar.gz' -mtime "+${KEEP_DAYS}" -delete 2>/dev/null || true
find "${BACKUP_ROOT}" -maxdepth 1 -name 'gfc-backup-*.tar.gz.sha256' -mtime "+${KEEP_DAYS}" -delete 2>/dev/null || true

echo "==> 清理超过 ${MAX_COUNT} 份的最旧备份"
mapfile -t archives < <(find "${BACKUP_ROOT}" -maxdepth 1 -name 'gfc-backup-*.tar.gz' -printf '%T@ %p\n' 2>/dev/null | sort -n | awk '{print $2}')
total="${#archives[@]}"
if [[ "${total}" -gt "${MAX_COUNT}" ]]; then
  remove=$(( total - MAX_COUNT ))
  for ((i = 0; i < remove; i++)); do
    rm -f "${archives[$i]}" "${archives[$i]}.sha256"
  done
  echo "    已清理 ${remove} 份旧备份"
fi

echo "备份完成: ${ARCHIVE} (${size})"
