# Phase 0：符号链接布局真机验证清单

- **目的**：在动产品代码前，验证 `/gfc-client` 真身 + 系统路径软链方案在 ImmortalWrt 上的 5 个兼容性点。
- **原则**：只读 spike，不改任何现有 GFC 文件；所有测试物放在 `/tmp/gfc-spike/`，结束即清理。
- **环境**：一台 v2.1.0 测试盒，可 SSH / LuCI 登录；不影响生产盒。
- **判定规则**：任一测试 FAIL，该入口改为 3 行 wrapper（`exec /gfc-client/...`），整体目录布局不变。
- **执行方式**：逐条在盒子 ash 中执行，把 PASS/FAIL 与备注记入本文件末尾的汇总表。

---

## 准备

```sh
rm -rf /tmp/gfc-spike
mkdir -p /tmp/gfc-spike
echo "spike start $(date)" > /tmp/gfc-spike/summary.log
```

清理（全部测试后执行）：

```sh
rm -f /etc/init.d/gfc_spike_dummy /etc/rc.d/*gfc_spike_dummy
rm -f /etc/hotplug.d/net/99-gfc-spike /etc/hotplug.d/iface/99-gfc-spike
rm -f /etc/uci-defaults/99-gfc-spike
rm -f /www/cgi-bin/gfc-spike /www/gfc
rm -rf /tmp/gfc-spike
```

---

## 测试 1：`/etc/init.d` 软链能否被 procd 启动与自启

验证：`service enable` 生成的 rc.d 链接、`service start` 经软链能否拉起进程。

```sh
cat > /tmp/gfc-spike/dummy.init <<'EOF'
#!/bin/sh /etc/rc.common
USE_PROCD=1
START=99
start_service() {
  procd_open_instance
  procd_set_param command /bin/sh -c "echo gfc-spike-ok > /tmp/gfc-spike/ran"
  procd_close_instance
}
EOF
chmod +x /tmp/gfc-spike/dummy.init
ln -sf /tmp/gfc-spike/dummy.init /etc/init.d/gfc_spike_dummy
service gfc_spike_dummy enable
ls -l /etc/rc.d/ 2>/dev/null | grep gfc_spike_dummy
service gfc_spike_dummy start
sleep 2
echo "ran file:"; cat /tmp/gfc-spike/ran 2>/dev/null || echo "<missing>"
logread | tail -n 20 | grep -i gfc_spike || true
service gfc_spike_dummy stop
service gfc_spike_dummy disable
```

**验收**：`/etc/rc.d/` 下出现 `S99gfc_spike_dummy` 软链；`/tmp/gfc-spike/ran` 内容为 `gfc-spike-ok`；`logread` 无报错。

---

## 测试 2：`/etc/hotplug.d` 软链是否被执行

验证：`hotplug-call` 遍历目录时是否跟随符号链接执行脚本。

```sh
mkdir -p /etc/hotplug.d/net 2>/dev/null
cat > /tmp/gfc-spike/hotplug-net <<'EOF'
#!/bin/sh
[ "$ACTION" = "ifup" ] && echo "hotplug-fired $INTERFACE $(date +%s)" >> /tmp/gfc-spike/hotplug.log
EOF
chmod +x /tmp/gfc-spike/hotplug-net
ln -sf /tmp/gfc-spike/hotplug-net /etc/hotplug.d/net/99-gfc-spike
ACTION=ifup INTERFACE=lan DEVICE=br-lan /sbin/hotplug-call net
sleep 1
echo "hotplug log:"; cat /tmp/gfc-spike/hotplug.log 2>/dev/null || echo "<missing>"
rm -f /etc/hotplug.d/net/99-gfc-spike
```

**验收**：`hotplug.log` 出现 `hotplug-fired lan` 行。

---

## 测试 3：`/etc/uci-defaults` 执行后删除的是链接还是目标

验证：boot 阶段 `rm -f "$s"` 删除的是符号链接本身，真身目标文件保留。

```sh
cat > /tmp/gfc-spike/uci-default <<'EOF'
#!/bin/sh
echo "uci-defaults-fired $(date +%s)" >> /tmp/gfc-spike/uci.log
EOF
chmod +x /tmp/gfc-spike/uci-default
ln -sf /tmp/gfc-spike/uci-default /etc/uci-defaults/99-gfc-spike
# 与 /etc/init.d/boot 相同的遍历删除逻辑
for s in /etc/uci-defaults/99-gfc-spike; do
  [ -x "$s" ] && "$s"
  rm -f "$s"
done
echo "uci log:"; cat /tmp/gfc-spike/uci.log 2>/dev/null || echo "<missing>"
echo "link after:"; ls -l /etc/uci-defaults/99-gfc-spike 2>/dev/null || echo "<link removed - ok>"
echo "target after:"; ls -l /tmp/gfc-spike/uci-default 2>/dev/null || echo "<target MISSING - FAIL>"
```

**验收**：`uci.log` 有内容；软链被删除；**真身 `/tmp/gfc-spike/uci-default` 仍存在**（若被删则 FAIL）。

---

## 测试 4：uhttpd 是否允许执行 cgi-bin 软链与静态目录软链

验证：uhttpd 对 `/www/cgi-bin` 下符号链接的执行权限，以及 `/www/gfc` 静态目录软链的访问。最可能在此失败。

### 4a cgi 软链

```sh
cat > /tmp/gfc-spike/cgi <<'EOF'
#!/bin/sh
echo "Content-Type: text/plain"
echo ""
echo "cgi-ok remote=$REMOTE_ADDR"
EOF
chmod +x /tmp/gfc-spike/cgi
ln -sf /tmp/gfc-spike/cgi /www/cgi-bin/gfc-spike
LANIP=$(uci -q get network.lan.ipaddr)
echo "trying loopback then lan $LANIP"
wget -qO- http://127.0.0.1/cgi-bin/gfc-spike && echo " <- loopback ok"
wget -qO- "http://$LANIP/cgi-bin/gfc-spike" && echo " <- lan ok"
rm -f /www/cgi-bin/gfc-spike
```

**验收**：返回 `cgi-ok remote=...`。若返回 403/500 或空 → FAIL，改用 wrapper。

### 4b 静态目录软链

```sh
mkdir -p /tmp/gfc-spike/webroot
echo "gfc-webroot-ok" > /tmp/gfc-spike/webroot/index.html
ln -sf /tmp/gfc-spike/webroot /www/gfc
LANIP=$(uci -q get network.lan.ipaddr)
wget -qO- "http://$LANIP/gfc/" && echo " <- webroot ok"
rm -f /www/gfc
```

**验收**：返回 `gfc-webroot-ok`。

---

## 测试 5：LuCI `menu.d` / `rpcd acl.d` 是否读取软链（低优先级）

背景：D7 已下线 GFC 业务页，LuCI 只保留救援页（系统自带，无需自定义 menu/acl）。此项仅当后续仍需在 LuCI 挂自定义入口时才需要验证，可跳过。

```sh
mkdir -p /tmp/gfc-spike/luci
cat > /tmp/gfc-spike/luci/spike-menu.json <<'EOF'
{ "admin": { "gfc_spike": { "title": "GFC Spike", "order": 99 } } }
EOF
ln -sf /tmp/gfc-spike/luci/spike-menu.json /usr/share/luci/menu.d/gfc-spike.json
service rpcd restart 2>/dev/null || /etc/init.d/rpcd restart
sleep 2
logread | tail -n 20 | grep -i "rpcd\|menu" || true
echo "symlink target resolves:"; ls -l /usr/share/luci/menu.d/gfc-spike.json
rm -f /usr/share/luci/menu.d/gfc-spike.json
```

**验收**：`rpcd` 重启后 `logread` 无 JSON 解析报错；软链目标可正常解析。若 rpcd 报错或拒绝 → FAIL，改用真实文件拷贝。

---

## 汇总记录（执行后回填）

| 测试 | 结果 | 备注 | 失败兜底 |
|---|---|---|---|
| 1 init.d 软链自启/启动 |  |  | wrapper |
| 2 hotplug.d 软链执行 |  |  | wrapper |
| 3 uci-defaults 删除链接不删目标 |  |  | 拷贝真实文件 + postinst 清理 |
| 4a cgi-bin 软链执行 |  |  | wrapper（必选兜底） |
| 4b 静态目录软链访问 |  |  | 拷贝真实文件 |
| 5 LuCI menu/acl 软链（可选） |  |  | 真实文件 |

**结论**：5 项全 PASS → 进入 Phase 1；存在 FAIL 项 → 对应入口改 wrapper，不阻塞 Phase 1。

---

## 附加：前端体积基线（Phase 3 前置）

- 新控制台构建后必须校验：`gzip` 后 < 500KB，无 CDN / 外链字体 / sourcemap。
- 本项在 Phase 3 构建时执行，不阻塞 Phase 0–2。
