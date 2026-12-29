#!/usr/bin/env bash
# Build a field-test runtime bundle for ImmortalWrt/OpenWrt devices.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="${OUT:-$ROOT/dist}"
# 版本号唯一来源：gfc-client/VERSION（package/Makefile 与 Go 二进制中的 config.Version
# 都由它派生）。取不到时才退回 git short SHA，避免出现"包里是 A 版本、上报是 B 版本"。
VERSION="${VERSION:-$(tr -d '\r\n' <"$ROOT/VERSION" 2>/dev/null || true)}"
VERSION="${VERSION:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo dev)}"
GOOS="${GOOS:-linux}"
GOARCH="${GOARCH:-amd64}"
GOARM="${GOARM:-}"
CGO_ENABLED="${CGO_ENABLED:-0}"
LABEL="${LABEL:-$GOARCH${GOARM:+v$GOARM}}"
# 版本号单一来源：$ROOT/VERSION。注入 Go 二进制的 config.Version，
# 与顶层 Makefile build-openwrt 的 -X 保持一致，避免"包是 A 版本、上报是 B 版本"。
LDFLAGS="-s -w -X github.com/278946647/sip-proxy/gfc-client/internal/config.Version=${VERSION}"

if [[ ! -f "$ROOT/go.mod" ]]; then
  echo "ERROR: go.mod not found at $ROOT" >&2
  exit 1
fi

mkdir -p "$OUT" "$ROOT/bin"

echo "==> Build GFC binaries for $GOOS/$GOARCH${GOARM:+ GOARM=$GOARM}"
build_go() {
  local pkg=$1 out=$2
  if [[ -n "$GOARM" ]]; then
    GOOS="$GOOS" GOARCH="$GOARCH" GOARM="$GOARM" CGO_ENABLED="$CGO_ENABLED" \
      go build -trimpath -ldflags "$LDFLAGS" -o "$out" "$pkg"
  else
    GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED="$CGO_ENABLED" \
      go build -trimpath -ldflags "$LDFLAGS" -o "$out" "$pkg"
  fi
}

build_go ./cmd/gfc-api "$ROOT/bin/gfc-api"
build_go ./cmd/gfc-agent "$ROOT/bin/gfc-agent"
build_go ./cmd/gfc-bootstrap "$ROOT/bin/gfc-bootstrap"

# ADR-0007: bundle the wstunnel binary for the target arch (cached in $ROOT/bin).
WSTUNNEL_VERSION="${WSTUNNEL_VERSION:-11.1.0}"
download_wstunnel() {
  local wtarch url tmp
  case "${GOARCH}${GOARM:+v${GOARM}}" in
    amd64) wtarch=amd64 ;;
    arm64) wtarch=arm64 ;;
    armv7) wtarch=armv7 ;;
    armv6) wtarch=armv6 ;;
    386)   wtarch=386 ;;
    *) echo "WARN: wstunnel: unsupported arch ${GOARCH}; skipping" >&2; return 1 ;;
  esac
  if [ -x "$ROOT/bin/wstunnel" ] \
    && "$ROOT/bin/wstunnel" --version 2>/dev/null | grep -q "$WSTUNNEL_VERSION"; then
    return 0
  fi
  url="https://github.com/erebe/wstunnel/releases/download/v${WSTUNNEL_VERSION}/wstunnel_${WSTUNNEL_VERSION}_linux_${wtarch}.tar.gz"
  echo "==> download wstunnel $WSTUNNEL_VERSION ($wtarch)"
  tmp="$(mktemp -d)"
  if curl -fsSL "$url" -o "$tmp/wst.tgz" 2>/dev/null && tar -xzf "$tmp/wst.tgz" -C "$tmp" 2>/dev/null; then
    install -m 755 "$(find "$tmp" -name wstunnel -type f | head -1)" "$ROOT/bin/wstunnel"
  else
    echo "WARN: wstunnel download failed; WSS transport unavailable until $ROOT/bin/wstunnel is provided" >&2
  fi
  rm -rf "$tmp"
}
if [ "${SKIP_WSTUNNEL:-0}" != "1" ]; then download_wstunnel || true; fi

# 归一化 staging 里所有文本文件的行尾为 LF。
# 在 Windows 主机上 git autocrlf=true 会把工作区脚本转成 CRLF，原样打进 tarball 后，
# 设备上 procd 执行 init 脚本里的 `. /etc/rc.common` 会变成找 `/etc/rc.common\r` 而失败，
# 导致 gfc-unbound / gfc-sing-box / gfc-routing 起不来、DNS 中断。构建主机是 Linux 或
# git-bash，均带 GNU sed，`sed -i 's/\r$//'` 保留文件权限位（含可执行位）。
normalize_lf() {
  find "$STAGE" -type f ! -path "$STAGE/bin/*" \
    ! \( -name '*.png' -o -name '*.jpg' -o -name '*.jpeg' -o -name '*.gif' \
         -o -name '*.ico' -o -name '*.woff' -o -name '*.woff2' -o -name '*.ttf' \
         -o -name '*.eot' -o -name '*.gz' -o -name '*.tgz' -o -name '*.zip' -o -name '*.br' \) \
    -exec sed -i 's/\r$//' {} + 2>/dev/null || true
}

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

PKG="gfc-immortalwrt-runtime-${LABEL}-${VERSION}"
STAGE="$WORK/$PKG"
mkdir -p "$STAGE/bin" "$STAGE/gfc-client/app"

install -m 755 "$ROOT/bin/gfc-api" "$STAGE/bin/gfc-api"
install -m 755 "$ROOT/bin/gfc-agent" "$STAGE/bin/gfc-agent"
install -m 755 "$ROOT/bin/gfc-bootstrap" "$STAGE/bin/gfc-bootstrap"
if [ -x "$ROOT/bin/wstunnel" ]; then
  install -m 755 "$ROOT/bin/wstunnel" "$STAGE/bin/wstunnel"
fi
# ADR-0008: 构建期用与运行期同一条生产线重出 CN 规则数据（gfc-bootstrap
# rules gen）。生成失败只告警、沿用仓库内现有文件，绝不阻断打包。
gen_rules() {
  local kind=$1 out=$2
  if ! command -v go >/dev/null 2>&1; then
    echo "WARN: go not found; keeping repo copy for $kind" >&2
    return 0
  fi
  if ! ( cd "$ROOT" && GOOS="$(go env GOOS)" GOARCH="$(go env GOARCH)" CGO_ENABLED=0 \
      go run ./cmd/gfc-bootstrap rules gen --kind="$kind" --out="$ROOT/$out" --allow-cached ); then
    echo "WARN: $kind 数据未刷新（沿用仓库现有文件）" >&2
  fi
}
# 构建期默认**不联网、不重出**：CN 数据由运行期 UI 更新，一次性的仓库文件
# 已由 `gfc-bootstrap rules gen` 重出并提交（6,443 条纯 IPv4）。仅当显式
# GFC_RULES_GEN=1 时才在打包时刷新；离线构建因此不依赖 go 与上游可用性。
if [ "${GFC_RULES_GEN:-0}" = "1" ]; then
  gen_rules cn_ip share/rules/china_ip_list.txt
fi
# D10: CN 域名上游全量（107,605）比现网（63,007）大 70%，待盒子实测再默认开启。
if [ "${GFC_RULES_GEN_DOMAIN:-0}" = "1" ]; then
  gen_rules cn_domain share/unbound/conf.d/cn.unbound.conf
fi

cp -a "$ROOT/deploy" "$STAGE/gfc-client/app/"
cp -a "$ROOT/share" "$STAGE/gfc-client/app/"
# Admin console (Vue SPA). OTA/runtime 包强制重编前端（GFC_FORCE_WEB=1），
# 绝不复用缓存 dist——v2.3.0-r3 就是打包复用了陈旧 dist，已修复的界面没进包。
if [[ "${SKIP_WEB:-0}" != "1" && -f "$ROOT/deploy/build-web.sh" ]]; then
  echo "==> ensure web/dist fresh (force rebuild)"
  GFC_FORCE_WEB=1 bash "$ROOT/deploy/build-web.sh"
fi
if [[ -d "$ROOT/web/dist" ]]; then
  cp -a "$ROOT/web/dist" "$STAGE/gfc-client/app/web"
else
  if [[ "${SKIP_WEB:-0}" != "1" ]]; then
    echo "ERROR: $ROOT/web/dist not found after build — refusing to ship runtime without admin console" >&2
    exit 1
  fi
fi
printf '%s\n' "$VERSION" >"$STAGE/gfc-client/app/VERSION"
chmod +x "$STAGE/gfc-client/app/deploy/immortalwrt/"*.sh 2>/dev/null || true
find "$STAGE/gfc-client/app/deploy" -name '*.sh' -exec chmod +x {} \; 2>/dev/null || true

cat >"$STAGE/install.sh" <<'EOF'
#!/bin/sh
set -eu

step() { echo "==> [install] $*"; }

elf_machine() {
	# ELF e_machine @ offset 18 (little-endian), e.g. 3e00=x86_64 b700=aarch64
	if command -v od >/dev/null 2>&1; then
		dd if="$1" bs=1 skip=18 count=2 2>/dev/null | od -An -tx1 | tr -d ' \n'
		return
	fi
	# BusyBox images may omit od(1); skip arch check when unavailable.
	echo ""
}

want_machine() {
	case "$(uname -m)" in
	x86_64) echo 3e00 ;;
	aarch64) echo b700 ;;
	armv7l|armv6l) echo 2800 ;;
	*) echo "" ;;
	esac
}

verify_bin_arch() {
	local bin="$1" want got
	want="$(want_machine)"
	[ -n "$want" ] || return 0
	got="$(elf_machine "$bin")"
	if [ -z "$got" ]; then
		return 0
	fi
	if [ "$got" != "$want" ]; then
		echo "ERROR: $bin is ELF machine 0x$got but device is $(uname -m) (need 0x$want)." >&2
		echo "       Rebuild tarball on build host, e.g. GOARCH=amd64 for x86_64." >&2
		exit 1
	fi
}

step "copy binaries to /tmp"
cp bin/gfc-api /tmp/gfc-api
cp bin/gfc-agent /tmp/gfc-agent
cp bin/gfc-bootstrap /tmp/gfc-bootstrap
[ -f bin/wstunnel ] && cp bin/wstunnel /tmp/wstunnel || true
verify_bin_arch /tmp/gfc-api

step "atomic replace /gfc-client/app (old kept as *.bak)"
mkdir -p /gfc-client/app
for _sub in deploy share VERSION web; do
	if [ -e "/gfc-client/app/$_sub" ]; then
		rm -rf "/gfc-client/app/$_sub.bak" 2>/dev/null || true
		mv "/gfc-client/app/$_sub" "/gfc-client/app/$_sub.bak" 2>/dev/null || true
	fi
done
cp -a gfc-client/app/deploy /gfc-client/app/
cp -a gfc-client/app/share /gfc-client/app/
[ -d gfc-client/app/web ] && cp -a gfc-client/app/web /gfc-client/app/
[ -f gfc-client/app/VERSION ] && cp -f gfc-client/app/VERSION /gfc-client/app/VERSION
if [ -f /gfc-client/app/VERSION ] && [ -z "${GFC_UPGRADE_VERSION:-}" ]; then
	GFC_UPGRADE_VERSION="$(tr -d '\n' < /gfc-client/app/VERSION)"
	export GFC_UPGRADE_VERSION
fi
chmod +x /gfc-client/app/deploy/immortalwrt/*.sh 2>/dev/null || true
find /gfc-client/app/deploy -name '*.sh' -exec chmod +x {} \; 2>/dev/null || true

# NOTE: migration + env-rewrite intentionally live in upgrade-runtime.sh only.
# They must run AFTER services are stopped so mv of /etc/gfc-client real dir
# (overlayfs copy-up) does not collide with open file descriptors. install.sh
# only installs binaries and replaces /gfc-client/app; the full lifecycle is
# handled by upgrade-runtime.sh below.

export GFC_ROOT=/gfc-client/app
export GFC_ETC=/gfc-client/data
export GFC_LIB=/gfc-client/data/lib
export GFC_LOG_DIR=/gfc-client/log

if [ -x /gfc-client/app/deploy/immortalwrt/upgrade-runtime.sh ]; then
	step "upgrade existing runtime (GFC_SAFE_INSTALL=1 skips bootstrap; GFC_SKIP_DATAPLANE=1 skips sing-box)"
	/gfc-client/app/deploy/immortalwrt/upgrade-runtime.sh
else
	step "first-time install-runtime"
	mv /tmp/gfc-api /usr/bin/gfc-api
	mv /tmp/gfc-agent /usr/bin/gfc-agent
	mv /tmp/gfc-bootstrap /usr/bin/gfc-bootstrap
	[ -f /tmp/wstunnel ] && mv /tmp/wstunnel /usr/bin/wstunnel || true
	chmod +x /usr/bin/gfc-api /usr/bin/gfc-agent /usr/bin/gfc-bootstrap
	[ -f /usr/bin/wstunnel ] && chmod +x /usr/bin/wstunnel || true
	/gfc-client/app/deploy/immortalwrt/install-runtime.sh
	/gfc-client/app/deploy/immortalwrt/install-luci-app.sh
fi
step "done"
EOF
chmod +x "$STAGE/install.sh"

cat >"$STAGE/README.txt" <<EOF
GFC ImmortalWrt runtime bundle
Version: $VERSION
Target: $GOOS/$GOARCH${GOARM:+ GOARM=$GOARM}

Install on device:
  tar xzf ${PKG}.tar.gz
  cd ${PKG}
  ./install.sh

This bundle does not include sing-box binaries. Install or upload them
separately to /usr/bin/sing-box before active dataplane tests.

Unbound is installed via opkg during install.sh when available.
EOF

normalize_lf
tar -czf "$OUT/${PKG}.tar.gz" -C "$WORK" "$PKG"
echo "==> $OUT/${PKG}.tar.gz"
