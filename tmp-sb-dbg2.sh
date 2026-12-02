#!/bin/sh
set +eu

# 1) enable debug log in config
echo "===== temp enable debug log ====="
cp /gfc-client/data/sing-box.json /gfc-client/data/sing-box.json.bak
sed -i 's/"level": "error"/"level": "debug"/' /gfc-client/data/sing-box.json
grep level /gfc-client/data/sing-box.json

# 2) kill old processes
pkill sing-box 2>/dev/null; sleep 1

# 3) run manual as root (bypass singbox user cap issue) — capture full output
echo "===== root-run sing-box debug ====="
/usr/bin/sing-box run -c /gfc-client/data/sing-box.json 2>&1 > /tmp/sb-debug.log &
sb_pid=$!
for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
    sleep 1
    if ! kill -0 $sb_pid 2>/dev/null; then
        echo "sing-box exited after ${i}s"
        break
    fi
    ip link show gfctun >/dev/null 2>&1 && { echo "gfctun appeared at ${i}s"; break; }
done
kill $sb_pid 2>/dev/null 2>&1 || true
wait $sb_pid 2>/dev/null || true

echo
echo "===== debug log ====="
cat /tmp/sb-debug.log | head -60

# 4) restore config
cp /gfc-client/data/sing-box.json.bak /gfc-client/data/sing-box.json
rm /gfc-client/data/sing-box.json.bak

# 5) procd start
echo
echo "===== procd start ====="
/etc/init.d/gfc-sing-box start 2>&1
sleep 3
echo "status: $(/etc/init.d/gfc-sing-box status 2>&1)"
ip link show gfctun 2>&1
