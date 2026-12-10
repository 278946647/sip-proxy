#!/bin/sh
echo "=== before restart: ip rule ==="; ip rule show
echo "=== restart gfc-routing ==="
/etc/init.d/gfc-routing restart
sleep 3
echo "=== after restart: ip rule ==="; ip rule show
echo "=== table 2022/2023 routes ==="; ip route show table 2022 2>/dev/null; ip route show table 2023 2>/dev/null
echo "=== gfc-routing status ==="; /etc/init.d/gfc-routing status 2>&1 | head -4
echo "=== test: ping a CN IP (should still work direct) ==="; ping -c1 -W2 111.63.65.103 2>&1 | tail -2
