#!/bin/sh
B=http://127.0.0.1:8080/api/v1
T=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
A="Authorization: Bearer $T"; J="Content-Type: application/json"
echo "=== 升级已存在的 lan2 -> LAN 独立网桥 ==="
curl -s -X PUT -H "$A" -H "$J" -d '{"name":"lan2","role":"lan","proto":"static","ipaddr":"192.168.10.1","netmask":"255.255.255.0","confirm_timeout_sec":90}' "$B/network/interface"; echo
sleep 10
echo "--- uci network.lan2 ---"; uci show network.lan2
echo "--- uci network.dev_lan2 ---"; uci show network.dev_lan2 2>/dev/null || echo "(none)"
echo "--- ip addr br-lan2 ---"; ip -4 addr show br-lan2 2>/dev/null | grep -E 'inet |state' || echo "(no br-lan2)"
echo "--- zones env ---"; cat /gfc-client/data/network-zones.env
echo "--- nft LAN set ---"; nft list table inet gfc 2>/dev/null | grep -E 'br-lan2' | head -6 || echo "(br-lan2 not in nft)"
echo "--- ip rule ---"; ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
echo "--- GET zones ---"; curl -s -H "$A" "$B/network/zones"; echo
echo "=== 确认连通性（confirm）==="
curl -s -X POST -H "$A" -H "$J" -d '{}' "$B/network/interface/confirm"; echo
echo "--- biz ---"; ip rule show | grep -E 'fwmark|lookup 2022'; nslookup baidu.com 127.0.0.1 2>&1 | grep -A1 Name | head -2
