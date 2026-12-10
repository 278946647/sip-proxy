#!/bin/sh
set -e
chmod +x /tmp/gfc-api.new
cp /tmp/gfc-api.new /usr/bin/gfc-api
/etc/init.d/gfc-api restart
sleep 2
/etc/init.d/gfc-api status || true
echo "backend deployed"
