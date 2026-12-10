#!/bin/sh
echo "=== ip rule (policy routing) ==="; ip rule show
echo "=== ip route show table all (tun related) ==="; ip route show table all 2>/dev/null | grep -iE "gfctun|awg0|mark|100|200|0x" | head -20
echo "=== nft ruleset (mangle/tproxy/mark) ==="; nft list ruleset 2>/dev/null | grep -iE 'mark|tproxy|meta l4proto|tcp dport|udp dport|chain|table' | head -40
echo "=== gfctun up? ==="; ip -br link show gfctun; ip addr show gfctun | head -3
echo "=== gfc-routing init script ==="; sed -n '1,60p' /etc/init.d/gfc-routing 2>/dev/null
echo "=== gfc-api endpoints for dataplane apply ==="; ls /etc/gfc-client/
