#!/bin/sh
set -e
# backend
chmod +x /tmp/gfc-api.new
cp /tmp/gfc-api.new /usr/bin/gfc-api
/etc/init.d/gfc-api restart
sleep 2
# frontend
rm -rf /gfc-client/app/web/*
tar -xzf /tmp/web-dist.tgz -C /gfc-client/app/web/
echo "deployed backend+frontend"
/etc/init.d/gfc-api status || true
