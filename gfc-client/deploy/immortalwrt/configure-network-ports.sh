#!/bin/sh
# GFC OEM: assign WAN = first physical NIC, LAN (br-lan) = last physical NIC.
# ImmortalWrt x86 stock often does the opposite (lan=eth0, wan=eth1).
#
# Discovers eth*/en* at runtime — no hardcoded PCI board map.
# Single NIC: leave UCI alone (cannot split wan/lan safely).
#
# 注意：任何一步失败都不能让脚本“半途退出”。历史上 set -e + `uci delete`
# 删不存在的选项会中断，结果 WAN 改了、br-lan 没改（WAN 口留在 LAN 桥里）。
# 所以这里只用 set -u，删除类操作用 `|| true`，关键步骤显式校验并在末尾自查。
set -u

GFC_ETC="${GFC_ETC:-/etc/gfc-client}"
ENV_FILE="${GFC_ENV_FILE:-$GFC_ETC/gfc.env}"
NIC_WAIT="${GFC_NIC_WAIT:-10}"

log() { echo "configure-network-ports: $*"; }
die() {
	log "ERROR: $*"
	exit 3
}

list_phys_eth() {
	# Prefer kernel ethN in numeric order; fall back to en*.
	local n found=0
	for n in $(ls -1 /sys/class/net 2>/dev/null | grep -E '^eth[0-9]+$' | sed 's/^eth//' | sort -n | sed 's/^/eth/'); do
		[ -d "/sys/class/net/$n/device" ] || continue
		echo "$n"
		found=1
	done
	[ "$found" = "1" ] && return 0
	for n in $(ls -1 /sys/class/net 2>/dev/null | grep -E '^(enp|ens|eno)[0-9a-z]+$' | sort); do
		[ -d "/sys/class/net/$n/device" ] || continue
		echo "$n"
	done
}

env_set() {
	local key="$1" val="$2" f="$ENV_FILE"
	mkdir -p "$(dirname "$f")"
	touch "$f"
	if grep -q "^${key}=" "$f" 2>/dev/null; then
		sed -i "s|^${key}=.*|${key}=${val}|" "$f"
	else
		echo "${key}=${val}" >>"$f"
	fi
}

discover_nics() {
	nics=""
	count=0
	for n in $(list_phys_eth); do
		nics="${nics}${nics:+ }$n"
		count=$((count + 1))
	done
}

if ! command -v uci >/dev/null 2>&1; then
	log "uci missing, skip"
	exit 0
fi

# 首启时第二块网卡可能比 netifd 晚出现（VM / USB / 驱动异步加载），
# 先最多等 NIC_WAIT 秒，避免只枚举到一块就退化成 stock 配置。
elapsed=0
while :; do
	discover_nics
	[ "$count" -ge 2 ] && break
	[ "$elapsed" -ge "$NIC_WAIT" ] && break
	sleep 1
	elapsed=$((elapsed + 1))
done

log "discovered ($count): ${nics:-none} (waited ${elapsed}s)"

if [ "$count" -lt 2 ]; then
	# 单网卡无法安全拆分 wan/lan：保持 stock（管理 LAN 仍在唯一网卡上），只同步 env。
	log "WARN: need >=2 NICs to split wan/lan; leave UCI as-is"
	wan_uci="$(uci -q get network.wan.device 2>/dev/null || true)"
	[ -n "$wan_uci" ] && env_set GFC_WAN_IFACE "$wan_uci"
	exit 0
fi

wan_if="$(echo "$nics" | awk '{print $1}')"
lan_if="$(echo "$nics" | awk '{print $NF}')"
[ "$wan_if" = "$lan_if" ] && die "wan/lan resolved to the same NIC ($wan_if)"

log "wan=$wan_if lan_port=$lan_if"

# WAN: dhcp on first NIC
uci -q delete network.wan 2>/dev/null || true
uci set network.wan=interface || die "uci set network.wan failed"
uci set network.wan.proto='dhcp'
uci set network.wan.device="$wan_if" || die "uci set network.wan.device failed"
uci set network.wan.metric='10'

# Stock wan6 仍指向旧 WAN 口（现在是 LAN 口），会让 odhcp6c 朝桥成员发 SOLICIT。
# `uci delete` 在选项不存在时返回非 0，必须容错，否则脚本会在此中断。
if uci -q get network.wan6 >/dev/null 2>&1; then
	uci set network.wan6.device="$wan_if" 2>/dev/null || true
	uci -q delete network.wan6.ifname 2>/dev/null || true
fi

# Ensure br-lan device exists and only uses last NIC as port.
if ! uci -q get network.@device[0] >/dev/null 2>&1; then
	uci add network device >/dev/null || die "uci add network device failed"
fi

# Find or create device section named br-lan
br_sec=""
i=0
while uci -q get "network.@device[$i]" >/dev/null 2>&1; do
	name="$(uci -q get "network.@device[$i].name" 2>/dev/null || true)"
	if [ "$name" = "br-lan" ]; then
		br_sec="network.@device[$i]"
		break
	fi
	i=$((i + 1))
done
if [ -z "$br_sec" ]; then
	br_sec="network.$(uci add network device)" || die "cannot create br-lan device section"
fi
uci set "${br_sec}.name"='br-lan' || die "uci set ${br_sec}.name failed"
uci set "${br_sec}.type"='bridge'
uci -q delete "${br_sec}.ports" 2>/dev/null || true
uci add_list "${br_sec}.ports"="$lan_if" || die "uci add_list ports=$lan_if failed"

# LAN interface
if ! uci -q get network.lan >/dev/null 2>&1; then
	uci set network.lan=interface
fi
uci set network.lan.device='br-lan'
uci set network.lan.proto='static'
# OEM management LAN is 192.168.68.0/24 so it does not collide with
# upstream CPE DHCP (very often 192.168.1.0/24). Overwrite stock
# ImmortalWrt 192.168.1.1 — firstboot always starts from that address.
uci set network.lan.ipaddr='192.168.68.1'
uci set network.lan.netmask='255.255.255.0'

uci commit network || die "uci commit network failed"

# 自查：WAN 口绝不允许出现在任何网桥的 ports 里（否则 WAN 起不来、LAN 也错乱）。
v_wan="$(uci -q get network.wan.device 2>/dev/null || true)"
[ "$v_wan" = "$wan_if" ] || die "verify failed: wan.device='$v_wan' expected '$wan_if'"
i=0
while uci -q get "network.@device[$i]" >/dev/null 2>&1; do
	name="$(uci -q get "network.@device[$i].name" 2>/dev/null || true)"
	if [ "$name" = "br-lan" ]; then
		for p in $(uci -q get "network.@device[$i].ports" 2>/dev/null || true); do
			[ "$p" = "$v_wan" ] && die "verify failed: WAN $v_wan is still a br-lan port"
		done
	fi
	i=$((i + 1))
done

env_set GFC_WAN_IFACE "$wan_if"
# Bridge name for nft iifname (not the port).
env_set GFC_LAN_IFACE "br-lan"
env_set GFC_LAN_ADDRESS "192.168.68.1"
env_set GFC_LAN_CIDR "192.168.68.0/24"

log "UCI wan=$wan_if br-lan ports=$lan_if lan=192.168.68.1/24; gfc.env updated"

# Apply if network service exists (firstboot may restart later).
if [ -x /etc/init.d/network ]; then
	/etc/init.d/network reload 2>/dev/null || /etc/init.d/network restart 2>/dev/null || true
fi

exit 0
