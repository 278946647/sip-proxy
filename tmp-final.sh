#!/bin/sh
set +eu

echo "===== hotplug gfc-tun (apply deferred policy route) ====="
ls -la /etc/hotplug.d/net/99-gfc-tun 2>&1
GFC_ROOT=/gfc-client/app ash /etc/hotplug.d/net/99-gfc-tun gfctun 2>&1
echo

echo "===== final comprehensive status ====="
echo "--- all services ---"
for svc in gfc-api gfc-agent gfc-unbound gfc-sing-box gfc-routing; do
    echo -n "$svc: "
    /etc/init.d/$svc status 2>&1
done
echo
echo "--- ps ---"
ps | grep -E "gfc-|sing-box|unbound" | grep -v grep | awk '{print $1, $2, $10, $11}'
echo
echo "--- interfaces ---"
ip link show gfctun 2>&1
ip link show awg0 2>&1
echo
echo "--- nft ruleset (first 30 lines) ---"
nft list ruleset 2>/dev/null | head -30
echo
echo "--- nft routing table rules (table 2022) ---"
ip rule list 2>&1
ip route show table 2022 2>&1
echo
echo "--- API health ---"
curl -sf http://127.0.0.1:8080/api/v1/health 2>&1 && echo ""
echo
echo "--- API version ---"
curl -sf http://127.0.0.1:8080/api/v1/version 2>&1 && echo ""
echo
echo "--- API status overview ---"
curl -sf http://127.0.0.1:8080/api/v1/status/overview 2>&1 | head -c 600 && echo ""
echo
echo "--- LuCI URL check ---"
curl -sf -o /dev/null -w "HTTP %{http_code}\n" http://127.0.0.1/ 2>&1
echo
echo "=== ALL CHECKS DONE ==="
