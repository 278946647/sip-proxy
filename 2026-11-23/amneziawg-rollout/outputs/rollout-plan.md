# GFC AmneziaWG 三层隧道改造 · 可执行实施方案

- 文档性质：**开发排期 + 改动清单**（不是可行性论证；论证见 `2026-11-23/architecture-options/outputs/architecture-options.md` §9/§10）
- 代码基线：`main` @ `03e7237`（产品版本 `v2.1.0`）
- 编写方式：只读代码分析 + 架构结论落地；**未修改任何代码**
- 标注约定：**【决策】** 已确认并进入实施；**【建议】** 推荐做法，需评审确认；**【待定】** 需要真机验证或产品/运维确认，不得臆测
- 估算单位：人日（person-day），量级区间；不含等待硬件/云资源的时间

## 变更记录

### v1.1（2026-11-24）本次修订

1. **回退改为纯手动**：删除全部“自动切回 / 自动回退 / 回退状态机”设计，改为「持续检测 + 告警 + 后台一键手动切换」。新增 §4.10（检测指标与阈值、告警呈现、切换操作流程、前后状态对比、审计、验证）并重写 §5（灰度与手动切换）。盒子侧只检测与上报，**任何情况下不得自行改变 transport**。
2. **盒子侧确定内核 kmod**：`amneziawg` kmod + `awg` / `awg-quick` 为唯一主线；awgm-box 从主线开发路径移除，仅在 §0.3 保留为对照实验记录。P0/P3 的表述、依赖与风险条目同步调整。
3. **FEC 核实与弱网路径**：核实 AmneziaWG（amneziawg-go / 内核模块 / tools）无任何 FEC 实现、参数或公开实验分支；方案采用「AWG 不内嵌 FEC，弱网按线路手动切换到 Hysteria2」。新增 §4.11，并把 `hy2` 作为可选 transport 纳入线路模型与手动切换流程（默认关闭）。
4. **新增 §11 研发治理约定**：项目规则文件清单、架构级变更申请/确认流程、会话与分支纪律。
5. **reality / hy2 互斥**：新增不变量（§1.3 第 7 条）与 payload `outboundPolicy` 约束，禁止 `urltest` 在 reality 与 hy2 之间自动挑选，作为“无自动切换”的补充。
6. 同步修订 §2 阶段、§3 改动清单、§4 配置骨架、§6 测试、§7 风险、§8 工作量、§9 待定项、附录 A。文中已不存在自动切换动作。

---

## 0. 冻结边界与前置假设

### 0.1 已确认边界（不再讨论）

| # | 边界 |
|---|---|
| B1 | GFC 盒子 ↔ 转发节点之间改用 **AmneziaWG 三层隧道**；盒子固件需重新编译集成 AmneziaWG；节点需具备一键部署 AmneziaWG 的能力 |
| B2 | 转发节点继续保留 sing-box，按源 IP 接管流量并送到对应 SOCKS 代理节点；现有 VLESS+REALITY 架构不变 |
| B3 | 每条线路分配**唯一内层 `/32`**，控制平台手动分配、系统自动下发；盒子把 LAN 客户流量全部 NAT 成该 `/32` |
| B4 | **回退只能由人工在后台一键执行**：盒子/节点只做检测与告警，不得自动改变 `transport`；不存在任何自动切回动作 |
| B5 | 盒子侧 AWG 的唯一实现为**内核 `amneziawg` kmod + `awg`/`awg-quick`**；awgm-box 不进入主线，只作对照实验记录 |
| B6 | AmneziaWG **不内嵌 FEC**；弱网场景按线路手动切换到已有的 **Hysteria2**（可选 transport，默认关闭）；外层 FEC（UDPSpeeder 类）不采用 |

### 0.2 本方案采用的技术形态【决策】

| 项 | 选择 | 理由 |
|---|---|---|
| 盒子侧 AWG 实现 | **内核 `amneziawg` kmod + `awg` / `awg-quick`**，接口名 `awg0` | 需要内核转发、MTU/分片控制、与 nft/策略路由协同；awgm-box 仅对照实验（见 §0.3），不进入主线 |
| 节点侧 AWG 实现 | 同上，Ubuntu PPA `ppa:amnezia/ppa` 安装 `amneziawg` | 与现有 systemd/nftables 运维模型一致 |
| 节点接客方式 | 复用现有 `tproxyIface` 机制，取值 `awg0`；sing-box `tproxy` 入站不变 | 代码里已有 `connectMode=openvpn → tun0` 的同构先例 |
| 线路身份 | `transport=awg` 的线路以 **内层 `/32`** 作为 `source_ip_cidr` 分流依据；`auth_user` 仅用于 reality/hy2 | AWG 无用户名字段，源 IP 是唯一稳定标识 |
| 备用传输 | 保留 `gfctun` + sing-box 的 VLESS/REALITY 与 Hysteria2；**切换由后台人工执行** | 满足“检测 + 告警 + 一键切换”，同时杜绝自动抖动 |
| 配置下发 | 控制面统一渲染 node payload 与 client payload，均带 `transport` 与 `configSchemaVersion` | 与现有 `payload_version()` + ack 机制一致；transport 只能由控制面 payload 改变 |

### 0.3 对照实验记录：awgm-box（不进入主线）

- **结论**：`amneziawg` kmod + `awg-quick` 为唯一实施路径。awgm-box（单二进制同时提供 AWG 服务端/客户端 + TPROXY/redirect + SOCKS 出站）仅作为**对照实验**保留记录，原因见 `architecture-options.md` §10：system TUN 接口名不可配置、`stack` 无枚举、集成模式绕过 router，不适合作为生产主路径。
- awgm-box **不作为 kmod 构建失败时的降级方案**。若某型号盒子无法构建 kmod，则该型号不纳入本期 AWG 灰度（型号准入【待定】），继续使用 REALITY。
- 对照实验只用于验证协议行为与性能基线，不产生主线代码分支，不进入固件包。

### 0.4 明确不在本期范围

- 转发节点操作系统替换为 ImmortalWrt（仍为 Ubuntu）。
- 去掉节点 sing-box 或替换 SOCKS 上游协议。
- IPv6 双栈 AWG（本期仅 IPv4 内层；IPv6 支持范围【待定】）。
- 多租户/站点作用域模型（属独立管理后台议题）。
- **AWG 协议层 FEC**（已核实不存在）与**外层 FEC 叠加**（UDPSpeeder / tinyfecVPN 类，已否决，见 §4.11）。
- **任何自动 transport 切换**（包括健康检查触发的自动回退、自动切回）。

---

## 1. 目标数据流（实施后的基线）

### 1.1 AWG 线路（`transport=awg`）

```
LAN 客户端
  → 盒子 nft：LAN forward 打 mark 0x2024，SNAT 成线路 /32
  → 盒子策略路由：fwmark 0x2024 → table 2023 → default dev awg0
  → AmneziaWG(UDP) 加密隧道
  → 节点 awg0（内核解密，peer allowed_ips = 该 /32）
  → 节点 nft：iifname awg0 → mark 0x100 + tproxy :12345
  → 节点 sing-box tproxy 入站
  → route: source_ip_cidr == /32 → 对应 socks outbound
  → 上游 SOCKS 代理 → 目标
```

- 回程：节点 sing-box 以原始 5 元组回包 → 目的 `/32` → 命中 awg0 的 cryptokey route → 隧道回盒子 → conntrack 反 NAT → LAN 客户端。
- DNS：盒子 LAN `:53` 仍被 hijack 到本地 unbound；unbound 的 DoH/上游必须命中隧道 mark，经 awg0 到节点；节点 tproxy 捕获 `:53`，由 sing-box DNS 经 SOCKS detour 解析。
- 节点原有 VLESS/REALITY(8443/tcp)、Hysteria2(18443/udp) 入站与 AWG(UDP 自定义端口) **并存**。

### 1.2 REALITY 线路（`transport=reality`）

保持现状不变：盒子 `gfctun` + mark `0x2023` + table `2022`；节点按 `auth_user` 分流。该路径是 AWG 的**手动切换目标之一**（不是自动回退目标）。

### 1.3 关键不变量

1. 一个 line 只对应一个盒子、一个 `/32`、一个 AWG peer。
2. 同一节点内 `/32` 全局唯一；不同节点可复用同一地址空间。
3. 节点的 `awg0` 只承接 `transport=awg` 的线路；reality/hy2 线路的流量不得进入 awg0。
4. 盒子任一时刻只有一个“活动传输”，但三条路径（awg / reality / hy2）的配置都必须可用，便于人工一键切换。
5. 所有配置下发以 `payload_version` 为准；两端参数不一致必须拒绝应用，而不是“尽力而为”。
6. **transport 只能由控制面 payload 驱动改变**；盒子本地健康检查只产生状态与告警，不得写入 transport。
7. `transport=reality` 时出站固定 VLESS/REALITY，`transport=hy2` 时固定 Hy2；**不得用 `urltest` 或负载均衡在两者之间自动挑选**，否则等同于自动切换传输。

### 1.4 Hysteria2 传输（`transport=hy2`，可选，默认关闭）

```
LAN 客户端
  → 盒子 nft：按 reality 路径打 mark 0x2023
  → fwmark 0x2023 → table 2022 → default dev gfctun
  → 盒子 sing-box TUN 入站
  → 强制 Hysteria2 outbound（QUIC/UDP 18443）
  → 节点 Hysteria2 入站（按 auth_user 分流）
  → 对应 socks outbound → 目标
```

- 与 reality 共用盒子 `gfctun` 路由，不需要新增内核接口；区别只在 sing-box 出站选择（强制 Hy2，不走 `urltest`）。
- 对称地，`transport=reality` 时必须强制 VLESS/REALITY 出站；**不得保留“`urltest` 自动挑选 Hy2”的旧行为**，否则等于系统在无人干预下改变传输。
- 节点侧复用现有 Hysteria2 入站与 `_hy2_auth_user_route`，**无需新增数据面代码**。
- **重要边界**：Hysteria2 也是 UDP/QUIC。它适合“高丢包、高时延”的弱网，但**不能解决 UDP 被完全封锁**；UDP 全封时应手动切到 REALITY（TCP 8443）。
- 默认关闭：由线路级 `hy2_transport_enabled` 控制；未开启时控制面拒绝把 `transport` 设为 `hy2`，UI 不展示该选项。

---

## 2. 分阶段实施计划

### 2.1 阶段总览

| 阶段 | 目标 | 依赖 | 可并行 | 估算（人日） |
|---|---|---|---|---|
| P0 | 契约冻结与实验环境 | 无 | — | 2–3 |
| P1 | 控制面数据模型 / 渲染 / API（含 Hy2 接入） | P0 | 与 P6 并行 | 6–9 |
| P2 | 节点侧 AWG 服务端 + 一键部署 | P0；P1 的 payload 契约 | 与 P3 并行 | 6–9 |
| P3 | 盒子固件 AWG + 路由 + 编排 | P0；P1 的 client payload 契约 | 与 P2 并行 | 10–14 |
| P4 | 健康检测 / 可观测性 / 手动切换 | P2、P3 | 部分与 P5 并行 | 5–7 |
| P5 | DNS 路径与分流一致性 | P3 | 可与 P4 并行 | 3–5（启用 fake-ip 则 +5） |
| P6 | 安全债（设备 API / 口令 / OTA） | 无 | 全程并行 | 6–9 |
| P7 | 灰度、验收、运维移交 | P1–P6 | — | 6–9 |
| P8 | 文档与 runbook 收尾 | 随阶段 | 全程 | 2–3 |

**总量级：46–68 人日；含 25% 不确定性上浮后 57–85 人日。** 最高不确定性在 P3（固件内核模块）与 P2（云内核/DKMS）。

### 2.2 依赖关系

```
P0 ──┬─> P1 ──┬─> P2 ──┐
     │        └─> P3 ──┼─> P4 ──> P7
     │                 └─> P5 ──┘
     └─> P6 ────────────────────┘
P8 随各阶段滚动
```

可并行项：
- P2 与 P3 在 P1 契约冻结后并行；两者只通过 payload schema 耦合。
- P4 的健康探针契约可与 P2/P3 的实现并行定义。
- P5 可在 P3 的 `awg0` 路由可用后独立开发。
- P6 不依赖数据面，可从第一天并行，但**必须在 P7 全量灰度前完成**。

### 2.3 各阶段完成判据

#### P0 契约冻结与实验环境（2–3 人日）

工作项：
- 冻结 payload schema（node / client 两份），写进文档并打 `configSchemaVersion`。
- 冻结 `Line.transport` 取值：`reality`（默认）/ `awg` / `hy2`（可选，默认关闭）；冻结 `/32` 字段命名、AWG 参数块命名。
- 记录 FEC 核实结论（协议层无 FEC）与弱网切换路径（手动切 Hy2），不再安排 FEC 开发。
- 准备实验环境：1 台 Ubuntu 云节点（可装 headers）+ 1 台盒子（可刷自编译固件）+ 1 条测试线路。
- 定义健康检测字段、阈值与告警级别（见 §4.8 / §4.10）；明确“只检测、不自动切换”。
- awgm-box **不进入 P0/P3 排期**，也不作为完成判据；如需对照数据，单独立项、独立记录，不产生主线分支。

完成判据：
- schema 文档评审通过，节点/盒子/控制面三方对字段名与必填性无歧义。
- 实验节点 `modinfo amneziawg` 成功；盒子刷入含 kmod 的测试固件后 `ip link add awg0 type amneziawg` 成功（或明确记录失败原因）。
- 指标采集脚本能在两端各采到一次 peer dump 与 nft counter。
- 健康状态能上报到控制面并生成一条告警，且不改变 `transport`。

#### P1 控制面数据模型 / 渲染 / API（6–9 人日，含 Hy2 接入）

工作项：
- 新表/字段与迁移（§3.1）。
- `build_node_payload` / `build_client_payload` 增加 transport（含 hy2）与 awg 块。
- 线路创建/更新、`/32` 分配、密钥生成、参数版本、兼容性校验。
- 手动切换 API（含原因、前后状态、审计）与健康状态字段。
- 管理 API 与审计。

完成判据：
- 新建一条 `transport=awg` 线路能自动生成 `/32`、密钥对、参数版本，并在 `config-preview` 中看到完整 awg 块。
- `transport=hy2` 在线路开启 `hy2_transport_enabled` 前被拒绝；开启后可正常渲染。
- 重复 `/32`、越界地址、与节点网关冲突会被拒绝并返回明确错误码。
- `transport=reality` 线路的 payload 与改造前逐字节一致（回归快照测试）。
- 手动切换接口能记录操作人、原因、前后 transport、配置版本与验证结果；未带原因或未确认影响面时拒绝。
- 所有新增写操作进入 `OperationLog`。

#### P2 节点侧 AWG 服务端 + 一键部署（6–9 人日）

工作项：
- `awg0` 配置渲染、`awg-quick` 启停、peer 下发。
- nft/策略路由把 `awg0` 接入现有 TPROXY 路径。
- 一键安装/回滚脚本，幂等，失败不影响 reality。
- 指标采集。

完成判据：
- 同一节点上：reality 线路在 AWG 安装前后均可正常连通；`gfc-sing-box` 未被非预期重启。
- `nft list table inet gfc` 中存在 `iifname "awg0"` 的 tproxy 规则，且 counter 随测试流量增长。
- 重复执行安装脚本 3 次无副作用；`--rollback` 后 awg0 消失、reality 仍可用。
- 节点重启后 awg0 自动恢复，peer 握手在 30s 内完成。

#### P3 盒子固件 AWG + 路由 + 编排（10–14 人日）

工作项：
- 固件包集成 kmod/tools；`awg0` 配置渲染与 procd 服务。
- `gfc-routing.sh` 支持 awg 传输、NAT 到 `/32`、MSS clamp。
- orchestrator 应用配置、应用失败回滚、响应控制面 transport 变更（**无本地自动决策**）；payload 兼容性拒绝。
- 状态上报（含健康指标，只读）。

完成判据：
- 盒子收到 `transport=awg` payload 后：`awg0` 起来、LAN 客户端源地址在节点侧表现为 `/32`、业务连通。
- 收到不兼容 payload（老固件/缺字段）时不应用、保持上一份可用配置，并上报明确错误。
- 盒子重启/断电恢复后自动回到最近一次成功配置。
- 人为制造健康告警/模块缺失，盒子的 `transport` 与路由不发生变化，只上报状态。
- `transport=reality` payload 仍走原路径，行为无变化。

#### P4 健康检测 / 可观测性 / 手动切换（5–7 人日）

工作项：
- 两端 peer 级指标、nft/conntrack 计数、探针（只读采集）。
- 健康判定与告警（阈值、去重、静默、升级），**不包含任何自动切换动作**。
- 控制面展示：线路健康状态、告警中心、前后状态对比。
- 后台一键手动切换流程：目标选择（reality / hy2）、原因、影响确认、执行、验证、审计。

完成判据：
- 人为阻断 AWG UDP 后，控制面在约定时间内出现该线路告警，**transport 保持不变**。
- 恢复 UDP 后告警可人工关闭；系统不自动切换、不自动切回。
- 运维可在后台完成一次 AWG → REALITY 手动切换：有操作人、原因、前后状态、验证结果与审计记录。
- 控制面能看到：握手龄、tx/rx 增量、peer 数、`/32` 维度流量、健康状态与切换历史。
- 不存在任何“连接状态”字段（只允许 peer/会话计数与时间戳）。

#### P5 DNS 路径与分流一致性（3–5 人日，fake-ip 另计）

工作项：
- 明确 DNS 出站 mark，禁止被 bypass 集合提前放行。
- 节点侧 DNS 捕获与分流规则。
- 若启用 fake-ip：池版本化、两端一致性校验、失配拒绝。

完成判据：
- 盒子 LAN 客户端 `dig` 的解析请求实际经 awg0 到达节点（用 nft counter + 节点抓包证明）。
- 域名分流在 AWG 与 REALITY 两条路径下结果一致（同一测试域名集合）。
- 若启用 fake-ip：两端池/映射校验和不一致时拒绝应用并告警。

#### P6 安全债（6–9 人日）

范围与判据见 §3.6。完成判据：设备管理 API 未授权请求全部 401/403；`setup-hint` 不再泄露初始口令；出厂 root 口令每台唯一且首登强制改；OTA 校验缺失时拒绝安装。

#### P7 灰度与验收（6–9 人日）

判据见 §5、§6。完成判据：灰度批次全部达到健康判据；手动切换演练成功（线路级、节点级）；runbook 可被未参与开发的运维独立执行。

---

## 3. 改动清单（按仓库模块）

> 说明：行号仅用于快速定位，实施时以函数名为准。标 **【新增】** 的为新建文件/函数；标 **【改】** 的为现有文件修改。

### 3.1 控制面 `gfc-platform/control-plane/api/app`

#### 3.1.1 数据模型 `models.py`【改】

| 对象 | 改动 |
|---|---|
| `Line` | 新增 `transport`（`String(16)`，默认 `"reality"`，取值 `reality` / `awg` / `hy2`）；新增 `hy2_transport_enabled`（`Boolean`，默认 false，控制 Hy2 是否可作为切换目标）；新增 `awg_inner_ip`（`String(45)`，可空，节点内唯一）；新增 `awg_params_version`（`Integer`，可空）；新增 `transport_override`（`String(16)`，可空，人工强制指定当前 transport，等同手动切换落库）；新增 `transport_updated_at` / `transport_updated_by`（可空，审计辅助）；新增 `min_firmware_version`（`String(32)`，可空） |
| `Node` | 新增 `awg_config_json`（`Text`，服务端密钥/端口/参数/池）；新增 `awg_capable`（`Boolean`，默认 false）；新增 `awg_kernel_version`（`String(64)`，上报）；新增 `awg_pool_cidr`（`String(64)`，可空，默认建议 `10.66.0.0/16` 按节点切分） |
| **`AwgPeer`【新增表】** | `id`、`line_id`（unique, FK）、`node_id`（FK）、`inner_ip`（unique with node_id）、`public_key`、`private_key_enc`（加密存储）、`preshared_key_enc`、`status`（`active` / `rotating` / `revoked`）、`key_version`、`rotated_at`、`revoked_at`、`created_at` |
| **`AwgParamsVersion`【新增表，可选】** | 若参数需要按节点多版本并存：`node_id`、`version`、`params_json`、`checksum`、`created_at`。若确定“单节点单版本”，可并入 `Node.awg_config_json`，【待定】 |
| **`TransportSwitchLog`【新增表】** | `id`、`line_id`、`operator_id`、`from_transport`、`to_transport`、`reason_category`、`reason_text`、`before_state_json`、`after_state_json`、`result`（`pending` / `applied` / `verified` / `failed` / `superseded`）、`requested_at`、`applied_at`、`verified_at`、`note`（`superseded` 表示被后续人工切换覆盖，**不存在系统自动回滚**） |

约束：
- `UniqueConstraint("node_id", "inner_ip", name="uq_awg_peer_node_ip")`。
- 迁移脚本必须幂等（参考现有 `migrate.py` 风格）。
- 任何 `transport` 变更必须写 `TransportSwitchLog`，且只能经由 §3.1.3 的手动切换接口。

#### 3.1.2 Schema `schemas.py`【改】

- `LineCreateIn`：新增 `transport`（创建时一次性确定）、`hy2_transport_enabled`、`awg_inner_ip`（可空，空则服务端分配）、`min_firmware_version`。
- `LineUpdateIn`：新增 `hy2_transport_enabled`、`awg_inner_ip`、`min_firmware_version`；**不得包含 `transport`**（变更只能走手动切换接口）。
- `LineOut` / `LineDetailOut` / `LineListItem`：新增 `transport`、`hy2_transport_enabled`、`awg_inner_ip`、`awg_public_key`（**不回显私钥**）、`awg_params_version`、`healthStatus`、`lastTransportSwitchAt`。
- 新增 `AwgProfileIn/Out`、`AwgPeerOut`、`AwgRotateIn`、`AwgRevokeOut`。
- 新增 `TransportSwitchIn`：`target`（`reality|awg|hy2`）、`reasonCategory`（`udp_blocked|packet_loss|latency|maintenance|other`）、`reasonText`（必填）、`confirmImpact`（必须为 true）、`expectedFromTransport`（乐观锁，防并发）。
- 新增 `LineHealthOut`：`status`（`healthy|degraded|critical|unknown`）、`metrics`、`thresholds`、`evaluatedAt`。
- 校验：`transport` 用 `pattern="^(reality|awg|hy2)$"`；`awg_inner_ip` 使用 `IPv4Network`/`IPv4Address` 校验为单主机 `/32`；`target=hy2` 时要求 `hy2_transport_enabled=true`。

#### 3.1.3 管理 API `admin.py`【改】

| 位置 | 改动 |
|---|---|
| `create_line`（约 `:815`） | 按 `transport` 分支；awg 时校验/分配 `/32`、生成密钥与 PSK、写 `AwgPeer`、设置 `min_firmware_version`；hy2 需 `hy2_transport_enabled=true`；失败整体回滚 |
| `update_line`（约 `:880`） | **禁止直接 patch `transport`**；transport 变更只能走 `POST /lines/{id}/switch-transport`；其余字段修改触发配置版本变更 |
| `preview_node_config`（约 `:700`） | 输出 awg 块（服务端私钥脱敏）与 peer 列表 |
| 新增 `GET /nodes/{id}/awg` | 查看节点 AWG 配置摘要、端口、参数版本、peer 数、`/32` 使用率 |
| 新增 `PUT /nodes/{id}/awg` | 启用/禁用、端口、MTU、参数版本；`write_critical` |
| 新增 `POST /nodes/{id}/awg/rotate-params` | 生成新参数版本；返回两阶段下发计划（先节点、后盒子） |
| 新增 `POST /lines/{id}/awg/rotate-keys` | 生成新密钥对，进入 `rotating`，支持双 peer 重叠窗口 |
| 新增 `POST /lines/{id}/awg/revoke` | 吊销 peer、释放 `/32`（需盒子已下线或已切换） |
| 新增 `GET /lines/{id}/awg` | 单线路 awg 详情（不返回私钥） |
| **新增 `POST /lines/{id}/switch-transport`** | **手动切换唯一入口**：校验目标 transport 兼容性、`hy2_transport_enabled`、并发 `expectedFromTransport`；当前 health 只作展示与快照，**不作为拒绝条件**；写 `TransportSwitchLog`；返回切换请求 ID 与前后状态快照 |
| **新增 `GET /lines/{id}/health`** | 返回健康状态、指标、阈值、最近评估时间；**只读，不触发切换** |
| **新增 `POST /lines/{id}/switch-transport/{switchId}/verify`** | 人工确认并记录验证结果（附自动采集的指标快照）；失败时只标记 `failed`，不自动回滚 |
| 新增 `GET /lines/{id}/switch-history` | 切换历史与审计详情 |
| `upgrade_client_device`（约 `:1791`） | 下发前校验固件版本与 `awg_capable`；hy2 校验固件能力；不满足则拒绝（不自动降级） |
| `_log_op`（约 `:182`） | 所有新增写操作必须记录；记录参数版本与 `/32`，不记录私钥；切换操作额外写 `TransportSwitchLog` |

#### 3.1.4 节点 payload `node_config.py`【改】

- `build_node_payload`（约 `:182`）：
  - 新增 `transport` 汇总与 `awg` 块：`enabled`、`iface=awg0`、`listenPort`、`serverInnerIp`、`mtu`、`paramsVersion`、`obfuscation`、`peers[]`。
  - `tproxyIface` 计算：`connectMode=awg` 或存在启用中的 awg peer 时为 `awg0`；`openvpn` 逻辑保留。
  - `dataplane.rules`：awg 线路使用其 `/32` 作为 `source_ip_cidr`；reality / hy2 线路保持 `auth_user` 路径。
  - hy2 线路不新增节点数据面代码，仅确保现有 Hysteria2 入站可用、线路启用且 `hy2_password` 已生成。
  - payload 增加 `configSchemaVersion`。
- `payload_version`（约 `:258`）：保持算法不变；awg 块参与哈希，确保参数变化必然触发重下发。
- `_build_forward_rules` / `_build_client_ingress`：按 `transport` 过滤，避免把 awg `/32` 混入 reality 用户列表。

#### 3.1.5 客户端 payload `client_config.py`【改】

`build_client_payload`（约 `:113`）新增：

```jsonc
{
  "configSchemaVersion": 3,
  "transport": "awg",
  "autoSwitch": false,
  "manualSwitchTargets": ["reality", "hy2"],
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

- `transport=reality` / `hy2` 时**不输出** `awg` 块，保持旧 payload 兼容。
- `transport=hy2` 复用已有 `hysteria2` 块；盒子只需强制使用 Hy2 outbound，仍走 `gfctun` 路由。
- `transport=reality` 时必须带 `outboundPolicy=forceReality`（新字段或等价约束），盒子据此**固定 VLESS/REALITY 出站、禁用 `urltest` 自动挑选 Hy2**；`transport=hy2` 时为 `forceHy2`。
- `autoSwitch` 固定为 `false`；`healthProbe.reportOnly` 固定为 `true`。盒子收到任何“自动切换”语义的字段都必须忽略并上报配置错误。
- `client_payload_version` 不变（仍为 sha256 前 16 位）。
- 私钥只在 `key_version` 变化时随 payload 下发一次；盒子持久化后，后续 payload 不再包含私钥。私钥字段不参与 `payload_version` 的稳定比较（由 `key_version` 驱动），避免“省略私钥”导致版本抖动。

#### 3.1.6 权限 `permissions.py`【改】

- `LINE_CRITICAL_PATCH_FIELDS` 增加 `hy2_transport_enabled`、`awg_inner_ip`、`awg_params_version`；**`transport` / `transport_override` 不进入 PATCH 字段**，只能由切换接口写入。
- 手动切换复用 `write_critical`：默认仅 admin 可执行；operator 是否可执行由 RBAC 配置决定【待定】。
- `OPERATOR_LINE_PATCH_FIELDS` 明确**不允许** operator 改 `hy2_transport_enabled`，也不允许调用切换接口（除非 RBAC 显式放开）。
- 切换接口必须二次确认（`confirmImpact=true`）并记录原因；缺任一项拒绝。

#### 3.1.7 工具与迁移

- **【新增】** `awg_util.py`：X25519 密钥对生成、PSK 生成、参数生成与校验、`/32` 池分配与冲突检测、参数 checksum。
- **【改】** `migrate.py`：新增表与列；对 SQLite 使用 `ALTER TABLE ... ADD COLUMN` 幂等判断。
- **【改】** `auth_routes.py`：`setup_hint` 移除或改为仅回环/已认证可见（见 §3.6）。

#### 3.1.8 前端（管理后台）【改】

- `web/src/pages/Lines*`：新增 transport 展示、内层 IP 展示/分配、密钥轮换/吊销入口；线路详情页新增健康状态徽标与“切换传输”按钮。
- 手动切换弹窗：目标传输（reality / awg / hy2）、原因分类与必填说明、影响面提示、前后状态对比、二次确认；执行后展示验证清单。
- `web/src/pages/Nodes*`：AWG 状态卡片（peer 数、握手龄、`/32` 使用率、参数版本、告警）。
- 切换历史与审计详情页（操作人、时间、原因、结果、验证）。
- 类型定义与 API 封装同步。
- 本期只做最小可用；FortiGate 风格重构不在本方案内。

---

### 3.2 节点 Agent `gfc-platform/node-agent/node_agent`

#### 3.2.1 **【新增】** `awg.py`

| 函数 | 职责 |
|---|---|
| `render_awg_config(awg: dict) -> str` | 渲染 `/etc/amnezia/amneziawg/awg0.conf`：Interface（PrivateKey/ListenPort/MTU/Jc/Jmin/Jmax/S1/S2/H1-H4/PostUp/PostDown）、每个 peer（PublicKey/PresharedKey/AllowedIPs=`/32`） |
| `validate_awg_config(path) -> tuple[bool,str]` | 调 `awg-quick strip` 或 `awg syncconf` 前校验；参数缺失/范围非法直接失败 |
| `apply_awg(cfg) -> tuple[bool,str]` | `awg-quick up awg0`（已存在则 `awg syncconf`）；失败回滚到上一份配置 |
| `peers_dump() -> list[dict]` | 解析 `awg show awg0 dump`：public_key、endpoint、allowed_ips、latest_handshake、rx、tx、keepalive |
| `handshake_age(peer) -> int` | 当前时间 − latest_handshake；0 表示从未握手 |
| `awg_iface_up() -> bool` | `ip link show awg0` |

要点：
- 私钥文件权限 `0600`，属主 root；目录 `0700`。
- `PostUp`/`PostDown` 只做必要项（`sysctl -w net.ipv4.conf.awg0.rp_filter=2` 等），不写业务 nft。
- 参数校验必须覆盖 `Jc/Jmin/Jmax/S1/S2/H1-H4` 的合法范围与两端一致性 checksum。

#### 3.2.2 `singbox.py`【改】

- `_build_forward_rules`：awg 线路以 `/32` 生成 `source_ip_cidr` 规则；保留 reality 的 `auth_user` 规则。
- `render_singbox_config`（约 `:230`）：**不新增 AWG endpoint**（内核 AWG 不经过 sing-box）；仅确认 tproxy 入站存在、DNS 逻辑不变。
- tproxy 入站增加 `sniff`（TLS SNI / HTTP Host / QUIC），用于无 fake-ip 时的域名分流；确认真机 sing-box 版本支持该字段【待定】。
- 对 awg 来源的 DNS（`iifname awg0` 的 53）保持 `hijack-dns` 行为。

#### 3.2.3 `nft_render.py`【改】

- `render_forward_nft`：
  - `tproxy_iface` 已是参数，传入 `awg0` 即可；补充 `counter` 关键字用于可观测性。
  - 明确排除 AWG 自身端口：`udp dport <awgListenPort> return`，避免把隧道封装流量再次 TPROXY。
  - `iifname "$wan_iface" return` 顺序保持不变；`awg0` 不属于 WAN，逻辑成立。
  - UDP 规则保留（SOCKS 上游 `udp_over_tcp` 仍生效）。
- 新增可选 `peer_counters` 渲染：按 `/32` 的 `counter` 规则或 `map`（若用 map，需评估 nft 版本）。

#### 3.2.4 `apply.py`【改】

- `apply_payload`：
  - 新增 `connect_mode == "awg"` 分支：先 `apply_awg`，再渲染 sing-box，再 SNAT/TPROXY/nft，最后重启 sing-box。
  - 顺序原则：**先保证旧 reality 可用，再启用 awg**；任一步失败回滚 awg 并保留原 sing-box 配置。
  - `tproxy_iface` 为 `awg0` 时，`ensure_tproxy_policy` 与 `ensure_local_egress_policy` 必须成功，否则回滚。
  - 配置落盘前保留上一份 `sing-box.json` / `gfc.nft` 快照，失败恢复。
- `_render_nftables`：支持 awg 端口排除参数。
- 幂等：重复 apply 不产生重复 `ip rule`；沿用现有 `_clear`/ensure 风格。

#### 3.2.5 `routes.py`【改】

- `ensure_tproxy_policy(tproxy_port, iface="awg0")`：保持 `fwmark 0x100 → table 100`；`table 100` 的 `local 0.0.0.0/0 dev lo` 不变。
- 新增 `ensure_awg_routes(peer_cidrs)`：确保每个 `/32` 经 `awg0` 可达（通常 `awg-quick` 已按 `allowed_ips` 安装，仍做校验）。
- 新增 `apply_mss_clamp(iface, mss)`：在节点侧对经 awg0 的 TCP SYN 做 clamp（可选，主要 clamp 在盒子）。
- 保证 `rp_filter`、`ip_forward` 已开启（现有 sysctl 已覆盖，补充 `awg0` 接口级）。

#### 3.2.6 `metrics.py`【改】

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

- 严禁输出 `connected: true/false` 之类伪连接状态。
- `_connect_mode` 支持 `awg`。
- 采集失败不影响主循环；字段缺失时置 `null` 并带 `error`。
- 增加 `health` 汇总：`status`（`healthy|degraded|critical|unknown`）、`handshake_age_sec`、`probe_fail_count`、`loss_pct`、`rtt_ms`、`evaluated_at`。`status` 仅由阈值推导，用于展示与告警，**不得作为切换触发源**。

#### 3.2.7 `runner.py` / `client.py` / `state.py`【改】

- `runner.run_loop`：payload 中 `awg.paramsVersion` / `awg.peers` 变化时触发重应用；ack 返回 `awgAppliedVersion`；上报 `health` 汇总。
- `state.py`：持久化最近一次成功 awg 配置哈希与参数版本，用于幂等与配置回滚（**不是传输回退**）。
- `client.py`：上报 metrics 时带上 `awg` 与 `health` 块；失败重试沿用现有退避。
- **硬约束**：节点 agent 没有任何修改线路 `transport` 的代码路径；切换只由控制面 payload 驱动。

---

### 3.3 节点部署脚本 `gfc-platform/deploy/node`

#### 3.3.1 `install-ubuntu.sh`【改】

- 增加：
  - `linux-headers-$(uname -r)` 安装与校验。
  - `add-apt-repository ppa:amnezia/ppa`（或等价源），`apt-get install amneziawg`。
  - `modprobe amneziawg` + `modinfo amneziawg` 校验；失败则**明确退出码**并提示“reality 不受影响”。
  - 创建 `/etc/amnezia/amneziawg`，权限 0700。
  - `systemctl enable awg-quick@awg0`（若使用 systemd unit）或由 node-agent 管理。
- 幂等：已安装则跳过；不重复写 systemd unit；不重启 `gfc-sing-box`。
- 失败隔离：AWG 安装失败只回滚 AWG 相关包/文件，不触碰 sing-box 配置与 nft 表。

#### 3.3.2 **【新增】** `install-awg.sh`

- 子命令：`preflight` / `install` / `verify` / `rollback`。
- `preflight`：内核版本、headers、模块可用性、`awg` 工具、端口占用（与 hy2 18443、reality 8443 冲突检查）。
- `install`：调用 PPA 安装、`modprobe`、创建目录。
- `verify`：`awg --version`、`modinfo`、`ip link add/del` 冒烟。
- `rollback`：`awg-quick down awg0`、删除配置、可选卸载包；不删除 `/etc/gfc-node` 其他内容。
- 退出码语义固定，供控制面/运维判断。

#### 3.3.3 `reconfigure-node.sh` / `install.sh`【改】

- 将 AWG 作为可选步骤接入，默认不改变现有 reality 行为。
- 在节点首次激活响应中上报 `awg_capable` / `awg_kernel_version`。

---

### 3.4 盒子固件与运行时 `gfc-client`

#### 3.4.1 **【新增】** `internal/render/awg/awg.go`

| 函数 | 职责 |
|---|---|
| `Render(cfg) (string, error)` | 生成 `awg0.conf`：Interface（PrivateKey、Address=内层 `/32`、MTU、Jc/Jmin/Jmax/S1/S2/H1-H4、PostUp/PostDown）、Peer（PublicKey、PresharedKey、Endpoint、AllowedIPs=`0.0.0.0/0`、PersistentKeepalive=25） |
| `Validate(cfg) error` | 参数范围、必填、版本一致性 |
| `Checksum(cfg) string` | 参数+公钥的稳定哈希，用于两端一致性校验 |

要点：
- `AllowedIPs=0.0.0.0/0` 只用于把流量送进 awg0；实际选路仍由 fwmark/table 决定，避免污染主路由表（`Table = off` 或在 `awg-quick` 后删除默认路由）。
- 私钥文件 0600，配置目录 0700。
- 不在 `PostUp` 里写业务 nft；业务规则仍由 `gfc-routing.sh` 统一管理，避免两处状态漂移。

#### 3.4.2 `internal/config/config.go`【改】

- 新增路径：`AwgConfig`（`/etc/gfc-client/awg0.conf`）、`TransportState`（`/etc/gfc-client/state/transport.json`）。
- 新增字段：`FirmwareVersion`、`ConfigSchemaVersion`（从环境或文件读取）。

#### 3.4.3 `internal/payload/mode.go`【改】

- 新增 `Transport(payload) string`：读取 `transport`，非法值返回 `""`。
- 新增 `IsAwg(payload) bool`、`MinFirmwareOK(payload, current) bool`。
- 保持 `IsDirect` / `RoutingMode` 行为不变。

#### 3.4.4 `internal/orchestrator/orchestrator.go`【改】

| 函数 | 改动 |
|---|---|
| `ApplyPayload` / `applyPayload` | 按 `transport` 分支：reality/hy2 走原 `gfctun` 路径（reality 强制 VLESS/REALITY outbound、hy2 强制 Hy2 outbound，均禁用 `urltest` 跨传输挑选）；awg 先渲染/校验 awg 配置，再写 bundle、更新路由、重启必要服务 |
| `Rollback` / `rollbackQuiet` | **配置应用失败回滚**（不是传输回退）：同时恢复 awg 配置与路由状态；回滚后再做一次连通性探测 |
| `postDataplaneRepair` / `restartDataplaneServices` | 增加 `gfc-awg` 服务；仅重启受影响的服务（awg 生效时不必重启 sing-box） |
| `purgeStaleTun` | 保持 reality/hy2 的 TUN 清理；awg 模式不清理 gfctun（作为手动切换目标保留） |
| `trackedFiles` | 加入 `awg0.conf`、`transport.json`，纳入快照/配置回滚 |
| `applyRoutingModeFromPayload` | 增加 transport 切换后的路由重载；**唯一允许改变 transport 的入口** |

#### 3.4.5 `internal/policyrouting/*`【改】

- `types.go`：新增 AWG 的 mark/table 常量（建议 `MARK_AWG=0x2024`、`TABLE_AWG=2023`）。
- `apply.go`：新增 `ApplyAwg(innerIP, iface, mtu, mss)`：
  - `ip rule add pref 100 fwmark 0x2024 lookup 2023`（幂等）。
  - `ip route replace default dev awg0 table 2023`。
  - `nft` 规则：LAN forward 打 mark、`oifname awg0 return`、SNAT 到 `/32`、MSS clamp。
  - 清理时只删自己的规则，不碰 reality 的 `0x2023`/`2022`。
- `snapshot.go`：快照包含两张表与两条 rule，回滚可原子恢复。
- `validate.go`：校验 mark/table 不与现有冲突；校验 `awg0` 存在。
- `probe.go`：新增经 awg0 的探测（ICMP/TCP/DNS），只用于**健康上报与手动切换前后的状态对比**；不得据此改变路由或 transport。

#### 3.4.6 `internal/agent/runner.go`【改】

- `reconcileRoutingScheme` 旁边新增 `reconcileTransport`：仅比较控制面 payload 中的 `transport` 与本地 `transport.json`，**只接受控制面指令**。
- 新增健康循环：每 10s 采样并上报 `health`；达到阈值只更新状态、生成告警事件，**不执行任何切换**。
- 删除/禁止任何“连续失败触发回退 / 冷却后切回”的逻辑；代码评审需显式检查无定时器或健康分支调用 `ApplyTransport`。
- 上报事件：健康状态变化、探针失败、握手龄超阈值、配置应用失败；不含“自动切换”事件类型。

#### 3.4.7 `internal/api/server.go`【改】

- 状态接口增加：当前 transport、awg0 状态、最近握手、健康状态、最近一次手动切换时间/操作人、最近错误。
- 安全改造见 §3.6（鉴权中间件）。

#### 3.4.8 路由脚本 `deploy/immortalwrt/gfc-routing.sh`【改】

关键点（不写完整脚本）：
- 变量：`AWG_IFACE="${GFC_AWG_INTERFACE:-awg0}"`、`AWG_INNER_IP`、`AWG_MARK=0x2024`、`AWG_TABLE=2023`、`AWG_MTU`、`MSS_CLAMP`。
- `wait_tun` 扩展为 `wait_iface`，按当前 transport 等待 `awg0` 或 `gfctun`。
- `start_rules` 按 `GFC_TRANSPORT` 选择：
  - `reality` / `hy2`：保持现有 `MARK=0x2023` / `TABLE=2022` / `dev gfctun`（hy2 仅改变 sing-box 出站，不改路由）。
  - `awg`：`ip rule fwmark 0x2024 lookup 2023`、`ip route replace default dev awg0 table 2023`、NAT 到 `/32`。
  - **脚本不得根据探测结果自行改变 `GFC_TRANSPORT`**；该值只来自控制面 payload / 本地已落盘的 transport 状态。
- nft：
  - `oifname awg0 return`（避免二次标记）。
  - `ip daddr <nodePublicIp> udp dport <awgPort> return`（避免把隧道封装本身送进隧道）。
  - `tcp flags syn tcp option maxseg size set $MSS_CLAMP`（LAN→awg0 方向）。
  - SNAT 用 `snat ip to $AWG_INNER_IP` 而不是 `masquerade`，确保源地址恒为 `/32`。
- DNS：确保 unbound 的上游/DoH 流量命中 awg mark；核对 `ext_const` 集合是否会把 `1.1.1.1:853` 提前放行【待定，真机验证】。
- `stop_rules` 同时清理 awg 的 rule/table，但**不清 awg0 本身**（由 init 脚本管理）。
- hotplug：`99-gfc-tun` 增加对 `awg0` 的等待与重放。

#### 3.4.9 init 脚本与固件构建

- **【新增】** `deploy/immortalwrt/package/files/etc/init.d/gfc-awg`：procd 服务，`awg-quick up/down awg0`，`respawn`，依赖网络就绪。
- **【改】** `.../etc/init.d/gfc-sing-box`：保持 reality / hy2 能力；awg 模式下仍启动（作为**手动切换热备**，不参与自动决策），但不得抢占 `awg0` 路由【建议】。
- **【改】** `deploy/immortalwrt/config/gfc-packages.config`：加入 `kmod-amneziawg`、`amneziawg-tools`（或实际包名）、`kmod-wireguard`（若依赖）、`ip-full`、`nftables`。
- **【改】** `deploy/immortalwrt/scripts/rebuild-gfc-image.sh`：包清单校验、镜像体积门禁、构建后冒烟（`modinfo amneziawg`）。
- **【改】** `99-gfc-firstboot`：创建 awg 目录/权限；移除硬编码 root 口令（见 §3.6）。
- **【待定】** ImmortalWrt 官方/ImmortalWrt feed 是否提供 `kmod-amneziawg`；若不提供，需要引入 AmneziaWG 的 OpenWrt 包源码并随固件构建。

---

### 3.5 文档与契约

- **【新增】** `docs/AMNEZIAWG_ROLLOUT.md`（运维/开发共用）：拓扑、字段、健康检测与手动切换流程、排障。
- **【改】** `docs/NODE_AGENT.md`：awg 分支、指标字段。
- **【改】** `docs/SINGBOX_ARCHITECTURE.md`：说明 sing-box 在 awg 模式下仅承担 TPROXY/DNS/reality 服务端。
- **【新增】** `docs/PAYLOAD_SCHEMA.md`：node/client payload 字段与兼容矩阵。

---

### 3.6 安全债（本期必须完成，可与数据面并行）

| 项 | 位置 | 改动 | 判据 |
|---|---|---|---|
| 设备 API 无鉴权 | `gfc-client/internal/api/server.go:299-323` | `authMiddleware` 落地：校验 `Authorization: Bearer <device-token>`；token 在激活时由控制面下发；未授权返回 401/403；默认监听改 `127.0.0.1` 或 LAN + token | 未带 token 的写请求全部拒绝 |
| `GFC_ADMIN_TOKEN` 未使用 | 同上 | 复用为设备本地管理 token，或废弃并统一到设备 token | 配置项有明确语义 |
| `setup-hint` 泄露初始口令 | `control-plane/api/app/auth_routes.py:31` | 删除公开接口；改为仅回环可见或首次部署离线输出 | 未认证请求无法获取任何口令提示 |
| 初始口令 `admin123` | `auth_routes.py` / 初始化逻辑 | 首次登录强制改密；弱口令拒绝 | 不改密不可进入管理面 |
| `GFC_TOKEN_SALT` 默认值 | `gfc-client` 配置 | 构建时注入唯一 salt；启动校验非默认值 | 默认值启动失败 |
| 硬编码 root 口令 | `deploy/immortalwrt/package/files/etc/init.d/99-gfc-firstboot:92` | 每台设备随机口令，经控制面/首次配置下发；首登强制改 | 同一镜像多台设备口令不同 |
| OTA sha256 可选 | `gfc-client/internal/upgrade/upgrade.go:263` | sha256 必填；建议加签名校验；校验失败拒绝执行 `install.sh` | 篡改包无法安装 |
| CORS `*` + credentials | 控制面/设备 API | 收敛到白名单 | 跨站请求被拒 |
| 明文 HTTP | 控制面/设备 API | 生产强制 HTTPS 或反代 TLS | 抓包无明文口令 |
| dropbear 212 | `configure-dropbear-ssh.sh` | 保留端口但限制来源/密钥登录；禁用密码登录（可选） | 外网无法口令爆破 |

> 注意：安全债与 AWG 同期上线会扩大变更面。建议 P6 在 P7 灰度前完成，但**设备 API 鉴权与 OTA 校验**应在第一批灰度前完成。

---

## 4. 关键配置骨架

> 本节只给字段与规则要点，不是可直接使用的完整配置。

### 4.1 线路 `transport` 与兼容矩阵

```jsonc
// Line（控制面）
{
  "id": 42,
  "transport": "awg",               // reality | awg | hy2
  "hy2_transport_enabled": false,    // 是否允许手动切到 hy2；默认关闭
  "transport_override": null,        // 手动切换后落库的强制值；非自动字段
  "awg_inner_ip": "10.66.12.7/32",
  "awg_params_version": 3,
  "min_firmware_version": "2.2.0"
}
```

兼容矩阵（控制面下发前校验）：

| 固件版本 | 支持 transport | 允许下发 awg | 允许切 hy2 | 处理 |
|---|---|---|---|---|
| `< 2.2.0` | reality | 否 | 否 | 拒绝创建 awg 线路；已有 awg 线路禁止绑定该设备 |
| `>= 2.2.0` | reality / awg / hy2 | 是 | 需 `hy2_transport_enabled=true` | 正常 |
| 未知/未上报 | reality | 否 | 否 | 默认按 reality 处理，UI 提示升级 |

- 设备每次心跳上报 `firmwareVersion`、`awgCapable`、`configSchemaVersion`。
- 控制面在 `create_line` / 绑定设备 / `upgrade_client_device` / `switch-transport` 四处做闸门。
- 盒子收到不认识的 `transport` 或 `configSchemaVersion` 高于自身：**不应用**，保留上一份配置，上报 `unsupported_transport`。
- `hy2` 默认关闭；即使固件支持，也必须显式开启线路级开关后才可成为切换目标。
- **transport 变更只允许通过 `POST /lines/{id}/switch-transport`**；普通 PATCH 一律拒绝。

### 4.2 AWG 隧道参数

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
- `paramsVersion` + `obfuscation` + `serverPublicKey` 共同参与 `awgChecksum`；两端计算不一致时盒子拒绝应用。
- 参数必须整组下发，不允许“只改 S1”这类部分更新。
- 参数版本升级采用两阶段：节点先支持新旧两版 → 盒子切新版 → 节点下线旧版。

### 4.2.1 密钥与混淆参数生命周期

| 阶段 | 触发 | 动作 | 两端顺序 | 失败/异常处理 |
|---|---|---|---|---|
| 生成 | 新建 awg 线路 / 节点启用 AWG | 控制面生成 X25519 密钥对、可选 PSK、参数组；写 `key_version` / `paramsVersion` / `checksum`；私钥加密存储 | 控制面单侧完成 | 生成失败则线路创建整体回滚，不留半成品 |
| 下发 | `payload_version` 变化 | node payload 只含公钥与 peer；client payload 含私钥（仅首次/轮换） | **先节点、后盒子**；节点 ack 后盒子才应用 | 节点拒绝 → 盒子不下发；盒子失败 → 保留上一份配置并告警 |
| 轮换 | 定期（建议 90 天）/ 疑似泄露 / 参数升级 | 新密钥或新参数进入 `rotating`；双 peer 重叠；新握手成功后移除旧 peer | 节点加新 peer → 盒子切新配置 → 节点删旧 peer | 新 peer 未握手则回滚到旧 peer，旧 peer 不提前删除 |
| 吊销 | 线路删除 / 设备丢失 / 违规 | 节点移除 peer；盒子清除私钥与 awg 配置；释放 `/32`（需盒子已 ack 停用） | 控制面标记 → 节点执行 → 盒子执行 | 盒子失联时保留 `/32` 占用，人工确认后再释放 |
| 重装重签 | 盒子重刷固件 / 重新激活 / 更换硬件 | **强制重新生成密钥对**；旧 peer 立即吊销；重新生成并下发配置（如启用配置签名则同时重签）；`/32` 可复用但密钥不得复用 | 控制面吊销 → 生成新密钥 → 节点加 peer → 盒子应用 | 重装后未握手则线路保持 `awg_pending`，不得回落到“无密钥直连” |
| 参数版本化 | 参数调整 | 整组参数 + `paramsVersion` + `checksum` 随配置下发；两端校验一致才应用 | 节点先支持双版本 → 盒子切新 → 节点收敛 | checksum 不一致：盒子拒绝应用、保留上一份可用配置并告警（**不得自行改 transport**）；节点拒绝该 peer |

规则：
- 私钥不得出现在管理 UI、审计日志、metrics 或错误信息中；仅加密存储与单次下发。
- 所有轮换/吊销/重签操作必须落 `OperationLog`，记录 `line_id`、`/32`、`key_version`、`paramsVersion`，不记录密钥内容。
- 任何“部分更新”（只换公钥不换私钥、只改一个混淆参数）都必须被拒绝。

### 4.3 `/32` 分配与下发流程

1. 管理员创建线路，选择节点与 `transport=awg`。
2. 控制面读取节点 `awg_pool_cidr`（默认 `10.66.0.0/16`，按节点切分子网），校验：
   - 是单主机 `/32`；
   - 不与节点 `serverInnerIp`、网络地址、广播地址冲突；
   - 在 `(node_id, inner_ip)` 上唯一；
   - 不在保留段（建议保留每节点前 16 个地址）。
3. 生成 X25519 密钥对 + PSK；私钥加密存储；写 `AwgPeer`。
4. 触发 `payload_version` 变化。
5. 节点轮询 → 收到 peer 列表 → 渲染 `awg0` peers → ack `awgAppliedVersion`。
6. 盒子轮询 → 收到 awg 块 → 渲染 `awg0.conf` → 起接口 → 探测握手 → ack。
7. 控制面只有在“节点已 ack + 盒子已握手”后，才把线路标记为 `awg_active`。
8. 释放：先切 transport/reality 或删除线路 → 盒子 ack 已停用 → 节点移除 peer → 释放 `/32`。

失败处理：
- 盒子 30 分钟内未握手：线路保持 `awg_pending`，控制面告警，不自动释放 `/32`（防止地址复用导致串线）。
- 节点 peer 渲染失败：整份 payload 拒绝应用，保持上一版。

### 4.4 节点 nft 与策略路由要点

```
# 逻辑要点，非完整规则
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
- 节点侧 `Table=auto`（默认）：`awg-quick` 为每个 peer 的 `allowed_ips=/32` 安装回程路由；node-agent 只做校验，不重复添加。盒子侧必须 `Table=off`，由策略表 2023 接管，避免默认路由污染 WAN。
- 节点自身出站仍走 `fwmark 0x1 → table 1 → wan`，不得被 awg 规则影响。
- 端口共存：`51820/udp`（AWG）、`8443/tcp`（REALITY）、`18443/udp`（Hy2）互不冲突；安装脚本 preflight 检查。

### 4.5 盒子 nft 与策略路由要点

```
# 逻辑要点，非完整规则
# chain prerouting（hook prerouting priority mangle；沿用现有 ct mark 持久化模式）
iifname "br-lan" ct state new meta mark set 0x2024
ip daddr <nodePublicIp> udp dport <awgPort> return
tcp dport 212 return
ip daddr @TO_RFC1918 return
ip daddr @bypass_ip return

# chain output（hook output priority mangle；仅盒子自身 DNS 出站）
oifname "awg0" return
ip daddr <nodePublicIp> udp dport <awgPort> return
ip daddr { 127.0.0.0/8, <LAN_CIDR> } return
udp dport { 53, 853 } meta mark set 0x2024
tcp dport { 53, 853 } meta mark set 0x2024

# chain postrouting（nat）
oifname "awg0" ip saddr <LAN_CIDR> snat ip to <awg_inner_ip>
# chain postrouting（mangle；MSS clamp）
oifname "awg0" tcp flags syn tcp option maxseg size set 1360
```

- `ip rule add pref 100 fwmark 0x2024 lookup 2023`；`ip route replace default dev awg0 table 2023`。
- `awg0.conf` 使用 `Table = off`；只保留策略表 2023 的默认路由，主表不得出现 `default dev awg0`。
- reality 的 `0x2023/2022/gfctun` 规则保持不变，两者可同时存在。
- 盒子自身 DNS（unbound）出站需命中 awg mark；建议在 output 链对 `tcp/udp dport 53,853` 单独打标，避免 DNS 直连 WAN。
- 隧道封装包（到节点公网 IP 的 UDP）必须 `return`，否则会形成路由环路。
- 回程 `iifname awg0` 不需特殊处理，由 conntrack 反 NAT；但需确保不被再次标记。

### 4.6 DNS 路径与 fake-ip 一致性

**本期主路径【决策】：DNS 走隧道，盒子不做 fake-ip 分配；节点侧通过 `sniff` 做域名分流。**

- 盒子：LAN `:53` hijack → unbound；unbound 上游（`223.5.5.5` / `1.1.1.1@853`）走 active transport；awg 模式下命中 `0x2024`。
- 节点：`iifname awg0` 的 `:53` 被 tproxy 捕获，sing-box `hijack-dns` → DNS detour（经 SOCKS 的 DoH）。
- 域名分流在节点侧完成；盒子只按“线路/设备”整体转发。

**若产品强制要求盒子侧按域名预分流（fake-ip）【待定】：**

必须满足以下契约，否则不得启用：
1. fake-ip 池由控制面按线路分配并版本化（如 `198.18.x.y/24`），两端 payload 带 `fakeIpPoolVersion` 与 `fakeIpChecksum`。
2. 盒子负责分配并持久化 `fakeIp ↔ domain` 映射；节点必须获得同一映射才能还原域名。
3. 映射同步方式二选一，【待定】：
   - A. 盒子把映射增量上报控制面，节点随 payload 拉取（一致但有延迟）；
   - B. 确定性映射（如 `hash(domain) % pool`），两端独立计算（快但需处理冲突）。
4. 任一端 checksum 不一致：盒子拒绝应用、保留上一份可用配置并告警；节点拒绝该 peer 的域名规则，仅按 IP 分流。
5. 必须有兜底：fake-ip 未命中时按真实 IP + `sniff` 处理，不能黑洞。

> 结论：首期不引入 fake-ip，避免“映射不同步导致域名分流错乱”。fake-ip 作为独立需求评审后再排期。

### 4.7 MTU 与 MSS clamp

| 项 | 建议值 | 说明 |
|---|---|---|
| `awg0` MTU（两端） | **1408**（可配 1280–1420） | 与 AmneziaWG 常用值一致；跨境链路建议先 1408，再按探测上调 |
| TCP MSS clamp（盒子 → awg0） | `MTU - 40 = 1368`，保守取 **1360** | 仅对 SYN 生效；避免 PMTUD 黑洞 |
| 节点侧 clamp | 可选，同样 1360 | 主要防上游 MTU 更小；默认关闭，按需开启 |
| 探测方法 | `ping -M do -s $((MTU-28)) -c 5 <节点内层IP>` | 逐级下调 1408→1380→1360→1280 |
| 大包验证 | `curl --max-time 10 -o /dev/null https://<大文件>` / `iperf3 -M 1360` | 观察是否卡死或重传 |

- MTU 与 MSS 都必须进入 payload（`awg.mtu`、`routing.mssClamp`），不得只写在脚本默认值里。
- 变更 MTU 视为配置变更，需版本化并触发两端重应用。

### 4.8 可观测性设计（AWG 无连接语义）

**原则：只采集 peer 级与包级事实，不构造“连接状态”。**

| 层级 | 指标 | 来源 | 告警建议 |
|---|---|---|---|
| 隧道 | `peer_count`、`handshake_age_sec`、`rx_bytes`/`tx_bytes` 增量 | `awg show awg0 dump` | 握手龄 > 180s（keepalive 25s）→ degraded；> 600s → critical（状态标签，不代表“连接断开”） |
| 隧道 | 接口 up/down、MTU、listen port | `ip link`、配置文件 | 接口 down → critical |
| 流量 | 每 `/32` 的 nft counter rx/tx | nft `counter` 或 map | 5 分钟无增量且应有流量 → 可疑 |
| 会话 | `nf_conntrack_count` | `/proc/sys/net/netfilter/nf_conntrack_count` | 突增/接近上限 → 告警 |
| 业务 | tproxy TCP/UDP counter、sing-box 进程状态、socks 健康 | nft counter、systemd、现有 socks 健康检查 | 进程退出/健康检查失败 → critical |
| 质量 | 经 awg0 的 ICMP/TCP/DNS 探测 RTT 与失败率 | 盒子/节点探针 | 连续 3 次失败 → **critical 告警（人工决策）** |
| 事件 | 手动切换、参数轮换、peer 增删、配置应用失败 | 两端事件上报 | 全部入 `OperationLog` / `TransportSwitchLog` |

明确禁止：
- `connected`、`session_state`、`online` 等无法从无连接协议推导的字段。
- 用“最后握手时间”冒充“在线状态”；只能表述为“最近握手距今 N 秒”。

### 4.9 节点内核模块升级策略与重启窗口

**首期策略：锁内核（推荐）。**

- `apt-mark hold linux-image-* linux-headers-*`，并关闭 unattended-upgrades 的内核自动升级。
- 内核升级只在维护窗口执行；升级前后都必须 `modinfo amneziawg` + 起停 `awg0` 冒烟。
- 节点上报 `awg_kernel_version` 与 `awg_capable`；模块不可用时**只把该节点 awg 线路标记为 critical 并告警**，由运维人工执行批量手动切换；控制面不得自动改 transport。

**二期策略：DKMS（【待定】是否启用）。**

- 安装 `dkms` + `amneziawg-dkms` + 匹配 headers；内核变更后自动重建。
- 开机后自检：`modinfo`、`ip link add/del awg0`、peer 握手；任一失败则 node-agent 上报 `awg_capable=false`。
- DKMS 重建失败不得影响 reality：`gfc-sing-box` 与现有 nft 表保持运行。

**重启窗口操作顺序：**

1. 运维在后台对相关 awg 线路执行**手动切换**到 reality（写原因与审计），等待盒子 ack（业务先切走）。
2. 执行内核/模块升级（或 DKMS 重建）。
3. 重启节点；等待 `gfc-node-agent`、`gfc-sing-box`、`awg0` 全部就绪。
4. 校验：`awg show`、peer 握手、tproxy counter、reality 入站连通。
5. 运维在后台手动切回 awg（同样写原因与审计）；观察 10 分钟。
6. 失败则保持 reality，节点标记 `awg_capable=false`，进入人工排查；**不得自动切回**。

窗口约束：
- 单次窗口内同区域不超过 N 台节点（N 由运维定，【待定】）。
- 禁止与参数轮换、密钥轮换同窗口执行。
- 云厂商托管内核需先锁定镜像/快照；升级失败可按镜像回滚。

### 4.10 手动切换机制（检测 → 告警 → 后台一键切换）

#### 4.10.1 设计原则

- **检测与执行彻底分离**：两端持续采集、判定、上报；控制面只展示状态与告警，**不因任何健康状态改变 `transport`**。
- **唯一写入口**：`POST /lines/{id}/switch-transport`（见 §3.1.3）。除此之外，任何 API、定时任务、探针、脚本、内核事件都不得写 `transport` / `transport_override`。
- 切换语义是“人工决策的一次配置变更”，不是“系统自动回退”，因此必须有操作人、原因、前后状态与审计。
- 切换目标只能是**已配置且可用**的传输：`reality` 恒可用；`hy2` 需线路 `hy2_transport_enabled=true`。

#### 4.10.2 检测指标与阈值

| 指标 | 采集点 | warn 阈值 | critical 阈值 | 说明 |
|---|---|---|---|---|
| peer 握手龄 `handshake_age_sec` | 盒子 / 节点 `awg show dump` | > 180s 且期间无 rx/tx 增量 | > 600s | AWG 无连接语义，只能看时间戳，不得推断“在线/离线” |
| 主探针连续失败 | 盒子本地 ICMP / TCP / DNS | 连续 3 次（约 30s） | 连续 5 次（约 50s） | 只产生状态与告警 |
| rx/tx 增量停滞 | 两端 peer dump | 5 分钟增量为 0 | 15 分钟增量为 0 | 需与本线路 `/32` 流量对照，避免空闲误判 |
| 丢包率 | 盒子主动探测 | > 5%（5 分钟窗口） | > 10%（5 分钟窗口） | 弱网时优先考虑手动切 Hy2 |
| RTT p95 | 盒子主动探测 | > 200ms | > 400ms，或较 reality 基线增量 > 100ms | 与 §5.2 判据口径一致 |
| DNS 解析失败率 | 盒子 unbound / 探针 | > 10%（5 分钟） | > 30%（5 分钟） | 与 §4.6 DNS 路径校验联动 |
| conntrack 使用率 | 盒子 / 节点 | > 70% | > 90% | 接近上限会表现为随机丢包，需与丢包指标合看 |
| `awg0` 接口状态 | 两端 | link down 或接口不存在 | 持续 down > 60s | 节点侧重启/模块卸载也会命中 |
| peer 数不一致 | 控制面期望值 vs 两端实际 | 少 1 个 | 少 ≥ 2 个，或少的是在用线路 | 反映下发失败或部分应用 |
| 配置版本 / 校验和不一致 | 两端上报 | 不一致 | 持续不一致 > 2 个轮询周期 | 应用失败、拒绝应用也归入此项 |

补充约定：
- 阈值全部做成可配置项并带默认值，不允许散落在代码常量里。
- 判定窗口与采样周期写入契约，两端与文档一致；改变口径属于架构级变更（见 §11）。
- 指标只对 `transport=awg` 有意义；reality / hy2 线路只做可用性与 RTT 采样。

#### 4.10.3 告警呈现方式

| 位置 | 呈现 | 内容 |
|---|---|---|
| 线路列表 | 状态列 chip：`healthy` / `degraded` / `critical` / `unknown` | 悬浮显示触发指标与当前值 |
| 全局顶部 | 存在 `critical` 线路时显示 banner，可跳转告警中心 | 受影响线路数、严重度、最近一次变化时间 |
| 告警中心 | 一条告警一行 | 严重度、线路、节点、指标、当前值、阈值、持续时长、首次/最近时间、建议动作文案、处理状态 |
| 线路详情 | 健康面板 + 切换历史 | 握手龄、tx/rx 增量、探针结果、`/32` 流量、上次切换人与时间 |
| 事件时间线 | `OperationLog` + `TransportSwitchLog` 合并视图 | 告警产生/恢复、切换执行、验证结果 |
| 通知渠道 | 站内默认开启；邮件 / IM webhook【待定】 | 只推 critical 与恢复；warn 仅站内 |

- **“建议动作”只是文案**（如“建议人工切换至 Hysteria2”），系统不得据此执行任何动作。
- 去重与冷却：同线路同指标 10 分钟内只推一次；恢复后推送一条 recover；warn 升级为 critical 立即推送。
- 告警状态与 `transport` 状态在数据模型上完全独立，禁止在告警模块内引用切换逻辑。

#### 4.10.4 后台切换操作流程

| 步骤 | 操作 | 系统行为 | 必填 / 留痕 |
|---|---|---|---|
| 1 | 打开线路详情，查看健康面板与当前 `transport` | 展示实时指标与最近告警 | — |
| 2 | 选择目标 `transport`（`reality` / `hy2`；`hy2` 需已启用） | 不可用目标置灰并说明原因 | 目标值 |
| 3 | 填写原因分类 + 原因文本 | 原因为空直接拒绝提交 | `reason_category`、`reason_text` |
| 4 | 确认影响面 | 弹窗明示“该线路所有 LAN 客户端会短暂中断”，要求勾选确认 | `confirmImpact=true` |
| 5 | 系统预检 | 目标配置存在、payload 兼容、节点 `awg_capable` / 线路可用、`hy2_transport_enabled` | 预检结果写审计 |
| 6 | 记录切换前快照 | 生成 `before_state_json` | 见 §4.10.5 |
| 7 | 提交切换 | 写 `TransportSwitchLog`（`result=pending`），下发新 payload | 操作人、时间、版本 |
| 8 | 两端应用 | 盒子/节点应用后 ack；成功置 `applied`，失败置 `failed` 并保留旧配置 | ack 时间、错误码 |
| 9 | 验证 | 按 §4.10.6 执行，结果写回 `after_state_json` 与 `result=verified` | 验证项逐条留痕 |
| 10 | 验证失败 | **不自动回滚**；由运维再次执行一次切换（同样走本流程并记录原因） | 新一条 `TransportSwitchLog` |

- 操作人：默认 `admin`；是否下放到 `operator`【待定】。非授权角色调用一律 403。
- 预检必须同步返回，不允许“先切后查”。
- 同一线路存在 `pending` 记录时拒绝新的切换请求，避免并发叠加。

#### 4.10.5 前后状态对比（快照字段）

| 字段 | 说明 |
|---|---|
| `line_id` / 线路名 / 节点 | 定位 |
| `transport` / `transport_override` | 切换前后值 |
| `payload_version` / `config_checksum` | 证明实际生效的是哪一版 |
| `inner_ip`（`/32`） | AWG 身份 |
| `handshake_age_sec` / `rx` / `tx` | 切换前隧道状态 |
| `probe_result` / `loss_rate` / `rtt_p95` | 切换前质量 |
| `hy2_transport_enabled` | 目标是否合法 |
| `applied_at` | 生效时间 |
| `client_reachability` | 抽样业务结果（成功/失败与耗时） |

- 快照由控制面生成，不接受前端传入，防止伪造对比结论。
- 展示层必须并排呈现前后两列，并标注差异项。

#### 4.10.6 切换后验证步骤

1. **配置层**：线路 `transport` 与 `transport_override` 一致；`payload_version` 递增；两端上报版本一致。
2. **应用层**：盒子 ack 成功；`awg show`（切走时）或 Hy2 出站状态正常；无 `gfc-sing-box` 非预期重启。
3. **网络层**：盒子本地探针恢复；节点侧对应 peer 或 Hy2 会话有流量；旧路径 counter 停止增长、新路径 counter 开始增长（nft counter 对比）。
4. **业务抽样**：从 LAN 客户端对该线路做 3 次 HTTP 请求与 1 次 `dig`，全部成功后记录耗时。
5. **DNS**：确认解析请求经新路径到达节点（nft counter + 节点抓包）。
6. **观察期**：连续 10 分钟无 critical 告警，方可标记 `verified`。
7. **失败处理**：任一验证项失败即保持 `failed`，人工再次切换；连续失败按 §5.4 固件级路径处理。

#### 4.10.7 防误操作与审计

- `expectedFromTransport` 乐观锁：提交时若当前 transport 已变化则拒绝。
- `confirmImpact` 必须为 true；缺少原因、缺少确认、目标未启用一律拒绝。
- 每次切换写一条 `TransportSwitchLog`，字段见 §3.1.1；同时写 `OperationLog`。
- 审计记录只追加、不可修改/删除；后台仅提供导出。
- 切换历史按线路可查，含操作人、原因、前后状态、结果、验证耗时。

#### 4.10.8 明确禁止的自动行为

以下行为一律视为缺陷，代码评审与测试必须显式覆盖：

- 定时器 / cron / 后台任务根据健康状态写 `transport`。
- 探针连续失败达到阈值后自动切换。
- 告警等级升到 critical 时自动切换。
- 内核模块缺失、节点重启、DKMS 重建失败后自动降级到 reality。
- 参数轮换、密钥轮换失败后自动降级。
- 任何形式的“自动切回 AWG”。
- 盒子/节点本地代码路径修改 `transport`（只接受控制面 payload 的显式指令）。
- 以“重试”为名重复下发不同 transport 的 payload。

---

### 4.11 FEC 核实结论与弱网切换路径

#### 4.11.1 核实范围与方法

核实时间：**2026-11-24**。对象与手段：

| 对象 | 方法 | 结果 |
|---|---|---|
| `amneziawg-go`（官方 Go 实现） | 拉取默认分支源码，全文匹配 `\bFEC\b` 与 `forward error correction` | 0 命中 |
| `amneziawg-linux-kernel-module` | 同上 | 0 命中 |
| `amneziawg-tools`（`awg` / `awg-quick`） | 同上 | 0 命中 |
| 官方文档特性列表 | 逐项核对可配置参数 | 只见 `Jc/Jmin/Jmax`、`S1–S4`、`H1–H4`、junk/自定义签名包、头保护、内容 padding、timing、随机 trailer |
| GitHub `org:amnezia-vpn` issue 搜索 `fec` | issue / PR 检索 | 0 条 |
| 分支与路径扫描 | 已检查默认分支文件树中的 fec 命名路径 | 未发现 |

残余不确定性：未穷举全部历史 tag 与已关闭 PR；结论对**未来版本**不构成保证，需在每次升级 AWG 时复查。

#### 4.11.2 结论

**AmneziaWG（含 amneziawg-go 与内核模块）在协议层不存在任何形式的 FEC 实现，也没有可用的实验性 FEC 分支或可配置参数。**

- AWG 的弱网/抗干扰手段是**混淆与抗识别**（junk 包、头保护、padding、timing），不是**抗丢包恢复**（编码冗余）。
- 因此不能用“调 AWG 参数”解决高丢包；必须在传输层选择上解决。

#### 4.11.3 采用路径：不内嵌 FEC，弱网手动切 Hy2

- AWG 侧**不做任何 FEC 改造**，不等待上游，不维护私有补丁分支。
- 弱网判定（依据 §4.10.2 的丢包/RTT/握手龄指标）由系统**提示**，由人决定是否切换。
- `transport=hy2` 的适用与边界见 §1.4：
  - 适合高丢包、高时延链路（QUIC + 拥塞控制 + 可选 Brutal）。
  - **不能解决 UDP 被完全封锁**；此时手动切 `reality`（TCP 8443）。
- Hy2 默认关闭，由 `hy2_transport_enabled` 控制；未启用时既不渲染也不可切换。
- 切换全程走 §4.10 的同一套流程（原因、影响确认、前后快照、验证、审计），不存在“弱网专用自动通道”。

#### 4.11.4 被否决的备选：外层 FEC（UDPSpeeder / tinyfecVPN 类）

方案形态：在 AWG 之外再套一层用户态 FEC 转发（盒子 LAN → FEC 客户端 → AWG；节点侧 FEC 服务端解包 → 转发）。**本期不采用**，原因：

| 代价 | 说明 |
|---|---|
| 多一次封装 | 外层 FEC 头 + 内层 AWG 头，包体增大 |
| MTU 双重折损 | §4.7 的 MSS clamp 需再下调；实际可用 MTU 与分片行为需逐机型实测 |
| 多一跳用户态 | 收发包路径从内核 fast path 变为 用户态 → 内核 → 用户态，CPU 与 p99 时延上升 |
| 故障域增加 | FEC 进程崩溃/参数不匹配会直接影响业务，且与 AWG 故障难以区分 |
| 配置一致性 | FEC 参数（块大小、冗余度、超时）必须两端严格匹配，扩大配置错误面 |
| 与内核态冲突 | 与内核 AWG 的 GSO/GRO、offload、XFRM 类加速难以协同，收益被抵消 |
| 运维面 | 多一个需灰度、需监控、需升级的组件，弱网收益却不稳定 |

**结论**：作为被否决的备选记录在案。仅当出现“长期高丢包且 Hy2 / REALITY 均不可用”的真实场景时，才单独立项做小范围实测（需给出丢包-吞吐-时延对比数据），不得作为本期基线的隐藏依赖。

---

## 5. 灰度与手动切换方案

### 5.1 批次划分

| 批次 | 范围 | 观察期 | 进入条件 |
|---|---|---|---|
| B0 实验室 | 1 节点 + 2 盒子 + 2 条线路（1 awg / 1 reality 对照） | 3 天 | P3/P4 完成判据通过 |
| B1 内部 | 1 节点 + 3–5 条内部线路 | 7 天 | B0 无 P1/P2 故障；手动切换演练成功 |
| B2 小流量 | 2 个区域、约 10% 线路 | 7 天 | B1 健康判据全部达标 |
| B3 扩量 | 50% 线路 | 7 天 | B2 达标；无安全事件 |
| B4 全量 | 100% 可升级线路 | 持续 | B3 达标；runbook 定稿 |

- 同一节点内允许 awg/reality 混合；灰度以**线路**为单位，不以节点为单位。
- 老固件设备不进入灰度，保持 reality。
- 每批次进入下一批前必须完成**至少一次线路级手动切换演练**（AWG → REALITY，或 AWG → HY2 再切回），全程留痕。

### 5.2 健康判据（每批次必须全部满足）

1. 握手成功率 ≥ 99%（按线路统计，5 分钟粒度）。
2. 业务可用性不低于同节点 reality 基线；连续 5 分钟不可用即计一次故障。
3. 吞吐 ≥ reality 基线的 80%（同区域同运营商，iperf3 3 线程 60s）。
4. 平均 RTT 增量 ≤ 15ms；p95 增量 ≤ 30ms。
5. **告警质量**：critical 告警检出率 100%（演练注入全部被检出）；误报率 ≤ 5%；告警到人工确认（ack）中位时长 ≤ 15 分钟。
6. **人工切换次数** ≤ 2 次/线路/周，且每次都有原因与审计（次数偏高说明链路质量或参数有问题，应排查而不是靠切换掩盖）。
7. 无 P1/P2 安全事件；无未授权设备 API 访问成功。
8. 控制面/节点无因 AWG 导致的 sing-box 非预期重启。

> 说明：不再使用“回退率”作为判据。自动回退已取消，指标改为“告警质量 + 人工介入频次”，避免把系统缺陷转嫁成切换次数。

### 5.3 手动切换触发建议（仅建议，不自动执行）

出现下列任一情况时，运维应评估并**人工**执行切换：

- 盒子连续 3 次健康探测失败（ICMP/TCP/DNS 任一主探针），并已产生 critical 告警。
- `handshake_age_sec > 180` 持续 60s，且期间无 rx/tx 增量；或节点侧该 peer 握手龄 > 600s。
- 业务可用性连续 5 分钟低于阈值。
- 丢包率 5 分钟窗口 > 5%（弱网），且确认非单客户端问题。
- 参数/校验和不一致、配置应用反复失败，且短时间无法修复。
- 安全事件（疑似密钥泄露、异常登录）需要立即隔离该传输。

对应的目标选择：

| 现象 | 建议目标 | 理由 |
|---|---|---|
| 高丢包、高时延，UDP 仍可用 | `hy2` | QUIC 弱网表现更好 |
| UDP 被限速/封锁，TCP 可用 | `reality` | TCP 8443 不受 UDP 影响 |
| 参数/密钥异常、节点侧 AWG 故障 | `reality` | 与 AWG 完全解耦 |
| 安全事件 | `reality` 或直接停用线路 | 先止损再排查 |

系统只负责把上述现象变成告警与建议文案；**不执行**任何切换。

### 5.4 手动切换操作步骤

统一入口：后台「线路详情 → 切换传输」，即 `POST /lines/{id}/switch-transport`，流程见 §4.10.4。

**线路级（首选）**

1. 确认告警与影响面：该线路全部 LAN 客户端会短暂中断（通常为 1–2 个轮询周期）。
2. 选择目标 transport，填写原因分类与文本，勾选影响确认。
3. 提交；等待两端 ack。
4. 按 §4.10.6 验证（配置层 / 应用层 / 网络层 / 业务抽样 / DNS / 观察 10 分钟）。
5. 标记验证结果；失败则人工再切一次，禁止系统自动回滚。
6. 事后：保留 `awg0` 与配置用于诊断，不删除；把该线路加入观察名单。

**节点级（影响该节点所有 awg 线路）**

1. 先确认节点侧故障范围（`awg show`、模块状态、nft counter）。
2. 在后台**逐条**对这些线路执行手动切换到 reality，逐条填写原因与验证结果。
3. 如需临时止血，可先 `systemctl stop awg-quick@awg0`；但必须随后在后台完成线路 transport 变更，避免“实际已切、记录未切”。
4. 保留 nft 表与 reality 入站；确认 `gfc-sing-box` 未重启。
5. 排查完成后，逐条手动切回 awg 并验证；**不得批量自动切回**。

**固件级（最后手段）**

1. 通过 OTA/带外刷回上一版固件（需 A/B 或可恢复引导）。
2. 若设备失联：依赖现场/远程 KVM；因此灰度前必须确认盒子具备可恢复路径。
3. 固件回滚后，控制面把该设备标记为 `awg_unsupported`，其线路保持 reality。

**人工操作时间目标（SLO，非自动执行）**

| 环节 | 目标 |
|---|---|
| 告警产生 → 人工 ack | ≤ 15 分钟（工作时段） |
| 决策 → 提交切换 | ≤ 5 分钟 |
| 提交 → 两端应用完成 | ≤ 2 个轮询周期 |
| 应用 → 验证完成 | ≤ 10 分钟 |
| 节点级批量切换（≤ 20 条线路） | ≤ 30 分钟 |

> 以上是**人的操作目标**，不是系统自动动作。系统不提供“超时自动切换”。

---

## 6. 验收与测试计划

### 6.1 单元测试

| 模块 | 用例 |
|---|---|
| 控制面 `awg_util` | 密钥生成/解析；`/32` 唯一性与边界；参数范围校验；checksum 稳定性 |
| 控制面渲染 | awg 线路 payload 快照；reality payload 与改造前一致；不兼容固件被拒绝 |
| 节点 `awg.py` | 配置渲染黄金文件；peer dump 解析（含从未握手、异常字段）；参数不匹配拒绝 |
| 节点 `nft_render` | awg0 规则黄金文件；端口排除；counter 存在 |
| 节点 `apply` | 顺序、失败回滚、幂等（连续 apply 3 次） |
| 盒子 `render/awg` | 配置渲染；MTU/MSS 注入；非法 transport 拒绝 |
| 盒子 `policyrouting` | mark/table 幂等；reality 与 awg 规则不互相污染；快照/回滚 |
| 盒子 `payload` | transport 解析、版本闸门、`manualSwitchTargets` 解析、`autoSwitch=false` 语义；不识别任何自动切换指令 |
| 健康判定 | 阈值、连续失败计数、去重/冷却；断言判定模块不持有 transport 写权限 |
| 手动切换 API | 原因必填、`confirmImpact`、`expectedFromTransport` 乐观锁、hy2 未启用拒绝、并发 `pending` 拒绝、审计落库 |
| Hy2 渲染 | `transport=hy2` 的盒子出站与节点 payload；与 reality 共用 `gfctun` 路由；未启用时拒绝 |
| 无自动切换守卫 | 注入告警/模块缺失/重启/轮换失败等场景，断言 `transport` 与 `transport_override` 不变 |

### 6.2 集成测试

环境：2 台 Linux VM（或 netns）+ 内核 AWG；控制面 SQLite；节点 agent；模拟盒子（Go 运行时或脚本）。

| 场景 | 步骤 | 通过标准 |
|---|---|---|
| 端到端连通 | 建线路 → 下发 → 盒子起 awg0 → LAN 客户端访问 TCP/UDP/ICMP | 全部通；节点侧源地址为 `/32` |
| 多线路隔离 | 同节点 3 条 awg 线路，各自 `/32` | 流量进入各自 socks；无串线 |
| 与 reality 共存 | 同节点 awg + reality 线路 | reality 不受影响；sing-box 不重启 |
| 配置幂等 | 重复 apply 同一 payload 5 次 | 无重复 rule、无抖动 |
| 参数轮换 | 两阶段轮换 | 业务中断 < 5s；旧 peer 最终移除 |
| 密钥轮换 | 双 peer 重叠 | 切换期间不断流 |
| 手动切换 AWG → REALITY | 后台提交切换（带原因与影响确认） | 两端 ack ≤ 2 轮询周期；业务 10 分钟内恢复；审计含前后状态 |
| 无自动切换（关键门禁） | 阻断 AWG UDP 并保持 30 分钟 | `transport` 始终不变；critical 告警按时产生；`TransportSwitchLog` 无自动记录 |
| 手动切换 AWG → HY2 | 开启 `hy2_transport_enabled` 后提交切换 | 流量走 Hy2；新路径 nft counter 增长；awg/reality 配置保留 |
| Hy2 未启用时拒绝 | 对未启用线路请求切 hy2 | 400/409；transport 不变；审计记录拒绝原因 |
| 切换并发保护 | 同线路并发提交两次切换 | 第二次被拒；仅一条记录生效 |
| 切换失败留痕 | 目标节点不可达 | `result=failed`；旧配置保留；不自动回滚 |
| 控制面重启 | 重启 API | 节点/盒子继续工作；恢复后版本一致 |
| 节点重启 | reboot | awg0 自动起；30s 内握手 |
| 盒子重启 | reboot | 恢复上次成功配置；不进入 direct 泄漏 |

### 6.3 真机测试

| 类别 | 用例 | 通过标准 |
|---|---|---|
| 连通性 | LAN 客户端 TCP/UDP/ICMP/DNS；IPv4 大包 | 全通；无 DNS 泄漏 |
| 地址语义 | 节点 `tcpdump -ni awg0` 看源地址 | 恒为分配 `/32`，不出现 LAN 私网地址 |
| MTU | `ping -M do` 逐级 1408→1280；`curl` 大文件；`iperf3 -M` | 无黑洞；MSS clamp 生效 |
| 切换 | 节点防火墙 drop UDP / tc 丢包 50% | 告警产生；transport 不变；后台手动切 reality 后业务恢复 |
| 弱网分档 | tc 丢包 5% 与 10% 各跑 10 分钟 | 分别触发 warn / critical；建议文案为切 Hy2；均不自动执行 |
| UDP 全封 | drop 全部 UDP | 明确提示 Hy2 不可用；建议 reality；手动切换后恢复 |
| 并发 | 100/500/1000 并发连接；多客户端 | 无崩溃；内存/CPU 在预算内 |
| 吞吐 | iperf3 单/多流，与 reality 对照 | ≥ 80% 基线 |
| 故障注入 | kill awg-quick、删 peer、错参数、拔网线、断电 | 均能告警并恢复；无配置损坏；无自动 transport 变更 |
| 长稳 | 24h 持续流量 + 周期性重连 | 无泄漏、无进程增长、无规则堆积 |
| 时钟 | 节点/盒子时间偏差 ±5min | 握手与指标仍正确（epoch 语义） |
| 安全 | 未授权 API、弱口令、篡改 OTA | 全部被拒 |
| 兼容 | 老固件收到 awg payload | 拒绝应用、保持 reality、上报错误 |

### 6.4 验收门禁

- 单元测试覆盖率：新增模块 ≥ 70%；健康判定与手动切换流程分支全覆盖。
- 集成测试全绿；真机用例 P0/P1 全过，P2 允许有明确记录的已知问题。
- 性能门禁：吞吐 ≥ 80% reality 基线；RTT 增量达标。
- **无自动切换门禁**：阻断类用例中 `transport` 与 `transport_override` 必须零变更，且不存在定时写入。
- 手动切换演练：线路级、节点级各一次；每次均有操作人、原因、前后状态、验证结果与审计记录。
- 安全门禁：§3.6 全部项通过。

---

## 7. 风险登记表

| # | 风险 | 影响 | 概率 | 缓解措施 | 责任人 |
|---|---|---|---|---|---|
| R1 | 云厂商内核无 headers / DKMS 失败，AWG 模块无法加载 | 节点无法提供 awg；该节点只能 reality | 高 | 安装前 preflight；锁定内核版本；预编译模块；失败则**不纳入 awg 灰度并告警**，由人工决定线路去向 | 待定（运维） |
| R2 | ImmortalWrt 无 `kmod-amneziawg` 包或构建失败 | 盒子无法集成，P3 阻塞 | 中高 | 提前做构建验证；引入上游 OpenWrt 包或自建 kmod 包；**不支持该模块的型号排除出本期 awg 范围**（awgm-box 不作降级方案） | 待定（嵌入式） |
| R3 | UDP 被 QoS/封锁，隧道不可用 | 业务中断 | 高 | 告警后由运维**手动切换**到 Hy2 或 REALITY；端口可配；灰度按运营商分批 | 待定（网络） |
| R4 | MTU 黑洞导致大包卡死 | 网页/视频异常，难定位 | 中 | 默认 1408 + MSS clamp；真机 MTU 矩阵；监控重传 | 待定（网络） |
| R5 | `/32` 冲突或误分配 | 串线、流量进错 socks | 中 | DB 唯一约束 + 分配前校验 + 保留段；释放需 ack | 待定（后端） |
| R6 | 参数/密钥两端不一致 | 握手失败，整条线路断 | 中 | checksum + 版本化 + 两阶段轮换；失配拒绝应用 | 待定（后端） |
| R7 | 老固件被下发 awg 配置 | 盒子断网 | 中 | 兼容矩阵闸门；未知版本默认 reality；payload 拒绝即回滚 | 待定（后端） |
| R8 | 告警误报/漏报 | 误切换或漏切，信任度下降 | 中高 | 阈值可配 + 多指标合并判定；演练注入校验检出率；误报率纳入批次判据 | 待定（客户端） |
| R9 | fake-ip 映射不同步 | 域名分流错乱 | 中 | 首期不启用；若启用则 checksum + 拒绝策略 | 待定（产品/后端） |
| R10 | 密钥泄露 | 线路被冒用 | 低中 | 私钥加密存储、最小下发、定期轮换、吊销流程 | 待定（安全） |
| R11 | 安全债在灰度期间被利用 | 设备被控、数据泄露 | 中 | P6 提前；设备 API 鉴权与 OTA 校验在 B1 前完成 | 待定（安全） |
| R12 | 节点内核升级导致 AWG 失效 | 节点重启后断 | 中 | 锁内核或 DKMS 自动重建；维护窗口；升级后 verify | 待定（运维） |
| R13 | 性能不达基线 | 用户体验下降，需人工切回或暂停灰度 | 中 | 灰度性能门禁；对比测试；必要时调 MTU/队列；不达标批次不扩量 | 待定（性能） |
| R14 | 控制面迁移失败 | 平台不可用 | 低 | 迁移前备份；幂等迁移；回滚脚本 | 待定（后端） |
| R15 | 运维不熟悉 AWG 排障 | 故障恢复慢 | 中 | runbook + 培训 + 关键命令卡片 + 切换演练 | 待定（运维） |
| R16 | AWG 无 FEC，弱网无法靠参数改善 | 高丢包线路体验差，切换频繁 | 中高 | 人工切 Hy2；Hy2 不适用时切 REALITY；弱网线路单独选型；不引入外层 FEC（§4.11.4） | 待定（网络） |
| R17 | Hy2 同为 UDP，UDP 全封时目标失效 | 切换后仍不可用 | 中 | 告警与 UI 明确提示；直接建议 REALITY；真机演练覆盖该组合 | 待定（网络） |
| R18 | 手动切换误操作或审计缺失 | 误切、无法追溯 | 中 | 原因必填 + 影响确认 + `expectedFromTransport` 乐观锁 + 审计只追加；关键线路可加双人复核【待定】 | 待定（后端/运维） |

---

## 8. 工作量估算

### 8.1 按工作流

| 工作流 | 内容 | 人日（低–高） | 不确定性 |
|---|---|---|---|
| 控制面 | 模型/迁移/API/渲染/前端最小改动 | 6–9 | 中 |
| 节点 Agent | awg.py、nft/routes/apply/metrics | 5–7 | 中 |
| 节点部署 | 一键脚本、幂等/回滚、内核适配 | 4–6 | **高**（云内核差异） |
| 盒子固件 | Go 渲染/编排/路由/init/构建 | 10–14 | **最高**（kmod + 镜像） |
| 健康检测与手动切换 | 探针、判定、告警、切换 API/审计、控制面展示 | 5–7 | 中 |
| Hy2 接入 | `transport=hy2` 盒子出站、payload、兼容闸门 | 1–2 | 低 |
| DNS/分流 | 路径打通、sniff、验证 | 3–5 | 中（fake-ip 另 +5） |
| 安全债 | 鉴权/口令/OTA/CORS/TLS | 6–9 | 中 |
| 测试 | 单元/集成/真机/长稳 | 4–6 | 中高 |
| 文档/运维 | schema、runbook、培训 | 2–3 | 低 |
| **合计** | | **46–68** | 含 25% 上浮 57–85 |

> 与 §2.1 口径一致：健康检测与手动切换 5–7 人日（对应 P4），Hy2 接入 1–2 人日并入 P1；二者合计对应 §2.1 由 45–66 调整为 46–68。

### 8.2 关键路径与并行建议

- 关键路径：P1 → P3 → P4 → P7。P3 的固件构建是最可能拖期的环节，应最先启动预研。
- 建议排班：
  - 后端 1 人：P1 + P4 控制面部分。
  - 节点/运维 1 人：P2 + P6 部署相关。
  - 嵌入式 1–2 人：P3。
  - 测试 1 人：P0 起介入，负责环境与用例。
  - 安全 0.5 人：P6。
- 若只有 2 名开发：先做 P1 + P2，盒子 P3 与安全 P6 串行，总量上浮约 20%。

### 8.3 最高不确定性说明

1. **盒子 kmod 构建与镜像体积**：取决于 ImmortalWrt 内核版本、包源、是否有 DKMS 等；可能需要替换内核或自维护包。不支持 kmod 的型号只能排除，**无用户态降级路径**。
2. **云节点内核 headers**：部分云镜像无匹配 headers，需换镜像或预编译模块。
3. **fake-ip（若启用）**：映射同步机制没有现成实现，属于新增子系统。
4. **真机吞吐/MTU**：跨境链路差异大，必须以实测为准。
5. **弱网收益不确定**：AWG 无 FEC（§4.11），高丢包链路的改善只能依赖手动切 Hy2；Hy2 在 UDP 被限速时也可能无收益，需真机分档实测，不能仅凭协议特性预估。

---

## 9. 待定清单（实施前必须闭环）

| # | 待定项 | 影响阶段 | 建议决策方式 |
|---|---|---|---|
| T1 | ImmortalWrt 的 `kmod-amneziawg` / `amneziawg-tools` 实际包名与来源 | P3 | 构建验证（形态已定：kmod，见 B5） |
| T2 | 云厂商内核是否可装 headers / DKMS；不支持时的节点准入策略 | P2 | 预检脚本 + 样本节点验证 |
| T3 | AWG UDP 端口最终取值（51820 或其他） | P1/P2 | 与 hy2/reality 端口规划一起定 |
| T4 | 是否启用 fake-ip；若启用采用 A（控制面同步）还是 B（确定性映射） | P5 | 产品 + 真机验证 |
| T5 | 节点是否继续保留 OpenVPN 并存 | P2 | 运维确认 |
| T6 | 参数与私钥的加密方式与密钥来源（KMS/本地密钥） | P1 | 安全评审 |
| T7 | 固件版本号规则与 `min_firmware_version` 具体阈值 | P1/P3 | 发布流程确认 |
| T8 | IPv6 是否需要支持 | 全局 | 产品确认 |
| T9 | 节点内核升级策略：锁内核 vs DKMS | P2/P7 | 运维确认 |
| T10 | 灰度批次规模与观察期是否按本方案执行 | P7 | 运营确认 |
| T11 | Hy2 首期上线范围：全部默认关闭，还是对指定线路预开启 | P1/P7 | 产品 + 运营确认 |
| T12 | 手动切换权限：仅 admin，还是下放到 operator；关键线路是否双人复核 | P1/P4 | 运维 + 安全评审 |
| T13 | 告警通知渠道（邮件 / IM webhook）与值班响应 SLA | P4 | 运维确认 |
| T14 | 外层 FEC（UDPSpeeder 类）是否永久不做 | 全局 | 当前结论为不做（§4.11.4）；如重启须单独立项并附实测数据 |

---

## 10. 与既有评估文档的对应关系

- 架构可行性、awgm-box 能力核实、源 IP 语义、`auth_user` 不可用等结论：见 `2026-11-23/architecture-options/outputs/architecture-options.md` §9、§10。
- 本文只负责把已确认边界落成排期、改动清单、配置骨架、灰度与测试；**不重复论证**。
- 若实施中发现与 §10 的“未验证项”冲突（如 system TUN 接口名、peer 统计字段），以真机结果为准，并回写该文档。
- **FEC 核实**（§4.11）为本方案新增的一手核实结论，前置评估文档未覆盖；结论仅对核实日期的官方实现有效，升级 AWG 时需复查。
- **手动切换**（§4.10）沿用控制面既有 `OperationLog` 审计模型扩展，不引入新的审计体系；`TransportSwitchLog` 是其线路传输维度的专用补充。
- **研发治理约定**（§11）优先于本文的排期细节：两者冲突时，以治理约定的流程与纪律为准。

---

## 11. 研发治理约定

> 本节是**约定**，不是代码改动，也不指定具体文件名。目的是让后续每一条工作线都有可核对的边界与流程，避免“边做边改架构”。

### 11.1 项目规则文件应覆盖的内容清单

建议把下列内容收敛到一个版本化、随代码评审更新的规则文件中（形态与文件名【待定】）：

| 类别 | 必须包含 |
|---|---|
| 架构基线 | 模块边界与职责；三条传输路径的数据流；§1.3 的关键不变量；**transport 单一写入口**原则 |
| 契约 | node / client payload schema；`configSchemaVersion` / `payload_version` 语义；字段必填性；兼容矩阵与灰度闸门 |
| 安全红线 | 私钥/预共享密钥的存储与下发方式；设备 API 鉴权；OTA 校验；审计只追加不可改；日志脱敏 |
| 编码与评审 | 命名与错误码约定；禁止事项（任何自动切换、健康模块写 transport、前端伪造快照）；评审必查项 |
| 测试门禁 | 单元/集成/真机的必过用例；无自动切换门禁；性能与 MTU 基线；覆盖率下限 |
| 运维约定 | 发布窗口；手动切换 SLO；告警响应与升级路径；on-call 职责；演练频次 |
| 文档与记录 | ADR 位置与模板；变更记录写法；runbook 归属；待定项闭环要求 |
| 环境与凭据 | 开发/测试/生产隔离；禁止把生产密钥、真实节点凭据写入仓库或文档 |

规则文件本身也受版本管理：修改需走评审，并在变更记录中说明原因。

### 11.2 架构级变更的申请与确认流程

**什么算架构级变更**（满足任一即是）：

- 改变传输集合（新增第四种 transport、删除某条路径）。
- 修改 §1.3 的任何一条不变量。
- payload schema 的不兼容变更，或 `configSchemaVersion` 升级。
- 更换/新增内核模块、替换盒子侧实现形态（如回到用户态方案）。
- 改变路由接管方式、mark/table 分配、DNS 拦截点。
- 改变审计模型、权限模型、密钥生命周期。
- 引入新的常驻组件或外部依赖（含外层 FEC 类工具）。

**申请与确认流程**：

| 步骤 | 必须给出 | 确认方 |
|---|---|---|
| 1 提出 | **改什么**（文件/接口/字段/配置项，精确到可核对）、**为什么**（要解决的问题与目标，不接受“优化”这类空话） | 提出人 |
| 2 影响面 | 受影响模块、线路规模、固件版本范围、兼容性、数据迁移、运维动作 | 提出人 |
| 3 回滚 | 回滚触发条件、回滚步骤、回滚后状态、不可回滚项要显式声明 | 提出人 |
| 4 验证 | 验收用例、观测指标、灰度范围、判定标准 | 提出人 + 测试 |
| 5 自查 | 是否破坏不变量；是否引入自动动作；是否新增依赖；是否触碰安全红线 | 提出人 |
| 6 评审 | 架构 / 后端 / 嵌入式 / 运维会签，记录反对意见与结论 | 对应负责人 |
| 7 记录 ADR | 背景、决策、备选方案、后果（含被否决原因） | 架构负责人 |
| 8 实施 | 先改契约与测试，再改实现；按 §11.3 的分支纪律执行 | 开发 |
| 9 验收 | 对照第 4 步逐项留痕；不达标不得合并 | 测试 + 负责人 |
| 10 回写 | 更新本文变更记录、规则文件、待定项清单 | 提出人 |

硬性约定：
- **无 ADR 不开工**；口头同意不算确认。
- 架构级变更不得与功能开发混在同一个提交/分支里。
- 被否决的方案要留在 ADR 中（例如 §4.11.4 的外层 FEC），避免反复讨论。
- 紧急故障处理可先止血，但必须在 3 个工作日内补齐 ADR 与回写。

### 11.3 会话与分支纪律

| 约定 | 要求 |
|---|---|
| 一条工作线 | 一个会话、一个分支；不跨工作线混改 |
| 分支命名 | `<type>/<scope>-<short-desc>`，如 `feat/awg-transport`、`fix/health-alert`、`docs/rollout-plan` |
| 改动前 | 先给出**文件清单**：要改哪些文件、每个文件改什么、预计影响；确认后再动手 |
| 改动后 | 给出**diff 摘要**：新增/修改/删除文件、关键函数与行为变化、未覆盖项与已知风险 |
| 需求外问题 | 只记录、不顺手改；另开工作线 |
| 提交粒度 | 一个逻辑变更一个提交；提交信息写“为什么”，不写“改了啥” |
| 评审与合并 | 至少一人 review；契约/安全/路由改动需对应负责人会签；CI 全绿且门禁通过才可合并；禁止直推主干 |
| 交接 | 会话结束给出：当前状态、未完成项、下一步、相关文件清单、未闭环的待定项 |
| 文档工作 | 文档修订同样遵守本纪律：只做约定范围内的增量修订，不夹带代码改动，变更记录写明修订点 |

### 11.4 与本方案的落地关系

- §3 的改动清单可直接作为第一条工作线的“文件清单”基线；每个 P 阶段建议独立分支与独立会话。
- 本方案之后的典型架构级变更（启用 fake-ip、引入外层 FEC、新增 transport、改变 `/32` 分配规则）一律走 §11.2。
- 任何试图在健康检测、告警、定时任务中加入 transport 写入的改动，属于**违反不变量**，按架构级变更处理，默认拒绝。

---

## 附录 A：一页纸执行摘要

1. **两端都用内核 AmneziaWG**（kmod + `awg-quick`，接口 `awg0`），节点复用 `tproxyIface=awg0` 接入现有 sing-box，reality 原样保留；awgm-box 只作对照实验，不进入主线。
2. **线路加 `transport`**（`reality` / `awg` / `hy2`），awg 线路用唯一 `/32` 作为节点侧分流键；控制面做兼容矩阵闸门，hy2 需显式启用。
3. **先控制面、再节点与盒子并行**；固件 kmod 构建是最长杆，第一天就启动预研。
4. **可观测性只做 peer 级 + nft/conntrack**，不造连接状态。
5. **没有自动回退**：系统只检测、判定、告警；切换由人在后台一键执行，必须带原因、影响确认、前后状态快照、验证结果与审计。任何自动切换动作都按缺陷处理。
6. **AWG 无协议层 FEC**：不内嵌、不套外层 FEC；弱网按线路手动切 Hysteria2（默认关闭），UDP 全封时手动切 REALITY。
7. **安全债与 AWG 同期**，设备 API 鉴权与 OTA 校验必须在首批灰度前完成。
8. **首期不做 fake-ip**；如产品强制，需单独评审映射同步方案。
9. **治理先行**：一条工作线一个会话一个分支；改动前给文件清单，改动后给 diff 摘要；架构级变更必须走“改什么/为什么/影响面/回滚/验证”的申请与 ADR 流程。
