#!/bin/sh
set +eu
echo "===== sing-box config ====="
cat /gfc-client/data/sing-box.json
echo
echo "===== gfc-client.db head (first 200 chars) ====="
sqlite3 /gfc-client/data/lib/gfc-client.db .tables 2>/dev/null || echo "sqlite3 not available"
ls -la /gfc-client/data/lib/gfc-client.db
echo
echo "===== client_state.json ====="
cat /gfc-client/data/lib/state/client_state.json
echo
echo "===== config_bundle.json (first 500 chars) ====="
head -c 500 /gfc-client/data/lib/state/config_bundle.json
echo
echo
echo "===== sing-box capabilities check ====="
ls -la /usr/bin/sing-box
# OpenWrt busybox getcap may not exist — try extended attrs
which getcap 2>/dev/null || echo "no getcap binary"
# Try LD_PRELOAD cap wrapper
getcap /usr/bin/sing-box 2>&1 || echo "getcap failed"
# Try capsh if installed
which capsh 2>/dev/null && capsh --print 2>&1 | head -10
echo
echo "===== sing-box run as singbox user debug ====="
# Try running manually to see full error output
su -s /bin/sh singbox -c "ls -la /dev/net/tun 2>&1"
ls -la /dev/net/tun 2>/dev/null || echo "no /dev/net/tun"
echo
echo "===== sing-box start command from init.d ====="
grep -A5 "start_service" /etc/init.d/gfc-sing-box 2>/dev/null || cat /etc/init.d/gfc-sing-box 2>/dev/null | head -30
