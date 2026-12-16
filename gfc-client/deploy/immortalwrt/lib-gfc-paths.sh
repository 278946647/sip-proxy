#!/bin/sh
# Path resolution + one-time layout migration for the GFC client.
#
# Canonical layout (ADR-0001 D6):
#   /gfc-client/app    deploy/, share/, VERSION  (package-owned, replaced on upgrade)
#   /gfc-client/data   gfc.env, rendered configs, lib/state, lib/gfc-client.db
#   /gfc-client/run    -> /tmp/gfc        (runtime, tmpfs)
#   /gfc-client/log    -> /tmp/gfc-log    (default tmpfs; persistence switch in Phase 3)
# Backward-compat symlinks (kept 2 major versions, D16):
#   /usr/lib/gfc-client -> /gfc-client/app
#   /etc/gfc-client     -> /gfc-client/data
# Because the symlinks exist, every legacy hard-coded path keeps resolving.
#
# Usage: . this file, then call gfc_migrate_layout (idempotent) + gfc_resolve_lib.

GFC_ROOT="${GFC_ROOT:-/gfc-client/app}"
GFC_DATA="${GFC_DATA:-/gfc-client/data}"
GFC_ETC="${GFC_ETC:-$GFC_DATA}"
GFC_LIB_OPENWRT="${GFC_LIB_OPENWRT:-$GFC_DATA/lib}"
GFC_LIB_VOLATILE="${GFC_LIB_VOLATILE:-/var/lib/gfc-client}"

gfc_is_openwrt() {
	[ -f /etc/openwrt_release ] && return 0
	case "${GFC_PLATFORM:-}" in
		immortalwrt|openwrt) return 0 ;;
	esac
	return 1
}

# Force the canonical /gfc-client layout on OpenWrt. Legacy callers (older
# uci-defaults scripts, gfc.env written by an older firstboot) may still export
# GFC_ROOT=/usr/lib/gfc-client; honouring that value makes
# gfc_ensure_symlink /usr/lib/gfc-client "$GFC_ROOT" create a link that points
# at itself, which hides deploy/ and share/ from every later script.
gfc_canonicalize() {
	gfc_is_openwrt || return 0
	GFC_ROOT=/gfc-client/app
	GFC_DATA=/gfc-client/data
	GFC_ETC="$GFC_DATA"
	GFC_LIB_OPENWRT="$GFC_DATA/lib"
}

gfc_is_legacy_volatile_lib() {
	case "${1:-}" in
		""|"$GFC_LIB_VOLATILE"|/tmp/lib/gfc-client|/etc/gfc-client/lib) return 0 ;;
	esac
	return 1
}

gfc_resolve_lib() {
	if gfc_is_openwrt && gfc_is_legacy_volatile_lib "${GFC_LIB:-}"; then
		GFC_LIB="$GFC_LIB_OPENWRT"
		return 0
	fi
	if [ -z "${GFC_LIB:-}" ]; then
		GFC_LIB="$GFC_LIB_VOLATILE"
	fi
}

# Create/repair a symlink. If a real file/dir is in the way, move it to a
# timestamped backup first (never delete data outright).
gfc_ensure_symlink() {
	local link="$1" target="$2"
	[ -n "$link" ] && [ -n "$target" ] || return 1
	# A self-referencing symlink (link -> link) makes the whole subtree
	# unreachable, so never create one — and drop a broken one left behind by an
	# older firstboot instead of leaving it in place.
	if [ "$link" = "$target" ]; then
		if [ -L "$link" ] && [ ! -e "$link" ]; then
			rm -f "$link" 2>/dev/null || true
		fi
		return 0
	fi
	if [ -L "$link" ] && [ "$(readlink "$link" 2>/dev/null)" = "$target" ]; then
		return 0
	fi
	mkdir -p "$(dirname "$link")" 2>/dev/null || true
	if [ -e "$link" ] && [ ! -L "$link" ]; then
		mv "$link" "${link}.legacy.$(date +%s 2>/dev/null || echo bak)" 2>/dev/null || true
	fi
	ln -sfn "$target" "$link" 2>/dev/null || true
}

# Merge src tree into dst without overwriting existing files in dst.
# Prefers in-place mv (same filesystem) to avoid doubling flash usage.
gfc_merge_tree() {
	local src="$1" dst="$2" name base
	[ -d "$src" ] || return 0
	mkdir -p "$dst" 2>/dev/null || true
	for name in "$src"/* "$src"/.*; do
		[ -e "$name" ] || continue
		base="$(basename "$name")"
		case "$base" in .|..) continue ;; esac
		if [ -e "$dst/$base" ]; then
			if [ -d "$name" ] && [ -d "$dst/$base" ]; then
				gfc_merge_tree "$name" "$dst/$base"
			fi
			continue
		fi
		mv "$name" "$dst/$base" 2>/dev/null || cp -a "$name" "$dst/$base" 2>/dev/null || true
	done
}

gfc_copy_if_missing() {
	local src="$1" dest="$2"
	[ -f "$src" ] || return 0
	[ -f "$dest" ] && return 0
	mkdir -p "$(dirname "$dest")" 2>/dev/null || true
	cp -a "$src" "$dest" 2>/dev/null || true
}

gfc_copy_dir_if_empty() {
	local src="$1" dest="$2"
	[ -d "$src" ] || return 0
	mkdir -p "$dest" 2>/dev/null || true
	if [ -n "$(ls -A "$dest" 2>/dev/null)" ]; then
		return 0
	fi
	cp -a "$src/." "$dest/" 2>/dev/null || true
}

# One-time migration from legacy /etc/gfc-client + /usr/lib/gfc-client to /gfc-client.
# Idempotent: once the compat symlinks are correct this is a no-op.
gfc_migrate_layout() {
	gfc_canonicalize
	mkdir -p "$GFC_ROOT" "$GFC_DATA" \
		"$GFC_DATA/lib/state" "$GFC_DATA/lib/rules" \
		"$GFC_DATA/lib/dns-lists" "$GFC_DATA/lib/backups" 2>/dev/null || true

	# 1) data: merge legacy /etc/gfc-client (real dir) into $GFC_DATA, then symlink.
	if [ -d /etc/gfc-client ] && [ ! -L /etc/gfc-client ]; then
		gfc_merge_tree /etc/gfc-client "$GFC_DATA"
		gfc_ensure_symlink /etc/gfc-client "$GFC_DATA"
	fi
	gfc_ensure_symlink /etc/gfc-client "$GFC_DATA"

	# 2) app: move legacy deploy/share into $GFC_ROOT if missing, then symlink.
	if [ -d /usr/lib/gfc-client ] && [ ! -L /usr/lib/gfc-client ]; then
		for sub in deploy share; do
			[ -d "/usr/lib/gfc-client/$sub" ] || continue
			[ -e "$GFC_ROOT/$sub" ] && continue
			mv "/usr/lib/gfc-client/$sub" "$GFC_ROOT/$sub" 2>/dev/null || \
				gfc_merge_tree "/usr/lib/gfc-client/$sub" "$GFC_ROOT/$sub"
		done
		gfc_ensure_symlink /usr/lib/gfc-client "$GFC_ROOT"
	fi
	gfc_ensure_symlink /usr/lib/gfc-client "$GFC_ROOT"

	# 3) run + log dirs: default tmpfs.
	mkdir -p /tmp/gfc /tmp/gfc-log 2>/dev/null || true
	gfc_ensure_symlink /gfc-client/run /tmp/gfc
	gfc_ensure_symlink /gfc-client/log /tmp/gfc-log
}

gfc_rewrite_env_lib() {
	local envf="${GFC_ENV_FILE:-${GFC_ETC}/gfc.env}"
	[ -f "$envf" ] || return 0
	gfc_is_openwrt || return 0
	# Rewrite against the canonical tree even when the caller still holds a
	# legacy default — a stale gfc.env pins every later service to bad paths.
	gfc_canonicalize
	sed -i "s|^GFC_ROOT=.*|GFC_ROOT=$GFC_ROOT|" "$envf" 2>/dev/null || true
	sed -i "s|^GFC_ETC=.*|GFC_ETC=$GFC_ETC|" "$envf" 2>/dev/null || true
	if grep -q '^GFC_LIB=\(/var/lib/gfc-client\|/etc/gfc-client/lib\)' "$envf" 2>/dev/null; then
		sed -i "s|^GFC_LIB=.*|GFC_LIB=$GFC_LIB_OPENWRT|" "$envf" 2>/dev/null || true
	fi
	if ! grep -q '^GFC_LIB=' "$envf" 2>/dev/null; then
		echo "GFC_LIB=$GFC_LIB_OPENWRT" >>"$envf"
	fi
}

gfc_migrate_volatile_lib() {
	gfc_resolve_lib
	gfc_migrate_layout
	gfc_rewrite_env_lib
	mkdir -p "$GFC_LIB/state" "$GFC_LIB/rules" "$GFC_LIB/dns-lists" "$GFC_LIB/backups" 2>/dev/null || true
	gfc_is_openwrt || return 0
	local src
	for src in "$GFC_LIB_VOLATILE" /tmp/lib/gfc-client; do
		[ -d "$src" ] || continue
		[ "$src" = "$GFC_LIB" ] && continue
		gfc_copy_if_missing "$src/state/config_bundle.json" "$GFC_LIB/state/config_bundle.json"
		gfc_copy_if_missing "$src/state/client_state.json" "$GFC_LIB/state/client_state.json"
		gfc_copy_if_missing "$src/state/ota-result.json" "$GFC_LIB/state/ota-result.json"
		gfc_copy_if_missing "$src/gfc-client.db" "$GFC_LIB/gfc-client.db"
		gfc_copy_if_missing "$src/status.json" "$GFC_LIB/status.json"
		gfc_copy_dir_if_empty "$src/rules" "$GFC_LIB/rules"
		gfc_copy_dir_if_empty "$src/dns-lists" "$GFC_LIB/dns-lists"
		gfc_copy_dir_if_empty "$src/backups" "$GFC_LIB/backups"
	done
}
