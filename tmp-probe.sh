#!/bin/sh
set +eu
echo "=== sing-box processes ==="
ps | grep sing-box | grep -v grep
echo "=== PID via pgrep ==="
pid=$(pidof sing-box 2>/dev/null)
echo "PID=$pid"
echo "=== REAL cmdline from /proc ==="
[ -n "$pid" ] && cat /proc/$pid/cmdline | tr '\0' ' '
echo
echo "=== config files ==="
ls -la /etc/gfc-client/sing-box.* 2>/dev/null
ls -la /gfc-client/data/sing-box.* 2>/dev/null
echo "=== gfctun ==="
ip link show gfctun 2>&1
echo "=== sing-box recent log (post-recovery) ==="
logread | grep sing-box | grep -v "permission denied" | tail -10
