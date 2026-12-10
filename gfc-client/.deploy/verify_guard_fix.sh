#!/bin/sh
set -e
B=http://127.0.0.1:8080/api/v1
TOKEN=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
AUTH="Authorization: Bearer $TOKEN"
echo "=== ip rule BEFORE test ==="; ip rule show | grep -E 'fwmark|lookup 2022' || echo "(missing!)"
echo "=== create test0 (triggers reload) ==="
curl -s -H "$AUTH" -H 'Content-Type: application/json' -X PUT $B/network/interface -d '{"name":"test0","create":true,"proto":"none","confirm_timeout_sec":60}'
echo; sleep 8
echo "=== ip rule after create (reload ran) ==="; ip rule show | grep -E 'fwmark|lookup 2022' || echo "(MISSING after apply!)"
echo "=== rollback (triggers restoreSnapshot reload) ==="
curl -s -H "$AUTH" -H 'Content-Type: application/json' -X POST $B/network/interface/rollback -d '{}'
echo; sleep 8
echo "=== ip rule AFTER rollback (the fix point) ==="; ip rule show | grep -E 'fwmark|lookup 2022' || echo "(MISSING after rollback!)"
echo "=== test0 removed? ==="; uci show network.test0 2>/dev/null && echo "STILL EXISTS" || echo "removed ok"
echo "=== quick biz check: DNS still resolves ==="; nslookup baidu.com 127.0.0.1 2>&1 | grep -A1 Name | head -2
