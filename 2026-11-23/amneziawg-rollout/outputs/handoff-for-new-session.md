# AmneziaWG 三层隧道迭代 · 新会话交接文档

> 用途：给“新开一个开发会话”直接使用。读完本文即可判断边界、找到材料、知道第一步做什么。
> 生成日期：2026-11-24。**本文件与同目录其它产出均为文档，未修改仓库任何既有文件。**

## 1. 项目一句话定位与本次迭代目标

**GFC** 是一套“控制平台（FastAPI + SQLite）+ 转发节点（Ubuntu + sing-box + nftables TPROXY）+ 客户端网关盒子（ImmortalWrt + Go agent + LuCI + Unbound + sing-box TUN）”的跨境代理产品。

**本次迭代目标**：把“盒子 ↔ 转发节点”之间的出口，从 `gfctun`（sing-box TUN + VLESS/REALITY）扩展为“**AmneziaWG 三层隧道（接口 `awg0`）**”，同时：

- **保留** sing-box 与 REALITY，REALITY 作为唯一的人工回退目标；
- **覆盖** 网关 / 旁路 / 透明三种模式；
- **不新增** mark、不新增路由表，只替换出口接口；
- **不做** 任何自动切换，只做检测告警 + 后台人工一键切换。

## 2. 已确认的决策清单（含用户原话要点，不得曲解）

| # | 决策 | 用户原话要点 | 落地要求 |
|---|---|---|---|
| D1 | 三模式全覆盖 | “AWG 要覆盖旁路模式、透明模式、网关模式三种；这三种模式在原有设计下已经跑通。” | 三种模式**入口接管方式一行不改**，只把出口从 `gfctun` 换成 `awg0` |
| D2 | DNS 跟业务隧道 | “DNS 跟着业务隧道走 awg0（这意味着 `UNBOUND_ARCHITECTURE.md` 的固定路径要改，属于必须经用户确认的差异）。” | 国际 DNS 出口随 active transport；**必须走 D-01 审批**，未确认不实现 |
| D3 | 切换目标只有 REALITY | “手动切换目标暂时只定 REALITY，Hysteria2 保持现状、不进入切换目标。” | `manualSwitchTargets=["reality"]`；删除 `transport=hy2`、`hy2_transport_enabled`、`outboundPolicy`；Hy2 只保留既有 `live_mode` |
| D4 | nft 先差异后修改 | “nft 设计必须严格遵守：任何设计变动都要先列举差异、经用户确认后才能改。” | 复用 `0x2023` / `table 2022` 与 `0x100` / `table 100`；任何 nft 差异先出 `approval-diffs.md` 条目并等“确认修改” |

**一句话记忆**：**出口只换设备，不换 mark；DNS 跟着走；回退只到 REALITY；nft 先问再改。**

## 3. 已有材料的位置与作用

所有材料在 `c:\Users\哈哈\sip-proxy\2026-11-23\amneziawg-rollout\outputs\`。

### 三份核心材料（本次迭代直接使用）

| 文件 | 作用 | 什么时候读 |
|---|---|---|
| [`amneziawg-dev-constraints.mdc`](./amneziawg-dev-constraints.mdc) | **开发约束草案**（拟安装到 `.cursor/rules/`）。范围边界、nft 红线、三模式、DNS、sing-box、`/32`、密钥/MTU、无自动切换、版本、固件、开发纪律 | 每次开工前必读；改任何数据面文件前再读对应章节 |
| [`rollout-plan-v1.2.md`](./rollout-plan-v1.2.md) | **实施方案 v1.2**：数据流、SC-01~SC-11 逐条回应、阶段计划、改动清单、配置骨架、灰度、测试、风险、工作量、待定项 | 排期、评审、写代码前定位改动点 |
| [`approval-diffs.md`](./approval-diffs.md) | **需用户确认的 11 条设计差异**（D-01 ~ D-11），每条含位置、现状、拟改、原因、替代方案、影响面、回滚、风险 | 开工前逐条走确认；任何一条未确认，对应实现不得开始 |

### 两份参考材料

| 文件 | 作用 |
|---|---|
| [`rollout-plan.md`](./rollout-plan.md) | **v1.1 旧版，保留不覆盖**。用于对照“改了什么”；其中 `0x2024` / `table 2023` / `transport=hy2` 的设计**已作废**，不要照抄 |
| [`spec-conflicts.md`](./spec-conflicts.md) | 规范冲突清单 SC-01 ~ SC-16 与 CP-01 ~ CP-08、Q-01 ~ Q-05。用于理解每条约束的来源与原文行号 |

另有一份更早的架构论证：`2026-11-23/architecture-options/outputs/architecture-options.md`（§9/§10 为 awgm-box 与源 IP 语义结论）。

## 4. 当前阻塞：需要用户确认的差异清单

**在 D-01 ~ D-11 全部有结论前，不得修改 nft / unbound / sing-box / 固件相关代码与既有规范。**

| 编号 | 主题 | 风险 | 阻塞什么 |
|---|---|---|---|
| D-01 | unbound 国际 DNS 出口随 transport（awg0） | 高 | P5 全部；DNS 相关 nft output 规则 |
| D-02 | 节点 sing-box 新增 `/32` route rules | 高 | P2 的 `singbox.py`；节点分流 |
| D-03 | 盒子 `table 2022` 默认出口在 `gfctun`/`awg0` 间切换 | 高 | P3 的路由与 `gfc-routing.sh` |
| D-04 | 盒子出口 SNAT 到 `/32` + MSS clamp + 封装排除 | 中高 | P3 的 NAT/MSS 规则 |
| D-05 | 节点 `iifname awg0` 接入 TPROXY | 中高 | P2 的 `nft_render.py` |
| D-06 | 三模式出口映射与文档登记 | 中 | P3 三模式回归；`BYPASS_MODE.md` / `TRANSPARENT_MODE.md` |
| D-07 | 固件包清单（kmod/tools，删除违规 `nftables`） | 中高 | P3 固件构建 |
| D-08 | 版本定级 Dataplane-Arch 与矩阵/CHANGELOG | 中 | 正式发版（不阻塞编码，阻塞发布） |
| D-09 | `transport.json` / `awg0.conf` 落盘路径 | 低 | P3 状态持久化（可先做） |
| D-10 | 控制面 payload 与切换契约（去 hy2、目标仅 reality） | 中 | P1 全部 |
| D-11 | 切回 AWG 的入口与语义 | 中 | P1/P4 的“恢复 AWG”路径 |

**建议确认顺序**：先 D-10 / D-03 / D-05（决定主干能否开工），再 D-01 / D-02 / D-04（数据面细节），最后 D-06 / D-07 / D-08 / D-09 / D-11。

## 5. 开发顺序与第一批可开工任务

### 5.1 总体顺序（先规范、后代码）

```
① 走完 D-01 ~ D-11 确认
② 更新被确认的既有规范（NFT / UNBOUND / SINGBOX / BYPASS / TRANSPARENT / CLIENT_STATE / VERSION）
③ P0 契约冻结（payload schema、字段命名、阈值）
④ P1 控制面（模型/渲染/API/切换入口）
⑤ P2 节点 与 P3 盒子 并行
⑥ P4 健康检测/告警/手动切换
⑦ P5 DNS 跟随隧道
⑧ P7 灰度与验收
```

### 5.2 现在就能开工（不等审批，只读或独立模块）

1. **P0-1 契约草案**：在 `docs/PAYLOAD_SCHEMA.md`（新建）写 node / client payload 字段表与 `configSchemaVersion` 规则；只写草案，不改代码。
2. **P0-2 兼容矩阵草案**：整理固件版本 → 支持 transport 的表，字段与 `VERSION_MATRIX.json` 对齐方式（不修改矩阵）。
3. **P0-3 环境盘点**：确认 1 台可装 headers 的 Ubuntu 节点、三种模式的测试盒子各 1 台；记录内核版本与 `modinfo` 结果。
4. **P0-4 指标契约**：把 `rollout-plan-v1.2.md` §5.9 的指标、阈值、采样周期固化成一份字段表。
5. **P1 的纯新增模块**：`awg_util.py`（密钥生成、`/32` 池分配、checksum）可在本地先写单测，不触碰既有数据面。
6. **只读分析**：对照 `rollout-plan-v1.2.md` §4 的改动清单，逐文件确认函数名与行号是否漂移，产出“实际改动点清单”。

### 5.3 第一批必须等确认后才能动手

- 任何 `nft_render.py`、`gfc-routing.sh`、`apply.go`、`singbox.py`、`unbound` 模板、`gfc-packages.config` 的修改；
- 任何 `docs/*_ARCHITECTURE.md` 的修改；
- 任何 `Line.transport` 相关迁移与 API。

## 6. 必须遵守的规则文件清单

仓库 `.cursor/rules/` 下 11 个规则（按与本次迭代的相关度排序）：

| 规则文件 | 本次相关点 |
|---|---|
| `nft-no-change-without-approval.mdc` | nft 表/链/hook/mark 变更必须先差异 + 确认 |
| `unbound-no-change-without-approval.mdc` | DNS 出口、上游、监听变更必须先差异 + 确认 |
| `singbox-no-change-without-approval.mdc` | route rules、出站、TUN 参数变更必须先差异 + 确认 |
| `dataplane-bottom-layer.mdc` | 底层数据面改动必须差异表 + `verify-dataplane-dns.sh` |
| `bypass-mode.mdc` | 旁路模式共用数据面、入口差异约束 |
| `transparent-mode.mdc` | 透明模式偷流范围、punt 点、`auto_route`/`route.final` 约束 |
| `network-apply-no-change-without-approval.mdc` | WAN apply 与 `--rollback-network` 边界；禁止混用“回滚” |
| `gfc-firmware-build.mdc` | 禁止 `CONFIG_PACKAGE_nftables`；4 处包清单同步；试编不升号 |
| `gfc-version-release.mdc` | 版本定级、矩阵/CHANGELOG、`check_release` |
| `gfc-platform-ota-lifecycle.mdc` | OTA 通道、`PKG_RELEASE`、异步安装与回滚 |
| `wildcard-fqdn.mdc` | 泛域名与 `usr_dom_*` 约束（本次不改动作空间） |

**次序要求**：任何数据面改动，**先改规范（并获确认），再改代码**；禁止用实现倒逼文档。

> 拟新增的 [`amneziawg-dev-constraints.mdc`](./amneziawg-dev-constraints.mdc) 需用户确认后才安装到 `.cursor/rules/`；安装前它只是参考文档，不具规则效力。

## 7. 给新会话的工作方式约定

1. **一条工作线 = 一个会话 = 一个分支**；分支命名 `feat/awg-<scope>`，不跨工作线混改。
2. **改动前先列文件清单**：要改哪些文件、每个文件改什么、影响面、验收命令；确认后再动手。
3. **遇到设计差异先停下**：只要发现“规范没写、规范与方案不一致、需要新增字段/规则/依赖”，立即停下，补一条 `approval-diffs.md` 条目并等确认，**不得自行决定**。
4. **改动后给 diff 摘要**：新增/修改/删除文件、关键函数、行为变化、未覆盖项、已知风险。
5. **里程碑及时上报**：契约冻结、某阶段判据通过、灰度批次完成、遇到阻塞，都要单独上报一条；不要憋到最后。
6. **术语纪律**：只用三种词——**配置回滚**（apply 失败恢复）、**传输切换**（人工换 transport）、**固件回退**（刷回旧固件）；禁止用“回滚”指传输切换，禁止调用 `--rollback-network`。
7. **绝对禁止**：
   - 新增 mark、新增路由表、改表名/链名/hook priority；
   - 任何自动 transport 切换或自动切回；
   - 把 Hy2 加入切换目标或新增 `transport=hy2`；
   - 未确认就改 nft / unbound / sing-box / 固件 / 架构文档；
   - 用代码实现倒逼规范。
8. **上报格式建议**：
   - 进展：`阶段 / 完成项 / 判据结果 / 下一步`
   - 阻塞：`卡在哪条 D-xx / 需要用户决定什么 / 可选方案与推荐`
   - 交付：`文件路径 / 改动摘要 / 验证命令与结果`

## 8. 开场自检清单（新会话第一件事）

- [ ] 已读本文件第 2 节（四项决策）与第 4 节（阻塞项）。
- [ ] 已读 `amneziawg-dev-constraints.mdc` 第 2 节（nft 红线）与第 3 节（三模式）。
- [ ] 已确认本轮要做的工作属于哪条 D-xx；若未确认，先只做第 5.2 节的可开工项。
- [ ] 已列出本轮“文件清单”，并等用户确认。
- [ ] 已确认不会新增 mark / 路由表，不会引入自动切换。
