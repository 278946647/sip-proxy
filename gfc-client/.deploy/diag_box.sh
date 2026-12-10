#!/bin/sh
echo "=== gfc-api status ==="
/etc/init.d/gfc-api status 2>&1 | head -5
echo "=== gfc-api recent log ==="
tail -40 /gfc-client/data/logs/gfc-api.log 2>/dev/null || logread -l 60 | grep -i gfc
echo "=== pending iface (network guard) ==="
cat /gfc-client/data/pending_iface.json 2>/dev/null || echo "(none)"
echo "=== awg0 gfctun interfaces ==="
ip -br link show | grep -E "awg|gfc|tun|wg"
echo "=== awg0 addr ==="
ip -4 addr show awg0 2>/dev/null | head -4
ip -4 addr show gfctun 2>/dev/null | head -4
echo "=== routes via tunnel ==="
ip route | grep -E "awg|gfc|tun" | head -20
echo "=== sing-box / wg process ==="
ps w | grep -E "sing-box|wireguard|wg-quick|awg|gfc" | grep -v grep | head
echo "=== default route ==="
ip route | head -6
echo "=== LAN bridge ports ==="
brctl show 2>/dev/null || bridge link
