#!/bin/sh
echo "=== now ==="; date
echo "=== awg handshake (watch recency) ==="; awg show awg0 latest-handshakes 2>/dev/null
echo "=== endpoint reachability ==="; ping -c2 -W2 103.78.41.15 2>&1 | tail -3
echo "=== udp 51820 to fwd node ==="; nc -uz -w3 103.78.41.15 51820 2>&1; echo "nc_exit=$?"
echo "=== routes to fwd tunnel net ==="; ip route get 10.66.0.1 2>&1
echo "=== routing-mode / dataplane-mode ==="; cat /gfc-client/data/routing-mode.json; cat /gfc-client/data/dataplane-mode.json
echo "=== sing-box outbounds ==="; jsonfilter -i /etc/gfc-client/sing-box.json -e '@.outbounds[*].tag' -e '@.outbounds[*].type' 2>/dev/null
echo "=== try curl through sing-box proxy (if any) ==="
ls /gfc-client/data/*.json | head
echo "=== gfc-routing service ==="; /etc/init.d/gfc-routing status 2>&1 | head -6
