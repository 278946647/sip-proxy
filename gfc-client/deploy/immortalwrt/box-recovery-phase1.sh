#!/bin/sh
# Emergency recovery for GFC box Phase-1 migration that got stuck mid-way.
# Run ON THE BOX via SSH:  ssh -p 212 root@<BOX_IP>
# Does NOT write this password anywhere. Just paste the whole thing once.

set -eu

RED='\033[31m'; GRN='\033[32m'; YLW='\033[33m'; RST='\033[0m'
say()  { printf "${GRN}==> $*${RST}\n"; }
warn() { printf "${YLW}!  $*${RST}\n"; }
fail() { printf "${RED}X  $*${RST}\n"; }

# ---------- Step 0: stop services ----------
say "stop all gfc services"
/etc/init.d/gfc-sing-box  stop 2>/dev/null || true
/etc/init.d/gfc-unbound   stop 2>/dev/null || true
/etc/init.d/gfc-routing   stop 2>/dev/null || true
/etc/init.d/gfc-api       stop 2>/dev/null || true
/etc/init.d/gfc-agent     stop 2>/dev/null || true
pkill -9 sing-box  gfc-api  gfc-agent  gfc-bootstrap 2>/dev/null || true
sleep 3

# ---------- Step 1: migration ----------
say "migrate legacy /etc/gfc-client + /usr/lib/gfc-client into /gfc-client"

LEGACY_ETC=
LEGACY_LIB=

# 1a) merge + rename /etc/gfc-client real dir (if any)
if [ -d /etc/gfc-client ] && [ ! -L /etc/gfc-client ]; then
    # copy all real contents into /gfc-client/data first — safer than mv
    mkdir -p /gfc-client/data
    cp -a /etc/gfc-client/. /gfc-client/data/ 2>/dev/null || true
    LEGACY_ETC="/etc/gfc-client.legacy.$(date +%s)"
    mv /etc/gfc-client "$LEGACY_ETC" 2>/dev/null || rm -rf /etc/gfc-client || true
    warn "renamed /etc/gfc-client → $LEGACY_ETC (copied to /gfc-client/data)"
fi
ln -sfn /gfc-client/data /etc/gfc-client

# 1b) rename /usr/lib/gfc-client real dir (if any)
if [ -d /usr/lib/gfc-client ] && [ ! -L /usr/lib/gfc-client ]; then
    LEGACY_LIB="/usr/lib/gfc-client.legacy.$(date +%s)"
    mv /usr/lib/gfc-client "$LEGACY_LIB" 2>/dev/null || rm -rf /usr/lib/gfc-client || true
    warn "renamed /usr/lib/gfc-client → $LEGACY_LIB"
fi
ln -sfn /gfc-client/app /usr/lib/gfc-client

# 1c) log + run symlinks
mkdir -p /tmp/gfc /tmp/gfc-log
ln -sfn /tmp/gfc-log /gfc-client/log
ln -sfn /tmp/gfc     /gfc-client/run

# ---------- Step 2: env merge ----------
say "merge gfc.env — keep device-custom keys (WAN_IFACE, SSH_PORT, tokens...), update paths"
ENV=/gfc-client/data/gfc.env
if [ -n "$LEGACY_ETC" ] && [ -f "$LEGACY_ETC/gfc.env" ]; then
    cp "$LEGACY_ETC/gfc.env" "$ENV"
    warn "restored gfc.env from legacy backup (device custom keys preserved)"
fi
sed -i 's|^GFC_ROOT=.*|GFC_ROOT=/gfc-client/app|'     "$ENV"
sed -i 's|^GFC_ETC=.*|GFC_ETC=/gfc-client/data|'     "$ENV"
sed -i 's|^GFC_LIB=.*|GFC_LIB=/gfc-client/data/lib|'  "$ENV"
sed -i 's|^GFC_LOG_DIR=.*|GFC_LOG_DIR=/gfc-client/log|' "$ENV"
[ -f "$ENV" ] && grep -q '^GFC_PLATFORM=' "$ENV" || echo 'GFC_PLATFORM=immortalwrt' >>"$ENV"

# ---------- Step 3: migrate state/lib ----------
say "migrate state / rules / dns-lists / db into data/lib"
mkdir -p /gfc-client/data/lib/state /gfc-client/data/lib/rules \
         /gfc-client/data/lib/dns-lists /gfc-client/data/lib/backups
if [ -n "$LEGACY_ETC" ]; then
    if [ -d "$LEGACY_ETC/lib" ]; then
        # pick only the dirs / files we own, leave anything else alone
        for sub in state rules dns-lists backups; do
            [ -d "$LEGACY_ETC/lib/$sub" ] || continue
            if [ -z "$(ls -A /gfc-client/data/lib/$sub 2>/dev/null)" ]; then
                cp -a "$LEGACY_ETC/lib/$sub"/. /gfc-client/data/lib/$sub/ 2>/dev/null || true
            fi
        done
        for f in gfc-client.db status.json; do
            [ -f "$LEGACY_ETC/lib/$f" ] && [ ! -f "/gfc-client/data/lib/$f" ] \
                && cp -a "$LEGACY_ETC/lib/$f" /gfc-client/data/lib/ || true
        done
    fi
fi

# ---------- Step 4: permissions ----------
say "fix permissions so singbox / unbound users can read data"
chmod 755 /gfc-client /gfc-client/data 2>/dev/null || true
[ -f /gfc-client/data/sing-box.json ] && {
    chown root:singbox /gfc-client/data/sing-box.json 2>/dev/null || true
    chmod 640 /gfc-client/data/sing-box.json 2>/dev/null || true
}
mkdir -p /etc/unbound/conf.d /var/lib/unbound /var/log/unbound 2>/dev/null || true
chown -R unbound:unbound /etc/unbound /var/lib/unbound /var/log/unbound 2>/dev/null || true

# ---------- Step 5: bootstrap reapply ----------
say "reapply dataplane config via gfc-bootstrap"
GFC_PLATFORM=immortalwrt \
GFC_ROOT=/gfc-client/app \
GFC_ETC=/gfc-client/data \
GFC_LIB=/gfc-client/data/lib \
GFC_LOG_DIR=/gfc-client/log \
/usr/bin/gfc-bootstrap --reapply 2>&1 | tail -20 || warn "bootstrap failed (non-fatal — retry after services up)"

# ---------- Step 6: start ----------
say "restart services"
/etc/init.d/gfc-routing   restart 2>/dev/null || true
/etc/init.d/gfc-unbound   restart 2>/dev/null || true
/etc/init.d/gfc-sing-box  restart 2>/dev/null || true
/etc/init.d/gfc-api       restart 2>/dev/null || true
/etc/init.d/gfc-agent     restart 2>/dev/null || true
sleep 4

# ---------- Step 7: verify ----------
say "verify"
echo "--- symlinks (should start with l) ---"
ls -la /etc/gfc-client /usr/lib/gfc-client /gfc-client/log /gfc-client/run 2>&1 | grep -E "^[l-]" || fail "some symlinks missing"
echo "--- VERSION ---"
cat /gfc-client/app/VERSION 2>&1
echo "--- gfc.env head ---"
head -6 /gfc-client/data/gfc.env 2>&1
echo "--- lib/state ---"
ls /gfc-client/data/lib/state/ 2>&1
echo "--- sing-box status ---"
/etc/init.d/gfc-sing-box status 2>&1
echo "--- api health ---"
curl -sf http://127.0.0.1:8080/api/v1/health 2>&1 && echo "" || fail "gfc-api not reachable"
echo "--- sing-box recent log ---"
logread | grep -i sing-box | tail -5
echo ""
if /etc/init.d/gfc-sing-box running 2>/dev/null; then
    echo "${GRN}ALL GREEN${RST}"
else
    warn "sing-box still not running — check log above"
fi
