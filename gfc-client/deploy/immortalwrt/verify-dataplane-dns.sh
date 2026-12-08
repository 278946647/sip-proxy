#!/bin/sh
# Post-install / post-upgrade LAN dataplane smoke test (DNS + NAT + core services).
set -eu

FAIL=0
warn() { echo "WARN: $*" >&2; }
fail() { echo "FAIL: $*" >&2; FAIL=1; }
ok() { echo "OK: $*"; }

ENV_FILE="${GFC_ENV_FILE:-/etc/gfc-client/gfc.env}"
[ -f "$ENV_FILE" ] && . "$ENV_FILE"

LAN_ADDR="${GFC_LAN_ADDRESS:-$(uci -q get network.lan.ipaddr 2>/dev/null || true)}"
LAN_ADDR="$(echo "$LAN_ADDR" | tr ' \t' '\n' | grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' | head -n1)"
[ -n "$LAN_ADDR" ] || LAN_ADDR="192.168.68.1"
LAN_IFACE="${GFC_LAN_IFACE:-$(uci -q get network.lan.device 2>/dev/null || true)}"
[ -n "$LAN_IFACE" ] || LAN_IFACE="br-lan"

load_proxy_mode() {
	env_mode="$(echo "${GFC_PROXY_MODE:-}" | tr 'A-Z' 'a-z')"
	file_mode=""
	f="/etc/gfc-client/proxy-mode.json"
	if [ -f "$f" ]; then
		if command -v jsonfilter >/dev/null 2>&1; then
			file_mode="$(jsonfilter -i "$f" -e '@.mode' 2>/dev/null || true)"
		else
			file_mode="$(awk -F'"' '/"mode"[[:space:]]*:/ { print tolower($4); exit }' "$f" 2>/dev/null || true)"
		fi
		file_mode="$(echo "$file_mode" | tr 'A-Z' 'a-z')"
	fi
	case "$env_mode" in
		gateway|bypass|transparent) echo "$env_mode"; return 0 ;;
	esac
	case "$file_mode" in
		gateway|bypass|transparent) echo "$file_mode"; return 0 ;;
	esac
	echo "gateway"
}

PROXY_MODE="$(load_proxy_mode)"
TRANS_STATE=""
TRANS_ISP=""
TRANS_CPE=""
if [ "$PROXY_MODE" = "transparent" ] && command -v jsonfilter >/dev/null 2>&1; then
	TRANS_STATE="$(jsonfilter -i /etc/gfc-client/transparent-learned.json -e '@.state' 2>/dev/null || true)"
	TRANS_ISP="$(jsonfilter -i /etc/gfc-client/transparent-ports.json -e '@.isp_port' 2>/dev/null || true)"
	TRANS_CPE="$(jsonfilter -i /etc/gfc-client/transparent-ports.json -e '@.cpe_port' 2>/dev/null || true)"
fi

echo "==> verify dataplane (LAN gateway $LAN_ADDR mode=$PROXY_MODE)"

for f in \
	/etc/unbound/unbound.conf \
	/etc/unbound/conf.d/cn.unbound.conf \
	/etc/unbound/conf.d/gfc-domestic-forward.conf \
	/etc/unbound/local.d/gfc-block.conf \
	/etc/unbound/local.d/gfc-static.conf
do
	if [ ! -f "$f" ]; then
		fail "missing $f (run gfc-bootstrap)"
	fi
done

if command -v unbound-checkconf >/dev/null 2>&1; then
	if unbound-checkconf /etc/unbound/unbound.conf >/dev/null 2>&1; then
		ok "unbound-checkconf"
	else
		fail "unbound-checkconf /etc/unbound/unbound.conf"
		unbound-checkconf /etc/unbound/unbound.conf 2>&1 | head -10 >&2 || true
	fi
fi

if pidof unbound >/dev/null 2>&1; then
	ok "unbound running"
else
	fail "unbound not running (/etc/init.d/gfc-unbound start)"
fi

if netstat -tulnp 2>/dev/null | grep 'dnsmasq' | grep -q ':53 '; then
	ok "dnsmasq listening on :53"
else
	fail "dnsmasq not listening on :53"
fi

if netstat -tulnp 2>/dev/null | grep 'unbound' | grep -q '127.0.0.1:5353 '; then
	ok "unbound listening on 127.0.0.1:5353"
else
	fail "unbound not listening on 127.0.0.1:5353"
fi

if command -v drill >/dev/null 2>&1; then
	if drill @"$LAN_ADDR" baidu.com +short +time=3 +tries=1 2>/dev/null | grep -qE '^[0-9]'; then
		ok "drill @$LAN_ADDR baidu.com"
	else
		fail "drill @$LAN_ADDR baidu.com (LAN DNS broken)"
	fi
fi

DNS_OPT="$(uci -q get dhcp.lan.dhcp_option 2>/dev/null || true)"
case " $DNS_OPT " in
*" 6,$LAN_ADDR "*|*"6,$LAN_ADDR"*) ok "dhcp option 6=$LAN_ADDR" ;;
*) fail "dhcp.lan.dhcp_option missing 6,$LAN_ADDR (run configure-dnsmasq-dhcp.sh)" ;;
esac

PORT="$(uci -q get dhcp.@dnsmasq[0].port 2>/dev/null || true)"
[ "$PORT" = "53" ] && ok "dnsmasq port=53" || fail "dnsmasq port=$PORT (expected 53)"

SERVER="$(uci -q get dhcp.@dnsmasq[0].server 2>/dev/null || true)"
[ "$SERVER" = "127.0.0.1#5353" ] && ok "dnsmasq upstream=127.0.0.1#5353" || fail "dnsmasq server=$SERVER (expected 127.0.0.1#5353)"

CONFDIR="$(uci -q get dhcp.@dnsmasq[0].confdir 2>/dev/null || true)"
[ "$CONFDIR" = "/etc/dnsmasq.d" ] && ok "dnsmasq confdir=/etc/dnsmasq.d" || fail "dnsmasq confdir=$CONFDIR (expected /etc/dnsmasq.d)"

REDIR="$(uci -q get dhcp.@dnsmasq[0].dns_redirect 2>/dev/null || true)"
[ "$REDIR" = "0" ] && ok "dnsmasq dns_redirect=0" || fail "dnsmasq dns_redirect=$REDIR (expected 0)"

if nft list table inet dnsmasq >/dev/null 2>&1; then
	hijack_dnsmasq="$(nft list table inet dnsmasq 2>/dev/null || true)"
	if echo "$hijack_dnsmasq" | grep -qE 'redirect to :0|DNSMASQ HIJACK'; then
		fail "stock inet dnsmasq DNS hijack present (redirect to :0 blackholes UDP/53)"
	else
		fail "table inet dnsmasq exists (run gfc-routing start / configure-dnsmasq-dhcp.sh)"
	fi
else
	ok "no stock inet dnsmasq hijack"
fi

if nft list table inet gfc_dns_hijack >/dev/null 2>&1; then
	ok "nft gfc_dns_hijack"
else
	fail "nft gfc_dns_hijack missing (run /etc/init.d/gfc-routing start)"
fi

NAT_CHAIN="$(nft list chain inet nat postrouting 2>/dev/null || nft list table inet nat 2>/dev/null || true)"
if echo "$NAT_CHAIN" | grep -qE 'masquerade|snat'; then
	if [ "$PROXY_MODE" = "bypass" ]; then
		if echo "$NAT_CHAIN" | grep -q 'ip saddr'; then
			ok "WAN masquerade (bypass LAN-only SNAT)"
		else
			fail "bypass NAT must be oif WAN ip saddr <lan> masquerade (not bare WAN masquerade)"
		fi
	elif [ "$PROXY_MODE" = "transparent" ]; then
		ok "transparent NAT (management SNAT / DNS trampoline)"
	else
		ok "WAN masquerade"
	fi
else
	fail "WAN masquerade missing (gfc-routing not applied; use: nft list chain inet nat postrouting)"
fi

if [ "$PROXY_MODE" = "bypass" ]; then
	if nft list set inet gfc customer_hosts >/dev/null 2>&1; then
		ok "nft customer_hosts"
	else
		fail "bypass missing set inet gfc customer_hosts"
	fi
	if nft list chain inet gfc output_mangle_route 2>/dev/null | grep -q 'daddr @customer_hosts'; then
		ok "output_mangle_route customer_hosts return"
	else
		fail "bypass output_mangle_route missing ip daddr @customer_hosts return"
	fi
	if ip -4 rule list 2>/dev/null | grep -q '0x2023'; then
		ok "policy rule fwmark 0x2023"
	else
		fail "bypass missing fwmark 0x2023 policy rule"
	fi
	hijack="$(nft list table inet gfc_dns_hijack 2>/dev/null || true)"
	if echo "$hijack" | grep -q 'type local return'; then
		ok "bypass DNS hijack local-dest skip"
	else
		fail "bypass DNS hijack missing local dest return (WAN IP as DNS would redirect)"
	fi
	if [ -f /etc/unbound/conf.d/gfc-bypass-acl.conf ] && grep -q 'access-control:' /etc/unbound/conf.d/gfc-bypass-acl.conf; then
		if grep -qE '^[[:space:]]*access-control:[[:space:]]*0\.0\.0\.0/0[[:space:]]+allow' /etc/unbound/conf.d/gfc-bypass-acl.conf; then
			fail "unbound bypass ACL must not allow 0.0.0.0/0"
		else
			ok "unbound gfc-bypass-acl.conf"
		fi
	else
		fail "bypass missing unbound customer_hosts ACL (/etc/unbound/conf.d/gfc-bypass-acl.conf)"
	fi
fi

if [ "$PROXY_MODE" = "transparent" ]; then
	if nft list table netdev gfc_trans >/dev/null 2>&1; then
		ok "nft netdev gfc_trans"
	else
		fail "transparent missing table netdev gfc_trans"
	fi
	if nft list chain netdev gfc_trans in_cpe >/dev/null 2>&1 && nft list chain netdev gfc_trans in_isp >/dev/null 2>&1; then
		ok "gfc_trans in_isp/in_cpe"
	else
		fail "transparent missing in_isp/in_cpe"
	fi
	if nft list chain netdev gfc_trans eg_trans >/dev/null 2>&1; then
		ok "gfc_trans eg_trans (local hitch on br-trans)"
	else
		fail "transparent missing eg_trans (VLESS SYN on br-trans is not recorded)"
	fi
	if ip link show br-trans >/dev/null 2>&1; then
		ok "br-trans exists"
		if bridge link 2>/dev/null | grep -q br-trans; then
			if bridge link 2>/dev/null | grep br-trans | grep -qw "$LAN_IFACE"; then
				fail "management LAN $LAN_IFACE must not be in br-trans"
			else
				ok "br-trans has slaves; $LAN_IFACE not enslaved"
			fi
		fi
	else
		fail "transparent missing br-trans"
	fi
	netifd_bad=""
	for section in $(uci -q show network 2>/dev/null | sed -n 's/^network\.\([^=]*\)=interface$/\1/p'); do
		dev="$(uci -q get "network.${section}.device" 2>/dev/null || true)"
		[ "$dev" = "$TRANS_ISP" ] || [ "$dev" = "$TRANS_CPE" ] || continue
		auto="$(uci -q get "network.${section}.auto" 2>/dev/null || true)"
		[ "$auto" = "0" ] || netifd_bad="$netifd_bad $section($dev)"
	done
	if [ -n "$netifd_bad" ]; then
		fail "transparent ports still owned by autostart netifd interfaces:$netifd_bad"
	else
		ok "transparent isp/cpe released from netifd autostart"
	fi
	for port in "$TRANS_ISP" "$TRANS_CPE"; do
		[ -n "$port" ] || continue
		if ps w 2>/dev/null | grep -E "(udhcpc|odhcp6c).*([[:space:]]|=)${port}([[:space:]]|$)" | grep -v grep >/dev/null; then
			fail "netifd DHCP client still running on transparent port $port"
		else
			ok "no netifd DHCP client on transparent port $port"
		fi
	done
	if ip -4 addr show dev gfc-dns 2>/dev/null | grep -q 'inet '; then
		ok "gfc-dns dummy has VIP"
	else
		fail "transparent missing gfc-dns VIP"
	fi
	if ip link show gfc-ce >/dev/null 2>&1; then
		ok "gfc-ce punt device exists"
	else
		fail "transparent missing gfc-ce"
	fi
	if nft list table netdev gfc_trans >/dev/null 2>&1; then
		ok "netdev gfc_trans present"
	else
		fail "transparent missing netdev gfc_trans"
	fi
	if nft list table inet gfc >/dev/null 2>&1; then
		ok "inet gfc present"
	else
		fail "transparent missing inet gfc (steal classification)"
	fi
	if [ "$TRANS_STATE" = "dual" ]; then
		if ip -4 rule list 2>/dev/null | grep -q '0x2023'; then
			ok "policy rule fwmark 0x2023"
		else
			fail "transparent dual missing fwmark 0x2023 policy rule"
		fi
		if ip -4 rule list 2>/dev/null | grep -qE '^[[:space:]]*90:'; then
			ok "bypass dest ip rule pref 90"
		else
			fail "transparent dual missing pref 90 to bypass_ip lookup main (VLESS else loops to gfctun)"
		fi
	else
		ok "transparent state=$TRANS_STATE; TUN policy may stay deferred until dual"
	fi
	out_rt="$(nft list chain inet gfc output_mangle_route 2>/dev/null || true)"
	if echo "$out_rt" | grep -q 'daddr @bypass_ip' && echo "$out_rt" | grep 'daddr @bypass_ip' | grep -q 'mark set 0'; then
		ok "output_mangle_route bypass_ip unmark"
	else
		fail "transparent output_mangle_route must clear mark for dest @bypass_ip (VLESS else loops to gfctun)"
	fi
	brnf="$(sysctl -n net.bridge.bridge-nf-call-iptables 2>/dev/null || echo 0)"
	[ "$brnf" = "0" ] && ok "bridge-nf-call-iptables=0" || fail "bridge-nf-call-iptables=$brnf (must be 0)"
	if grep -qE '^[[:space:]]*access-control:[[:space:]]*0\.0\.0\.0/0[[:space:]]+allow' /etc/unbound/conf.d/gfc-bypass-acl.conf 2>/dev/null; then
		fail "unbound ACL must not allow 0.0.0.0/0"
	else
		ok "unbound extra ACL has no 0.0.0.0/0"
	fi
	if nft list table inet gfc_dns_hijack 2>/dev/null | grep 'iifname "gfc-ce"' | grep -q 'redirect to'; then
		fail "transparent cable DNS must not use naked redirect on gfc-ce"
	else
		ok "transparent gfc-ce DNS uses trampoline, not naked redirect"
	fi
	if nft list table inet gfc_dns_hijack 2>/dev/null | grep -q 'gfc-ce'; then
		ok "transparent DNS trampoline iif gfc-ce"
	else
		fail "transparent missing gfc-ce DNS trampoline"
	fi
	hijack_tbl="$(nft list table inet gfc_dns_hijack 2>/dev/null || true)"
	if echo "$hijack_tbl" | grep -q 'dnat ip to'; then
		ok "transparent DNS trampoline uses dnat ip to"
	else
		fail "transparent DNS trampoline missing dnat ip to"
	fi
	if echo "$hijack_tbl" | grep -q 'br-trans'; then
		ok "transparent DNS trampoline iif br-trans"
	else
		fail "transparent DNS trampoline missing iif br-trans"
	fi
	nat_post="$(nft list chain inet nat postrouting 2>/dev/null || true)"
	if [ "$TRANS_STATE" != "dual" ]; then
		ok "transparent state=$TRANS_STATE; hitch SNAT checks deferred until dual"
	elif echo "$nat_post" | grep -qE 'udp sport 53.*return|sport 53 return'; then
		ok "transparent DNS replies skip hitch SNAT (sport 53 return)"
	else
		fail "transparent postrouting must return on sport 53 before hitch SNAT to CE"
	fi
	nat_pre="$(nft list chain inet nat prerouting 2>/dev/null || true)"
	if echo "$nat_pre" | grep -qE 'ip daddr [^ ]+ dnat ip to (ct original|172\.31\.253\.1)'; then
		fail "transparent hitch return must use conntrack reverse-SNAT, not manual daddr-CE DNAT"
	else
		ok "transparent hitch return has no competing manual DNAT"
	fi
fi

if [ -x /etc/init.d/firewall ]; then
	if /etc/init.d/firewall enabled >/dev/null 2>&1; then
		fail "stock fw4 enabled — conflicts with GFC nft (run disable-immortalwrt-fw4.sh)"
	else
		ok "fw4 disabled"
	fi
fi

if [ -f /etc/gfc-client/sing-box.json ]; then
	ok "sing-box.json present"
else
	warn "sing-box.json missing (device not bootstrapped / not activated)"
fi

if [ "$FAIL" -ne 0 ]; then
	echo "==> dataplane verify FAILED" >&2
	exit 1
fi
echo "==> dataplane verify passed"
exit 0
