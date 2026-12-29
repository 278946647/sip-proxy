# ADR-0009 AWG 承载 UDP 与 QUIC 策略联动

- **状态**: 已批准，D1/D2/D4/D6 已实施并实机验证（2026-12-29）；网关/旁路语义与 AWG 实机验证待排期
- **日期**: 2026-12-29
- **关联文档**: [PROJECT_CONSTRAINTS.md](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)、[TRANSPARENT_MODE.md](file:///c:/Users/哈哈/sip-proxy/docs/TRANSPARENT_MODE.md)、[SINGBOX_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/SINGBOX_ARCHITECTURE.md)、[BYPASS_MODE.md](file:///c:/Users/哈哈/sip-proxy/docs/BYPASS_MODE.md)、[ADR-0008](file:///c:/Users/哈哈/sip-proxy/gfc-client/docs/ADR-0008-cn-rule-dataset-pipeline.md)
- **提出背景**: 下联 PC 访问 IPv6 站点（`ip.gs` / `ip.sb`）出现出口 IP 在代理与运营商国际出口之间跳变。实测定位为 **QUIC（UDP/443）绕过隧道直连出网**，根因是「TCP-only 劫持 + reality 传输不承载 UDP」的组合。ADR-0008 的 CN 数据线已把分流判定收敛到 IP 层，UDP 处置成为最后一个未定义面。本 ADR 固化「UDP 何时进隧道、QUIC 何时该拦、AWG 下如何接管」的架构决策。

---

## 1. 现状事实（2026-12-29 实机核查）

### 1.1 三种模式的 UDP 路径各不相同

| 模式 | 劫持实现 | UDP 是否进盒子 | 结果 |
|---|---|---|---|
| **透明** | `netdev gfc_trans` / `chain in_cpe` | **否**（只 fwd TCP） | UDP 桥接直出 WAN → **泄漏真实出口** |
| **网关** | `inet gfc` / `classify_non_tcp` 打 mark | **是**（mark 后进 `gfctun`） | reality 不承载 → QUIC 静默失败 + 握手超时 |
| **旁路** | 同网关（仅 `@customer_hosts` 生效） | **是** | 同网关 |

透明模式的 punt 规则（`chain in_cpe`）：

```
udp dport { 500, 1701, 4500 } accept              ← NAT-T 直通
udp dport 53  ... fwd to "gfc-ce-fwd"             ← DNS 上送
tcp dport 53  ... fwd to "gfc-ce-fwd"
meta l4proto tcp ether daddr set ... fwd to "gfc-ce-fwd"   ← 只有 TCP 被劫持
```

网关/旁路模式的分类（[gfc-routing.sh](../../gfc-client/deploy/immortalwrt/gfc-routing.sh) `chain classify_non_tcp` + `chain prerouting_mangle`）：

```
prerouting_mangle:  iifname $LAN_SET meta l4proto != tcp jump classify_non_tcp
classify_non_tcp:   ... udp dport { 53, 67, 68, 123 } return
                    ip daddr @ext_const / @ext / != @cn_ip  jump mark_proxy
mark_proxy:         meta mark set $MARK; ct mark set meta mark; accept
```

即网关/旁路的 UDP 会被打 mark 并进入 `table 2022` 默认路由；透明模式的 UDP 从不进入盒子。

### 1.2 实测：QUIC 导致出口跳变（192.168.50.21，透明模式）

对下联 PC（`192.168.88.197`，MAC `9c:2d:cd:cc:98:7b`）在 `br-trans` 抓包：

| 指标 | 加规则前 | 加规则后（临时验证） |
|---|---|---|
| 到 `104.21.14.176`（ip.gs）UDP/443 | **80 包** | 0 |
| 到 `104.21.14.176` TCP/443 | 2 包 | 接替（整体 TCP/443 244→**439**） |
| 公网回程 UDP/443 | 有真实回包（QUIC 真的联通了公网） | 0 |
| 规则计数器 | — | 70 包 / 119,648 字节 drop |
| 下联观察到的出口 IP | 107.155.15.180 ↔ 103.153.113.234 跳变 | **稳定 107.155.15.180** |

已排除项：IPv6（88 网段纯 v4，无全局地址）；DNS 分流（`192.168.88.1` 与盒子 unbound 对 `ip.gs` 返回完全相同的 `104.21.14.176` / `172.67.160.28`）；CN 集合误判（本地实测新旧两版列表均不含这些 CF 段，`nft get element` 也确认不命中）。

### 1.3 既有能力与缺口

- 透明模式的 `hitch_reply` 集合**已经定义了 UDP 维度**（`meta l4proto . ip daddr . udp dport . ip saddr . udp sport`），说明 UDP punt 曾被设计，只是当前生效规则未启用。
- 网关/旁路的 redirect 全部是 TCP-only（`meta l4proto tcp ... redirect to :$REDIRECT_PORT`），UDP 仅靠 mark 走路由。
- `transport=awg` 已实现：`awg0` 接口 + `table 2022` 默认路由 + masquerade + MSS 1240（[gfc-routing.sh](../../gfc-client/deploy/immortalwrt/gfc-routing.sh) `load_transport` / `active_egress_iface`）。AWG 是 WireGuard，**L3 UDP 隧道，天然承载 TCP/UDP/ICMP**。

---

## 2. 决策

### D1 · UDP 是否进隧道，由「隧道能否承载 UDP」决定

核心不变量：**UDP 只允许进入能承载 UDP 的隧道**。`transport` 是唯一判据。

| transport | 透明模式 | 网关 / 旁路 |
|---|---|---|
| `reality`（VLESS，TCP 传输） | punt **保持 TCP-only**，UDP 桥接直出（现状即正确，不需改动） | **必须改**：UDP 不再 `jump mark_proxy`，改为直连（现状会把 UDP 打进隧道然后失败） |
| `awg`（WireGuard，L3） | punt 扩展为 `meta l4proto { tcp, udp }`，UDP 与 TCP 同语义进盒子 | 现状已正确：UDP 打 mark → `table 2022` → `awg0` |

因此「同一个目的 IP，TCP 与 UDP 走向必须一致」这条只在 `awg` 下成立；`reality` 下 UDP 一律直连，这是由协议能力决定的**有意不一致**，必须在文档里写明，不能被误认为 bug。

### D2 · QUIC 策略与 transport 联动

`GFC_BLOCK_QUIC` 由「无条件默认开」改为**按 transport 决定默认值**，且只作用于 `udp dport 443`：

| transport | 默认 | 具体规则 |
|---|---|---|
| `reality` | **拦** | 透明：`in_cpe` 链 `udp dport 443 counter drop`（netdev ingress 无路由上下文，`reject` 不可用）；网关/旁路：`classify_non_tcp` 链 `ip daddr != @cn_ip udp dport 443 reject` |
| `awg` | **放行** | 不生成任何 QUIC 拦截规则，QUIC 作为普通 UDP 进隧道 |

边界必须明确：只拦 `UDP/443`；**`TCP/443` 永远放行**；CN 与私有目的命中 `no_steal_dst` / `@TO_CN` 时在拦截规则之前已 `accept`，国内 QUIC 不受影响。显式设置 `GFC_BLOCK_QUIC=1/0` 覆盖默认值，用于故障排查。

### D3 · AWG 掉线：fail-open（UDP 直连），只写文档不改 UI

`transport=awg` 且隧道断开期间，UDP 行为：

- **走直连**（fail-open），保证游戏、语音、QUIC 不瞬断；
- 代价是真实出口 IP 暴露，因此在 `SINGBOX_ARCHITECTURE.md` 与本 ADR 中明确记录该语义；
- **不选 fail-closed**：静默黑洞无法区分「隧道抖动」与「网络故障」，排障成本高于泄漏风险；
- **不新增 UI 提示**（2026-12-29 决策：仅文档约束，不扩展前端）；

### D4 · UDP 直连端口可配置，隧道套隧道永远直连

新增 `GFC_UDP_DIRECT_PORTS`（空格分隔，默认 `500 1701 4500 51820`），生成 `udp dport { ... } accept` 出现在所有 punt / 分类链的**最前面**，三种模式统一生效。

- `500 / 1701 / 4500`：L2TP / IPsec NAT-T，`in_cpe` 链已有，收敛到该变量；
- **`51820` 直连无讨论空间**：它既是外部 WireGuard 服务端端口，也是本项目 AWG 端点的端口。盒子自身到端点的流量由 `awg_output_exclude_rule` 排除，但**下联客户端连外部 51820** 只能靠本白名单；
- L2TP/IPsec/WireGuard 这类「UDP 承载 IP 隧道」的协议，即使 AWG 能承载也**禁止进隧道**：TCP-over-UDP-over-TCP 的重传叠加会造成 MTU 逐层收缩、队头阻塞与延迟抖动，工程上不可用；
- **该禁令与 transport 无关，AWG 下同样成立**（与"接管国际 UDP"并不矛盾：接管的是普通 UDP，不是隧道协议）。

### D5 · 不改表名 / 链名 / mark / hook

所有改动都落在既有结构内：

- 透明：`netdev gfc_trans` / `in_cpe` 链内增删规则；
- 网关/旁路：`inet gfc` / `classify_non_tcp` 链内增删规则；
- `MARK=0x2023`、`TABLE=2022`、`hook ingress priority -500`、`prerouting mangle` 全部保持不变。

### D6 · UDP 进入隧道后的系统参数显式化

- 实测本机默认值：`nf_conntrack_udp_timeout=60`、`nf_conntrack_udp_timeout_stream=180`（**不是 120**）；
- 脚本通过 `apply_udp_tuning()` 显式设置 `GFC_UDP_CONNTRACK_TIMEOUT`（默认 **180**）、`GFC_UDP_CONNTRACK_STREAM_TIMEOUT`（默认 **600**），在 `refresh-trans` 与网关/旁路 `apply_policy_table` 两条路径都会执行；
- `/proc/sys/net/netfilter/nf_conntrack_udp_timeout` 不存在时静默跳过（无 conntrack 模块的内核）；
- AWG MSS 保持 1240；QUIC 自带 1200 字节上限，无需额外分片处理。

---

## 3. 三种模式的目标语义（决策后）

| | 透明 | 网关 | 旁路 |
|---|---|---|---|
| TCP / 国外 | punt → sing-box → 隧道 | redirect → sing-box → 隧道 | 同网关 |
| UDP / 国外（`reality`） | 桥接直出（现状） | **改为直连**（现状是进隧道后失败） | 同网关 |
| UDP / 国外（`awg`） | **punt → 隧道（D1）** | mark → `awg0`（现状已成立） | 同网关（现状已成立） |
| QUIC / 国外 | `reality` 拦、`awg` 放行（D2） | 同左 | 同左 |
| CN / 私有 | `no_steal_dst` 直连 | `@TO_CN` 直连 | 同网关 |
| UDP 直连端口 | `accept`（D4） | `accept`（D4） | `accept`（D4） |
| AWG 掉线 | UDP 直连（D3） | 同左 | 同左 |

---

## 4. 风险

1. **UDP 全量进隧道后的性能未知**：WireGuard 单流加密，高并发 UDP 会话（BT、游戏大厅）吞吐与 CPU 占用必须实测；不达标则需按端口/对象组做 UDP 白名单放行。
2. **NAT 超时与回程状态**：UDP conntrack 过期会导致语音/游戏周期性重连，需实测确定超时值（D6）。
3. **fail-open 的真实 IP 泄露**：D3 明确接受，但必须在 UI 与文档双重告知，避免用户误以为"全局已加密"。
4. **透明模式 UDP punt 引入的新失败面**：UDP 从"桥接直通"变为"上送盒子再注入"，路径变长；盒子重启/脚本重载期间 UDP 会出现短暂中断，而此前 UDP 不受影响。
5. **`@cn_ip` / `no_steal_dst` 误判会被放大**：UDP 与 TCP 同语义后，CN 表误判将同时影响 UDP（例如阿里云海外段被判国内 → UDP 直连）。ADR-0008 已记录该数据问题，此处只是放大影响面。
6. **旁路模式未实测**：本次只在透明模式实机验证过；旁路与网关共用链但部署拓扑不同，需单独排期验证。

---

## 5. 实机验证清单（实施后必须逐项通过）

1. `nft list chain netdev gfc_trans in_cpe`：`transport=awg` 时含 `meta l4proto { tcp, udp }` 劫持规则，`transport=reality` 时为 `meta l4proto tcp`，且 UDP 直连端口例外在其之前；
2. `transport=reality` + 透明：下联连刷 `ip.gs` 10 次，出口稳定、无 UDP/443 公网回包（抓包 + 规则计数器双重确认），非 443 的国际 UDP 抓包可见桥接直出；
3. `transport=reality` + 网关：非 443 的国际 UDP **不进** `gfctun`（`ip route get <ip> mark 0x2023` 不指向 tun 或抓包确认直连），QUIC 被 `reject`；
4. `transport=awg`：QUIC 站点能通、抓包可见 UDP/443 经 `awg0` 出网、出口 IP 稳定为节点 IP，且**不存在**任何 QUIC 拦截规则；
5. UDP 直连端口：L2TP/WireGuard（含 51820）建连成功且流量不进隧道（`transport=awg` 下同样验证）；
6. `@TO_CN` 命中目的的 TCP 与 UDP 走向一致（仅 `awg` 下要求；`reality` 下 UDP 直连属预期）；
7. 三种模式下 `TO_CN`、`no_steal_dst` 元素数、`table 2022` 默认路由、`MARK` 均未被破坏；
8. AWG 断开 → UDP 直连可用；AWG 恢复 → UDP 自动回隧道；
9. 盒子重启后规则自动重建（`gfc-routing.sh` 持久化生效）。

---

## 6. 回滚

- 代码级：`GFC_BLOCK_QUIC=0` 关闭 QUIC 拦截；`GFC_UDP_PUNT=0`（新增开关）回退到「punt 只劫持 TCP」的旧语义；
- 数据面级：删除对应 nft 规则即可，不涉及表/链重建，无全局回滚需求；
- 版本级：脚本已备份机制（`.bak-*`）沿用 ADR-0008 的 `reload-cn` 链路。

---

## 7. 待定项

1. **`GFC_UDP_PUNT` 是否要独立开关**：若 UDP punt 在现网引发问题，需要能单独回退而不改代码；
2. **UDP conntrack 超时的最终取值**：需 AWG 压测后确定；
3. **UDP 是否要按对象组做白名单**：当前设计是"除例外端口外全部进隧道"，若实测性能不达标，需增加"UDP 代理对象组"细化；
4. **旁路模式实测排期**：需要一台旁路部署的盒子验证。

**已决（2026-12-29）**：UDP 策略**不暴露到 UI**，只在 `gfc.env` / 文档层约束；UI 仅在 DNS 服务页展示规则数据（ADR-0008），不承载 UDP 分流开关。

---

## 8. Lessons Learned（实施后回填）

### 8.1 已回填（2026-12-29 实施当日）

- **`sftp put` 会丢掉可执行位**：上传后的脚本是 `0644`，直接执行报 `Permission denied`。替换盒子上的 `gfc-routing.sh` 必须 `chmod 755`，且要在 `mv` 之后再 chmod（先 chmod 临时文件再 mv 也可以，但顺序容易忘）。`sh -n` 只校验语法，不校验权限。
- **默认 conntrack 值与文档假设不同**：实机为 `udp_timeout=60` / `stream=180`，此前按 120s 估算；所有"改为 X 秒"的描述都必须以 `/proc/sys/net/netfilter/*` 实测为准。
- **规则计数器不会自己增长**：`udp dport 443 counter drop` 装好后计数器是 0，必须有真实客户端流量才会累加。仅凭"计数器为 0"不能判断规则无效，反之"规则存在"也不能证明生效——两者都要结合客户端实测。
- **透明模式下 `reject` 不可用被再次确认**：netdev ingress 链尝试 `reject` 会直接报 `No such file or directory`，只能 `drop`，回落速度依赖浏览器 QUIC 超时（实测约一个握手周期）。
- **改动生效需要跑一次 `refresh-trans`**：替换脚本文件本身不改变已加载的 nft 规则，必须触发重放；`refresh-trans` 比重启数据面轻，且已有 bypass fib 日志可用于确认成功。

### 8.2 四组合验证挖出的实现缺陷（最重要的一条）

- **同一决策要在两套路由方案里各实现一次**：`classify_non_tcp` / `redirect_tcp` / `prerouting_mangle` 只属于 **`byst-redirect`** 方案；默认的 **`kernel-split`** 用的是完全不同的链（`prerouting_mangle_ct` / `prerouting_mangle_route` / `gfc_forward` / `output_mangle_route`）。第一版只改了前者，网关+kernel-split 下 UDP 仍被兜底规则 `ct mark $MARK` 打进隧道、QUIC 也无拦截——**只有把网关模式真正切出来跑才会暴露**，静态改代码看不出来。
- **教训固化**：任何涉及 `inet gfc` 报文分类的改动，必须同时在 `build_inet_policy_*`（byst-redirect）与 kernel-split 的 `prerouting_mangle_route` 两处落地，并在验证清单里写明"两种 routing scheme 各跑一次"。
- **拦截规则必须带 `counter`**：`reject`/`drop` 若不带计数器，事后无法证明命中，只能靠抓包；带上后 `nft list chain` 直接给出包数/字节数，是成本最低的可观测手段。
- **多路抓包不要共用一个 `killall tcpdump`**：三条 tcpdump 各自 `sleep N; killall tcpdump` 会互相提前终止（最短的那条把其他一起杀掉），造成"抓包为 0"的假象。正确做法是每条各自 `kill <pid>`，或用单条 `-i any` 加组合过滤。

---

## 9. 实施与验证状态（2026-12-29）

| 决策 | 代码 | 验证 |
|---|---|---|
| D1 透明 punt 按 transport 选择协议 | ✅ `udp_tunnel_capable()` 控制 `{ tcp, udp }` / `tcp` | ✅ 透明+reality：`meta l4proto tcp`；透明+awg：`{ tcp, udp }`，UDP/443 以 10.66.0.17 进隧道 |
| D1 网关/旁路按 transport 决定 UDP 走向 | ✅ `udp_bypass_rule`（byst-redirect）+ `udp_bypass_ks`（kernel-split） | ✅ 网关+reality：STUN `mark=0`、回包落 WAN IP（直连）；网关+awg：STUN 回包落 `10.66.0.17`（隧道） |
| D2 QUIC 按 transport 联动 | ✅ `block_quic_enabled()`，reject 带 `counter` | ✅ 网关+reality：counter 150 包 / 193,252 B 且 `gfctun` UDP/443 = 0；网关+awg：无 reject 规则，QUIC 30 包经 awg0 |
| D4 UDP 直连端口可配置 | ✅ `GFC_UDP_DIRECT_PORTS`，默认含 51820 | ✅ 两种模式实机均为 `udp dport { 500, 1701, 4500, 51820 } return` |
| D6 conntrack 超时显式化 | ✅ `apply_udp_tuning()` 两条路径 | ✅ 实机 180 / 600 |
| D3 fail-open | ✅ 逻辑上由 `udp_tunnel_capable()` 兜底 | 🟡 AWG 断线场景未单独构造 |
| D5 不改表/链/mark/hook | ✅ 仅链内增删 | ✅ 四组合下 `table 2022`、`MARK=0x2023`、`TO_CN` 6,443 均未变 |

**四组合实测矩阵（2026-12-29，192.168.50.21）**

| 组合 | QUIC(UDP/443) | 裸 UDP（STUN 19302/3478） | 出口 |
|---|---|---|---|
| 透明 + reality | `udp 443 counter drop`（70 包被丢） | 桥接直出（未进隧道） | 稳定 107.155.15.180 |
| 透明 + awg | 无拦截，UDP/443 进 `awg0`（源 10.66.0.17） | 进隧道 | 稳定 107.155.15.180 |
| 网关 + reality | `counter reject`（150 包被拒），`gfctun` 内 0 包 | `mark=0` 直连，回包落 WAN IP | 稳定 107.155.15.180 |
| 网关 + awg | 无拦截，30 包经 `awg0` | 回包落 10.66.0.17（隧道），`mark=8227` | 稳定 107.155.15.180 |
