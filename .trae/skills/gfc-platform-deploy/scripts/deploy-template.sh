#!/bin/bash
# Template: build + redeploy changed api/web on the test server.
# Usage: scp this to /tmp/gfc-deploy.sh, then
#   ssh ... "SUDO_ASKPASS=/tmp/.gfc_ap sudo -A bash /tmp/gfc-deploy.sh"
# Set BUILD_WEB=1 when web-ui changed; default rebuilds api only.
set -e
LOG=/tmp/gfc-deploy.log
: > "$LOG"
exec >> "$LOG" 2>&1
echo "=== deploy start ==="
date
cd /opt/sip-proxy
tar -xzf /tmp/gfc-deploy.tgz -C /opt/sip-proxy   # archive carries gfc-platform/ prefix; no --strip-components
echo "=== extracted ==="
cd /opt/sip-proxy/gfc-platform
if [ "${BUILD_WEB:-0}" = "1" ]; then
  echo "=== build api + web ==="
  /usr/local/bin/gfc-compose build api web
else
  echo "=== build api only ==="
  /usr/local/bin/gfc-compose build api
fi
echo "=== up -d ==="
/usr/local/bin/gfc-compose up -d
echo "=== wait healthz ==="
ok=0
for i in $(seq 1 40); do
  if curl -fsS --connect-timeout 2 http://127.0.0.1:8181/healthz >/dev/null 2>&1; then
    echo "HEALTHZ OK"
    ok=1
    break
  fi
  sleep 3
done
[ $ok -eq 0 ] && echo "HEALTHZ TIMEOUT"
echo "=== deploy done ==="
date
