#!/usr/bin/env bash
# Build Vue3 web UI -> web/dist + web-static/
#
# 增量构建：先对前端源码算一个哈希，与上次成功的构建比对。
#   - 源码未变、web/dist 完好 → 直接跳过（毫秒级），可用于每次打包前无脑调用
#   - 源码有变 / dist 缺失 / GFC_FORCE_WEB=1 → 真正执行 npm build
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
STAMP="$ROOT/web/.gfc-web-stamp"
# 权威的"dist 是否与当前源码匹配"标记必须住在 dist 内部，不能是 dist 外的旁挂文件。
# 旁挂 stamp（.gfc-web-stamp）可能与 dist 脱节：某次构建 stamp 写了、dist 却没真更新，
# 之后每次打包都会命中 skip、把陈旧管理台静默装进固件（v2.2.2 / v2.3.0-r3 均踩此坑）。
# dist 内部的标记与 dist 同生共灭，不可能比它描述的产物更新。
DIST_STAMP="$ROOT/web/dist/.gfc-build-hash"

# 参与哈希的输入：web/src 下全部文件 + 构建配置文件。
# 注意不要包含 dist / node_modules，否则每次构建都会自己把自己算成"变更"。
web_src_hash() {
	(
		cd "$ROOT/web" || return 1
		{
			find src -type f 2>/dev/null || true
			for f in index.html package.json package-lock.json \
				vite.config.js vite.config.ts vite.config.mjs \
				tsconfig.json tsconfig.app.json; do
				if [ -f "$f" ]; then printf '%s\n' "$f"; fi
			done
			# 末尾补 true：上面的循环/for 在条件不成立时会返回 1，
			# 配合 set -o pipefail 会让整个函数失败、脚本静默退出。
			true
		} | LC_ALL=C sort -u | while IFS= read -r f; do
			printf '%s %s\n' "$(sha256sum <"$f" | cut -d' ' -f1)" "$f"
		done | sha256sum | cut -d' ' -f1
	)
}

publish_static() {
	rm -rf "$ROOT/web-static"
	cp -a "$ROOT/web/dist" "$ROOT/web-static"
	echo "    web-static/"
}

HASH="$(web_src_hash)"
SHORT="${HASH:0:12}"

if [ "${GFC_FORCE_WEB:-0}" != "1" ] && [ -f "$DIST_STAMP" ] && [ -f "$ROOT/web/dist/index.html" ] \
	&& [ "$(cat "$DIST_STAMP" 2>/dev/null)" = "$HASH" ]; then
	echo "==> web/dist up to date (src $SHORT), skip build"
	publish_static
	exit 0
fi

# shellcheck source=install-node.sh
source "$ROOT/deploy/install-node.sh"
ensure_node

echo "==> Vue3 build (src $SHORT)"
cd "$ROOT/web"
if [[ -f package-lock.json ]]; then
  npm ci --no-audit --no-fund
else
  npm install --no-audit --no-fund
fi
npm run build

printf '%s\n' "$HASH" >"$STAMP"
printf '%s\n' "$HASH" >"$DIST_STAMP"
publish_static
