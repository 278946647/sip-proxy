#!/bin/sh
# Apply HTB rate limit on the international tunnel interfaces from config
# bundle bandwidthMbps. Targets gfctun (vless) and awg0 (AmneziaWG) only —
# WAN/LAN are never shaped. Egress: direct HTB on the tunnel. Ingress:
# per-interface IFB redirect (symmetric Mbps cap).
set -eu

ACTION="${1:-apply}"
ENV_FILE="${GFC_ENV_FILE:-/etc/gfc-client/gfc.env}"
[ -f "$ENV_FILE" ] && . "$ENV_FILE"

GFC_ROOT="${GFC_ROOT:-/usr/lib/gfc-client}"
GFC_LIB="${GFC_LIB:-/var/lib/gfc-client}"
if [ -f /etc/openwrt_release ] || [ "${GFC_PLATFORM:-}" = "immortalwrt" ] || [ "${GFC_PLATFORM:-}" = "openwrt" ]; then
	case "$GFC_LIB" in
		/var/lib/gfc-client|/tmp/lib/gfc-client) GFC_LIB=/etc/gfc-client/lib ;;
	esac
	[ -n "$GFC_LIB" ] || GFC_LIB=/etc/gfc-client/lib
fi
TUN_IFACE="${GFC_TUN_INTERFACE:-gfctun}"
AWG_IFACE="${GFC_AWG_INTERFACE:-awg0}"
IFB_TUN="${GFC_IFB_INTERFACE:-ifb-gfc}"
IFB_AWG="${GFC_IFB_AWG:-ifb-awg}"
BUNDLE="${GFC_LIB}/state/config_bundle.json"

# OpenWrt tc-tiny installs to /usr/libexec/tc-tiny; /sbin/tc is ALTERNATIVES.
resolve_tc() {
	if command -v tc >/dev/null 2>&1; then
		command -v tc
		return 0
	fi
	local c
	for c in /sbin/tc /usr/sbin/tc /usr/libexec/tc-tiny /usr/libexec/tc-full /usr/libexec/tc-bpf; do
		if [ -x "$c" ]; then
			echo "$c"
			return 0
		fi
	done
	return 1
}

TC_BIN="$(resolve_tc 2>/dev/null || true)"

read_bandwidth_mbps() {
	if [ ! -f "$BUNDLE" ]; then
		return 1
	fi
	awk '
		/"bandwidthMbps"[[:space:]]*:/ {
			line = $0
			sub(/.*"bandwidthMbps"[[:space:]]*:[[:space:]]*/, "", line)
			sub(/[^0-9].*/, "", line)
			if (line ~ /^[0-9]+$/) {
				print line
				exit
			}
		}
	' "$BUNDLE"
}

teardown_iface() {
	local iface="$1"
	[ -n "$iface" ] || return 0
	"$TC_BIN" qdisc del dev "$iface" root 2>/dev/null || true
	"$TC_BIN" qdisc del dev "$iface" ingress 2>/dev/null || true
}

teardown_ifb() {
	local ifb="$1"
	[ -n "$ifb" ] || return 0
	if ip link show "$ifb" >/dev/null 2>&1; then
		"$TC_BIN" qdisc del dev "$ifb" root 2>/dev/null || true
		ip link del "$ifb" 2>/dev/null || true
	fi
}

teardown_shaping() {
	[ -n "$TC_BIN" ] || TC_BIN="$(resolve_tc 2>/dev/null || true)"
	if [ -z "$TC_BIN" ]; then
		return 0
	fi
	teardown_iface "$TUN_IFACE"
	teardown_iface "$AWG_IFACE"
	teardown_ifb "$IFB_TUN"
	teardown_ifb "$IFB_AWG"
}

# apply_one <iface> <ifb> <rate_mbps>
apply_one() {
	local iface="$1"
	local ifb="$2"
	local rate_mbps="$3"
	[ -n "$iface" ] || return 0
	if ! ip link show "$iface" >/dev/null 2>&1; then
		return 0
	fi

	# Upload path: LAN → tunnel iface
	"$TC_BIN" qdisc add dev "$iface" root handle 1: htb default 10
	"$TC_BIN" class add dev "$iface" parent 1: classid 1:1 htb rate "${rate_mbps}mbit" ceil "${rate_mbps}mbit"
	"$TC_BIN" class add dev "$iface" parent 1:1 classid 1:10 htb rate "${rate_mbps}mbit" ceil "${rate_mbps}mbit" prio 0
	"$TC_BIN" qdisc add dev "$iface" parent 1:10 handle 10: fq_codel 2>/dev/null || true

	# Download path: tunnel iface → LAN (ingress redirect to per-iface IFB)
	ip link add "$ifb" type ifb 2>/dev/null || true
	ip link set "$ifb" up 2>/dev/null || true

	"$TC_BIN" qdisc add dev "$iface" handle ffff: ingress
	"$TC_BIN" filter add dev "$iface" parent ffff: protocol all u32 match u32 0 0 \
		action mirred egress redirect dev "$ifb" 2>/dev/null || true

	"$TC_BIN" qdisc add dev "$ifb" root handle 2: htb default 20
	"$TC_BIN" class add dev "$ifb" parent 2: classid 2:1 htb rate "${rate_mbps}mbit" ceil "${rate_mbps}mbit"
	"$TC_BIN" class add dev "$ifb" parent 2:1 classid 2:20 htb rate "${rate_mbps}mbit" ceil "${rate_mbps}mbit" prio 0
	"$TC_BIN" qdisc add dev "$ifb" parent 2:20 handle 20: fq_codel 2>/dev/null || true

	echo "tc htb: ${iface} egress+ingress ${rate_mbps}mbit (ifb=${ifb})"
}

wait_tunnel() {
	local i=0
	while [ "$i" -lt 10 ]; do
		if ip link show "$TUN_IFACE" >/dev/null 2>&1 || ip link show "$AWG_IFACE" >/dev/null 2>&1; then
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	return 1
}

apply_shaping() {
	local rate_mbps="$1"

	if [ -z "$rate_mbps" ] || [ "$rate_mbps" -lt 1 ] 2>/dev/null; then
		teardown_shaping
		echo "tc htb: skipped (no bandwidth)"
		return 0
	fi

	[ -n "$TC_BIN" ] || TC_BIN="$(resolve_tc 2>/dev/null || true)"
	if [ -z "$TC_BIN" ]; then
		echo "WARN: tc not installed (need tc-tiny → /sbin/tc or /usr/libexec/tc-tiny); skip bandwidth shaping" >&2
		return 0
	fi

	if ! wait_tunnel; then
		echo "WARN: tunnel interfaces not up; bandwidth shaping deferred" >&2
		return 0
	fi

	modprobe ifb numifbs=8 2>/dev/null || true

	# 先清理两条隧道上的旧规则，避免切换传输后残留。
	teardown_shaping

	apply_one "$TUN_IFACE" "$IFB_TUN" "$rate_mbps"
	apply_one "$AWG_IFACE" "$IFB_AWG" "$rate_mbps"
}

case "$ACTION" in
	apply)
		rate="$(read_bandwidth_mbps 2>/dev/null || true)"
		apply_shaping "$rate"
		;;
	remove|teardown)
		teardown_shaping
		echo "tc htb: removed"
		;;
	*)
		echo "usage: $0 {apply|remove}" >&2
		exit 2
		;;
esac
