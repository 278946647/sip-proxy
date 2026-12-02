#!/bin/sh
set +eu

echo "===== FULL gfc-sing-box init.d ====="
cat /etc/init.d/gfc-sing-box
echo
echo "===== MANUAL SING-BOX RUN FOR VERBOSE ====="
echo "(will run for 5 sec then kill — watch for TUN errors)"
timeout 5 /usr/bin/sing-box run -c /etc/gfc-client/sing-box.json 2>&1 || echo "EXIT_CODE=$?"
echo
echo "===== gfctun after manual run ====="
ip link show gfctun 2>&1
echo
echo "===== netstat after manual run ====="
netstat -tlnp 2>/dev/null | grep -E "sing|9090|2080|inbound"
echo
echo "===== sing-box current process cmdline ====="
ps | grep sing-box | grep -v grep
echo
echo "===== kill existing + restart fresh ====="
pkill -9 sing-box 2>/dev/null; sleep 1
/etc/init.d/gfc-sing-box start 2>&1
sleep 3
echo "--- status ---"
/etc/init.d/gfc-sing-box status 2>&1
echo "--- ps ---"
ps | grep sing-box | grep -v grep
echo "--- gfctun ---"
ip link show gfctun 2>&1
echo "--- sing-box logread verbose ---"
logread | grep -i sing-box | tail -20
