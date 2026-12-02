#!/bin/sh
set +eu

# 1) verify singbox user CANNOT run sing-box
echo "===== can singbox user run sing-box? ====="
pkill sing-box 2>/dev/null; sleep 1
# Use runuser or su-equivalent — try procd-run or direct capsh
# OpenWrt may have runuser from util-linux
which runuser 2>/dev/null && runuser -u singbox -- /usr/bin/sing-box run -c /etc/gfc-client/sing-box.json 2>&1 &
sb_pid=$!
sleep 3
ip link show gfctun 2>&1
kill $sb_pid 2>/dev/null || true
echo

# 2) Read current procd service file for sing-box
echo "===== current gfc-sing-box init.d key lines ====="
grep -E "user|procd_set_param" /etc/init.d/gfc-sing-box
echo

# 3) Fix: change user from singbox to root in init.d procd
echo "===== FIX: patch init.d to run as root ====="
cp /etc/init.d/gfc-sing-box /etc/init.d/gfc-sing-box.bak
# Remove the procd_set_param user line
sed -i '/procd_set_param user/d' /etc/init.d/gfc-sing-box
echo "After patch:"
grep -E "user|procd_set_param" /etc/init.d/gfc-sing-box

# 4) Also need to ensure sing-box.json perms allow root to read (it does — root owns it)
echo
echo "===== start ====="
/etc/init.d/gfc-sing-box start 2>&1
sleep 3
echo "status: $(/etc/init.d/gfc-sing-box status 2>&1)"
echo "gfctun: $(ip link show gfctun 2>&1 | head -2)"
echo "ps: $(ps | grep sing-box | grep -v grep | awk '{print $1, $2, $NF}')"
echo "logread:"
logread | grep sing-box | grep -v "permission denied" | tail -5
