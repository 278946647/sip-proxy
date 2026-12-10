#!/bin/sh
B=http://127.0.0.1:8080/api/v1
T=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
A="Authorization: Bearer $T"
echo "=== GET /network/dhcp/iface?name=lan ==="
curl -s -H "$A" "$B/network/dhcp/iface?name=lan"; echo
echo "=== ip rule before ==="
ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
# 保存一次（内容取当前值，等价于不改参数再保存，验证写入+重载+不丢策略路由）
CUR=$(curl -s -H "$A" "$B/network/dhcp/iface?name=lan")
echo "=== PUT /network/dhcp/iface (same values) ==="
curl -s -X PUT -H "$A" -H 'Content-Type: application/json' -d "$CUR" "$B/network/dhcp/iface"; echo
sleep 3
echo "=== ip rule after (must survive) ==="
ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
echo "=== uci show dhcp.lan ==="
uci show dhcp.lan
echo "=== dnsmasq running ==="
/etc/init.d/dnsmasq status 2>&1 | head -2
echo "=== dhcp leases ==="
head -5 /tmp/dhcp.leases 2>/dev/null || echo "(no leases file)"
