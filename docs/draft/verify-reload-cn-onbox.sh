#!/bin/sh
# ADR-0008 上盒验证：reload-cn（透明模式）。全部步骤幂等，可逐步执行。
#
# 前置（在你的电脑上执行，需输入密码）：
#   scp -P 212 gfc-client/share/rules/china_ip_list.txt root@192.168.50.21:/tmp/cn_new.txt
#   scp -P 212 gfc-client/deploy/immortalwrt/gfc-routing.sh root@192.168.50.21:/tmp/gfc-routing.new.sh
#
# 在盒子上执行：
#   sh /tmp/verify-reload-cn.sh baseline     # 录基线
#   sh /tmp/verify-reload-cn.sh install      # 装新脚本（先 sh -n 语法检查）
#   sh /tmp/verify-reload-cn.sh apply        # 放新数据 + reload-cn（后台执行，日志落盘）
#   sh /tmp/verify-reload-cn.sh verify       # 校验元素数/链/路由/DNS/连通性
#   sh /tmp/verify-reload-cn.sh rollback     # 回滚到捆绑数据并复核
#
# 说明：透明模式下 reload-cn 会重建 netdev gfc_trans 表，且 no_steal_dst 回灌
# 按 200 条/批渐进完成，实测约 11 秒才收敛；因此用 setsid 后台跑（该固件无
# nohup），SSH 断了也能看日志：/tmp/reload-cn.log。判定成功要看日志出现
# "bypass fib" 且元素数稳定，不要用"立刻读到的元素数"下结论。

set -u
EVID=/gfc-client/data
APP=/gfc-client/app
LIST_OVERRIDE="$EVID/rules/china_ip_list.txt"
SCRIPT="$APP/deploy/immortalwrt/gfc-routing.sh"
LOG=/tmp/reload-cn.log

count_set() {
	nft list set "$1" "$2" 2>/dev/null \
		| grep -oE '([0-9]{1,3}\.){3}[0-9]{1,3}(/[0-9]{1,2})?' | wc -l
}

baseline() {
	echo "== mode =="
	grep -o '"proxyMode"[^,]*' "$EVID/lib/state/config_bundle.json" 2>/dev/null | head -2
	echo "== sets =="
	echo "TO_CN=$(count_set inet gfc TO_CN)  no_steal_dst=$(count_set netdev gfc_trans no_steal_dst)"
	echo "== netdev chains =="
	nft list table netdev gfc_trans 2>/dev/null | grep -E 'chain (in_isp|in_cpe)' | head -2
	echo "== table 2022 =="
	ip -4 route show table 2022 2>/dev/null
	echo "== data layers =="
	test -f "$LIST_OVERRIDE" && echo "override: present" || echo "override: absent"
	test -f "$APP/share/rules/china_ip_list.txt" && echo "bundled(new path): present" || echo "bundled(new path): absent"
	test -f "$APP/share/easymosdns/rules/china_ip_list.txt" && echo "bundled(old path): present" || echo "bundled(old path): absent"
	echo "== dns =="
	pgrep -f '/usr/sbin/unbound' >/dev/null && echo "unbound: running" || echo "unbound: down"
}

install_script() {
	[ -f /tmp/gfc-routing.new.sh ] || { echo "ERROR: 先 scp 新脚本到 /tmp/gfc-routing.new.sh"; exit 1; }
	sh -n /tmp/gfc-routing.new.sh || { echo "ERROR: 语法检查失败，未安装"; exit 1; }
	echo "syntax OK"
	cp -a "$SCRIPT" "$SCRIPT.bak-adr0008" && echo "backup: $SCRIPT.bak-adr0008"
	cp -f /tmp/gfc-routing.new.sh "$SCRIPT" && chmod 755 "$SCRIPT" && echo "installed"
	grep -c 'reload-cn' "$SCRIPT"
}

apply() {
	[ -f /tmp/cn_new.txt ] || { echo "ERROR: 先 scp 新数据到 /tmp/cn_new.txt"; exit 1; }
	mkdir -p "$EVID/rules"
	cp -f /tmp/cn_new.txt "$LIST_OVERRIDE"
	echo "override entries: $(grep -cE '^([0-9]{1,3}\.){3}[0-9]{1,3}/[0-9]{1,2}$' "$LIST_OVERRIDE")"
	echo "running reload-cn in background, log: $LOG"
	( setsid sh "$SCRIPT" reload-cn >"$LOG" 2>&1 & )
	echo "started; 轮询日志：tail -f $LOG"
}

verify() {
	echo "== reload log =="
	cat "$LOG" 2>/dev/null | tail -20
	echo "== sets after =="
	echo "TO_CN=$(count_set inet gfc TO_CN)  no_steal_dst=$(count_set netdev gfc_trans no_steal_dst)"
	echo "== netdev chains =="
	nft list table netdev gfc_trans 2>/dev/null | grep -E 'chain (in_isp|in_cpe)' | head -2
	echo "== table 2022 =="
	ip -4 route show table 2022 2>/dev/null
	echo "== dns resolve =="
	nslookup www.baidu.com 127.0.0.1 2>&1 | tail -4
	echo "== curl from box =="
	curl -s -o /dev/null -w 'baidu=%{http_code} %{time_total}s\n' --max-time 8 https://www.baidu.com 2>&1
	curl -s -o /dev/null -w 'google=%{http_code} %{time_total}s\n' --max-time 8 https://www.google.com 2>&1
}

rollback() {
	rm -f "$LIST_OVERRIDE"
	echo "override removed; reload-cn again"
	( setsid sh "$SCRIPT" reload-cn >"$LOG" 2>&1 & )
	sleep 15
	verify
}

case "${1:-}" in
	baseline) baseline ;;
	install) install_script ;;
	apply) apply ;;
	verify) verify ;;
	rollback) rollback ;;
	*) echo "usage: $0 {baseline|install|apply|verify|rollback}" >&2; exit 2 ;;
esac

