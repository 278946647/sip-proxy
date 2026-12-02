#!/bin/sh
set +eu
echo "===== DROPBEAR SSH KEY PATH ====="
cat /etc/dropbear/authorized_keys 2>/dev/null
echo
echo "===== GFC ENV (all) ====="
cat /gfc-client/data/gfc.env
echo
echo "===== SYMLINKS ====="
ls -la /etc/gfc-client /usr/lib/gfc-client /gfc-client/log /gfc-client/run 2>&1
echo
echo "===== SING-BOX ====="
/etc/init.d/gfc-sing-box status 2>&1
ls -la /gfc-client/data/sing-box.json 2>&1
ls -la /usr/bin/sing-box 2>/dev/null
grep "^singbox:" /etc/passwd /etc/group 2>/dev/null
/usr/bin/getcap /usr/bin/sing-box 2>/dev/null || echo "NO_CAPS"
echo "--- sing-box recent logs ---"
logread | grep -i sing-box | tail -10
echo "--- try manual start ---"
/etc/init.d/gfc-sing-box start 2>&1 || echo "START_FAILED"
sleep 3
echo "--- status after start ---"
/etc/init.d/gfc-sing-box status 2>&1
echo "--- ps sing-box ---"
ps | grep -i sing-box | grep -v grep
echo
echo "===== SERVICES ====="
for svc in gfc-api gfc-agent gfc-unbound gfc-routing; do
    echo -n "$svc: "
    /etc/init.d/$svc status 2>&1
done
echo
echo "===== VERSION + HEALTH ====="
cat /gfc-client/app/VERSION 2>/dev/null
curl -sf http://127.0.0.1:8080/api/v1/health 2>&1 && echo ""
