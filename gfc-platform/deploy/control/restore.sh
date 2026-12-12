#!/usr/bin/env bash
# 控制平台恢复：停 API → 还原数据库/PKI/反向 SSH（可选制品）→ 启动 → 健康检查。
# 用法: sudo bash deploy/control/restore.sh /var/lib/gfc/backups/gfc-backup-YYYYmmdd-HHMMSS.tar.gz
# 注意: 必须使用原平台备份恢复；用空库重建会导致节点/盒子 token 全部失效并触发重新激活。
set -euo pipefail

ARCHIVE="${1:-}"
if [[ -z "${ARCHIVE}" || ! -f "${ARCHIVE}" ]]; then
  echo "用法: sudo bash restore.sh /var/lib/gfc/backups/gfc-backup-*.tar.gz" >&2
  exit 1
fi

COMPOSE_DIR="${COMPOSE_DIR:-/opt/sip-proxy/gfc-platform}"
container="${API_CONTAINER:-}"
if [[ -z "${container}" ]]; then
  container="$(docker ps -a --format '{{.Names}}' | grep -m1 'api' || true)"
fi
if [[ -z "${container}" ]]; then
  echo "ERROR: 未找到 API 容器，请用 API_CONTAINER 指定" >&2
  exit 1
fi

echo "即将恢复备份: ${ARCHIVE}"
echo "API 容器: ${container}"
# 非交互模式（API 旁车触发）：GFC_RESTORE_CONFIRM=1 时跳过人工确认；
# 手动运维仍必须输入 RESTORE，避免误操作。
if [[ "${GFC_RESTORE_CONFIRM:-}" != "1" ]]; then
  read -r -p "恢复会覆盖当前数据库与密钥，确认请输入 RESTORE: " ans
  [[ "${ans}" == "RESTORE" ]] || { echo "已取消"; exit 1; }
else
  echo "GFC_RESTORE_CONFIRM=1，跳过交互确认"
fi

WORK="$(mktemp -d)"
trap 'rm -rf "${WORK}"' EXIT
tar -xzf "${ARCHIVE}" -C "${WORK}"
SRC="$(find "${WORK}" -maxdepth 2 -name gfc.db -printf '%h\n' | head -n1)"
if [[ -z "${SRC}" ]]; then
  echo "ERROR: 备份中未找到 gfc.db" >&2
  exit 1
fi

compose() {
  if command -v gfc-compose >/dev/null 2>&1; then
    gfc-compose "$@"
  else
    (cd "${COMPOSE_DIR}" && docker compose "$@")
  fi
}

echo "==> 安全备份当前数据库到 /var/lib/gfc/pre-restore-$(date +%Y%m%d-%H%M%S).db"
mkdir -p /var/lib/gfc
docker cp "${container}:/data/gfc.db" "/var/lib/gfc/pre-restore-$(date +%Y%m%d-%H%M%S).db" 2>/dev/null || true

echo "==> 停止 API"
compose stop api || true

echo "==> 还原数据库与密钥"
docker cp "${SRC}/gfc.db" "${container}:/data/gfc.db"
[[ -d "${SRC}/pki" ]] && docker cp "${SRC}/pki/." "${container}:/data/pki/"
[[ -d "${SRC}/reverse-ssh" ]] && docker cp "${SRC}/reverse-ssh/." "${container}:/data/reverse-ssh/"
if [[ -d "${SRC}/artifacts" ]]; then
  echo "==> 还原制品库"
  docker cp "${SRC}/artifacts/." "${container}:/data/artifacts/"
fi
docker exec "${container}" sh -c 'chown -R root:root /data/gfc.db /data/pki 2>/dev/null || true'

echo "==> 启动 API"
compose up -d api

echo "==> 等待健康检查"
for i in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:8181/healthz >/dev/null 2>&1; then
    echo "恢复完成，API 健康。请接着验证：节点在线数、盒子心跳、操作日志。"
    exit 0
  fi
  sleep 3
done
echo "ERROR: API 未在预期时间内就绪，请查看 docker logs ${container}" >&2
exit 1
