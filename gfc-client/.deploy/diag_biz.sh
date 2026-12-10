#!/bin/sh
echo "=== sing-box inbounds (listen) ==="; jsonfilter -i /etc/gfc-client/sing-box.json -e '@.inbounds[*].listen' -e '@.inbounds[*].listen_port' -e '@.inbounds[*].type' 2>/dev/null
echo "=== sing-box listening ports ==="; netstat -lnp 2>/dev/null | grep sing-box | head
echo "=== unbound / dns ==="; netstat -lnp 2>/dev/null | grep -E ':53 ' | head
echo "=== test DNS through box resolver ==="; nslookup baidu.com 127.0.0.1 2>&1 | head -6
echo "=== test direct curl to proxy server ==="; curl -s -o /dev/null -w "direct_8443_http_code=%{http_code} time=%{time_total}\n" --max-time 6 https://103.78.41.15:8443 2>&1 | tail -1
echo "=== test via local proxy (mixed) if 7890/7891 ==="
for p in 7890 7891 1080 2080; do
  code=$(curl -s -o /dev/null -w "%{http_code}" --max-time 6 -x http://127.0.0.1:$p https://www.gstatic.com/generate_204 2>/dev/null)
  echo "proxy_port=$p generate204=$code"
done
echo "=== iptables/nft redirect (transparent) ==="; nft list ruleset 2>/dev/null | grep -iE 'redirect|tproxy|dport 53|dport 80|dport 443' | head -15
echo "=== agent: did it reconcile routes? check last route-apply ==="; logread | grep -iE "gfc-agent|apply.*route|route.*apply|network restart" | tail -15
