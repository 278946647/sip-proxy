#!/bin/sh
B=http://127.0.0.1:8080/api/v1
TOKEN=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
echo "token_len=${#TOKEN}"
AUTH="Authorization: Bearer $TOKEN"
echo "=== routing-table flat ==="
curl -s -H "$AUTH" $B/network/routing-table | head -c 600
echo
echo "=== create iface test0 ==="
curl -s -H "$AUTH" -H 'Content-Type: application/json' -X PUT $B/network/interface -d '{"name":"test0","create":true,"proto":"none","confirm_timeout_sec":60}'
echo
uci show network.test0 2>/dev/null | head -3
echo "=== rollback ==="
curl -s -H "$AUTH" -H 'Content-Type: application/json' -X POST $B/network/interface/rollback -d '{}'
echo
sleep 3
echo "=== after rollback ==="
uci show network.test0 2>/dev/null | head -3
echo "(empty means removed)"
