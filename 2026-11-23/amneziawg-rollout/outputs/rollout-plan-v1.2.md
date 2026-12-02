# GFC AmneziaWG 三层隧道改造 · 可执行实施方案 v1.2

- 文档性质：**开发排期 + 改动清单 + 规范冲突回应**（不是可行性论证；论证见 `2026-11-23/architecture-options/outputs/architecture-options.md` §9/§10）
- 代码基线：`main` @ `03e7237`（产品版本 `v2.1.0`）
- 上一版：[`rollout-plan.md`](./rollout-plan.md) v1.1（**保留不覆盖**）
- 编写方式：只读代码分析 + 用户决策落地；**未修改任何代码或既有文档**
- 标注约定：**【决策】** 已由用户拍板；**【建议】** 推荐做法，需评审；**【待定】** 需真机验证或产品/运维确认，不得臆测；**【拟改】** 计划修改的既有文档，**本文件不执行**
- 估算单位：人日（person-day），量级区间；不含等待硬件/云资源的时间

## 变更记录

### v1.2（2026-11-24）本次修订

1. **nft 复用既有链路**：删除 v1.1 的 `MARK_AWG=0x2024` / `TABLE_AWG=2023` / 新增 `ip rule`。改为：盒子继续 `mark 0x2023 → table 2022`，**只切换 `table 2022` 的 `default` 设备**（`gfctun` ⇄ `awg0`）；节点继续 `mark 0x100 → table 100`，只新增 `iifname awg0` 匹配。
2. **三种模式全覆盖**：网关 / 旁路 / 透明全部纳入；三种模式**入口接管方式、mark、集合、punt 点、回程 MAC 表全部不变**，只换出口设备。新增 §1.2、§5.6。
3. **DNS 跟随业务隧道**：国际 DNS 上游在 `transport=awg` 时经 `0x2023 → table 2022 → awg0`；`transport=reality` 时回 `gfctun`。该变更需同步 `UNBOUND_ARCHITECTURE.md`，未经确认不实现（D-01）。
4. **Hy2 退出切换目标**：删除 `transport=hy2`、`hy2_transport_enabled`、`outboundPolicy=forceHy2`、`manualSwitchTargets` 中的 hy2。Hy2 维持既有 `live_mode` 现状，本迭代不改、不作为切换目标。
5. **新增 §2**：逐条回应 `spec-conflicts.md` 的 SC-01 ~ SC-11，标注「已解决 / 转审批 / 仍待定」。
6. **同步修订** §0 边界与决策、§1 数据流与不变量、§3 阶段、§4 改动清单、§5 配置骨架、§6 灰度、§7 测试、§8 风险、§9 工作量、§10 待定项、§11 文档同步清单、附录 A。
7. 正文不再出现任何“自动切换 / 自动回退 / 自动切回”动作；手动切换目标**只有 REALITY**。

### v1.1（2026-11-24）历史修订（保留摘要）

- 回退改为纯手动；盒子侧确定内核 kmod；核实 AWG 无协议层 FEC；新增研发治理约定；reality/hy2 互斥。v1.2 已按用户决策把 Hy2 移出传输与切换目标，v1.1 中与 Hy2 传输相关的设计**作废**。

---

## 0. 冻结边界与决策

### 0.1 本轮用户决策（不可再讨论）

| # | 决策原文要点 | 落地位置 |
|---|---|---|
| D1 | **AWG 要覆盖旁路模式、透明模式、网关模式三种；这三种模式在原有设计下已经跑通** | §1.2、§5.6；SC-01 标「已解决」 |
| D2 | **DNS 跟着业务隧道走 awg0**（意味着 `UNBOUND_ARCHITECTURE.md` 的固定路径要改，属于必须经用户确认的差异） | §5.7；D-01 审批项 |
| D3 | **手动切换目标暂时只定 REALITY，Hysteria2 保持现状、不进入切换目标** | §5.10；删除 Hy2 传输 |
| D4 | **nft 设计必须严格遵守：任何设计变动都要先列举差异、经用户确认后才能改** | §5.5、§5.6；`approval-diffs.md` |

### 0.2 已确认边界

| # | 边界 |
|---|---|
| B1 | GFC 盒子 ↔ 转发节点之间改用 **AmneziaWG 三层隧道**；盒子固件需重新编译集成 AmneziaWG；节点需具备一键部署 AmneziaWG 的能力 |
| B2 | 转发节点继续保留 sing-box，按源 IP 接管流量并送到对应 SOCKS 代理节点；现有 VLESS+REALITY 架构不变 |
| B3 | 每条 awg 线路分配**唯一内层 `/32`**，控制平台手动分配、系统自动下发；盒子把该线路的 LAN/客户流量全部 NAT 成该 `/32` |
| B4 | **回退只能由人工在后台一键执行**（本期目标只有 REALITY）：盒子/节点只做检测与告警，不得自动改变 `transport` |
| B5 | 盒子侧 AWG 的唯一实现为**内核 `amneziawg` kmod + `awg`/`awg-quick`**；awgm-box 不进入主线，只作对照实验记录 |
| B6 | AmneziaWG **不内嵌 FEC**；本期**不引入** Hysteria2 传输、不引入外层 FEC（UDPSpeeder 类）；弱网只做告警与人工切换 REALITY |

### 0.3 本方案采用的技术形态【决策】

| 项 | 选择 | 理由 |
|---|---|---|
| 盒子侧 AWG 实现 | **内核 `amneziawg` kmod + `awg` / `awg-quick`**，接口名 `awg0` | 需要内核转发、MTU/分片控制、与既有 nft/策略路由协同 |
| 节点侧 AWG 实现 | 同上，Ubuntu PPA `ppa:amnezia/ppa` 安装 `amneziawg` | 与现有 systemd/nftables 运维模型一致 |
| 节点接客方式 | 复用现有 `tproxyIface` 机制，取值 `awg0`；sing-box `tproxy` 入站不变 | 代码里已有 `connectMode=openvpn → tun0` 的同构先例 |
| 出口替换方式 | **不新增 mark / 不新增路由表**；`table 2022` 的 `default` 在 `gfctun` 与 `awg0` 间切换 | 满足 D4 红线，且三模式入口全部沿用 |
| 线路分流键 | `transport=awg` 的线路以 **内层 `/32`** 作为 `source_ip_cidr` 分流依据；`auth_user` 仅用于 reality | AWG 无用户名字段，源 IP 是唯一稳定标识 |
| 备用传输 | 保留 `gfctun` + sing-box 的 VLESS/REALITY；**切换由后台人工执行，目标只有 reality** | D3 |
| 配置下发 | 控制面统一渲染 node payload 与 client payload，均带 `transport` 与 `configSchemaVersion` | 与现有 `payload_version()` + ack 机制一致；transport 只能由控制面 payload 改变 |

### 0.4 对照实验记录：awgm-box（不进入主线）

- **结论**：`amneziawg` kmod + `awg-quick` 为唯一实施路径。awgm-box 仅作为对照实验保留记录（系统 TUN 接口名不可配置、`stack` 无枚举、绕过 router），不产生主线代码分支，不进入固件包。
- awgm-box **不作为 kmod 构建失败时的降级方案**。若某型号盒子无法构建 kmod，则该型号不纳入本期 AWG 灰度（型号准入【待定】），继续使用 REALITY。

### 0.5 明确不在本期范围

- 转发节点操作系统替换为 ImmortalWrt（仍为 Ubuntu）。
- 去掉节点 sing-box 或替换 SOCKS 上游协议。
- IPv6 双栈 AWG（本期仅 IPv4 内层；IPv6【待定】）。
- 多租户/站点作用域模型。
- **Hysteria2 作为 transport 或切换目标**（D3：保持现状，不进入本期）。
- **AWG 协议层 FEC**（已核实不存在）与**外层 FEC 叠加**（已否决）。
- **任何自动 transport 切换**（含健康检查触发、自动回退、自动切回）。
- fake-ip（首期不启用）。

---

## 1. 目标数据流

### 1.1 统一出口模型（本版核心）

盒子侧只保留一条策略链：**`mark 0x2023` → `table 2022` → `default dev <active egress>`**。

- `transport=reality`：`<active egress> = gfctun`（现状，不变）。
- `transport=awg`：`<active egress> = awg0`。
- 切换 transport = 用 `ip route replace default dev <iface> table 2022` 改写这一条默认路由；**不新增 mark、不新增表、不改分类规则**。
- 三种模式的区别只在“流量如何被接管并打上 `0x2023`”，**接管方式全部保持现状**。

### 1.2 三种模式的入口与出口

> 三种模式的入口/接管方式全部保持不变；本迭代只改变“被接管流量从哪个接口出去”。

| 模式 | 入口与接管（**不改**） | 出口指向 `awg0` 的方式 |
|---|---|---|
| 网关 `gateway` | LAN 客户端 → 既有 nft forward 分类 → `mark 0x2023` → `table 2022` | `table 2022` 的 `default` 改为 `dev awg0`；LAN→awg0 方向 SNAT 成线路 `/32` |
| 旁路 `bypass` | `@customer_hosts` 从 WAN 进入 → 既有分类 → `mark 0x2023` → `table 2022` | 同上；仅对被代理的客户流 SNAT 成 `/32`；`@customer_hosts` 录入与 WAN 入口规则不变 |
| 透明 `transparent` | 既有一期偷流：国际 TCP + DNS 经 `netdev gfc_trans` punt → `veth gfc-ce` → 既有 inet 分类 → `mark 0x2023` → `table 2022` | 同上；**偷流范围、punt 点、回程 MAC 表全部不改**；UDP/QUIC 仍 L2 直通 |

三种模式的共同约束：

1. 接管判定、`@customer_hosts`、`@bypass_ip`、`@TO_RFC1918`、`to_cn` 的 `return` 顺序全部不变。
2. SNAT 只作用于“已被打上 `0x2023` 且即将从 `awg0` 出去”的流量；不得对未代理流量做 SNAT。
3. 透明模式的 punt 目的地仍是既有 inet 分类链，**不新增 punt 架构**；回程仍由既有 conntrack + 主机表完成。
4. 旁路模式 `output_mangle_route` 对 `@customer_hosts` 的清 mark 规则保持不变；封装流量（到节点公网 IP 的 UDP）必须额外 `return`/清 mark，避免自环。
5. 三种模式都必须能在 `transport=reality` 与 `transport=awg` 之间人工切换；切换只改 `table 2022` 的 `default` 设备。

### 1.3 AWG 隧道内部路径

```
（任一模式已打上 0x2023）
  → 盒子 table 2022：default dev awg0
  → 盒子 postrouting：snat ip to <awg_inner_ip>（仅 0x2023 且 oifname awg0）
  → 盒子 mangle：awg0 出方向 TCP SYN MSS clamp 1360
  → AmneziaWG(UDP) 加密隧道（封装包发往节点公网 IP:awgPort，必须 return 不被打标）
  → 节点 awg0（内核解密，peer allowed_ips = 该 /32）
  → 节点 nft：iifname awg0 → mark 0x100 + tproxy :12345（counter）
  → 节点 sing-box tproxy 入站
  → route：source_ip_cidr == /32 → 对应 client-{lineId} socks outbound
  → 上游 SOCKS 代理 → 目标
```

- 回程：节点 sing-box 以原始 5 元组回包 → 目的 `/32` → 命中 awg0 的 cryptokey route → 隧道回盒子 → conntrack 反 NAT → 原始客户端。
- 节点原有 VLESS/REALITY(8443/tcp)、Hysteria2(18443/udp) 入站与 AWG(UDP 自定义端口) **并存**。
- 盒子 `awg0.conf` 必须 `Table = off`：隧道默认路由只存在于策略表 2022，主表不得出现 `default dev awg0`。

### 1.4 REALITY 路径（现状，不变）

- 盒子 `gfctun` + `mark 0x2023` + `table 2022`；节点按 `auth_user` 分流。
- 该路径是 AWG 的**唯一手动切换目标**（D3），不是自动回退目标。

### 1.5 关键不变量

1. 一个 line 只对应一个盒子、一个 `/32`、一个 AWG peer。
2. 同一节点内 `/32` 全局唯一；不同节点可复用同一地址空间。
3. 节点的 `awg0` 只承接 `transport=awg` 的线路；reality 线路的流量不得进入 awg0。
4. 盒子任一时刻只有一个“活动传输”；`gfctun` 与 `awg0` 都必须保持可启动，便于人工切换。
5. 所有配置下发以 `payload_version` 为准；两端参数不一致必须拒绝应用，而不是“尽力而为”。
6. **transport 只能由控制面 payload 驱动改变**；盒子本地健康检查只产生状态与告警，不得写入 transport。
7. **不得新增 mark、不得新增路由表**；`0x2023` / `table 2022` / `0x100` / `table 100` 为固定契约。
8. 三种模式的入口接管方式不得因 AWG 而改变；改动只允许发生在“出口设备”与“出口 NAT/MSS”。
9. `transport=reality` 时出站固定 VLESS/REALITY；**不得用 `urltest` 或负载均衡在传输之间自动挑选**。

### 1.6 Hy2 现状（本期不改）

- Hysteria2 仍按既有 `live_mode`（含 `live_all_hy2`）工作，本迭代**不新增 `transport=hy2`**、不新增 `hy2_transport_enabled`、不把 Hy2 列入 `manualSwitchTargets`。
- `docs/TEST_PLAN.md` 对 Hysteria 的“未验证 / 不得当作已交付”结论保持不变；本期不改变该状态。
- 弱网场景只做**告警 + 建议人工切换到 REALITY**；不把 Hy2 作为建议目标。

---

## 2. 对 v1.1 规范冲突的逐条回应（SC-01 ~ SC-11）

> 对应 `spec-conflicts.md`。状态只有三种：**已解决** / **转审批** / **仍待定**。

### 2.1 状态总表

| 编号 | 原问题 | v1.2 状态 | 依据 / 去向 |
|---|---|---|---|
| SC-01 | AWG 只覆盖网关模式 | **已解决** | §1.2 三模式全覆盖；入口不改，只换出口 |
| SC-02 | 新增 mark/table 未审批 | **已解决（原则）+ 转审批（剩余差异）** | 删除 `0x2024`/`2023`；剩余 nft 差异见 D-03/D-04/D-05/D-06 |
| SC-03 | 节点 sing-box 新增 `/32` route rules | **转审批** | D-02；先改 `SINGBOX_ARCHITECTURE.md` |
| SC-04 | unbound 上游改走 awg0 | **转审批** | D-01；决策已定，文档差异需确认 |
| SC-05 | 固件新增 `nftables` 包 | **已解决（删违规项）+ 转审批（新增包）** | 删除 `CONFIG_PACKAGE_nftables`；D-07 |
| SC-06 | 未定级、未更新矩阵/CHANGELOG | **转审批（发布时执行）** | 定级 Dataplane-Arch；D-08 |
| SC-07 | `transport=hy2` 与 `live_mode` 双真相 | **已解决** | D3：删除 Hy2 传输，只保留 `live_mode` |
| SC-08 | Hy2 未验收却当生产目标 | **已解决** | D3：Hy2 不是切换目标；TEST_PLAN 状态不变 |
| SC-09 | 用户策略 `proxy` 打标与 awg 冲突 | **已解决** | 复用同一 `0x2023`，合成规则不变 |
| SC-10 | OTA / `PKG_RELEASE` / `min_firmware_version` | **转审批（发布时执行）** | D-08 + §10 待定项 |
| SC-11 | 测试门禁遗漏 DNS/E2E/长稳 | **已解决（计划层）** | §7 增加 `verify-dataplane-dns.sh`、E2E-A/D 变体、长稳 |

### 2.2 逐条说明

**SC-01 → 已解决。**
原方案只对 LAN forward 打标并 SNAT，等于只覆盖网关模式。v1.2 把三种模式统一到“既有入口分类 → `0x2023` → `table 2022` → 出口设备”模型：网关保持 LAN forward，旁路保持 `@customer_hosts` 从 WAN 进入，透明保持既有 punt（`netdev gfc_trans` → `veth gfc-ce` → inet 分类）。三种模式的接管规则、集合、punt 点、回程 MAC 表**一行不改**，只把 `table 2022` 的 `default` 指向 `awg0`。因此不需要另立 punt 架构，也不需要限定 gateway。灰度范围恢复为“全部可升级线路（按模式分别抽样）”。

**SC-02 → 原则已解决，剩余差异转审批。**
用户红线（D4）是“不新增 mark、不新增路由表”。v1.2 删除 `MARK_AWG=0x2024` 与 `TABLE_AWG=2023`，复用 `0x2023`/`table 2022`。仍属 nft 设计变动、必须走差异清单的只有：
- `table 2022` 的 `default` 设备在 `gfctun` / `awg0` 间切换（D-03）；
- 出口 SNAT 到 `/32`、MSS clamp、封装排除（D-04）；
- 节点 `iifname awg0` 的 TPROXY 匹配（D-05）；
- 三模式出口映射在 `BYPASS_MODE.md` / `TRANSPARENT_MODE.md` / `NFT_ARCHITECTURE.md` 的登记（D-06）。
以上均为“匹配条件/出口设备”级别，**不新增 mark、不新增表**。

**SC-03 → 转审批。**
节点仍需为 awg 线路生成 `source_ip_cidr = /32` 的 route rule（AWG 无 `auth_user`）。这是 sing-box route rules 变更，按 `SINGBOX_ARCHITECTURE.md:17-18` 必须先审批并更新文档。方案不再绕过：D-02 列出规则位置、顺序与与 `auth_user` 规则的共存方式；审批前不改 `singbox.py`。

**SC-04 → 转审批。**
D2 已决定 DNS 跟随业务隧道。落地为：`transport=awg` 时国际 DNS 上游命中 `0x2023` → `table 2022` → `awg0`；`transport=reality` 时回 `gfctun`。LAN `:53` 仍只由 unbound 承接。该变更修改 `UNBOUND_ARCHITECTURE.md` 的固定路径条款，D-01 给出差异、替代方案与回滚；**未确认前不实现**。

**SC-05 → 违规项已删除，新增包转审批。**
v1.2 包清单删除 `CONFIG_PACKAGE_nftables`（数据面已有 `nftables-json`）；`kmod-wireguard` 已在 r16 镜像，不重复新增、不 enable。需要新增的只有 `kmod-amneziawg` 与 `amneziawg-tools`（实际包名以构建验证为准），按 `gfc-firmware-build.mdc:75-80` 走差异表 + 4 处清单同步 + 「确认修改」，见 D-07。

**SC-06 → 转审批（发布时执行）。**
本次新增 `transport` 契约属数据面变更，定级 **Dataplane-Arch（至少 Major）**，通道为固件/人工，不得伪装成普通 Runtime OTA Patch。交付物包括 `VERSION_MATRIX.json`、`CHANGELOG.md`、`check_release`；`min_firmware_version` 只做渲染期快速拒绝，权威以矩阵为准（同时消解 SC-14）。见 D-08。

**SC-07 → 已解决。**
删除 `transport=hy2` 后不存在“两套强制 Hy2”的入口；Hy2 只由既有 `live_mode` 表达。控制面渲染只有一个合成点，不新增 `outboundPolicy`。

**SC-08 → 已解决。**
Hy2 不进入 `manualSwitchTargets`，不作为弱网默认建议，`TEST_PLAN.md` 的“未验证”状态不变。切换目标只有 REALITY（D3）。

**SC-09 → 已解决。**
由于 awg 复用 `0x2023`，用户策略 `proxy` 动作的输出 mark 与传输 mark 是同一个，不存在“同一包被打两个 mark”的合成问题；`usr_dom_*`、`bypass_ip`、`ext_const` 的优先顺序保持现状，无需改 `USER_POLICY_ROUTING.md` 的动作空间。

**SC-10 → 转审批（发布时执行）。**
- 试编/排错不 bump 版本、不 bump `PKG_RELEASE`；
- 正式发版且含固件内容时 `PKG_RELEASE` +1；
- 内核模块 + 固件走**固件/人工通道**，不走 Runtime OTA Patch；
- OTA 安装保持异步 + 状态轮询 + 失败回滚；
- `min_firmware_version` 对齐 `VERSION_MATRIX.json` 的组件地板（D-08）。
OTA 具体通道与批次仍列 §10 待定项（T-OTA）。

**SC-11 → 已解决（计划层）。**
§7 验收门禁新增：
- 设备验收必须跑 `verify-dataplane-dns.sh`（或等价命令），并覆盖三种模式；
- E2E-A（网关跨境）与 E2E-D（故障与安全）各增加 awg 变体；
- 长稳用例覆盖 awg 重连、模块卸载/重装、断电恢复；
- 回归清单仍为“单元 + E2E-A + E2E-D”。
用例尚未执行，执行属 P7。

### 2.3 附带处理的 SC-12 ~ SC-16

| 编号 | 处理 |
|---|---|
| SC-12 | `transport.json` 落 `/etc/gfc-client/lib/state/`，`awg0.conf` 落 `/etc/gfc-client/`；D-09 登记到 `CLIENT_STATE.md` |
| SC-13 | 全文统一三种词：**配置回滚**（apply 失败）、**传输切换**（人工换 transport）、**固件回退**（刷回旧固件）；禁止用“回滚”指传输切换，禁止调用 `--rollback-network` |
| SC-14 | `min_firmware_version` 仅渲染期拒绝；权威判定用 `VERSION_MATRIX.json` + 设备上报组件版本（并入 D-08） |
| SC-15 | 统一称“AWG 隧道内层标识 `awg_inner_ip`”；线路主键仍是 `line_id` / `tid` |
| SC-16 | 在 `NFT_ARCHITECTURE.md` 接口/策略路由清单登记 `awg0`；在 `NODE_AGENT.md` 登记节点侧 `awg0`（并入 D-03 / D-06） |

### 2.4 仍需用户确认的审批项

共 **11 条**，详见 [`approval-diffs.md`](./approval-diffs.md)：D-01 ~ D-11。审批前不得修改对应生成器与既有规范。

---

## 3. 分阶段实施计划

### 3.1 阶段总览

| 阶段 | 目标 | 依赖 | 可并行 | 估算（人日） |
|---|---|---|---|---|
| P0 | 契约冻结、审批闭环与实验环境 | 无 | — | 2–3 |
| P1 | 控制面数据模型 / 渲染 / API / 切换入口 | P0 | 与 P6 并行 | 5–8 |
| P2 | 节点侧 AWG 服务端 + 一键部署 | P0；P1 的 payload 契约 | 与 P3 并行 | 6–9 |
| P3 | 盒子固件 AWG + 三模式出口 + 编排 | P0；P1 的 client payload 契约 | 与 P2 并行 | 9–13 |
| P4 | 健康检测 / 可观测性 / 手动切换 | P2、P3 | 部分与 P5 并行 | 5–7 |
| P5 | DNS 跟随业务隧道 + 三模式一致性 | P3 | 可与 P4 并行 | 4–6 |
| P6 | 安全债（设备 API / 口令 / OTA） | 无 | 全程并行 | 6–9 |
| P7 | 灰度、验收、运维移交 | P1–P6 | — | 6–9 |
| P8 | 文档与 runbook 收尾 | 随阶段 | 全程 | 2–3 |

**总量级：45–67 人日；含 25% 不确定性上浮后 56–84 人日。** 最高不确定性在 P3（固件内核模块 + 三模式回归）与 P2（云内核/DKMS）。

> 与 v1.1 的差异：P1 去掉 Hy2 接入（约 −1~2 人日）；P3 增加三模式出口回归；P5 因 DNS 跟随隧道增加验收工作量。

### 3.2 依赖关系

```
P0 ──┬─> P1 ──┬─> P2 ──┐
     │        └─> P3 ──┼─> P4 ──> P7
     │                 └─> P5 ──┘
     └─> P6 ────────────────────┘
P8 随各阶段滚动
```

- P2 与 P3 在 P1 契约冻结后并行；两者只通过 payload schema 耦合。
- P4 的健康探针契约可与 P2/P3 的实现并行定义。
- P5 依赖 P3 的 `awg0` 出口可用。
- P6 不依赖数据面，但**必须在 P7 全量灰度前完成**；设备 API 鉴权与 OTA 校验必须在 B1 前完成。

### 3.3 各阶段完成判据

#### P0 契约冻结、审批闭环与实验环境（2–3 人日）

工作项：
- 冻结 payload schema（node / client 两份），写进文档并打 `configSchemaVersion`。
- 冻结 `Line.transport` 取值：**只有 `reality`（默认）/ `awg`**；不引入 hy2。
- 冻结 `/32` 字段命名（`awg_inner_ip`）与 AWG 参数块命名。
- **逐条走完 `approval-diffs.md` D-01 ~ D-11 的确认**；未确认项不得进入 P1 之后的实现。
- 记录 FEC 核实结论与“本期不引入 Hy2 传输”的边界。
- 准备实验环境：1 台 Ubuntu 云节点（可装 headers）+ 网关/旁路/透明三种盒子各 1 台（可刷自编译固件）+ 测试线路。
- 定义健康检测字段、阈值与告警级别（§5.9）；明确“只检测、不自动切换”。
- awgm-box 不进入排期，也不作为完成判据。

完成判据：
- schema 文档评审通过，节点/盒子/控制面三方对字段名与必填性无歧义。
- D-01 ~ D-11 每条都有明确结论（确认 / 否决 / 暂缓），未确认的不开工。
- 实验节点 `modinfo amneziawg` 成功；三种模式盒子刷入含 kmod 的测试固件后 `ip link add awg0 type amneziawg` 成功（或明确记录失败原因）。
- 指标采集脚本能在两端各采到一次 peer dump 与 nft counter。
- 健康状态能上报到控制面并生成一条告警，且不改变 `transport`。

#### P1 控制面数据模型 / 渲染 / API（5–8 人日）

工作项：
- 新表/字段与迁移（§4.1）。
- `build_node_payload` / `build_client_payload` 增加 `transport` 与 awg 块。
- 线路创建/更新、`/32` 分配、密钥生成、参数版本、兼容性校验。
- 手动切换 API（目标仅 reality；原因、前后状态、审计）与健康状态字段。
- 管理 API 与审计。

完成判据：
- 新建一条 `transport=awg` 线路能自动生成 `/32`、密钥对、参数版本，并在 `config-preview` 中看到完整 awg 块。
- 重复 `/32`、越界地址、与节点网关冲突会被拒绝并返回明确错误码。
- `target` 只接受 `reality`；传 `awg` 或 `hy2` 一律拒绝并说明原因。
- `transport=reality` 线路的 payload 与改造前逐字节一致（回归快照测试）。
- 手动切换接口能记录操作人、原因、前后 transport、配置版本与验证结果；未带原因或未确认影响面时拒绝。
- 所有新增写操作进入 `OperationLog`。

#### P2 节点侧 AWG 服务端 + 一键部署（6–9 人日）

工作项：
- `awg0` 配置渲染、`awg-quick` 启停、peer 下发。
- nft/策略路由把 `awg0` 接入现有 TPROXY 路径（复用 `0x100` / `table 100`）。
- 一键安装/回滚脚本，幂等，失败不影响 reality。
- 指标采集。

完成判据：
- 同一节点上：reality 线路在 AWG 安装前后均可正常连通；`gfc-sing-box` 未被非预期重启。
- `nft list table inet gfc` 中存在 `iifname "awg0"` 的 tproxy 规则，且 counter 随测试流量增长；`0x100` / `table 100` 未变。
- 重复执行安装脚本 3 次无副作用；`--rollback` 后 awg0 消失、reality 仍可用。
- 节点重启后 awg0 自动恢复，peer 握手在 30s 内完成。

#### P3 盒子固件 AWG + 三模式出口 + 编排（9–13 人日）

工作项：
- 固件包集成 kmod/tools；`awg0` 配置渲染与 procd 服务。
- `gfc-routing.sh` 支持 awg 传输：只切换 `table 2022` 的 `default` 设备、出口 SNAT 到 `/32`、MSS clamp、封装排除。
- **三种模式回归**：分别验证入口接管不变、只换出口；透明模式确认 punt 点与回程 MAC 表未变。
- orchestrator 应用配置、应用失败回滚（配置回滚，不是传输切换）、响应控制面 transport 变更（**无本地自动决策**）；payload 兼容性拒绝。
- 状态上报（含健康指标，只读）。

完成判据：
- 三种模式各自收到 `transport=awg` payload 后：`awg0` 起来、节点侧源地址为 `/32`、业务连通、入口规则与改造前一致。
- 收到 `transport=reality` payload 后 `table 2022` 的 default 回到 `gfctun`，行为与改造前一致。
- 收到不兼容 payload（老固件/缺字段）时不应用、保持上一份可用配置，并上报明确错误。
- 盒子重启/断电恢复后自动回到最近一次成功配置。
- 人为制造健康告警/模块缺失，盒子的 `transport` 与路由不发生变化，只上报状态。
- 透明模式：UDP/QUIC 仍 L2 直通；偷流范围未扩大。

#### P4 健康检测 / 可观测性 / 手动切换（5–7 人日）

工作项：
- 两端 peer 级指标、nft/conntrack 计数、探针（只读采集）。
- 健康判定与告警（阈值、去重、静默、升级），**不包含任何自动切换动作**。
- 控制面展示：线路健康状态、告警中心、前后状态对比。
- 后台一键手动切换流程：目标固定为 REALITY、原因、影响确认、执行、验证、审计。

完成判据：
- 人为阻断 AWG UDP 后，控制面在约定时间内出现该线路告警，**transport 保持不变**。
- 恢复 UDP 后告警可人工关闭；系统不自动切换、不自动切回。
- 运维可在后台完成一次 AWG → REALITY 手动切换：有操作人、原因、前后状态、验证结果与审计记录。
- 控制面能看到：握手龄、tx/rx 增量、peer 数、`/32` 维度流量、健康状态与切换历史。
- 不存在任何“连接状态”字段（只允许 peer/会话计数与时间戳）。

#### P5 DNS 跟随业务隧道 + 三模式一致性（4–6 人日）

工作项：
- `UNBOUND_ARCHITECTURE.md` 差异确认后，实现“国际 DNS 出口随 active transport”。
- 确保 unbound 上游/DoT 不被 `bypass_ip` / `to_cn` / `ext` 提前放行；不得直连 WAN。
- 节点侧 `iifname awg0` 的 `:53` 保持 `hijack-dns` → SOCKS DoH。
- 三种模式分别验证 DNS 落点。

完成判据：
- 盒子 LAN 客户端 `dig` 的解析请求实际经 awg0 到达节点（nft counter + 节点抓包证明）。
- 切回 reality 后解析请求回到 gfctun。
- 域名分流在 AWG 与 REALITY 两条路径下结果一致（同一测试域名集合）。
- `verify-dataplane-dns.sh` 三种模式均通过，无 DNS 泄漏。
- 不启用 fake-ip。

#### P6 安全债（6–9 人日）

范围与判据见 §4.6。完成判据：设备管理 API 未授权请求全部 401/403；`setup-hint` 不再泄露初始口令；出厂 root 口令每台唯一且首登强制改；OTA 校验缺失时拒绝安装。

#### P7 灰度与验收（6–9 人日）

判据见 §6、§7。完成判据：灰度批次全部达到健康判据；线路级手动切换演练成功；三种模式各批次抽样通过；runbook 可被未参与开发的运维独立执行。

#### P8 文档与 runbook 收尾（2–3 人日）

- 完成 §11 的文档同步；`VERSION_MATRIX.json` / `CHANGELOG.md` 在正式发版时更新。
- runbook 包含三种模式的排障与切换步骤。

---

## 4. 改动清单（按仓库模块）

> 说明：行号仅用于快速定位，实施时以函数名为准。标 **【新增】** 的为新建文件/函数；标 **【改】** 的为现有文件修改。所有 `docs/` 与 `.cursor/rules/` 的改动均属**拟改**，需按 `approval-diffs.md` 确认后执行。

### 4.1 控制面 `gfc-platform/control-plane/api/app`

#### 4.1.1 数据模型 `models.py`【改】

| 对象 | 改动 |
|---|---|
| `Line` | 新增 `transport`（`String(16)`，默认 `"reality"`，取值 `reality` / `awg`）；新增 `awg_inner_ip`（`String(45)`，可空，节点内唯一）；新增 `awg_params_version`（`Integer`，可空）；新增 `transport_override`（`String(16)`，可空，人工强制的当前 transport）；新增 `transport_updated_at` / `transport_updated_by`；新增 `min_firmware_version`（`String(32)`，可空） |
| `Line`（明确不做） | **不新增** `hy2_transport_enabled`；**不引入** `transport=hy2` |
| `Node` | 新增 `awg_config_json`（`Text`，服务端密钥/端口/参数/池）；新增 `awg_capable`（`Boolean`，默认 false）；新增 `awg_kernel_version`（`String(64)`，上报）；新增 `awg_pool_cidr`（`String(64)`，可空，默认建议 `10.66.0.0/16` 按节点切分） |
| **`AwgPeer`【新增表】** | `id`、`line_id`（unique, FK）、`node_id`（FK）、`inner_ip`（unique with node_id）、`public_key`、`private_key_enc`（加密存储）、`preshared_key_enc`、`status`（`active` / `rotating` / `revoked`）、`key_version`、`rotated_at`、`revoked_at`、`created_at` |
| **`TransportSwitchLog`【新增表】** | `id`、`line_id`、`operator_id`、`from_transport`、`to_transport`、`reason_category`、`reason_text`、`before_state_json`、`after_state_json`、`result`（`pending` / `applied` / `verified` / `failed` / `superseded`）、`requested_at`、`applied_at`、`verified_at`、`note`（`superseded` 表示被后续人工操作覆盖，**不存在系统自动回滚**） |

约束：
- `UniqueConstraint("node_id", "inner_ip", name="uq_awg_peer_node_ip")`。
- 迁移脚本必须幂等（参考现有 `migrate.py` 风格）。
- 任何 `transport` 变更必须写 `TransportSwitchLog`，且只能经由 §4.1.3 的手动切换接口。

#### 4.1.2 Schema `schemas.py`【改】

- `LineCreateIn`：新增 `transport`（创建时一次性确定）、`awg_inner_ip`（可空，空则服务端分配）、`min_firmware_version`。
- `LineUpdateIn`：新增 `awg_inner_ip`、`min_firmware_version`；**不得包含 `transport`**。
- `LineOut` / `LineDetailOut` / `LineListItem`：新增 `transport`、`awg_inner_ip`、`awg_public_key`（**不回显私钥**）、`awg_params_version`、`healthStatus`、`lastTransportSwitchAt`。
- 新增 `AwgProfileIn/Out`、`AwgPeerOut`、`AwgRotateIn`、`AwgRevokeOut`。
- 新增 `TransportSwitchIn`：`target`（**只接受 `reality`**）、`reasonCategory`（`udp_blocked` / `packet_loss` / `latency` / `maintenance` / `other`）、`reasonText`（必填）、`confirmImpact`（必须为 true）、`expectedFromTransport`（乐观锁）。
- 新增 `LineHealthOut`：`status`（`healthy` / `degraded` / `critical` / `unknown`）、`metrics`、`thresholds`、`evaluatedAt`。
- 校验：`transport` 用 `pattern="^(reality|awg)$"`；`awg_inner_ip` 校验为单主机 `/32`；`target` 用 `pattern="^reality$"`。

#### 4.1.3 管理 API `admin.py`【改】

| 位置 | 改动 |
|---|---|
| `create_line`（约 `:815`） | 按 `transport` 分支；awg 时校验/分配 `/32`、生成密钥与 PSK、写 `AwgPeer`、设置 `min_firmware_version`；失败整体回滚 |
| `update_line`（约 `:880`） | **禁止直接 patch `transport`**；变更只能走 `POST /lines/{id}/switch-transport`；其余字段修改触发配置版本变更 |
| `preview_node_config`（约 `:700`） | 输出 awg 块（服务端私钥脱敏）与 peer 列表 |
| 新增 `GET /nodes/{id}/awg` | 节点 AWG 配置摘要、端口、参数版本、peer 数、`/32` 使用率 |
| 新增 `PUT /nodes/{id}/awg` | 启用/禁用、端口、MTU、参数版本；`write_critical` |
| 新增 `POST /nodes/{id}/awg/rotate-params` | 生成新参数版本；两阶段下发计划（先节点、后盒子） |
| 新增 `POST /lines/{id}/awg/rotate-keys` | 生成新密钥对，进入 `rotating`，支持双 peer 重叠窗口 |
| 新增 `POST /lines/{id}/awg/revoke` | 吊销 peer、释放 `/32`（需盒子已下线或已切换） |
| 新增 `GET /lines/{id}/awg` | 单线路 awg 详情（不返回私钥） |
| **新增 `POST /lines/{id}/switch-transport`** | **手动切换唯一入口**：`target` 只接受 `reality`；校验并发 `expectedFromTransport`；health 只作展示与快照，**不作为拒绝条件**；写 `TransportSwitchLog`；返回切换请求 ID 与前后状态快照 |
| **新增 `GET /lines/{id}/health`** | 健康状态、指标、阈值、最近评估时间；**只读，不触发切换** |
| **新增 `POST /lines/{id}/switch-transport/{switchId}/verify`** | 人工确认并记录验证结果（附自动采集的指标快照）；失败只标记 `failed`，不自动回滚 |
| 新增 `GET /lines/{id}/switch-history` | 切换历史与审计详情 |
| `upgrade_client_device`（约 `:1791`） | 下发前校验固件版本与 `awg_capable`；不满足则拒绝（不自动降级） |
| `_log_op`（约 `:182`） | 所有新增写操作必须记录；记录参数版本与 `/32`，不记录私钥；切换额外写 `TransportSwitchLog` |

#### 4.1.4 节点 payload `node_config.py`【改】

- `build_node_payload`（约 `:182`）：
  - 新增 `transport` 汇总与 `awg` 块：`enabled`、`iface=awg0`、`listenPort`、`serverInnerIp`、`mtu`、`paramsVersion`、`obfuscation`、`peers[]`。
  - `tproxyIface`：存在启用中的 awg peer 时为 `awg0`；`openvpn` 逻辑保留。
  - `dataplane.rules`：awg 线路使用其 `/32` 作为 `source_ip_cidr`；reality 线路保持 `auth_user` 路径。
  - payload 增加 `configSchemaVersion`。
- `payload_version`（约 `:258`）：保持算法不变；awg 块参与哈希，确保参数变化触发重下发。
- `_build_forward_rules` / `_build_client_ingress`：按 `transport` 过滤，避免把 awg `/32` 混入 reality 用户列表。

#### 4.1.5 客户端 payload `client_config.py`【改】

`build_client_payload`（约 `:113`）新增：

```jsonc
{
  "configSchemaVersion": 3,
  "transport": "awg",
  "autoSwitch": false,
  "manualSwitchTargets": ["reality"],
  "minFirmwareVersion": "2.2.0",
  "awg": {
    "iface": "awg0",
    "innerIp": "10.66.12.7/32",
    "endpoint": "203.0.113.10:51820",
    "serverPublicKey": "<base64>",
    "presharedKey": "<base64|null>",
    "paramsVersion": 3,
    "obfuscation": { "jc": 4, "jmin": 40, "jmax": 70, "s1": 30, "s2": 40, "h1": 1, "h2": 2, "h3": 3, "h4": 4 },
    "mtu": 1408,
    "persistentKeepalive": 25
  },
  "healthProbe": {
    "intervalSec": 10,
    "reportOnly": true,
    "targets": ["nodeInnerIp", "dns"],
    "thresholds": {
      "handshakeAgeWarnSec": 180,
      "handshakeAgeCritSec": 600,
      "probeFailCount": 3,
      "lossWarnPct": 5
    }
  }
}
```

- `transport=reality` 时**不输出** `awg` 块，保持旧 payload 兼容。
- **不输出** `transport=hy2`、`hy2_transport_enabled`、`outboundPolicy`。
- `autoSwitch` 固定为 `false`；`healthProbe.reportOnly` 固定为 `true`。盒子收到任何“自动切换”语义字段必须忽略并上报配置错误。
- `client_payload_version` 不变（仍为 sha256 前 16 位）。
- 私钥只在 `key_version` 变化时随 payload 下发一次；后续 payload 不含私钥；私钥不参与 `payload_version` 的稳定比较（由 `key_version` 驱动）。

#### 4.1.6 权限 `permissions.py`【改】

- `LINE_CRITICAL_PATCH_FIELDS` 增加 `awg_inner_ip`、`awg_params_version`；**`transport` / `transport_override` 不进入 PATCH 字段**。
- 手动切换复用 `write_critical`：默认仅 admin 可执行；operator 是否可执行【待定】。
- `OPERATOR_LINE_PATCH_FIELDS` 不允许 operator 调用切换接口（除非 RBAC 显式放开）。
- 切换接口必须二次确认（`confirmImpact=true`）并记录原因；缺任一项拒绝。

#### 4.1.7 工具与迁移

- **【新增】** `awg_util.py`：X25519 密钥对生成、PSK 生成、参数生成与校验、`/32` 池分配与冲突检测、参数 checksum。
- **【改】** `migrate.py`：新增表与列；SQLite 使用幂等 `ALTER TABLE ... ADD COLUMN` 判断。
- **【改】** `auth_routes.py`：`setup_hint` 移除或改为仅回环/已认证可见（§4.6）。

#### 4.1.8 前端（管理后台）【改】

- `web/src/pages/Lines*`：transport 展示、内层 IP 展示/分配、密钥轮换/吊销入口；线路详情页新增健康状态徽标与“切换传输”按钮。
- 手动切换弹窗：目标**固定 REALITY**、原因分类与必填说明、影响面提示、前后状态对比、二次确认；执行后展示验证清单。
- `web/src/pages/Nodes*`：AWG 状态卡片（peer 数、握手龄、`/32` 使用率、参数版本、告警）。
- 切换历史与审计详情页。
- 本期只做最小可用；FortiGate 风格重构不在本方案内。

---

### 4.2 节点 Agent `gfc-platform/node-agent/node_agent`

#### 4.2.1 **【新增】** `awg.py`

| 函数 | 职责 |
|---|---|
| `render_awg_config(awg) -> str` | 渲染 `/etc/amnezia/amneziawg/awg0.conf`：Interface（PrivateKey/ListenPort/MTU/Jc/Jmin/Jmax/S1/S2/H1-H4/PostUp/PostDown）、每个 peer（PublicKey/PresharedKey/AllowedIPs=`/32`） |
| `validate_awg_config(path)` | 调 `awg-quick strip` 或 `awg syncconf` 前校验；参数缺失/范围非法直接失败 |
| `apply_awg(cfg)` | `awg-quick up awg0`（已存在则 `awg syncconf`）；失败回滚到上一份配置 |
| `peers_dump()` | 解析 `awg show awg0 dump`：public_key、endpoint、allowed_ips、latest_handshake、rx、tx、keepalive |
| `handshake_age(peer)` | 当前时间 − latest_handshake；0 表示从未握手 |
| `awg_iface_up()` | `ip link show awg0` |

要点：私钥 `0600`、目录 `0700`；`PostUp`/`PostDown` 只做必要项，不写业务 nft；参数校验覆盖 `Jc/Jmin/Jmax/S1/S2/H1-H4` 范围与两端 checksum。

#### 4.2.2 `singbox.py`【改】

- `_build_forward_rules`：awg 线路以 `/32` 生成 `source_ip_cidr` 规则；保留 reality 的 `auth_user` 规则。**属 route rules 变更，需先完成 D-02 审批。**
- `render_singbox_config`（约 `:230`）：**不新增 AWG endpoint**；仅确认 tproxy 入站存在、DNS 逻辑不变。
- tproxy 入站增加 `sniff`（TLS SNI / HTTP Host / QUIC），用于无 fake-ip 时的域名分流；确认真机 sing-box 版本支持【待定】。
- 对 awg 来源的 DNS（`iifname awg0` 的 53）保持 `hijack-dns`。

#### 4.2.3 `nft_render.py`【改】

- `render_forward_nft`：`tproxy_iface` 已是参数，传入 `awg0` 即可；**`mark 0x100` 与 `table 100` 不变**；补充 `counter`。
- 明确排除 AWG 自身端口：`iifname awg0 udp dport <awgListenPort> return`，避免把封装流量再次 TPROXY。
- `iifname "$wan_iface" return` 顺序保持不变。
- UDP 规则保留（SOCKS 上游 `udp_over_tcp` 仍生效）。
- 新增可选 `peer_counters` 渲染：按 `/32` 的 `counter` 规则或 map（若用 map，需评估 nft 版本）。
- **属 nft 变更，需先完成 D-05 审批。**

#### 4.2.4 `apply.py`【改】

- `apply_payload`：新增 `connect_mode == "awg"` 分支：先 `apply_awg`，再渲染 sing-box，再 SNAT/TPROXY/nft，最后重启 sing-box。
- 顺序原则：**先保证旧 reality 可用，再启用 awg**；任一步失败做**配置回滚**（恢复上一份 sing-box.json / gfc.nft），不是传输切换。
- `tproxy_iface` 为 `awg0` 时，`ensure_tproxy_policy` 与 `ensure_local_egress_policy` 必须成功，否则回滚。
- 幂等：重复 apply 不产生重复 `ip rule`。

#### 4.2.5 `routes.py`【改】

- `ensure_tproxy_policy(tproxy_port, iface="awg0")`：保持 `fwmark 0x100 → table 100`；`table 100` 的 `local 0.0.0.0/0 dev lo` 不变。
- 新增 `ensure_awg_routes(peer_cidrs)`：确保每个 `/32` 经 `awg0` 可达（通常 `awg-quick` 已按 `allowed_ips` 安装，仍做校验）。
- 新增 `apply_mss_clamp(iface, mss)`：节点侧可选，默认关闭。
- 保证 `rp_filter`、`ip_forward` 已开启（补充 `awg0` 接口级）。

#### 4.2.6 `metrics.py`【改】

`collect_metrics` 增加：

```jsonc
"awg": {
  "iface": "awg0",
  "up": true,
  "listen_port": 51820,
  "peer_count": 12,
  "peers": [
    {"public_key": "...", "handshake_age_sec": 18, "rx_bytes": 123, "tx_bytes": 456}
  ]
}
"conntrack": {"count": 1234}
"nft_counters": {"tproxy_tcp": 0, "tproxy_udp": 0, "per_line": {"10.66.12.7": {"rx": 0, "tx": 0}}}
```

- 严禁输出 `connected` / `session_state` / `online` 之类伪连接状态。
- `_connect_mode` 支持 `awg`。
- 采集失败不影响主循环；字段缺失置 `null` 并带 `error`。
- 增加 `health` 汇总：`status`、`handshake_age_sec`、`probe_fail_count`、`loss_pct`、`rtt_ms`、`evaluated_at`。`status` 仅由阈值推导，**不得作为切换触发源**。

#### 4.2.7 `runner.py` / `client.py` / `state.py`【改】

- `runner.run_loop`：payload 中 `awg.paramsVersion` / `awg.peers` 变化时触发重应用；ack 返回 `awgAppliedVersion`；上报 `health`。
- `state.py`：持久化最近一次成功 awg 配置哈希与参数版本，用于幂等与**配置回滚**。
- `client.py`：上报 metrics 时带上 `awg` 与 `health` 块。
- **硬约束**：节点 agent 没有任何修改线路 `transport` 的代码路径；切换只由控制面 payload 驱动。

---

### 4.3 节点部署脚本 `gfc-platform/deploy/node`

#### 4.3.1 `install-ubuntu.sh`【改】

- 增加：`linux-headers-$(uname -r)` 安装与校验；`add-apt-repository ppa:amnezia/ppa` + `apt-get install amneziawg`；`modprobe amneziawg` + `modinfo amneziawg` 校验（失败则明确退出码并提示“reality 不受影响”）；创建 `/etc/amnezia/amneziawg`（0700）。
- 幂等：已安装则跳过；不重启 `gfc-sing-box`。
- 失败隔离：只回滚 AWG 相关包/文件，不触碰 sing-box 配置与 nft 表。

#### 4.3.2 **【新增】** `install-awg.sh`

- 子命令：`preflight` / `install` / `verify` / `rollback`。
- `preflight`：内核版本、headers、模块可用性、`awg` 工具、端口占用（与 hy2 18443、reality 8443 冲突检查）。
- `install`：PPA 安装、`modprobe`、创建目录。
- `verify`：`awg --version`、`modinfo`、`ip link add/del` 冒烟。
- `rollback`：`awg-quick down awg0`、删除配置、可选卸载包；不删除 `/etc/gfc-node` 其他内容。
- 退出码语义固定，供控制面/运维判断。

#### 4.3.3 `reconfigure-node.sh` / `install.sh`【改】

- AWG 作为可选步骤接入，默认不改变现有 reality 行为。
- 节点首次激活响应中上报 `awg_capable` / `awg_kernel_version`。

---

### 4.4 盒子固件与运行时 `gfc-client`

#### 4.4.1 **【新增】** `internal/render/awg/awg.go`

| 函数 | 职责 |
|---|---|
| `Render(cfg)` | 生成 `awg0.conf`：Interface（PrivateKey、Address=内层 `/32`、MTU、Jc/Jmin/Jmax/S1/S2/H1-H4、PostUp/PostDown）、Peer（PublicKey、PresharedKey、Endpoint、AllowedIPs=`0.0.0.0/0`、PersistentKeepalive=25） |
| `Validate(cfg)` | 参数范围、必填、版本一致性 |
| `Checksum(cfg)` | 参数+公钥的稳定哈希，用于两端一致性校验 |

要点：
- `AllowedIPs=0.0.0.0/0` 只用于把流量送进 awg0；实际选路由 fwmark/`table 2022` 决定；必须 `Table = off`，避免主表出现默认路由。
- 私钥 `0600`，配置目录 `0700`。
- 不在 `PostUp` 里写业务 nft；业务规则仍由 `gfc-routing.sh` 统一管理。

#### 4.4.2 `internal/config/config.go`【改】

- 新增路径：`AwgConfig`（`/etc/gfc-client/awg0.conf`）、`TransportState`（`/etc/gfc-client/lib/state/transport.json`）。
- 新增字段：`FirmwareVersion`、`ConfigSchemaVersion`。

#### 4.4.3 `internal/payload/mode.go`【改】

- 新增 `Transport(payload) string`：读取 `transport`，只接受 `reality` / `awg`，其余返回 `""`。
- 新增 `IsAwg(payload) bool`、`MinFirmwareOK(payload, current) bool`。
- 保持 `IsDirect` / `RoutingMode` 行为不变。

#### 4.4.4 `internal/orchestrator/orchestrator.go`【改】

| 函数 | 改动 |
|---|---|
| `ApplyPayload` / `applyPayload` | 按 `transport` 分支：reality 走原 `gfctun` 路径；awg 先渲染/校验 awg 配置，再写 bundle、切换 `table 2022` 默认出口、更新 NAT/MSS、重启必要服务 |
| `Rollback` / `rollbackQuiet` | **配置应用失败回滚**（不是传输切换）：同时恢复 awg 配置与 `table 2022` 出口；回滚后再做一次连通性探测 |
| `postDataplaneRepair` / `restartDataplaneServices` | 增加 `gfc-awg` 服务；awg 生效时不必重启 sing-box |
| `purgeStaleTun` | reality 的 TUN 清理保持；awg 模式不清理 `gfctun`（作为手动切换目标保留） |
| `trackedFiles` | 加入 `awg0.conf`、`lib/state/transport.json`，纳入快照/配置回滚 |
| `applyRoutingModeFromPayload` | 增加 transport 变更后的路由重载；**唯一允许改变 transport 的入口** |

#### 4.4.5 `internal/policyrouting/*`【改】

- `types.go`：**不新增** `MARK_AWG` / `TABLE_AWG`；只新增出口设备常量（如 `EgressAwg = "awg0"`）与既有 `MARK=0x2023` / `TABLE=2022` 的引用。
- `apply.go`：新增 `ApplyAwgEgress(iface, innerIP, mtu, mss)`：
  - `ip route replace default dev awg0 table 2022`（幂等，替换而非新增）。
  - `nft` 规则：`oifname awg0 meta mark 0x2023 snat ip to <innerIP>`、`oifname awg0 tcp flags syn tcp option maxseg size set 1360`、`ip daddr <nodePublicIp> udp dport <awgPort> return`。
  - 切回 reality：`ip route replace default dev gfctun table 2022`；SNAT/MSS 规则可保留（仅 `oifname awg0` 生效）。
- `snapshot.go`：快照包含 `table 2022` 的 default 路由与新增 NAT/MSS 规则；回滚可原子恢复。
- `validate.go`：校验 `awg0` 存在、`table 2022` 只有一条 default、未误建 `table 2023`。
- `probe.go`：新增经 awg0 的探测（ICMP/TCP/DNS），只用于**健康上报与切换前后状态对比**；不得据此改变路由或 transport。
- **属 nft 变更，需先完成 D-03 / D-04 审批。**

#### 4.4.6 `internal/agent/runner.go`【改】

- `reconcileRoutingScheme` 旁新增 `reconcileTransport`：仅比较控制面 payload 中的 `transport` 与本地 `transport.json`，**只接受控制面指令**。
- 新增健康循环：每 10s 采样并上报 `health`；达到阈值只更新状态、生成告警事件，**不执行任何切换**。
- 删除/禁止任何“连续失败触发回退 / 冷却后切回”的逻辑；代码评审需显式检查无定时器或健康分支调用 `ApplyTransport`。
- 上报事件：健康状态变化、探针失败、握手龄超阈值、配置应用失败；不含“自动切换”事件类型。

#### 4.4.7 `internal/api/server.go`【改】

- 状态接口增加：当前 transport、awg0 状态、最近握手、健康状态、最近一次手动切换时间/操作人、最近错误。
- 安全改造见 §4.6（鉴权中间件）。

#### 4.4.8 路由脚本 `deploy/immortalwrt/gfc-routing.sh`【改】

关键点（不写完整脚本）：
- 变量：`AWG_IFACE="${GFC_AWG_INTERFACE:-awg0}"`、`AWG_INNER_IP`、`AWG_MTU`、`MSS_CLAMP`；**不引入 `AWG_MARK` / `AWG_TABLE`**。
- `wait_tun` 扩展为 `wait_iface`，按当前 transport 等待 `awg0` 或 `gfctun`。
- `start_rules` 按 `GFC_TRANSPORT` 选择出口：
  - `reality`：保持现有 `MARK=0x2023` / `TABLE=2022` / `dev gfctun`。
  - `awg`：`ip route replace default dev awg0 table 2022`；NAT 到 `/32`；MSS clamp；封装排除。**分类规则一行不改。**
  - **脚本不得根据探测结果自行改变 `GFC_TRANSPORT`**；该值只来自控制面 payload / 已落盘的 transport 状态。
- nft：
  - `oifname awg0 return`（避免二次标记，若既有规则已覆盖则复用）。
  - `ip daddr <nodePublicIp> udp dport <awgPort> return`（避免封装入隧道）。
  - `tcp flags syn tcp option maxseg size set $MSS_CLAMP`（awg0 出方向）。
  - SNAT 用 `snat ip to $AWG_INNER_IP` 而不是 `masquerade`，确保源地址恒为 `/32`；匹配条件用“已持久化的 `0x2023` mark（或 ct mark）”，避免按 LAN 网段写死而漏掉旁路/透明模式的客户流量。若真机确认 mark 在 postrouting 不可见，则退化为 `ip saddr { LAN_CIDR, @customer_hosts }`。
- DNS：见 §5.7；确保 unbound 上游/DoT 命中 `0x2023`，且不被 `ext_const` / `bypass_ip` / `to_cn` 提前放行【待定，真机验证】。
- `stop_rules` 清理 awg 出口路由与 NAT/MSS 规则，**不清 awg0 本身**（由 init 脚本管理）。
- hotplug：`99-gfc-tun` 增加对 `awg0` 的等待与重放。
- **属 nft 变更，需先完成 D-03 / D-04 / D-06 审批。**

#### 4.4.9 init 脚本与固件构建

- **【新增】** `deploy/immortalwrt/package/files/etc/init.d/gfc-awg`：procd 服务，`awg-quick up/down awg0`，`respawn`，依赖网络就绪。
- **【改】** `.../etc/init.d/gfc-sing-box`：保持 reality 能力；awg 模式下仍启动（作为**手动切换热备**，不参与自动决策），但不得抢占 `awg0` 路由【建议】。
- **【改】** `deploy/immortalwrt/config/gfc-packages.config`：加入 `kmod-amneziawg`、`amneziawg-tools`（或实际包名）、`ip-full`；**禁止 `CONFIG_PACKAGE_nftables`**；`kmod-wireguard` 已在镜像，不重复新增。
- **【改】** `deploy/immortalwrt/scripts/rebuild-gfc-image.sh`：包清单校验、镜像体积门禁、构建后冒烟（`modinfo amneziawg`）。
- **【改】** `99-gfc-firstboot`：创建 awg 目录/权限；移除硬编码 root 口令（§4.6）。
- **【待定】** ImmortalWrt 官方/feed 是否提供 `kmod-amneziawg`；若不提供，需引入 AmneziaWG 的 OpenWrt 包源码并随固件构建。
- **属固件变更，需先完成 D-07 审批并同步 4 处包清单。**

---

### 4.5 文档与契约（全部为**拟改**，本文件不执行）

- **【新增】** `docs/AMNEZIAWG_ROLLOUT.md`（运维/开发共用）：拓扑、三模式出口、字段、健康检测与手动切换流程、排障。
- **【拟改】** `docs/NFT_ARCHITECTURE.md`：登记 `awg0`、`table 2022` 出口可切换、节点 `iifname awg0`、SNAT/MSS 约束（D-03 / D-05 / D-06）。
- **【拟改】** `docs/UNBOUND_ARCHITECTURE.md`：国际 DNS 出口随 active transport（D-01）。
- **【拟改】** `docs/SINGBOX_ARCHITECTURE.md`：forward-node `/32` route 规则与顺序、awg 模式下 sing-box 职责（D-02）。
- **【拟改】** `docs/BYPASS_MODE.md` / `docs/TRANSPARENT_MODE.md`：明确出口设备可切换、入口接管不变（D-06）。
- **【拟改】** `docs/CLIENT_STATE.md`：`transport.json` / `awg0.conf` 落盘路径（D-09）。
- **【拟改】** `docs/NODE_AGENT.md`：节点 `awg0`、peer 指标、`/32` 分流。
- **【拟改】** `docs/releases/VERSION_MATRIX.json` + `docs/releases/CHANGELOG.md`：Dataplane-Arch 定级与组件地板（D-08）。
- **【新增】** `docs/PAYLOAD_SCHEMA.md`：node/client payload 字段与兼容矩阵。

---

### 4.6 安全债（本期必须完成，可与数据面并行）

| 项 | 位置 | 改动 | 判据 |
|---|---|---|---|
| 设备 API 无鉴权 | `gfc-client/internal/api/server.go:299-323` | `authMiddleware` 落地：校验 `Authorization: Bearer <device-token>`；token 在激活时由控制面下发；未授权 401/403 | 未带 token 的写请求全部拒绝 |
| `GFC_ADMIN_TOKEN` 未使用 | 同上 | 复用为设备本地管理 token，或废弃并统一到设备 token | 配置项有明确语义 |
| `setup-hint` 泄露初始口令 | `control-plane/api/app/auth_routes.py:31` | 删除公开接口；改为仅回环可见或首次部署离线输出 | 未认证请求无法获取任何口令提示 |
| 初始口令 `admin123` | `auth_routes.py` / 初始化逻辑 | 首次登录强制改密；弱口令拒绝 | 不改密不可进入管理面 |
| `GFC_TOKEN_SALT` 默认值 | `gfc-client` 配置 | 构建时注入唯一 salt；启动校验非默认值 | 默认值启动失败 |
| 硬编码 root 口令 | `deploy/immortalwrt/package/files/etc/init.d/99-gfc-firstboot:92` | 每台设备随机口令，经控制面/首次配置下发；首登强制改 | 同一镜像多台设备口令不同 |
| OTA sha256 可选 | `gfc-client/internal/upgrade/upgrade.go:263` | sha256 必填；建议加签名校验；失败拒绝执行 `install.sh` | 篡改包无法安装 |
| CORS `*` + credentials | 控制面/设备 API | 收敛到白名单 | 跨站请求被拒 |
| 明文 HTTP | 控制面/设备 API | 生产强制 HTTPS 或反代 TLS | 抓包无明文口令 |
| dropbear 212 | `configure-dropbear-ssh.sh` | 保留端口但限制来源/密钥登录；禁用密码登录（可选） | 外网无法口令爆破 |

> 安全债与 AWG 同期上线会扩大变更面。设备 API 鉴权与 OTA 校验应在第一批灰度前完成。

---

## 5. 关键配置骨架

> 本节只给字段与规则要点，不是可直接使用的完整配置。

### 5.1 线路 `transport` 与兼容矩阵

```jsonc
// Line（控制面）
{
  "id": 42,
  "transport": "awg",               // reality | awg
  "transport_override": null,        // 手动切换后落库的强制值；非自动字段
  "awg_inner_ip": "10.66.12.7/32",
  "awg_params_version": 3,
  "min_firmware_version": "2.2.0"
}
```

兼容矩阵（控制面下发前校验）：

| 固件版本 | 支持 transport | 允许下发 awg | 处理 |
|---|---|---|---|
| `< 2.2.0` | reality | 否 | 拒绝创建 awg 线路；已有 awg 线路禁止绑定该设备 |
| `>= 2.2.0` | reality / awg | 是 | 正常 |
| 未知/未上报 | reality | 否 | 默认按 reality 处理，UI 提示升级 |

- 设备每次心跳上报 `firmwareVersion`、`awgCapable`、`configSchemaVersion`。
- 控制面在 `create_line` / 绑定设备 / `upgrade_client_device` / `switch-transport` 四处做闸门。
- 盒子收到不认识的 `transport` 或 `configSchemaVersion` 高于自身：**不应用**，保留上一份配置，上报 `unsupported_transport`。
- **transport 变更只允许通过 `POST /lines/{id}/switch-transport`，且目标只能是 `reality`**；普通 PATCH 一律拒绝。
- 切换回 AWG 不作为本期“切换目标”；如需恢复 awg，走独立配置变更（D-11【待定】）。

### 5.2 AWG 隧道参数

节点视角：

```jsonc
{
  "awg": {
    "enabled": true,
    "iface": "awg0",
    "listenPort": 51820,           // udp；需避开 18443/udp
    "serverInnerIp": "10.66.0.1/24",
    "mtu": 1408,
    "paramsVersion": 3,
    "obfuscation": {
      "jc": 4, "jmin": 40, "jmax": 70,
      "s1": 30, "s2": 40,
      "h1": 1, "h2": 2, "h3": 3, "h4": 4
    },
    "peers": [
      { "lineId": 42, "innerIp": "10.66.12.7/32", "publicKey": "<base64>", "presharedKey": "<base64|null>" }
    ]
  }
}
```

盒子视角：

```jsonc
{
  "awg": {
    "iface": "awg0",
    "innerIp": "10.66.12.7/32",
    "endpoint": "203.0.113.10:51820",
    "privateKey": "<base64>",        // 仅首次/轮换下发
    "serverPublicKey": "<base64>",
    "presharedKey": "<base64|null>",
    "paramsVersion": 3,
    "obfuscation": { "...": "与节点完全一致" },
    "mtu": 1408,
    "persistentKeepalive": 25
  }
}
```

一致性契约：
- `paramsVersion` + `obfuscation` + `serverPublicKey` 共同参与 `awgChecksum`；两端不一致时盒子拒绝应用。
- 参数必须整组下发，不允许“只改 S1”这类部分更新。
- 参数版本升级采用两阶段：节点先支持新旧两版 → 盒子切新版 → 节点下线旧版。

### 5.3 密钥与混淆参数生命周期

| 阶段 | 触发 | 动作 | 两端顺序 | 失败/异常处理 |
|---|---|---|---|---|
| 生成 | 新建 awg 线路 / 节点启用 AWG | 控制面生成 X25519 密钥对、可选 PSK、参数组；写 `key_version` / `paramsVersion` / `checksum`；私钥加密存储 | 控制面单侧完成 | 生成失败则线路创建整体回滚 |
| 下发 | `payload_version` 变化 | node payload 只含公钥与 peer；client payload 含私钥（仅首次/轮换） | **先节点、后盒子**；节点 ack 后盒子才应用 | 节点拒绝 → 盒子不下发；盒子失败 → 保留上一份配置并告警 |
| 轮换 | 定期（建议 90 天）/ 疑似泄露 / 参数升级 | 新密钥或新参数进入 `rotating`；双 peer 重叠；新握手成功后移除旧 peer | 节点加新 peer → 盒子切新配置 → 节点删旧 peer | 新 peer 未握手则回到旧 peer，旧 peer 不提前删除 |
| 吊销 | 线路删除 / 设备丢失 / 违规 | 节点移除 peer；盒子清除私钥与 awg 配置；释放 `/32`（需盒子已 ack 停用） | 控制面标记 → 节点执行 → 盒子执行 | 盒子失联时保留 `/32` 占用，人工确认后再释放 |
| 重装重签 | 盒子重刷固件 / 重新激活 / 更换硬件 | **强制重新生成密钥对**；旧 peer 立即吊销；`/32` 可复用但密钥不得复用 | 控制面吊销 → 生成新密钥 → 节点加 peer → 盒子应用 | 重装后未握手则线路保持 `awg_pending`，不得回落“无密钥直连” |
| 参数版本化 | 参数调整 | 整组参数 + `paramsVersion` + `checksum` 随配置下发；两端校验一致才应用 | 节点先支持双版本 → 盒子切新 → 节点收敛 | checksum 不一致：盒子拒绝应用、保留上一份可用配置并告警（**不得自行改 transport**）；节点拒绝该 peer |

规则：
- 私钥不得出现在管理 UI、审计日志、metrics 或错误信息中；仅加密存储与单次下发。
- 所有轮换/吊销/重签操作必须落 `OperationLog`，记录 `line_id`、`/32`、`key_version`、`paramsVersion`，不记录密钥内容。
- 任何“部分更新”都必须被拒绝。

### 5.4 `/32` 分配与下发流程

1. 管理员创建线路，选择节点与 `transport=awg`。
2. 控制面读取节点 `awg_pool_cidr`（默认 `10.66.0.0/16`，按节点切分），校验：单主机 `/32`；不与 `serverInnerIp`、网络地址、广播地址冲突；`(node_id, inner_ip)` 唯一；不在保留段（建议每节点保留前 16 个地址）。
3. 生成 X25519 密钥对 + PSK；私钥加密存储；写 `AwgPeer`。
4. 触发 `payload_version` 变化。
5. 节点轮询 → 收到 peer 列表 → 渲染 `awg0` peers → ack `awgAppliedVersion`。
6. 盒子轮询 → 收到 awg 块 → 渲染 `awg0.conf` → 起接口 → 探测握手 → ack。
7. 控制面只有在“节点已 ack + 盒子已握手”后，才把线路标记为 `awg_active`。
8. 释放：先切 reality 或删除线路 → 盒子 ack 已停用 → 节点移除 peer → 释放 `/32`。

失败处理：
- 盒子 30 分钟内未握手：线路保持 `awg_pending`，控制面告警，不自动释放 `/32`。
- 节点 peer 渲染失败：整份 payload 拒绝应用，保持上一版。

### 5.5 节点 nft 与策略路由要点

```
# 逻辑要点，非完整规则；mark 0x100 / table 100 不变
table inet gfc {
  chain prerouting {
    meta mark 0x100 return
    ip daddr { RFC1918 } return
    ip daddr @bypass_ip return
    iifname "<wan>" return
    iifname "awg0" udp dport <awgListenPort> return
    iifname "awg0" meta l4proto tcp meta mark set 0x100 tproxy ip to :12345 counter accept
    iifname "awg0" meta l4proto udp meta mark set 0x100 tproxy ip to :12345 counter accept
  }
}
```

- `ip rule fwmark 0x100 lookup 100`；`table 100` 含 `local 0.0.0.0/0 dev lo`（现有逻辑复用）。
- 节点侧 `Table=auto`（默认）：`awg-quick` 为每个 peer 的 `allowed_ips=/32` 安装回程路由；node-agent 只做校验。
- 盒子侧必须 `Table=off`，由策略表 2022 接管。
- 节点自身出站仍走 `fwmark 0x1 → table 1 → wan`。
- 端口共存：`51820/udp`（AWG）、`8443/tcp`（REALITY）、`18443/udp`（Hy2 既有）互不冲突。

### 5.6 盒子 nft 与策略路由要点（三模式共用出口）

```
# 逻辑要点，非完整规则
# --- 入口：三种模式各自保持现状，以下仅示意网关 ---
iifname "br-lan" ct state new meta mark set 0x2023
# 旁路：@customer_hosts 从 WAN 进入的分类保持现状
# 透明：netdev gfc_trans punt -> veth gfc-ce -> inet 分类保持现状

# --- 出口：只切换 table 2022 的 default 设备 ---
ip route replace default dev awg0 table 2022     # transport=awg
ip route replace default dev gfctun table 2022   # transport=reality

# --- 封装排除（防止自环）---
ip daddr <nodePublicIp> udp dport <awgPort> return

# --- 出口 NAT：只对已被 0x2023 标记且经 awg0 的流量 ---
oifname "awg0" meta mark 0x2023 snat ip to <awg_inner_ip>

# --- MSS clamp ---
oifname "awg0" tcp flags syn tcp option maxseg size set 1360
```

- **不新增 `0x2024`、不新增 `table 2023`、不新增 `ip rule`。**
- reality 与 awg 共用 `0x2023` / `table 2022`；两者不共存于同一时刻的 default，但接口与配置都保留以便切换。
- 回程 `iifname awg0` 不需特殊处理，由 conntrack 反 NAT；但需确保不被再次标记。
- 盒子自身 DNS 出站见 §5.7。
- 若真机确认 mark 在 postrouting 不可见：SNAT 匹配退化为 `ip saddr { <LAN_CIDR>, @customer_hosts }`，仍只影响被代理流量。

### 5.7 DNS 路径（跟随业务隧道）

**本期主路径【决策 D2】：DNS 走业务隧道；盒子不做 fake-ip；节点侧通过 `sniff` 做域名分流。**

- 盒子：LAN `:53` hijack → unbound；unbound 上游（`223.5.5.5` / `1.1.1.1@853`）走 active transport：
  - `transport=awg`：命中 `0x2023` → `table 2022` → `dev awg0`；
  - `transport=reality`：命中 `0x2023` → `table 2022` → `dev gfctun`。
- 必须确认为国际 DNS 上游的流量**不会**被 `bypass_ip` / `to_cn` / `ext` / `ext_const` 提前 `return` 到 WAN。
- 节点：`iifname awg0` 的 `:53` 被 tproxy 捕获，sing-box `hijack-dns` → DNS detour（经 SOCKS 的 DoH）。
- 域名分流在节点侧完成；盒子只按“线路/设备”整体转发。
- **该改动会修改 `docs/UNBOUND_ARCHITECTURE.md` 的固定路径条款，必须先完成 D-01 审批。**
- 不启用 fake-ip；`UNBOUND_ARCHITECTURE.md` 中“禁止 MosDNS/dnsmasq/sing-box 替代 LAN `:53`”的约束不变。

### 5.8 MTU 与 MSS clamp

| 项 | 建议值 | 说明 |
|---|---|---|
| `awg0` MTU（两端） | **1408**（可配 1280–1420） | 跨境链路建议先 1408，再按探测上调 |
| TCP MSS clamp（盒子 → awg0） | 保守取 **1360** | 仅对 SYN 生效；避免 PMTUD 黑洞 |
| 节点侧 clamp | 可选，同样 1360 | 默认关闭，按需开启 |
| 探测方法 | `ping -M do -s $((MTU-28)) -c 5 <节点内层IP>` | 逐级下调 1408→1380→1360→1280 |
| 大包验证 | `curl --max-time 10 -o /dev/null https://<大文件>` / `iperf3 -M 1360` | 观察是否卡死或重传 |

- MTU 与 MSS 都必须进入 payload（`awg.mtu`、`routing.mssClamp`），不得只写在脚本默认值里。
- 变更 MTU 视为配置变更，需版本化并触发两端重应用。

### 5.9 可观测性设计（AWG 无连接语义）

**原则：只采集 peer 级与包级事实，不构造“连接状态”。**

| 层级 | 指标 | 来源 | 告警建议 |
|---|---|---|---|
| 隧道 | `peer_count`、`handshake_age_sec`、`rx_bytes`/`tx_bytes` 增量 | `awg show awg0 dump` | 握手龄 > 180s → degraded；> 600s → critical（状态标签，不代表“连接断开”） |
| 隧道 | 接口 up/down、MTU、listen port | `ip link`、配置文件 | 接口 down → critical |
| 流量 | 每 `/32` 的 nft counter rx/tx | nft `counter` 或 map | 5 分钟无增量且应有流量 → 可疑 |
| 会话 | `nf_conntrack_count` | `/proc/sys/net/netfilter/nf_conntrack_count` | 突增/接近上限 → 告警 |
| 业务 | tproxy TCP/UDP counter、sing-box 进程状态、socks 健康 | nft counter、systemd、现有 socks 健康检查 | 进程退出/健康检查失败 → critical |
| 质量 | 经 awg0 的 ICMP/TCP/DNS 探测 RTT 与失败率 | 盒子/节点探针 | 连续 3 次失败 → critical 告警（人工决策） |
| 事件 | 手动切换、参数轮换、peer 增删、配置应用失败 | 两端事件上报 | 全部入 `OperationLog` / `TransportSwitchLog` |

明确禁止：
- `connected`、`session_state`、`online` 等无法从无连接协议推导的字段。
- 用“最后握手时间”冒充“在线状态”；只能表述为“最近握手距今 N 秒”。

### 5.10 手动切换机制（检测 → 告警 → 后台一键切换，目标仅 REALITY）

#### 5.10.1 设计原则

- **检测与执行彻底分离**：两端持续采集、判定、上报；控制面只展示状态与告警，**不因任何健康状态改变 `transport`**。
- **唯一写入口**：`POST /lines/{id}/switch-transport`（见 §4.1.3），且 `target` 只接受 `reality`。
- 切换语义是“人工决策的一次配置变更”，必须带操作人、原因、前后状态与审计。
- 不存在“切回 AWG”的切换目标；恢复 awg 走独立配置变更（D-11【待定】）。

#### 5.10.2 检测指标与阈值

| 指标 | 采集点 | warn 阈值 | critical 阈值 | 说明 |
|---|---|---|---|---|
| peer 握手龄 `handshake_age_sec` | 盒子 / 节点 `awg show dump` | > 180s 且期间无 rx/tx 增量 | > 600s | 只能看时间戳，不得推断“在线/离线” |
| 主探针连续失败 | 盒子本地 ICMP / TCP / DNS | 连续 3 次（约 30s） | 连续 5 次（约 50s） | 只产生状态与告警 |
| rx/tx 增量停滞 | 两端 peer dump | 5 分钟增量为 0 | 15 分钟增量为 0 | 需与 `/32` 流量对照，避免空闲误判 |
| 丢包率 | 盒子主动探测 | > 5%（5 分钟窗口） | > 10%（5 分钟窗口） | 提示人工切 REALITY |
| RTT p95 | 盒子主动探测 | > 200ms | > 400ms，或较 reality 基线增量 > 100ms | — |
| DNS 解析失败率 | 盒子 unbound / 探针 | > 10%（5 分钟） | > 30%（5 分钟） | 与 §5.7 联动 |
| conntrack 使用率 | 盒子 / 节点 | > 70% | > 90% | 需与丢包指标合看 |
| `awg0` 接口状态 | 两端 | link down 或接口不存在 | 持续 down > 60s | 节点重启/模块卸载也会命中 |
| peer 数不一致 | 控制面期望值 vs 两端实际 | 少 1 个 | 少 ≥ 2 个，或少的是在用线路 | 反映下发失败 |
| 配置版本 / 校验和不一致 | 两端上报 | 不一致 | 持续不一致 > 2 个轮询周期 | 应用失败/拒绝应用归入此项 |

补充约定：
- 阈值全部可配置并带默认值，不允许散落在代码常量里。
- 判定窗口与采样周期写入契约，两端与文档一致；改变口径属架构级变更。
- 指标只对 `transport=awg` 有意义；reality 线路只做可用性与 RTT 采样。

#### 5.10.3 告警呈现方式

| 位置 | 呈现 | 内容 |
|---|---|---|
| 线路列表 | 状态列 chip：`healthy` / `degraded` / `critical` / `unknown` | 悬浮显示触发指标与当前值 |
| 全局顶部 | 存在 `critical` 线路时显示 banner | 受影响线路数、严重度、最近变化时间 |
| 告警中心 | 一条告警一行 | 严重度、线路、节点、指标、当前值、阈值、持续时长、建议动作、处理状态 |
| 线路详情 | 健康面板 + 切换历史 | 握手龄、tx/rx 增量、探针结果、`/32` 流量、上次切换人与时间 |
| 事件时间线 | `OperationLog` + `TransportSwitchLog` 合并视图 | 告警产生/恢复、切换执行、验证结果 |
| 通知渠道 | 站内默认开启；邮件 / IM webhook【待定】 | 只推 critical 与恢复 |

- **“建议动作”只是文案**（如“建议人工切换至 REALITY”），系统不得据此执行任何动作。
- 去重与冷却：同线路同指标 10 分钟内只推一次；恢复后推一条 recover；warn 升级为 critical 立即推送。
- 告警模块禁止引用切换逻辑。

#### 5.10.4 后台切换操作流程

| 步骤 | 操作 | 系统行为 | 必填 / 留痕 |
|---|---|---|---|
| 1 | 打开线路详情，查看健康面板与当前 `transport` | 展示实时指标与最近告警 | — |
| 2 | 目标固定 `reality` | 不可用则置灰说明 | 目标值 |
| 3 | 填写原因分类 + 原因文本 | 原因为空直接拒绝 | `reason_category`、`reason_text` |
| 4 | 确认影响面 | 明示“该线路所有客户端会短暂中断”，勾选确认 | `confirmImpact=true` |
| 5 | 系统预检 | 目标配置存在、payload 兼容、节点可用 | 预检结果写审计 |
| 6 | 记录切换前快照 | 生成 `before_state_json` | 见 §5.10.5 |
| 7 | 提交切换 | 写 `TransportSwitchLog`（`result=pending`），下发新 payload | 操作人、时间、版本 |
| 8 | 两端应用 | ack；成功置 `applied`，失败置 `failed` 并保留旧配置 | ack 时间、错误码 |
| 9 | 验证 | 按 §5.10.6 执行，写 `after_state_json` 与 `result=verified` | 验证项逐条留痕 |
| 10 | 验证失败 | **不自动回滚**；由运维再次人工处理 | 新一条 `TransportSwitchLog` |

- 操作人：默认 `admin`；是否下放到 `operator`【待定】。
- 预检必须同步返回；同一线路存在 `pending` 记录时拒绝新的切换请求。

#### 5.10.5 前后状态对比（快照字段）

| 字段 | 说明 |
|---|---|
| `line_id` / 线路名 / 节点 | 定位 |
| `transport` / `transport_override` | 切换前后值 |
| `payload_version` / `config_checksum` | 证明实际生效的是哪一版 |
| `inner_ip`（`/32`） | AWG 隧道内层标识 |
| `handshake_age_sec` / `rx` / `tx` | 切换前隧道状态 |
| `probe_result` / `loss_rate` / `rtt_p95` | 切换前质量 |
| `applied_at` | 生效时间 |
| `client_reachability` | 抽样业务结果 |

- 快照由控制面生成，不接受前端传入。
- 展示层并排呈现前后两列，并标注差异项。

#### 5.10.6 切换后验证步骤

1. **配置层**：线路 `transport` 与 `transport_override` 一致；`payload_version` 递增；两端上报版本一致。
2. **应用层**：盒子 ack 成功；`table 2022` 的 default 已回到 `gfctun`；无 `gfc-sing-box` 非预期重启。
3. **网络层**：盒子本地探针恢复；节点侧该 peer 的 nft counter 停止增长、`auth_user` 路径开始有流量（nft counter 对比）。
4. **业务抽样**：从客户端对该线路做 3 次 HTTP 请求与 1 次 `dig`，全部成功后记录耗时。
5. **DNS**：确认解析请求经新路径到达节点（nft counter + 节点抓包）。
6. **观察期**：连续 10 分钟无 critical 告警，方可标记 `verified`。
7. **失败处理**：任一验证项失败即保持 `failed`，人工处理；不得自动切回 AWG。

#### 5.10.7 防误操作与审计

- `expectedFromTransport` 乐观锁：提交时若当前 transport 已变化则拒绝。
- `confirmImpact` 必须为 true；缺少原因、缺少确认一律拒绝。
- 每次切换写一条 `TransportSwitchLog`，同时写 `OperationLog`。
- 审计记录只追加、不可修改/删除；后台仅提供导出。
- 切换历史按线路可查。

#### 5.10.8 明确禁止的自动行为

以下行为一律视为缺陷，代码评审与测试必须显式覆盖：

- 定时器 / cron / 后台任务根据健康状态写 `transport`。
- 探针连续失败达到阈值后自动切换。
- 告警等级升到 critical 时自动切换。
- 内核模块缺失、节点重启、DKMS 重建失败后自动降级到 reality。
- 参数轮换、密钥轮换失败后自动降级。
- 任何形式的“自动切回 AWG”。
- 盒子/节点本地代码路径修改 `transport`。
- 以“重试”为名重复下发不同 transport 的 payload。

### 5.11 FEC 核实结论（沿用 v1.1 §4.11）

- 核实时间 2026-11-24；对象 `amneziawg-go`、`amneziawg-linux-kernel-module`、`amneziawg-tools`；`\bFEC\b` 与 `forward error correction` 均 0 命中；官方 issue 检索 0 条。
- 结论：**AmneziaWG 协议层不存在 FEC**；弱网手段是混淆与抗识别，不是抗丢包恢复。
- 本期：不内嵌 FEC、不套外层 FEC；弱网只做告警与人工切换 REALITY。
- 结论对未来版本不构成保证；升级 AWG 时需复查。

---

## 6. 灰度与验收

### 6.1 批次划分

| 批次 | 范围 | 观察期 | 进入条件 |
|---|---|---|---|
| B0 实验室 | 1 节点 + 3 盒子（网关/旁路/透明各 1）+ 3 条 awg 线路 | 3 天 | P3/P4 完成判据通过 |
| B1 内部 | 1 节点 + 3–5 条内部线路（覆盖三模式） | 7 天 | B0 无 P1/P2 故障；手动切换演练成功 |
| B2 小流量 | 2 个区域、约 10% 线路（按模式抽样） | 7 天 | B1 健康判据全部达标 |
| B3 扩量 | 50% 线路 | 7 天 | B2 达标；无安全事件 |
| B4 全量 | 100% 可升级线路 | 持续 | B3 达标；runbook 定稿 |

- 同一节点内允许 awg/reality 混合；灰度以**线路**为单位。
- 老固件设备不进入灰度，保持 reality。
- 每批次进入下一批前必须完成**至少一次线路级手动切换演练**（AWG → REALITY），全程留痕。
- 三种模式必须分别有样本；任一模式的抽样未通过，不得进入下一批。

### 6.2 健康判据（每批次必须全部满足）

1. 握手成功率 ≥ 99%（按线路统计，5 分钟粒度）。
2. 业务可用性不低于同节点 reality 基线；连续 5 分钟不可用即计一次故障。
3. 吞吐 ≥ reality 基线的 80%（同区域同运营商，iperf3 3 线程 60s）。
4. 平均 RTT 增量 ≤ 15ms；p95 增量 ≤ 30ms。
5. **告警质量**：critical 告警检出率 100%；误报率 ≤ 5%；告警到人工 ack 中位时长 ≤ 15 分钟。
6. **人工切换次数** ≤ 2 次/线路/周，且每次都有原因与审计。
7. 无 P1/P2 安全事件；无未授权设备 API 访问成功。
8. 控制面/节点无因 AWG 导致的 sing-box 非预期重启。
9. **三种模式的入口规则与改造前逐条一致**（diff 对比 nft 规则集，除出口设备与 NAT/MSS 外无差异）。

### 6.3 手动切换触发建议（仅建议，不自动执行）

- 盒子连续 3 次健康探测失败，并已产生 critical 告警。
- `handshake_age_sec > 180` 持续 60s 且无 rx/tx 增量；或节点侧该 peer 握手龄 > 600s。
- 业务可用性连续 5 分钟低于阈值。
- 丢包率 5 分钟窗口 > 5%，且确认非单客户端问题。
- 参数/校验和不一致、配置应用反复失败，短时间无法修复。
- 安全事件（疑似密钥泄露、异常登录）需立即隔离该传输。

目标选择：**只有 `reality`**。系统只把上述现象变成告警与建议文案，**不执行**任何切换。

### 6.4 灰度门禁（与 v1.1 一致）

- 每批次进入前：`verify-dataplane-dns.sh` 在三种模式均通过。
- 每批次进入前：至少一次线路级手动切换演练完成并留痕。
- 任一模式出现 DNS 泄漏或入口规则漂移：停止扩量，按缺陷处理。

---

## 7. 验收与测试计划

### 7.1 单元测试

| 模块 | 用例 |
|---|---|
| 控制面 `awg_util` | 密钥生成/解析；`/32` 唯一性与边界；参数范围校验；checksum 稳定性 |
| 控制面渲染 | awg 线路 payload 快照；reality payload 与改造前一致；不兼容固件被拒绝；`target` 只接受 reality |
| 节点 `awg.py` | 配置渲染黄金文件；peer dump 解析（含从未握手、异常字段）；参数不匹配拒绝 |
| 节点 `nft_render` | awg0 规则黄金文件；端口排除；counter 存在；**断言未新增 mark/table** |
| 节点 `apply` | 顺序、失败回滚、幂等（连续 apply 3 次） |
| 盒子 `render/awg` | 配置渲染；MTU/MSS 注入；非法 transport 拒绝 |
| 盒子 `policyrouting` | `table 2022` 默认出口替换幂等；reality 与 awg 不互相污染；快照/回滚；**断言不创建 table 2023** |
| 盒子 `payload` | transport 解析、版本闸门、`manualSwitchTargets` 只含 reality；不识别任何自动切换指令 |
| 健康判定 | 阈值、连续失败计数、去重/冷却；断言判定模块不持有 transport 写权限 |
| 手动切换 API | 原因必填、`confirmImpact`、`expectedFromTransport` 乐观锁、目标非 reality 拒绝、并发 `pending` 拒绝、审计落库 |
| 无自动切换守卫 | 注入告警/模块缺失/重启/轮换失败等场景，断言 `transport` 与 `transport_override` 不变 |

### 7.2 集成测试

环境：2 台 Linux VM（或 netns）+ 内核 AWG；控制面 SQLite；节点 agent；模拟盒子（Go 运行时或脚本）。

| 场景 | 步骤 | 通过标准 |
|---|---|---|
| 端到端连通（网关） | 建线路 → 下发 → 盒子起 awg0 → LAN 客户端访问 TCP/UDP/ICMP | 全部通；节点侧源地址为 `/32` |
| 端到端连通（旁路） | `@customer_hosts` 客户从 WAN 访问 | 客户流走 awg0 并 SNAT 为 `/32`；非客户流不受影响 |
| 端到端连通（透明） | 国际 TCP + DNS 经 punt | 进入既有 inet 分类 → 0x2023 → 2022 → awg0；UDP/QUIC 仍 L2 直通 |
| 多线路隔离 | 同节点 3 条 awg 线路，各自 `/32` | 流量进入各自 socks；无串线 |
| 与 reality 共存 | 同节点 awg + reality 线路 | reality 不受影响；sing-box 不重启 |
| 配置幂等 | 重复 apply 同一 payload 5 次 | 无重复 rule、无抖动、`table 2022` 只有一条 default |
| 参数轮换 | 两阶段轮换 | 业务中断 < 5s；旧 peer 最终移除 |
| 密钥轮换 | 双 peer 重叠 | 切换期间不断流 |
| 手动切换 AWG → REALITY | 后台提交切换 | 两端 ack ≤ 2 轮询周期；业务 10 分钟内恢复；审计含前后状态 |
| 无自动切换（关键门禁） | 阻断 AWG UDP 并保持 30 分钟 | `transport` 始终不变；critical 告警按时产生；无自动记录 |
| 目标非法 | 请求 `target=awg` 或 `hy2` | 400/422；transport 不变；审计记录拒绝原因 |
| 切换并发保护 | 同线路并发提交两次切换 | 第二次被拒；仅一条记录生效 |
| 切换失败留痕 | 目标节点不可达 | `result=failed`；旧配置保留；不自动回滚 |
| 控制面重启 | 重启 API | 节点/盒子继续工作；恢复后版本一致 |
| 节点重启 | reboot | awg0 自动起；30s 内握手 |
| 盒子重启 | reboot | 恢复上次成功配置；不进入 direct 泄漏 |

### 7.3 真机测试

| 类别 | 用例 | 通过标准 |
|---|---|---|
| 连通性 | LAN/客户 TCP/UDP/ICMP/DNS；IPv4 大包 | 全通；无 DNS 泄漏 |
| 三模式入口回归 | 对比改造前后 nft 规则集 | 除出口设备与 NAT/MSS 外无差异 |
| 地址语义 | 节点 `tcpdump -ni awg0` 看源地址 | 恒为分配 `/32`，不出现客户端私网地址 |
| MTU | `ping -M do` 逐级 1408→1280；`curl` 大文件；`iperf3 -M` | 无黑洞；MSS clamp 生效 |
| 切换 | 节点防火墙 drop UDP / tc 丢包 50% | 告警产生；transport 不变；后台手动切 reality 后业务恢复 |
| 弱网分档 | tc 丢包 5% 与 10% 各跑 10 分钟 | 分别触发 warn / critical；建议文案为切 REALITY；均不自动执行 |
| UDP 全封 | drop 全部 UDP | 明确建议 REALITY；手动切换后恢复 |
| DNS | 三模式下 `dig` + 抓包 | 解析经 awg0 到节点；切回 reality 后回 gfctun；`verify-dataplane-dns.sh` 通过 |
| 并发 | 100/500/1000 并发连接；多客户端 | 无崩溃；内存/CPU 在预算内 |
| 吞吐 | iperf3 单/多流，与 reality 对照 | ≥ 80% 基线 |
| 故障注入 | kill awg-quick、删 peer、错参数、拔网线、断电 | 均能告警并恢复；无配置损坏；无自动 transport 变更 |
| 长稳 | 24h 持续流量 + 周期性重连 + 模块卸载/重装 | 无泄漏、无进程增长、无规则堆积；重装后能恢复 |
| 时钟 | 节点/盒子时间偏差 ±5min | 握手与指标仍正确（epoch 语义） |
| 安全 | 未授权 API、弱口令、篡改 OTA | 全部被拒 |
| 兼容 | 老固件收到 awg payload | 拒绝应用、保持 reality、上报错误 |

### 7.4 验收门禁

- 单元测试覆盖率：新增模块 ≥ 70%；健康判定与手动切换流程分支全覆盖。
- 集成测试全绿；真机用例 P0/P1 全过，P2 允许有明确记录的已知问题。
- 性能门禁：吞吐 ≥ 80% reality 基线；RTT 增量达标。
- **无自动切换门禁**：阻断类用例中 `transport` 与 `transport_override` 必须零变更，且不存在定时写入。
- **nft 红线门禁**：规则集中不存在 `0x2024`、`table 2023`、新增 `ip rule`。
- **DNS 门禁**：`verify-dataplane-dns.sh` 三模式通过；无 DNS 泄漏。
- 手动切换演练：线路级一次，归档操作人、原因、前后状态、验证结果与审计。
- E2E-A / E2E-D 的 awg 变体通过；回归清单 = 单元 + E2E-A + E2E-D。
- 安全门禁：§4.6 全部项通过。

---

## 8. 风险登记表

| # | 风险 | 影响 | 概率 | 缓解措施 | 责任人 |
|---|---|---|---|---|---|
| R1 | 云厂商内核无 headers / DKMS 失败，AWG 模块无法加载 | 节点无法提供 awg | 高 | 安装前 preflight；锁定内核；预编译模块；失败则不纳入灰度并告警 | 待定（运维） |
| R2 | ImmortalWrt 无 `kmod-amneziawg` 包或构建失败 | 盒子无法集成，P3 阻塞 | 中高 | 提前构建验证；引入上游包或自建 kmod；不支持型号排除 | 待定（嵌入式） |
| R3 | UDP 被 QoS/封锁，隧道不可用 | 业务中断 | 高 | 告警后人工切 REALITY；端口可配；按运营商分批 | 待定（网络） |
| R4 | MTU 黑洞导致大包卡死 | 网页/视频异常，难定位 | 中 | 1408 + MSS 1360；真机 MTU 矩阵；监控重传 | 待定（网络） |
| R5 | `/32` 冲突或误分配 | 串线、流量进错 socks | 中 | DB 唯一约束 + 分配前校验 + 保留段；释放需 ack | 待定（后端） |
| R6 | 参数/密钥两端不一致 | 握手失败，整条线路断 | 中 | checksum + 版本化 + 两阶段轮换；失配拒绝应用 | 待定（后端） |
| R7 | 老固件被下发 awg 配置 | 盒子断网 | 中 | 兼容矩阵闸门；未知版本默认 reality；拒绝即回滚 | 待定（后端） |
| R8 | 告警误报/漏报 | 误切换或漏切，信任度下降 | 中高 | 阈值可配 + 多指标合并；演练注入校验检出率 | 待定（客户端） |
| R9 | **三模式出口切换引入入口规则漂移** | 某模式接管失效或流量泄漏 | 中高 | 逐模式 nft diff 回归；B0 三模式样本；门禁禁止入口规则变化 | 待定（嵌入式） |
| R10 | **DNS 跟随隧道后出现泄漏或解析失败** | 域名分流错误、隐私风险 | 中高 | `verify-dataplane-dns.sh` 三模式；抓包验证；失败即停止扩量 | 待定（网络/客户端） |
| R11 | 密钥泄露 | 线路被冒用 | 低中 | 私钥加密存储、最小下发、定期轮换、吊销流程 | 待定（安全） |
| R12 | 安全债在灰度期间被利用 | 设备被控、数据泄露 | 中 | P6 提前；设备 API 鉴权与 OTA 校验在 B1 前完成 | 待定（安全） |
| R13 | 节点内核升级导致 AWG 失效 | 节点重启后断 | 中 | 锁内核或 DKMS；维护窗口；升级后 verify | 待定（运维） |
| R14 | 性能不达基线 | 体验下降，需人工切回或暂停灰度 | 中 | 灰度性能门禁；必要时调 MTU/队列；不达标不扩量 | 待定（性能） |
| R15 | 控制面迁移失败 | 平台不可用 | 低 | 迁移前备份；幂等迁移；回滚脚本 | 待定（后端） |
| R16 | 运维不熟悉 AWG 排障 | 故障恢复慢 | 中 | runbook + 培训 + 关键命令卡片 + 切换演练 | 待定（运维） |
| R17 | AWG 无 FEC，弱网无法靠参数改善 | 高丢包线路体验差 | 中高 | 人工切 REALITY；弱网线路单独选型；不引入外层 FEC | 待定（网络） |
| R18 | 手动切换误操作或审计缺失 | 误切、无法追溯 | 中 | 原因必填 + 影响确认 + 乐观锁 + 审计只追加 | 待定（后端/运维） |
| R19 | **切回 AWG 的入口未定** | 切走后无法规范化恢复 | 中 | D-11 审批；先以“独立配置变更 + 审计”兜底 | 待定（产品/后端） |

---

## 9. 工作量估算

### 9.1 按工作流

| 工作流 | 内容 | 人日（低–高） | 不确定性 |
|---|---|---|---|
| 控制面 | 模型/迁移/API/渲染/前端最小改动 | 5–8 | 中 |
| 节点 Agent | awg.py、nft/routes/apply/metrics | 5–7 | 中 |
| 节点部署 | 一键脚本、幂等/回滚、内核适配 | 4–6 | **高**（云内核差异） |
| 盒子固件 | Go 渲染/编排/路由/init/构建/三模式回归 | 9–13 | **最高**（kmod + 镜像 + 入口回归） |
| 健康检测与手动切换 | 探针、判定、告警、切换 API/审计、控制面展示 | 5–7 | 中 |
| DNS 跟随隧道 | 路径打通、三模式验证、sniff | 4–6 | 中高 |
| 安全债 | 鉴权/口令/OTA/CORS/TLS | 6–9 | 中 |
| 测试 | 单元/集成/真机/长稳 | 4–6 | 中高 |
| 文档/运维 | schema、runbook、培训 | 2–3 | 低 |
| **合计** | | **44–65** | 含 25% 上浮 55–81 |

> 与 §3.1 口径一致（阶段合计 45–67，含评审与协调开销）。Hy2 接入已删除，因此比 v1.1 略降；三模式回归与 DNS 验收略增。

### 9.2 关键路径与并行建议

- 关键路径：P1 → P3 → P4 → P7。P3 的固件构建与三模式回归是最可能拖期的环节，应最先启动预研。
- 建议排班：
  - 后端 1 人：P1 + P4 控制面部分。
  - 节点/运维 1 人：P2 + P6 部署相关。
  - 嵌入式 1–2 人：P3（含三模式回归）。
  - 网络/客户端 1 人：P5 DNS 与 P4 探针。
  - 测试 1 人：P0 起介入。
  - 安全 0.5 人：P6。
- 若只有 2 名开发：先做 P1 + P2，盒子 P3 与安全 P6 串行，总量上浮约 20%。

### 9.3 最高不确定性说明

1. **盒子 kmod 构建与镜像体积**：取决于 ImmortalWrt 内核版本、包源、是否有 DKMS；不支持 kmod 的型号只能排除，**无用户态降级路径**。
2. **云节点内核 headers**：部分云镜像无匹配 headers，需换镜像或预编译模块。
3. **三模式入口回归**：透明模式的 punt 与旁路的 WAN 入口差异大，必须以逐模式 diff 与真机为准。
4. **DNS 跟随隧道**：`ext_const` / `bypass_ip` / `to_cn` 的 `return` 顺序可能导致 DNS 被提前放行到 WAN，必须真机抓包确认。
5. **真机吞吐/MTU**：跨境链路差异大，必须以实测为准。

---

## 10. 待定清单（实施前必须闭环）

| # | 待定项 | 影响阶段 | 建议决策方式 |
|---|---|---|---|
| T1 | ImmortalWrt 的 `kmod-amneziawg` / `amneziawg-tools` 实际包名与来源 | P3 | 构建验证（形态已定：kmod） |
| T2 | 云厂商内核是否可装 headers / DKMS；不支持时的节点准入策略 | P2 | 预检脚本 + 样本节点验证 |
| T3 | AWG UDP 端口最终取值（51820 或其他） | P1/P2 | 与 reality/hy2 端口规划一起定 |
| T4 | 节点是否继续保留 OpenVPN 并存 | P2 | 运维确认 |
| T5 | 参数与私钥的加密方式与密钥来源（KMS/本地密钥） | P1 | 安全评审 |
| T6 | 固件版本号规则与 `min_firmware_version` 具体阈值 | P1/P3 | 发布流程确认（对齐 VERSION_MATRIX） |
| T7 | IPv6 是否需要支持 | 全局 | 产品确认 |
| T8 | 节点内核升级策略：锁内核 vs DKMS | P2/P7 | 运维确认 |
| T9 | 灰度批次规模与观察期是否按本方案执行 | P7 | 运营确认 |
| T10 | 手动切换权限：仅 admin，还是下放到 operator；关键线路是否双人复核 | P1/P4 | 运维 + 安全评审 |
| T11 | 告警通知渠道（邮件 / IM webhook）与值班响应 SLA | P4 | 运维确认 |
| T12 | **切回 AWG 的入口与语义**（独立配置变更 / 未来作为切换目标） | P1/P4 | 产品 + 架构确认（D-11） |
| T13 | 外层 FEC（UDPSpeeder 类）是否永久不做 | 全局 | 当前结论为不做；如重启须单独立项并附实测数据 |
| T14 | OTA 通道与批次（本期数据面走固件/人工通道的具体操作口径） | P7 | 运维 + 发布确认（D-08） |
| T15 | 三模式中旁路/透明现网占比与灰度抽样比例 | P7 | 运营确认 |

---

## 11. 文档与规范同步清单（全部为**拟改**）

| 文档 | 需要补/改的内容 | 关联 | 审批 |
|---|---|---|---|
| `docs/UNBOUND_ARCHITECTURE.md` | 国际 DNS 出口随 active transport；保留 LAN `:53` 仅 unbound | D-01 | 必须 |
| `docs/SINGBOX_ARCHITECTURE.md` | forward-node `/32` route 规则与顺序；awg 模式下 sing-box 职责 | D-02 | 必须 |
| `docs/NFT_ARCHITECTURE.md` | 登记 `awg0`；`table 2022` 出口可切换；节点 `iifname awg0`；SNAT/MSS；声明无新增 mark/table | D-03/05/06 | 必须 |
| `docs/BYPASS_MODE.md` | 出口设备可切换；入口与 `@customer_hosts` 不变 | D-06 | 必须 |
| `docs/TRANSPARENT_MODE.md` | 出口设备可切换；punt 点、回程 MAC 表不变 | D-06 | 必须 |
| `docs/CLIENT_STATE.md` | `transport.json` / `awg0.conf` 路径 | D-09 | 必须 |
| `docs/VERSION_AND_RELEASE.md` / `VERSION_MATRIX.json` / `CHANGELOG.md` | Dataplane-Arch 定级、组件地板、版本条目 | D-08 | 发版时 |
| `docs/NODE_AGENT.md` | 节点 `awg0`、peer 指标、`/32` 分流 | D-03 | 建议 |
| `docs/TEST_PLAN.md` | awg 的 E2E-A/D 变体、`verify-dataplane-dns.sh`、长稳 | SC-11 | 建议 |
| `docs/USER_POLICY_ROUTING.md` | 无需改动作空间；可补一句“awg 复用 `0x2023`” | SC-09 | 可选 |

> 本文件不执行上述任何修改；每条按 `approval-diffs.md` 的“确认修改”流程执行。

---

## 12. 研发治理约定

沿用 v1.1 §11，并已收敛为独立规则草案 [`amneziawg-dev-constraints.mdc`](./amneziawg-dev-constraints.mdc)。要点：

- **一条工作线 = 一个会话 = 一个分支**；改动前给文件清单，改动后给 diff 摘要。
- **架构级变更**（新增契约字段、改变接管/出口模型、新增依赖）必须写 ADR 并经用户确认。
- **先改规范、再改代码**：nft / unbound / sing-box / 固件，未完成差异清单与确认前只读。
- 需求外问题只记录、不顺手改。

---

## 附录 A：一页纸执行摘要

1. **两端都用内核 AmneziaWG**（kmod + `awg-quick`，接口 `awg0`），节点复用 `tproxyIface=awg0` 接入现有 sing-box，reality 原样保留；awgm-box 只作对照实验。
2. **不新增 mark、不新增路由表**：盒子继续 `0x2023 → table 2022`，只把 `table 2022` 的 default 在 `gfctun` / `awg0` 间切换；节点继续 `0x100 → table 100`，只加 `iifname awg0`。
3. **三种模式全覆盖**：网关 / 旁路 / 透明的入口接管全部不变，只换出口；透明模式 punt 点与回程 MAC 表不动。
4. **DNS 跟随业务隧道**：awg 模式下国际 DNS 走 awg0，reality 下回 gfctun；需同步 `UNBOUND_ARCHITECTURE.md`（D-01）。
5. **线路加 `transport`**（`reality` / `awg`），awg 线路用唯一 `/32` 作为节点侧分流键；控制面做兼容矩阵闸门。
6. **没有自动回退**：系统只检测、判定、告警；切换由人在后台一键执行，**目标只有 REALITY**。
7. **Hy2 维持现状**：不新增 transport、不作为切换目标、不改变 `TEST_PLAN.md` 的未验证结论。
8. **AWG 无协议层 FEC**：不内嵌、不套外层 FEC；弱网只告警并建议切 REALITY。
9. **版本定级 Dataplane-Arch（至少 Major）**：正式发版时更新矩阵、CHANGELOG 并跑 `check_release`；试编不升号。
10. **审批先行**：`approval-diffs.md` 的 11 条差异未确认前，不改 nft / unbound / sing-box / 固件相关代码与规范。
