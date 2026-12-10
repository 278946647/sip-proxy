#!/bin/sh
B=http://127.0.0.1:8080/api/v1
T=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
A="Authorization: Bearer $T"; J="Content-Type: application/json"
echo "=== GET lan2 dhcp (无段时应返回默认值) ==="
curl -s -H "$A" "$B/network/dhcp/iface?name=lan2"; echo
echo "=== PUT lan2 dhcp 启用 ==="
curl -s -X PUT -H "$A" -H "$J" -d '{"name":"lan2","enabled":true,"gateway":"192.168.10.1","start":"192.168.10.100","end":"192.168.10.199","leaseTime":"12h","dns":"192.168.10.1","domain":"lan2"}' "$B/network/dhcp/iface"; echo
sleep 2
echo "--- uci dhcp.lan2 ---"; uci show dhcp.lan2 2>/dev/null || echo "(none)"
echo "--- dnsmasq ---"; /etc/init.d/dnsmasq status 2>&1 | head -2
echo "=== PUT lan2 dhcp 停用（保持安全）==="
curl -s -X PUT -H "$A" -H "$J" -d '{"name":"lan2","enabled":false}' "$B/network/dhcp/iface"; echo
uci show dhcp.lan2 | grep ignore || echo "(no ignore)"
echo "--- ip rule ---"; ip rule show | grep fwmark | head -1
