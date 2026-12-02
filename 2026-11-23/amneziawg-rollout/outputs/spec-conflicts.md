# AmneziaWG 三层隧道方案 v1.1 · 既有规范冲突清单

- 被比对方案：[`rollout-plan.md`](./rollout-plan.md) v1.1（2026-11-24）
- 比对基线：仓库 `.cursor/rules/*.mdc`（11 个）+ `docs/` 下架构、测试、版本与 handoff 文档
- 分析方式：**只读**；未修改任何代码或既有文档
- 行号为当前工作树快照，条款以原文为准
- 分类约定：
  - **真冲突**：规范与方案不能同时成立，必须改一方或走审批
  - **看似冲突但实际兼容**：措辞相近，但作用层/范围不同，已说明理由
  - **待确认**：现有材料不足，不能判定

## 0. 结论摘要

| 级别 | 数量 | 编号 |
|---|---|---|
| 阻断 | 6 | SC-01 ~ SC-06 |
| 高 | 5 | SC-07 ~ SC-11 |
| 中 | 3 | SC-12 ~ SC-14 |
| 低 | 2 | SC-15 ~ SC-16 |
| 合计 | 16 | — |

最关键的三个问题：

1. **方案的 AWG 路径默认建立在“网关模式 LAN forward + SNAT”上，但既有数据面契约要求旁路/透明模式共用同一套 `0x2023 → 2022 → gfctun`，且透明模式只偷国际 TCP。方案通篇未出现 `proxy_mode`/透明/旁路**，因此当前写法只能覆盖 gateway，却在灰度里声称覆盖“100% 可升级线路”。
2. **新增 `0x2024` / `table 2023` / 节点 `iifname awg0` 规则，均属于 NFT 变更控制明确要求“先更新 `NFT_ARCHITECTURE.md` 再写生成器”的变更**；方案 §3.5 的文档清单没有这本规范。
3. **盒子 unbound 上游改走 awg0 直接违反 `UNBOUND_ARCHITECTURE.md` 的固定 DNS 数据面**（国际 DNS IP → `ext_const` → `gfctun`）；这不是实现细节，而是规范写明“生成器与本文不一致就是生成器错”。

---

## 1. 阻断项

### SC-01 AWG 数据流只适用于网关模式，与旁路/透明模式的固定契约冲突

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/BYPASS_MODE.md:17`（旁路与网关共用同一套数据面，只改用户流量入口）；`:40`（旁路必须保持 `fwmark 0x2023 → table 2022 → gfctun`，旧文“旁路关 mangle”视为 bug）；`:41`（表/链/hook/默认 mark 与网关相同，匹配条件按入口变化）<br>`docs/TRANSPARENT_MODE.md:16`（inet 表/链/hook/默认 mark 不变；sing-box 生成器禁止改 `auto_route`/`route.final`）；`:33`（国际 TCP 偷进同一套 inet 分类 / `0x2023 → 2022 → gfctun`）；`:36`（只把“要代理的国际 TCP”和 DNS punt 进现有三层栈）；`:68`（一期只处理国际 TCP；其它 UDP 含 QUIC L2 直通） |
| 方案对应 | §1.1（`LAN forward → mark 0x2024 → SNAT 成 /32 → table 2023 → awg0`）；§3.4.5（只对 LAN forward 打标/SNAT）；§3.4.8；§5.1 与 P7（灰度覆盖“100% 可升级线路”） |
| 冲突性质 | **直接违反 + 方案缺口**（不是措辞问题，是入口模型不成立） |
| 严重程度 | **阻断** |
| 建议处理 | **改方案**：明确 `transport=awg` 仅适用于 `proxy_mode=gateway`；旁路模式客户从 WAN 进入、且要求 `0x2023 → 2022 → gfctun` 不变，应继续用 reality/hy2；透明模式客户 TCP 被 punt 进 `gfctun`，若要让其走 AWG，必须新建“punt 目的地”架构并走审批，不能直接改 table 2022 的下一跳。灰度范围同步改为“gateway 可升级线路”。<br>若产品坚持三模式全覆盖：**先走 §11.2 架构级变更**，另立 ADR，再改本方案。 |

### SC-02 新增 mark / table / 节点 nft 规则未按 NFT 变更控制登记与审批

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/NFT_ARCHITECTURE.md:13-20`（新增/调整 mark、table、chain、hook priority：**用户审批 + 先更新本文件**）；`:230`（`0x2023 → 2022 → gfctun` 必须常开，关闭即 bug）；`:435`（旁路/透明同表同名同 mark）；`:727`（生成代码不得用替代方案简化/替换该架构）；`docs/TRANSPARENT_MODE.md:329`（偷流表名/链名须先差异表、用户确认、**先登记 NFT_ARCHITECTURE 再写代码**） |
| 方案对应 | §1.1；§3.4.5（`MARK_AWG=0x2024`、`TABLE_AWG=2023`、LAN forward 打标、SNAT 到 `/32`、MSS clamp）；§3.2.3（`iifname awg0` 进入 TPROXY）；§4.5 |
| 冲突性质 | **直接违反**（方案直接进入“写生成器”阶段，未见规范更新与审批） |
| 严重程度 | **阻断** |
| 建议处理 | **走审批 + 先改规范**：在 P0 增加“更新 `NFT_ARCHITECTURE.md`：新增传输级 mark/table、节点 `iifname awg0` 规则、SNAT/MSS 约束”作为前置项；审批通过前不得改 `nft_render.py` / `gfc-routing.sh`。同时在规范中写明 `0x2024` 只服务 awg 传输、不与 `0x2023` 混用。 |

### SC-03 节点 sing-box 新增 `source_ip_cidr` 路由规则未走 sing-box 变更控制

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/SINGBOX_ARCHITECTURE.md:17`（kernel-split 新增/删除/重排 route rules：**用户审批 + 更新本文件**）；`:18`（forward node client-ingress route rules 同理）；`:226-236`（mandatory route rules 与顺序）；`:296`（TPROXY route 顺序：bypass `ip_cidr` → direct 优先，再 sniff）；`:353`/`:406`（`auto_detect_interface` 约束） |
| 方案对应 | §3.2.2（`_build_forward_rules`：awg 线路以 `/32` 生成 `source_ip_cidr`）；§1.1（route: `source_ip_cidr == /32` → socks outbound） |
| 冲突性质 | **需要补充审批 + 文档更新**；未审批直接实现即构成直接违反 |
| 严重程度 | **阻断**（按规则原文，路由规则变更必须审批） |
| 建议处理 | **走审批 + 改规范**：更新 `SINGBOX_ARCHITECTURE.md` 的 forward-node route 规则表（新增 `/32` 规则与顺序），并明确与 reality `auth_user` 规则的共存/优先级；审批后只改点名文件。 |

### SC-04 盒子 unbound 上游改走 awg0，违反固定 DNS 数据面

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/UNBOUND_ARCHITECTURE.md:13-21`（改上游协议/默认值：**用户审批 + 更新本文件**；禁止用 MosDNS/dnsmasq/sing-box DoH 替代 LAN DNS）；`:25-42`（固定路径：LAN `:53` → `gfc_dns_hijack` → unbound；**国际 DNS 上游 IP → `ext_const` 分类 → mark → `gfctun` → sing-box**）；`:7`（生成器与本文不一致 = 生成器错） |
| 方案对应 | §3.4.8（`DNS：确保 unbound 的上游/DoH 流量命中 awg mark`）；§4.6（`unbound 上游走 active transport；awg 模式下命中 0x2024`） |
| 冲突性质 | **直接违反**（改变规范写死的 DNS 出站路径） |
| 严重程度 | **阻断** |
| 建议处理 | **二选一**：<br>A. 改方案（推荐）：awg 模式下 DNS 仍走 `gfctun`（reality 出站），仅业务流量走 awg；避免改 DNS 数据面。<br>B. 走审批：更新 `UNBOUND_ARCHITECTURE.md`，把“国际 DNS 固定走 gfctun”改为“随 active transport”，并补 `verify-dataplane-dns.sh` 的真机验收。不得默认按 B 实现。 |

### SC-05 固件选包新增 `CONFIG_PACKAGE_nftables` 属明令禁止，且未同步 4 处包清单

| 项 | 内容 |
|---|---|
| 涉及规范 | `.cursor/rules/gfc-firmware-build.mdc:92`（绝对禁止：`CONFIG_PACKAGE_nftables`、`CONFIG_PACKAGE_kmod-sched-htb`）；`:75-80`（改选包/rebuild 脚本前先差异说明、等“确认修改”；新增 `CONFIG_PACKAGE_*=y` 必须同步 `gfc-package-index.txt`、`ensure-gfc-package-index.sh`、`build_packages compile`、`verify_required_gfc_ipks`）；`:107-116`（r16 包契约；未来隧道包“进镜像、不 enable”） |
| 方案对应 | §3.4.9（`gfc-packages.config` 加入 `kmod-amneziawg`、`amneziawg-tools`、`kmod-wireguard`、**`nftables`**、`ip-full`）；§3.4.9 只写了“包清单校验/镜像体积门禁” |
| 冲突性质 | **直接违反**（`nftables` 一行）；**需要补充审批/同步**（其余包） |
| 严重程度 | **阻断**（删掉违规包后剩余部分降为高） |
| 建议处理 | **改方案**：删除 `CONFIG_PACKAGE_nftables`（数据面已有 `nftables-json`）；`kmod-wireguard` 已在 r16 镜像，无需新增；`kmod-amneziawg`/`amneziawg-tools` 走差异表 + 4 处同步 + “确认修改”。 |

### SC-06 新增 transport 契约未定级、未更新版本矩阵与 CHANGELOG

| 项 | 内容 |
|---|---|
| 涉及规范 | `.cursor/rules/gfc-version-release.mdc:35-45`（正式发版前：定级、更新 `VERSION_MATRIX.json` + `CHANGELOG.md`、对齐组件号、跑 `check_release`；**未更新矩阵就改协议/配置契约 = 违规**）；`:47-49`（nft/unbound/sing-box 变更级别至少 **Major 或 Dataplane-Arch**，通道为固件/人工，**不得假装普通 OTA Patch**）<br>`docs/VERSION_AND_RELEASE.md:118-123`（级别定义）、`:185-201`（发版流程）、`:251`（数据面真相变更按 Major/Dataplane-Arch）<br>`docs/releases/CHANGELOG.md:3-28`（每版必须记录级别、组件钉扎、变更、升级、OTA 基线、验收探针） |
| 方案对应 | §3.1.1（新增 `Line.transport`、`TransportSwitchLog`、payload 契约）；§3.5（文档清单只有 `NODE_AGENT`/`SINGBOX_ARCHITECTURE`/`PAYLOAD_SCHEMA`，无矩阵/CHANGELOG）；§9 T7（固件版本号规则仍为待定） |
| 冲突性质 | **直接违反** |
| 严重程度 | **阻断** |
| 建议处理 | **改方案**：在 P0/P8 明确本次定级为 **Dataplane-Arch**（或至少 Major），把“更新 `VERSION_MATRIX.json` + `CHANGELOG.md` + `check_release`”列为交付物；`min_firmware_version` 与矩阵的组件地板对齐，不另造一套版本号。 |

---

## 2. 高风险项

### SC-07 `transport=hy2` 与既有 `live_mode=live_all_hy2` 语义重叠

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/SESSION_HANDOFF_2026-07_HYSTERIA2_LIVE_MODE.md:74`（`live_all_hy2`：国际全部 Hy2、VLESS 不承载业务）；`:332-334`（线路 `proxy_mode` 下发 Hy2 凭证；客户端 `proxy-hy2`，模式 B catch-all → hy2）；`:377`（禁止项）<br>`docs/SINGBOX_ARCHITECTURE.md:143-144`（`standard` → `proxy-prefer`；`live_all_hy2` → `proxy-hy2` 直连，无 urltest）、`:199`、`:235-236` |
| 方案对应 | §1.4（新增 `transport=hy2`）；§3.1.1（`transport` 纳入线路模型）；§5.3（弱网手动切 Hy2） |
| 冲突性质 | **语义重叠 / 双真相**：同一“全量走 Hy2”的能力现在有两个字段入口 |
| 严重程度 | **高** |
| 建议处理 | **改方案**：明确 `transport` 与 `live_mode` 的关系（互斥、优先级、迁移期兼容），或直接把 Hy2 定义为 `live_mode` 的一个取值，不新增第二套开关；控制面渲染必须只有一个合成点，避免 payload 同时出现两套“强制 Hy2”。 |

### SC-08 把 Hy2 当生产切换目标，与 TEST_PLAN “Hysteria 未验证、不得当作已交付”冲突

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/TEST_PLAN.md:19`（应测能力只有 VLESS Reality；**Hysteria/TUIC 未验证**）；`:201`（WireGuard / Hysteria / TUIC：架构标明待验证，**不得当作已交付**）；`:319`（WireGuard/IPv6 当前不作为已交付能力） |
| 方案对应 | §1.4（Hy2 作为可选 transport）；§5.3（弱网建议切 Hy2）；§6.3（弱网/UDP 全封切换用例） |
| 冲突性质 | **直接违反（验收口径）**：方案把未验收能力作为正式切换目标 |
| 严重程度 | **高** |
| 建议处理 | **改规范 + 补测试**：先按 TEST_PLAN 补 Hy2 的 E2E/长稳/弱网验收，更新第 5 节状态，再把 Hy2 写成“生产可切换目标”；在此之前，方案应把 Hy2 标为“实验/可选，需单独验收”，不作为弱网默认建议。 |

### SC-09 用户策略 `proxy` 动作固定打 `0x2023`，awg 模式未定义合成与优先级

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/USER_POLICY_ROUTING.md:30`（一期动作空间只有 `direct` / `proxy`，proxy **打标进默认 `0x2023 → 2022 → gfctun`**；多线路出站不在本期字段内）；`:201-207`（策略路由骨架保持 `0x2023 → 2022 → gfctun`，用户 proxy 动作复用此 mark）；`docs/wildcard-fqdn` 规则与 `:156`（apply 重建必须恢复未过期 `usr_dom_*`） |
| 方案对应 | §1.1（新增 `0x2024`）；§3.4.5（LAN forward 打 `0x2024`）；未说明 `usr_dom_*` / 用户 Override 的 `proxy` 动作在 awg 模式下改打哪个 mark |
| 冲突性质 | **语义重叠 + 方案缺口**：同一包可能同时被用户策略打 `0x2023`、被传输规则打 `0x2024` |
| 严重程度 | **高** |
| 建议处理 | **改方案**：在“单次合成”原则下定义 transport→mark 的映射（awg 模式下用户 `proxy` 动作输出 `0x2024`，direct 保持 0），并写明 `usr_dom_*`、`bypass_ip`、`ext_const` 的优先顺序；同步更新 `USER_POLICY_ROUTING.md`。 |

### SC-10 OTA / 固件通道与 `PKG_RELEASE`、`min_firmware_version` 未落地

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/SESSION_HANDOFF_2026-07_OTA_LIFECYCLE.md:53-60`（nft/unbound/sing-box 未确认禁止改；OTA 一期单设备、无批量；改 `gfc-client` **必须 bump `PKG_RELEASE`**；安装异步 + 状态轮询；盒验 OTA 需新二进制）；`.cursor/rules/gfc-version-release.mdc:31-33`（`PKG_RELEASE` 仅在正式发版且含固件变更时 +1）、`:49`（数据面不得当普通 OTA Patch） |
| 方案对应 | §2.3 P3/P7（固件重编、灰度）；§3.4.9（rebuild 脚本）；§9 T7（固件版本号规则待定）；未提 `PKG_RELEASE` 与 OTA 通道选择 |
| 冲突性质 | **需要补充审批/流程** |
| 严重程度 | **高** |
| 建议处理 | **改方案**：写明“试编不升号；正式发版才 bump `PKG_RELEASE`”；内核模块+固件走**固件/人工通道**而非 Runtime OTA Patch；`min_firmware_version` 以 `VERSION_MATRIX.json` 为准；OTA 安装仍异步并保留失败回滚。 |

### SC-11 测试门禁遗漏 `verify-dataplane-dns.sh` 与既有 E2E-A/E2E-D、长稳的 AWG 变体

| 项 | 内容 |
|---|---|
| 涉及规范 | `.cursor/rules/dataplane-bottom-layer.mdc:34-38`（改后必须说明是否影响 unbound `:53`、dnsmasq option 6、`gfc-routing` NAT/DNS hijack、sing-box；**设备验收跑 `verify-dataplane-dns.sh` 或等价命令**）；`docs/TEST_PLAN.md:52`（ImmortalWrt 客户端结构验收用 `verify-dataplane-dns.sh`）、`:219`（E2E-A 必测）、`:246`（E2E-D 故障与安全）、`:262`（长稳 4–24h）、`:280-282`（回归清单与发布建议：单元 + E2E-A + E2E-D） |
| 方案对应 | §6（单元/集成/真机/长稳）；§6.4 验收门禁未列 `verify-dataplane-dns.sh`，也未把 E2E-A/E2E-D 明确映射到 awg/hy2 |
| 冲突性质 | **需要补充**（测试遗漏） |
| 严重程度 | **高** |
| 建议处理 | **改方案**：在 P3/P4/P7 判据和 §6.4 增加 `verify-dataplane-dns.sh`；为 E2E-A（网关跨境）、E2E-D（故障与安全）各加 awg/hy2 变体；长稳用例覆盖 awg 重连、模块卸载、断电恢复。 |

---

## 3. 中低风险项

### SC-12 `transport.json` / `awg0.conf` 状态落盘路径未按 CLIENT_STATE 约束

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/CLIENT_STATE.md:23`（OpenWrt 状态必须落 `/etc/gfc-client/lib`，overlay 持久）；`:27`（`/var/lib/gfc-client` 视为 volatile，必须 remap）；`:31-32`（配置/状态目录清单）；`:41`（禁止因状态路径改动而改 `auto_route`/`route.final`/nft 表名链名/unbound listen） |
| 方案对应 | §3.4.4（`trackedFiles` 加入 `awg0.conf`、`transport.json`，未给路径） |
| 冲突性质 | **需要补充/文档同步** |
| 严重程度 | **中** |
| 建议处理 | **改方案**：明确 `transport.json` 落 `$GFC_LIB/state/`（`/etc/gfc-client/lib/state/`），`awg0.conf` 落 `/etc/gfc-client/` 下的配置目录；重启后 `ReapplyLocal` 必须能恢复。 |

### SC-13 “回滚”术语与 network-apply 的 `--rollback-network` 混淆风险

| 项 | 内容 |
|---|---|
| 涉及规范 | `.cursor/rules/network-apply-no-change-without-approval.mdc:37`（**禁止将数据面 rollback 与 `gfc-bootstrap --rollback-network` 混为一谈**）；`:20-29`（WAN apply/快照/回滚改动须差异表 + 确认 + 点名文件） |
| 方案对应 | §3.4.4（`Rollback/rollbackQuiet` 解释为“配置应用失败回滚”）；§5.4（固件级回滚）；§8（“回滚”用于多种语义） |
| 冲突性质 | **术语不一致**（当前文字已部分澄清，但多处仍单用“回滚”） |
| 严重程度 | **中** |
| 建议处理 | **仅需文档同步**：全文统一为“配置回滚 / 传输切换 / 固件回退”三种词，禁止用“回滚”指代传输切换；在 runbook 中显式写“不调用 `--rollback-network`”。 |

### SC-14 `min_firmware_version` 与既有 VERSION_MATRIX 形成双闸门

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/VERSION_AND_RELEASE.md:118-123`（级别与升级通道）、`:251`（数据面变更按 Major/Dataplane-Arch，矩阵为机器权威）；`.cursor/rules/gfc-version-release.mdc:10-12`（`VERSION_MATRIX.json` 为机器权威） |
| 方案对应 | §3.1.1（新增 `min_firmware_version`）；§4.1（兼容矩阵按固件版本允许/拒绝 awg、hy2） |
| 冲突性质 | **语义重叠**（两套版本闸门） |
| 严重程度 | **中** |
| 建议处理 | **改方案**：`min_firmware_version` 只做渲染期快速拒绝，权威判定仍以 `VERSION_MATRIX.json` + 设备上报组件版本为准；在文档中写明两者关系，避免版本地板漂移。 |

### SC-15 把内层 `/32` 称为“线路身份”，与既有标识体系术语重叠

| 项 | 内容 |
|---|---|
| 涉及规范 | 既有线路标识：`Line.tid` / `line_id` / `line_code_b32`；`Line.source_cidrs` 表示客户源网段（见 `docs/USER_POLICY_ROUTING.md:30` 与平台模型） |
| 方案对应 | §0.1 B3、§0.2（“线路身份 = 内层 `/32`”）；§1.3 不变量 1 |
| 冲突性质 | **术语不一致**（`/32` 是隧道内层身份，不是线路主键） |
| 严重程度 | **低** |
| 建议处理 | **仅需文档同步**：改为“AWG 隧道内层标识（`awg_inner_ip`）”，避免与 `tid`/`line_id`/`source_cidrs` 混淆；在字段说明中写清“节点内唯一、可复用地址空间”。 |

### SC-16 新接口名 `awg0` 未在既有接口命名清单中登记

| 项 | 内容 |
|---|---|
| 涉及规范 | `docs/NFT_ARCHITECTURE.md`（策略路由与接口：`gfctun`、`tun0`、`wan_iface` 等；`:690-708` 规则示例）；`docs/SINGBOX_ARCHITECTURE.md`（TUN `gfctun`） |
| 方案对应 | §3.4.5/§3.4.8（`awg0`）；§4.7（MTU/MSS） |
| 冲突性质 | **文档义务缺口**（命名未登记，非行为冲突） |
| 严重程度 | **低** |
| 建议处理 | **仅需文档同步**：在 `NFT_ARCHITECTURE.md` 的接口/策略路由清单中登记 `awg0` 与 `mark 0x2024`/`table 2023` 的归属；在 `NODE_AGENT.md` 登记节点侧 `awg0`。 |

---

## 4. 看似冲突但实际兼容

| 编号 | 疑点 | 为什么不冲突 |
|---|---|---|
| CP-01 | 方案保留 `gfctun`，是否违反“新增传输不得复用旧 TUN”？ | 规范要求 kernel-split 的 TUN 名/`auto_route`/`route.final` 不变（`SINGBOX_ARCHITECTURE.md:100-120`、`:242`）；方案 §1.2/§3.4.8 明确 reality/hy2 继续走 `gfctun`，未改 TUN 参数，属于“保持不变”。 |
| CP-02 | 方案“禁用 urltest”是否改变了既有出站契约？ | 既有契约本来就是 `proxy-prefer` 只含 `proxy`、禁止加 `direct`（`SINGBOX_ARCHITECTURE.md:21`、`:135`、`:216-217`）；`live_all_hy2` 已是“直连 `proxy-hy2`、无 urltest”（`:143-144`、`:199`）。方案要求 reality/hy2 互斥，与既有语义同向。 |
| CP-03 | 节点复用 `tproxyIface=awg0` 是否改了 TPROXY 模型？ | `tproxy_iface` 已是渲染参数（`SINGBOX_ARCHITECTURE.md:289`、`:325`），`tproxy-in` tag、`0x100 → table 100`、端口均未改（`NFT_ARCHITECTURE.md:702-708`）；方案只是新增 `iifname` 匹配条件（该点仍需 SC-02/SC-03 审批，但模型本身兼容）。 |
| CP-04 | 方案按 `/32` 分流是否等于“绕过 `auth_user` 另造一套用户路由”？ | 节点早已有 `client-{lineId}` per-line SOCKS 出站（`SINGBOX_ARCHITECTURE.md:325`、`:406`）；`/32` 只是为无用户名字段的 AWG 提供等价 key，复用同一 outbound，不是第二套路由引擎。 |
| CP-05 | 方案新增 mark，是否触发 `USER_POLICY_ROUTING.md:240` “多 mark 多线路（本期禁止）”？ | 该条约束的是**客户端用户策略动作**（action 指定线路 A/B），方案新增的是**传输级** mark（所有 awg 线路共用 `0x2024`），不是每线路一个 mark；因此不属于该禁止项。但新增 mark 本身仍受 SC-02 的 NFT 审批约束。 |
| CP-06 | 方案未在试编阶段升版本，是否违反版本协议？ | 规范明确“试编/排错不 bump”（`gfc-version-release.mdc:22-33`、`gfc-firmware-build.mdc:73`）；方案在试编阶段不升号是**一致**的。真正的缺口在“正式发布”阶段（SC-06/SC-10）。 |
| CP-07 | 方案提到 fake-ip，是否违反“禁止 fake-ip 替代 unbound”？ | 方案 §4.6 明确“首期不做、作为独立需求评审”，且要求 LAN `:53` 仍由 unbound 承接；只要保持“默认关闭”，与 `UNBOUND_ARCHITECTURE.md:20` 和 OTA handoff `:56` 兼容。若启用则转为真冲突（见 SC-04 的边界）。 |
| CP-08 | 方案把 `kmod-wireguard` 加入包清单，是否违反“未来隧道包不 enable”？ | r16 包契约本就要求 `kmod-wireguard` 等**进镜像但不 enable**（`gfc-firmware-build.mdc:116`）；AWG 若依赖其加密原语，作为依赖存在是兼容的。真正违规的是 `CONFIG_PACKAGE_nftables`（SC-05）。 |

---

## 5. 待确认（不臆断）

| 编号 | 待确认点 | 影响 | 建议确认方 |
|---|---|---|---|
| Q-01 | 现网 `proxy_mode` 分布：是否仍有 bypass/transparent 设备在灰度范围内？ | 决定 SC-01 是“改方案限定 gateway”还是“必须新架构” | 产品/运营 |
| Q-02 | Hy2 是否已在 v2.1.0 产线验收？`SINGBOX_ARCHITECTURE.md` 说 P0 进行中，`TEST_PLAN.md` 说未验证 | 决定 SC-08 是“改规范”还是“仅补测试” | 产品/测试 |
| Q-03 | `gfc-packages.config` 当前是否已含 `nftables` meta 包（而非仅 `nftables-json`） | 决定 SC-05 的 `nftables` 一行是否真的新增违规 | 嵌入式 |
| Q-04 | 节点 `nft` map / `counter` 的版本支持（方案已标待定） | 影响 peer 计数实现，不影响架构判定 | 嵌入式 |
| Q-05 | `ip-full` 是否已在基线镜像；新增是否触发 4 处同步 | 影响 SC-05 的工作量，不改变结论 | 嵌入式 |

---

## 6. 汇总表

### 6.1 数量

| 类别 | 数量 | 编号 |
|---|---|---|
| 阻断 | 6 | SC-01、SC-02、SC-03、SC-04、SC-05、SC-06 |
| 高 | 5 | SC-07、SC-08、SC-09、SC-10、SC-11 |
| 中 | 3 | SC-12、SC-13、SC-14 |
| 低 | 2 | SC-15、SC-16 |
| 真冲突小计 | 16 | — |
| 看似冲突但兼容 | 8 | CP-01 ~ CP-08 |
| 待确认 | 5 | Q-01 ~ Q-05 |

### 6.2 需审批项清单

| 编号 | 审批对象 | 审批前置产出 |
|---|---|---|
| SC-01 | AWG 的 `proxy_mode` 适用范围（gateway-only 或新架构） | 架构决策 + ADR |
| SC-02 | 新增 `0x2024` / `table 2023` / 节点 `iifname awg0` / SNAT / MSS | 先更新 `NFT_ARCHITECTURE.md`，再“确认修改” |
| SC-03 | 节点 forward-node route rules 新增 `/32` | 先更新 `SINGBOX_ARCHITECTURE.md` |
| SC-04 | unbound 上游出站路径（若选 B） | 先更新 `UNBOUND_ARCHITECTURE.md` + `verify-dataplane-dns.sh` |
| SC-05 | 固件选包新增（kmod/tools） | 差异表 + 4 处清单同步 + “确认修改” |
| SC-06 | 变更定级（至少 Major / Dataplane-Arch） | 定级结论 + 矩阵/CHANGELOG 更新 |

### 6.3 需文档同步清单

| 文档 | 需要补的内容 | 关联冲突 |
|---|---|---|
| `docs/NFT_ARCHITECTURE.md` | 新 mark/table、节点 `iifname awg0`、SNAT/MSS、`awg0` 命名 | SC-02、SC-16 |
| `docs/SINGBOX_ARCHITECTURE.md` | forward-node `/32` route 规则与顺序；awg 模式下 sing-box 职责 | SC-03 |
| `docs/UNBOUND_ARCHITECTURE.md` | DNS 出站在 awg 模式下的路径（若选 B）或明确“仍走 gfctun” | SC-04 |
| `docs/USER_POLICY_ROUTING.md` | transport→mark 合成规则、`usr_dom_*` 优先级 | SC-09 |
| `docs/BYPASS_MODE.md` / `docs/TRANSPARENT_MODE.md` | 明确 AWG 不覆盖这两类入口（或新架构说明） | SC-01 |
| `docs/TEST_PLAN.md` | Hy2 验收状态、E2E-A/E2E-D 的 awg/hy2 变体、`verify-dataplane-dns.sh` | SC-08、SC-11 |
| `docs/VERSION_AND_RELEASE.md` + `docs/releases/VERSION_MATRIX.json` | 本次定级与组件地板 | SC-06、SC-14 |
| `docs/releases/CHANGELOG.md` | 新版本条目（级别/组件/升级/OTA 基线/验收探针） | SC-06 |
| `docs/CLIENT_STATE.md` | `transport.json` / `awg0.conf` 落盘路径 | SC-12 |
| `docs/SESSION_HANDOFF_2026-07_OTA_LIFECYCLE.md` 或新 runbook | 固件/人工通道、`PKG_RELEASE` 时机 | SC-10 |
| `docs/NODE_AGENT.md` | 节点 `awg0`、peer 指标、`/32` 分流 | SC-16 |

### 6.4 建议的落地顺序（不改变“只分析”结论）

1. 先解决 **SC-01/SC-04** 两个“路径是否成立”的问题（决定方案边界，成本最低）。
2. 再走 **SC-02/SC-03/SC-05** 的“先改规范、再确认修改”。
3. 同步完成 **SC-06/SC-10** 的发版定级与通道。
4. 最后补 **SC-07~SC-09、SC-11~SC-16** 的文档与测试。

> 说明：本清单只做规范比对，不替代架构评审；标注“待确认”的条款在取得材料前不应被当成已决结论。
