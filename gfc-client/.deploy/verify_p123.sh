#!/bin/sh
B=http://127.0.0.1:8080/api/v1
T=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
A="Authorization: Bearer $T"
J="Content-Type: application/json"
echo "=== 1) GET /network/zones ==="
curl -s -H "$A" "$B/network/zones"; echo
echo "=== 2) 新建 lan2（P2：自动 br-lan2 + 192.168.69.1/24）==="
curl -s -X PUT -H "$A" -H "$J" -d '{"name":"lan2","create":true,"role":"lan","proto":"static","confirm_timeout_sec":90}' "$B/network/interface"; echo
sleep 9
echo "--- zones env ---"; cat /gfc-client/data/network-zones.env
echo "--- uci network.lan2 ---"; uci show network.lan2 2>/dev/null || echo "(none)"
echo "--- uci dev_lan2 ---"; uci show network.dev_lan2 2>/dev/null || echo "(none)"
echo "--- ip addr br-lan2 ---"; ip -4 addr show br-lan2 2>/dev/null || echo "(no br-lan2)"
echo "--- nft LAN members ---"; nft list table inet gfc 2>/dev/null | grep -E 'br-lan2' | head -6 || echo "(br-lan2 not in nft)"
echo "--- ip rule ---"; ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
echo "=== 3) 回滚 lan2 ==="
curl -s -X POST -H "$A" -H "$J" -d '{}' "$B/network/interface/rollback"; echo
sleep 9
echo "--- zones env after rollback ---"; cat /gfc-client/data/network-zones.env
echo "--- uci network.lan2 after rollback ---"; uci show network.lan2 2>/dev/null || echo "(removed)"
echo "--- ip rule ---"; ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
echo "=== 4) 防火墙策略（P3）新增一条 deny 测试网段 ==="
curl -s -X PUT -H "$A" -H "$J" -d '{"policies":[{"id":"fw_test","enabled":true,"name":"测试拒绝","rank":10,"src_zones":["lan"],"dst_cidrs":["203.0.113.0/24"],"services":["any"],"action":"deny","nat":"none","log":false,"comment":"临时验证"}]}' "$B/network/firewall/policies"; echo
echo "--- nft gfc_fw ---"; nft list table inet gfc_fw 2>/dev/null || echo "(no gfc_fw)"
echo "--- GET policies ---"; curl -s -H "$A" "$B/network/firewall/policies"; echo
echo "=== 5) 清理策略 ==="
curl -s -X PUT -H "$A" -H "$J" -d '{"policies":[]}' "$B/network/firewall/policies"; echo
nft list tables 2>/dev/null | grep gfc_fw || echo "(gfc_fw removed)"
echo "=== 6) 业务回归 ==="
ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
nslookup baidu.com 127.0.0.1 2>&1 | grep -A1 Name | head -2
