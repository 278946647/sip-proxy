#!/bin/sh
echo "=== full ip route ==="; ip route
echo "=== sing-box proxy outbound server ==="; grep -A3 -iE '"server"|"server_port"|"type": "vless"|"type": "hysteria' /etc/gfc-client/sing-box.json | head -40
echo "=== network-routes.json (persistent store) ==="; cat /gfc-client/data/network-routes.json
echo "=== network-roles.json ==="; cat /gfc-client/data/network-roles.json
echo "=== activation.b32 ==="; cat /gfc-client/data/activation.b32
echo "=== agent env ==="; cat /gfc-client/data/gfc.env 2>/dev/null | grep -iE "proxy|server|node|fwd|tunnel|endpoint|ip" 
echo "=== recent agent log about route/awg ==="; logread -l 200 | grep -iE "awg0|route|10.66|handshake|tunnel" | tail -25
