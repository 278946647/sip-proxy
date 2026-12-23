# 透明桥数据面 reload 风暴 — 修复跟踪

- 创建日期：2026-12-22
- 状态：**修复 1–4 已实施、构建、上盒部署并验证通过（2026-12-22）；修复 5 待全量编译镜像；修复 6 待核实；修复 7（管理 WAN 默认路由存活探测 + hitch 默认对称回收）已实施并上盒验证通过；修复 8（网关/旁路主默认路由收敛 + 非主 WAN metric 兜底 + UI 物理口载波状态）已实施并上盒验证通过（2026-12-23）；修复 9（coalesce-skip 路径补装 table 2022 策略路由）已实施并上盒验证通过（2026-12-23）**
- 验证设备：物理机 192.168.50.21，带外管理口 192.168.88.181:212（eth2，不在 br-trans 内，切换不掉线）
- 涉及模块：nft 数据面 / 路由 / 透明桥（底层，改动须经确认）

## 问题与根因

物理机切透明桥后出现三类现象，根因同源：**一次 live 切换触发 2~3 分钟的数据面 reload 风暴**。

驱动链：切换 → gfc-agent 重试循环 + hotplug(`99-gfc-tun`) + sing-box after-hook + 原 live-apply，多路并发/重复调用 `gfc-routing.sh start`。而 `start` 非幂等：

1. `stop_rules` 先删掉整张 `inet gfc` 表再重建 → 出现"表不存在 / 没有 nft br-lan 配置"的可见窗口（日志：`inet gfc 表不存在：请先启动 gfc-routing`，gfc-agent 每 10s retry）。
2. `apply_trans_bridge` 无条件 `ip link set eth0 nomaster; set eth1 nomaster` 再插回 → br-trans 端口每 ~7s flap 一次 → L2 学习/转发中断。
3. 并发调用在 flock 上排队，拿到锁后仍完整重跑破坏性 start → 删表又触发别的观察者 retry → 正反馈，直到某次 start 完整跑完无人干扰才停（日志：`timed out waiting for gfc-routing lock`）。

对应现象：
- **问题 1（LAN 失联变砖）**：风暴期 nft 反复清空 + dnsmasq 反复重启，br-lan 客户端拿不到/丢失 DHCP 租约 → 212 不通。br-lan 配置本身（IP 192.168.68.1、成员 eth3、dropbear/gfc-api 监听）全程不丢；风暴约 2~3 分钟自愈，重启是单次串行 apply 所以正常。
- **问题 2（国际解析慢 / 约 7 分钟恢复）**：国际 DNS 走 sing-box `urltest[proxy-prefer]` outbound（34.92.16.253:8443）；风暴期 flap 打断学习，且透明 L2 被动学习约 7 分钟才完成（`transparent-learned.updated_at` 与恢复时刻吻合）。与 transport 是 reality 还是 awg 无关。
- **问题 3（桥口改 eth1+eth2）**：代码与架构均允许，且 eth0 不被释放可留作永久带外管理口。

## 透明桥 + awg 兼容性

代码层面**支持 awg 作为透明 egress**（非"awg 之前开发所以没打通"）：
- 出口选择 `active_egress_iface()` 认 awg0，否则回退 gfctun — [gfc-routing.sh:103-176](../gfc-client/deploy/immortalwrt/gfc-routing.sh)
- 透明分支串联 `gfc-awg.sh apply` — [gfc-routing.sh:2384-2436](../gfc-client/deploy/immortalwrt/gfc-routing.sh)
- awg 的 SNAT / MSS clamp / 策略路由 / agent 重试均覆盖 awg0 — [gfc-routing.sh:469-560](../gfc-client/deploy/immortalwrt/gfc-routing.sh)、[runner.go:431-444](../gfc-client/internal/agent/runner.go)
- awg 失败保留 gfctun 回退 — [gfc-awg.sh:258-285](../gfc-client/deploy/immortalwrt/gfc-awg.sh)

**未现场实测**：当前物理机跑 reality（egress=gfctun），透明+awg 组合需在修复后单独实测验证。修复 1–4 对两种传输共通受益。

## 修复项清单

| # | 内容 | 位置 | 状态 | 依赖/备注 |
|---|------|------|------|-----------|
| 1 | `apply_trans_bridge` 改幂等：端口已正确挂在 br-trans 就跳过 nomaster/master | [gfc-routing.sh:1291-1296](../gfc-client/deploy/immortalwrt/gfc-routing.sh) | 已实施·已验证 | 消除 br-trans flap |
| 2 | `gfc-routing start` 加幂等/合并：拿锁后判断目标状态已满足则 no-op；合并排队重复调用 | [gfc-routing.sh:8-48](../gfc-client/deploy/immortalwrt/gfc-routing.sh)（锁） | 已实施·已验证 | 消除"删表→表不存在→retry"正反馈；marker 存 epoch 内容（不用 busybox 缺失的 stat） |
| 3 | `stop_rules` 不做"先删全表再重建"的可见空窗：用 `nft -f` 原子 replace，管理/input 规则不在被刷路径 | gfc-routing.sh `stop_rules` | 已实施·已验证 | 消除"没 nft br-lan 配置"窗口 |
| 4 | gfc-agent 重试循环去抖：与 live-apply / after-hook / hotplug 调用去重 | [runner.go:418-428](../gfc-client/internal/agent/runner.go)、[runner.go:973](../gfc-client/internal/agent/runner.go) | 已实施·已验证 | 避免一次切换触发 3~4 路并发 start |
| 5 | 镜像加 `ip-bridge` 包（消除 `bridge(8) missing`，装静态 FDB 加速 L2 学习） | [gfc-packages.config:52](../gfc-client/deploy/immortalwrt/config/gfc-packages.config) 加 `CONFIG_PACKAGE_ip-bridge=y` | **待全量编译** | 镜像编译期才生效；运行时可 `opkg install ip-bridge` 临时验证，不算正式修复 |
| 6 | 核实 reality 出口（br-trans/eth0）MSS clamp（`gfc_mss` 目前只覆盖 awg0），解决"国际比网关慢"残留 | gfc-routing.sh `gfc_mss` 表 | 待核实 | 次要项，先实测确认 |
| 7 | 管理 WAN 默认路由存活探测 + hitch 默认对称回收：supervisor 每 3s 采样主表默认路由，变化触发去抖 `refresh-trans`；`apply_trans_addrs` 在管理 WAN 默认恢复时删除残留 br-trans hitch 默认 | [supervisor.go](../gfc-client/internal/transparent/supervisor.go) `watchDefaultRoute`、[gfc-routing.sh](../gfc-client/deploy/immortalwrt/gfc-routing.sh) `apply_trans_addrs` | 已实施·已验证 | 关闭「管理 WAN 默认丢失→hitch 回退不及时」gap；回退可逆 |
| 8 | 网关/旁路模式主默认路由收敛到 UI 选的 WAN 口：`assert_primary_default_route` 删除非主出口上的竞争默认并兜底装主默认（metric 10），在 `start_rules` 与 `maybe_coalesce_start` 的 coalesce-skip 路径均执行（透明模式跳过以保护 hitch）；非主 WAN 接口 metric 幂等抬高到 200（UCI 兜底）；UI 物理以太网口状态改读 `/sys/class/net/<if>/carrier` 与 `operstate`（拔线不再显示假 UP） | [gfc-routing.sh](../gfc-client/deploy/immortalwrt/gfc-routing.sh) `assert_primary_default_route`/`primary_wan_gateway`/`maybe_coalesce_start`、[network.go](../gfc-client/internal/network/network.go) `ListInterfaceDetails`/`physicalLinkUp` | 已实施·已验证 | 修复「透明→网关切换后主默认落到管理口 eth2、拔 eth2 线 UI 仍显示 UP」 |
| 9 | coalesce 合并窗口跳过 nft 重建时，仍须幂等补装 table 2022 策略路由：提取 `ensure_policy_routes`（fwmark rule 100 + table 2022 default + bypass host/fib），在 `start_rules` 完整路径与 `maybe_coalesce_start` 的 coalesce-skip 路径均调用（TUN 未起时跳过，靠 hotplug 99-gfc-tun 补） | [gfc-routing.sh](../gfc-client/deploy/immortalwrt/gfc-routing.sh) `ensure_policy_routes`/`maybe_coalesce_start`/`start_rules` | 已实施·已验证 | 修复「切换旁路模式后 table 2022 默认路由缺失、下联不通，需手动重启 gfc-routing 才恢复」——hotplug 99-gfc-tun 触发的 start 落在合并窗口被跳过 |

## 验证计划

1. 实施 1–4 后构建 runtime，在 192.168.88.181 带外监控下重放 `网关→透明` 切换，确认：nft 不再振荡（br-lan 计数稳定 10）、br-trans 不再 flap（dmesg 无 `entered forwarding state` 重复）、切换后国际解析在学习完成后即可用。
2. 第 5 项等全量编译镜像后验证 `bridge` 命令存在、静态 FDB 装入、L2 学习时间缩短。
3. 另起测试：transport 切 awg，实测透明模式国际连通性（代码路径已覆盖，需 runtime 确认）。

## 验证结果（2026-12-22 已完成）

修复 1–4 已交叉编译（linux/amd64）、LF 归一化、部署到物理机（OOB 192.168.88.181:212 全程在线）并通过安全测试与回放测试。

### 产物
- 上盒二进制 `/usr/bin/gfc-agent`：md5 `35e2d2da38aab11cd24e64d585f62781`，含 fix 4 字符串
- 上盒脚本 `/gfc-client/app/deploy/immortalwrt/gfc-routing.sh`：md5 `2012dfa1f97f84fb370f22c7e0ec19af`（marker 改存 epoch 内容，规避 busybox 缺失的 `stat`）
- OTA runtime 包 `gfc-client/dist/gfc-immortalwrt-runtime-amd64-2.2.7.tar.gz`：md5 `c39f3f14742fac80a2e0ee4e03aa5225`，17,248,269 bytes，含全部 4 项修复；旧修复前包备份为 `gfc-immortalwrt-runtime-amd64-2.2.7.pre-fix-20261221.tar.gz`；前端命中 `web/.gfc-web-stamp` 缓存，不依赖 node
- 备份：盒上原文件保留为 `*.bak`，可回滚

### 安全测试（低风险）
- 连续两次 `gfc-routing.sh start`：第二次打印 `coalesce skip (last apply 1s ago, inet gfc present)`，全程 nft 表存在、br-trans 无 flap，marker `/var/run/gfc-routing.applied` 写入 epoch。
- 重启 gfc-agent 加载新二进制，监控 30s 日志：0 条风暴信号。

### 回放测试（transparent→gateway→transparent，17:21–17:25，OOB eth2 全程在线）
| 指标 | 结果 |
|------|------|
| `timed out waiting for gfc-routing lock` | 0 |
| `retry in 10s` | 0 |
| `inet gfc 表不存在` | 0 |
| nft 计数 | 稳定 3826，**从未掉到 0**（fix 3） |
| br-trans | 单次干净 bring-up（17:22:52–55），无重复 flap（fix 1） |
| `coalesce skip` | 17:22:31、17:23:43 触发（fix 2） |
| `platform objects applied to nft` | 17:22:32、17:23:44 一次成功，无 retry 循环（fix 4） |
| L2 学习完成 | ~18s（17:23:35 捕获 → 17:23:53 state=dual），修复前约 7min |
| 终态 | transparent，gfc-agent / sing-box / gfc-api 均运行 |

### 未完成
- 修复 5（镜像加 `ip-bridge` 包）需全量编译镜像，暂未做；当前盒子日志仍有 `WARN: bridge(8) missing; static FDB skipped (L2 learning only)`，纯 L2 被动学习约 18s 可用。
- 透明 + awg 组合未现场实测（当前盒子跑 reality，无 awg0）。
- 修复 6（reality 出口 MSS clamp）待核实。

## 立即可用的避险（不改代码）

把透明桥口设为 eth1+eth2，让 eth0 保留 IP 当永久带外管理口（或保留 eth3/br-lan 管理），确保 live apply 出问题时永不丢失管理路径。

## hitch 回退验证（2026-12-22，管理 WAN 默认路由消失 → 伪装 CE 出 isp）

实测（可逆，已回滚，OOB eth2 全程在线）：保留 eth2 IP（SSH 走直连路由不掉线），删除 eth2 默认路由 → 执行 `gfc-routing.sh refresh-trans` → 观察 → 恢复。

| 阶段 | 主表默认路由 | `ip route get <节点>` | 国际连通 generate_204 |
|------|------------|---------------------|----------------------|
| 基线 | `via 192.168.88.1 dev eth2` | `dev eth2` | 204 |
| 删默认后 | （空） | 无路由 | — |
| refresh-trans 后 | `via 192.168.50.17 dev br-trans onlink`（hitch） | `via 192.168.50.17 dev br-trans` | — |
| 等 18s | 同上 | 同上 | **204（经 hitch 打通）** |
| 恢复后 | `via 192.168.88.1 dev eth2` | `dev eth2` | 已恢复 |

确认：hitch 默认路由装上；table 2022 的 bypass `/32`（34.92.16.253 / 43.240.129.162）从 `dev eth2` 重定向到 `via 192.168.50.17 dev br-trans`；`inet nat` 存在 `oifname "eth0" snat ip to 192.168.50.2` 与 `oifname "br-trans" snat ip to 192.168.50.2`（伪装 CE）。

**已修复并上盒验证通过（2026-12-22，见修复 7）**：supervisor 加 `watchDefaultRoute` 每 3s 采样主表默认路由，变化触发去抖 `refresh-trans`；`apply_trans_addrs` 加对称回收（管理 WAN 默认恢复时删除残留 br-trans hitch 默认）。

**修复 7 验证结果（2026-12-22，自动触发，不手动 refresh）**：部署新 gfc-api（supervisor 在 gfc-api 进程，gfc-agent 不含 supervisor）后实测——
- 删 eth2 默认路由（保留 IP，SSH 走直连不掉线）→ 日志 `main default route changed "default via 192.168.88.1 dev eth2" -> ""; scheduling refresh` → 约 3s+200ms 后 `default via 192.168.50.17 dev br-trans` 自动装上，bypass `/32` 跟随 → 等 20s 隧道重建后 `generate_204`=204（国际经 hitch 打通）。
- 恢复 eth2 默认路由 → 探测到变化 → 自动删除残留 `default dev br-trans`（br-trans default count=0），出口回到 eth2，`generate_204`=204。
- 关键教训：透明 supervisor（含 watchDefaultRoute）运行在 **gfc-api** 进程（`internal/api/server.go` 创建），不在 gfc-agent；修复涉及 supervisor 时必须编译部署 gfc-api，不能只换 gfc-agent。盒子备份：`/usr/bin/gfc-agent.fix7bak`、`/usr/bin/gfc-api.fix7bak`（含 fix 1–4，不含 fix 7）。

## 实现原理与依赖模块

### 修复原理（1–4, 7）
1. **端口挂载幂等**（`apply_trans_bridge`）：先查 `/sys/class/net/br-trans/brif/<isp>` 与 `/<cpe>`，已挂则跳过 `nomaster`→`master`。消除 bridge port flap（link down/up），保住 L2 学习与转发。
2. **start 合并**（`maybe_coalesce_start`，拿 flock 后执行）：读 `/var/run/gfc-routing.applied` 的 epoch 内容（`cat`，busybox 无 `stat`），若距今 < `GFC_ROUTING_COALESCE_WINDOW`（默认 10s）且 `inet gfc` 表存在 → `coalesce skip` 直接退出。合并 live-apply / hotplug / after-hook / agent retry 多路并发 start，打破「删表→表不存在→retry」正反馈。
3. **重建不删表**（`flush_rules_for_rebuild`）：start 路径用 `nft flush table` 清空规则但保留表对象，观察者看不到「表不存在」窗口；仅 `ACTION=stop` 走 `stop_rules` 真正 `delete table`。
4. **agent 去抖**（`retryRoutingStart` → `gfcRoutingAppliedRecently`，8s 窗口读同一 marker）：agent 重试循环不再追加一路并发 start。
7. **默认路由存活探测 + hitch 默认对称回收**（2026-12-22）：[supervisor.go](../gfc-client/internal/transparent/supervisor.go) 新增 `watchDefaultRoute`（每 `routePoll`=3s 读 `ip -4 route show default` 首行），首行变化（消失/重现/换接口）→ `scheduleDefaultRouteRefresh` → 复用 `scheduleFlushLocked`（200ms 去抖）→ `runRefresh` 执行 `gfc-routing.sh refresh-trans`；`apply_trans_addrs` 在主表出现可用的非桥默认（管理 WAN 恢复）时执行 `ip route del default dev br-trans`，删除残留 hitch 默认，使回退可逆。仅透明模式运行，模式切走时 stop channel 关闭 goroutine。

### hitch 回退原理
- `apply_trans_addrs`（L1496–1528）：`is_onlink_gw(ce,gw)` 成立时，读主表默认路由；为空 / 含 `169.254.` / 已 `dev br-trans` → 装填 `ip route replace default via <gw> dev br-trans onlink src 172.31.253.1`。**绝不替换其他接口的默认**（管理 WAN 优先）。
- `apply_bypass_policy_host_routes`（L493–509）：每个 bypass_ip 在 table 2022 装 `/32 via <主表默认的 via> dev <主表默认的 dev> onlink`，跟随当前默认；在 `refresh_trans` 中 `apply_trans_addrs` 之后调用，故 hitch 切换时一次 pass 内同步重定向。
- `refresh_trans`（L1893–1921）由 transparent supervisor 事件驱动：学到 hitch 身份变化（新 L2 帧）、CPE 口链路变化、或模式激活时调用 `gfc-routing.sh refresh-trans`（[supervisor.go](../../gfc-client/internal/transparent/supervisor.go) `runRefresh`，200ms 去抖）。
- 伪装：`inet nat postrouting` 对 `oif eth0`/`br-trans` 做 `snat to <ce>`；netdev `gfc_trans` 的 `eg_isp`/`eg_trans` 改写源 MAC 为 hitch 身份（方案 A = CPE MAC）。

### 依赖模块
- **Go（gfc-client，go 1.22，`CGO_ENABLED=0` 交叉编译 linux/amd64）**：透明学习在 [`internal/transparent`](../../gfc-client/internal/transparent)（纯 stdlib：`os/exec`、`net`、`sync`、`time` + 内部 `internal/config`、`internal/platform`），无第三方透明数据面依赖；`gfc-agent` 其余依赖见 [`gfc-client/go.mod`](../../gfc-client/go.mod)（gin / jwt / sqlite 等，与数据面无关）。
- **内核模块（OEM 必须含）**：`kmod-veth`（产品默认偷流 RX，无 veth 才回退 dummy+MAC-punt）、`kmod-dummy`（gfc-ce/gfc-dns 兜底）、`kmod-macvlan`、`kmod-nft-*`（nftables，含 netdev family）、`bridge`、`kmod-tun`（gfctun）。修复 5 待补 `ip-bridge` 包（静态 FDB 加速 L2 学习，需全量编译镜像）。
- **用户态工具**：`iproute2`（ip/bridge）、`nft`、`flock`（无则回退 mkdir+pid 锁）、`arping`（方案 B 无偿 ARP）、busybox sh（**无 `stat`/`nohup`**，marker 用 epoch 内容 + `cat`，长操作用前台 keepalive 连接）。
- **配置/状态文件**：`transparent-learned.json`（学到的 CE/GW/主机/PE MAC）、`hitch.json`（hitch 身份 IP/MAC/mode）、`/var/run/gfc-routing.applied`（apply epoch marker）、`/var/run/gfc-routing.lock`。
