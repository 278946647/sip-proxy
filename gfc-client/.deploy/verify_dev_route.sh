#!/bin/sh
B=http://127.0.0.1:8080/api/v1
T=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
A="Authorization: Bearer $T"; J="Content-Type: application/json"
echo "=== 0) 可用虚拟设备 ==="
ip -br link | grep -E 'awg|gfc|tun' || true
echo "=== 1) 设备删除：建一个临时未引用设备段 ==="
uci set network.dev_tmpbr=device; uci set network.dev_tmpbr.name='br-tmp'; uci set network.dev_tmpbr.type='bridge'; uci set network.dev_tmpbr.bridge_empty='1'; uci commit network
curl -s -H "$A" "$B/network/uci" | grep -o 'br-tmp' | head -1
echo "--- 删除 ---"
curl -s -X POST -H "$A" -H "$J" -d '{"name":"br-tmp"}' "$B/network/device/delete"; echo
sleep 3
echo "--- uci 剩余 ---"; uci show network.dev_tmpbr 2>/dev/null || echo "(removed)"
echo "--- ip rule ---"; ip rule show | grep fwmark | head -1
echo "=== 2) 设备路由：新增 dest -> gfctun ==="
curl -s -X PUT -H "$A" -H "$J" -d '{"routes":[{"destination":"198.51.100.0/24","gateway":"","interface":"gfctun","device":"gfctun","kind":"dev","metric":50,"comment":"dev-route-test","source":"manual","enabled":true}]}' "$B/network/routes" | head -c 600; echo
sleep 4
echo "--- ip route ---"; ip route show 198.51.100.0/24 2>&1
echo "--- applied state ---"; cat /gfc-client/data/network-device-routes.applied 2>/dev/null
echo "--- ip rule ---"; ip rule show | grep fwmark | head -1
echo "=== 3) 删除设备路由 ==="
curl -s -X PUT -H "$A" -H "$J" -d '{"routes":[]}' "$B/network/routes" | head -c 300; echo
sleep 4
echo "--- ip route 应消失 ---"; ip route show 198.51.100.0/24 2>&1 || echo "(removed)"
echo "=== 4) 业务回归 ==="
ip rule show | grep fwmark | head -1
nslookup baidu.com 127.0.0.1 2>&1 | grep -A1 Name | head -2
