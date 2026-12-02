#!/bin/sh
set +eu
echo "===== sing-box REAL cmdline from /proc ====="
pid=$(ps | grep sing-box | grep -v grep | awk '{print $2}')
echo "PID=$pid"
[ -n "$pid" ] && cat /proc/$pid/cmdline | tr '\0' ' ' && echo ""
echo
echo "===== both .json and .js exist? ====="
ls -la /gfc-client/data/sing-box.* 2>/dev/null
ls -la /etc/gfc-client/sing-box.* 2>/dev/null
echo
echo "===== gfctun link ====="
ip link show gfctun 2>&1
echo
echo "===== manual verbose run ====="
# Kill old one first
pkill -9 sing-box 2>/dev/null; sleep 1
echo "--- run as root with debug log ---"
/usr/bin/sing-box run -c /etc/gfc-client/sing-box.json --log-level debug 2>&1 &
sb_pid=$!
sleep 5
echo "--- after 5s ---"
ip link show gfctun 2>&1
netstat -tlnp 2>/dev/null | grep sing-box
ps | grep sing-box | grep -v grep
kill $sb_pid 2>/dev/null
echo
echo "===== final status ====="
/etc/init.d/gfc-sing-box start 2>&1
sleep 3
/etc/init.d/gfc-sing-box status 2>&1
