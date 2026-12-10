#!/bin/sh
B=http://127.0.0.1:8080/api/v1
T=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
curl -s -X PUT -H "Authorization: Bearer $T" -H 'Content-Type: application/json' -d '{"routes":[]}' $B/network/routes
echo
sleep 8
echo "--- ip rule ---"
ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
echo "--- routes now ---"
curl -s -H "Authorization: Bearer $T" $B/network/routes
echo
