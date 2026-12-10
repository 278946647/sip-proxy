#!/bin/sh
# 部署 P1/P2/P3：后端 + 前端 + 多LAN版 gfc-routing，失败自动回滚脚本
set -e
cp /etc/init.d/gfc-routing /etc/init.d/gfc-routing.p123bak
cp /tmp/gfc-routing.new /etc/init.d/gfc-routing
chmod +x /etc/init.d/gfc-routing
chmod +x /tmp/gfc-api.new
cp /tmp/gfc-api.new /usr/bin/gfc-api
rm -rf /gfc-client/app/web/*
tar -xzf /tmp/web-dist.tgz -C /gfc-client/app/web/
/etc/init.d/gfc-api restart
sleep 2
/etc/init.d/gfc-routing restart || true
sleep 2
if ! ip rule show | grep -q 'fwmark 0x2023'; then
  echo "!!! 策略路由丢失，回滚 gfc-routing 脚本"
  cp /etc/init.d/gfc-routing.p123bak /etc/init.d/gfc-routing
  chmod +x /etc/init.d/gfc-routing
  /etc/init.d/gfc-routing restart || true
  sleep 2
  ip rule show | grep -E 'fwmark|lookup 2022' || echo "ROLLBACK_STILL_BROKEN"
  exit 1
fi
echo "=== ip rule ==="
ip rule show | grep -E 'fwmark|lookup 2022'
echo "=== nft gfc sets ==="
nft list table inet gfc 2>/dev/null | grep -E 'iifname \{|saddr \{' | head -12
echo "=== gfc_fw tables ==="
nft list tables 2>/dev/null | grep gfc_fw || echo "(none yet)"
echo "=== dns ==="
nslookup baidu.com 127.0.0.1 2>&1 | grep -A1 Name | head -2
echo "=== api ==="
/etc/init.d/gfc-api status 2>&1 | head -2
