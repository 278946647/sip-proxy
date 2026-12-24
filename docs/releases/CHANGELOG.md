# GFC Changelog（产品版本）

按 [`VERSION_AND_RELEASE.md`](../VERSION_AND_RELEASE.md) 追加。每条对应 Git tag `vX.Y.Z`。

格式：

```
## [X.Y.Z] - YYYY-MM-DD

### 级别
Patch | Minor | Major | Dataplane-Arch

### 组件钉扎
- control_plane_api: …
- node_agent: …
- gfc_client: …

### 变更
- …

### 升级
- 同 Major 直升：是/否
- 跨 Major 路径：…
- OTA 基线：…

### 验收探针
- …
```

---

## [2.3.1] - 2026-12-24

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.2
- gfc_client: 2.3.1-r1

### 变更
- AWG 参数兼容：`AwgParams.H1–H4` 改用 `flexInt`（`gfc-client/internal/tunnels/types.go`），同时接受控制平台下发的 JSON 数字（`{"h1":1}`）与盒子 web UI 的字符串/空输入；空串/`null`→0，marshal 输出字符串以保持持久化状态与 web 编辑流兼容。修复「平台下发数字对端反序列化失败 / web 空串报错导致隧道起不来」。`uci.go` 写 `awg_h1–h4` 时仅在值非 0 时落盘。
- 隧道内层源路由：盒子自身从某条隧道内层 IP 发出的流量必须从该隧道出——`programRules` 为每条隧道装 `ip rule add from <inner_ip> lookup <table> pref <t.Pref+1000>`（pref 高于 endpoint 直连规则 90、低于 main 32766，保证外层建链包仍走 main、内层回程包走对应隧道），`RemoveRules` 同步删除。修复「转发节点 ping 不通盒子 awg1 内层 IP（如 10.66.0.17）」。
- WSS 收敛：`gfc-routing` coalesce 合并窗口跳过 `gfc-awg.sh apply` 时，coalesce-skip 路径补调幂等 apply，使 WSS 传输快速切换收敛、不残留半开状态（awg endpoint 与 wstunnel 进程同步）。
- UI：管理台策略路由 `danger_ack` 改实时提示，控制平台客户端详情页告警改 tooltip 不遮挡主体。
- 版本：产品版本升至 2.3.1（Patch），gfc_client 2.3.1-r1，固件全量重编含 r3 全部修复；`gfc-client/VERSION` 与 `config.Version` 默认值同步 2.3.1。

### 升级
- 同 Major 直升：是（2.2.x / 2.3.0 → 2.3.1）
- 跨 Major 路径：1.x 须经桥接 v1.1.9（见 `docs/releases/notes/v2.0.0.md`）
- OTA 基线：2.2.0
- 部署顺序：控制面 api+web → 客户端（转发节点无需变更）

### 验收探针
- `/gfc-client/app/VERSION == 2.3.1`
- `AwgParams.H1–H4` 用 flexInt：控制平台下发 JSON 数字 `{"h1":1}` 与盒子 web UI 字符串/空输入均兼容，空串/null→0
- 盒子从某条隧道内层 IP 发出的流量从该隧道出：`ip rule` 含 `from <inner_ip> lookup <table>`，转发节点 ping 盒子 awg1 内层 IP 通
- AWG 线路 WSS 快速切换收敛：coalesce 路径 reconcile WSS，rapid toggle 不残留半开
- 管理台策略路由 danger_ack 实时提示，控制平台详情页告警改 tooltip
- `git rev-parse v2.3.1`

---

## [2.3.0] - 2026-12-24

### 级别
Minor

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.2
- gfc_client: 2.3.0-r2

### 变更
- 盒子自助换绑（ADR-0006）：清除激活后平台不撤销管控——`/clients/me` 不检查 `binding_revoked_at`，盒子保留 token、心跳继续上报，`GET /api/v1/activation` 新增 `registered` 字段（StateFile 有 token 即 true），「换码通知」按钮在 `!code_present && registered` 时可用。
- 控制平台新增 `POST /clients/me/release-for-rebind`（token 鉴权）：校验未被 admin 撤销（`binding_revoked_at` 为空），将设备 `line_id`/`binding_revoked_at`/`code_cleared_at` 置空，写 OperationLog，幂等。
- 盒子新增 `POST /api/v1/activation/notify-rebind`：调平台 release-for-rebind，成功后 5s 轮询激活态并自动跳转到刷码页；`ReleaseForRebind()` 加到 controlplane client。
- 盒子清除激活弹窗加「我已知晓清除后果，确认继续」勾选（确认按钮勾选后才可用）；access/flash/activate.html 加换码说明提示。
- 管理台客户端详情「绑定分流出口」：弹窗顶部与无候选时的卡片均加 AWG-only 琥珀色提醒并精简文案（创建线路默认仍为 Reality / VLESS，需先切 AWG 并完成参数下发）；打开弹窗时刷新一次线路列表。
- AWG 线路 WSS/wstunnel 传输回退（ADR-0007）：线路详情页可手动开启 WSS，盒子 awg peer endpoint 切到 127.0.0.1:51821 经本地 wstunnel client 封装进 WSS(TLS+TCP 443)，节点常驻 wstunnel-server :443 按 path-prefix 鉴权；默认关=raw UDP，零行为变更；实测握手/吞吐/MTU 1280 无劣化，盒子/节点重启自恢复。镜像含 wstunnel 二进制与 gfc-wstunnel 服务。
- 版本：产品版本升至 2.3.0（Minor，非破坏新能力）；本版以全量固件形式发布，覆盖 2.2.8 全部修复 + ADR-0006 + ADR-0007，gfc_client 2.3.0-r2。

### 升级
- 同 Major 直升：是（2.2.x → 2.3.0）
- 跨 Major 路径：1.x 须经桥接 v1.1.9（见 `docs/releases/notes/v2.0.0.md`）
- OTA 基线：2.2.0
- 部署顺序：控制面 api+web → 客户端（转发节点无需变更）

### 验收探针
- `/gfc-client/app/VERSION == 2.3.0`
- 盒子清除激活后 `GET /api/v1/activation` 返回 `registered=true`，「换码通知」按钮可用
- 盒子发起换码通知 → 平台 `POST /clients/me/release-for-rebind` 返回 200，线路被释放（`line_id=null`、`binding_revoked_at=null`）
- 释放后刷入新线路码可正常激活并绑定新线路（二次刷码）
- 线路详情页对 AWG 线路开启 WSS → 盒子 awg0 endpoint=127.0.0.1:51821、wstunnel 隧道 up、LAN 流量出口 IP=节点侧；关闭 → endpoint 回滚 raw UDP、nft 443 排除规则清除、全新握手成功
- 固件镜像内含 wstunnel 二进制与 `/etc/init.d/gfc-wstunnel`，`/gfc-client/app/VERSION == 2.3.0`
- 管理台客户端详情「绑定分流出口」弹窗显示 AWG-only 琥珀色精简提醒；无候选线路时卡片显示提醒
- `git rev-parse v2.3.0`

---

## [2.2.8] - 2026-12-23

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.2
- gfc_client: 2.2.8-r1

### 变更
- 数据面：修复透明桥 live 切换触发的 nft reload 风暴——端口挂载改幂等（不再反复 down/up 导致 br-trans flap），gfc-routing start 加合并窗口（`maybe_coalesce_start` 10s + apply marker 存 epoch 内容），stop_rules 用 `nft -f` 原子 replace 不删全表，gfc-agent `retryRoutingStart` 加 8s 去抖。
- 路由：网关/旁路多 WAN 时主默认路由稳定收敛——`assert_primary_default_route` 删除未设 metric 的管理口竞争默认、非主 WAN metric 幂等抬到 200、兜底装主默认；在 `start_rules` 完整路径与 coalesce-skip 路径都执行（透明模式跳过以保护 hitch 默认）。
- 路由：切旁路后 table 2022 国际侧默认路由不再丢失——幂等 `ensure_policy_routes`（fwmark rule 100 + table 2022 default + bypass host/fib）在完整路径与 coalesce-skip 路径都调用，修复「切旁路下联不通、需手动重启 gfc-routing 才恢复」。
- 路由/透明：管理 WAN 默认路由存活探测——supervisor 每 3s 采样主表默认路由，管理 WAN 默认丢失时回收 hitch 默认、恢复时对称重装，避免透明桥切换与管理链路抖动。
- UI：物理以太网口状态改读 `/sys/class/net/<if>/carrier` 与 operstate，拔线不再假 UP。
- DNS/UI：DNS 劫持开关持久化并三模式生效——新增 `proxymode.ApplyDNS` 仅写 `dns-hijack.json`（幂等），`PUT /settings` 未切 `proxy_mode` 时 DNS 变更走 ApplyDNS + `ReloadRoutingPolicy`（网关/旁路/透明共用，关后 unbound 不停）；修复「取消勾选过一会又被轮询打回」（此前只写 settings store、不写权威文件、不重载）。
- UI：系统设置页按「部署形态与网络 / DNS 劫持与解析 / sing-box 日志 / 设备时间」拆卡片分别作用域保存；5s 轮询加 dirty 守卫，不覆盖未保存编辑。
- 固件：镜像加入 `ip-bridge` 包（`CONFIG_PACKAGE_ip-bridge=y`），透明模式静态 FDB 加速 L2 学习，消除 `bridge(8) missing; static FDB skipped`；该包为镜像级，仅全量固件镜像提供，Runtime OTA 不覆盖（在网盒子需 sysupgrade 到 2.2.8 镜像才获得）。

### 升级
- 同 Major 直升：是（2.2.x → 2.2.8 一次到位，包含 2.2.7 全部修复）
- 跨 Major 路径：1.x 经 v1.1.9 桥接
- OTA 基线：2.2.0（低于 2.2.0 需 install.sh / OEM 镜像或整机重刷后再走平台 OTA）
- 注意：ip-bridge 为镜像级包，Runtime OTA 升级后数据面修复全部生效，但透明静态 FDB 需 sysupgrade 到 2.2.8 全量镜像

### 验收探针
- /gfc-client/app/VERSION == 2.2.8
- DNS 劫持开关：取消勾选→保存 DNS→不再被轮询打回（网关/旁路/透明三模式）
- 网关/旁路多 WAN：主默认路由落到 UI 选的主 WAN，非主 WAN metric 200
- 切旁路后 `ip route show table 2022` 含默认路由、下联即通（无需手动重启 gfc-routing）
- 拔物理网线 UI 显示 DOWN（carrier=0）
- 透明桥 live 切换后 nft 规则计数稳定、br-trans 不 flap
- 全量镜像：`bridge fdb show` 可用，日志无 `bridge(8) missing`
- git rev-parse v2.2.8

---

## [2.2.7] - 2026-12-21

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.2
- gfc_client: 2.2.7-r1

### 变更
- 盒子内置应用库收敛：仅保留 国内流量 / Windows Update / OneDrive-SharePoint / OpenAI / 苹果服务 5 个必备分类（刷新 OpenAI、苹果服务域名），其余应用由管理员从控制平台通过对象组订阅分配；内置应用改为单一数据源 `policyrouting/builtin_apps.go`，客户看板与应用库种子、迁移保持一致。
- 老盒子升级自动清理旧内置应用：`PruneObsoleteBuiltinApps` 删除 `Source==builtin` 且不在保留集合内的旧应用（海外流量/微软服务/TikTok/海外域名 + 原 24 个应用库内置）；被策略 `MatchAppID` 引用的跳过并打日志，幂等，绝不触碰 manual / platform 来源应用。
- 修复平台同步 IPv6 子网写入 nft `ipv4_addr` 集导致整轮应用不生效：过滤非 IPv4 子网，单条 nft add 失败降级为 WARN 不 abort 整轮。
- 修复平台 app 与本地 app 交替擦除：`keptAppIDs` 仅登记非平台 app ID。
- 修复切换出站请求 12s 超时误报失败（后端实际已切换完成）：`switchEgress` 请求放宽到 90s，超时显示中文友好提示并 3s 后自动刷新线路状态。
- 平台制品库新增「备注」列展示并纳入搜索，上传包可记录本次编译解决的问题与 bug。
- 修复备份脚本因 backup.conf CRLF 行尾瞬间失败（`.gitattributes` 强制 eol=lf）。
- 修复平台推送 OTA 下载地址错误：`build_upgrade_command` 改用 `platform_public_urls` 的 client 角色地址（与盒子心跳同源，DB 单一事实源），并修正生产 `.env` 死 IP `116.63.238.75` → `43.240.129.162`；此前平台推送 OTA 因下载到不可达地址 i/o timeout 失败。

### 升级
- 同 Major 直升：是（2.2.x → 2.2.7 一次到位，包含 2.2.6 全部修复）
- 跨 Major 路径：1.x 经 v1.1.9 桥接
- OTA 基线：2.2.0（低于 2.2.0 需 install.sh / OEM 镜像或整机重刷后再走平台 OTA）

### 验收探针
- /gfc-client/app/VERSION == 2.2.7
- 应用库收敛：仅内置 国内流量/Windows Update/OneDrive-SharePoint/OpenAI/苹果服务
- 老盒子升级后旧内置 APP 被自动清理（被策略引用的跳过并打日志）
- 平台同步的 IPv6 子网被过滤，不写入 nft ipv4_addr 集
- 切换出站不再因 12s 超时误报失败
- 平台制品库展示「备注」列并可搜索
- 平台推送 OTA：`last_upgrade` 状态 queued→ok 正常流转，下载地址为 `43.240.129.162`（盒子可达）
- git rev-parse v2.2.7

---

## [2.2.6] - 2026-12-19

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.2
- gfc_client: 2.2.6-r1

### 变更
- 传输协议双向同步修复（ADR-0005 迭代2）：盒子 apply 成功后持久化 egress.desired；平台忽略盒子空 actual 并在 auto-verify 后留 15s settle 窗口避免误回退；盒子本地 reality→awg 可拉起 awg0；reality bundle 始终携带 awg 块（F3 使能）。
- 新建线路默认传输协议改为 Reality / VLESS（schema / admin / 盒子兜底 / UI 四处一致）。
- 线路详情页切换历史改为折叠面板 + 分页，详情页不再随切换次数无限拉长。
- DNS：AAAA 过滤默认恒开（代理数据面仅处理 IPv4），仅 GFC_IPV6_PROXY=1 且 WAN IPv6 在线时放行；修复 WAN 有 IPv6 时客户端走原生 IPv6 绕代理被黑洞。

### 升级
- 同 Major 直升：是
- 跨 Major 路径：1.x 经 v1.1.9 桥接
- OTA 基线：2.2.0

### 验收探针
- /gfc-client/app/VERSION == 2.2.6
- 新建线路 transport 默认 reality
- reality→awg 切换后 desired=awg，盒子重启不回退 vless
- WAN 有 IPv6 默认路由时 uci get dhcp.@dnsmasq[0].filter_aaaa == 1
- git rev-parse v2.2.6

---

## [2.2.5] - 2026-12-17

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.2
- gfc_client: 2.2.5-r1

### 变更
- 版本矩阵支持人工审核：归档（archived）版本默认在主列表隐藏，新增「显示归档」开关可展开审核/恢复；归档版本不再作为 OTA 目标（build_plan 拦截 + schemas 放行 archived 状态 PATCH）。
- 业务正式启用基线版本：汇集自 v2.2.4 以来的全部修复（退库/解绑清场、首启端口角色自愈、静态路由下口与保存、节点出口探针 degraded 拦截、设备身份稳定、DNS 静态私网解析、unbound 重载防抖、防火墙策略引用地址对象、策略路由自动重应用与孤立 nft 集清理、操作日志 operator 序列化、配置备份 schema 2 明文与导入预览）。
- 矩阵种子将 ≤2.2.0 的历史版本标为 archived，全新部署不再占用主列表。

### 升级
- 同 Major 直升：是（2.2.x → 2.2.5）
- 跨 Major 路径：仍需 v1.1.9 桥接 + 固件/人工
- OTA 基线：2.2.0（低于此版本需 install.sh / OEM 镜像引导或整机重刷后再 OTA）

### 验收探针
- /gfc-client/app/VERSION == 2.2.5
- 版本矩阵默认隐藏 archived，开关可展开；归档版本不作为 OTA 目标
- git rev-parse v2.2.5

## [2.2.4] - 2026-12-16

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.2
- gfc_client: 2.2.4-r1

### 变更
- **退库/解绑清场：** 软恢复与心跳 401（硬退库）现在先 `gfc-routing stop`（awg0 down、删 TUN/nft/策略路由/限速）→ 再写 idle sing-box（socks/vless 出站消失）→ 覆盖 bundle 为直连并重跑（保留 DNS 劫持与 SNAT）→ 最后才回 ACK；无 token 启动且残留代理 bundle 时同样清场而不是重放，退库后重启不会再起隧道
- **平台门禁：** 软恢复不再在点击瞬间置 `code_cleared`，只由盒子 ACK 写入；未 ACK 时硬退库返回 400，离线设备需显式 `force=true`（前端弹强制退库确认）
- **端口角色：** 首启脚本不再因 `set -e` + `uci delete` 删缺失选项（stock `wan6` 无 `ifname`）而中断；所有可选删除容错，失败显式 exit 3；新增 `init.d/gfc-netports` 每次开机自检“WAN 口是否为某个 bridge 成员”，是则重跑端口角色并 reload（自愈已刷坏端口角色的盒子）
- **静态路由 500：** 后端保存失败写 syslog（`network routes apply failed`），前端优先展示后端 `error.message`，不再只有裸 `AxiosError`
- **节点出口探针（node_agent 0.4.2）：** 后台周期探测境外 HTTPS 204 与国内 HTTP 204，随心跳上报 `metrics.egress`；平台落库 `nodes.egress_ok/egress_reason/egress_checked_at`，异常发 `node_egress_blocked` 告警
- **degraded 拦截：** `egress_ok=false` 的节点上 `/activate` 返回 409、刷新线码接口需 `force=true`；节点列表新增「出口」列
- **设备身份稳定（P1，客户端）：** `device_key` 改用物理网卡 `eth0` 的 MAC，跳过 `dummy0`/`br-lan` 等虚拟设备，修复同一盒子刷码后身份漂移成多台设备
- **静态路由走对口（P2，客户端）：** 携带 `device` 未指定 `kind` 的路由兜底为 `kind=dev`，避免被当成 UCI `wan` 路由下到 `eth0`
- **路由设备校验（P3，客户端）：** 保存前校验 `kind=dev` 路由设备存在于 `net.Interfaces()`，非法设备返回错误且不入库
- **保存路由不瞬断（P4，客户端）：** 静态路由保存改增量 `uci commit` + `ubus call network reload` + 写内核路由，不再 `restart network/dnsmasq/gfc-routing`；`apply-network` 全量路径不变
- **激活提速（P5，客户端）：** 策略路由重试由固定 `sleep 20s` 改轮询 `awg0`/`gfctun` 就绪即起，AWG 激活到出口生效从 ~40s 降到 ~15s；20s 兜底不变
- **清场不抢跑（P7，客户端）：** 策略路由重试期间若已清场（直连）或失凭据则跳过，避免与 decommission 竞争

### 升级
- 同 Major 直升：是（`2.2.x` → `2.2.4`）
- 跨 Major：仍须 `v1.1.9` 桥接 + 固件/人工（见 `docs/releases/notes/v2.0.0.md`）
- OTA 基线：1.1.0；本版含固件变更，OEM 镜像 rebuild 后 manifest `2.2.4-r1`

### 验收探针
- `/gfc-client/app/VERSION` == `2.2.4`；`gfc-client` 包版本 `2.2.4-r1`
- 软恢复/硬退库后：`awg show` 无 awg0、`ip route show table 2022` 无默认路由、sing-box 仅 direct、`nft list tables` 无 gfc 表
- 首启：`uci get network.@device[0].ports` 仅含最后一块物理网卡；`network.wan.device` 不在任何 `ports` 中
- `curl -X POST /api/v1/network/routes` 失败时响应体与 syslog 都有具体原因
- 节点心跳 `metrics.egress` 存在；出口被阻断时平台 `egress_ok=false` 且激活返回 409

---

## [2.2.3] - 2026-12-16

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.4.1
- gfc_client: 2.2.3-r1

### 变更
- **WAN 展示（A1）：** `/api/v1/network/wan` 在 DHCP/PPPoE 下用 `ubus` 运行时地址回填 address/netmask/gateway/DNS；非 static 模式不再把租约回写进 `network-wan.json`
- **角色识别（A2）：** 默认 bridge 的 `wan` 不再取“第一个网卡”（会落到 `dummy0`），优先角色表/配置 WAN，跳过 dummy/ifb/gfctun/veth/br-/awg
- **IPv6（A3/A4）：** 首启把 `wan6.device` 跟随真实 WAN 口（修 odhcp6c 朝 LAN 口发 SOLICIT）；`filter_aaaa` 按上游能力动态设置（无 IPv6 上游才过滤），仅在取值变化时重启 dnsmasq
- **overview 6s（A5）：** `stats.Singbox` 不再拉 `/traffic`（SSE 永不结束）与 `/memory`（无响应），根因消除 overview 固定 6.04s 阻塞
- **SQLite（A6）：** modernc/mattn DSN 增加 `busy_timeout(5000)`，消除 `SQLITE_BUSY database is locked`
- **时区（A7）：** 首启默认 `CST-8` / `Asia/Shanghai`（写 `/etc/TZ` 与 `gfc.env`），已有非 UTC 时区不覆盖
- **WAN 公网显示（B1）：** 后台每 5 分钟绑定 WAN 出接口探测国内公网 IP 并缓存进 `status.network.wanPublicIp`，仪表盘在 WAN 为私网时显示公网地址
- **策略路由兜底（C2）：** agent 启动/apply 成功后非阻塞补一次 `gfc-routing start`（已有策略路由或未配置隧道时不动作）
- **构建：** `build-web.sh` 源码哈希增量（未变跳过）、`rebuild-gfc-image.sh`/`pack-runtime.sh` 自动接入；版本号唯一来源收敛到 `gfc-client/VERSION`
- **说明：** 2.2.2 为未发版测试镜像，不再单独占用矩阵行

### 升级
- 同 Major 直升：是（`2.2.x` → `2.2.3`）
- 跨 Major：仍须 `v1.1.9` 桥接 + 固件/人工（见 `docs/releases/notes/v2.0.0.md`）
- OTA 基线：1.1.0；本版含固件变更，OEM 镜像 rebuild 后 manifest `2.2.3-r1`

### 验收探针
- `/gfc-client/app/VERSION` == `2.2.3`；`gfc-client` 包版本 `2.2.3-r1`
- `GET /api/v1/connectivity/overview` < 1s
- `GET /api/v1/network/wan` 的 address/gateway 非空（dhcp）
- 无 IPv6 上游时 `uci get dhcp.@dnsmasq[0].filter_aaaa` == `1`
- `date` 显示 CST-8；仪表盘 WAN 显示国内公网 IP
- `git rev-parse v2.2.3`

## [2.1.0] - 2026-08-31

### 级别
Minor

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 2.1.0-r1

### 变更
- **泛域名（飞塔同类）：** 域名组支持一层 `*.example.com`（不含顶点、不含两层子域）；精确名只全等
- **嗅探：** `gfc-api` AF_PACKET 看 UDP/53 应答，学习 A 写入 `usr_dom_*` 与 `domain-map.json` `learned[]`；TTL 60s–1h
- **apply：** 通配不 LookupIP；flush 后合并未过期 learned
- **LuCI：** 策略路由 / 系统 nft 规则页文案与 learned 展示
- **不改** nft 表链 hook、unbound.conf、sing-box kernel-split 生成器
- 策略路由泛域名开发收口；后续透明模式另开

### 升级
- 同 Major 直升：是（`2.0.x` → `2.1.0`）
- 跨 Major：仍须 `v1.1.9` 桥接 + 固件/人工（见 `docs/releases/notes/v2.0.0.md`）
- OTA 基线：1.1.0；本版客户端运行时通道为 **OTA**；OEM 镜像须 rebuild 后 manifest `2.1.0-r1`

### 验收探针
- manifest `gfc-client 2.1.0-r1`（OEM 宣称时）
- `docs/USER_POLICY_ROUTING.md` 含 §2.3
- `git rev-parse v2.1.0`

## [2.0.1] - 2026-08-28

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 2.0.1-r1

### 变更
- **状态落盘：** OpenWrt `GFC_LIB` 改为 `/etc/gfc-client/lib`（`/var`→tmpfs 不再丢 bundle/token）；权威文档 `docs/CLIENT_STATE.md`
- **启动保险丝：** bundle 缺失且 last-good TUN 仍在时，不 `BootstrapIdle` 覆盖 `sing-box.json`；出厂 `Clear()` 删除 bundle
- **LuCI：** 策略路由校验对 BusyBox wget 回 HTTP 200 `{ok:false}`；保存前强制 `danger_ack`；`/etc/config/firewall` stub（不启 fw4）修系统 DHCP/DNS 页 ubus 4
- **DNS：** `dns_redirect=0`；删除 stock `table inet dnsmasq`（`port=0` + hijack 会 `redirect to :0` 黑洞 UDP/53）

### 升级
- 同 Major 直升：是（`2.0.0` → `2.0.1`）
- 跨 Major：仍须 `v1.1.9` 桥接 + 固件/人工（见 `docs/releases/notes/v2.0.0.md`）
- OTA 基线：1.1.0；本版客户端运行时通道为 **OTA**；OEM 镜像须 rebuild 后 manifest `2.0.1-r1`

### 验收探针
- manifest `gfc-client 2.0.1-r1`（OEM 宣称时）
- `docs/CLIENT_STATE.md` 存在
- `uci get dhcp.@dnsmasq[0].dns_redirect` → `0`；`nft list tables` 无 `dnsmasq`
- `git rev-parse v2.0.1`

## [2.0.0] - 2026-08-25

### 级别
Major / Dataplane-Arch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 2.0.0-r1

### 变更
- **旁路首个可运行发版：** `proxy_mode=bypass` Option B（设备 Web 开局、`@customer_hosts` 可为公网、超时回滚）
- nft：WAN 仅 `saddr @customer_hosts` 打标；客户无 WAN SNAT；OUTPUT `daddr @customer_hosts return`；策略路由保持 `0x2023→2022→gfctun`
- unbound：`gfc-bypass-acl.conf` 按 customer_hosts 动态 ACL
- 规范：`docs/BYPASS_MODE.md`；控制面 `proxy_mode` **文档只读**（API 拒绝写入为后续）
- OEM 默认 LAN **未改**（仍以 UCI/`192.168.1.0/24` 常见值为准）
- `verify-dataplane-dns.sh` 按旁路 NAT/`nft list chain` 验收

### 升级
- 同 Major 直升：仅 **2.x → 2.y**（当前尚无更新的 2.x）
- 跨 Major：`1.x` **禁止**直跳 `2.0.0`；先到桥接 **v1.1.9**，再固件/人工安装（见 `docs/releases/notes/v2.0.0.md`）
- OTA 基线：1.1.0（1.x Runtime OTA）；**2.0.0 数据面通道为 firmware，不得当普通 OTA Patch**

### 验收探针
- manifest `gfc-client 2.0.0-r1`（OEM 镜像宣称时）
- `docs/BYPASS_MODE.md` 存在
- 旁路：`nft list chain inet nat postrouting` 含 `ip saddr` masquerade；`ip rule` 含 `0x2023`
- `git rev-parse v2.0.0`

## [1.1.9] - 2026-08-20

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r23

### 变更
- **存档基线：** 旁路模式实现前的可回滚产品快照（annotated tag `v1.1.9`）
- **规范：** `NFT_ARCHITECTURE.md` 批准旁路 Option B（`@customer_hosts`、WAN DNS 劫持、管理 LAN 小网关、设备 Web 切模式 + 超时回滚）
- **计划 / 交接：** `docs/BYPASS_MODE_DEV_PLAN.md`、根目录 `HANDOFF.md`
- **未改：** nft/unbound/sing-box 生成器；`PKG_RELEASE` 仍为 r23

### 升级
- 同 Major 直升：是
- OTA 基线：1.1.0

### 验收探针
- `docs/NFT_ARCHITECTURE.md` 含 §9.3 Bypass Option B
- `git rev-parse v1.1.9`
- manifest 仍为 `gfc-client 1.1.0-r23`（本版无新 OEM）

## [1.1.8] - 2026-07-21

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r23

### 变更
- **根因：** ImmortalWrt 24.10 `target/linux/x86/image/Makefile` **无条件**追加 `console=ttyS0`（已无 `CONFIG_GRUB_SERIAL`）；r22 关 serial 无效
- **修复：** rebuild 注入 `GFC_VGA_CONSOLE_LAST`，cmdline 以 `console=tty1` 结尾，VGA 为 `/dev/console`
- 镜像验收：`strings` 检查 tty1 在 ttyS0 之后

### 升级
- 同 Major 直升：是
- OTA 基线：1.1.0

### 验收探针
- `gfc-client - 1.1.0-r23`
- `grep GFC_VGA_CONSOLE_LAST target/linux/x86/image/Makefile`
- `zcat *combined*efi*.img.gz | strings | grep 'console=ttyS0.*console=tty1'`

## [1.1.7] - 2026-07-21

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r22

### 变更
- OEM：关闭 `CONFIG_GRUB_SERIAL`，VGA 作为 `/dev/console`，避免 VMware 停在 `Run /sbin/init` 假死
- 镜像打包时将 `tty1` askfirst 改为 respawn；`GRUB_TIMEOUT=5`

### 升级
- 同 Major 直升：是
- 跨 Major 路径：无
- OTA 基线：1.1.0

### 验收探针
- manifest：`gfc-client - 1.1.0-r22`
- `.config`：`CONFIG_GRUB_CONSOLE=y` 且无 `CONFIG_GRUB_SERIAL=y`
- VMware VGA 在 init 后出现 login（无需串口）

## [1.1.6] - 2026-07-20

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r21

### 变更
- OEM：强制关闭 `luci-light` / `luci-ssl*`（依赖已禁用的 `luci-app-firewall`），保留 `luci-base` + theme + `luci-mod-admin-full` + `luci-app-gfc`

### 升级
- 同 Major 直升：是
- 跨 Major 路径：无
- OTA 基线：1.1.0

### 验收探针
- manifest：`gfc-client - 1.1.0-r21`
- `.config` 无 `CONFIG_PACKAGE_luci-light=y`
- 镜像内无 `luci-light` / `luci-app-firewall`

## [1.1.5] - 2026-07-20

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r20

### 变更
- `package/install` 前刷新 `bin/targets/x86/64/packages` 中的 `kernel_*.ipk`（避免缺 kernel 导致全部 kmod 失败）
- 恢复脚本默认**不**跑整树 `package/compile`（可用 `GFC_FULL_PACKAGE_COMPILE=1` 选择全量）
- 关闭 ImmortalWrt `luci` meta / `firewall4` / fullcone / Realtek 树外驱动；LuCI 用 `luci-base` + theme + `luci-mod-admin-full`
- 强制 `libcap` + `libcap-bin`（`setcap`）；OEM opkg 源走 files overlay；去掉 CN 列表误放的 `google.com`
- 增加 `scripts/recover-package-install.sh` 一键恢复

### 升级
- 同 Major 直升：是
- OTA 基线：仍为 `1.1.0`

### 验收探针
- 构建机：`ls bin/targets/x86/64/packages/kernel_6.6.*~*.ipk`
- manifest：`gfc-client - 1.1.0-r20`
- `package/install` 成功

---

## [1.1.4] - 2026-07-20

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r19

### 变更
- OEM 镜像强制关闭 ImmortalWrt `luci` meta / `firewall4` / `luci-app-firewall` / `kmod-nft-fullcone` / `kmod-r8168`（避免 package/install 依赖链失败）
- 改用 `luci-base` + `luci-theme-bootstrap` + `luci-mod-admin-full` + `luci-app-gfc`
- rebuild：检测缺失/过期 `kernel_*.ipk` 时刷新 target packages

### 升级
- 同 Major 直升：是
- OTA 基线：仍为 `1.1.0`；本版以刷 OEM 固件为准

### 验收探针
- manifest：`gfc-client - 1.1.0-r19`
- 已装：`luci-base`、`luci-app-gfc`、`kmod-tcp-bbr`
- 未装：`firewall4`、`kmod-nft-fullcone`

---

## [1.1.3] - 2026-07-20

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r18

### 变更
- `gfc-client` ipk **不再**安装 `/etc/opkg/distfeeds.conf`（与 `base-files` 冲突导致 `package/install` 失败）；官方源仅由 `image/files` overlay 写入
- 强制关闭 ImmortalWrt `default-settings` / `default-settings-chn` / `kmod-nft-fullcone`，避免自编译 vermagic 下依赖失败

### 升级
- 同 Major 直升：是（`1.1.2` → `1.1.3`）
- 跨 Major 路径：无
- OTA 基线：仍为 `1.1.0`；本版以刷 OEM 固件为准

### 验收探针
- 固件 manifest：`gfc-client - 1.1.0-r18`
- `package/install` 无 distfeeds clash / fullcone / default-settings 错误
- `grep downloads.immortalwrt.org /etc/opkg/distfeeds.conf`
- `opkg list-installed | grep kmod-tcp-bbr`；`sysctl -n net.ipv4.tcp_congestion_control` → `bbr`

---

## [1.1.2] - 2026-07-20

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r17

### 变更
- OEM 固件 opkg 源改为官方 `downloads.immortalwrt.org` ImmortalWrt **24.10.6** x86/64（不再用 `mirrors.vsean.net`）
- 固件预装 `kmod-tcp-bbr` + `kmod-sched`，写入 `/etc/sysctl.d/12-gfc-bbr.conf`，首启启用 TCP BBR（`fq` + `bbr`）

### 升级
- 同 Major 直升：是（`1.1.1` → `1.1.2`）
- 跨 Major 路径：无
- OTA 基线：仍为 `1.1.0`；本版 BBR/opkg 源以 **刷 OEM 固件** 为准（Runtime OTA 可带上 distfeeds/sysctl，但 kmod 需镜像预装）

### 验收探针
- 固件 manifest：`gfc-client - 1.1.0-r17`
- `grep downloads.immortalwrt.org /etc/opkg/distfeeds.conf`（无 vsean）
- `opkg list-installed | grep kmod-tcp-bbr`
- `sysctl -n net.ipv4.tcp_congestion_control` → `bbr`

---

## [1.1.1] - 2026-07-19

### 级别
Patch

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r16

### 变更
- Runtime OTA：安装期不再中途停止/pkill `gfc-api`/`gfc-agent`，避免父进程管道 SIGPIPE 导致半装
- 安装日志落盘 `ota-install.log`；成功/失败 marker `ota-result.json`（重启控制面前写入）
- Agent 对已达目标版本或 marker 命中短路 ack，避免重复整包

### 升级
- 同 Major 直升：是（`1.1.0` → `1.1.1`）
- 跨 Major 路径：无
- OTA 基线：仍为 `1.1.0`；本版可 OTA 或刷 `1.1.0-r16` OEM 图

### 验收探针
- 见 [`notes/v1.1.1.md`](notes/v1.1.1.md) 验收检查清单
- 固件 manifest：`gfc-client - 1.1.0-r16`
- OTA 后：`/var/lib/gfc-client/state/ota-result.json` → `status=ok`

---

## [1.1.0] - 2026-07-16

### 级别
Minor（相对历史 v1.0.0 tag；本规范起始基线）

### 组件钉扎
- control_plane_api: 0.1.0
- node_agent: 0.3.1
- gfc_client: 1.1.0-r15

### 变更
- 线路/设备生命周期（绑定守卫、软重置、硬退役 reclaim）
- Runtime OTA 一期（制品库、单设备下发、进度轮询）
- VLESS 出口检测（国内直联 + SOCKS/节点双期望）

### 升级
- 同 Major 直升：是（Major 1）
- 跨 Major 路径：无（当前无 v2）
- OTA 基线：本版本；更旧无 OTA 能力的盒子须先人工 install.sh / 刷机

### 验收探针
- 客户端 `GET /api/v1/upgrade/status`
- `POST /api/v1/diagnostics/vless` 含 `expected_ip` / `socks_ip`
- 固件 manifest：`gfc-client - 1.1.0-r15`
