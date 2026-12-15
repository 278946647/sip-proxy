#!/usr/bin/env bash
# AmneziaWG 安装（内核模块 + awg CLI），install.sh 与 repair 流程共用。
#
# 背景：agent 的 apply_awg() 需要 `modprobe amneziawg` 与 `awg setconf`，
# 这些来自 amneziawg 包（PPA ppa:amnezia/ppa）。早期 repair_forward_node.py
# 只同步了 Python 代码与 sing-box，没装 AWG，导致升级后 awg0 起不来、端口不监听。
#
# 幂等：已安装时直接跳过。失败只告警，不阻断 reality 服务。
# 可用 GFC_AWG_SKIP_INSTALL=1 跳过（内核模块由外部管理时）。
set -uo pipefail

if [[ "${GFC_AWG_SKIP_INSTALL:-0}" == "1" ]]; then
  echo "==> AmneziaWG: skipped (GFC_AWG_SKIP_INSTALL=1)"
  exit 0
fi

if [[ $EUID -ne 0 ]]; then
  echo "ERROR: 请用 root 执行: sudo bash $0" >&2
  exit 1
fi

echo "==> Install AmneziaWG (kernel kmod preferred, DKMS fallback)"

if command -v awg >/dev/null 2>&1 && modinfo amneziawg >/dev/null 2>&1; then
  echo "    AWG already present: $(awg --version 2>/dev/null | head -1 || echo unknown)"
else
  export DEBIAN_FRONTEND=noninteractive
  apt-get install -y -qq software-properties-common >/dev/null 2>&1 || true
  if add-apt-repository -y ppa:amnezia/ppa >/dev/null 2>&1; then
    apt-get update -qq || true
    if apt-get install -y -qq amneziawg; then
      echo "    AWG installed: $(awg --version 2>/dev/null | head -1 || echo unknown)"
    else
      echo "    WARN: amneziawg package install failed; reality service unaffected"
    fi
  else
    echo "    WARN: cannot add amneziawg PPA; install kmod + awg-quick manually"
  fi
fi

if ! modinfo amneziawg >/dev/null 2>&1; then
  echo "    WARN: kernel module amneziawg missing — awg lines will fail until installed"
fi
if ! command -v awg >/dev/null 2>&1; then
  echo "    WARN: awg CLI missing — awg setconf will fail until amneziawg-tools installed"
fi
