#!/bin/sh
set +eu

echo "===== gfc-routing debug ====="
echo "--- config ---"
cat /etc/config/gfc-routing 2>/dev/null
echo
echo "--- procd service file ---"
ls -la /etc/init.d/gfc-routing 2>/dev/null
echo
echo "--- routing script exist? ---"
ls -la /gfc-client/app/deploy/immortalwrt/gfc-routing.sh 2>&1
echo
echo "--- routing debug info ---"
/etc/init.d/gfc-routing 2>&1 | head -5 || echo "no output"
echo
echo "--- start routing ---"
/etc/init.d/gfc-routing start 2>&1
sleep 2
echo "--- status after start ---"
/etc/init.d/gfc-routing status 2>&1
echo
echo "--- routing.logread ---"
logread | grep -i "routing\|nft" | tail -10
echo
echo "--- nft ruleset (first 20 lines) ---"
nft list ruleset 2>/dev/null | head -20
echo
echo "--- nft 212 port ---"
nft list ruleset 2>/dev/null | grep -n "212\|ssh"
echo
echo "--- sing-box listen ports ---"
netstat -tlnp 2>/dev/null | grep sing-box || ss -tlnp | grep sing-box
echo
echo "--- sing-box tun iface ---"
ip link show gfctun 2>&1
echo
echo "===== final summary ====="
for svc in gfc-api gfc-agent gfc-unbound gfc-sing-box gfc-routing; do
    echo -n "$svc: "
    /etc/init.d/$svc status 2>&1
done
echo
curl -sf http://127.0.0.1:8080/api/v1/health 2>&1 && echo ""
