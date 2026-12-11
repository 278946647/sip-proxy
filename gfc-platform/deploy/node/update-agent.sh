#!/usr/bin/env bash
# 一键升级转发节点 gfc-node-agent：拉取源码 -> 复用安装配置 -> 重装并重启 -> 版本校验
# 用法: sudo bash /opt/sip-proxy/gfc-platform/deploy/node/update-agent.sh
set -euo pipefail

REPO_DIR="${GFC_REPO_DIR:-/opt/sip-proxy}"
BRANCH="${GFC_BRANCH:-}"
SERVICE="${GFC_AGENT_SERVICE:-gfc-node-agent}"

if [[ $EUID -ne 0 ]]; then
  echo "请用 sudo 运行: sudo bash $0"
  exit 1
fi

if [[ ! -d "$REPO_DIR/.git" ]]; then
  echo "ERROR: 未在 $REPO_DIR 找到 git 仓库，可用 GFC_REPO_DIR 指定源码目录"
  exit 1
fi

echo "==> 拉取最新代码: $REPO_DIR"
if [[ -n "$BRANCH" ]]; then
  git -C "$REPO_DIR" fetch --all --prune
  git -C "$REPO_DIR" checkout "$BRANCH"
  git -C "$REPO_DIR" pull --ff-only
else
  git -C "$REPO_DIR" pull --ff-only
fi
git -C "$REPO_DIR" log -1 --oneline

echo "==> 复用节点安装配置"
if [[ -f /etc/gfc-node/install.env ]]; then
  # shellcheck disable=SC1091
  set -a
  source /etc/gfc-node/install.env
  set +a
fi
if [[ -z "${SERVER_URL:-}" && -z "${CONTROL_PLANE_HOST:-}" && -z "${CONTROL_PLANE_IP:-}" ]]; then
  echo "ERROR: 缺少 SERVER_URL/CONTROL_PLANE_HOST，请检查 /etc/gfc-node/install.env"
  exit 1
fi

echo "==> 重装 Agent（跳过 verify）"
cd "$REPO_DIR/gfc-platform"
bash deploy/node/install.sh --yes --skip-verify

echo "==> 重启服务: $SERVICE"
systemctl restart "$SERVICE" || true
sleep 3
if systemctl is-active --quiet "$SERVICE"; then
  echo "    $SERVICE 运行中"
else
  echo "ERROR: $SERVICE 未运行，请查看: journalctl -u $SERVICE -n 100 --no-pager"
  exit 1
fi

echo "==> 版本校验"
if [[ -x "$REPO_DIR/gfc-platform/.venv/bin/python" ]]; then
  (cd "$REPO_DIR/gfc-platform" && .venv/bin/python -c "
import sys
sys.path.insert(0, 'node-agent')
from node_agent.version import AGENT_VERSION
print('agent_version:', AGENT_VERSION)
")
else
  echo "未找到 $REPO_DIR/gfc-platform/.venv/bin/python，跳过版本输出"
fi

echo ""
echo "升级完成。平台「节点健康」页应在 10 秒内出现 CPU/内存/磁盘 数据。"
