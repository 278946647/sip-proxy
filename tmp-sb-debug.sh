#!/bin/sh
set +eu
echo "===== sing-box version ====="
/usr/bin/sing-box version 2>&1
echo
echo "===== kernel modules related to TUN ====="
lsmod | grep -i tun
echo
echo "===== manual debug run (5 sec, root user) ====="
pkill sing-box 2>/dev/null; sleep 1
/usr/bin/sing-box run -c /etc/gfc-client/sing-box.json --log-level debug 2>&1 > /tmp/sb-debug.log &
sb_pid=$!
for i in 1 2 3 4 5 6 7 8 9 10; do
    sleep 1
    if ! kill -0 $sb_pid 2>/dev/null; then
        echo "sing-box exited after ${i}s"
        break
    fi
done
kill $sb_pid 2>/dev/null
wait $sb_pid 2>/dev/null
echo "--- debug log ---"
cat /tmp/sb-debug.log | grep -iE "tun|fatal|error|warn|create|gvisor|gfo" | head -30
echo "--- full debug log tail ---"
tail -40 /tmp/sb-debug.log
echo
echo "===== gfctun status ====="
ip link show gfctun 2>&1
echo
echo "===== restart via procd ====="
/etc/init.d/gfc-sing-box restart 2>&1
sleep 3
echo "--- status ---"
/etc/init.d/gfc-sing-box status 2>&1
echo "--- gfctun ---"
ip link show gfctun 2>&1
