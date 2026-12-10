#!/bin/sh
B=http://127.0.0.1:8080/api/v1
T=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
A="Authorization: Bearer $T"
echo "=== PUT /network/dhcp/iface (explicit payload) ==="
curl -s -X PUT -H "$A" -H 'Content-Type: application/json' \
  -d '{"name":"lan","enabled":true,"gateway":"192.168.68.1","start":"192.168.68.100","end":"192.168.68.239","leaseTime":"12h","dns":"192.168.68.1","domain":"lan"}' \
  "$B/network/dhcp/iface"; echo
sleep 2
echo "=== GET after save ==="
curl -s -H "$A" "$B/network/dhcp/iface?name=lan"; echo
echo "=== ip rule (must survive) ==="
ip rule show | grep -E 'fwmark|lookup 2022' || echo MISSING
echo "=== uci show dhcp.lan ==="
uci show dhcp.lan | grep -E 'start|limit|leasetime|dhcp_option|ignore'
echo "=== dnsmasq running ==="
/etc/init.d/dnsmasq status 2>&1 | head -2
echo "=== disable test ==="
curl -s -X PUT -H "$A" -H 'Content-Type: application/json' \
  -d '{"name":"lan","enabled":false}' "$B/network/dhcp/iface"; echo
uci show dhcp.lan | grep -E 'ignore' || echo "(no ignore)"
echo "=== re-enable (restore) ==="
curl -s -X PUT -H "$A" -H 'Content-Type: application/json' \
  -d '{"name":"lan","enabled":true,"gateway":"192.168.68.1","start":"192.168.68.100","end":"192.168.68.249","leaseTime":"12h","dns":"192.168.68.1","domain":""}' \
  "$B/network/dhcp/iface"; echo
uci show dhcp.lan | grep -E 'start|limit|ignore'; echo "(no ignore = enabled)"
