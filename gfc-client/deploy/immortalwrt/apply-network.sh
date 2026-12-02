#!/bin/sh
set -eu

export GFC_PLATFORM="${GFC_PLATFORM:-immortalwrt}"
export GFC_ENV_FILE="${GFC_ENV_FILE:-/gfc-client/data/gfc.env}"
export GFC_ROOT="${GFC_ROOT:-/gfc-client/app}"
export GFC_ETC="${GFC_ETC:-/gfc-client/data}"
export GFC_LIB="${GFC_LIB:-}"
for _p in "$GFC_ROOT/deploy/immortalwrt/lib-gfc-paths.sh" \
	/usr/lib/gfc-client/deploy/immortalwrt/lib-gfc-paths.sh; do
	if [ -f "$_p" ]; then . "$_p"; break; fi
done
[ "$(type gfc_migrate_layout 2>/dev/null)" = function ] && gfc_migrate_layout 2>/dev/null || true
[ "$(type gfc_resolve_lib 2>/dev/null)" = function ] && gfc_resolve_lib 2>/dev/null || true
export GFC_LIB="${GFC_LIB:-/gfc-client/data/lib}"
export GFC_LOG_DIR="${GFC_LOG_DIR:-/gfc-client/log}"

exec /usr/bin/gfc-bootstrap --apply-network
