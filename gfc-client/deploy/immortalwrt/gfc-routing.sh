#!/bin/sh
set -eu

ACTION="${1:-start}"
ENV_FILE="${GFC_ENV_FILE:-/etc/gfc-client/gfc.env}"
[ -f "$ENV_FILE" ] && . "$ENV_FILE"

acquire_action_lock() {
	case "$ACTION" in
		status) return 0 ;;
	esac
	local lock_file="${GFC_ROUTING_LOCK_FILE:-/var/run/gfc-routing.lock}"
	mkdir -p "$(dirname "$lock_file")"
	if command -v flock >/dev/null 2>&1; then
		exec 9>"$lock_file"
		local flock_tries=0
		while ! flock -n 9; do
			flock_tries=$((flock_tries + 1))
			if [ "$flock_tries" -ge "${GFC_ROUTING_LOCK_WAIT:-30}" ]; then
				echo "ERROR: timed out waiting for gfc-routing lock ($ACTION)" >&2
				exit 1
			fi
			sleep 1
		done
		return 0
	fi

	# Minimal fallback for images without flock. The PID check reclaims a lock
	# left by an interrupted apply; EXIT releases a normally held lock.
	ROUTING_LOCK_DIR="${lock_file}.d"
	local tries=0 holder=""
	while ! mkdir "$ROUTING_LOCK_DIR" 2>/dev/null; do
		holder="$(cat "$ROUTING_LOCK_DIR/pid" 2>/dev/null || true)"
		if [ -z "$holder" ] || ! kill -0 "$holder" 2>/dev/null; then
			rm -rf "$ROUTING_LOCK_DIR"
			continue
		fi
		tries=$((tries + 1))
		if [ "$tries" -ge "${GFC_ROUTING_LOCK_WAIT:-30}" ]; then
			echo "ERROR: timed out waiting for gfc-routing lock ($ACTION, pid=$holder)" >&2
			exit 1
		fi
		sleep 1
	done
	echo "$$" >"$ROUTING_LOCK_DIR/pid"
	trap 'rm -rf "$ROUTING_LOCK_DIR"' EXIT
	trap 'exit 130' HUP INT TERM
}

TUN_IFACE="${GFC_TUN_INTERFACE:-gfctun}"
PUNT_IFB="${GFC_PUNT_IFB:-gfc-punt}"
PUNT_MACVLAN="${GFC_PUNT_MACVLAN:-gfc-rx}"
WAN_IFACE="${GFC_WAN_IFACE:-eth0}"
MARK="${GFC_POLICY_MARK:-0x2023}"
TABLE="${GFC_POLICY_TABLE:-2022}"
BYPASS_RULE_PREF="${GFC_BYPASS_RULE_PREF:-90}"
ROUTING_SCHEME="${GFC_ROUTING_SCHEME:-kernel-split}"
REDIRECT_PORT="${GFC_REDIRECT_PORT:-11800}"
SSH_PORT="${GFC_SSH_PORT:-212}"
EXT_CONST_IPS="${GFC_EXT_CONST_IPS:-8.8.4.4,8.8.8.8,1.1.1.1,1.0.0.1}"
NFT_PRIORITY="${GFC_NFT_PRIORITY:-200}"
OUTPUT_POLICY="${GFC_ENABLE_OUTPUT_POLICY:-1}"
# ADR-0009: UDP policy is driven by what the transport can carry. An empty
# BLOCK_QUIC_OVERRIDE means "auto" (see block_quic_enabled).
BLOCK_QUIC_OVERRIDE="${GFC_BLOCK_QUIC:-}"
UDP_DIRECT_PORTS="${GFC_UDP_DIRECT_PORTS:-500, 4500, 1701, 51820}"
UDP_CONNTRACK_TIMEOUT="${GFC_UDP_CONNTRACK_TIMEOUT:-180}"
UDP_CONNTRACK_STREAM_TIMEOUT="${GFC_UDP_CONNTRACK_STREAM_TIMEOUT:-600}"
MOSDNS_USER="${GFC_MOSDNS_USER:-mosdns}"
MOSDNS_UID="${GFC_MOSDNS_UID:-65353}"
SINGBOX_USER="${GFC_SINGBOX_USER:-singbox}"
SINGBOX_UID="${GFC_SINGBOX_UID:-65354}"
GFC_ROOT="${GFC_ROOT:-/gfc-client/app}"
GFC_ETC="${GFC_ETC:-/gfc-client/data}"
DNS_PORT="${GFC_DNSMASQ_PORT:-53}"
LAN_IFACE="${GFC_LAN_IFACE:-$(uci -q get network.lan.device 2>/dev/null || true)}"
LAN_ADDR="${GFC_LAN_ADDRESS:-$(uci -q get network.lan.ipaddr 2>/dev/null || true)}"
LAN_MASK="$(uci -q get network.lan.netmask 2>/dev/null || echo 255.255.255.0)"
# 多 LAN：gfc-api 从 UCI 推导并写出的 zone 列表（单 LAN 时等价于旧行为）
ZONES_ENV="${GFC_ETC:-/gfc-client/data}/network-zones.env"
[ -f "$ZONES_ENV" ] && . "$ZONES_ENV"
CN_AUDIT="${GFC_ETC}/nftables-cn-ip.set"
CN_LOAD="${GFC_ETC}/nftables-cn-ip-load.nft"
BYPASS_AUDIT="${GFC_ETC}/nftables-bypass-ip.set"
BYPASS_LOAD="${GFC_ETC}/nftables-bypass-ip-load.nft"
if [ -f "$GFC_ROOT/deploy/immortalwrt/lib-gfc-paths.sh" ]; then
	. "$GFC_ROOT/deploy/immortalwrt/lib-gfc-paths.sh"
	gfc_resolve_lib
fi
BUNDLE="${GFC_LIB:-/etc/gfc-client/lib}/state/config_bundle.json"
AWG_IFACE="${GFC_AWG_IFACE:-awg0}"
AWG_MSS="${GFC_AWG_MSS:-1240}"

json_path() {
	local f="$1" p="$2" key
	[ -f "$f" ] || return 0
	if command -v jsonfilter >/dev/null 2>&1; then
		jsonfilter -i "$f" -e "@.$p" 2>/dev/null || true
		return 0
	fi
	key="${p##*.}"
	awk -F'"' -v k="$key" '
		$0 ~ "\"" k "\"" {
			for (i = 1; i <= NF; i++) if ($i == k && $(i + 2) != "") { print $(i + 2); exit }
		}
	' "$f" 2>/dev/null || true
}

load_transport() {
	local v
	v="$(json_path "$BUNDLE" transport | tr 'A-Z' 'a-z')"
	[ "$v" = "awg" ] && echo "awg" || echo "reality"
}

load_awg_inner_ip() {
	json_path "$BUNDLE" awg.innerIp | sed 's#/32$##'
}

# ADR-0009 D1: only an L3 UDP tunnel (AWG/WireGuard) can carry UDP. VLESS owns
# a TCP transport, so punting/marking UDP into it can only fail or leak.
udp_tunnel_capable() {
	[ "$(load_transport)" = "awg" ]
}

# ADR-0009 D2: QUIC (UDP/443) is blocked only when the tunnel cannot carry it,
# so browsers fall back to TCP and every flow ends up proxied. Explicit
# GFC_BLOCK_QUIC=1/0 always wins for troubleshooting.
block_quic_enabled() {
	case "$BLOCK_QUIC_OVERRIDE" in
		1) return 0 ;;
		0) return 1 ;;
	esac
	! udp_tunnel_capable
}

load_awg_endpoint() {
	json_path "$BUNDLE" awg.endpoint
}

# ADR-0007: WSS transport wraps AWG — the outer packet becomes TCP <node>:443.
# It must be excluded from tunnel capture exactly like the raw UDP endpoint,
# otherwise the WSS control connection loops back into the tunnel.
load_wstunnel_enabled() {
	case "$(json_path "$BUNDLE" awg.wstunnel.enabled | tr 'A-Z' 'a-z')" in
		true|1|yes) return 0 ;;
		*) return 1 ;;
	esac
}
load_wstunnel_node_port() {
	local p
	p="$(json_path "$BUNDLE" awg.wstunnel.nodePort)"
	case "$p" in ''|*[!0-9]*) echo 443 ;; *) echo "$p" ;; esac
}

# 分流出口（awg1..N 等自定义/平台隧道）的接口列表。
# 隧道由 gfc-api 写入 UCI（原生隧道 + ADR-0004 平台下发的 pline-*），
# 这里按 UCI 枚举接口，避免再解析 tunnels.json。系统 awg0 由上面的
# masquerade 逻辑单独处理，TUN_IFACE 是本地单箱出口，均跳过。
list_tunnel_ifaces() {
	local sec proto addr
	uci -q show network 2>/dev/null | sed -n 's/^\(network\.[^=]*\)=interface$/\1/p' | while read -r key; do
		sec="${key#network.}"
		[ "$sec" = "$AWG_IFACE" ] && continue
		[ "$sec" = "$TUN_IFACE" ] && continue
		proto="$(uci -q get "network.$sec.proto" 2>/dev/null || true)"
		case "$proto" in
			amneziawg|wireguard) ;;
			*) continue ;;
		esac
		addr="$(uci -q get "network.$sec.addresses" 2>/dev/null || true)"
		[ -n "$addr" ] || continue
		# 取首个地址并去掉掩码；仅 IPv4（分流出口首期不支持 IPv6）。
		addr="${addr%% *}"
		addr="${addr%%/*}"
		case "$addr" in
			""|*:*) continue ;;
		esac
		printf '%s\n' "$sec"
	done
}

load_tunnel_nat_rules() {
	local sec addr
	for sec in $(list_tunnel_ifaces); do
		addr="$(uci -q get "network.$sec.addresses" 2>/dev/null || true)"
		addr="${addr%% *}"
		addr="${addr%%/*}"
		printf '    oifname "%s" meta nfproto ipv4 snat ip to %s\n' "$sec" "$addr"
	done
}

awg_output_exclude_rule() {
	local ep nh np
	[ "$(load_transport)" = "awg" ] || return 0
	ep="$(load_awg_endpoint)"
	[ -n "$ep" ] || return 0
	echo "    ip daddr ${ep%%:*} udp dport ${ep##*:} meta mark set 0x00000000 ct mark set 0x00000000 return"
	if load_wstunnel_enabled; then
		nh="$(json_path "$BUNDLE" awg.wstunnel.nodeHost)"
		[ -n "$nh" ] || nh="${ep%%:*}"
		np="$(load_wstunnel_node_port)"
		echo "    ip daddr ${nh} tcp dport ${np} meta mark set 0x00000000 ct mark set 0x00000000 return"
	fi
}

awg_output_exclude_byst() {
	local ep nh np
	[ "$(load_transport)" = "awg" ] || return 0
	ep="$(load_awg_endpoint)"
	[ -n "$ep" ] || return 0
	echo "    ip daddr ${ep%%:*} udp dport ${ep##*:} return"
	if load_wstunnel_enabled; then
		nh="$(json_path "$BUNDLE" awg.wstunnel.nodeHost)"
		[ -n "$nh" ] || nh="${ep%%:*}"
		np="$(load_wstunnel_node_port)"
		echo "    ip daddr ${nh} tcp dport ${np} return"
	fi
}

active_egress_iface() {
	if [ "$(load_transport)" = "awg" ] && ip link show "$AWG_IFACE" >/dev/null 2>&1; then
		echo "$AWG_IFACE"
	else
		echo "$TUN_IFACE"
	fi
}

[ -n "$LAN_IFACE" ] || LAN_IFACE="br-lan"
[ -n "$LAN_ADDR" ] || LAN_ADDR="192.168.68.1"

if id -u "$MOSDNS_USER" >/dev/null 2>&1; then
	MOSDNS_UID="$(id -u "$MOSDNS_USER" 2>/dev/null || echo "$MOSDNS_UID")"
fi
if id -u "$SINGBOX_USER" >/dev/null 2>&1; then
	SINGBOX_UID="$(id -u "$SINGBOX_USER" 2>/dev/null || echo "$SINGBOX_UID")"
fi

mask_prefix() {
	case "$1" in
		255.255.255.255) echo 32 ;;
		255.255.255.252) echo 30 ;;
		255.255.255.248) echo 29 ;;
		255.255.255.240) echo 28 ;;
		255.255.255.224) echo 27 ;;
		255.255.255.192) echo 26 ;;
		255.255.255.128) echo 25 ;;
		255.255.255.0) echo 24 ;;
		255.255.254.0) echo 23 ;;
		255.255.252.0) echo 22 ;;
		255.255.248.0) echo 21 ;;
		255.255.240.0) echo 20 ;;
		255.255.224.0) echo 19 ;;
		255.255.192.0) echo 18 ;;
		255.255.128.0) echo 17 ;;
		255.255.0.0) echo 16 ;;
		*) echo 24 ;;
	esac
}

network_cidr() {
	local ip="$1" prefix="$2"
	awk -F. -v p="$prefix" '{ if (p == 24) printf "%s.%s.%s.0/24\n",$1,$2,$3; else print $0"/"p }' <<EOF
$ip
EOF
}

is_ipv4() {
	echo "$1" | awk -F. 'NF == 4 {
		for (i = 1; i <= 4; i++) {
			if ($i !~ /^[0-9]+$/ || $i < 0 || $i > 255) exit 1
		}
		exit 0
	} { exit 1 }'
}

# Hitch CE must be a real unicast host (TRANSPARENT_MODE.md: learn hosts, not APIPA).
is_hitch_ce() {
	is_ipv4 "$1" || return 1
	case "$1" in
		127.*|169.254.*|224.*|225.*|226.*|227.*|228.*|229.*|230.*|231.*|232.*|233.*|234.*|235.*|236.*|237.*|238.*|239.*|255.*)
			return 1 ;;
		172.31.252.*|172.31.253.*)
			return 1 ;;
		172.19.0.0|172.19.0.1|172.19.0.2|172.19.0.3)
			return 1 ;;
	esac
	return 0
}

is_rfc1918() {
	is_ipv4 "$1" || return 1
	case "$1" in
		10.*) return 0 ;;
		192.168.*) return 0 ;;
		172.1[6-9].*|172.2[0-9].*|172.3[0-1].*) return 0 ;;
	esac
	return 1
}

# Hitch GW must be the on-link ARP next hop, not a transit VPN/CDN address.
is_onlink_gw() {
	local ce="$1" gw="$2"
	is_hitch_ce "$gw" || return 1
	if [ -n "$ce" ] && [ "$gw" = "$ce" ]; then
		return 1
	fi
	if ! is_hitch_ce "$ce"; then
		return 0
	fi
	if is_rfc1918 "$ce"; then
		is_rfc1918 "$gw"
		return $?
	fi
	if is_rfc1918 "$gw"; then
		return 1
	fi
	return 0
}

# nft interval sets reject a host that already sits inside a listed prefix.
# RFC1918 CE/GW are covered by the static 10/8 172.16/12 192.168/16 rows.
no_steal_needs_host() {
	local ip="$1"
	is_ipv4 "$ip" || return 1
	case "$ip" in
		127.*) return 1 ;;
	esac
	if is_rfc1918 "$ip"; then
		return 1
	fi
	return 0
}

# Comma-separated IPv4 addresses on an iface (no prefix). Bypass DNS pointed
# at the WAN IP must skip redirect; inet `fib daddr type local` may not match.
list_iface_ipv4_csv() {
	local dev="$1" addr csv=""
	[ -n "$dev" ] || return 0
	for addr in $(ip -4 -o addr show dev "$dev" 2>/dev/null | awk '{print $4}'); do
		addr="${addr%%/*}"
		is_ipv4 "$addr" || continue
		[ "$addr" = "127.0.0.1" ] && continue
		if [ -n "$csv" ]; then
			csv="$csv, $addr"
		else
			csv="$addr"
		fi
	done
	echo "$csv"
}

LAN_CIDR="${GFC_LAN_CIDR:-$(network_cidr "$LAN_ADDR" "$(mask_prefix "$LAN_MASK")")}"
LAN_IFACES="${GFC_LAN_IFACES:-$LAN_IFACE}"
LAN_CIDRS="${GFC_LAN_CIDRS:-$LAN_CIDR}"
# 生成 nft 集合字面量（单值也合法：iifname { "br-lan" }）
LAN_SET=""
for _d in $LAN_IFACES; do LAN_SET="${LAN_SET:+$LAN_SET, }\"$_d\""; done
LAN_SET="{ $LAN_SET }"
LAN_CIDR_SET=""
for _c in $LAN_CIDRS; do LAN_CIDR_SET="${LAN_CIDR_SET:+$LAN_CIDR_SET, }$_c"; done
LAN_CIDR_SET="{ $LAN_CIDR_SET }"
# ADR-0008: 覆盖层优先。运行期在线更新的数据落在 $GFC_ETC/rules（OTA 后仍
# 保留），捆绑默认在 $GFC_ROOT/share/rules；显式 GFC_CN_IP_LIST 最高优先。
# 最后一行是旧镜像兜底：只换了本脚本但镜像仍是旧路径时，不能因此落成空 TO_CN。
CN_LIST="${GFC_CN_IP_LIST:-$GFC_ETC/rules/china_ip_list.txt}"
[ -f "$CN_LIST" ] || CN_LIST="$GFC_ROOT/share/rules/china_ip_list.txt"
[ -f "$CN_LIST" ] || CN_LIST="$GFC_ROOT/share/easymosdns/rules/china_ip_list.txt"

# Stock OpenWrt dnsmasq dns_redirect installs table inet dnsmasq (priority -95).
# With port=0 that becomes redirect to :0 (UDP/53 blackhole). Not a GFC table.
purge_dnsmasq_dns_hijack() {
	nft delete table inet dnsmasq 2>/dev/null || true
}

# AAAA 过滤策略：代理数据面（nft gfc 表 / sing-box TPROXY）当前仅处理 IPv4，
# 不接 IPv6。若放行 AAAA，客户端拿到 IPv6 后会优先走原生 WAN 出口，绕过代理
# 并被上游黑洞。因此默认恒过滤 AAAA；仅当显式开启 IPv6 代理开关
# （GFC_IPV6_PROXY=1，将来数据面支持 IPv6 出站后由调用方导出）且 WAN 确有
# IPv6 上游时才放行。只在取值变化时提交 UCI 并重启 dnsmasq，避免每次 start
# 都抖动 DNS。
apply_aaaa_policy() {
	command -v uci >/dev/null 2>&1 || return 0
	uci -q get dhcp.@dnsmasq[0] >/dev/null 2>&1 || return 0
	local want=1 cur v6up=0
	if ip -6 route show default 2>/dev/null | grep -q '^default'; then
		v6up=1
	elif ip -6 addr show dev "$WAN_IFACE" 2>/dev/null | grep -q 'inet6 2[0-9a-f]'; then
		v6up=1
	fi
	local ipv6_proxy="${GFC_IPV6_PROXY:-0}"
	[ "$ipv6_proxy" = "1" ] && [ "$v6up" = "1" ] && want=0
	cur="$(uci -q get dhcp.@dnsmasq[0].filter_aaaa 2>/dev/null || true)"
	[ -n "$cur" ] || cur=0
	[ "$cur" = "$want" ] && return 0
	uci set dhcp.@dnsmasq[0].filter_aaaa="$want" || return 0
	uci commit dhcp 2>/dev/null || true
	/etc/init.d/dnsmasq restart >/dev/null 2>&1 || true
	echo "aaaa filter: filter_aaaa=$want (ipv6_upstream=$v6up ipv6_proxy=$ipv6_proxy)"
}

stop_proxy_only() {
	_clear_fwmark_rules
	_clear_bypass_fib_rules
	ip -4 route flush table "$TABLE" 2>/dev/null || true
	nft delete table inet gfc 2>/dev/null || true
	nft delete table inet gfc_client_mangle 2>/dev/null || true
	[ -x "$GFC_ROOT/deploy/apply-tc-htb.sh" ] && sh "$GFC_ROOT/deploy/apply-tc-htb.sh" remove 2>/dev/null || true
}

start_direct() {
	stop_proxy_only
	_fw4_sh="${GFC_ROOT}/deploy/immortalwrt/disable-immortalwrt-fw4.sh"
	[ -f "$_fw4_sh" ] && sh "$_fw4_sh" 2>/dev/null || true
	nft delete table inet gfc_dns_hijack 2>/dev/null || true
	nft delete table inet nat 2>/dev/null || true
	purge_dnsmasq_dns_hijack
	apply_wan_nat
	apply_dns_hijack
	apply_aaaa_policy || true
	date +%s > "$GFC_ROUTING_APPLIED_MARKER" 2>/dev/null || true
	echo "gfc routing: direct mode (dns hijack + snat, proxy disabled)"
}

stop_rules() {
	_clear_fwmark_rules
	_clear_bypass_fib_rules
	if [ -x "$GFC_ROOT/deploy/immortalwrt/gfc-awg.sh" ]; then
		sh "$GFC_ROOT/deploy/immortalwrt/gfc-awg.sh" down 2>/dev/null || true
	fi
	ip -4 route flush table "$TABLE" 2>/dev/null || true
	nft delete table inet gfc 2>/dev/null || true
	nft delete table inet gfc_client_mangle 2>/dev/null || true
	nft delete table inet gfc_dns_hijack 2>/dev/null || true
	nft delete table inet nat 2>/dev/null || true
	nft delete table netdev gfc_trans 2>/dev/null || true
	[ -x "$GFC_ROOT/deploy/apply-tc-htb.sh" ] && sh "$GFC_ROOT/deploy/apply-tc-htb.sh" remove 2>/dev/null || true
}

# Flush (not delete) the gfc nft tables before a rebuild. Keeps the table
# objects present so concurrent observers (gfc-agent platform-objects Apply,
# policyrouting) never see an "inet gfc 表不存在" window between teardown and
# rebuild. Used by start_rules; genuine teardown (ACTION=stop) still uses
# stop_rules which deletes the tables. Unlike stop_rules this deliberately
# does NOT bring awg down or remove tc — start_rules re-applies both, so
# skipping them avoids an unnecessary flap during a redundant start.
flush_rules_for_rebuild() {
	_clear_fwmark_rules
	_clear_bypass_fib_rules
	ip -4 route flush table "$TABLE" 2>/dev/null || true
	nft flush table inet gfc 2>/dev/null || true
	nft flush table inet gfc_client_mangle 2>/dev/null || true
	nft flush table inet gfc_dns_hijack 2>/dev/null || true
	nft flush table inet nat 2>/dev/null || true
	nft flush table netdev gfc_trans 2>/dev/null || true
}

# Coalesce redundant recent starts. A live apply triggers several gfc-routing
# start callers (live-apply path, retryRoutingStart, hotplug 99-gfc-tun, the
# after-sing-box hook); they serialize on the lock and each would re-run the
# destructive flush→rebuild, causing a multi-minute nft/br-trans flap storm.
# If a start completed recently and inet gfc is still present, exit 0. A real
# re-apply (learning update, config change) falls through once the window
# elapses or whenever the table is missing.
GFC_ROUTING_APPLIED_MARKER="${GFC_ROUTING_APPLIED_MARKER:-/var/run/gfc-routing.applied}"
GFC_ROUTING_COALESCE_WINDOW="${GFC_ROUTING_COALESCE_WINDOW:-10}"
maybe_coalesce_start() {
	[ "$ACTION" = "start" ] || return 0
	local marker="$GFC_ROUTING_APPLIED_MARKER"
	[ -f "$marker" ] || return 0
	nft list table inet gfc >/dev/null 2>&1 || return 0
	# Marker content is the epoch of the last successful apply (written with
	# `date +%s`). Read it back instead of stat(1): busybox on ImmortalWrt
	# ships no stat applet, so `stat -c %Y` is unavailable on the device.
	local mtime now age
	mtime="$(cat "$marker" 2>/dev/null)"
	case "$mtime" in ''|*[!0-9]*) return 0 ;; esac
	now="$(date +%s)"
	age=$((now - mtime))
	if [ "$age" -ge 0 ] 2>/dev/null && [ "$age" -lt "$GFC_ROUTING_COALESCE_WINDOW" ] 2>/dev/null; then
		echo "gfc routing: coalesce skip (last apply ${age}s ago, inet gfc present)"
		# 合并窗口内跳过 nft 重建，但网关/旁路模式仍需收敛主默认路由：
		# 外部事件（netifd 装上竞争默认、管理口插/拔线）可能在窗口内改变主表，
		# 不重建 nft 也要确保默认落在 UI 选的主 WAN 口。透明模式不动（保护 hitch 默认）。
		if [ "$(load_proxy_mode)" != "transparent" ]; then
			assert_primary_default_route || true
		fi
		# ADR-0007: 合并窗口跳过了 start_rules（含 gfc-awg.sh apply），但 WSS 开关的
		# 生效完全依赖 gfc-awg.sh apply——它负责起/停 wstunnel client 并把 awg peer
		# endpoint 改写为 127.0.0.1:<local_port>（或回滚 raw）。若此处不 reconcile，
		# 用户在传输切换后 10s 内开 WSS 会被整段跳过；更糟的是 agent 已把该版本标记
		# 为 applied 并 ack，后续 tick 版本匹配不再重 apply，WSS 永久卡死（表现：
		# bundle 里 wstunnel.enabled=true，但 awg endpoint 仍是 raw、无 wstunnel 进程）。
		# gfc-awg.sh apply 幂等：awg/WSS 参数未变时仅做配置文件比对后 no-op（不 flap），
		# 状态变化时才重建接口。因此在合并路径补一次是安全的，顺序与 start_rules 一致
		# （先 awg apply 拉起/改写 endpoint，再补 table 2022 策略路由）。
		if [ -x "$GFC_ROOT/deploy/immortalwrt/gfc-awg.sh" ]; then
			sh "$GFC_ROOT/deploy/immortalwrt/gfc-awg.sh" apply || \
				echo "WARN: coalesce-path awg reconcile failed; keeping $TUN_IFACE path" >&2
		fi
		# TUN 已起时补装 table 2022 策略路由：hotplug 99-gfc-tun / retry 触发的
		# start 常落在合并窗口，跳过会导致切换模式后 table 2022 默认缺失、下联不通。
		ensure_policy_routes
		exit 0
	fi
}

# Remove every fwmark→table rule (hotplug + sing-box post-start can leave duplicates).
_clear_fwmark_rules() {
	local i=0
	while [ "$i" -lt 16 ]; do
		if ip -4 rule del pref 100 fwmark "$MARK" lookup "$TABLE" 2>/dev/null; then
			i=$((i + 1))
			continue
		fi
		if ip -4 rule del fwmark "$MARK" lookup "$TABLE" 2>/dev/null; then
			i=$((i + 1))
			continue
		fi
		if ip -4 rule del fwmark "$MARK" table "$TABLE" 2>/dev/null; then
			i=$((i + 1))
			continue
		fi
		break
	done
}

# Dest @bypass_ip must FIB via main even when the socket already has SO_MARK
# 0x2023 (nft OUTPUT unmark runs after connect() lookup).
_clear_bypass_fib_rules() {
	local i=0
	while [ "$i" -lt 64 ]; do
		if ip -4 rule del pref "$BYPASS_RULE_PREF" 2>/dev/null; then
			i=$((i + 1))
			continue
		fi
		break
	done
}

_each_bypass_ip() {
	[ -f "$BYPASS_AUDIT" ] || return 0
	local ip
	while read -r ip; do
		ip="${ip%%/*}"
		ip="${ip%%#*}"
		ip="$(echo "$ip" | tr -d ' \t\r')"
		[ -n "$ip" ] || continue
		is_ipv4 "$ip" || continue
		echo "$ip"
	done < "$BYPASS_AUDIT"
}

apply_bypass_fib_rules() {
	local ip n=0
	_clear_bypass_fib_rules
	for ip in $(_each_bypass_ip); do
		if ip -4 rule add pref "$BYPASS_RULE_PREF" to "$ip" lookup main 2>/dev/null || \
			ip -4 rule add pref "$BYPASS_RULE_PREF" to "$ip/32" lookup main 2>/dev/null || \
			ip -4 rule add pref "$BYPASS_RULE_PREF" to "$ip" table main 2>/dev/null; then
			n=$((n + 1))
		else
			echo "WARN: ip rule pref $BYPASS_RULE_PREF to $ip lookup main failed" >&2
		fi
	done
	[ "$n" -gt 0 ] && echo "bypass fib: $n dest(s) pref $BYPASS_RULE_PREF lookup main"
}

apply_bypass_policy_host_routes() {
	local ip via dev def
	def="$(ip -4 route show default 2>/dev/null | awk '/^default/ { print; exit }')"
	[ -n "$def" ] || return 0
	echo "$def" | grep -qw "dev $TUN_IFACE" && return 0
	via="$(echo "$def" | awk '{ for (i = 1; i <= NF; i++) if ($i == "via") { print $(i + 1); exit } }')"
	dev="$(echo "$def" | awk '{ for (i = 1; i <= NF; i++) if ($i == "dev") { print $(i + 1); exit } }')"
	[ -n "$dev" ] || return 0
	for ip in $(_each_bypass_ip); do
		if [ -n "$via" ]; then
			ip -4 route replace "$ip/32" via "$via" dev "$dev" onlink table "$TABLE" 2>/dev/null || \
				ip -4 route replace "$ip/32" via "$via" dev "$dev" table "$TABLE" 2>/dev/null || true
		else
			ip -4 route replace "$ip/32" dev "$dev" table "$TABLE" 2>/dev/null || true
		fi
	done
}

# AWG 隧道与分流隧道的 TCP MSS 钳制。
# `tcp option maxseg size set` 在 nat 链里不生效（nft 只在 mangle/filter 链
# 应用该表达式）。此前写在 inet nat postrouting，SYN 仍宣告 mss 1460，
# 对端按 1368 发包，内层 1408B 超过 awg0 mtu 1280 被整包丢弃，
# 表现为 DNS/HTTP 正常、HTTPS 握手卡死。这里单独建 mangle 链表。
apply_awg_mss_clamp() {
	local ifaces t
	ifaces="\"$AWG_IFACE\""
	for t in $(list_tunnel_ifaces); do
		ifaces="$ifaces, \"$t\""
	done
	nft delete table inet gfc_mss 2>/dev/null || true
	if ! nft -f - <<EOF 2>/dev/null
table inet gfc_mss {
  chain postrouting {
    type filter hook postrouting priority mangle; policy accept;
    oifname { $ifaces } tcp flags syn tcp option maxseg size set $AWG_MSS
  }
}
EOF
	then
		echo "WARN: awg mss clamp failed" >&2
		return 1
	fi
}

apply_wan_nat() {
	local proxy_mode masq_match isp hitch err tunnel_nat
	proxy_mode="$(load_proxy_mode)"
	masq_match="    oifname \"$WAN_IFACE\" masquerade"
	if [ "$proxy_mode" = "bypass" ]; then
		masq_match="    oifname \"$WAN_IFACE\" ip saddr $LAN_CIDR_SET masquerade"
	elif [ "$proxy_mode" = "transparent" ]; then
		isp="$(load_trans_isp)"
		hitch="$(load_hitch_ip)"
		masq_match=""
		# Hitch SNAT only. DNAT/DNS trampoline are added afterwards so a
		# syntax miss cannot wipe inet nat (set -e).
		if is_hitch_ce "$hitch"; then
			# DNS server replies (sport 53) must not hitch-SNAT to hitch_ip.
			# Later oif SNAT would overwrite conntrack un-DNAT / trampoline
			# and emit src=CE dst=CE; clients drop that as a martian timeout.
			masq_match="    udp sport 53 return
    tcp sport 53 return"
			if [ -n "$isp" ]; then
				masq_match="$masq_match
    oifname \"$isp\" meta nfproto ipv4 snat ip to $hitch"
			fi
			if ip link show br-trans >/dev/null 2>&1; then
				masq_match="$masq_match
    oifname \"br-trans\" meta nfproto ipv4 ip saddr != $hitch snat ip to $hitch"
			fi
		fi
		[ -n "$masq_match" ] || masq_match="    ip saddr $LAN_CIDR_SET accept"
	fi
	if [ "$(load_transport)" = "awg" ]; then
		awg_inner="$(load_awg_inner_ip)"
		if [ -n "$awg_inner" ]; then
			masq_match="$masq_match
    oifname \"$AWG_IFACE\" meta nfproto ipv4 snat ip to $awg_inner"
		fi
	fi
	# 自定义/平台分流出口：LAN 命中策略走 awgN 时源地址仍是内网 IP，
	# 必须 SNAT 成该隧道 inner IP，否则节点侧无回程路由。
	tunnel_nat="$(load_tunnel_nat_rules)"
	if [ -n "$tunnel_nat" ]; then
		masq_match="$masq_match
$tunnel_nat"
	fi
	err="$(mktemp)"
	nft delete table inet nat 2>/dev/null || true
	if ! nft -f - <<EOF 2>"$err"
table inet nat {
  chain postrouting {
    type nat hook postrouting priority srcnat; policy accept;
$masq_match
  }
}
EOF
	then
		echo "WARN: apply_wan_nat: $(tr '\n' ' ' <"$err")" >&2
		nft -f - <<EOF 2>/dev/null || true
table inet nat {
  chain postrouting {
    type nat hook postrouting priority srcnat; policy accept;
    ip saddr $LAN_CIDR_SET accept
  }
}
EOF
		rm -f "$err"
		return 1
	fi
	rm -f "$err"
	apply_awg_mss_clamp || true
	if [ "$proxy_mode" = "transparent" ]; then
		apply_trans_dns_snat || true
	fi
}

# 只刷新 inet nat（隧道新增/删除后由 gfc-agent 调用），
# 避免为了新增一条 awgN 的 SNAT 去整份重放路由与 nft。
refresh_nat_rules() {
	apply_wan_nat || echo "WARN: apply_wan_nat failed" >&2
	echo "gfc routing: nat refreshed (tunnels=$(load_tunnel_nat_rules | wc -l))"
}

# DNS replies must keep the resolver the client asked (NFT §9.4). Insert at
# head, before sport-53 return + hitch SNAT. The return in apply_wan_nat is
# the stop so hitch SNAT cannot overwrite. Never fail the table.
apply_trans_dns_snat() {
	local cpe proto oif err ce
	cpe="$(load_trans_cpe)"
	ce="$(load_trans_ce)"
	[ -n "$cpe" ] || return 0
	err="$(mktemp)" || return 0
	for proto in udp tcp; do
		for oif in "$cpe" br-trans "$(load_trans_isp)"; do
			ip link show "$oif" >/dev/null 2>&1 || continue
			: >"$err"
			# Skip when original daddr is already CE: that is a new
			# flow (unbound replied from the wrong src), not a DNAT reverse.
			if is_hitch_ce "$ce"; then
				if nft insert rule inet nat postrouting meta nfproto ipv4 oifname "$oif" "$proto" sport 53 ct original ip daddr != "$ce" snat ip to ct original ip daddr 2>"$err"; then
					continue
				fi
			fi
			if nft insert rule inet nat postrouting meta nfproto ipv4 oifname "$oif" "$proto" sport 53 snat ip to ct original ip daddr 2>"$err"; then
				continue
			fi
			if nft insert rule inet nat postrouting meta nfproto ipv4 oifname "$oif" "$proto" sport 53 snat ip to ct original daddr 2>"$err"; then
				continue
			fi
			echo "WARN: transparent DNS trampoline SNAT $proto oif $oif: $(tr '\n' ' ' <"$err")" >&2
		done
	done
	rm -f "$err"
	return 0
}

apply_dns_hijack() {
	local proxy_mode hosts wan_rules set_block wan_local wan_ips hijack lan_rules trans_rules vip exclude exclude_set cpe_if
	proxy_mode="$(load_proxy_mode)"
	hijack="$(load_dns_hijack)"
	hosts="$(load_customer_host_elements)"
	wan_rules=""
	set_block=""
	lan_rules=""
	trans_rules=""
	if [ "$hijack" = "on" ]; then
		lan_rules="
    iifname $LAN_SET udp dport 53 redirect to :$DNS_PORT
    iifname $LAN_SET tcp dport 53 redirect to :$DNS_PORT"
	elif [ "$proxy_mode" = "bypass" ]; then
		# Bypass+off: keep LAN mini-gateway hijack; drop WAN customer steal.
		lan_rules="
    iifname $LAN_SET udp dport 53 redirect to :$DNS_PORT
    iifname $LAN_SET tcp dport 53 redirect to :$DNS_PORT"
	fi
	if [ "$proxy_mode" = "bypass" ] && [ "$hijack" = "on" ]; then
		if [ -n "$hosts" ]; then
			set_block="
  set customer_hosts {
    type ipv4_addr
    flags interval
    elements = { $hosts }
  }"
		else
			set_block="
  set customer_hosts {
    type ipv4_addr
    flags interval
  }"
		fi
		wan_local=""
		wan_ips="$(list_iface_ipv4_csv "$WAN_IFACE")"
		if [ -n "$wan_ips" ]; then
			wan_local="
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts udp dport 53 ip daddr { $wan_ips } return
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts tcp dport 53 ip daddr { $wan_ips } return"
		fi
		wan_rules="$wan_local
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts udp dport 53 meta nfproto ipv4 fib daddr . iif type local return
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts tcp dport 53 meta nfproto ipv4 fib daddr . iif type local return
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts udp dport 53 redirect to :$DNS_PORT
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts tcp dport 53 redirect to :$DNS_PORT"
	fi
	if [ "$proxy_mode" = "transparent" ]; then
		vip="$(load_dns_vip)"
		exclude="$(load_dns_exclude_elements)"
		exclude_set=""
		if [ -n "$exclude" ]; then
			exclude_set="
  set dns_exclude {
    type ipv4_addr
    flags interval
    elements = { $exclude }
  }"
		else
			exclude_set="
  set dns_exclude {
    type ipv4_addr
    flags interval
  }"
		fi
		set_block="$exclude_set"
		trans_rules=""
		# Stolen DNS RX: veth gfc-ce, macvlan gfc-rx, bridge, or remaining slave iif.
		for iif in $(load_trans_steal_iifs); do
			[ -n "$iif" ] || continue
			trans_rules="$trans_rules
    iifname \"$iif\" udp dport 53 ip daddr $vip return
    iifname \"$iif\" tcp dport 53 ip daddr $vip return
    iifname \"$iif\" udp dport 53 ip daddr @dns_exclude return
    iifname \"$iif\" tcp dport 53 ip daddr @dns_exclude return"
		done
		if [ "$hijack" = "on" ]; then
			for iif in $(load_trans_steal_iifs); do
				[ -n "$iif" ] || continue
				trans_rules="$trans_rules
    iifname \"$iif\" udp dport 53 dnat ip to $vip
    iifname \"$iif\" tcp dport 53 dnat ip to $vip"
			done
		fi
	fi
	nft delete table inet gfc_dns_hijack 2>/dev/null || true
	nft -f - <<EOF
table inet gfc_dns_hijack {$set_block
  chain prerouting {
    type nat hook prerouting priority dstnat; policy accept;$lan_rules$wan_rules$trans_rules
  }
}
EOF
	purge_dnsmasq_dns_hijack
}

fmt_ext_const_elements() {
	local out="" token
	for token in $(echo "$EXT_CONST_IPS" | tr ',' ' '); do
		token="${token%%/*}"
		[ -n "$token" ] || continue
		is_ipv4 "$token" || continue
		[ -n "$out" ] && out="$out, "
		out="${out}${token}"
	done
	[ -n "$out" ] || out="8.8.4.4, 8.8.8.8, 1.1.1.1, 1.0.0.1"
	echo "$out"
}

load_routing_mode() {
	local mode="split"
	local f="${GFC_ETC}/routing-mode.json"
	if [ -f "$f" ]; then
		if command -v jsonfilter >/dev/null 2>&1; then
			mode="$(jsonfilter -i "$f" -e '@.mode' 2>/dev/null || echo split)"
		else
			mode="$(awk -F'"' '/"mode"[[:space:]]*:/ { print tolower($4); exit }' "$f" 2>/dev/null || echo split)"
		fi
	fi
	mode="$(echo "$mode" | tr 'A-Z' 'a-z')"
	case "$mode" in
		global) echo "global" ;;
		*) echo "split" ;;
	esac
}

load_proxy_mode() {
	local env_mode file_mode f
	env_mode="$(echo "${GFC_PROXY_MODE:-}" | tr 'A-Z' 'a-z')"
	file_mode=""
	f="${GFC_ETC}/proxy-mode.json"
	if [ -f "$f" ]; then
		if command -v jsonfilter >/dev/null 2>&1; then
			file_mode="$(jsonfilter -i "$f" -e '@.mode' 2>/dev/null || true)"
		else
			file_mode="$(awk -F'"' '/"mode"[[:space:]]*:/ { print tolower($4); exit }' "$f" 2>/dev/null || true)"
		fi
		file_mode="$(echo "$file_mode" | tr 'A-Z' 'a-z')"
	fi
	# Pending switch writes env first and only commits proxy-mode.json on confirm.
	# Env must win so leaving bypass/transparent actually applies gateway nft.
	case "$env_mode" in
		gateway|bypass|transparent) echo "$env_mode"; return 0 ;;
	esac
	case "$file_mode" in
		gateway|bypass|transparent) echo "$file_mode"; return 0 ;;
	esac
	echo "gateway"
}

load_customer_host_elements() {
	local f="${GFC_ETC}/customer-hosts.json"
	local out="" token
	[ -f "$f" ] || { echo ""; return 0; }
	for token in $(grep -Eo '([0-9]{1,3}\.){3}[0-9]{1,3}(/[0-9]+)?' "$f" 2>/dev/null || true); do
		[ -n "$token" ] || continue
		is_ipv4 "${token%%/*}" || continue
		[ -n "$out" ] && out="$out, "
		out="${out}${token}"
	done
	echo "$out"
}

json_get() {
	local f="$1" key="$2"
	[ -f "$f" ] || return 0
	if command -v jsonfilter >/dev/null 2>&1; then
		jsonfilter -i "$f" -e "@.$key" 2>/dev/null || true
	else
		awk -F'"' -v k="$key" '
			$0 ~ "\"" k "\"" {
				for (i = 1; i <= NF; i++) if ($i == k && $(i+2) != "") { print $(i+2); exit }
			}
		' "$f" 2>/dev/null || true
	fi
}

load_dns_hijack() {
	local f="${GFC_ETC}/dns-hijack.json" v
	v="$(json_get "$f" enabled | tr 'A-Z' 'a-z')"
	case "$v" in
		false|0|off|no) echo "off" ;;
		*) echo "on" ;;
	esac
}

load_dns_vip() {
	local f="${GFC_ETC}/dns-hijack.json" v
	v="$(json_get "$f" vip)"
	is_ipv4 "$v" && echo "$v" || echo "172.31.253.53"
}

load_dns_exclude_elements() {
	local f="${GFC_ETC}/dns-hijack.json"
	local out="" token vip
	vip="$(load_dns_vip)"
	[ -f "$f" ] || { echo ""; return 0; }
	for token in $(grep -Eo '([0-9]{1,3}\.){3}[0-9]{1,3}(/[0-9]+)?' "$f" 2>/dev/null || true); do
		[ -n "$token" ] || continue
		is_ipv4 "${token%%/*}" || continue
		[ "${token%%/*}" = "$vip" ] && continue
		[ -n "$out" ] && out="$out, "
		out="${out}${token}"
	done
	echo "$out"
}

load_trans_isp() { json_get "${GFC_ETC}/transparent-ports.json" isp_port; }
load_trans_cpe() { json_get "${GFC_ETC}/transparent-ports.json" cpe_port; }
load_trans_ce() { json_get "${GFC_ETC}/transparent-learned.json" ce_ip; }
load_trans_gw() { json_get "${GFC_ETC}/transparent-learned.json" gw_ip; }
load_trans_cpe_mac() { json_get "${GFC_ETC}/transparent-learned.json" cpe_mac; }
load_trans_pe_mac() { json_get "${GFC_ETC}/transparent-learned.json" pe_mac; }
load_hitch_mode() { json_get "${GFC_ETC}/transparent-hitch.json" mode; }
load_spare_ip() { json_get "${GFC_ETC}/transparent-spare.json" ip; }

load_hitch_ip() {
	local v
	v="$(json_get "${GFC_ETC}/transparent-hitch.json" hitch_ip)"
	if is_hitch_ce "$v"; then
		echo "$v"
		return
	fi
	load_trans_ce
}

load_hitch_src_mac() {
	local v
	v="$(json_get "${GFC_ETC}/transparent-hitch.json" hitch_src_mac | tr 'A-Z' 'a-z')"
	if [ -n "$v" ]; then
		echo "$v"
		return
	fi
	load_trans_cpe_mac
}

# IP MAC pairs from learned hosts object. Keys look like "10.0.0.2": {
load_trans_host_lines() {
	local f="${GFC_ETC}/transparent-learned.json"
	[ -f "$f" ] || return 0
	awk '
		{
			if (match($0, /"([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)"[[:space:]]*:[[:space:]]*\{/)) {
				ip = substr($0, RSTART+1)
				sub(/".*/, "", ip)
				next
			}
			if (ip != "" && match($0, /"mac"[[:space:]]*:[[:space:]]*"[^"]+"/)) {
				mac = $0
				sub(/.*"mac"[[:space:]]*:[[:space:]]*"/, "", mac)
				sub(/".*/, "", mac)
				print ip, mac
				ip = ""
			}
		}
	' "$f"
}

trans_keep_onlink_host() {
	local dest="$1" ip hip hmac
	ip="${dest%%/*}"
	[ -n "$ip" ] || return 1
	while read -r hip hmac; do
		[ "$hip" = "$ip" ] && return 0
	done <<EOF
$(load_trans_host_lines)
EOF
	return 1
}

bridge_fdb_replace() {
	# Some images ship ip-full without bridge(8); FDB then relies on L2 learning.
	if ! command -v bridge >/dev/null 2>&1; then
		[ -n "${GFC_BRIDGE_WARNED:-}" ] || \
			echo "WARN: bridge(8) missing; static FDB skipped (L2 learning only)" >&2
		GFC_BRIDGE_WARNED=1
		return 1
	fi
	bridge fdb replace "$@" 2>/dev/null
}

hw_mac() {
	local dev="$1"
	[ -n "$dev" ] && [ -f "/sys/class/net/$dev/address" ] && cat "/sys/class/net/$dev/address" || true
}

wan_if_is_trans_port() {
	local wan isp cpe
	wan="$WAN_IFACE"
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	[ -n "$wan" ] || return 1
	[ "$wan" = "$isp" ] || [ "$wan" = "$cpe" ]
}

# Stop every netifd interface bound to isp/cpe while they are br-trans slaves.
# Persist the previous autostart value in UCI so leave-trans can restore it
# after a reboot as well as within the current process lifetime.
release_wan_from_netifd() {
	command -v uci >/dev/null 2>&1 || return 0
	local isp cpe section dev marker old changed=0
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	[ -n "$isp" ] || [ -n "$cpe" ] || return 0
	for section in $(uci -q show network 2>/dev/null | sed -n 's/^network\.\([^=]*\)=interface$/\1/p'); do
		dev="$(uci -q get "network.${section}.device" 2>/dev/null || true)"
		[ "$dev" = "$isp" ] || [ "$dev" = "$cpe" ] || continue
		marker="$(uci -q get "network.${section}.gfc_trans_auto_before" 2>/dev/null || true)"
		if [ -z "$marker" ]; then
			old="$(uci -q get "network.${section}.auto" 2>/dev/null || true)"
			[ -n "$old" ] || old="__unset__"
			# Migrate network.wan.auto=0 written by the pre-marker implementation.
			[ "$section" = "wan" ] && [ "$old" = "0" ] && old="__unset__"
			uci -q set "network.${section}.gfc_trans_auto_before=${old}"
		fi
		ifdown "$section" 2>/dev/null || true
		uci -q set "network.${section}.auto=0"
		changed=1
	done
	[ "$changed" = "0" ] || uci -q commit network
}

restore_wan_uci_auto() {
	command -v uci >/dev/null 2>&1 || return 0
	local section marker changed=0 restart=""
	for section in $(uci -q show network 2>/dev/null | sed -n 's/^network\.\([^=]*\)=interface$/\1/p'); do
		marker="$(uci -q get "network.${section}.gfc_trans_auto_before" 2>/dev/null || true)"
		[ -n "$marker" ] || continue
		if [ "$marker" = "__unset__" ]; then
			uci -q delete "network.${section}.auto"
			restart="$restart $section"
		else
			uci -q set "network.${section}.auto=${marker}"
			[ "$marker" = "0" ] || restart="$restart $section"
		fi
		uci -q delete "network.${section}.gfc_trans_auto_before"
		changed=1
	done
	if [ "$(uci -q get network.wan.disabled 2>/dev/null || true)" = "1" ]; then
		uci -q delete network.wan.disabled
		changed=1
	fi
	# Must not be `[ x ] && commit` — under set -e that returns 1 when unchanged
	# and aborts start_rules after stop_rules already deleted inet nat/gfc.
	if [ "$changed" = "1" ]; then
		uci -q commit network || true
	fi
	for section in $restart; do
		ifup "$section" 2>/dev/null || true
	done
	return 0
}

# primary_wan_gateway 返回主 WAN 口的默认网关（从 ifstatus 读 route[0].nexthop）。
# 失败/无网关返回空。只供网关/旁路模式兜底装默认路由用。
primary_wan_gateway() {
	local dev="$1" section dev2 st gw
	command -v ifstatus >/dev/null 2>&1 || { echo ""; return 0; }
	for section in $(uci -q show network 2>/dev/null | sed -n 's/^network\.\([^=]*\)=interface$/\1/p'); do
		dev2="$(uci -q get "network.${section}.device" 2>/dev/null || true)"
		[ "$dev2" = "$dev" ] || continue
		st="$(ifstatus "$section" 2>/dev/null)"
		[ -n "$st" ] || continue
		if command -v jsonfilter >/dev/null 2>&1; then
			gw="$(printf '%s' "$st" | jsonfilter -e '@.route[0].nexthop' 2>/dev/null || true)"
		else
			gw="$(printf '%s' "$st" | awk -F'"' '/"nexthop"/ {print $4; exit}')"
		fi
		[ -n "$gw" ] && { echo "$gw"; return 0; }
	done
	echo ""
}

# assert_primary_default_route 在网关/旁路模式下把主表默认路由收敛到 UI 选择的
# 主 WAN 口（WAN_IFACE）：
#   1) 删除主表里所有落在「非主出口」接口上的默认路由（直连路由不动，不切 SSH）；
#   2) 主出口缺失默认时，从 ifstatus 取网关补装一条 metric 10 的默认；
#   3) UCI 兜底：把非主 WAN 的 WAN 角色接口 metric 幂等抬高到 200，让 netifd 自发
#      选路也以主口优先（运行时正确性已由 1)+2) 保证，metric 变更在下次 ifup 生效）。
# 透明模式不调用本函数（走 hitch / OOB 自有默认路由逻辑）。
assert_primary_default_route() {
	local wan other gw section dev proto cur_metric changed=0
	wan="$WAN_IFACE"
	[ -n "$wan" ] || return 0
	[ -d "/sys/class/net/$wan" ] || return 0

	# 1) 删除非主出口上的默认路由
	for other in $(ip -4 route show default 2>/dev/null | awk '{print $5}' | sort -u); do
		[ -n "$other" ] || continue
		[ "$other" = "$wan" ] && continue
		ip -4 route del default dev "$other" 2>/dev/null || true
	done

	# 2) 主出口无默认时兜底补装
	if ! ip -4 route show default 2>/dev/null | grep -q "dev $wan "; then
		gw="$(primary_wan_gateway "$wan")"
		if [ -n "$gw" ]; then
			ip -4 route replace default via "$gw" dev "$wan" metric 10 2>/dev/null || \
			ip -4 route replace default via "$gw" dev "$wan" 2>/dev/null || true
		fi
	fi

	# 3) UCI 兜底：非主 WAN 的 WAN 角色接口 metric 抬高到 200（幂等）
	command -v uci >/dev/null 2>&1 || return 0
	for section in $(uci -q show network 2>/dev/null | sed -n 's/^network\.\([^=]*\)=interface$/\1/p'); do
		dev="$(uci -q get "network.${section}.device" 2>/dev/null || true)"
		[ "$dev" = "$wan" ] && continue
		proto="$(uci -q get "network.${section}.proto" 2>/dev/null | tr 'A-Z' 'a-z')"
		case "$proto" in
			dhcp|pppoe|dhcpv6|static) ;;
			*) continue ;;
		esac
		# 排除 LAN 段（有 dhcp.<section> 的是 LAN）
		uci -q get "dhcp.${section}" >/dev/null 2>&1 && continue
		cur_metric="$(uci -q get "network.${section}.metric" 2>/dev/null || true)"
		if [ "$cur_metric" != "200" ]; then
			uci -q set "network.${section}.metric=200"
			changed=1
		fi
	done
	if [ "$changed" = "1" ]; then
		uci -q commit network 2>/dev/null || true
	fi
	return 0
}

restore_gateway_sysctl() {
	# Stock forwarding default. Do not re-enable bridge-nf (transparent contract).
	sysctl -w net.ipv4.ip_nonlocal_bind=0 >/dev/null 2>&1 || true
	sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true
	sysctl -w net.bridge.bridge-nf-call-iptables=0 >/dev/null 2>&1 || true
	sysctl -w net.bridge.bridge-nf-call-ip6tables=0 >/dev/null 2>&1 || true
	sysctl -w net.bridge.bridge-nf-call-arptables=0 >/dev/null 2>&1 || true
	local isp cpe dev
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	for dev in "$isp" "$cpe" "$WAN_IFACE"; do
		[ -n "$dev" ] || continue
		[ -d "/sys/class/net/$dev" ] || continue
		sysctl -w "net.ipv4.conf.${dev}.rp_filter=0" >/dev/null 2>&1 || true
		sysctl -w "net.ipv4.conf.${dev}.arp_ignore=0" >/dev/null 2>&1 || true
		sysctl -w "net.ipv4.conf.${dev}.arp_announce=0" >/dev/null 2>&1 || true
	done
}

teardown_trans_bridge() {
	local isp cpe
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	nft delete table netdev gfc_trans 2>/dev/null || true
	# Gateway/bypass start always calls this. Leftover transparent-ports.json
	# (e.g. isp_port=eth0) must not nomaster the live WAN when br-trans is gone.
	if ! ip link show br-trans >/dev/null 2>&1 && ! ip link show gfc-ce >/dev/null 2>&1; then
		restore_gateway_sysctl
		restore_wan_uci_auto
		return 0
	fi
	if [ -n "$isp" ]; then
		ip link set "$isp" nomaster 2>/dev/null || true
		ip link set "$isp" promisc off 2>/dev/null || true
	fi
	if [ -n "$cpe" ]; then
		tc qdisc del dev "$cpe" ingress 2>/dev/null || true
		ip link set "$cpe" nomaster 2>/dev/null || true
		ip link set "$cpe" promisc off 2>/dev/null || true
	fi
	del_trans_dev br-trans
	del_trans_dev gfc-ce
	del_trans_dev gfc-ce-fwd
	del_trans_dev gfc-dns
	del_trans_dev "$PUNT_MACVLAN"
	del_trans_dev "$PUNT_IFB"
	restore_gateway_sysctl
	restore_wan_uci_auto
}

del_trans_dev() {
	local d="$1"
	[ -n "$d" ] || return 0
	ip link show "$d" >/dev/null 2>&1 || return 0
	ip link set "$d" down 2>/dev/null || true
	if command -v timeout >/dev/null 2>&1; then
		timeout 2 ip link del "$d" 2>/dev/null || true
	else
		ip link del "$d" 2>/dev/null || true
	fi
}

# dest-MAC rewrite in nft does not clear PACKET_OTHERHOST (set in eth_type_trans
# before netdev). ip_rcv then drops; br-trans rx_otherhost climbs. tc ingress
# runs before nft; skbedit ptype host so stolen DNS can enter inet on br-trans.
# veth fwd already produces HOST — do not install this qdisc on that path.
clear_trans_tc_ingress() {
	local cpe
	cpe="$(load_trans_cpe)"
	[ -n "$cpe" ] || return 0
	tc qdisc del dev "$cpe" ingress 2>/dev/null || true
}

apply_trans_tc_dns_ptype() {
	local cpe
	cpe="$(load_trans_cpe)"
	[ -n "$cpe" ] || return 1
	ip link show "$cpe" >/dev/null 2>&1 || return 1
	modprobe act_skbedit 2>/dev/null || true
	modprobe cls_u32 2>/dev/null || true
	modprobe sch_ingress 2>/dev/null || true
	tc qdisc del dev "$cpe" ingress 2>/dev/null || true
	if ! tc qdisc add dev "$cpe" handle ffff: ingress 2>/dev/null; then
		echo "WARN: tc ingress on $cpe failed; DNS steal may drop OTHERHOST" >&2
		return 1
	fi
	if ! tc filter add dev "$cpe" parent ffff: protocol ip prio 1 u32 \
		match ip protocol 17 0xff match ip dport 53 0xffff \
		action skbedit ptype host 2>/dev/null; then
		echo "WARN: tc skbedit udp/53 on $cpe failed" >&2
		return 1
	fi
	tc filter add dev "$cpe" parent ffff: protocol ip prio 2 u32 \
		match ip protocol 6 0xff match ip dport 53 0xffff \
		action skbedit ptype host 2>/dev/null || true
	echo "transparent: tc $cpe ingress skbedit ptype host for :53"
	return 0
}

# gfc-dns stays dummy (address holder only). gfc-ce cannot: nft `fwd` is
# dev_queue_xmit, and dummy_xmit kfree's the skb (no RX / no inet prerouting).
ensure_dummy() {
	local name="$1"
	[ -n "$name" ] || return 1
	modprobe dummy 2>/dev/null || true
	if ip link show "$name" >/dev/null 2>&1; then
		ip link set "$name" up 2>/dev/null || true
		ip link set "$name" arp off 2>/dev/null || true
		return 0
	fi
	if ip link add "$name" type dummy 2>/dev/null; then
		echo "transparent: $name type dummy"
	elif ip link add "$name" type bridge 2>/dev/null; then
		echo "WARN: kmod-dummy missing; $name is an empty bridge" >&2
	else
		echo "ERROR: cannot create $name (need kmod-dummy)" >&2
		return 1
	fi
	ip link set "$name" up 2>/dev/null || return 1
	ip link set "$name" arp off 2>/dev/null || true
	return 0
}

# macvlan on br-trans when kmod-veth is missing. CPE steal is MAC-punt + accept
# (not nft fwd). macvlan_handle_frame sets pkt_type=HOST and skb->dev=gfc-rx.
# nft fwd to ifb does not set skb->redirected; ifb_xmit then kfree_skb.
# Name must fit IFNAMSIZ (gfc-macvlan-probe was 16 chars and failed).
ensure_ce_macvlan() {
	local name="$PUNT_MACVLAN" vip mac
	[ -n "$name" ] || return 1
	ip link show br-trans >/dev/null 2>&1 || return 1
	modprobe macvlan 2>/dev/null || true
	if ip link show "$name" >/dev/null 2>&1; then
		if ip -d link show "$name" 2>/dev/null | grep -qw macvlan; then
			:
		else
			echo "WARN: $name exists but is not macvlan; recreating" >&2
			del_trans_dev "$name"
		fi
	fi
	if ! ip link show "$name" >/dev/null 2>&1; then
		if ! ip link add name "$name" link br-trans type macvlan mode bridge 2>/dev/null; then
			echo "ERROR: ip link add macvlan $name on br-trans failed" >&2
			return 1
		fi
		echo "transparent: $name type macvlan on br-trans (CPE steal RX; no veth)"
	fi
	ip link set "$name" up 2>/dev/null || return 1
	ip link set "$name" arp off 2>/dev/null || true
	mac="$(hw_mac "$name")"
	if [ -n "$mac" ]; then
		bridge_fdb_replace "$mac" dev br-trans local || \
			bridge fdb add "$mac" dev br-trans local 2>/dev/null || true
	fi
	vip="$(load_dns_vip)"
	if is_ipv4 "$vip"; then
		ip addr replace "$vip/32" dev "$name" noprefixroute 2>/dev/null || true
	fi
	return 0
}

# inet DNAT/classify iifs for stolen frames (veth RX, macvlan RX, bridge, slaves).
load_trans_steal_iifs() {
	local iif seen=""
	for iif in gfc-ce "$PUNT_MACVLAN" br-trans "$PUNT_IFB" "$(load_trans_isp)" "$(load_trans_cpe)"; do
		[ -n "$iif" ] || continue
		ip link show "$iif" >/dev/null 2>&1 || continue
		case " $seen " in
			*" $iif "*) continue ;;
		esac
		seen="$seen $iif"
		echo "$iif"
	done
}

# refresh-trans does not rebuild inet gfc. Append steal iif rows when missing.
ensure_trans_steal_inet() {
	local iif cn=""
	nft list table inet gfc >/dev/null 2>&1 || return 0
	for iif in "$PUNT_MACVLAN" "$PUNT_IFB"; do
		[ -n "$iif" ] || continue
		ip link show "$iif" >/dev/null 2>&1 || continue
		if nft list chain inet gfc prerouting_mangle_ct 2>/dev/null | grep -q "iifname \"$iif\""; then
			continue
		fi
		cn=""
		if [ "$(load_routing_mode)" != "global" ]; then
			cn="add rule inet gfc prerouting_mangle_route iifname \"$iif\" ip daddr @TO_CN return"
		fi
		nft -f - <<EOF
add rule inet gfc prerouting_mangle_ct iifname "$iif" ct mark set $MARK accept
add rule inet gfc prerouting_mangle_route iifname "$iif" ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
add rule inet gfc prerouting_mangle_route iifname "$iif" ip daddr $LAN_CIDR_SET return
add rule inet gfc prerouting_mangle_route iifname "$iif" udp dport { 53, 67, 68, 123 } return
add rule inet gfc prerouting_mangle_route iifname "$iif" ip daddr @bypass_ip return
add rule inet gfc prerouting_mangle_route iifname "$iif" ip daddr @ext_const ct mark $MARK meta mark set ct mark return
$cn
add rule inet gfc prerouting_mangle_route iifname "$iif" ct mark $MARK meta mark set ct mark
EOF
	done
}

# Load veth.ko even if modules.dep is stale (common after OEM incremental).
load_veth_ko() {
	local kver ko
	if lsmod 2>/dev/null | grep -q '^veth'; then
		return 0
	fi
	modprobe veth 2>/dev/null || true
	if lsmod 2>/dev/null | grep -q '^veth'; then
		return 0
	fi
	kver="$(uname -r 2>/dev/null || true)"
	[ -n "$kver" ] || return 1
	ko="$(find "/lib/modules/$kver" -name 'veth.ko*' 2>/dev/null | head -1 || true)"
	if [ -n "$ko" ]; then
		insmod "$ko" 2>/dev/null || true
	fi
	lsmod 2>/dev/null | grep -q '^veth'
}

try_veth_add() {
	local a="$1" b="$2" err
	err="$(ip link add name "$a" type veth peer name "$b" 2>&1)" && return 0
	err="$(ip link add "$a" type veth peer name "$b" 2>&1)" && return 0
	err="$(ip link add name "$a" type veth peer "$b" 2>&1)" && return 0
	echo "ERROR: ip link add veth $a/$b: $err" >&2
	return 1
}

# veth: nft fwd to gfc-ce-fwd appears as RX on gfc-ce (inet iifname gfc-ce).
# Do not delete gfc-ce until a veth create has succeeded — a failed add used to
# leave no bind address and skip the whole steal table.
ensure_ce_veth() {
	if [ -f /tmp/gfc-veth-missing ]; then
		return 1
	fi
	if ip link show gfc-ce >/dev/null 2>&1 && ip link show gfc-ce-fwd >/dev/null 2>&1; then
		if ip -d link show gfc-ce 2>/dev/null | grep -qw veth; then
			ip link set gfc-ce up 2>/dev/null || true
			ip link set gfc-ce-fwd up 2>/dev/null || true
			ip link set gfc-ce arp off 2>/dev/null || true
			ip link set gfc-ce-fwd arp off 2>/dev/null || true
			return 0
		fi
	fi
	if ! load_veth_ko; then
		touch /tmp/gfc-veth-missing 2>/dev/null || true
		echo "ERROR: veth.ko not loaded (need kmod-veth in image)" >&2
		return 1
	fi
	# Probe names must be ≤15 bytes (IFNAMSIZ including NUL).
	# gfc-ce-fwd-probe is 16 and iproute2 rejects it, which used to
	# sticky-fail this boot even though gfc-ce / gfc-ce-fwd are valid.
	del_trans_dev gfc-vp0
	del_trans_dev gfc-vp1
	del_trans_dev gfc-ce-probe
	del_trans_dev gfc-ce-fwd-probe
	if ! try_veth_add gfc-vp0 gfc-vp1; then
		touch /tmp/gfc-veth-missing 2>/dev/null || true
		return 1
	fi
	del_trans_dev gfc-vp0
	del_trans_dev gfc-vp1
	del_trans_dev gfc-ce
	del_trans_dev gfc-ce-fwd
	if ! try_veth_add gfc-ce gfc-ce-fwd; then
		return 1
	fi
	ip link set gfc-ce up 2>/dev/null || return 1
	ip link set gfc-ce-fwd up 2>/dev/null || return 1
	ip link set gfc-ce arp off 2>/dev/null || true
	ip link set gfc-ce-fwd arp off 2>/dev/null || true
	echo "transparent: gfc-ce/gfc-ce-fwd type veth"
	return 0
}

# Slaves cannot carry L3 routes. Hitch default / CE on-link use br-trans.
trans_l3_dev() {
	if ip link show br-trans >/dev/null 2>&1; then
		echo "br-trans"
		return 0
	fi
	load_trans_isp
}

# ADR-0009 D6: UDP flows inside the tunnel must not be reaped by the default
# 120s conntrack timeout - voice and game sessions would reconnect every two
# minutes. Values are explicit and overridable, never left to kernel defaults.
apply_udp_tuning() {
	[ -w /proc/sys/net/netfilter/nf_conntrack_udp_timeout ] || return 0
	sysctl -w "net.netfilter.nf_conntrack_udp_timeout=$UDP_CONNTRACK_TIMEOUT" >/dev/null 2>&1 || true
	sysctl -w "net.netfilter.nf_conntrack_udp_timeout_stream=$UDP_CONNTRACK_STREAM_TIMEOUT" >/dev/null 2>&1 || true
}

apply_trans_sysctl() {
	local isp cpe
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true
	sysctl -w net.ipv4.ip_nonlocal_bind=1 >/dev/null 2>&1 || true
	sysctl -w net.ipv4.conf.all.rp_filter=2 >/dev/null 2>&1 || true
	sysctl -w net.bridge.bridge-nf-call-iptables=0 >/dev/null 2>&1 || true
	sysctl -w net.bridge.bridge-nf-call-ip6tables=0 >/dev/null 2>&1 || true
	sysctl -w net.bridge.bridge-nf-call-arptables=0 >/dev/null 2>&1 || true
	for dev in "$isp" "$cpe" br-trans gfc-ce gfc-ce-fwd gfc-dns "$PUNT_MACVLAN" "$PUNT_IFB"; do
		[ -n "$dev" ] || continue
		sysctl -w "net.ipv4.conf.${dev}.rp_filter=2" >/dev/null 2>&1 || true
		sysctl -w "net.ipv4.conf.${dev}.arp_ignore=2" >/dev/null 2>&1 || true
		sysctl -w "net.ipv4.conf.${dev}.arp_announce=2" >/dev/null 2>&1 || true
		sysctl -w "net.ipv4.conf.${dev}.accept_local=1" >/dev/null 2>&1 || true
	done
	apply_udp_tuning
}

apply_trans_bridge() {
	local isp cpe
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	if [ -z "$isp" ] || [ -z "$cpe" ] || [ "$isp" = "$cpe" ]; then
		echo "WARN: transparent ports missing; skip br-trans" >&2
		return 1
	fi
	if [ "$isp" = "$LAN_IFACE" ] || [ "$cpe" = "$LAN_IFACE" ]; then
		echo "WARN: isp/cpe must not be management LAN $LAN_IFACE" >&2
		return 1
	fi
	if [ -d "/sys/class/net/$LAN_IFACE/brif/$isp" ] || [ -d "/sys/class/net/$LAN_IFACE/brif/$cpe" ]; then
		echo "WARN: isp/cpe must not be a $LAN_IFACE bridge port" >&2
		return 1
	fi
	release_wan_from_netifd
	modprobe dummy 2>/dev/null || true
	modprobe veth 2>/dev/null || true
	modprobe macvlan 2>/dev/null || true
	if ensure_ce_veth; then
		del_trans_dev "$PUNT_IFB"
		del_trans_dev "$PUNT_MACVLAN"
	else
		echo "WARN: gfc-ce veth failed; dummy + MAC-punt on br-trans" >&2
		ensure_dummy gfc-ce || echo "WARN: gfc-ce missing; hitch bind IP cannot be mounted" >&2
		del_trans_dev "$PUNT_IFB"
	fi
	ensure_dummy gfc-dns || echo "WARN: gfc-dns missing; DNS VIP not mounted" >&2
	ip link show br-trans >/dev/null 2>&1 || ip link add name br-trans type bridge 2>/dev/null || true
	# Idempotency: if both ports are already enslaved to br-trans, skip the
	# nomaster→master cycle. Re-enslaving on every gfc-routing start flaps the
	# bridge ports (link down/up), disrupting L2 learning/forwarding and is a
	# main driver of the multi-minute reload storm during a mode switch.
	if [ -d "/sys/class/net/br-trans/brif/$isp" ] && [ -d "/sys/class/net/br-trans/brif/$cpe" ]; then
		echo "transparent bridge: $isp + $cpe already enslaved to br-trans; skip re-enslave (idempotent)"
	else
		ip link set "$isp" nomaster 2>/dev/null || true
		ip link set "$cpe" nomaster 2>/dev/null || true
		ip addr flush dev "$isp" 2>/dev/null || true
		ip addr flush dev "$cpe" 2>/dev/null || true
		ip link set "$isp" master br-trans 2>/dev/null || true
		ip link set "$cpe" master br-trans 2>/dev/null || true
	fi
	ip link set "$isp" up 2>/dev/null || true
	ip link set "$cpe" up 2>/dev/null || true
	ip link set "$isp" promisc on 2>/dev/null || true
	ip link set "$cpe" promisc on 2>/dev/null || true
	ip link set br-trans up 2>/dev/null || true
	ip link set br-trans promisc on 2>/dev/null || true
	ip addr flush dev br-trans 2>/dev/null || true
	del_trans_dev "$PUNT_MACVLAN"
	echo "transparent bridge: br-trans slaves $isp + $cpe (lan=$LAN_IFACE excluded)"
}

apply_trans_addrs() {
	local vip ce gw isp cpe cpe_mac pe_mac l3 def need_hitch hitch hitch_mode spare
	vip="$(load_dns_vip)"
	ce="$(load_trans_ce)"
	gw="$(load_trans_gw)"
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	cpe_mac="$(load_trans_cpe_mac)"
	pe_mac="$(load_trans_pe_mac)"
	hitch="$(load_hitch_ip)"
	hitch_mode="$(load_hitch_mode)"
	spare="$(load_spare_ip)"
	l3="$(trans_l3_dev)"
	ip addr replace 172.31.253.1/32 dev gfc-ce 2>/dev/null || true
	ip addr replace "$vip/32" dev gfc-dns 2>/dev/null || true
	# Plan B: spare is the box's own address (local, answer ARP). Mount it
	# before removing the old identity (make-before-break on switchback is
	# the reverse: CE first, then drop spare below).
	if [ "$hitch_mode" = "spare" ] && is_hitch_ce "$hitch"; then
		ip addr replace "$hitch/32" dev gfc-ce 2>/dev/null || true
		if ip link show br-trans >/dev/null 2>&1; then
			ip addr replace "$hitch/32" dev br-trans 2>/dev/null || true
		fi
		command -v arping >/dev/null 2>&1 && {
			[ -n "$(hw_mac br-trans)" ] && arping -c 1 -A -I br-trans "$hitch" >/dev/null 2>&1 || true
			[ -n "$isp" ] && arping -c 1 -A -I "$isp" "$hitch" >/dev/null 2>&1 || true
		}
	fi
	if is_hitch_ce "$ce"; then
		ip addr replace "$ce/32" dev gfc-ce noprefixroute 2>/dev/null || true
		# Not in table local: tun replies to the real CPE must not be swallowed.
		# Hitch returns (iif gfc-ce dest=$ce) need inet nat DNAT to 172.31.253.1.
		ip route del table local "$ce/32" 2>/dev/null || true
		# Switchback A: CE is up; drop spare only after CE is mounted.
		if [ "$hitch_mode" != "spare" ]; then
			if is_hitch_ce "$spare" && [ "$spare" != "$ce" ]; then
				ip addr del "$spare/32" dev gfc-ce 2>/dev/null || true
				ip addr del "$spare/32" dev br-trans 2>/dev/null || true
			fi
		fi
		# Do not route via the enslaved cpe port — L3 must use br-trans.
		# src must be DNS VIP so unbound replies match DNAT reverse
		# (dest VIP). Otherwise kernel picks br-lan and postrouting
		# trampoline SNATs src to CE (original daddr of the new flow).
		if [ -n "$l3" ]; then
			if is_ipv4 "$vip"; then
				ip addr replace "$vip/32" dev "$l3" noprefixroute 2>/dev/null || true
				ip route replace "$ce/32" dev "$l3" src "$vip" 2>/dev/null || \
					ip route replace "$ce/32" dev "$l3" 2>/dev/null || true
			else
				ip route replace "$ce/32" dev "$l3" 2>/dev/null || true
			fi
			if [ -n "$cpe_mac" ]; then
				ip neigh replace "$ce" lladdr "$cpe_mac" nud permanent dev "$l3" 2>/dev/null || true
			fi
		fi
		if [ -n "$cpe" ] && [ -n "$cpe_mac" ]; then
			bridge_fdb_replace "$cpe_mac" dev "$cpe" master static || true
		fi
		if [ -n "$l3" ]; then
			while read -r hip hmac; do
				[ -n "$hip" ] || continue
				is_hitch_ce "$hip" || continue
				[ "$hip" = "$ce" ] && continue
				[ "$hip" = "$gw" ] && continue
				ip route replace "$hip/32" dev "$l3" 2>/dev/null || true
				if [ -n "$hmac" ]; then
					ip neigh replace "$hip" lladdr "$hmac" nud permanent dev "$l3" 2>/dev/null || true
				fi
				if [ -n "$cpe" ] && [ -n "$hmac" ]; then
					bridge_fdb_replace "$hmac" dev "$cpe" master static || true
				fi
			done <<EOF
$(load_trans_host_lines)
EOF
		fi
	else
		# Drop stale APIPA/leftover CE so we do not hitch 169.254.
		ce=""
		ip -4 addr show dev gfc-ce 2>/dev/null | awk '/inet 169.254\./ { print $2 }' | while read -r a; do
			ip addr del "$a" dev gfc-ce 2>/dev/null || true
		done
		if [ "$hitch_mode" != "spare" ]; then
			if is_hitch_ce "$spare"; then
				ip addr del "$spare/32" dev gfc-ce 2>/dev/null || true
				ip addr del "$spare/32" dev br-trans 2>/dev/null || true
			fi
		fi
	fi
	# Drop leftover gfc-ce /32 (old CE after identity change). Keep hitch
	# bind, DNS VIP, current hitch, and learned CE (customer return).
	ip -4 addr show dev gfc-ce 2>/dev/null | awk '/inet / { print $2 }' | while read -r cidr; do
		ipaddr="${cidr%%/*}"
		[ "$ipaddr" = "172.31.253.1" ] && continue
		[ -n "$vip" ] && [ "$ipaddr" = "$vip" ] && continue
		[ -n "$hitch" ] && [ "$ipaddr" = "$hitch" ] && continue
		[ -n "$ce" ] && [ "$ipaddr" = "$ce" ] && continue
		ip addr del "$cidr" dev gfc-ce 2>/dev/null || true
	done
	# Plan A: drop spare leftover on br-trans. Never delete the DNS VIP —
	# CE /32 is src-VIP so unbound replies reverse-DNAT; wiping VIP makes
	# trampoline SNAT src=CE dst=CE and clients drop that as a martian.
	if [ "$hitch_mode" != "spare" ] && ip link show br-trans >/dev/null 2>&1; then
		ip -4 addr show dev br-trans 2>/dev/null | awk '/inet / { print $2 }' | while read -r cidr; do
			ipaddr="${cidr%%/*}"
			[ -n "$vip" ] && [ "$ipaddr" = "$vip" ] && continue
			ip addr del "$cidr" dev br-trans 2>/dev/null || true
		done
	fi
	# Drop leftover host routes on br-trans (APIPA, VPN server mistaken as GW).
	if [ -n "$l3" ]; then
		ip -4 route show dev "$l3" 2>/dev/null | awk '{print $1}' | while read -r dest; do
			[ -n "$dest" ] || continue
			if [ "$dest" = "default" ]; then
				continue
			fi
			if [ "$dest" = "$ce" ] || [ "$dest" = "$ce/32" ]; then
				continue
			fi
			if [ -n "$hitch" ] && { [ "$dest" = "$hitch" ] || [ "$dest" = "$hitch/32" ]; }; then
				continue
			fi
			if is_onlink_gw "$ce" "$gw"; then
				if [ "$dest" = "$gw" ] || [ "$dest" = "$gw/32" ]; then
					continue
				fi
			fi
			if trans_keep_onlink_host "$dest"; then
				continue
			fi
			ip route del "$dest" dev "$l3" 2>/dev/null || true
		done
	fi
	if is_onlink_gw "$ce" "$gw" && [ -n "$l3" ]; then
		if [ -n "$pe_mac" ]; then
			ip neigh replace "$gw" lladdr "$pe_mac" nud permanent dev "$l3" 2>/dev/null || true
			if [ -n "$isp" ]; then
				bridge_fdb_replace "$pe_mac" dev "$isp" master static || true
			fi
		fi
		# Learned hosts only — GW is not on a connected prefix. `onlink` is mandatory.
		ip route replace "$gw/32" dev "$l3" 2>/dev/null || true
		# Hitch default when main has none, leftover APIPA, or an existing br-trans
		# default. Never replace another iface's default (management WAN).
		# Do not use `src $ce`: CE /32 is removed from local table so the box
		# does not ARP as CE; hitch SNAT supplies the CE source.
		def="$(ip -4 route show default 2>/dev/null | head -1 || true)"
		need_hitch=0
		if [ -z "$def" ]; then
			need_hitch=1
		fi
		if echo "$def" | grep -q '169\.254\.'; then
			need_hitch=1
		fi
		if echo "$def" | grep -q " dev $l3"; then
			need_hitch=1
		fi
		if [ "$need_hitch" -eq 1 ]; then
			if echo "$def" | grep -q '169\.254\.'; then
				ip route del default 2>/dev/null || true
			fi
			ip route replace default via "$gw" dev "$l3" onlink src 172.31.253.1 2>/dev/null || \
				ip route replace default via "$gw" dev "$l3" onlink 2>/dev/null || \
				ip route replace default via "$gw" dev "$l3" 2>/dev/null || true
		else
			# A usable non-bridge default is present (management WAN, e.g.
			# eth2). Drop any stale hitch default on br-trans so egress
			# returns to the management WAN. Never delete the other iface's
			# own default — only the br-trans one we may have installed.
			ip -4 route del default dev "$l3" 2>/dev/null || true
		fi
	fi
}

apply_trans_netdev() {
	local isp cpe vip hijack tun_up exclude no_steal ce gw hitch_ip hitch_src_mac
	local isp_mac cpe_hw learned_cpe_mac pe_mac
	local dns_vip_rules dns_steal tcp_steal mac_isp mac_cpe mac_trans hitch_upd hitch_local exclude_set
	local tmp err punt_fwd punt_mac punt_end punt_mode hitch_end trans_mac
	isp="$(load_trans_isp)"
	cpe="$(load_trans_cpe)"
	vip="$(load_dns_vip)"
	hijack="$(load_dns_hijack)"
	exclude="$(load_dns_exclude_elements)"
	isp_mac="$(hw_mac "$isp")"
	cpe_hw="$(hw_mac "$cpe")"
	learned_cpe_mac="$(load_trans_cpe_mac)"
	hitch_src_mac="$(load_hitch_src_mac)"
	[ -n "$hitch_src_mac" ] || hitch_src_mac="$learned_cpe_mac"
	pe_mac="$(load_trans_pe_mac)"
	[ -n "$isp" ] && [ -n "$cpe" ] || return 1
	modprobe nft_fwd_netdev 2>/dev/null || true
	modprobe nft-fwd-netdev 2>/dev/null || true
	punt_mode=""
	punt_end=""
	punt_fwd=""
	punt_mac=""
	hitch_end=""
	if ip link show gfc-ce >/dev/null 2>&1 && ip link show gfc-ce-fwd >/dev/null 2>&1 && ip -d link show gfc-ce 2>/dev/null | grep -qw veth; then
		punt_mode="veth"
		punt_fwd="gfc-ce-fwd"
		punt_mac="$(hw_mac gfc-ce)"
		punt_end="ether daddr set $punt_mac fwd to \"$punt_fwd\""
		hitch_end="$punt_end"
	elif [ -n "$(hw_mac br-trans)" ]; then
		# No veth: MAC-punt to the bridge's own MAC (already local in FDB).
		# nft fwd to ifb drops (no skb->redirected). macvlan dest is not local.
		punt_mode="mac"
		punt_fwd="br-trans"
		punt_mac="$(hw_mac br-trans)"
		punt_end="ether daddr set $punt_mac accept"
		hitch_end="$punt_end"
		ip link set br-trans promisc on 2>/dev/null || true
		echo "transparent: steal MAC-punt $punt_mac on br-trans (no veth; iif br-trans)" >&2
	else
		punt_mode="mac"
		ensure_dummy gfc-ce || true
		if ! ip link show br-trans >/dev/null 2>&1; then
			echo "WARN: br-trans missing; skip netdev gfc_trans (L2 fail-open)" >&2
			return 1
		fi
		punt_fwd="br-trans"
		punt_mac="$(hw_mac br-trans)"
		punt_end="ether daddr set $punt_mac accept"
		hitch_end="$punt_end"
		echo "transparent: punt last-resort ether daddr set $punt_mac accept (no veth/macvlan; OTHERHOST drops DNS)" >&2
	fi
	[ -n "$hitch_end" ] || hitch_end="$punt_end"
	if [ -z "$punt_mac" ] || [ -z "$punt_end" ]; then
		echo "WARN: punt dest MAC empty (mode=$punt_mode); skip netdev gfc_trans (L2 fail-open)" >&2
		return 1
	fi
	nft delete table netdev gfc_trans 2>/dev/null || true
	tun_up=0
	ip link show "$TUN_IFACE" >/dev/null 2>&1 && tun_up=1
	no_steal="10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16"
	ce="$(load_trans_ce)"
	gw="$(load_trans_gw)"
	hitch_ip="$(load_hitch_ip)"
	[ -n "$hitch_ip" ] || hitch_ip="$ce"
	if is_hitch_ce "$ce" && no_steal_needs_host "$ce"; then
		no_steal="$no_steal, $ce"
	fi
	if is_hitch_ce "$hitch_ip" && [ "$hitch_ip" != "$ce" ] && no_steal_needs_host "$hitch_ip"; then
		no_steal="$no_steal, $hitch_ip"
	fi
	if is_onlink_gw "$ce" "$gw" && no_steal_needs_host "$gw"; then
		no_steal="$no_steal, $gw"
	fi
	while read -r hip hmac; do
		[ -n "$hip" ] || continue
		if no_steal_needs_host "$hip"; then
			no_steal="$no_steal, $hip"
		fi
	done <<EOF
$(load_trans_host_lines)
EOF
	dns_vip_rules="
    udp dport 53 ip daddr $vip $punt_end
    tcp dport 53 ip daddr $vip $punt_end"
	dns_steal=""
	if [ "$hijack" = "on" ] && [ "$tun_up" -eq 1 ]; then
		if [ -n "$exclude" ]; then
			dns_steal="
    udp dport 53 ip daddr @dns_exclude accept
    tcp dport 53 ip daddr @dns_exclude accept"
		fi
		dns_steal="$dns_steal
    udp dport 53 $punt_end
    tcp dport 53 $punt_end"
	fi
		# ADR-0009 D4: UDP VPN protocols (L2TP/IPsec NAT-T, WireGuard) must stay
		# direct even when the tunnel could carry them - nesting UDP tunnels in a
		# TCP tunnel collapses MTU and stacks retransmissions.
		tcp_steal=""
		if [ "$tun_up" -eq 1 ]; then
			tcp_steal="
    ip daddr @no_steal_dst accept"
			# ADR-0009 D2: QUIC is a second transport for the same websites. When
			# the tunnel cannot carry UDP the flow would leak to the WAN, so drop
			# it and let the browser fall back to TCP within one handshake.
			if block_quic_enabled; then
				tcp_steal="$tcp_steal
    udp dport 443 counter drop"
			fi
			# ADR-0009 D1: punt UDP only into a tunnel that can carry it.
			if udp_tunnel_capable; then
				tcp_steal="$tcp_steal
    meta l4proto { tcp, udp } $punt_end"
			else
				tcp_steal="$tcp_steal
    meta l4proto tcp $punt_end"
			fi
		fi
	hitch_src_macs=""
	for _cand in "$isp_mac" "$(hw_mac br-trans)" "$(hw_mac gfc-ce)"; do
		[ -n "$_cand" ] || continue
		_dup=0
		for _have in $hitch_src_macs; do
			if [ "$_have" = "$_cand" ]; then
				_dup=1
				break
			fi
		done
		[ "$_dup" = 1 ] || hitch_src_macs="$hitch_src_macs $_cand"
	done
	box_mac_nft=""
	for m in $hitch_src_macs; do
		if [ -z "$box_mac_nft" ]; then
			box_mac_nft="$m"
		else
			box_mac_nft="$box_mac_nft, $m"
		fi
	done
	mac_isp=""
	mac_trans=""
	# Match box hardware MACs only. saddr != hitch rewrites every other
	# host on the cpe switch (DHCP/ARP) into the hitch identity.
	if [ -n "$hitch_src_mac" ] && [ -n "$pe_mac" ] && [ -n "$box_mac_nft" ]; then
		mac_isp="
    ether saddr { $box_mac_nft } ether saddr set $hitch_src_mac ether daddr set $pe_mac"
	fi
	mac_cpe=""
	if [ -n "$cpe_hw" ] && [ -n "$pe_mac" ]; then
		mac_cpe="
    ether saddr $cpe_hw ether saddr set $pe_mac"
	fi
	exclude_set=""
	if [ -n "$exclude" ]; then
		exclude_set="
    elements = { $exclude }"
	fi
	tmp="$(mktemp)"
	err="$(mktemp)"
	# `{ tcp . ip daddr ...}` is a syntax error on this SKU: nft parses `tcp` as
	# a header expression (sport/dport), not inet_proto. First concat field must
	# be `meta l4proto`. fwd target is gfc-ce-fwd (veth TX); dest MAC must be
	# gfc-ce or ip_rcv drops PACKET_OTHERHOST. Keep dest=CE so inet DNAT on
	# iif gfc-ce updates L4 checksums. ip daddr set is a last-resort dialect.
	hitch_bind="172.31.253.1"
	hitch_in_l4="
    meta l4proto tcp meta l4proto . ip saddr . tcp sport . ip daddr . tcp dport @hitch_reply $hitch_end
    meta l4proto udp meta l4proto . ip saddr . udp sport . ip daddr . udp dport @hitch_reply $hitch_end"
	hitch_in_l4_set="
    meta l4proto tcp meta l4proto . ip saddr . tcp sport . ip daddr . tcp dport @hitch_reply ip daddr set $hitch_bind $hitch_end
    meta l4proto udp meta l4proto . ip saddr . udp sport . ip daddr . udp dport @hitch_reply ip daddr set $hitch_bind $hitch_end"
	hitch_in_th="
    meta l4proto { tcp, udp } meta l4proto . ip saddr . th sport . ip daddr . th dport @hitch_reply $hitch_end"
	hitch_in_th_set="
    meta l4proto { tcp, udp } meta l4proto . ip saddr . th sport . ip daddr . th dport @hitch_reply ip daddr set $hitch_bind $hitch_end"
	hitch_upd_l4=""
	hitch_upd_th=""
	hitch_local_l4=""
	hitch_local_th=""
	mac_trans=""
	if is_hitch_ce "$hitch_ip" && [ -n "$hitch_src_mac" ] && [ -n "$pe_mac" ]; then
		# Internet hitch: not dest=hitch_ip. DNS/trampoline replies dest=CE must go CPE, not PE.
		not_hitch="ip daddr != $hitch_ip"
		if is_hitch_ce "$ce" && [ "$ce" != "$hitch_ip" ]; then
			not_hitch="$not_hitch ip daddr != $ce"
		fi
		hitch_local_l4="
    $not_hitch ip protocol tcp update @hitch_reply { meta l4proto . ip daddr . tcp dport . ip saddr . tcp sport timeout 2m }
    $not_hitch ip protocol udp update @hitch_reply { meta l4proto . ip daddr . udp dport . ip saddr . udp sport timeout 2m }"
		hitch_local_th="
    $not_hitch meta l4proto { tcp, udp } update @hitch_reply { meta l4proto . ip daddr . th dport . ip saddr . th sport timeout 2m }"
		mac_trans="
    ip daddr != $hitch_ip ether saddr set $hitch_src_mac ether daddr set $pe_mac"
		if is_hitch_ce "$ce" && [ -n "$learned_cpe_mac" ]; then
			mac_trans="$mac_trans
    ip daddr $ce ether saddr set $pe_mac ether daddr set $learned_cpe_mac"
		fi
	else
		hitch_local_l4="
    ip protocol tcp update @hitch_reply { meta l4proto . ip daddr . tcp dport . ip saddr . tcp sport timeout 2m }
    ip protocol udp update @hitch_reply { meta l4proto . ip daddr . udp dport . ip saddr . udp sport timeout 2m }"
		hitch_local_th="
    meta l4proto { tcp, udp } update @hitch_reply { meta l4proto . ip daddr . th dport . ip saddr . th sport timeout 2m }"
		if [ -n "$hitch_src_mac" ] && [ -n "$pe_mac" ]; then
			mac_trans="
    ether saddr set $hitch_src_mac ether daddr set $pe_mac"
		fi
	fi
	if [ -n "$box_mac_nft" ]; then
		hitch_upd_l4="
    ether saddr { $box_mac_nft } ip protocol tcp update @hitch_reply { meta l4proto . ip daddr . tcp dport . ip saddr . tcp sport timeout 2m }
    ether saddr { $box_mac_nft } ip protocol udp update @hitch_reply { meta l4proto . ip daddr . udp dport . ip saddr . udp sport timeout 2m }"
		hitch_upd_th="
    ether saddr { $box_mac_nft } meta l4proto { tcp, udp } update @hitch_reply { meta l4proto . ip daddr . th dport . ip saddr . th sport timeout 2m }"
	fi
	loaded=0
	last_err=""
	hitch_used=""
	host_map_used=0
	for hostmap in 1 0; do
		if [ "$hostmap" = 1 ]; then
			host_map_decl="
  map host_mac {
    type ipv4_addr : ether_addr
    timeout 2m
    size 65536
    flags dynamic,timeout
  }"
			host_learn="
    update @host_mac { ip saddr timeout 2m : ether saddr }"
			if [ -n "$pe_mac" ]; then
				host_ret="
    ip daddr @host_mac ether saddr set $pe_mac ether daddr set ip daddr map @host_mac accept"
			else
				host_ret=""
			fi
		else
			host_map_decl=""
			host_learn=""
			host_ret=""
		fi
		for dialect in th l4 th_set l4_set; do
			case "$dialect" in
				th) hitch_in="$hitch_in_th"; hitch_upd="$hitch_upd_th"; hitch_local="$hitch_local_th" ;;
				l4) hitch_in="$hitch_in_l4"; hitch_upd="$hitch_upd_l4"; hitch_local="$hitch_local_l4" ;;
				th_set) hitch_in="$hitch_in_th_set"; hitch_upd="$hitch_upd_th"; hitch_local="$hitch_local_th" ;;
				*) hitch_in="$hitch_in_l4_set"; hitch_upd="$hitch_upd_l4"; hitch_local="$hitch_local_l4" ;;
			esac
			cat > "$tmp" <<EOF
table netdev gfc_trans {
  set hitch_reply {
    type inet_proto . ipv4_addr . inet_service . ipv4_addr . inet_service
    timeout 2m
    size 65536
    flags dynamic,timeout
  }
$host_map_decl
  set no_steal_dst {
    type ipv4_addr
    flags interval
    elements = { $no_steal }
  }
  set dns_exclude {
    type ipv4_addr
    flags interval$exclude_set
  }
  chain in_isp {
    type filter hook ingress device "$isp" priority -500; policy accept;
$hitch_in
  }
  chain in_cpe {
    type filter hook ingress device "$cpe" priority -500; policy accept;
    ether type 8021q accept
    ether type ip6 accept
    ether type 0x8863 accept
    ether type 0x8864 accept
    ether type != ip accept
    ip protocol { 4, 47, 50, 51, 115 } accept
    udp dport { $UDP_DIRECT_PORTS } accept
$host_learn
$dns_vip_rules
$dns_steal
$tcp_steal
  }
  chain eg_isp {
    type filter hook egress device "$isp" priority 0; policy accept;
$hitch_upd
$mac_isp
  }
  chain eg_trans {
    type filter hook egress device "br-trans" priority 0; policy accept;
$host_ret
$hitch_local
$mac_trans
  }
  chain eg_cpe {
    type filter hook egress device "$cpe" priority 0; policy accept;
$mac_cpe
  }
}
EOF
			nft delete table netdev gfc_trans 2>/dev/null || true
			if nft -f "$tmp" 2>"$err"; then
				loaded=1
				hitch_used="$dialect"
				host_map_used="$hostmap"
				break 2
			fi
			last_err="$(tr '\n' ' ' <"$err")"
		done
	done
	rm -f "$tmp" "$err"
	if [ "$loaded" -ne 1 ]; then
		echo "WARN: nft netdev gfc_trans failed: $last_err" >&2
		return 1
	fi
	if ! nft list table netdev gfc_trans >/dev/null 2>&1; then
		echo "WARN: netdev gfc_trans missing after load" >&2
		return 1
	fi
	fill_netdev_no_steal
	if [ "$host_map_used" = 1 ]; then
		fill_netdev_host_mac
	elif [ -n "$(load_trans_host_lines)" ]; then
		# Silent fallback means replies to every non-primary host leave via PE.
		echo "WARN: netdev host_mac unsupported ($last_err); cable hosts other than CE lose return path" >&2
	fi
	if [ "$punt_mode" = "veth" ]; then
		clear_trans_tc_ingress
	else
		apply_trans_tc_dns_ptype || echo "WARN: tc DNS ptype host failed (OTHERHOST drops steal)" >&2
	fi
	echo "transparent netdev gfc_trans: isp=$isp cpe=$cpe hijack=$hijack tun=$tun_up vip=$vip hitch=$hitch_used host_mac=$host_map_used punt=$punt_mode fwd=$punt_fwd eg_trans=1"
}

fill_netdev_no_steal() {
	local tmp ip line
	tmp="$(mktemp)" || return 0
	# 先落静态 CN 大集合：聚合列表自身无重叠，且与建表时的 RFC1918 初始
	# 元素不相交。按 200 条/批生成，但必须逐批独立提交——所有批次放进同一个
	# `nft -f` 事务时，任一条命令冲突（例如 bypass 单 IP 43.240.129.162 与
	# CN 区间 43.240.128.0/21 重叠）会令整个事务回滚，导致国内网段全部缺失、
	# 国内 TCP 在 in_cpe 被误 punt 进错误出口（2.3.3-r1 透明桥故障根因）。
	if [ "$(load_routing_mode)" != "global" ] && [ -f "$CN_LIST" ]; then
		awk '/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+/ { print $1 }' "$CN_LIST" \
			| awk 'BEGIN{n=0; started=0}
			NF && $1 !~ /^$/ {
				if (!started) { printf "add element netdev gfc_trans no_steal_dst { "; started=1; }
				if (n > 0) printf ", ";
				printf "%s", $1;
				n++;
				if (n == 200) { print " }"; n=0; started=0; }
			}
			END{ if (started) print " }"; }' > "$tmp"
		if [ -s "$tmp" ]; then
			while IFS= read -r line; do
				printf '%s\n' "$line" | nft -f - 2>/dev/null || true
			done < "$tmp"
		fi
		: > "$tmp"
	fi
	# bypass 端点是单 IP，可能落在 CN 聚合区间内（interval 集合禁止重叠）。
	# 必须在 CN 之后逐条添加：已被 CN 区间覆盖时内核返回 overlap，忽略即可，
	# 集合查找语义已由覆盖区间满足；未被覆盖的（如境外 VLESS 入口）正常加入。
	nft list set inet gfc bypass_ip 2>/dev/null | awk '
		BEGIN{ins=0}
		/elements/ {ins=1}
		ins {
			while (match($0, /([0-9]+\.){3}[0-9]+(\/[0-9]+)?/)) {
				print substr($0, RSTART, RLENGTH)
				$0 = substr($0, RSTART+RLENGTH)
			}
		}
	' | while IFS= read -r ip; do
		[ -n "$ip" ] || continue
		nft add element netdev gfc_trans no_steal_dst "{ $ip }" 2>/dev/null || true
	done
	rm -f "$tmp"
}

fill_netdev_host_mac() {
	nft list map netdev gfc_trans host_mac >/dev/null 2>&1 || return 0
	while read -r ip mac; do
		is_ipv4 "$ip" || continue
		[ -n "$mac" ] || continue
		nft add element netdev gfc_trans host_mac { "$ip" timeout 2m : "$mac" } 2>/dev/null || true
	done <<EOF
$(load_trans_host_lines)
EOF
}

refresh_trans() {
	[ "$(load_proxy_mode)" = "transparent" ] || return 0
	if ensure_ce_veth; then
		del_trans_dev "$PUNT_IFB"
		del_trans_dev "$PUNT_MACVLAN"
	else
		echo "WARN: gfc-ce veth failed; dummy + MAC-punt on br-trans" >&2
		ensure_dummy gfc-ce || echo "WARN: gfc-ce missing" >&2
		del_trans_dev "$PUNT_IFB"
		del_trans_dev "$PUNT_MACVLAN"
		ip link set br-trans promisc on 2>/dev/null || true
	fi
	ensure_dummy gfc-dns || echo "WARN: gfc-dns missing" >&2
	apply_trans_sysctl
	apply_trans_addrs
	# Learning often completes after start_rules; hitch SNAT must follow CE.
	apply_wan_nat || echo "WARN: hitch NAT refresh failed" >&2
	apply_dns_hijack || echo "WARN: DNS hijack refresh failed" >&2
	ensure_trans_steal_inet || true
	apply_trans_netdev || echo "WARN: netdev gfc_trans refresh failed (L2 fail-open)" >&2
	write_bypass_unbound_acl
	if ip link show "$TUN_IFACE" >/dev/null 2>&1; then
		# start_rules may have exited on flock/TUN wait before this route existed.
		ip -4 route replace default dev "$(active_egress_iface)" table "$TABLE" || \
			echo "WARN: policy table $TABLE default via $(active_egress_iface) failed" >&2
		apply_bypass_policy_host_routes
		apply_bypass_fib_rules
	fi
}

apply_bypass_sysctl() {
	sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true
	sysctl -w net.ipv4.conf.all.rp_filter=2 >/dev/null 2>&1 || true
	if [ -n "$WAN_IFACE" ]; then
		sysctl -w "net.ipv4.conf.${WAN_IFACE}.rp_filter=2" >/dev/null 2>&1 || true
	fi
}

# Unbound ACL for @customer_hosts (may be public). Must exist: main conf includes this file.
write_bypass_unbound_acl() {
	local dest="/etc/unbound/conf.d/gfc-bypass-acl.conf"
	local tmp token net need_restart=0
	mkdir -p /etc/unbound/conf.d
	tmp="${dest}.tmp.$$"
	{
		echo "# Generated by gfc-routing.sh — do not edit"
		echo "# Extra ACL: bypass customer_hosts or transparent public cable hosts. Never 0.0.0.0/0."
		if [ "$(load_proxy_mode)" = "bypass" ]; then
			for token in $(load_customer_host_elements | tr ',' ' '); do
				token="$(echo "$token" | tr -d '[:space:]')"
				[ -n "$token" ] || continue
				[ "$token" = "0.0.0.0/0" ] && continue
				case "$token" in
					*/*) net="$token" ;;
					*) net="$token/32" ;;
				esac
				echo "    access-control: $net allow"
			done
		fi
		if [ "$(load_proxy_mode)" = "transparent" ]; then
			ce="$(load_trans_ce)"
			if is_hitch_ce "$ce" && ! is_rfc1918 "$ce"; then
				echo "    access-control: $ce/32 allow"
			fi
			while read -r hip hmac; do
				is_hitch_ce "$hip" || continue
				is_rfc1918 "$hip" && continue
				[ "$hip" = "$ce" ] && continue
				echo "    access-control: $hip/32 allow"
			done <<EOF
$(load_trans_host_lines)
EOF
		fi
	} > "$tmp"
	need_restart=0
	if [ -f "$dest" ] && cmp -s "$tmp" "$dest"; then
		rm -f "$tmp"
	else
		mv "$tmp" "$dest"
		chmod 644 "$dest" 2>/dev/null || true
		need_restart=1
	fi
	if [ -f /etc/unbound/unbound.conf ] && ! grep -q 'gfc-bypass-acl.conf' /etc/unbound/unbound.conf; then
		ensure_unbound_bypass_include
		need_restart=1
	fi
	if [ "$need_restart" -eq 1 ]; then
		if command -v unbound-control >/dev/null 2>&1 && unbound-control reload >/dev/null 2>&1; then
			echo "unbound ACL reloaded ($dest)"
		elif [ -x /etc/init.d/gfc-unbound ]; then
			/etc/init.d/gfc-unbound restart >/dev/null 2>&1 || true
			echo "unbound bypass ACL updated ($dest)"
		fi
	fi
}

# OTA may still have unbound.conf without the include; insert after last access-control.
ensure_unbound_bypass_include() {
	local conf="/etc/unbound/unbound.conf"
	local tmp
	[ -f "$conf" ] || return 0
	grep -q 'gfc-bypass-acl.conf' "$conf" && return 0
	tmp="${conf}.tmp.$$"
	awk '
		{ lines[NR] = $0 }
		$0 ~ /access-control:/ { last = NR }
		END {
			if (last == 0) {
				for (i = 1; i <= NR; i++) print lines[i]
				exit
			}
			for (i = 1; i <= NR; i++) {
				print lines[i]
				if (i == last)
					print "    include: \"/etc/unbound/conf.d/gfc-bypass-acl.conf\""
			}
		}
	' "$conf" > "$tmp" && mv "$tmp" "$conf"
}

apply_policy_table_architecture() {
	local ext_const routing_mode proxy_mode hosts ce isp
	local cn_preroute_rule cn_output_rule cn_wan_rule output_customer_rule
	local ct_head ct_wan route_head route_wan forward_customer customer_set
	ext_const="$(fmt_ext_const_elements)"
	routing_mode="$(load_routing_mode)"
	proxy_mode="$(load_proxy_mode)"
	hosts="$(load_customer_host_elements)"
	cn_preroute_rule=""
	cn_output_rule=""
	cn_wan_rule=""
	output_customer_rule=""
	ct_head=""
	ct_wan=""
	route_head=""
	route_wan=""
	forward_customer=""
	customer_set=""
	# ADR-0009 D4: UDP VPN protocols stay direct in every mode.
	udp_direct_rule="    udp dport { $UDP_DIRECT_PORTS } return"
	quic_reject=""
	if block_quic_enabled; then
		# ADR-0009 D2: without UDP-capable transport a marked QUIC flow can only
		# fail inside the tunnel, so reject it here to make the TCP fallback
		# immediate. CN destinations already returned further above.
		quic_reject="    ip daddr != @cn_ip udp dport 443 counter reject"
	fi
	udp_bypass_rule=""
	if ! udp_tunnel_capable; then
		# ADR-0009 D1: VLESS cannot carry UDP, so every remaining UDP flow must
		# go direct instead of being marked into the tunnel and dying there.
		udp_bypass_rule="    meta l4proto udp return"
	fi
	# kernel-split (default) uses prerouting_mangle_route instead of
	# classify_non_tcp, so the same three decisions must be emitted there too.
	# @TO_CN only exists when routing is not global.
	ks_cn_cond=""
	[ "$routing_mode" != "global" ] && ks_cn_cond="ip daddr != @TO_CN "
	udp_direct_ks="    iifname $LAN_SET udp dport { $UDP_DIRECT_PORTS } return"
	quic_reject_ks=""
	if block_quic_enabled; then
		quic_reject_ks="    iifname $LAN_SET ${ks_cn_cond}udp dport 443 counter reject"
	fi
	udp_bypass_ks=""
	if ! udp_tunnel_capable; then
		udp_bypass_ks="    iifname $LAN_SET meta l4proto udp return"
	fi
	if [ "$routing_mode" != "global" ]; then
		cn_preroute_rule="    iifname $LAN_SET ip daddr @TO_CN return"
		cn_output_rule="    ip daddr @TO_CN meta mark set 0x00000000 ct mark set 0x00000000 return"
	fi
	if [ "$proxy_mode" = "bypass" ]; then
		if [ -n "$hosts" ]; then
			customer_set="
  set customer_hosts {
    type ipv4_addr
    flags interval
    elements = { $hosts }
  }"
		else
			customer_set="
  set customer_hosts {
    type ipv4_addr
    flags interval
  }"
		fi
		ct_head="    iifname \"$TUN_IFACE\" return
    fib daddr type { local, broadcast, multicast } return"
		route_head="    iifname \"$TUN_IFACE\" return
    fib daddr type { local, broadcast, multicast } return"
		ct_wan="    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ct state { established, related } return
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ct mark set $MARK accept"
		if [ "$routing_mode" != "global" ]; then
			cn_wan_rule="    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ip daddr @TO_CN return"
		fi
		route_wan="    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ip daddr @customer_hosts return
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts udp dport { 53, 67, 68, 123 } return
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ip daddr @bypass_ip return
    # WAN path: user overlay already jumped above (shared chain); system defaults follow
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ip daddr @ext_const ct mark $MARK meta mark set ct mark return
${cn_wan_rule}
    iifname \"$WAN_IFACE\" ip saddr @customer_hosts ct mark $MARK meta mark set ct mark"
		forward_customer="    ct state new ip saddr @customer_hosts ct mark set meta mark"
		output_customer_rule="    ip daddr @customer_hosts meta mark set 0x00000000 ct mark set 0x00000000 return"
	fi
	if [ "$proxy_mode" = "transparent" ]; then
		isp="$(load_trans_isp)"
		ct_head="    iifname \"$TUN_IFACE\" return
    fib daddr type { local, broadcast, multicast } return"
		route_head="    iifname \"$TUN_IFACE\" return
    fib daddr type { local, broadcast, multicast } return"
		ct_wan=""
		route_wan=""
		cn_wan_rule=""
		for iif in $(load_trans_steal_iifs); do
			[ -n "$iif" ] || continue
			ct_wan="$ct_wan
    iifname \"$iif\" ct mark set $MARK accept"
			if [ "$routing_mode" != "global" ]; then
				cn_wan_rule="$cn_wan_rule
    iifname \"$iif\" ip daddr @TO_CN return"
			fi
			route_wan="$route_wan
    iifname \"$iif\" ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
    iifname \"$iif\" ip daddr $LAN_CIDR_SET return
    iifname \"$iif\" udp dport { 53, 67, 68, 123 } return
    iifname \"$iif\" ip daddr @bypass_ip return
    iifname \"$iif\" ip daddr @ext_const ct mark $MARK meta mark set ct mark return"
		done
		route_wan="$route_wan
${cn_wan_rule}"
		for iif in $(load_trans_steal_iifs); do
			[ -n "$iif" ] || continue
			route_wan="$route_wan
    iifname \"$iif\" ct mark $MARK meta mark set ct mark"
		done
		ce="$(load_trans_ce)"
		if is_hitch_ce "$ce"; then
			forward_customer="    ct state new ip saddr $ce ct mark set meta mark"
			output_customer_rule="    ip daddr $ce meta mark set 0x00000000 ct mark set 0x00000000 return"
		fi
	fi
	nft -f - <<EOF
table inet gfc {
  set TO_CN {
    type ipv4_addr
    flags interval
  }

  set TO_RFC1918 {
    type ipv4_addr
    flags interval
    elements = { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 }
  }

  set bypass_ip {
    type ipv4_addr
    flags interval
  }
$customer_set
  set ext {
    type ipv4_addr
    size 262144
    timeout 2h
  }

  set ext_const {
    type ipv4_addr
    elements = { $ext_const }
  }

  # User Overlay chains (docs/USER_POLICY_ROUTING.md §7) — rules filled by policy-routing apply
  chain prerouting_user_overlay {
  }

  chain output_user_overlay {
  }

  chain prerouting_mangle_ct {
    type filter hook prerouting priority mangle; policy accept;
$ct_head
    iifname $LAN_SET ct mark set $MARK accept
$ct_wan
  }

  chain prerouting_mangle_route {
    type filter hook prerouting priority filter; policy accept;
$route_head
    iifname $LAN_SET ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
    iifname $LAN_SET ip daddr $LAN_CIDR_SET return
    iifname $LAN_SET udp dport { 53, 67, 68, 123 } return
    iifname $LAN_SET ip daddr @bypass_ip return
    # --- GFC_USER_OVERLAY_BEGIN (after bypass_ip / before system default) ---
    jump prerouting_user_overlay
    # --- GFC_USER_OVERLAY_END ---
${udp_direct_ks}
${quic_reject_ks}
${udp_bypass_ks}
    iifname $LAN_SET ip daddr @ext_const ct mark $MARK meta mark set ct mark return
${cn_preroute_rule}
    iifname $LAN_SET ct mark $MARK meta mark set ct mark
$route_wan
  }

  chain gfc_forward {
    type filter hook forward priority filter; policy accept;
    ct state established,related accept
    ct state new ip saddr $LAN_CIDR_SET ct mark set meta mark
$forward_customer
    accept
  }

  chain output_mangle_route {
    type route hook output priority filter; policy accept;
    tcp dport $SSH_PORT meta mark set 0x00000000 ct mark set 0x00000000 return
    ip daddr @TO_RFC1918 meta mark set 0x00000000 ct mark set 0x00000000 return
    ip daddr 127.0.0.0/8 meta mark set 0x00000000 ct mark set 0x00000000 return
${output_customer_rule}
${cn_output_rule}
    ip daddr @bypass_ip counter meta mark set 0x00000000 ct mark set 0x00000000 return
$(awg_output_exclude_rule)
    # --- GFC_USER_OVERLAY_OUTPUT_BEGIN (after bypass_ip / before catch-all mark) ---
    jump output_user_overlay
    # --- GFC_USER_OVERLAY_OUTPUT_END ---
    meta mark != 0x00000000 return
    meta mark set $MARK
    ct mark set meta mark
  }
}
EOF
}

apply_policy_table_kernel_split() {
	apply_policy_table_architecture
}

apply_policy_table_byst_redirect() {
	local ext_const
	ext_const="$(fmt_ext_const_elements)"
	nft -f - <<EOF
table inet gfc_client_mangle {
  set cn_ip {
    type ipv4_addr
    flags interval
  }

  set bypass_ip {
    type ipv4_addr
    flags interval
  }

  set ext {
    type ipv4_addr
    flags timeout
    timeout 7200s
    size 262144
  }

  set ext_const {
    type ipv4_addr
    elements = { $ext_const }
  }

  chain mark_proxy {
    meta mark set $MARK
    ct mark set meta mark
    accept
  }

  chain classify_non_tcp {
    meta mark set ct mark
    meta mark $MARK accept
    ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
    ip daddr $LAN_CIDR_SET return
    udp dport { 53, 67, 68, 123 } return
${udp_direct_rule}
${quic_reject}
${udp_bypass_rule}
    ip daddr @bypass_ip return
    ip daddr @ext_const jump mark_proxy
    ip daddr @ext jump mark_proxy
    ip daddr != @cn_ip jump mark_proxy
    ct mark set meta mark
    accept
  }

  chain redirect_tcp {
    ip daddr { 10.0.0.0/8, 127.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } return
    ip daddr $LAN_CIDR_SET return
    ip daddr @bypass_ip return
    meta l4proto tcp ip daddr @ext redirect to :$REDIRECT_PORT
    meta l4proto tcp ip daddr @ext_const redirect to :$REDIRECT_PORT
    meta l4proto tcp ip daddr != @cn_ip redirect to :$REDIRECT_PORT
  }

  chain prerouting_mangle {
    type filter hook prerouting priority mangle; policy accept;
    iifname $LAN_SET meta l4proto != tcp jump classify_non_tcp
  }

  chain output_mangle {
    type route hook output priority mangle; policy accept;
    meta mark != 0x00000000 accept
    oif "lo" return
    oifname "$TUN_IFACE" return
    oifname "$AWG_IFACE" return
    iifname "$TUN_IFACE" return
    meta skuid $SINGBOX_UID return
    meta l4proto tcp tcp sport $SSH_PORT return
    udp dport 123 return
$(awg_output_exclude_byst)
    oifname "$WAN_IFACE" meta l4proto != tcp jump classify_non_tcp
  }

  chain prerouting_nat {
    type nat hook prerouting priority dstnat; policy accept;
    iifname $LAN_SET meta l4proto tcp ip daddr != @cn_ip redirect to :$REDIRECT_PORT
    iifname $LAN_SET meta l4proto tcp jump redirect_tcp
  }

  chain output_nat {
    type nat hook output priority dstnat; policy accept;
    meta mark != 0x00000000 accept
    oif "lo" return
    oifname "$TUN_IFACE" return
    oifname "$AWG_IFACE" return
    meta skuid $SINGBOX_UID return
    meta l4proto tcp tcp sport $SSH_PORT return
    iifname "$WAN_IFACE" meta l4proto tcp ip daddr != @cn_ip redirect to :$REDIRECT_PORT
    oifname "$WAN_IFACE" meta l4proto tcp jump redirect_tcp
  }
}
EOF
}

apply_policy_table() {
	apply_udp_tuning
	case "$ROUTING_SCHEME" in
		byst-redirect) apply_policy_table_byst_redirect ;;
		*) apply_policy_table_kernel_split ;;
	esac
}

apply_output_policy_kernel_split() {
	# output_mangle_route is defined in inet gfc (architecture).
	:
}

apply_output_policy() {
	case "$ROUTING_SCHEME" in
		byst-redirect) return 0 ;;
		*) apply_output_policy_kernel_split ;;
	esac
}

append_bypass_ip() {
	local ip="$1"
	ip="${ip%%/*}"
	[ -n "$ip" ] || return 0
	is_ipv4 "$ip" || return 0
	grep -qx "$ip" "$BYPASS_AUDIT" 2>/dev/null || echo "$ip" >> "$BYPASS_AUDIT"
}

resolve_policy_bypass_ips() {
	mkdir -p "$GFC_ETC"
	: > "$BYPASS_AUDIT"

	for token in $(echo "${GFC_POLICY_BYPASS_IPS:-}" | tr ',' ' '); do
		append_bypass_ip "$token"
	done
	for key in ${GFC_NODE_BYPASS:-} ${GFC_CP_BYPASS:-} ${SERVER_URL:-} ${SERVER_URL_FALLBACK:-}; do
		for ip in $(echo "$key" | grep -Eo '([0-9]{1,3}\.){3}[0-9]{1,3}' || true); do
			append_bypass_ip "$ip"
		done
	done

	if [ -f "$BUNDLE" ]; then
		awk '
			/"node"[[:space:]]*:/ { in_node=1 }
			in_node && /"address"[[:space:]]*:/ {
				if (match($0, /([0-9]{1,3}\.){3}[0-9]{1,3}/)) print substr($0, RSTART, RLENGTH)
				in_node=0
			}
			/"controlPlaneServers"[[:space:]]*:/ { in_cp=1 }
			in_cp {
				while (match($0, /([0-9]{1,3}\.){3}[0-9]{1,3}/)) {
					print substr($0, RSTART, RLENGTH)
					$0 = substr($0, RSTART + RLENGTH)
				}
				if ($0 ~ /\]/) in_cp=0
			}
		' "$BUNDLE" | while read -r ip; do
			append_bypass_ip "$ip"
		done
	fi
}

load_bypass_set() {
	resolve_policy_bypass_ips
	if [ ! -s "$BYPASS_AUDIT" ]; then
		echo "# empty" > "$BYPASS_AUDIT"
		echo "# no bypass ips" > "$BYPASS_LOAD"
		echo "bypass ip set: 0 addresses ($BYPASS_AUDIT)"
		return 0
	fi
	awk 'BEGIN{started=0; n=0}
		/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ {
			if (!started) { printf "add element inet gfc bypass_ip { "; started=1; }
			if (n > 0) printf ", ";
			printf "%s/32", $1;
			n++;
		}
		END{ if (started) print " }"; }' "$BYPASS_AUDIT" > "$BYPASS_LOAD"
	nft -f "$BYPASS_LOAD" 2>/dev/null || true
	echo "bypass ip set: $(wc -l < "$BYPASS_AUDIT" 2>/dev/null || echo 0) addresses ($BYPASS_AUDIT)"
}

load_user_overlay() {
	# Re-apply device-Web Override after table recreate (docs/USER_POLICY_ROUTING.md).
	local sh="${GFC_ETC}/policy-routing/user-overlay.sh"
	local f="${GFC_ETC}/policy-routing/user-overlay.nft"
	if [ -x "$sh" ]; then
		if sh "$sh"; then
			echo "user overlay: loaded via $sh"
		else
			echo "WARN: user overlay script failed: $sh" >&2
		fi
		return 0
	fi
	if [ ! -f "$f" ]; then
		return 0
	fi
	if nft -f "$f"; then
		echo "user overlay: loaded $f"
	else
		echo "WARN: user overlay load failed: $f" >&2
	fi
}

write_cn_files() {
	[ -f "$CN_LIST" ] || return 1
	mkdir -p "$GFC_ETC"
	awk '/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+/ { print $1 }' "$CN_LIST" > "$CN_AUDIT"
	awk 'BEGIN{n=0; started=0}
		/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+/ {
			if (!started) { printf "add element inet gfc TO_CN { "; started=1; }
			if (n > 0) printf ", ";
			printf "%s", $1;
			n++;
			if (n == 200) { print " }"; n=0; started=0; }
		}
		END{ if (started) print " }"; }' "$CN_LIST" > "$CN_LOAD"
	return 0
}

load_cn_set() {
	[ -f "$CN_LIST" ] || {
		echo "WARN: CN IP list missing: $CN_LIST" >&2
		return 0
	}
	write_cn_files || return 0
	nft -f "$CN_LOAD" 2>/dev/null || true
	echo "cn ip set: $(wc -l < "$CN_AUDIT" 2>/dev/null || echo 0) prefixes ($CN_AUDIT)"
}

# ADR-0008: 在线更新 CN IP 后重装集合（不重建整张 inet gfc 表）。
# TO_CN 用「flush set + add element」放进同一个 nft -f 事务原子替换；
# 透明模式再走 refresh_trans → apply_trans_netdev → fill_netdev_no_steal
# 回灌 no_steal_dst（该函数按 200 条/批独立提交，禁止合并成单事务）。
reload_cn() {
	[ -f "$CN_LIST" ] || {
		echo "ERROR: CN IP list missing: $CN_LIST" >&2
		return 1
	}
	# 数据面尚未拉起（未激活 OEM / 首次安装）：只落盘不联动，
	# 下次 gfc-routing start 会按新文件重建集合，不要因此判定更新失败。
	if ! nft list set inet gfc TO_CN >/dev/null 2>&1; then
		echo "WARN: inet gfc TO_CN 不存在（数据面未启动），新数据将在下次启动时生效" >&2
		return 0
	fi
	write_cn_files || return 1
	{
		echo "flush set inet gfc TO_CN"
		cat "$CN_LOAD"
	} > "$CN_LOAD.new"
	if ! nft -f "$CN_LOAD.new"; then
		echo "ERROR: TO_CN 重装失败（保留原集合）" >&2
		return 1
	fi
	echo "cn ip reload: $(wc -l < "$CN_AUDIT" 2>/dev/null || echo 0) prefixes ($CN_LIST)"
	if [ "$(load_proxy_mode)" = "transparent" ]; then
		refresh_trans || echo "WARN: refresh_trans failed (no_steal_dst 可能未回灌)" >&2
	fi
}

wait_tun() {
	local i max="${GFC_ROUTING_TUN_WAIT:-30}"
	# Unactivated OEM: no sing-box.json yet → do not block 30s on every start.
	if [ ! -f "${GFC_ETC}/sing-box.json" ] && [ "$max" -gt 3 ] 2>/dev/null; then
		max=2
	fi
	[ "$max" -gt 0 ] 2>/dev/null || return 1
	for i in $(seq 1 "$max"); do
		ip link show "$TUN_IFACE" >/dev/null 2>&1 && return 0
		sleep 1
	done
	return 1
}

# ensure_policy_routes 幂等补装 table 2022 策略路由（fwmark rule + default + bypass host/fib）。
# TUN 未起时直接返回：由 start_rules 的 wait_tun defer 到 hotplug 99-gfc-tun，或下一次 start。
# 既在 start_rules 完整路径调用，也在 maybe_coalesce_start 的合并跳过路径调用——
# hotplug/retry 触发的 start 常落在合并窗口，若跳过会导致切换模式后 table 2022 默认缺失。
ensure_policy_routes() {
	ip link show "$TUN_IFACE" >/dev/null 2>&1 || return 0
	_clear_fwmark_rules
	ip -4 rule add pref 100 fwmark "$MARK" lookup "$TABLE" 2>/dev/null || \
		echo "WARN: ip rule add fwmark $MARK failed" >&2
	ip -4 route replace default dev "$(active_egress_iface)" table "$TABLE" 2>/dev/null || \
		echo "WARN: policy table $TABLE default via $(active_egress_iface) failed" >&2
	apply_bypass_policy_host_routes
	apply_bypass_fib_rules
	ip -4 route flush cache 2>/dev/null || true
}

start_rules() {
	flush_rules_for_rebuild
	_fw4_sh="${GFC_ROOT}/deploy/immortalwrt/disable-immortalwrt-fw4.sh"
	[ -f "$_fw4_sh" ] && sh "$_fw4_sh" 2>/dev/null || {
		/etc/init.d/firewall stop 2>/dev/null || true
		/etc/init.d/firewall disable 2>/dev/null || true
	}
	purge_dnsmasq_dns_hijack
	if [ "$(load_proxy_mode)" = "transparent" ]; then
		apply_trans_bridge || echo "WARN: br-trans setup failed" >&2
		apply_trans_sysctl
		apply_trans_addrs || echo "WARN: transparent addrs/hitch route failed" >&2
	else
		need_wan=0
		if command -v uci >/dev/null 2>&1 && [ "$(uci -q get network.wan.auto 2>/dev/null || true)" = "0" ]; then
			need_wan=1
		fi
		# stop_rules already deleted inet nat/gfc. Teardown must not abort start.
		teardown_trans_bridge || echo "WARN: teardown_trans_bridge failed; continuing NAT apply" >&2
		if [ "$need_wan" = "1" ]; then
			ifup wan 2>/dev/null || true
		fi
		# 网关/旁路：把主表默认路由收敛到 UI 选的主 WAN 口，清掉其他口（如管理口 eth2）的竞争默认
		assert_primary_default_route || true
	fi
	apply_wan_nat || echo "WARN: apply_wan_nat failed" >&2
	apply_dns_hijack || echo "WARN: apply_dns_hijack failed" >&2
	apply_aaaa_policy || true
	apply_policy_table || echo "WARN: apply_policy_table failed" >&2
	apply_output_policy || true
	load_cn_set || true
	load_bypass_set || true
	load_user_overlay || true
	write_bypass_unbound_acl || true
	if [ "$(load_proxy_mode)" = "bypass" ]; then
		apply_bypass_sysctl
	elif [ "$(load_proxy_mode)" != "transparent" ]; then
		restore_gateway_sysctl
	fi
	if [ "$(load_proxy_mode)" = "transparent" ]; then
		apply_trans_netdev || echo "WARN: netdev gfc_trans apply failed; L2 fail-open" >&2
	fi
	if [ -x "$GFC_ROOT/deploy/immortalwrt/gfc-awg.sh" ]; then
		sh "$GFC_ROOT/deploy/immortalwrt/gfc-awg.sh" apply || \
			echo "WARN: awg apply failed; keeping $TUN_IFACE path" >&2
	fi
	wait_tun || {
		echo "WARN: $TUN_IFACE not up; DNS hijack and CN policy set applied, policy route deferred (hotplug 99-gfc-tun will apply when TUN appears)" >&2
		exit 0
	}
	if [ "$(load_proxy_mode)" = "transparent" ]; then
		apply_trans_netdev || echo "WARN: netdev gfc_trans apply failed; L2 fail-open" >&2
	fi
	ensure_policy_routes
	if [ -x "$GFC_ROOT/deploy/apply-tc-htb.sh" ]; then
		sh "$GFC_ROOT/deploy/apply-tc-htb.sh" apply 2>/dev/null || true
	fi
	date +%s > "$GFC_ROUTING_APPLIED_MARKER" 2>/dev/null || true
	echo "gfc routing: scheme=$ROUTING_SCHEME proxy=$(load_proxy_mode) mode=$(load_routing_mode) transport=$(load_transport) lan=$LAN_IFACE wan=$WAN_IFACE cidr=$LAN_CIDR mark=$MARK table=$TABLE redirect=$REDIRECT_PORT ssh=$SSH_PORT priority=$NFT_PRIORITY output=$OUTPUT_POLICY mosdns_uid=$MOSDNS_UID singbox_uid=$SINGBOX_UID cn=$CN_LIST bypass=$BYPASS_AUDIT"
}

acquire_action_lock
maybe_coalesce_start

case "$ACTION" in
	start) start_rules ;;
	direct) start_direct ;;
	stop) stop_rules ;;
	restart) stop_rules; start_rules ;;
	refresh-trans) refresh_trans ;;
	reload-cn) reload_cn ;;
	refresh-nat) refresh_nat_rules ;;
	leave-trans) teardown_trans_bridge ;;
	status)
		echo "scheme=$ROUTING_SCHEME proxy=$(load_proxy_mode) lan=$LAN_IFACE wan=$WAN_IFACE cidr=$LAN_CIDR tun=$TUN_IFACE mark=$MARK table=$TABLE redirect=$REDIRECT_PORT ssh=$SSH_PORT"
		echo "dns_hijack=$(nft list table inet gfc_dns_hijack >/dev/null 2>&1 && echo yes || echo no)"
		echo "policy=$(nft list table inet gfc >/dev/null 2>&1 && echo yes || echo no)"
		echo "cn_list=$CN_LIST"
		echo "cn_audit=$CN_AUDIT"
		echo "bypass_audit=$BYPASS_AUDIT"
		echo "output_policy=$OUTPUT_POLICY"
		echo "mosdns_user=$MOSDNS_USER uid=$MOSDNS_UID"
		echo "singbox_user=$SINGBOX_USER uid=$SINGBOX_UID"
		[ -f "$CN_AUDIT" ] && wc -l "$CN_AUDIT" || true
		[ -f "$BYPASS_AUDIT" ] && cat "$BYPASS_AUDIT" || true
		ip -4 rule list | grep "$TABLE" || true
		ip -4 rule list | grep "pref $BYPASS_RULE_PREF" || ip -4 rule list | awk -v p="$BYPASS_RULE_PREF" '$1 == p":"' || true
		ip -4 route show table "$TABLE" 2>/dev/null || true
		if [ "$(load_proxy_mode)" = "transparent" ]; then
			echo "trans_ports isp=$(load_trans_isp) cpe=$(load_trans_cpe)"
			echo "trans_learned ce=$(load_trans_ce) gw=$(load_trans_gw) cpe_mac=$(load_trans_cpe_mac) pe_mac=$(load_trans_pe_mac)"
			echo "gfc-ce=$(ip link show gfc-ce >/dev/null 2>&1 && echo yes || echo no) gfc-ce-fwd=$(ip link show gfc-ce-fwd >/dev/null 2>&1 && echo yes || echo no) gfc-dns=$(ip link show gfc-dns >/dev/null 2>&1 && echo yes || echo no) $PUNT_MACVLAN=$(ip link show "$PUNT_MACVLAN" >/dev/null 2>&1 && echo yes || echo no) $PUNT_IFB=$(ip link show "$PUNT_IFB" >/dev/null 2>&1 && echo yes || echo no)"
			echo "gfc_trans=$(nft list table netdev gfc_trans >/dev/null 2>&1 && echo yes || echo no)"
			echo "default=$(ip -4 route show default 2>/dev/null | head -1)"
			echo "modules=$(lsmod 2>/dev/null | awk '/dummy|veth|macvlan|ifb|nft_fwd|nft_netdev/ { printf \"%s \", $1 }')"
			echo "veth_ko=$(find /lib/modules/$(uname -r) -name 'veth.ko*' 2>/dev/null | head -1)"
		fi
		;;
	*) echo "usage: $0 {start|direct|stop|restart|status|refresh-trans|reload-cn|leave-trans}" >&2; exit 2 ;;
esac
