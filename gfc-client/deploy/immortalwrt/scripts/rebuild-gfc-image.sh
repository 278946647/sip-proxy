#!/usr/bin/env bash
# Build ImmortalWrt image with gfc-client + luci-app-gfc in rootfs/manifest.
set -euo pipefail

IMT_SRC="${IMT_SRC:-/opt/gfc/immortalwrt}"
GFC_REPO="${GFC_REPO:-/opt/gfc/sip-proxy/gfc-client}"
GFC_DEPLOY="${GFC_REPO}/deploy/immortalwrt"
GFC_FEED_SETUP="${GFC_DEPLOY}/scripts/setup-immortalwrt-feed.sh"
TARGET_BUILD="${IMT_SRC}/build_dir/target-x86_64_musl"
LINUX_BUILD="${TARGET_BUILD}/linux-x86_64"
ROOTFS_DIR="${ROOTFS_DIR:-${TARGET_BUILD}/root-x86}"
# Image/Manifest + squashfs/ext4 are built from TARGET_DIR_ORIG, NOT TARGET_DIR.
# package/install does: opkg install → CP TARGET_DIR → TARGET_DIR_ORIG → prepare_rootfs(TARGET_DIR)
ROOTFS_ORIG_DIR="${ROOTFS_ORIG_DIR:-${TARGET_BUILD}/root.orig-x86}"
STAGING_PKGINFO="${IMT_SRC}/staging_dir/target-x86_64_musl/pkginfo"
JOBS="${JOBS:-$(nproc)}"
export PATH="/usr/local/go/bin:${PATH:-}"
export GOFLAGS="${GOFLAGS:--buildvcs=false}"

die() { echo "ERROR: $*" >&2; exit 1; }
log() { echo "==> $*"; }

require() {
  command -v "$1" >/dev/null 2>&1 || die "missing command: $1 (install Go 1.22+ to /usr/local/go)"
}

require_feed_setup_script() {
  [[ -f "$GFC_FEED_SETUP" ]] || die "missing $GFC_FEED_SETUP"
  grep -q 'GFC_FEED_SETUP_VERSION=4' "$GFC_FEED_SETUP" \
    || die "outdated setup script (need v4). Run: cd /opt/gfc/sip-proxy && git pull"
  grep -q 'feeds update -i gfc' "$GFC_FEED_SETUP" \
    || die "setup script missing feeds update -i — git pull sip-proxy on build machine"
}

load_feed_setup() {
  require_feed_setup_script
  # shellcheck disable=SC1090
  source "$GFC_FEED_SETUP"
}

ensure_gfc_package_index() {
  bash "$GFC_DEPLOY/scripts/ensure-gfc-package-index.sh"
}

# web/dist 不进 git，OpenWrt 打包（package/Makefile 的 Build/Prepare + install）只做
# 拷贝、不会重建前端。打包前必须保证 dist 与 web/src 同步，否则固件会静默带上陈旧
# 管理台（v2.2.2 就是这样丢了"静态路由状态列只读"的修复）。
# build-web.sh 自带源码哈希判断：源码没变时秒级返回，不会每次真的 npm build。
ensure_web_dist() {
  local builder="${GFC_REPO}/deploy/build-web.sh"
  [[ -f "$builder" ]] || die "missing $builder"
  # 固件/发布构建强制重编前端（GFC_FORCE_WEB=1），绝不信任缓存 dist——v2.2.2 与
  # v2.3.0-r3 都因打包复用了陈旧 web/dist，导致已修复的界面静默丢失。增量跳过只给
  # 本地开发用；发布产物必须与当前源码一一对应。
  log "ensure web/dist fresh (firmware build: force rebuild, never trust cached dist)"
  GFC_FORCE_WEB=1 bash "$builder" || die "web build failed (see deploy/build-web.sh)"
  [[ -f "${GFC_REPO}/web/dist/index.html" ]] || die "web/dist/index.html missing after build"
  local built
  built="$(cat "${GFC_REPO}/web/dist/.gfc-build-hash" 2>/dev/null || true)"
  [[ -n "$built" ]] || die "web/dist missing build-hash marker — dist is stale/untrusted"
}

# Remove both CONFIG_PACKAGE_foo=... and "# CONFIG_PACKAGE_foo is not set" so =y wins.
scrub_package_config_lines() {
  local file="$1" key="$2"
  grep -v -E "^${key}=|^# ${key} is not set\$" "$file" >"${file}.new" || true
  mv "${file}.new" "$file"
}

# ImmortalWrt 24.10 always appends console=ttyS0 last (CONFIG_GRUB_SERIAL gone).
# Force an extra console=tty1 *after* that so /dev/console = VGA.
patch_immortalwrt_x86_grub_vga() {
  local mk="$IMT_SRC/target/linux/x86/image/Makefile"
  [[ -f "$mk" ]] || die "missing $mk (not an x86 ImmortalWrt tree?)"
  local need_vga=1 need_poll=1
  grep -q 'GFC_VGA_CONSOLE_LAST' "$mk" && need_vga=0
  grep -q 'GFC_DRM_POLL_OFF' "$mk" && need_poll=0
  if [[ "$need_vga" -eq 0 && "$need_poll" -eq 0 ]]; then
    log "x86 GRUB Makefile already has GFC_VGA_CONSOLE_LAST + GFC_DRM_POLL_OFF"
    return 0
  fi
  # Insert after the unconditional serial cmdline line (24.10+).
  grep -q 'GRUB_CONSOLE_CMDLINE += console=\$(GRUB_SERIAL)' "$mk" \
    || die "cannot patch $mk — GRUB_SERIAL cmdline line not found (ImmortalWrt layout changed?)"
  local tmp
  tmp="$(mktemp)"
  NEED_VGA="$need_vga" NEED_POLL="$need_poll" awk '
    { print }
    /GRUB_CONSOLE_CMDLINE \+= console=\$\(GRUB_SERIAL\)/ && !done {
      print ""
      if (ENVIRON["NEED_VGA"] == "1") {
        print "# GFC_VGA_CONSOLE_LAST: /dev/console must be VGA (tty1), not serial-last."
        print "GRUB_CONSOLE_CMDLINE += console=tty1"
      }
      if (ENVIRON["NEED_POLL"] == "1") {
        print "# GFC_DRM_POLL_OFF: 关闭 DRM 连接器轮询，避免无效 EDID 每 10s 刷屏(尤其串口)。"
        print "GRUB_CONSOLE_CMDLINE += drm_kms_helper.poll=0"
      }
      done=1
    }
  ' "$mk" >"$tmp"
  [[ "$need_vga" -eq 0 ]] || grep -q 'GFC_VGA_CONSOLE_LAST' "$tmp" \
    || die "failed to inject GFC_VGA_CONSOLE_LAST into $mk"
  [[ "$need_poll" -eq 0 ]] || grep -q 'GFC_DRM_POLL_OFF' "$tmp" \
    || die "failed to inject GFC_DRM_POLL_OFF into $mk"
  mv "$tmp" "$mk"
  log "patched $mk: console=tty1 (VGA last) + drm_kms_helper.poll=0"
}

# 版本化补丁：$GFC_DEPLOY/patches/*.patch 对 ImmortalWrt 工作树做 git apply。
# 目的：把 x86 镜像侧的改动（ESP 分区、cmdline）纳入 sip-proxy 版本管理，
# 避免 185 上一次 git reset 就把修复冲掉。已应用则跳过；应用失败不中断，
# 由后面的 patch_immortalwrt_x86_* 兜底保证结果。
apply_immortalwrt_patches() {
  local pdir="$GFC_DEPLOY/patches"
  local cli="git -C $IMT_SRC"
  [[ -d "$pdir" ]] || return 0
  local p applied=0 skipped=0 failed=0
  for p in "$pdir"/*.patch; do
    [[ -f "$p" ]] || continue
    if $cli apply --check "$p" >/dev/null 2>&1; then
      if $cli apply "$p" >/dev/null 2>&1; then
        log "applied immortalwrt patch: $(basename "$p")"
        applied=$((applied + 1))
      else
        log "WARN: git apply failed: $(basename "$p") — 由脚本内 patch 兜底"
        failed=$((failed + 1))
      fi
    elif $cli apply --reverse --check "$p" >/dev/null 2>&1; then
      log "immortalwrt patch already applied: $(basename "$p")"
      skipped=$((skipped + 1))
    else
      log "WARN: patch not applicable nor applied: $(basename "$p") — 由脚本内 patch 兜底"
      failed=$((failed + 1))
    fi
  done
  log "immortalwrt patches: applied=$applied skipped=$skipped failed=$failed"
  return 0
}

# 兜底：确保 Build/combined 的 efi 分支传 KERNELPARTTYPE=ef（p1 = ESP）。
# 依据：严格固件对内置盘只扫描 ESP 类型分区，否则上电回落 EFI Shell。
patch_immortalwrt_x86_esp() {
  local mk="$IMT_SRC/target/linux/x86/image/Makefile"
  [[ -f "$mk" ]] || die "missing $mk (not an x86 ImmortalWrt tree?)"
  if grep -q 'KERNELPARTTYPE=ef' "$mk"; then
    log "x86 Makefile already passes KERNELPARTTYPE=ef (p1 = ESP)"
    return 0
  fi
  python3 - "$mk" <<'PY'
import sys
p = sys.argv[1]
s = open(p, encoding='utf-8').read()
old = '$(if $(filter $(1),efi),GUID="$(IMG_PART_DISKGUID)")'
new = '$(if $(filter $(1),efi),GUID="$(IMG_PART_DISKGUID)" KERNELPARTTYPE=ef)'
if 'KERNELPARTTYPE=ef' in s:
    print('already')
    sys.exit(0)
if old not in s:
    sys.exit(3)
open(p, 'w', encoding='utf-8').write(s.replace(old, new, 1))
print('patched')
PY
  local rc=$?
  [[ $rc -eq 0 ]] || die "failed to inject KERNELPARTTYPE=ef into $mk (rc=$rc)"
  grep -q 'KERNELPARTTYPE=ef' "$mk" || die "KERNELPARTTYPE=ef still absent in $mk"
  log "patched $mk: efi 分支 KERNELPARTTYPE=ef (p1 = ESP)"
}

# Merge GRUB-related .config knobs (timeout / console). Does NOT remove serial —
# serial is hard-wired in 24.10 Makefile; see patch_immortalwrt_x86_grub_vga.
merge_gfc_boot_config() {
  local fragment="$GFC_DEPLOY/config/gfc-boot.config"
  [[ -f "$fragment" ]] || return 0
  cd "$IMT_SRC"
  scrub_package_config_lines .config "CONFIG_GRUB_CONSOLE"
  scrub_package_config_lines .config "CONFIG_GRUB_TIMEOUT"
  scrub_package_config_lines .config "CONFIG_TARGET_SERIAL"
  {
    echo "CONFIG_GRUB_CONSOLE=y"
    echo "CONFIG_GRUB_TIMEOUT=3"
    echo 'CONFIG_TARGET_SERIAL="ttyS0"'
  } >>.config
  grep -q '^CONFIG_GRUB_CONSOLE=y$' .config || die "CONFIG_GRUB_CONSOLE not set after merge"
  apply_immortalwrt_patches
  patch_immortalwrt_x86_esp
  patch_immortalwrt_x86_grub_vga
  log "merged gfc-boot.config + x86 patches (ESP / VGA-last / DRM poll off)"
}

# 双控制台：VGA(tty1, respawn 常驻登录提示) + 串口(ttyS0, askfirst 可登录)。
# - tty1 用 respawn：现场接显示器时 login 提示常驻，不需要按回车激活。
# - ttyS0 用 askfirst：串口可登录（需 root 密码）；不要用 respawn，busybox init 在
#   tty 缺失时会 "open: No such file" 死循环（经典 VMware 无串口场景）。
# - hvc* 仍禁用（物理盒子无 Hyper-V 控制台）。
patch_vga_inittab() {
  local root="$1"
  local f="$root/etc/inittab"
  [[ -f "$f" ]] || {
    log "WARN: no $f — skip console inittab patch"
    return 0
  }
  # Comment Hyper-V console lines (keep for docs; procd ignores #).
  sed -i -E 's|^hvc[0-9]+::|# &|' "$f"
  # 恢复串口 getty（之前被注释 → 串口只能看日志、无法登录）。
  if grep -qE '^#?[[:space:]]*ttyS[0-9]+::' "$f"; then
    sed -i -E 's|^#?[[:space:]]*ttyS([0-9]+)::.*|ttyS\1::askfirst:/usr/libexec/login.sh|' "$f"
  else
    echo 'ttyS0::askfirst:/usr/libexec/login.sh' >>"$f"
  fi
  # VGA 登录提示常驻。
  if grep -qE '^#?[[:space:]]*tty1::' "$f"; then
    sed -i -E 's|^#?[[:space:]]*tty1::.*|tty1::respawn:/usr/libexec/login.sh|' "$f"
  else
    echo 'tty1::respawn:/usr/libexec/login.sh' >>"$f"
  fi
  log "patched $f: tty1=respawn, ttyS0=askfirst, hvc*=off"
  grep -E '^(# )?(tty|hvc)' "$f" || true
}

# After image pack: cmdline in grub.cfg must end with console=tty1 (not ttyS0).
verify_image_grub_vga_console() {
  local gz line last
  gz="$(ls -1t "$IMT_SRC"/bin/targets/x86/64/*ext4*combined*efi*.img.gz 2>/dev/null | head -1 || true)"
  [[ -n "$gz" && -f "$gz" ]] || {
    log "WARN: no combined-efi img.gz — skip grub cmdline verify"
    return 0
  }
  line="$(zcat "$gz" 2>/dev/null | strings | grep -m1 'root=PARTUUID=' || true)"
  if [[ -z "$line" ]]; then
    log "WARN: could not read cmdline via strings — check manually after flash: cat /proc/cmdline"
    return 0
  fi
  # 只认「最后一个 console=」：Linux 用最后一个作为 /dev/console。
  # 注意不能简单 grep 'console=tty1 console=ttyS0'——正常 cmdline 前面本身
  # 就有个 console=tty1，会被误判成 serial-last。
  last="$(printf '%s\n' "$line" | tr ' ' '\n' | grep '^console=' | tail -1)"
  if [[ "$last" != console=tty1* ]]; then
    die "grub cmdline console order wrong (last=$last, need console=tty1 last) — GFC_VGA_CONSOLE_LAST patch missing"
  fi
  if printf '%s\n' "$line" | tr ' ' '\n' | grep -qx 'console=ttyS0,115200n8'; then
    log "grub cmdline OK: console=ttyS0,115200n8 + console=tty1 (last) in $(basename "$gz")"
  else
    log "WARN: console=ttyS0,115200n8 missing in cmdline — serial output may be off"
  fi
  if printf '%s\n' "$line" | tr ' ' '\n' | grep -qx 'drm_kms_helper.poll=0'; then
    log "grub cmdline OK: drm_kms_helper.poll=0 (EDID spam off)"
  else
    log "WARN: drm_kms_helper.poll=0 missing in cmdline (EDID will spam every 10s)"
  fi
}

# 上电无人值守引导：整机 UEFI 固件对【固定盘】不做 \\EFI\\BOOT\\BOOTX64.EFI 回退扫描，
# 新镜像没有 NVRAM Boot#### 启动项 → 上电直接掉进内置 EFI Shell。该 Shell 会自动执行
# 当前卷根目录的 startup.nsh（屏幕提示 "Press ESC in 1 seconds to skip startup.nsh"），
# 因此把 startup.nsh 打进 FAT 引导分区即可免手工引导，且不依赖固件是否支持固定盘回退。
# 实现见 scripts/inject-uefi-autoboot-nsh.py（纯 Python，无需 root / loop mount / mtools）。
inject_uefi_autoboot_nsh() {
  local gz raw rc rawsz
  gz="$(ls -1t "$IMT_SRC"/bin/targets/x86/64/*ext4*combined*efi*.img.gz 2>/dev/null \
    | grep -vE '/gfc-(os|build)-' | head -1 || true)"
  if [[ -z "$gz" || ! -f "$gz" ]]; then
    log "WARN: no combined-efi img.gz — skip startup.nsh inject"
    return 0
  fi
  if ! command -v python3 >/dev/null 2>&1; then
    log "WARN: python3 missing — skip startup.nsh inject"
    return 0
  fi
  raw="$(mktemp "${TMPDIR:-/tmp}/gfc-autoboot.XXXXXX")"
  # OpenWrt 的 .img.gz 是多 member + 尾部填充，gunzip 会以 "trailing garbage ignored"
  # 返回非 0，但解压内容是完整的 → 按输出大小判定成败，不看退出码。
  gunzip -c "$gz" >"$raw" 2>/dev/null || true
  rawsz="$(stat -c%s "$raw" 2>/dev/null || echo 0)"
  if [[ "${rawsz:-0}" -lt 67108864 ]]; then
    rm -f "$raw"
    die "gunzip produced ${rawsz} bytes (too small) for $(basename "$gz")"
  fi
  rc=0
  python3 "$GFC_DEPLOY/scripts/inject-uefi-autoboot-nsh.py" "$raw" || rc=$?
  if [[ $rc -eq 2 ]]; then
    rm -f "$raw"
    log "WARN: startup.nsh inject skipped (unsupported layout) — $(basename "$gz")"
    return 0
  fi
  if [[ $rc -ne 0 ]]; then
    rm -f "$raw"
    die "startup.nsh inject failed (rc=$rc) for $(basename "$gz")"
  fi
  # -n：不要把临时文件名/时间戳写进 gzip 头。否则 Windows 解压工具会用头里的
  # FNAME（mktemp 的 gfc-autoboot.XXXXXX）给输出文件命名，得到 *.7nhqnV 这类怪后缀。
  if ! gzip -9n -c "$raw" >"${gz}.tmp"; then
    rm -f "$raw" "${gz}.tmp"
    die "gzip repack failed for $(basename "$gz")"
  fi
  mv -f "${gz}.tmp" "$gz"
  rm -f "$raw"
  log "injected EFI startup.nsh (UEFI Shell auto-boot) into $(basename "$gz")"
}

merge_gfc_config() {
  local fragment="$GFC_DEPLOY/config/gfc-packages.config"
  [[ -f "$IMT_SRC/.config" ]] || die "missing $IMT_SRC/.config"
  [[ -f "$fragment" ]] || die "missing $fragment"
  cd "$IMT_SRC"
  ensure_gfc_package_index
  local tmp merged key line pkg skipped=0
  tmp="$(mktemp)"
  merged="$(mktemp)"
  cp .config "$tmp"
  while IFS= read -r line; do
    [[ "$line" =~ ^CONFIG_PACKAGE_ ]] || continue
    key="${line%%=*}"
    pkg="${key#CONFIG_PACKAGE_}"
    if grep -q "config PACKAGE_${pkg}" tmp/.config-package.in 2>/dev/null; then
      echo "$line" >>"$merged"
    else
      log "WARN: skip $key (no Kconfig symbol)"
      skipped=$((skipped + 1))
    fi
  done <"$fragment"
  # Required bandwidth + expand + r16 baseline services must never be silently skipped.
  for pkg in tc-tiny kmod-sched-core kmod-ifb resize2fs parted partx-utils losetup \
    kmod-tcp-bbr kmod-sched luci-theme-bootstrap luci-mod-admin-full \
    dropbear openssh-client openssh-keygen uhttpd rpcd odhcpd-ipv6only \
    kmod-tun kmod-nft-core kmod-nft-netdev kmod-dummy kmod-veth nftables-json \
    kmod-wireguard kmod-udptunnel4 kmod-udptunnel6 \
    kmod-crypto-lib-chacha20poly1305 kmod-crypto-lib-chacha20 kmod-crypto-lib-poly1305 \
    kmod-crypto-lib-curve25519 kmod-crypto-kpp kmod-crypto-hash \
    wireguard-tools openvpn-openssl kmod-amneziawg amneziawg-tools kmod-gre; do
    grep -q "^CONFIG_PACKAGE_${pkg}=y$" "$merged" \
      || die "merge skipped required CONFIG_PACKAGE_${pkg}=y (Kconfig missing? feeds install parted/luci/openssh?)"
  done
  while IFS= read -r line; do
    [[ "$line" =~ ^CONFIG_PACKAGE_ ]] || continue
    key="${line%%=*}"
    scrub_package_config_lines "$tmp" "$key"
  done <"$merged"
  cat "$tmp" "$merged" >.config
  rm -f "$tmp" "$merged"
  # Stale invalid symbols from older fragments (HTB is inside kmod-sched-core;
  # partx binary is in partx-utils — there is no Package: partx).
  sed -i \
    -e '/^CONFIG_PACKAGE_kmod-sched-htb=/d;/^# CONFIG_PACKAGE_kmod-sched-htb is not set$/d' \
    -e '/^CONFIG_PACKAGE_partx=/d;/^# CONFIG_PACKAGE_partx is not set$/d' \
    .config
  # Force-disable ImmortalWrt stock packages that break package/install.
  # GFC uses luci-base + luci-app-gfc + theme/mod-admin-full; fw4 is stopped at firstboot.
  local disable_pkgs=(
    default-settings
    default-settings-chn
    kmod-nft-fullcone
    firewall4
    luci-app-firewall
    luci
    luci-light
    luci-ssl
    luci-ssl-openssl
    luci-ssl-nginx
    luci-i18n-firewall-zh-cn
    luci-i18n-firewall-en
    kmod-r8168
    kmod-r8101
    kmod-r8125
    kmod-r8126
    kmod-usb-net-rtl8152-vendor
  )
  for pkg in "${disable_pkgs[@]}"; do
    scrub_package_config_lines .config "CONFIG_PACKAGE_${pkg}"
    echo "# CONFIG_PACKAGE_${pkg} is not set" >>.config
  done
  # Catch any remaining luci firewall i18n / realtek vendor symbols.
  while IFS= read -r key; do
    [[ -n "$key" ]] || continue
    scrub_package_config_lines .config "$key"
    echo "# ${key} is not set" >>.config
  done < <(grep -E '^CONFIG_PACKAGE_(luci-i18n-.*firewall|kmod-r81[0-9]*).*=(y|m)$' .config \
    | sed 's/=.*//' || true)
  grep -q '^CONFIG_PACKAGE_gfc-client=y$' .config || die "CONFIG_PACKAGE_gfc-client not in .config after merge"
  grep -q '^CONFIG_PACKAGE_luci-base=y$' .config || die "CONFIG_PACKAGE_luci-base not in .config after merge"
  log "merged gfc-packages.config (skipped=$skipped); disabled fw4/fullcone/luci-meta/luci-light/realtek-oob"
  merge_gfc_boot_config
}

# OpenWrt image install list comes from Kconfig package-y + pkginfo/*.install.
refresh_build_metadata() {
  ensure_gfc_package_index
}

ensure_feeds_only() {
  cd "$IMT_SRC"
  [[ -d package/feeds/gfc/gfc-client ]] \
    || die "package/feeds/gfc/gfc-client missing after register_feed"
  [[ ! -e package/gfc-client && ! -e package/luci-app-gfc && ! -e package/gfc ]] \
    || die "legacy package/gfc* still present — re-run register_feed"
  grep 'Source-Makefile: package/feeds/gfc/gfc-client/Makefile' tmp/.packageinfo >/dev/null \
    || die "packageinfo still not on feeds path — re-run register_feed"
  log "feed path OK: package/feeds/gfc/gfc-client"
}

verify_dotconfig() {
  local pkg
  cd "$IMT_SRC"
  grep -q '^CONFIG_PACKAGE_gfc-client=y$' .config || die ".config missing CONFIG_PACKAGE_gfc-client=y"
  grep -q '^CONFIG_PACKAGE_luci-app-gfc=y$' .config || die ".config missing CONFIG_PACKAGE_luci-app-gfc=y"
  if ! grep -q '^CONFIG_PACKAGE_kmod-amneziawg=y$' .config; then
    die "AmneziaWG packages missing from .config — add an amneziawg package feed providing kmod-amneziawg + amneziawg-tools, then re-run"
  fi
  for pkg in tc-tiny kmod-sched-core kmod-ifb kmod-tcp-bbr kmod-sched resize2fs parted partx-utils losetup \
    luci-theme-bootstrap luci-mod-admin-full dropbear openssh-client openssh-keygen uhttpd rpcd odhcpd-ipv6only \
    kmod-tun kmod-nft-core kmod-nft-netdev kmod-dummy kmod-veth nftables-json \
    kmod-wireguard kmod-udptunnel4 kmod-udptunnel6 \
    kmod-crypto-lib-chacha20poly1305 kmod-crypto-lib-chacha20 kmod-crypto-lib-poly1305 \
    kmod-crypto-lib-curve25519 kmod-crypto-kpp kmod-crypto-hash \
    wireguard-tools openvpn-openssl kmod-amneziawg amneziawg-tools kmod-gre; do
    grep -q "^CONFIG_PACKAGE_${pkg}=y$" .config || die ".config missing CONFIG_PACKAGE_${pkg}=y"
    # Must use if/then: under set -e, "grep -q && die" returns 1 when absent and aborts the script.
    if grep -qE "^# CONFIG_PACKAGE_${pkg} is not set$" .config; then
      die ".config still has '# CONFIG_PACKAGE_${pkg} is not set' alongside =y"
    fi
  done
  for pkg in default-settings default-settings-chn kmod-nft-fullcone firewall4 luci-app-firewall luci \
    luci-light luci-ssl luci-ssl-openssl luci-ssl-nginx luci-i18n-firewall-zh-cn \
    kmod-r8168 kmod-r8101 kmod-r8125 kmod-r8126 kmod-usb-net-rtl8152-vendor; do
    if grep -qE "^CONFIG_PACKAGE_${pkg}=y$" .config; then
      die ".config still enables CONFIG_PACKAGE_${pkg}=y (must be disabled for GFC OEM)"
    fi
  done
  grep -q '^CONFIG_GRUB_CONSOLE=y$' .config || die ".config missing CONFIG_GRUB_CONSOLE=y"
  grep -q 'GFC_VGA_CONSOLE_LAST' "$IMT_SRC/target/linux/x86/image/Makefile" \
    || die "x86 image Makefile missing GFC_VGA_CONSOLE_LAST — merge_gfc_boot_config did not patch"
  log ".config OK: gfc + luci-base + GRUB VGA-last patch; fw4/fullcone/luci-meta/luci-light/realtek-oob off"
}

# tc-tiny installs binary at /usr/libexec/tc-tiny; /sbin/tc is ALTERNATIVES symlink.
rootfs_has_tc() {
  local root="$1"
  [[ -x "$root/sbin/tc" || -x "$root/usr/sbin/tc" || -x "$root/usr/libexec/tc-tiny" \
    || -x "$root/usr/libexec/tc-full" || -x "$root/usr/libexec/tc-bpf" ]]
}

prepare_gfc_env() {
  local env_dir="$GFC_DEPLOY/package/files/etc/gfc-client"
  [[ -f "$env_dir/gfc.env" ]] || cp "$env_dir/gfc.env.example" "$env_dir/gfc.env"
  cd "$GFC_REPO"
  go mod tidy
}

# ImmortalWrt prepare_rootfs copies $IMT_SRC/files into rootfs (and per-fs images).
link_image_files_overlay() {
  local src="$GFC_DEPLOY/image/files"
  local dst="$IMT_SRC/files"
  [[ -d "$src/etc/uci-defaults" ]] || die "missing image overlay: $src"
  [[ -f "$src/etc/uci-defaults/95-gfc-rootpt-resize" ]] || die "missing 95-gfc-rootpt-resize in $src"
  [[ -f "$src/etc/uci-defaults/96-gfc-rootfs-resize" ]] || die "missing 96-gfc-rootfs-resize in $src"
  [[ -f "$src/etc/uci-defaults/99-gfc-firstboot" ]] || die "missing 99-gfc-firstboot in $src"
  [[ -f "$src/etc/opkg/distfeeds.conf" ]] || die "missing etc/opkg/distfeeds.conf in $src"
  [[ -f "$src/etc/sysctl.d/12-gfc-bbr.conf" ]] || die "missing etc/sysctl.d/12-gfc-bbr.conf in $src"
  # Only check active feed lines (comments may mention old mirrors).
  if ! grep -E '^[[:space:]]*src/' "$src/etc/opkg/distfeeds.conf" \
    | grep -q 'downloads.immortalwrt.org'; then
    die "distfeeds.conf active src lines must use downloads.immortalwrt.org"
  fi
  if grep -E '^[[:space:]]*src/' "$src/etc/opkg/distfeeds.conf" \
    | grep -qiE 'vsean|mirrors\.vsean'; then
    die "distfeeds.conf still has active src line pointing at vsean mirror"
  fi
  # Copy (not symlink) so kmods URL rewrite does not dirty the sip-proxy tree.
  if [[ -L "$dst" || -e "$dst" ]]; then
    rm -rf "$dst"
  fi
  mkdir -p "$dst"
  if command -v rsync >/dev/null 2>&1; then
    rsync -a --delete "$src/" "$dst/"
  else
    cp -a "$src/." "$dst/"
  fi
  rewrite_distfeeds_kmods_for_build_tree "$dst/etc/opkg/distfeeds.conf" \
    || log "WARN: keep packaged kmods URL (see comments in distfeeds.conf)"
  log "ImmortalWrt files overlay: $dst <= $src (copy)"
}

# Map build-tree kernel vermagic → immortalwrt_kmods URL (or drop the line if CDN has no match).
# Baked kmods (e.g. kmod-tcp-bbr via gfc-packages.config) do NOT depend on this feed.
rewrite_distfeeds_kmods_for_build_tree() {
  local conf=$1
  local vermagic_file kernel_ver hash kmods_dir url tmp
  vermagic_file="$(
    find "$IMT_SRC/build_dir" -path '*/linux-x86_64/linux-*/.vermagic' 2>/dev/null \
      | head -1
  )"
  [[ -n "$vermagic_file" && -f "$vermagic_file" ]] || {
    log "no .vermagic under build_dir — skip kmods URL rewrite"
    return 1
  }
  hash="$(tr -d '[:space:]' <"$vermagic_file")"
  [[ -n "$hash" ]] || return 1
  kernel_ver="$(basename "$(dirname "$vermagic_file")")"
  kernel_ver="${kernel_ver#linux-}"
  kmods_dir="${kernel_ver}-1-${hash}"
  # Prefer same release channel as other feeds; fall back to snapshots if present.
  for url in \
    "https://downloads.immortalwrt.org/releases/24.10.6/targets/x86/64/kmods/${kmods_dir}" \
    "https://downloads.immortalwrt.org/snapshots/targets/x86/64/kmods/${kmods_dir}"
  do
    if command -v curl >/dev/null 2>&1; then
      if curl -fsI -o /dev/null --connect-timeout 5 --max-time 15 "$url/" 2>/dev/null; then
        tmp="$(mktemp)"
        awk -v u="$url" '
          BEGIN { done=0 }
          /^[[:space:]]*src\/gz[[:space:]]+immortalwrt_kmods[[:space:]]+/ {
            print "src/gz immortalwrt_kmods " u
            done=1
            next
          }
          { print }
          END {
            if (!done)
              print "src/gz immortalwrt_kmods " u
          }
        ' "$conf" >"$tmp"
        mv "$tmp" "$conf"
        log "distfeeds immortalwrt_kmods → $url (from $vermagic_file)"
        return 0
      fi
    fi
  done
  # No public kmods for this vermagic (common on custom/snapshot trees).
  # Drop the feed so LuCI/opkg does not advertise incompatible 6.6.133 kmods.
  tmp="$(mktemp)"
  grep -Ev '^[[:space:]]*src/gz[[:space:]]+immortalwrt_kmods[[:space:]]+' "$conf" >"$tmp" || true
  mv "$tmp" "$conf"
  log "WARN: no CDN kmods for ${kmods_dir} — removed immortalwrt_kmods from distfeeds"
  log "      baked packages (kmod-tcp-bbr etc.) still come from this build tree"
  return 0
}

make_gfc_package() {
  local target="$1"
  shift
  cd "$IMT_SRC"
  make "$target/compile" -j1 V=s "$@"
}

build_packages() {
  cd "$IMT_SRC"
  make "package/feeds/gfc/gfc-client/clean" V=s 2>/dev/null || true
  log "compile gfc-client ipk"
  make_gfc_package "package/feeds/gfc/gfc-client" "GFC_CLIENT_SRC=$GFC_REPO"
  log "compile luci-app-gfc ipk"
  make_gfc_package "package/feeds/gfc/luci-app-gfc"
  find bin -name 'gfc-client*.ipk' -print | grep -q . || die "gfc-client ipk not produced"
  ensure_gfc_client_pkginfo
  # Kernel kmods first: OpenWrt `make package/<pkg>/compile` rebuilds a dirty
  # package/kernel/linux as a dep. If WireGuard crypto libs are missing, that
  # failure was previously mis-attributed to iproute2/tc-tiny.
  log "compile kernel kmods (veth / wireguard + crypto libs / sched)"
  make package/kernel/linux/compile -j"$JOBS" V=s \
    || die "package/kernel/linux compile failed (kmod-veth / kmod-wireguard / crypto libs)"
  # Bandwidth shaping: ensure tc-tiny (+ deps) are built before package/install.
  log "compile tc-tiny / kmod-sched-core / kmod-ifb (HTB shaping)"
  make package/network/utils/iproute2/compile -j"$JOBS" V=s \
    || die "iproute2 (tc-tiny) compile failed"
  find bin -name 'tc-tiny_*.ipk' -print | grep -q . \
    || die "tc-tiny ipk not produced — check CONFIG_PACKAGE_tc-tiny=y and iproute2 build"
  # Root expand tools:
  # - resize2fs: package/utils/e2fsprogs (Package: resize2fs)
  # - partx-utils: package/utils/util-linux
  # - parted: packages feed → package/feeds/packages/parted (NOT package/utils/parted)
  log "compile resize2fs / partx-utils / parted (first-boot disk expand)"
  make package/utils/e2fsprogs/compile -j"$JOBS" V=s \
    || die "e2fsprogs tree compile failed (needed for resize2fs ipk)"
  make package/utils/util-linux/compile -j"$JOBS" V=s \
    || die "util-linux compile failed (needed for partx-utils ipk)"
  local parted_tgt=""
  if [[ -d package/feeds/packages/parted ]]; then
    parted_tgt=package/feeds/packages/parted
  elif [[ -d package/feeds/packages/utils/parted ]]; then
    parted_tgt=package/feeds/packages/utils/parted
  else
    log "parted feed path missing — feeds install -f parted"
    ./scripts/feeds install -f parted \
      || die "feeds install parted failed (packages feed required)"
    if [[ -d package/feeds/packages/parted ]]; then
      parted_tgt=package/feeds/packages/parted
    elif [[ -d package/feeds/packages/utils/parted ]]; then
      parted_tgt=package/feeds/packages/utils/parted
    else
      die "parted still missing under package/feeds/packages after feeds install"
    fi
  fi
  make "${parted_tgt}/compile" -j"$JOBS" V=s \
    || die "parted compile failed (target=${parted_tgt})"
  find bin -name 'resize2fs_*.ipk' -print | grep -q . \
    || die "resize2fs ipk not produced — use CONFIG_PACKAGE_resize2fs=y (not e2fsprogs alone)"
  find bin -name 'parted_*.ipk' -print | grep -q . \
    || die "parted ipk not produced — packages feed + CONFIG_PACKAGE_parted=y"
  find bin -name 'partx-utils_*.ipk' -print | grep -q . \
    || die "partx-utils ipk not produced — use CONFIG_PACKAGE_partx-utils=y (not partx)"
  find bin -name 'losetup_*.ipk' -print | grep -q . \
    || die "losetup ipk not produced — use CONFIG_PACKAGE_losetup=y"
  compile_r16_service_baseline
  compile_oem_vpn_packages
  compile_awg_packages
}

# Locate the AWG feed output dir: bin/packages/<ARCH_PACKAGES>/awg
# (feed packages land under per-feed subdirs when CONFIG_PER_FEED_REPO=y).
awg_output_dir() {
  cd "$IMT_SRC"
  local d arch
  for d in bin/packages/*/awg; do
    [[ -d "$d" ]] && { printf '%s\n' "$IMT_SRC/$d"; return 0; }
  done
  arch="$(detect_opkg_arch)"
  printf '%s/bin/packages/%s/awg\n' "$IMT_SRC" "$arch"
}

# kmod-amneziawg is a KernelPackage: the awg feed Makefile does
# `define KernelPackage/amneziawg` + `$(eval $(call KernelPackage,amneziawg))`,
# which inherits KernelPackage/Defaults → PKGFLAGS+=nonshared (include/kernel.mk).
# Nonshared packages land in the TARGET packages dir, NOT the shared feed dir:
#   bin/targets/x86/64/packages/kmod-amneziawg_*.ipk
# amneziawg-tools (userspace, not a kmod) stays in bin/packages/<arch>/awg/.
awg_kmod_output_dir() {
  printf '%s/bin/targets/x86/64/packages\n' "$IMT_SRC"
}

# Find the freshly built kmod-amneziawg ipk. Prefer the target dir (the real
# nonshared landing spot); fall back to the feed dir and a recursive bin/ scan
# so a layout change never silently breaks the lookup.
# IMPORTANT: always return 0 (empty output when not found). Callers run under
# `set -euo pipefail`; if this returned non-zero, `ipk="$(find_awg_kmod_ipk)"`
# would exit the whole build silently (no ERROR line). Also `|| true` on each
# find|head pipeline: with pipefail a missing dir makes the pipeline non-zero.
find_awg_kmod_ipk() {
  cd "$IMT_SRC" || return 0
  local p tdir fdir
  tdir="bin/targets/x86/64/packages"
  fdir="$(awg_output_dir)"
  p="$(find "$tdir" -maxdepth 1 -type f -name 'kmod-amneziawg_*.ipk' 2>/dev/null | head -1 || true)"
  [[ -n "$p" ]] && { printf '%s/%s\n' "$IMT_SRC" "$p"; return 0; }
  p="$(find "$fdir" -maxdepth 1 -type f -name 'kmod-amneziawg_*.ipk' 2>/dev/null | head -1 || true)"
  [[ -n "$p" ]] && { printf '%s\n' "$p"; return 0; }
  p="$(find bin -type f -name 'kmod-amneziawg_*.ipk' 2>/dev/null | head -1 || true)"
  [[ -n "$p" ]] && printf '%s/%s\n' "$IMT_SRC" "$p"
  return 0
}

# Print the awg index entries from BOTH the feed index (amneziawg-tools) and the
# target index (kmod-amneziawg, nonshared) so a stale/missing entry is visible.
log_awg_index_entries() {
  local awg_dir tdir
  awg_dir="$(awg_output_dir)"
  tdir="$(awg_kmod_output_dir)"
  log "awg index entries (feed=$awg_dir/Packages, target=$tdir/Packages):"
  grep -A14 -E '^Package: (kmod-amneziawg|amneziawg-tools)$' "$awg_dir/Packages" 2>/dev/null || true
  grep -A14 -E '^Package: kmod-amneziawg$' "$tdir/Packages" 2>/dev/null || true
}

# Remove every stale AmneziaWG ipk (any arch / any old vermagic) and the AWG
# feed's Packages index, so opkg can never resolve a bogus leftover candidate
# and `find bin -name '*amneziawg*.ipk'` cannot pass a stale file off as fresh.
clean_awg_output() {
  cd "$IMT_SRC"
  local awg_dir
  awg_dir="$(awg_output_dir)"
  log "clean stale awg ipks + index (awg_dir=$awg_dir)"
  find bin -type f -name 'kmod-amneziawg_*.ipk' -delete 2>/dev/null || true
  find bin -type f -name 'amneziawg-tools_*.ipk' -delete 2>/dev/null || true
  mkdir -p "$awg_dir"
  find "$awg_dir" -maxdepth 1 -type f \( \
    -name 'Packages' -o -name 'Packages.gz' -o -name 'Packages.manifest' \
    -o -name 'Packages.sig' -o -name 'index.json' \
  \) -delete 2>/dev/null || true
}

# Rebuild opkg Packages indexes so a freshly compiled feed ipk is actually
# visible to make package/install. make <pkg>/compile alone does NOT regenerate
# the index, and package/install's merge-index only rebuilds the merged index
# when it is missing — so drop the merged index to force a rebuild.
refresh_opkg_indexes() {
  cd "$IMT_SRC"
  log "refresh opkg package indexes (make package/index)"
  make package/index -j1 V=s >/dev/null 2>&1 \
    || log "WARN: make package/index exited nonzero (non-fatal if indexes still regenerate)"
  local p d
  while IFS= read -r p; do
    d="$(dirname "$p")"
    # Merged index dir holds symlinks to per-feed ipks; per-feed dirs hold real ipks.
    if find "$d" -maxdepth 1 -type l -name '*.ipk' 2>/dev/null | grep -q .; then
      log "drop stale merged index to force rebuild: $p"
      rm -f "$p" "${p}.gz" "${p}.manifest" "${p}.sig" "${d}/index.json" 2>/dev/null || true
    fi
  done < <(find bin/packages -maxdepth 2 -type f -name Packages 2>/dev/null)

  # make package/index only iterates PACKAGE_SUBDIRS = bin/packages/<arch>/*
  # (include/feeds.mk). It does NOT cover bin/targets/x86/64/packages — the
  # opkg "core" repo (src/gz %d_core %U/targets/%S/packages) where all nonshared
  # kmods land, including the out-of-tree kmod-amneziawg. package/install's opkg
  # reads that dir's Packages directly, so after we drop a freshly rebuilt kmod
  # ipk there we must regenerate its index or opkg reports
  # "cannot find dependency kmod-amneziawg". Replicate package/index's per-dir
  # invocation of scripts/ipkg-make-index.sh for the target dir only.
  local tdir="$IMT_SRC/bin/targets/x86/64/packages"
  local idxscript="$IMT_SRC/scripts/ipkg-make-index.sh"
  # ipkg-make-index.sh hashes each ipk via "$MKHASH sha256"; make normally
  # exports MKHASH, but a direct invocation without it dies with
  # "sha256: command not found" and leaves Packages stale — package/install then
  # fails with "cannot find dependency kmod-…" for every freshly rebuilt kmod.
  local mkhash="$IMT_SRC/staging_dir/host/bin/mkhash"
  if [[ -d "$tdir" && -x "$idxscript" ]]; then
    log "refresh target kmod Packages index: $tdir"
    if ( cd "$tdir" && MKHASH="$mkhash" \
      "$idxscript" . 2>/dev/null > Packages.manifest && \
      grep -vE '^(Maintainer|LicenseFiles|Source|SourceName|Require|SourceDateEpoch)' \
        Packages.manifest > Packages && \
      gzip -9nc Packages > Packages.gz ); then
      rm -f "$tdir/Packages.manifest" 2>/dev/null || true
    else
      log "WARN: target kmod index refresh failed — run 'make package/kernel/linux/compile' to regenerate $tdir/Packages"
    fi
  fi
}

# AmneziaWG: external src-git feed, incremental build does NOT build new =y pkgs.
# First compile here is for EARLY FAILURE detection (kernel module API compat).
# The kmod ABI is re-guaranteed against the *refreshed* kernel vermagic by
# rebuild_awg_after_kernel_refresh() right before make package/install.
compile_awg_packages() {
  local kmod_tgt="" tools_tgt="" cand awg_dir
  cd "$IMT_SRC"
  awg_dir="$(awg_output_dir)"
  log "compile kmod-amneziawg / amneziawg-tools (AWG dataplane) -> $awg_dir"
  clean_awg_output
  for cand in package/feeds/awg/kmod-amneziawg package/feeds/*/kmod-amneziawg; do
    [[ -d "$cand" ]] && kmod_tgt="$cand" && break
  done
  for cand in package/feeds/awg/amneziawg-tools package/feeds/*/amneziawg-tools; do
    [[ -d "$cand" ]] && tools_tgt="$cand" && break
  done
  if [[ -z "$kmod_tgt" || -z "$tools_tgt" ]]; then
    log "AWG feed packages not installed — registering feed"
    IMT_SRC="$IMT_SRC" bash "$GFC_DEPLOY/scripts/setup-amneziawg-feed.sh" install
    for cand in package/feeds/awg/kmod-amneziawg package/feeds/*/kmod-amneziawg; do
      [[ -d "$cand" ]] && kmod_tgt="$cand" && break
    done
    for cand in package/feeds/awg/amneziawg-tools package/feeds/*/amneziawg-tools; do
      [[ -d "$cand" ]] && tools_tgt="$cand" && break
    done
  fi
  [[ -n "$kmod_tgt" ]] || die "kmod-amneziawg missing under package/feeds (run setup-amneziawg-feed.sh)"
  [[ -n "$tools_tgt" ]] || die "amneziawg-tools missing under package/feeds (run setup-amneziawg-feed.sh)"
  make "${kmod_tgt}/compile" -j"$JOBS" V=s \
    || die "kmod-amneziawg compile failed (check kernel headers / module API)"
  make "${tools_tgt}/compile" -j"$JOBS" V=s \
    || die "amneziawg-tools compile failed"
  # kmod-amneziawg lands in the TARGET dir (nonshared KernelPackage);
  # amneziawg-tools lands in the feed dir $awg_dir.
  [[ -n "$(find_awg_kmod_ipk)" ]] \
    || die "kmod-amneziawg ipk not produced in $(awg_kmod_output_dir) — compile target ${kmod_tgt} failed?"
  find "$awg_dir" -maxdepth 1 -type f -name 'amneziawg-tools_*.ipk' | grep -q . \
    || die "amneziawg-tools ipk not produced in $awg_dir — compile target ${tools_tgt} failed?"
  log "AWG ipks present: kmod-amneziawg + amneziawg-tools (awg binary)"
  refresh_opkg_indexes
}

# kmod-amneziawg is an OUT-OF-TREE feed kmod: unlike in-tree kmods (rebuilt by
# prepare_package_install_abi's make package/kernel/linux/compile), it is NOT
# rebuilt when the kernel is cleaned+refreshed. If the vermagic changed, its
# Depends: kernel (=6.6.x~OLDHASH) no longer matches the current kernel, and
# make package/install fails with "cannot find dependency kmod-amneziawg" + the
# misleading "incompatible with the architectures configured" (see the note
# above prepare_package_install_abi). Recompile + reindex right before
# package/install so the ABI always matches the refreshed kernel.
rebuild_awg_after_kernel_refresh() {
  cd "$IMT_SRC"
  local hash awg_dir kmod_tgt="" tools_tgt="" cand ipk dep tools_ipk
  hash="$(read_build_vermagic)" || die "no .vermagic under build_dir — cannot match awg kmod ABI"
  awg_dir="$(awg_output_dir)"
  log "rebuild awg kmod/tools against current kernel vermagic=${hash} (awg_dir=$awg_dir)"

  # Fast path: existing ipks already match the current vermagic → only reindex.
  ipk="$(find_awg_kmod_ipk)"
  if [[ -n "$ipk" ]]; then
    dep="$(tar -xOf "$ipk" ./control.tar.gz 2>/dev/null | tar -xzO ./control 2>/dev/null \
      || tar -xOf "$ipk" control.tar.gz 2>/dev/null | tar -xzO control 2>/dev/null || true)"
    if printf '%s\n' "$dep" | grep -F "$hash" >/dev/null 2>&1; then
      tools_ipk="$(find "$awg_dir" -maxdepth 1 -type f -name 'amneziawg-tools_*.ipk' 2>/dev/null | head -1)"
      if [[ -n "$tools_ipk" ]]; then
        log "awg ipks already match vermagic ${hash} — skip recompile, refresh index only"
        refresh_opkg_indexes
        log_awg_index_entries
        return 0
      fi
    fi
  fi

  clean_awg_output
  for cand in package/feeds/awg/kmod-amneziawg package/feeds/*/kmod-amneziawg; do
    [[ -d "$cand" ]] && kmod_tgt="$cand" && break
  done
  for cand in package/feeds/awg/amneziawg-tools package/feeds/*/amneziawg-tools; do
    [[ -d "$cand" ]] && tools_tgt="$cand" && break
  done
  [[ -n "$kmod_tgt" ]] || die "kmod-amneziawg missing under package/feeds (run setup-amneziawg-feed.sh)"
  [[ -n "$tools_tgt" ]] || die "amneziawg-tools missing under package/feeds (run setup-amneziawg-feed.sh)"
  # clean first: package stamps may say "already compiled" against the OLD kernel.
  make "${kmod_tgt}/clean" -j1 V=s >/dev/null 2>&1 || true
  make "${kmod_tgt}/compile" -j"$JOBS" V=s \
    || die "kmod-amneziawg compile failed after kernel refresh (check kernel headers / module API)"
  make "${tools_tgt}/clean" -j1 V=s >/dev/null 2>&1 || true
  make "${tools_tgt}/compile" -j"$JOBS" V=s \
    || die "amneziawg-tools compile failed after kernel refresh"

  ipk="$(find_awg_kmod_ipk)"
  [[ -n "$ipk" ]] || die "kmod-amneziawg ipk not produced in $(awg_kmod_output_dir) after refresh"
  dep="$(tar -xOf "$ipk" ./control.tar.gz 2>/dev/null | tar -xzO ./control 2>/dev/null \
    || tar -xOf "$ipk" control.tar.gz 2>/dev/null | tar -xzO control 2>/dev/null || true)"
  printf '%s\n' "$dep" | grep -F "$hash" >/dev/null 2>&1 \
    || die "kmod-amneziawg ipk control missing vermagic ${hash} — ABI mismatch with current kernel: $(basename "$ipk")"
  find "$awg_dir" -maxdepth 1 -type f -name 'amneziawg-tools_*.ipk' | grep -q . \
    || die "amneziawg-tools ipk not produced in $awg_dir after refresh"
  log "awg kmod ABI OK: $(basename "$ipk") matches kernel vermagic ${hash}"

  refresh_opkg_indexes
  log_awg_index_entries
}

# r16-necessary services newly pinned in gfc-packages.config — must be compiled
# explicitly (incremental build does NOT run full package/compile).
compile_r16_service_baseline() {
  local openssh_tgt="" cand
  cd "$IMT_SRC"
  log "compile dropbear / openssh / uhttpd / rpcd / odhcpd (r16 service baseline)"

  [[ -d package/network/services/dropbear ]] \
    || die "dropbear source missing (expected package/network/services/dropbear)"
  make package/network/services/dropbear/compile -j"$JOBS" V=s \
    || die "dropbear compile failed"

  for cand in package/feeds/packages/openssh package/feeds/packages/net/openssh; do
    [[ -d "$cand" ]] && openssh_tgt=$cand && break
  done
  if [[ -z "$openssh_tgt" ]]; then
    log "openssh feed path missing — feeds install -f openssh-client openssh-keygen"
    ./scripts/feeds install -f openssh-client openssh-keygen \
      || die "feeds install openssh-client/openssh-keygen failed"
    for cand in package/feeds/packages/openssh package/feeds/packages/net/openssh; do
      [[ -d "$cand" ]] && openssh_tgt=$cand && break
    done
  fi
  [[ -n "$openssh_tgt" ]] || die "openssh still missing under package/feeds/packages after feeds install"
  make "${openssh_tgt}/compile" -j"$JOBS" V=s \
    || die "openssh compile failed (target=${openssh_tgt})"

  [[ -d package/network/services/uhttpd ]] \
    || die "uhttpd source missing"
  make package/network/services/uhttpd/compile -j"$JOBS" V=s \
    || die "uhttpd compile failed"

  [[ -d package/system/rpcd ]] \
    || die "rpcd source missing"
  make package/system/rpcd/compile -j"$JOBS" V=s \
    || die "rpcd compile failed"

  if [[ -d package/network/services/odhcpd ]]; then
    make package/network/services/odhcpd/compile -j"$JOBS" V=s \
      || die "odhcpd compile failed"
  else
    die "odhcpd source missing (expected package/network/services/odhcpd)"
  fi

  find bin -name 'dropbear_*.ipk' -print | grep -q . \
    || die "dropbear ipk not produced — check CONFIG_PACKAGE_dropbear=y"
  find bin -name 'openssh-client_*.ipk' -print | grep -q . \
    || die "openssh-client ipk not produced — check CONFIG_PACKAGE_openssh-client=y"
  find bin -name 'openssh-keygen_*.ipk' -print | grep -q . \
    || die "openssh-keygen ipk not produced — check CONFIG_PACKAGE_openssh-keygen=y"
  find bin -name 'uhttpd_*.ipk' -print | grep -q . \
    || die "uhttpd ipk not produced"
  find bin -name 'rpcd_*.ipk' -print | grep -q . \
    || die "rpcd ipk not produced"
  find bin -name 'odhcpd-ipv6only_*.ipk' -print | grep -q . \
    || find bin -name 'odhcpd_*.ipk' -print | grep -q . \
    || die "odhcpd(-ipv6only) ipk not produced"
  log "r16 service baseline ipks present"
}

# Future tunnel diversity — compile explicitly (incremental build skips new =y).
# Not GFC dataplane: do not enable openvpn/wg; do not change nft / sing-box.
compile_oem_vpn_packages() {
  local openvpn_tgt="" wg_tgt="" cand crypto
  cd "$IMT_SRC"
  log "compile kmod-wireguard / kmod-gre / wireguard-tools / openvpn-openssl (OEM future VPN; not dataplane)"

  make package/kernel/linux/compile -j"$JOBS" V=s \
    || die "package/kernel/linux compile failed while packing WireGuard kmods"
  find bin -name 'kmod-wireguard_*.ipk' -print | grep -q . \
    || die "kmod-wireguard ipk not produced — check CONFIG_PACKAGE_kmod-wireguard=y"
  find bin -name 'kmod-udptunnel4_*.ipk' -print | grep -q . \
    || die "kmod-udptunnel4 ipk not produced — WireGuard IPv4 UDP tunnel dep"
  find bin -name 'kmod-udptunnel6_*.ipk' -print | grep -q . \
    || die "kmod-udptunnel6 ipk not produced — WireGuard IPv6 UDP tunnel dep"
  find bin -name 'kmod-gre_*.ipk' -print | grep -q . \
    || die "kmod-gre ipk not produced — check CONFIG_PACKAGE_kmod-gre=y (GRE user tunnels)"
  for crypto in kmod-crypto-lib-chacha20poly1305 kmod-crypto-lib-chacha20 \
    kmod-crypto-lib-poly1305 kmod-crypto-lib-curve25519 kmod-crypto-kpp kmod-crypto-hash; do
    find bin -name "${crypto}_*.ipk" -print | grep -q . \
      || die "${crypto} ipk not produced — WireGuard crypto dep (OEM does not run oldconfig)"
  done

  for cand in package/network/utils/wireguard-tools \
    package/feeds/packages/wireguard-tools \
    package/feeds/packages/net/wireguard-tools; do
    [[ -d "$cand" ]] && wg_tgt=$cand && break
  done
  if [[ -z "$wg_tgt" ]]; then
    log "wireguard-tools path missing — feeds install -f wireguard-tools"
    ./scripts/feeds install -f wireguard-tools \
      || die "feeds install wireguard-tools failed"
    for cand in package/network/utils/wireguard-tools \
      package/feeds/packages/wireguard-tools \
      package/feeds/packages/net/wireguard-tools; do
      [[ -d "$cand" ]] && wg_tgt=$cand && break
    done
  fi
  [[ -n "$wg_tgt" ]] || die "wireguard-tools still missing after feeds install"
  make "${wg_tgt}/compile" -j"$JOBS" V=s \
    || die "wireguard-tools compile failed (target=${wg_tgt})"
  find bin -name 'wireguard-tools_*.ipk' -print | grep -q . \
    || die "wireguard-tools ipk not produced — check CONFIG_PACKAGE_wireguard-tools=y"

  for cand in package/feeds/packages/openvpn package/feeds/packages/net/openvpn; do
    [[ -d "$cand" ]] && openvpn_tgt=$cand && break
  done
  if [[ -z "$openvpn_tgt" ]]; then
    log "openvpn feed path missing — feeds install -f openvpn-openssl"
    ./scripts/feeds install -f openvpn-openssl \
      || die "feeds install openvpn-openssl failed (packages feed required)"
    for cand in package/feeds/packages/openvpn package/feeds/packages/net/openvpn; do
      [[ -d "$cand" ]] && openvpn_tgt=$cand && break
    done
  fi
  [[ -n "$openvpn_tgt" ]] || die "openvpn still missing under package/feeds/packages after feeds install"
  make "${openvpn_tgt}/compile" -j"$JOBS" V=s \
    || die "openvpn compile failed (target=${openvpn_tgt})"
  find bin -name 'openvpn-openssl_*.ipk' -print | grep -q . \
    || die "openvpn-openssl ipk not produced — check CONFIG_PACKAGE_openvpn-openssl=y (not Package: openvpn)"
  log "OEM VPN ipks present (openvpn/wg not enabled as GFC services)"
}

ensure_gfc_client_pkginfo() {
  local pkginfo="$STAGING_PKGINFO/gfc-client.default.install"
  cd "$IMT_SRC"
  # Always rewrite: older scripts wrongly wrote a file listing here.
  if [[ -f "$pkginfo" ]] && grep -qx 'gfc-client' "$pkginfo"; then
    log "pkginfo OK: $pkginfo"
  else
    log "fix/write gfc-client.default.install (must be package name, not file list)"
    synthesize_gfc_client_default_install
  fi
  grep -qx 'gfc-client' "$pkginfo" || die "gfc-client.default.install must contain exactly package name 'gfc-client'"
}

find_rootfs_dir() {
  if [[ -d "$ROOTFS_DIR" ]]; then
    printf '%s\n' "$ROOTFS_DIR"
    return 0
  fi
  find "$TARGET_BUILD" -maxdepth 1 -type d -name 'root-*' 2>/dev/null | head -1
}

detect_opkg_arch() {
  if [[ -n "${GFC_OPKG_ARCH:-}" ]]; then
    printf '%s\n' "$GFC_OPKG_ARCH"
    return 0
  fi
  local cfg="$IMT_SRC/.config"
  if [[ -f "$cfg" ]]; then
    local arch
    arch="$(grep -E '^CONFIG_TARGET_ARCH_PACKAGES=' "$cfg" | cut -d= -f2- | tr -d '"')"
    [[ -n "$arch" ]] && { printf '%s\n' "$arch"; return 0; }
    grep -q '^CONFIG_x86_64=y' "$cfg" && { printf '%s\n' x86_64; return 0; }
  fi
  printf '%s\n' x86_64
}

prepare_ipk_for_opkg() {
  local ipk=$1
  if head -c 8 "$ipk" | grep -q '^!<arch>'; then
    printf '%s\n' "$ipk"
    return 0
  fi
  if tar tf "$ipk" debian-binary >/dev/null 2>&1; then
    printf '%s\n' "$ipk"
    return 0
  fi
  if file -b "$ipk" | grep -qi '^gzip compressed'; then
    local tmp
    tmp="$(mktemp /tmp/gfc-ipk.XXXXXX)"
    gunzip -c "$ipk" >"$tmp"
    printf '%s\n' "$tmp"
    return 0
  fi
  printf '%s\n' "$ipk"
}

rootfs_has_gfc_opkg() {
  local root=$1
  [[ -f "$root/usr/lib/opkg/info/gfc-client.control" ]] \
    || grep -q '^Package: gfc-client$' "$root/usr/lib/opkg/status" 2>/dev/null
}

synthesize_gfc_client_default_install() {
  # OpenWrt PACKAGE_INSTALL_FILES: each *.default.install contains PACKAGE NAMES
  # (one per line), NOT a file listing. package/Makefile does:
  #   opkg install $(opkg_package_files $(cat *.install))
  local out="$STAGING_PKGINFO/gfc-client.default.install"
  mkdir -p "$STAGING_PKGINFO"
  printf '%s\n' gfc-client >"$out"
  log "wrote $out (package name only — required for opkg_install_list)"
}

validate_ipk() {
  local ipk="$1"
  [[ -f "$ipk" ]] || die "ipk not found: $ipk"
  [[ -s "$ipk" ]] || die "ipk empty (compile may have failed): $ipk"
  if ! file -b "$ipk" | grep -qiE 'ar archive|debian|gzip|tar|zip'; then
    die "ipk not a valid archive: $ipk ($(file -b "$ipk"))"
  fi
}

find_newest_ipk() {
  local pattern=$1
  find "$IMT_SRC/bin" -name "$pattern" -type f -printf '%T@ %p\n' 2>/dev/null \
    | sort -rn | head -1 | cut -d' ' -f2-
}

find_gfc_ipk() {
  local ipk
  ipk="$(find_newest_ipk 'gfc-client_*.ipk')"
  [[ -n "$ipk" ]] || return 1
  validate_ipk "$ipk"
  printf '%s\n' "$ipk"
}

find_luci_ipk() {
  local ipk
  ipk="$(find_newest_ipk 'luci-app-gfc_*.ipk')"
  [[ -n "$ipk" ]] || return 1
  validate_ipk "$ipk"
  printf '%s\n' "$ipk"
}

# Bust rootfs + image outputs. Do NOT call make target/install alone after this —
# OpenWrt may skip package/install when stamps exist, then tar/mksquashfs fails on missing root-x86.
force_rootfs() {
  cd "$IMT_SRC"
  log "bust rootfs + image cache (keep package build_dir/ipk)"
  rm -rf "$TARGET_BUILD"/root-*
  rm -rf "$LINUX_BUILD"/root.squashfs "$LINUX_BUILD"/root.ext4 "$LINUX_BUILD"/tmp
  rm -f "$TARGET_BUILD/stamp/.rootfs_installed"
  rm -f "$TARGET_BUILD/stamp/.target_install"
  rm -f "$IMT_SRC/bin/targets/x86/64/"*.manifest
  rm -f "$IMT_SRC/bin/targets/x86/64/"*rootfs.tar.gz
  rm -f "$IMT_SRC/bin/targets/x86/64/"*ext4*combined*efi*.img.gz
}

# package/install resolves every kmod via Depends: kernel (= VER~HASH-rN).
# If that exact kernel_*.ipk is missing from bin/targets/x86/64/packages/, OR
# bin/ still mixes an older vermagic (c2bd4df8 vs 57887482), opkg reports
# "cannot find dependency kernel" + misleading "incompatible architectures"
# for EVERY package. Always refresh unless GFC_SKIP_KERNEL_REFRESH=1.
read_build_vermagic() {
  local vermagic_file
  vermagic_file="$(
    find "$IMT_SRC/build_dir" -path '*/linux-x86_64/linux-*/.vermagic' 2>/dev/null \
      | head -1
  )"
  [[ -n "$vermagic_file" && -f "$vermagic_file" ]] || return 1
  tr -d '[:space:]' <"$vermagic_file"
}

read_build_kernel_ver() {
  local vermagic_file
  vermagic_file="$(
    find "$IMT_SRC/build_dir" -path '*/linux-x86_64/linux-*/.vermagic' 2>/dev/null \
      | head -1
  )"
  [[ -n "$vermagic_file" && -f "$vermagic_file" ]] || return 1
  local d
  d="$(basename "$(dirname "$vermagic_file")")"
  printf '%s\n' "${d#linux-}"
}

verify_kernel_ipk_for_install() {
  local hash=$1 kernel_ver=$2
  local pkgdir="$IMT_SRC/bin/targets/x86/64/packages"
  local ipk ver
  [[ -d "$pkgdir" ]] || die "missing $pkgdir after kernel rebuild"
  ipk="$(find "$pkgdir" -maxdepth 1 -name "kernel_${kernel_ver}~${hash}*.ipk" 2>/dev/null | head -1)"
  [[ -n "$ipk" ]] || die "missing $pkgdir/kernel_${kernel_ver}~${hash}*.ipk (package/install cannot resolve kmods)"
  ver="$(
    tar -xOf "$ipk" ./control.tar.gz 2>/dev/null | tar -xzO ./control 2>/dev/null \
      || tar -xOf "$ipk" control.tar.gz 2>/dev/null | tar -xzO control 2>/dev/null \
      || true
  )"
  ver="$(printf '%s\n' "$ver" | awk -F': ' '/^Version:/{print $2; exit}')"
  [[ -n "$ver" ]] || die "cannot read Version from $ipk"
  [[ "$ver" == "${kernel_ver}~${hash}-"* ]] \
    || die "kernel ipk Version=$ver does not match build ${kernel_ver}~${hash}-* ($ipk)"
  log "kernel ipk OK: $(basename "$ipk") Version=$ver"
}

# firewall depends on kmod-ipt-fullconenat, but this out-of-tree module is not
# produced by package/kernel/linux. The ABI refresh above deletes every kmod ipk,
# so rebuild it explicitly before opkg resolves package/install dependencies.
ensure_fullconenat_kmod_ipk() {
  cd "$IMT_SRC"
  grep -q '^CONFIG_PACKAGE_kmod-ipt-fullconenat=[ym]' .config || return 0
  log "compile kmod-ipt-fullconenat (firewall dependency)"
  make package/network/utils/fullconenat/compile -j"$JOBS" V=s \
    || die "fullconenat compile failed (firewall needs kmod-ipt-fullconenat)"
  find bin/targets/x86/64/packages -maxdepth 1 -type f \
    -name 'kmod-ipt-fullconenat_*.ipk' 2>/dev/null | grep -q . \
    || die "kmod-ipt-fullconenat ipk not produced for package/install"
}

prepare_package_install_abi() {
  local hash kernel_ver pkgdir mixed
  cd "$IMT_SRC"
  hash="$(read_build_vermagic)" || die "no .vermagic under build_dir — compile target/linux first"
  kernel_ver="$(read_build_kernel_ver)" || die "cannot parse kernel version from build_dir"
  pkgdir="bin/targets/x86/64/packages"
  log "prepare package/install ABI: kernel=${kernel_ver} vermagic=${hash}"

  if [[ "${GFC_SKIP_KERNEL_REFRESH:-0}" == "1" ]]; then
    log "GFC_SKIP_KERNEL_REFRESH=1 — only verify existing kernel ipk"
    verify_kernel_ipk_for_install "$hash" "$kernel_ver"
    ensure_fullconenat_kmod_ipk
    verify_trans_kmod_ipks "$hash" "$kernel_ver"
    verify_oem_vpn_kmod_ipks "$hash" "$kernel_ver"
    return 0
  fi

  # Any Packages index mentioning a different 6.6.x~hash means mixed ABI.
  mixed=0
  while IFS= read -r pkg_index; do
    [[ -f "$pkg_index" ]] || continue
    if grep -E "kernel \(= 6\.6\.[0-9]+~[0-9a-f]+" "$pkg_index" 2>/dev/null \
      | grep -v "~${hash}" >/dev/null 2>&1; then
      mixed=1
      log "mixed kernel ABI in $pkg_index"
      break
    fi
  done < <(find bin -type f -name Packages 2>/dev/null)

  # CRITICAL: do NOT wipe the whole target packages dir.
  # OpenWrt puts nonshared packages there (base-files, etc.). Wiping it then only
  # rebuilding kernel left package/install without base-files → no /etc/rc.common
  # and bogus "./etc/rc.common: No such file" during enable (and broken images).
  mkdir -p "$pkgdir"
  log "refresh kernel/kmod ipks only under $pkgdir (preserve base-files and other nonshared)"
  find "$pkgdir" -maxdepth 1 -type f \( \
    -name 'kernel_*.ipk' -o -name 'kmod-*.ipk' \
    -o -name 'Packages' -o -name 'Packages.gz' -o -name 'Packages.sig' -o -name 'Packages.manifest' \
  \) -delete 2>/dev/null || true
  # Drop out-of-tree Realtek leftovers that often pin an old vermagic.
  find bin -type f \( \
    -name 'kmod-r8101_*.ipk' -o -name 'kmod-r8125_*.ipk' -o -name 'kmod-r8126_*.ipk' \
    -o -name 'kmod-r8168_*.ipk' -o -name 'kmod-usb-net-rtl8152-vendor_*.ipk' \
  \) -delete 2>/dev/null || true

  log "clean + compile package/kernel/linux (produces kernel_*.ipk + kmods)"
  make package/kernel/linux/clean V=s 2>/dev/null || true
  make target/linux/compile -j"$JOBS" V=s \
    || die "target/linux/compile failed"
  make package/kernel/linux/compile -j"$JOBS" V=s \
    || die "package/kernel/linux/compile failed"
  verify_kernel_ipk_for_install "$hash" "$kernel_ver"
  ensure_fullconenat_kmod_ipk
  verify_trans_kmod_ipks "$hash" "$kernel_ver"
  verify_oem_vpn_kmod_ipks "$hash" "$kernel_ver"

  # Always ensure base-files ipk exists and contains /etc/rc.common.
  ensure_base_files_ipk

  # Do NOT run full `make package/compile` here — it rebuilds the whole tree and
  # commonly fails on an unrelated package under -jN. Userspace ipks stay in
  # bin/packages/x86_64/. Opt-in: GFC_FULL_PACKAGE_COMPILE=1
  if [[ "${GFC_FULL_PACKAGE_COMPILE:-0}" == "1" ]]; then
    log "GFC_FULL_PACKAGE_COMPILE=1 — make package/compile"
    if ! BUILD_LOG=1 make package/compile -j"$JOBS" V=s; then
      die "full package/compile failed — see logs/package/*/compile.txt or recover-package-install.sh"
    fi
    make package/index -j1 V=s 2>/dev/null || true
  fi
  verify_kernel_ipk_for_install "$hash" "$kernel_ver"
  verify_required_gfc_ipks
  ensure_base_files_ipk

  if [[ "$mixed" -eq 1 ]]; then
    log "note: had mixed ABI indexes before refresh; re-check for leftover stale hashes"
    while IFS= read -r pkg_index; do
      [[ -f "$pkg_index" ]] || continue
      if grep -E "kernel \(= 6\.6\.[0-9]+~[0-9a-f]+" "$pkg_index" 2>/dev/null \
        | grep -v "~${hash}" >/dev/null 2>&1; then
        log "WARN: still stale ABI in $pkg_index — removing that Packages file"
        rm -f "$pkg_index" "${pkg_index}.gz" "${pkg_index}.sig" 2>/dev/null || true
      fi
    done < <(find bin -type f -name Packages 2>/dev/null)
  fi
  log "package/install ABI ready (kernel refreshed; base-files preserved/rebuilt)"
}

# base-files is nonshared → lives in bin/targets/.../packages/. Must contain rc.common.
ensure_base_files_ipk() {
  local src_rc lib
  cd "$IMT_SRC"
  src_rc="package/base-files/files/etc/rc.common"
  [[ -f "$src_rc" ]] || die "missing $src_rc in ImmortalWrt tree — checkout is broken"
  lib="$GFC_DEPLOY/scripts/gfc-base-files-lib.sh"
  [[ -f "$lib" ]] || die "missing $lib"
  # shellcheck disable=SC1090
  source "$lib"

  if find bin/targets/x86/64/packages -maxdepth 1 -name 'base-files_*.ipk' -type f 2>/dev/null | grep -q . \
    && [[ -f "$(gfc_base_files_staging_rc "$IMT_SRC")" ]]; then
    if gfc_assert_base_files_built; then
      return 0
    fi
  fi

  log "compiling package/base-files (conffile find warnings for network/system are OK)"
  make package/base-files/clean V=s 2>/dev/null || true
  rm -rf build_dir/target-x86_64_musl/linux-x86_64/base-files
  make package/base-files/compile -j"$JOBS" V=s \
    || die "package/base-files/compile failed"
  gfc_assert_base_files_built || die "base-files assert failed after compile"
}

# Ensure GFC OEM runtime packages were actually built (not only kernel).
verify_required_gfc_ipks() {
  local name missing=0
  local pkgs=(
    gfc-client luci-app-gfc luci-base luci-theme-bootstrap luci-mod-admin-full
    sing-box unbound-daemon unbound-checkconf dnsmasq-full
    tc-tiny kmod-sched-core kmod-sched kmod-ifb kmod-tcp-bbr kmod-tun kmod-nft-core
    kmod-nft-netdev kmod-dummy kmod-veth
    kmod-wireguard kmod-udptunnel4 kmod-udptunnel6
    kmod-crypto-lib-chacha20poly1305 kmod-crypto-lib-chacha20 kmod-crypto-lib-poly1305
    kmod-crypto-lib-curve25519 kmod-crypto-kpp kmod-crypto-hash
    wireguard-tools openvpn-openssl kmod-gre
    nftables-json curl wget-ssl tcpdump iftop bmon autossh dropbear
    openssh-client openssh-keygen uhttpd rpcd odhcpd-ipv6only
    libcap libcap-bin ca-bundle ip-full resize2fs parted partx-utils losetup
  )
  log "verify required GFC ipks under bin/"
  for name in "${pkgs[@]}"; do
    if find bin -type f -name "${name}_*.ipk" 2>/dev/null | grep -q .; then
      :
    else
      log "MISSING ipk: ${name}_*.ipk"
      missing=1
    fi
  done
  [[ "$missing" -eq 0 ]] || die "required GFC packages missing after package/compile — check .config / feeds"
  log "required GFC ipks present"
}

# Transparent steal: dummy (DNS VIP) + veth (punt RX) + nft_fwd_netdev.
# OpenWrt kmod filenames omit vermagic (kmod-dummy_6.6.143-r1_*.ipk). ABI is
# Depends: kernel (=6.6.143~<vermagic>-1) — no space after '=' (kernel ipk uses
# 6.6.143~<vermagic>-r1). Matching "kernel (= VER~HASH" falsely rejected a
# just-built ipk and is not a dataplane/contract change.
verify_trans_kmod_ipks() {
  local hash="${1:-}" kernel_ver="${2:-}" name ipk dep ko
  cd "$IMT_SRC"
  if [[ -z "$hash" ]]; then
    hash="$(read_build_vermagic)" || die "no .vermagic under build_dir"
  fi
  if [[ -z "$kernel_ver" ]]; then
    kernel_ver="$(read_build_kernel_ver)" || die "cannot parse kernel version from build_dir"
  fi
  for name in kmod-dummy kmod-veth kmod-nft-netdev; do
    grep -q "^CONFIG_PACKAGE_${name}=y$" .config \
      || die ".config missing CONFIG_PACKAGE_${name}=y (transparent dataplane)"
    ipk="$(find bin/targets/x86/64/packages -maxdepth 1 -type f -name "${name}_*.ipk" 2>/dev/null | head -1)"
    [[ -n "$ipk" ]] || die "missing ${name}_*.ipk in targets/x86/64/packages — CONFIG_DUMMY / CONFIG_VETH / NFT_FWD_NETDEV not built"
    dep="$(
      tar -xOf "$ipk" ./control.tar.gz 2>/dev/null | tar -xzO ./control 2>/dev/null \
        || tar -xOf "$ipk" control.tar.gz 2>/dev/null | tar -xzO control 2>/dev/null \
        || true
    )"
    printf '%s\n' "$dep" | grep -F "$hash" >/dev/null \
      || die "${name} ipk control missing vermagic ${hash}: $(basename "$ipk")"
    case "$name" in
      kmod-dummy) ko='dummy.ko' ;;
      kmod-veth) ko='veth.ko' ;;
      kmod-nft-netdev) ko='nft_fwd_netdev.ko' ;;
    esac
    if ! tar -xOf "$ipk" ./data.tar.gz 2>/dev/null | tar -tz 2>/dev/null | grep -E "/${ko}(\.gz|\.xz)?$" >/dev/null; then
      if ! tar -xOf "$ipk" data.tar.gz 2>/dev/null | tar -tz 2>/dev/null | grep -E "/${ko}(\.gz|\.xz)?$" >/dev/null; then
        die "${name} ipk has no ${ko} — not an empty leftover"
      fi
    fi
  done
  log "transparent kmod ipks match kernel ${kernel_ver} vermagic ${hash}"
}

# ipkg data.tar may be listed with or without leading ./
ipk_contains_ko() {
  local ipk=$1 ko=$2
  tar -xOf "$ipk" ./data.tar.gz 2>/dev/null | tar -tz 2>/dev/null | grep -qE "/${ko}(\.gz|\.xz)?$" && return 0
  tar -xOf "$ipk" data.tar.gz 2>/dev/null | tar -tz 2>/dev/null | grep -qE "/${ko}(\.gz|\.xz)?$" && return 0
  return 1
}

# CRYPTO_KPP / CRYPTO_HASH are often CONFIG=y on x86 6.6, so kmod-crypto-kpp
# still builds an ipk (opkg Depends stub) with no kpp.ko.
kmod_is_builtin() {
  local ko=$1
  local vermagic_file linux_dir
  vermagic_file="$(
    find "$IMT_SRC/build_dir" -path '*/linux-x86_64/linux-*/.vermagic' 2>/dev/null | head -1
  )"
  [[ -n "$vermagic_file" && -f "$vermagic_file" ]] || return 1
  linux_dir="$(dirname "$vermagic_file")"
  [[ -f "$linux_dir/modules.builtin" ]] || return 1
  grep -qE "/${ko}$" "$linux_dir/modules.builtin"
}

# True if any named .ko is in the ipk or built into vmlinux.
vpn_kmod_any_ko() {
  local ipk=$1
  local ko
  shift
  for ko in "$@"; do
    ipk_contains_ko "$ipk" "$ko" && return 0
    kmod_is_builtin "$ko" && return 0
  done
  return 1
}

# Future VPN kmods must ship in the same kernel ABI as transparent steal.
verify_oem_vpn_kmod_ipks() {
  local hash="${1:-}" kernel_ver="${2:-}" name ipk dep
  local -a kos
  cd "$IMT_SRC"
  if [[ -z "$hash" ]]; then
    hash="$(read_build_vermagic)" || die "no .vermagic under build_dir"
  fi
  if [[ -z "$kernel_ver" ]]; then
    kernel_ver="$(read_build_kernel_ver)" || die "cannot parse kernel version from build_dir"
  fi
  for name in kmod-wireguard kmod-udptunnel4 kmod-udptunnel6 \
    kmod-crypto-lib-chacha20poly1305 kmod-crypto-lib-chacha20 kmod-crypto-lib-poly1305 \
    kmod-crypto-lib-curve25519 kmod-crypto-kpp kmod-crypto-hash; do
    grep -q "^CONFIG_PACKAGE_${name}=y$" .config \
      || die ".config missing CONFIG_PACKAGE_${name}=y (OEM future VPN)"
    ipk="$(find bin/targets/x86/64/packages -maxdepth 1 -type f -name "${name}_*.ipk" 2>/dev/null | head -1)"
    [[ -n "$ipk" ]] || die "missing ${name}_*.ipk in targets/x86/64/packages — WireGuard kmod not built"
    dep="$(
      tar -xOf "$ipk" ./control.tar.gz 2>/dev/null | tar -xzO ./control 2>/dev/null \
        || tar -xOf "$ipk" control.tar.gz 2>/dev/null | tar -xzO control 2>/dev/null \
        || true
    )"
    printf '%s\n' "$dep" | grep -F "$hash" >/dev/null \
      || die "${name} ipk control missing vermagic ${hash}: $(basename "$ipk")"
    kos=()
    case "$name" in
      kmod-wireguard) kos=(wireguard.ko) ;;
      kmod-udptunnel4) kos=(udp_tunnel.ko) ;;
      kmod-udptunnel6) kos=(ip6_udp_tunnel.ko) ;;
      kmod-crypto-lib-chacha20poly1305) kos=(libchacha20poly1305.ko) ;;
      kmod-crypto-lib-chacha20) kos=(libchacha.ko chacha-x86_64.ko) ;;
      kmod-crypto-lib-poly1305) kos=(libpoly1305.ko poly1305-x86_64.ko) ;;
      # x86_64 arch impl often replaces libcurve25519-generic.ko
      kmod-crypto-lib-curve25519) kos=(libcurve25519-generic.ko libcurve25519.ko curve25519-x86_64.ko) ;;
      kmod-crypto-kpp) kos=(kpp.ko) ;;
      kmod-crypto-hash) kos=(crypto_hash.ko) ;;
    esac
    if vpn_kmod_any_ko "$ipk" "${kos[@]}"; then
      :
    elif [[ "$name" == kmod-crypto-kpp || "$name" == kmod-crypto-hash ]]; then
      log "${name}: no ${kos[*]} in ipk (kernel-builtin Depends stub, OK)"
    else
      die "${name} ipk has none of: ${kos[*]} — not an empty leftover"
    fi
  done
  log "OEM VPN kmod ipks match kernel ${kernel_ver} vermagic ${hash}"
}

# r16 必要 init.d must exist in ORIG (see config/gfc-initd-baseline.txt).
verify_orig_initd_baseline() {
  local orig="$1"
  local baseline="$GFC_DEPLOY/config/gfc-initd-baseline.txt"
  local name missing=0
  [[ -f "$baseline" ]] || die "missing init.d baseline: $baseline"
  [[ -d "$orig/etc/init.d" ]] || die "ORIG missing /etc/init.d"
  log "verify ORIG init.d against r16 baseline"
  while IFS= read -r name || [[ -n "$name" ]]; do
    name="${name%%#*}"
    name="$(echo "$name" | tr -d '[:space:]')"
    [[ -n "$name" ]] || continue
    if [[ ! -x "$orig/etc/init.d/$name" && ! -f "$orig/etc/init.d/$name" ]]; then
      log "MISSING init.d: $name"
      missing=1
    fi
  done <"$baseline"
  [[ "$missing" -eq 0 ]] || die "ORIG missing required init.d from gfc-initd-baseline.txt (r16 parity)"
  log "ORIG init.d baseline OK"
}

# OpenWrt openssh-* install binaries under /usr/libexec and register ALTERNATIVES
# for /usr/bin/ssh. ORIG is snapshotted BEFORE prepare_rootfs, so alternatives
# may be absent — create the runtime symlinks explicitly (image is packed from ORIG).
ensure_openssh_runtime_paths() {
  local root="$1"
  local ssh_bin keygen_bin
  ssh_bin=""
  keygen_bin=""
  if [[ -x "$root/usr/libexec/ssh-openssh" ]]; then
    ssh_bin="$root/usr/libexec/ssh-openssh"
  elif [[ -x "$root/usr/bin/ssh" ]]; then
    ssh_bin="$root/usr/bin/ssh"
  elif [[ -x "$root/bin/ssh" ]]; then
    ssh_bin="$root/bin/ssh"
  fi
  if [[ -x "$root/usr/libexec/ssh-keygen-openssh" ]]; then
    keygen_bin="$root/usr/libexec/ssh-keygen-openssh"
  elif [[ -x "$root/usr/bin/ssh-keygen" ]]; then
    keygen_bin="$root/usr/bin/ssh-keygen"
  elif [[ -x "$root/bin/ssh-keygen" ]]; then
    keygen_bin="$root/bin/ssh-keygen"
  fi
  if [[ -z "$ssh_bin" || -z "$keygen_bin" ]]; then
    log "openssh probe in $root:"
    ls -la "$root/usr/bin/ssh" "$root/usr/bin/ssh-keygen" \
      "$root/usr/libexec/ssh-openssh" "$root/usr/libexec/ssh-keygen-openssh" 2>/dev/null || true
    grep -E '^Package: openssh-(client|keygen)$' "$root/usr/lib/opkg/status" 2>/dev/null || true
    die "rootfs missing openssh-client/keygen files under $root (not installed into image)"
  fi
  mkdir -p "$root/usr/bin"
  if [[ ! -e "$root/usr/bin/ssh" ]]; then
    ln -sfn /usr/libexec/ssh-openssh "$root/usr/bin/ssh"
    log "created $root/usr/bin/ssh -> /usr/libexec/ssh-openssh"
  fi
  if [[ ! -e "$root/usr/bin/ssh-keygen" ]]; then
    ln -sfn /usr/libexec/ssh-keygen-openssh "$root/usr/bin/ssh-keygen"
    log "created $root/usr/bin/ssh-keygen -> /usr/libexec/ssh-keygen-openssh"
  fi
  [[ -x "$root/usr/bin/ssh" || -L "$root/usr/bin/ssh" ]] \
    || die "failed to provide /usr/bin/ssh in $root"
  [[ -x "$root/usr/bin/ssh-keygen" || -L "$root/usr/bin/ssh-keygen" ]] \
    || die "failed to provide /usr/bin/ssh-keygen in $root"
}

require_rootfs_populated() {
  local root="$1"
  [[ -d "$root" ]] || die "rootfs dir missing: $root (run make package/install first)"
  [[ -d "$root/etc" && -d "$root/usr" ]] \
    || die "rootfs dir incomplete: $root (package/install did not populate rootfs)"
}

install_rootfs() {
  cd "$IMT_SRC"
  prepare_package_install_abi
  # prepare_package_install_abi may clean+rebuild the kernel, changing the
  # vermagic. The out-of-tree kmod-amneziawg is NOT rebuilt by that step, so
  # recompile + reindex it here (ABI-verified) before opkg installs the rootfs.
  rebuild_awg_after_kernel_refresh
  log "package/install -> populate $ROOTFS_DIR (+ snapshot $ROOTFS_ORIG_DIR)"
  make package/install -j1 V=s
  require_rootfs_populated "$ROOTFS_DIR"
  [[ -d "$ROOTFS_ORIG_DIR" ]] || die "missing $ROOTFS_ORIG_DIR after package/install (Image/Manifest uses ORIG)"
  # base-files must be present. Build-time "./etc/rc.common: No such file" is ONLY
  # OK when the file exists in ORIG — if missing, enable failed and image is broken.
  assert_rootfs_base_files "$ROOTFS_DIR" with_rc_d
  assert_rootfs_base_files "$ROOTFS_ORIG_DIR" no_rc_d
  # OpenWrt order: CP → ORIG, then prepare_rootfs(Enabling) only on TARGET_DIR.
  # Images pack ORIG — must copy enabled rc.d (and inittab) back or services stay disabled.
  sync_prepare_rootfs_into_orig
  assert_rootfs_base_files "$ROOTFS_ORIG_DIR" with_rc_d
  if grep -qE 'gfc-client_.*\.ipk' "$IMT_SRC/tmp/opkg_install_list" 2>/dev/null; then
    log "opkg_install_list includes gfc-client ipk"
  else
    log "WARN: gfc-client still missing from opkg_install_list — will inject into TARGET_DIR + ORIG"
  fi
}

# After package/install: TARGET_DIR has Enabling; ORIG is pre-enable snapshot.
sync_prepare_rootfs_into_orig() {
  local root="$ROOTFS_DIR" orig="$ROOTFS_ORIG_DIR"
  [[ -d "$root/etc/rc.d" ]] || die "TARGET_DIR missing etc/rc.d after prepare_rootfs"
  mkdir -p "$orig/etc"
  rm -rf "$orig/etc/rc.d"
  cp -a "$root/etc/rc.d" "$orig/etc/rc.d"
  [[ -f "$root/etc/inittab" ]] && cp -a "$root/etc/inittab" "$orig/etc/inittab"
  [[ -f "$root/etc/rc.common" ]] && cp -a "$root/etc/rc.common" "$orig/etc/rc.common"
  local n
  n="$(find "$orig/etc/rc.d" -maxdepth 1 -name 'S*' 2>/dev/null | wc -l | tr -d ' ')"
  log "synced prepare_rootfs → ORIG (rc.d/S*=$n)"
  [[ "${n:-0}" -ge 5 ]] || die "ORIG still has too few S* after sync ($n)"
}

assert_rootfs_base_files() {
  local root=$1
  local mode=${2:-with_rc_d}
  local missing=0
  for f in \
    "$root/etc/rc.common" \
    "$root/sbin/init" \
    "$root/etc/inittab" \
    "$root/bin/busybox"
  do
    if [[ ! -e "$f" ]]; then
      log "ERROR: missing required rootfs file: $f"
      missing=1
    fi
  done
  if [[ "$missing" -ne 0 ]]; then
    die "rootfs incomplete under $root (base-files not installed). Fix:
  cd $IMT_SRC
  ls bin/packages/*/base/base-files_*.ipk bin/targets/*/packages/base-files_*.ipk 2>/dev/null
  make package/base-files/clean package/base-files/compile -j\${JOBS:-$(nproc)} V=s
  rm -rf build_dir/target-*/root-* build_dir/target-*/stamp/.rootfs_installed
  make package/install -j1 V=s
Then re-run rebuild-gfc-image.sh. Do NOT flash images built without /etc/rc.common."
  fi
  if [[ "$mode" == "with_rc_d" ]]; then
    local n
    n="$(find "$root/etc/rc.d" -maxdepth 1 -name 'S*' 2>/dev/null | wc -l | tr -d ' ')"
    if [[ "${n:-0}" -lt 5 ]]; then
      die "rootfs $root has almost no /etc/rc.d/S* ($n) — service enable missing. If this is ORIG, sync from TARGET_DIR after prepare_rootfs."
    fi
    log "rootfs base OK: rc.common + init + inittab + busybox; rc.d/S*=$n ($root)"
  else
    log "rootfs base OK: rc.common + init + inittab + busybox ($root, rc.d check skipped — pre-enable ORIG snapshot)"
  fi
}

# Manifest + images come from TARGET_DIR_ORIG. Inject must update BOTH trees.
sync_gfc_into_orig() {
  local root=$1
  local orig="${2:-$ROOTFS_ORIG_DIR}"
  [[ -d "$orig" ]] || die "ORIG rootfs missing: $orig"
  log "sync gfc from $(basename "$root") → $(basename "$orig") (required for Image/Manifest)"
  mkdir -p "$orig/usr/bin" "$orig/usr/lib" "$orig/etc" "$orig/usr/lib/opkg/info"
  # Canonical home: copy the real /gfc-client tree (app/bin/data) first so the
  # compat symlinks copied below resolve inside the ORIG snapshot (image+manifest).
  if [[ -d "$root/gfc-client" ]]; then
    rm -rf "$orig/gfc-client"
    cp -a "$root/gfc-client" "$orig/"
  fi
  for bin in gfc-api gfc-agent gfc-bootstrap; do
    [[ -f "$root/usr/bin/$bin" ]] && cp -a "$root/usr/bin/$bin" "$orig/usr/bin/$bin"
  done
  [[ -d "$root/usr/lib/gfc-client" ]] && rm -rf "$orig/usr/lib/gfc-client" && cp -a "$root/usr/lib/gfc-client" "$orig/usr/lib/"
  [[ -d "$root/etc/gfc-client" ]] && rm -rf "$orig/etc/gfc-client" && cp -a "$root/etc/gfc-client" "$orig/etc/"
  if [[ -d "$root/etc/uci-defaults" ]]; then
    mkdir -p "$orig/etc/uci-defaults"
    for f in "$root/etc/uci-defaults"/9*-gfc-*; do
      [[ -f "$f" ]] && cp -a "$f" "$orig/etc/uci-defaults/"
    done
  fi
  if [[ -d "$root/etc/hotplug.d" ]]; then
    mkdir -p "$orig/etc/hotplug.d"
    for sub in net iface; do
      if [[ -d "$root/etc/hotplug.d/$sub" ]]; then
        mkdir -p "$orig/etc/hotplug.d/$sub"
        for f in "$root/etc/hotplug.d/$sub"/99-gfc-*; do
          [[ -f "$f" ]] && cp -a "$f" "$orig/etc/hotplug.d/$sub/"
        done
      fi
    done
  fi
  [[ -d "$root/etc/init.d" ]] && for s in gfc-api gfc-agent gfc-unbound gfc-sing-box gfc-routing gfc-lan-dhcp; do
    [[ -f "$root/etc/init.d/$s" ]] && cp -a "$root/etc/init.d/$s" "$orig/etc/init.d/$s"
  done
  if [[ -f "$root/usr/lib/opkg/info/gfc-client.control" ]]; then
    cp -a "$root/usr/lib/opkg/info/gfc-client".* "$orig/usr/lib/opkg/info/" 2>/dev/null || true
  fi
  if grep -q '^Package: gfc-client$' "$root/usr/lib/opkg/status" 2>/dev/null; then
    if ! grep -q '^Package: gfc-client$' "$orig/usr/lib/opkg/status" 2>/dev/null; then
      awk '
        BEGIN { keep=0 }
        /^Package: gfc-client$/ { keep=1 }
        keep { print }
        keep && /^$/ { exit }
      ' "$root/usr/lib/opkg/status" >>"$orig/usr/lib/opkg/status"
    fi
  fi
  rootfs_has_gfc_opkg "$orig" || die "ORIG still missing gfc-client opkg after sync"
  rootfs_has_gfc_api "$orig" || die "ORIG still missing gfc-api after sync"
}

diagnose_missing_gfc() {
  local root="$1"
  log "diagnose: gfc not in $root after package/install"
  grep -E 'CONFIG_PACKAGE_gfc|gfc-client' "$IMT_SRC/.config" || true
  ls -la "$STAGING_PKGINFO"/gfc-client* 2>/dev/null || log "no gfc-client pkginfo files"
  if [[ -f "$IMT_SRC/tmp/opkg_install_list" ]]; then
    log "opkg_install_list gfc lines:"
    grep -i gfc "$IMT_SRC/tmp/opkg_install_list" || log "(gfc not in opkg_install_list)"
  fi
}

opkg_install_ipk_into_rootfs() {
  local root="$1" ipk="$2"
  local opkg="$IMT_SRC/staging_dir/host/bin/opkg"
  local arch prepared cleanup=0
  arch="$(detect_opkg_arch)"
  [[ -x "$opkg" ]] || die "host opkg missing: $opkg"
  validate_ipk "$ipk"
  prepared="$(prepare_ipk_for_opkg "$ipk")"
  [[ "$prepared" != "$ipk" ]] && cleanup=1
  log "opkg install $(basename "$ipk") arch=${arch} offline-root=$root"
  mkdir -p "$root/tmp"
  IPKG_NO_SCRIPT=1 IPKG_INSTROOT="$root" TMPDIR="$root/tmp" \
    "$opkg" --offline-root "$root" \
      --force-postinstall --force-overwrite --force-depends \
      --add-dest root:/ \
      --add-arch "all:100" \
      --add-arch "${arch}:200" \
      install "$prepared"
  local rc=$?
  (( cleanup )) && rm -f "$prepared"
  return "$rc"
}

ipkg_is_tar_archive() {
  file -b "$1" | grep -qiE 'tar archive|POSIX tar'
}

ipkg_unpack_members() {
  local ipk=$1 tmp=$2
  if head -c 8 "$ipk" | grep -q '^!<arch>'; then
    ( cd "$tmp" && ar x "$ipk" )
    return 0
  fi
  # ImmortalWrt ipk: gzip outer -> GNU tar(debian-binary, control.tar.*, data.tar.*)
  if ipkg_is_tar_archive "$ipk"; then
    tar xf "$ipk" -C "$tmp"
    return 0
  fi
  if tar tf "$ipk" 2>/dev/null | grep -qE '(^|/)debian-binary$'; then
    tar xf "$ipk" -C "$tmp"
    return 0
  fi
  die "cannot unpack ipk (not ar or tar): $ipk ($(file -b "$ipk"))"
}

ipkg_extract_data_into_rootfs() {
  local data=$1 root=$2
  case "$data" in
    *.tar.gz|*.tgz) tar xzf "$data" -C "$root" ;;
    *.tar.zst|*.tzst)
      if command -v zstd >/dev/null 2>&1; then
        zstd -dc "$data" | tar xf - -C "$root"
      elif [[ -x "$IMT_SRC/staging_dir/host/bin/zstd" ]]; then
        "$IMT_SRC/staging_dir/host/bin/zstd" -dc "$data" | tar xf - -C "$root"
      else
        die "data.tar.zst needs zstd: $data"
      fi
      ;;
    *.tar.xz|*.txz) tar xJf "$data" -C "$root" ;;
    *) die "unsupported data member: $data" ;;
  esac
}

ipkg_list_data_files() {
  local data=$1
  case "$data" in
    *.tar.gz|*.tgz) tar tzf "$data" ;;
    *.tar.zst|*.tzst)
      if command -v zstd >/dev/null 2>&1; then
        zstd -dc "$data" | tar tf -
      else
        "$IMT_SRC/staging_dir/host/bin/zstd" -dc "$data" | tar tf -
      fi
      ;;
    *.tar.xz|*.txz) tar tJf "$data" ;;
    *) die "unsupported data member for list: $data" ;;
  esac
}

register_opkg_metadata_from_ipk() {
  local ipk=$1 root=$2
  local tmp prepared ctrl_tmp cleanup=0
  local pkg ver arch depends info_dir
  tmp="$(mktemp -d)"
  prepared="$(prepare_ipk_for_opkg "$ipk")"
  [[ "$prepared" != "$ipk" ]] && cleanup=1
  ipkg_unpack_members "$prepared" "$tmp"
  shopt -s nullglob
  local controls=( "$tmp"/control.tar.* "$tmp"/*/control.tar.* )
  local data_members=( "$tmp"/data.tar.* "$tmp"/*/data.tar.* )
  shopt -u nullglob
  ((${#controls[@]})) || die "no control.tar.* in $ipk"
  ctrl_tmp="$(mktemp -d)"
  case "${controls[0]}" in
    *.tar.gz|*.tgz) tar xzf "${controls[0]}" -C "$ctrl_tmp" ;;
    *.tar.zst|*.tzst)
      if command -v zstd >/dev/null 2>&1; then
        zstd -dc "${controls[0]}" | tar xf - -C "$ctrl_tmp"
      else
        "$IMT_SRC/staging_dir/host/bin/zstd" -dc "${controls[0]}" | tar xf - -C "$ctrl_tmp"
      fi
      ;;
    *.tar.xz|*.txz) tar xJf "${controls[0]}" -C "$ctrl_tmp" ;;
    *) die "unsupported control member: ${controls[0]}" ;;
  esac
  [[ -f "$ctrl_tmp/control" ]] || die "control file missing in $ipk"
  pkg="$(awk -F': ' '/^Package:/{print $2; exit}' "$ctrl_tmp/control")"
  ver="$(awk -F': ' '/^Version:/{print $2; exit}' "$ctrl_tmp/control")"
  arch="$(awk -F': ' '/^Architecture:/{print $2; exit}' "$ctrl_tmp/control")"
  depends="$(awk -F': ' '/^Depends:/{print $2; exit}' "$ctrl_tmp/control")"
  [[ -n "$pkg" && -n "$ver" ]] || die "invalid control in $ipk"
  info_dir="$root/usr/lib/opkg/info"
  mkdir -p "$info_dir"
  cp "$ctrl_tmp/control" "$info_dir/${pkg}.control"
  : >"$info_dir/${pkg}.list"
  for data in "${data_members[@]}"; do
    [[ -f "$data" ]] || continue
    ipkg_list_data_files "$data" >>"$info_dir/${pkg}.list"
  done
  if ! grep -q "^Package: ${pkg}$" "$root/usr/lib/opkg/status" 2>/dev/null; then
    {
      echo "Package: $pkg"
      echo "Version: $ver"
      echo "Depends: ${depends:-}"
      echo "Status: install ok installed"
      echo "Architecture: ${arch:-$(detect_opkg_arch)}"
      echo "Installed-Time: $(date +%s)"
      echo
    } >>"$root/usr/lib/opkg/status"
  fi
  rm -rf "$ctrl_tmp" "$tmp"
  (( cleanup )) && rm -f "$prepared"
  log "opkg metadata registered from ipk: $pkg $ver"
}

ipkg_extract_into_rootfs() {
  local ipk="$1" root="$2"
  local tmp prepared data cleanup=0
  tmp="$(mktemp -d)"
  prepared="$(prepare_ipk_for_opkg "$ipk")"
  [[ "$prepared" != "$ipk" ]] && cleanup=1
  ipkg_unpack_members "$prepared" "$tmp"
  shopt -s nullglob
  local members=( "$tmp"/data.tar.* "$tmp"/*/data.tar.* )
  shopt -u nullglob
  for data in "${members[@]}"; do
    [[ -f "$data" ]] || continue
    ipkg_extract_data_into_rootfs "$data" "$root"
    rm -rf "$tmp"
    (( cleanup )) && rm -f "$prepared"
    return 0
  done
  rm -rf "$tmp"
  (( cleanup )) && rm -f "$prepared"
  die "ipk has no data.tar.* member: $ipk"
}

# /usr/bin/gfc-api is an absolute symlink to /gfc-client/bin/gfc-api, so `-x`
# on the rootfs copy tests the HOST path and always fails. Check the real file
# (or the link itself) inside the rootfs.
rootfs_has_gfc_api() {
  local root="$1"
  [[ -f "$root/gfc-client/bin/gfc-api" ]] && return 0
  [[ -L "$root/usr/bin/gfc-api" ]] && return 0
  [[ -x "$root/usr/bin/gfc-api" ]] && return 0
  return 1
}

ensure_gfc_in_rootfs() {
  local root="$1"
  local ipk lipk
  ipk="$(find_gfc_ipk)" || die "gfc-client ipk not found under bin/ (run build_packages first)"
  lipk="$(find_luci_ipk 2>/dev/null || true)"

  # Prefer native install path: if ORIG already has opkg metadata, package/install succeeded.
  if rootfs_has_gfc_opkg "$ROOTFS_ORIG_DIR" && rootfs_has_gfc_api "$ROOTFS_ORIG_DIR"; then
    log "ORIG already has gfc-client (native package/install) — OK for manifest"
    return 0
  fi

  if rootfs_has_gfc_opkg "$root" && rootfs_has_gfc_api "$root"; then
    log "TARGET_DIR has gfc; syncing to ORIG for Image/Manifest"
    sync_gfc_into_orig "$root" "$ROOTFS_ORIG_DIR"
    return 0
  fi

  diagnose_missing_gfc "$root"
  cd "$IMT_SRC"

  log "register gfc-client via opkg into TARGET_DIR (arch=$(detect_opkg_arch))"
  if ! opkg_install_ipk_into_rootfs "$root" "$ipk"; then
    log "opkg install failed — extract + register metadata"
    if ! rootfs_has_gfc_api "$root"; then
      ipkg_extract_into_rootfs "$ipk" "$root"
    fi
    register_opkg_metadata_from_ipk "$ipk" "$root"
  fi

  if [[ -n "$lipk" ]] && ! grep -q '^Package: luci-app-gfc$' "$root/usr/lib/opkg/status" 2>/dev/null; then
    log "register luci-app-gfc via opkg"
    opkg_install_ipk_into_rootfs "$root" "$lipk" \
      || { ipkg_extract_into_rootfs "$lipk" "$root"; register_opkg_metadata_from_ipk "$lipk" "$root"; }
  fi

  rootfs_has_gfc_api "$root" || die "gfc-api still missing after rootfs inject"
  rootfs_has_gfc_opkg "$root" \
    || die "gfc-api present but opkg status missing on TARGET_DIR"
  sync_gfc_into_orig "$root" "$ROOTFS_ORIG_DIR"
  log "rootfs OK: gfc-api + opkg on TARGET_DIR and ORIG"
}

regenerate_manifest_from_orig() {
  local orig="$ROOTFS_ORIG_DIR"
  local manifest="$IMT_SRC/bin/targets/x86/64/immortalwrt-x86-64-generic.manifest"
  local opkg="$IMT_SRC/staging_dir/host/bin/opkg"
  local arch
  arch="$(detect_opkg_arch)"
  [[ -x "$opkg" ]] || die "host opkg missing"
  [[ -d "$orig" ]] || die "ORIG missing for manifest regenerate"
  mkdir -p "$(dirname "$manifest")"
  log "regenerate manifest via opkg list-installed on ORIG"
  IPKG_NO_SCRIPT=1 IPKG_INSTROOT="$orig" TMPDIR="$orig/tmp" \
    "$opkg" --offline-root "$orig" \
      --add-dest root:/ \
      --add-arch "all:100" \
      --add-arch "${arch}:200" \
      list-installed >"$manifest"
  grep -q gfc-client "$manifest" || die "regenerated manifest still missing gfc-client"
}

build_target_images() {
  cd "$IMT_SRC"
  require_rootfs_populated "$ROOTFS_DIR"
  rootfs_has_gfc_opkg "$ROOTFS_ORIG_DIR" \
    || die "ORIG missing gfc-client before image build — Image/Manifest would omit it"
  log "target/linux/install (pack ORIG rootfs into images)"
  make target/linux/install -j1 V=s
  require_rootfs_populated "$ROOTFS_DIR"
  # Belt-and-suspenders: OpenWrt Image/Manifest reads ORIG; rewrite if race/stale.
  if ! grep -q gfc-client "$IMT_SRC/bin/targets/x86/64/"*.manifest 2>/dev/null; then
    log "WARN: image build manifest missing gfc-client — regenerating from ORIG"
    regenerate_manifest_from_orig
  fi
}

build_image() {
  cd "$IMT_SRC"
  merge_gfc_config
  verify_dotconfig
  refresh_build_metadata
  link_image_files_overlay
  install_rootfs

  local root
  root="$(find_rootfs_dir)"
  ensure_gfc_in_rootfs "$root"
  # Overlay + ipk both ship firstboot; ensure ORIG has it before image pack.
  if [[ ! -f "$ROOTFS_ORIG_DIR/etc/uci-defaults/99-gfc-firstboot" ]]; then
    mkdir -p "$ROOTFS_ORIG_DIR/etc/uci-defaults"
    cp -a "$GFC_DEPLOY/image/files/etc/uci-defaults/99-gfc-firstboot" \
      "$ROOTFS_ORIG_DIR/etc/uci-defaults/99-gfc-firstboot"
    chmod +x "$ROOTFS_ORIG_DIR/etc/uci-defaults/99-gfc-firstboot"
    log "injected 99-gfc-firstboot into ORIG"
  fi
  if [[ -f "$GFC_DEPLOY/image/files/etc/uci-defaults/95-gfc-rootpt-resize" ]]; then
    mkdir -p "$ROOTFS_ORIG_DIR/etc/uci-defaults"
    cp -a "$GFC_DEPLOY/image/files/etc/uci-defaults/95-gfc-rootpt-resize" \
      "$ROOTFS_ORIG_DIR/etc/uci-defaults/95-gfc-rootpt-resize"
    chmod +x "$ROOTFS_ORIG_DIR/etc/uci-defaults/95-gfc-rootpt-resize"
  fi
  if [[ -f "$GFC_DEPLOY/image/files/etc/uci-defaults/96-gfc-rootfs-resize" ]]; then
    mkdir -p "$ROOTFS_ORIG_DIR/etc/uci-defaults"
    cp -a "$GFC_DEPLOY/image/files/etc/uci-defaults/96-gfc-rootfs-resize" \
      "$ROOTFS_ORIG_DIR/etc/uci-defaults/96-gfc-rootfs-resize"
    chmod +x "$ROOTFS_ORIG_DIR/etc/uci-defaults/96-gfc-rootfs-resize"
  fi
  # Remove obsolete single-phase expand script if present from older trees.
  rm -f "$ROOTFS_ORIG_DIR/etc/uci-defaults/96-gfc-expand-rootfs"
  if [[ -f "$GFC_DEPLOY/image/files/etc/uci-defaults/97-gfc-oem-root-password" ]]; then
    mkdir -p "$ROOTFS_ORIG_DIR/etc/uci-defaults"
    cp -a "$GFC_DEPLOY/image/files/etc/uci-defaults/97-gfc-oem-root-password" \
      "$ROOTFS_ORIG_DIR/etc/uci-defaults/97-gfc-oem-root-password"
    chmod +x "$ROOTFS_ORIG_DIR/etc/uci-defaults/97-gfc-oem-root-password"
  fi
  if [[ -f "$GFC_DEPLOY/image/files/etc/uci-defaults/98-gfc-network-ports" ]]; then
    mkdir -p "$ROOTFS_ORIG_DIR/etc/uci-defaults"
    cp -a "$GFC_DEPLOY/image/files/etc/uci-defaults/98-gfc-network-ports" \
      "$ROOTFS_ORIG_DIR/etc/uci-defaults/98-gfc-network-ports"
    chmod +x "$ROOTFS_ORIG_DIR/etc/uci-defaults/98-gfc-network-ports"
  fi
  if [[ -f "$GFC_DEPLOY/image/files/etc/uci-defaults/93-gfc-vga-console" ]]; then
    mkdir -p "$ROOTFS_ORIG_DIR/etc/uci-defaults"
    cp -a "$GFC_DEPLOY/image/files/etc/uci-defaults/93-gfc-vga-console" \
      "$ROOTFS_ORIG_DIR/etc/uci-defaults/93-gfc-vga-console"
    chmod +x "$ROOTFS_ORIG_DIR/etc/uci-defaults/93-gfc-vga-console"
  fi
  # First-boot VGA login: patch inittab in both trees before packing images.
  patch_vga_inittab "$root"
  patch_vga_inittab "$ROOTFS_ORIG_DIR"
  # ORIG is packed into the image; apply openssh PATH symlinks before target/linux/install.
  ensure_openssh_runtime_paths "$ROOTFS_ORIG_DIR"
  ensure_openssh_runtime_paths "$root"
  build_target_images
}

verify_manifest() {
  cd "$IMT_SRC"
  local manifest="bin/targets/x86/64/immortalwrt-x86-64-generic.manifest"
  local root orig pkg dummy_ko fwd_ko veth_ko wg_ko chacha_ko curve_ko
  root="$(find_rootfs_dir)"
  orig="$ROOTFS_ORIG_DIR"
  [[ -f "$manifest" ]] || die "missing $manifest"
  log "TARGET_DIR: $(rootfs_has_gfc_api "$root" && echo has gfc-api || echo NO gfc-api)"
  log "ORIG: $(rootfs_has_gfc_opkg "$orig" && echo gfc-client registered || echo NO gfc-client opkg)"
  log "firstboot: $(test -f "$orig/etc/uci-defaults/99-gfc-firstboot" && echo present || echo MISSING)"
  if ! grep -q gfc-client "$manifest"; then
    log "manifest stale — regenerate from ORIG"
    regenerate_manifest_from_orig
  fi
  log "manifest gfc lines:"
  grep -i gfc "$manifest" || true
  grep -i gfc-client "$manifest" >/dev/null || die "manifest has no gfc-client"
  grep -i luci-app-gfc "$manifest" >/dev/null || die "manifest has no luci-app-gfc"
  for pkg in tc-tiny kmod-sched-core kmod-ifb kmod-tcp-bbr kmod-sched resize2fs parted partx-utils losetup; do
    grep -qE "^${pkg}( |$)" "$manifest" \
      || die "manifest missing ${pkg}"
  done
  log "manifest tc/htb/bbr lines:"
  grep -E '^(tc-tiny|kmod-sched-core|kmod-ifb|kmod-tcp-bbr|kmod-sched) ' "$manifest" || true
  log "manifest expand lines:"
  grep -E '^(resize2fs|parted|partx-utils|losetup) ' "$manifest" || true
  rootfs_has_tc "$orig" \
    || die "ORIG missing tc binary (/sbin/tc or /usr/libexec/tc-tiny) — package/install did not ship tc-tiny"
  log "ORIG tc: $(ls -la "$orig/sbin/tc" "$orig/usr/libexec/tc-tiny" 2>/dev/null || true)"
  [[ -x "$orig/usr/sbin/resize2fs" || -x "$orig/sbin/resize2fs" ]] \
    || die "ORIG missing resize2fs binary — select CONFIG_PACKAGE_resize2fs=y (not e2fsprogs alone)"
  [[ -x "$orig/usr/sbin/partx" || -x "$orig/sbin/partx" ]] \
    || die "ORIG missing partx binary — select CONFIG_PACKAGE_partx-utils=y (not partx)"
  [[ -f "$orig/etc/uci-defaults/95-gfc-rootpt-resize" ]] \
    || die "ORIG missing /etc/uci-defaults/95-gfc-rootpt-resize"
  [[ -f "$orig/etc/uci-defaults/96-gfc-rootfs-resize" ]] \
    || die "ORIG missing /etc/uci-defaults/96-gfc-rootfs-resize"
  [[ -x "$orig/etc/init.d/gfc-lan-dhcp" ]] \
    || die "ORIG missing /etc/init.d/gfc-lan-dhcp"
  verify_orig_initd_baseline "$orig"
  [[ -x "$orig/usr/sbin/dropbear" || -x "$orig/usr/bin/dropbear" ]] \
    || die "ORIG missing dropbear binary (r16 SSH baseline)"
  ensure_openssh_runtime_paths "$orig"
  ensure_openssh_runtime_paths "$root"
  for pkg in dropbear openssh-client openssh-keygen uhttpd rpcd; do
    grep -qE "^${pkg}( |$)" "$manifest" \
      || die "manifest missing ${pkg} (r16 baseline — check CONFIG_PACKAGE_${pkg}=y)"
  done
  for pkg in kmod-dummy kmod-veth kmod-nft-netdev kmod-nft-core kmod-tun nftables-json; do
    grep -qE "^${pkg}( |$)" "$manifest" \
      || die "manifest missing ${pkg} (transparent steal — check CONFIG_PACKAGE_${pkg}=y)"
  done
  dummy_ko="$(find "$orig/lib/modules" \( -name 'dummy.ko' -o -name 'dummy.ko.gz' -o -name 'dummy.ko.xz' \) 2>/dev/null | head -1)"
  veth_ko="$(find "$orig/lib/modules" \( -name 'veth.ko' -o -name 'veth.ko.gz' -o -name 'veth.ko.xz' \) 2>/dev/null | head -1)"
  fwd_ko="$(find "$orig/lib/modules" \( -name 'nft_fwd_netdev.ko' -o -name 'nft_fwd_netdev.ko.gz' -o -name 'nft_fwd_netdev.ko.xz' \) 2>/dev/null | head -1)"
  [[ -n "$dummy_ko" ]] || die "ORIG missing dummy.ko — ip link add type dummy will fail"
  [[ -n "$veth_ko" ]] || die "ORIG missing veth.ko — ip link add type veth will fail"
  [[ -n "$fwd_ko" ]] || die "ORIG missing nft_fwd_netdev.ko — netdev gfc_trans cannot load"
  log "ORIG trans kmods: $dummy_ko $veth_ko $fwd_ko"
  for pkg in kmod-wireguard kmod-udptunnel4 kmod-udptunnel6 \
    kmod-crypto-lib-chacha20poly1305 kmod-crypto-lib-curve25519 \
    wireguard-tools openvpn-openssl kmod-gre; do
    grep -qE "^${pkg}( |$)" "$manifest" \
      || die "manifest missing ${pkg} (OEM future VPN — check CONFIG_PACKAGE_${pkg}=y)"
  done
  for pkg in kmod-amneziawg amneziawg-tools; do
    grep -qE "^${pkg}( |$)" "$manifest" \
      || die "manifest missing ${pkg} (AWG — check CONFIG_PACKAGE_${pkg}=y and compile_awg_packages)"
  done
  wg_ko="$(find "$orig/lib/modules" \( -name 'wireguard.ko' -o -name 'wireguard.ko.gz' -o -name 'wireguard.ko.xz' \) 2>/dev/null | head -1)"
  [[ -n "$wg_ko" ]] || die "ORIG missing wireguard.ko — CONFIG_PACKAGE_kmod-wireguard=y did not ship"
  gre_ko="$(find "$orig/lib/modules" \( \
    -name 'ip_gre.ko' -o -name 'ip_gre.ko.gz' -o -name 'ip_gre.ko.xz' \
    -o -name 'gre.ko' -o -name 'gre.ko.gz' -o -name 'gre.ko.xz' \
  \) 2>/dev/null | head -1)"
  [[ -n "$gre_ko" ]] || die "ORIG missing ip_gre.ko/gre.ko — CONFIG_PACKAGE_kmod-gre=y did not ship (GRE user tunnels)"
  chacha_ko="$(find "$orig/lib/modules" \( -name 'libchacha20poly1305.ko' -o -name 'libchacha20poly1305.ko.gz' -o -name 'libchacha20poly1305.ko.xz' \) 2>/dev/null | head -1)"
  curve_ko="$(find "$orig/lib/modules" \( \
    -name 'libcurve25519-generic.ko' -o -name 'libcurve25519-generic.ko.gz' -o -name 'libcurve25519-generic.ko.xz' \
    -o -name 'libcurve25519.ko' -o -name 'libcurve25519.ko.gz' -o -name 'libcurve25519.ko.xz' \
    -o -name 'curve25519-x86_64.ko' -o -name 'curve25519-x86_64.ko.gz' -o -name 'curve25519-x86_64.ko.xz' \
  \) 2>/dev/null | head -1)"
  [[ -n "$chacha_ko" ]] || die "ORIG missing libchacha20poly1305.ko — kmod-crypto-lib-chacha20poly1305"
  [[ -n "$curve_ko" ]] || die "ORIG missing curve25519 kmod (generic/lib/x86_64) — kmod-crypto-lib-curve25519"
  [[ -x "$orig/usr/bin/wg" || -x "$orig/usr/sbin/wg" ]] \
    || die "ORIG missing wg binary — CONFIG_PACKAGE_wireguard-tools=y did not ship"
  [[ -x "$orig/usr/sbin/openvpn" || -x "$orig/usr/bin/openvpn" ]] \
    || die "ORIG missing openvpn binary — CONFIG_PACKAGE_openvpn-openssl=y did not ship"
  awg_ko="$(find "$orig/lib/modules" \( -name 'amneziawg.ko' -o -name 'amneziawg.ko.gz' -o -name 'amneziawg.ko.xz' \) 2>/dev/null | head -1)"
  [[ -n "$awg_ko" ]] || die "ORIG missing amneziawg.ko — kmod-amneziawg did not ship (compile_awg_packages)"
  [[ -x "$orig/usr/bin/awg" || -x "$orig/usr/sbin/awg" ]] \
    || die "ORIG missing awg binary — CONFIG_PACKAGE_amneziawg-tools=y did not ship"
  log "ORIG AWG: $awg_ko awg=$(ls "$orig/usr/bin/awg" "$orig/usr/sbin/awg" 2>/dev/null | head -1)"
  log "ORIG VPN: $wg_ko wg=$(ls "$orig/usr/bin/wg" "$orig/usr/sbin/wg" 2>/dev/null | head -1) openvpn=$(ls "$orig/usr/sbin/openvpn" "$orig/usr/bin/openvpn" 2>/dev/null | head -1) gre=$gre_ko"
  log "manifest VPN lines:"
  grep -E '^(kmod-wireguard|kmod-udptunnel4|kmod-udptunnel6|kmod-crypto-lib-chacha20poly1305|kmod-crypto-lib-curve25519|wireguard-tools|openvpn-openssl|kmod-gre) ' "$manifest" || true
  if ! grep -qE '^odhcpd(-ipv6only)?( |$)' "$manifest"; then
    die "manifest missing odhcpd / odhcpd-ipv6only"
  fi
  log "manifest SSH/LuCI baseline:"
  grep -E '^(dropbear|openssh-client|openssh-keygen|uhttpd|rpcd|odhcpd)' "$manifest" || true
  [[ -f "$orig/etc/uci-defaults/99-gfc-firstboot" ]] \
    || die "ORIG missing /etc/uci-defaults/99-gfc-firstboot"
  # prepare_rootfs may print "./etc/rc.common: No such file" while Enabling *;
  # that is a known OpenWrt offline-enable quirk. The file must still exist in ORIG.
  [[ -f "$orig/etc/rc.common" ]] \
    || die "ORIG missing /etc/rc.common — rootfs is broken (not the Enabling noise)"
  log "ORIG /etc/rc.common present (Enabling rc.common noise during build is OK)"
  [[ -x "$orig/usr/libexec/login.sh" || -x "$orig/bin/login" ]] \
    || die "ORIG missing login helper — inittab getty will fail with open errors"
  grep -qE '^tty1::respawn:/usr/libexec/login.sh' "$orig/etc/inittab" 2>/dev/null \
    || die "ORIG inittab missing tty1::respawn getty — patch_vga_inittab failed"
  grep -qE '^ttyS0::askfirst:/usr/libexec/login.sh' "$orig/etc/inittab" 2>/dev/null \
    || die "ORIG inittab missing ttyS0::askfirst getty (serial console login) — patch_vga_inittab failed"
  if grep -qE '^hvc[0-9]+::' "$orig/etc/inittab" 2>/dev/null; then
    die "ORIG inittab still has active hvc* getty — patch_vga_inittab failed"
  fi
  log "ORIG inittab OK (tty1=respawn, ttyS0=askfirst, hvc off)"
  ls -lh bin/targets/x86/64/*ext4*combined*efi*.img.gz
}

# Versioned image names are for formal releases only (see docs/VERSION_AND_RELEASE.md §1.5).
#   GFC_PUBLISH_RELEASE=1  →  gfc-os-v{product}-client-{ver}-r{N}-….img.gz
#   otherwise              →  optional gfc-build-<gitsha>-….img.gz (not a product version)
publish_versioned_image() {
  local src dest pkg_ver pkg_rel product outdir gitsha
  outdir="$IMT_SRC/bin/targets/x86/64"
  src="$(ls -1t "$outdir"/*ext4*combined*efi*.img.gz 2>/dev/null | grep -vE '/gfc-(os|build)-' | head -1 || true)"
  [[ -n "$src" && -f "$src" ]] || die "no stock combined-efi img.gz to copy"
  # tr -d '\r': a Windows (core.autocrlf) checkout leaves CRLF in the Makefile,
  # which used to end up inside the artifact filename.
  pkg_ver="$(grep -E '^PKG_VERSION:=' "$GFC_DEPLOY/package/Makefile" | head -1 | cut -d= -f2- | tr -d '\r')"
  pkg_rel="$(grep -E '^PKG_RELEASE:=' "$GFC_DEPLOY/package/Makefile" | head -1 | cut -d= -f2- | tr -d '\r')"
  # PKG_VERSION 从 gfc-client/VERSION 派生（$(shell cat ...)），直接拼进文件名会是非法路径，
  # 这里解析成实际版本号。
  if [[ "$pkg_ver" == *'$(shell'* ]]; then
    pkg_ver="$(tr -d '\r\n' <"${GFC_REPO}/VERSION")"
  fi
  [[ -n "$pkg_ver" && -n "$pkg_rel" ]] || die "cannot read PKG_VERSION/RELEASE from Makefile"
  gitsha="$(git -C "${GFC_REPO}/.." rev-parse --short HEAD 2>/dev/null || echo nogit)"

  if [[ "${GFC_PUBLISH_RELEASE:-0}" == "1" ]]; then
    product="unknown"
    local matrix=""
    [[ -f "$GFC_REPO/../docs/releases/VERSION_MATRIX.json" ]] \
      && matrix="$GFC_REPO/../docs/releases/VERSION_MATRIX.json"
    [[ -z "$matrix" && -f "$(dirname "$GFC_REPO")/docs/releases/VERSION_MATRIX.json" ]] \
      && matrix="$(dirname "$GFC_REPO")/docs/releases/VERSION_MATRIX.json"
    if [[ -n "$matrix" ]]; then
      product="$(grep -E '"current"' "$matrix" | head -1 \
        | sed -E 's/.*"current"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/')"
    fi
    dest="$outdir/gfc-os-v${product}-client-${pkg_ver}-r${pkg_rel}-x86-64-ext4-combined-efi.img.gz"
    log "GFC_PUBLISH_RELEASE=1 → formal release artifact"
  else
    dest="$outdir/gfc-build-${gitsha}-client-${pkg_ver}-r${pkg_rel}-x86-64-ext4-combined-efi.img.gz"
    log "dev/build artifact (not a product release). Formal name: GFC_PUBLISH_RELEASE=1"
  fi

  cp -f "$src" "$dest"
  ( cd "$outdir" && sha256sum "$(basename "$dest")" >"$(basename "$dest").sha256" )
  log "image copy: $dest"
  ls -lh "$dest" "$dest.sha256"
}

main() {
  require go
  load_feed_setup
  register_feed
  ensure_feeds_only
  merge_gfc_config
  verify_dotconfig
  refresh_build_metadata
  prepare_gfc_env
  ensure_web_dist
  build_packages
  force_rootfs
  build_image
  verify_manifest
  inject_uefi_autoboot_nsh
  verify_image_grub_vga_console
  publish_versioned_image
  log "GFC firmware build OK"
}

main "$@"
