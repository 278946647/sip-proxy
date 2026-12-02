#!/bin/sh
# Round 2: fix leftover /gfc-client/log real-dir and debug sing-box.

set -eu
RED='\033[31m'; GRN='\033[32m'; YLW='\033[33m'; RST='\033[0m'
say()  { printf "${GRN}==> $*${RST}\n"; }
warn() { printf "${YLW}!  $*${RST}\n"; }

# ===== 1) fix /gfc-client/log → real dir must go =====
say "fix /gfc-client/log: real dir owned by unbound must become symlink"
if [ -d /gfc-client/log ] && [ ! -L /gfc-client/log ]; then
    # capture content before destroying (might contain unbound.log / gfc-log symlink inside)
    cp -a /gfc-client/log /gfc-client/log.bak 2>/dev/null || true
    rm -rf /gfc-client/log
fi
mkdir -p /tmp/gfc-log
ln -sfn /tmp/gfc-log /gfc-client/log
[ -d /gfc-client/log.bak ] && cp -a /gfc-client/log.bak/unbound.log /tmp/gfc-log/ 2>/dev/null
rm -rf /gfc-client/log.bak 2>/dev/null || true
ls -la /gfc-client/log
readlink /gfc-client/log
say "/gfc-client/log is now a symlink to /tmp/gfc-log"

# ===== 2) fix permissions (755 so singbox/unbound can traverse) =====
chmod 755 /gfc-client /gfc-client/data
ls -ld /gfc-client /gfc-client/data

# ===== 3) sing-box debug =====
say "sing-box debug"
echo "--- status ---"; /etc/init.d/gfc-sing-box status || true
echo "--- last 10 sing-box logread lines ---"
logread | grep -i sing-box | tail -10
echo "--- sing-box.json first 3 lines + owner + mode ---"
ls -la /gfc-client/data/sing-box.json
head -3 /gfc-client/data/sing-box.json 2>/dev/null
echo "--- verify sing-box user/group exist ---"
grep -E "^singbox:" /etc/group /etc/passwd 2>/dev/null || warn "singbox user missing — ensure_singbox_user not run"
echo "--- sing-box binary + capabilities ---"
ls -la /usr/bin/sing-box 2>/dev/null
/usr/bin/getcap /usr/bin/sing-box 2>/dev/null || warn "getcap missing or no caps"
echo "--- try manual start ---"
/etc/init.d/gfc-sing-box start 2>&1 || true
sleep 3
echo "--- status after start ---"
/etc/init.d/gfc-sing-box status || true
echo "--- sing-box log after start ---"
logread | grep -i sing-box | tail -5
echo "--- ps ---"
ps | grep -i sing-box | grep -v grep

# ===== 4) ssh firewall check =====
say "SSH firewall sanity — make sure port 212 is allowed"
echo "--- current nft ruleset (first 30 lines) ---"
nft list ruleset 2>/dev/null | head -30
echo "--- check if port 212 is allowed anywhere ---"
nft list ruleset 2>/dev/null | grep -n "212" || warn "212 not found in nft rules — SSH may be blocked after routing restart"
