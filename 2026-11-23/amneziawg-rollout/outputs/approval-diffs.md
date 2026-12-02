# AmneziaWG 迭代 · 需用户确认的设计差异清单

- 适用方案：[`rollout-plan-v1.2.md`](./rollout-plan-v1.2.md) v1.2
- 约束：[`amneziawg-dev-constraints.mdc`](./amneziawg-dev-constraints.mdc)
- 用途：逐条列“拟改”的既有文件/设计，供用户点头。**本清单不执行任何修改**；未获「确认修改」前，对应代码与规范一律只读。
- 风险等级：**高**（可能影响现网业务或多模式）、**中高**、**中**、**低**
- 状态图例：⬜ 待确认 / ✅ 已确认 / ⛔ 暂缓

## 总览

| 编号 | 主题 | 主要涉及 | 风险 | 状态 |
|---|---|---|---|---|
| D-01 | unbound 国际 DNS 出口路径随 transport | `docs/UNBOUND_ARCHITECTURE.md` | 高 | ⬜ |
| D-02 | 节点 sing-box 新增 `/32` route rules | `docs/SINGBOX_ARCHITECTURE.md`、`singbox.py` | 高 | ⬜ |
| D-03 | 盒子 `table 2022` 默认出口在 `gfctun`/`awg0` 间切换 | `docs/NFT_ARCHITECTURE.md`、`policyrouting`、`gfc-routing.sh` | 高 | ⬜ |
| D-04 | 盒子出口 SNAT 到 `/32`、MSS clamp、封装排除 | `gfc-routing.sh`、`docs/NFT_ARCHITECTURE.md` | 中高 | ⬜ |
| D-05 | 节点 `iifname awg0` 接入 TPROXY | `node_agent/nft_render.py`、`docs/NFT_ARCHITECTURE.md` | 中高 | ⬜ |
| D-06 | 三种模式出口映射与文档登记 | `docs/BYPASS_MODE.md`、`docs/TRANSPARENT_MODE.md` | 中 | ⬜ |
| D-07 | 固件包清单新增 kmod/tools、删除违规 `nftables` | 4 处包清单、`gfc-packages.config` | 中高 | ⬜ |
| D-08 | 版本定级 Dataplane-Arch 与矩阵/CHANGELOG | `VERSION_MATRIX.json`、`CHANGELOG.md`、`VERSION_AND_RELEASE.md` | 中 | ⬜ |
| D-09 | `transport.json` / `awg0.conf` 落盘路径 | `docs/CLIENT_STATE.md`、`config.go` | 低 | ⬜ |
| D-10 | 控制面 payload 与切换契约（去掉 hy2、目标仅 reality） | `models.py`、`schemas.py`、`admin.py`、`client_config.py` | 中 | ⬜ |
| D-11 | 切回 AWG 的入口与语义 | `admin.py`、`docs/PAYLOAD_SCHEMA.md` | 中 | ⬜ |

---

## D-01 unbound 国际 DNS 出口路径随 transport

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `docs/UNBOUND_ARCHITECTURE.md` §“固定路径”（约 `:25-42`，国际 DNS 上游 IP → `ext_const` → mark → `gfctun` → sing-box）；`:7`（生成器与本文不一致 = 生成器错）；`:13-21`（改上游协议/默认值需审批并先更新本文件） |
| 现状 | 规范写死：LAN `:53` → `gfc_dns_hijack` → unbound；**国际 DNS 上游固定经 `gfctun` → sing-box**；禁止 MosDNS/dnsmasq/sing-box DoH 替代 LAN DNS |
| 拟改成 | 保留“LAN `:53` 仅 unbound”不变；把“国际 DNS 上游固定走 `gfctun`”改为**随 active transport**：`transport=awg` 时 `mark 0x2023` → `table 2022` → `dev awg0`；`transport=reality` 时 → `dev gfctun`。补一条：必须确保 DNS 流量不被 `bypass_ip` / `to_cn` / `ext` / `ext_const` 提前 `return` 到 WAN |
| 为什么要改 | 用户决策 D2：DNS 跟着业务隧道走 awg0。若 DNS 仍走 gfctun，会出现“解析落地与业务落地不一致”，跨境场景可能解析到不同区域结果，且多一条到现实节点的常连 |
| 不改的替代方案 | 保持 DNS 固定走 `gfctun`，只有业务走 awg0。代价：DNS 与业务跨两条路径；AWG 线路切到 reality 时 DNS 无变化，但 awg 模式下的解析出口与业务出口不一致；无法满足 D2 |
| 影响面 | 盒子 unbound 上游渲染 / `gfc-routing.sh` 的 output 链打标与 `return` 顺序；节点 `iifname awg0` 的 `:53` 捕获（复用 D-05）；`verify-dataplane-dns.sh` 三模式验收；DNS 泄漏风险 |
| 回滚方式 | 文档回退为“固定 gfctun”；代码层只回退 DNS 出口打标规则（单条 nft），业务传输不受影响；无需重刷固件 |
| 风险等级 | **高**（DNS 是全局依赖，配错会导致全网解析异常或泄漏） |

---

## D-02 节点 sing-box 新增 `/32` route rules

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `docs/SINGBOX_ARCHITECTURE.md:17-18`（新增/删除/重排 route rules 需审批并更新本文件）、`:226-236`（mandatory route rules 与顺序）、`:296`（TPROXY route 顺序）、`:325`/`:406`（`client-{lineId}` SOCKS 出站）；`gfc-platform/node-agent/node_agent/singbox.py` 的 `_build_forward_rules` |
| 现状 | forward node 按 `auth_user`（VLESS/Hy2）与会话来源分流，per-line SOCKS 出站 `client-{lineId}`；TPROXY 入站 `tproxy-in`；route 顺序为 bypass `ip_cidr` → direct 优先 → sniff |
| 拟改成 | 为 `transport=awg` 线路新增 `source_ip_cidr == <awg_inner_ip>/32` 的 route 规则，指向同一 `client-{lineId}` SOCKS 出站；在文档中写明顺序（位于既有 bypass/direct 之后、sniff 之前或按实测确定）与和 `auth_user` 规则的共存方式 |
| 为什么要改 | AWG 无用户名字段，节点侧唯一稳定标识是内层 `/32`；不加该规则无法把不同线路送到各自 SOCKS 上游 |
| 不改的替代方案 | ① 在节点把 `/32` 映射为固定 `auth_user` 注入 SOCKS——需要改 SOCKS 上游契约与 sing-box 能力，成本更高且更易错；② AWG 线路共用同一 SOCKS——无法多线路隔离，串线 |
| 影响面 | 节点 sing-box 渲染与 route 顺序；reality 线路不受影响（仍走 `auth_user`）；需真机确认 `source_ip_cidr` 与 `auth_user` 同时命中时的优先级 |
| 回滚方式 | 删除 `/32` route 规则并回退 `singbox.py`；awg 线路切回 reality；sing-box 重启一次 |
| 风险等级 | **高**（route 顺序错误会导致全节点分流错乱） |

---

## D-03 盒子 `table 2022` 默认出口在 `gfctun` / `awg0` 间切换

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `docs/NFT_ARCHITECTURE.md:230`（`0x2023 → 2022 → gfctun` 必须常开）、`:435`（旁路/透明同表同名同 mark）、`:690-708`（策略路由示例）；`gfc-client/internal/policyrouting/apply.go`、`types.go`、`snapshot.go`、`validate.go`；`gfc-client/deploy/immortalwrt/gfc-routing.sh` |
| 现状 | `mark 0x2023` → `table 2022` → `default dev gfctun` 固定；`table 2022` 只有这一条默认路由；无 `awg0` |
| 拟改成 | 保持 `mark 0x2023`、`table 2022`、分类规则、`ip rule` 全部不变；**只把 `table 2022` 的 `default` 设备**在 `gfctun`（reality）与 `awg0`（awg）之间 `ip route replace`。在 `NFT_ARCHITECTURE.md` 登记该出口可切换，并声明不新增 mark/table |
| 为什么要改 | 用户红线 D4：不新增 mark/table。复用同一条策略链是满足“三模式全覆盖 + 零新增 mark”的唯一方式 |
| 不改的替代方案 | v1.1 的 `0x2024` / `table 2023` 独立传输表——**已否决**（违反 D4） |
| 影响面 | 单条 default 路由变更；切换瞬间有 1–2 个轮询周期中断；`table 2022` 必须保证只有一条 default；reality 与 awg 不共存于同一时刻的 default，但两个接口都保留 |
| 回滚方式 | `ip route replace default dev gfctun table 2022`；恢复上一份配置快照；切换由控制面 payload 驱动，不涉及固件回退 |
| 风险等级 | **高**（直接影响全部代理流量的出口；但低于新增 mark/table 的系统性风险） |

---

## D-04 盒子出口 SNAT 到 `/32`、MSS clamp、封装排除

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `gfc-client/deploy/immortalwrt/gfc-routing.sh` 的 nft/mangle/postrouting；`docs/NFT_ARCHITECTURE.md`（NAT/策略路由章节）；`docs/BYPASS_MODE.md:40-41`、`docs/TRANSPARENT_MODE.md:33-36`（共用数据面描述） |
| 现状 | reality 由 sing-box VLESS 承担身份，不需要把客户端源地址 NAT 成 `/32`；无 awg MSS clamp；无“封装包不进入隧道”的显式排除 |
| 拟改成 | 新增三条（均不新增 mark/table）：<br>1. `oifname "awg0" meta mark 0x2023 snat ip to <awg_inner_ip>`（只 NAT 已被代理且走 awg0 的流量）；<br>2. `oifname "awg0" tcp flags syn tcp option maxseg size set 1360`；<br>3. `ip daddr <nodePublicIp> udp dport <awgPort> return`（防封装自环）。<br>若真机确认 mark 在 postrouting 不可见，SNAT 匹配退化为 `ip saddr { <LAN_CIDR>, @customer_hosts }` |
| 为什么要改 | 节点按 `/32` 分流，必须保证节点看到的源地址恒为该 `/32`；MSS clamp 防 PMTUD 黑洞；封装排除防路由环路 |
| 不改的替代方案 | 不做 SNAT，节点改用“盒子公网 IP”分流——同节点多盒子/多线路无法区分，且旁路/透明模式源地址更杂，不可行 |
| 影响面 | NAT/conntrack 语义；三种模式共用同一出口 NAT；需真机确认 mark 持久化与 `@customer_hosts` 展开时机 |
| 回滚方式 | 删除上述三条规则；线路切回 reality；不影响既有 `0x2023/2022` |
| 风险等级 | **中高**（NAT 写错会导致串线或源地址漂移；但只作用于 awg0 出方向） |

---

## D-05 节点 `iifname awg0` 接入 TPROXY

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `gfc-platform/node-agent/node_agent/nft_render.py` 的 `render_forward_nft`；`docs/NFT_ARCHITECTURE.md`（节点 `inet gfc` 规则与策略路由）；`docs/SINGBOX_ARCHITECTURE.md:289`（`tproxy-in`） |
| 现状 | 节点 `inet gfc` 对 WAN 进入的流量打 `mark 0x100` 并 TPROXY 到 `:12345`；`fwmark 0x100 → table 100`；节点自身出站 `mark 0x1` |
| 拟改成 | 新增：`iifname "awg0" udp dport <awgListenPort> return`；`iifname "awg0" meta l4proto tcp meta mark set 0x100 tproxy ip to :12345 counter accept`；UDP 同理。**`0x100` / `table 100` / `tproxy-in` 均不变** |
| 为什么要改 | AWG 解密后的流量必须进入既有 TPROXY → sing-box 路径，才能复用按线路 SOCKS 分流 |
| 不改的替代方案 | 用 sing-box 的 WireGuard endpoint 入站——需要把 AWG 变成 sing-box 内部协议，无法使用内核 kmod，已否决 |
| 影响面 | 仅节点 nft；reality 入站与 Hy2 入站不受影响；需确认 `iifname` 匹配在 `prerouting` 的优先级与既有 `wan return` 不冲突 |
| 回滚方式 | 删除 `iifname awg0` 三条规则并回退 `nft_render.py`；awg0 可继续存在但不接客 |
| 风险等级 | **中高**（规则顺序错误可能把 reality 流量误捕获） |

---

## D-06 三种模式出口映射与文档登记

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `docs/BYPASS_MODE.md:17`（共用数据面）、`:40-41`（保持 `0x2023 → 2022 → gfctun`、同表同链同 mark）；`docs/TRANSPARENT_MODE.md:16`（inet 表/链/hook/默认 mark 不变）、`:33`（国际 TCP 偷进同一套）、`:36`（只偷国际 TCP + DNS）、`:68`（UDP/QUIC L2 直通）、`:329`（先登记 NFT_ARCHITECTURE）；`docs/NFT_ARCHITECTURE.md:435` |
| 现状 | 三模式共用同一套 `0x2023 → 2022 → gfctun`；旁路只改入口 `@customer_hosts`；透明只偷国际 TCP + DNS；文档把 `gfctun` 写成固定下一跳 |
| 拟改成 | 在文档中把“固定下一跳 `gfctun`”改为“下一跳由 `table 2022` 的 default 设备决定（`gfctun` / `awg0`）”；明确三种模式的**入口、集合、punt 点、回程 MAC 表全部不变**；透明模式仍只处理国际 TCP + DNS，UDP/QUIC 仍 L2 直通 |
| 为什么要改 | 用户决策 D1：三种模式全部覆盖；且必须让规范与实现一致，避免“生成器与文档不一致” |
| 不改的替代方案 | 限定 AWG 只用于网关模式（SC-01 原建议）——**已否决**（违反 D1） |
| 影响面 | 以文档为主；技术影响集中在透明模式的 SNAT 是否覆盖 punt 后的流量（由 D-04 的 mark 匹配保证）；旁路模式 `output_mangle_route` 清 mark 规则保持 |
| 回滚方式 | 文档回退为固定 `gfctun`；代码回退出口切换；已灰度线路切回 reality |
| 风险等级 | **中**（文档为主；透明模式 SNAT 覆盖是主要技术风险） |

---

## D-07 固件包清单新增 kmod/tools、删除违规 `nftables`

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `gfc-client/deploy/immortalwrt/config/gfc-packages.config`；`gfc-package-index.txt`；`ensure-gfc-package-index.sh`；`build_packages` 的显式 compile；`verify_required_gfc_ipks`；`deploy/immortalwrt/scripts/rebuild-gfc-image.sh`；规则 `.cursor/rules/gfc-firmware-build.mdc:75-80`、`:92`、`:107-116` |
| 现状 | 无 `kmod-amneziawg` / `amneziawg-tools`；`kmod-wireguard` 已在 r16 镜像但不 enable；`CONFIG_PACKAGE_nftables` 与 `CONFIG_PACKAGE_kmod-sched-htb` 为明令禁止 |
| 拟改成 | 新增 `CONFIG_PACKAGE_kmod-amneziawg=y`、`amneziawg-tools`（实际包名以构建验证为准）；不重复新增 `kmod-wireguard`；**不加** `CONFIG_PACKAGE_nftables`；同步 4 处包清单与 `gfc-package-index.txt` |
| 为什么要改 | 盒子需要内核 AWG；v1.1 的 `nftables` 一行违规，v1.2 已删除 |
| 不改的替代方案 | 用用户态 `amneziawg-go`——已否决（无法满足内核转发/MTU/与 nft 协同）；不集成 AWG——无法实现本迭代 |
| 影响面 | 镜像体积与构建时间；型号内核兼容；`kmod-wireguard` 依赖关系；4 处清单必须一致，否则构建门禁失败 |
| 回滚方式 | 从包清单移除新增项，回退镜像；已刷写设备按固件回退流程处理 |
| 风险等级 | **中高**（kmod 可用性与构建失败会阻塞 P3；包清单不同步会导致构建门禁失败） |

---

## D-08 版本定级 Dataplane-Arch 与矩阵 / CHANGELOG

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `docs/releases/VERSION_MATRIX.json`；`docs/releases/CHANGELOG.md`；`docs/VERSION_AND_RELEASE.md:118-123`、`:185-201`、`:251`；`.cursor/rules/gfc-version-release.mdc:35-49`；`scripts/version/check_release.ps1` / `.py` |
| 现状 | 基线 `v2.1.0`；无 `transport` 契约；本次尚未定级、未更新矩阵与 CHANGELOG |
| 拟改成 | 本次定级 **Dataplane-Arch（至少 Major）**；正式发版时新增版本条目（级别、组件钉扎、变更、升级路径、OTA 基线、验收探针）；`min_firmware_version` 对齐矩阵组件地板；跑 `check_release`。试编不 bump、不切 tag |
| 为什么要改 | 新增 `transport` 属数据面契约变更；规则明确“未更新矩阵就改协议/配置契约 = 违规”；且数据面不得伪装成普通 OTA Patch |
| 不改的替代方案 | 当作 Minor / Runtime OTA Patch 发布——**违规**，且旧固件会被下发不兼容 payload |
| 影响面 | 发版流程与兼容查询；OTA 通道选择；旧版本升级路径 |
| 回滚方式 | 未发布则无影响；已发布行不可改写（矩阵历史行钉扎）；发布前可撤销条目 |
| 风险等级 | **中**（流程性风险；但漏做会直接违规） |

---

## D-09 `transport.json` / `awg0.conf` 落盘路径

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `docs/CLIENT_STATE.md:23`（OpenWrt 状态必须落 `/etc/gfc-client/lib`）、`:27`（`/var/lib/gfc-client` 视为 volatile）、`:31-32`（目录清单）、`:41`（禁止因状态路径改动而改 `auto_route`/`route.final`/nft 名/unbound listen）；`gfc-client/internal/config/config.go` |
| 现状 | 规范要求状态落 `/etc/gfc-client/lib`（overlay 持久）；未定义 `transport.json` 与 `awg0.conf` 路径 |
| 拟改成 | `transport.json` → `/etc/gfc-client/lib/state/transport.json`；`awg0.conf` → `/etc/gfc-client/awg0.conf`（目录 0700、文件 0600）；纳入 `trackedFiles` 与重启恢复 |
| 为什么要改 | 保证重启/断电后恢复最近一次成功 transport 与 AWG 配置；避免落 volatile 目录导致“重启后回默认” |
| 不改的替代方案 | 落 `/var/lib/gfc-client` 并做 remap——需要额外迁移逻辑，且与现有约定冲突 |
| 影响面 | 状态恢复、配置快照；不影响 `auto_route` / `route.final` / nft 名 / unbound listen |
| 回滚方式 | 路径回退并迁移文件；无数据面影响 |
| 风险等级 | **低** |

---

## D-10 控制面 payload 与切换契约（去掉 hy2、目标仅 reality）

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `gfc-platform/control-plane/api/app/models.py`（`Line` / `AwgPeer` / `TransportSwitchLog`）、`schemas.py`（`TransportSwitchIn` 等）、`admin.py`（`POST /lines/{id}/switch-transport`）、`client_config.py`（`build_client_payload`）、`permissions.py`；拟新增 `docs/PAYLOAD_SCHEMA.md` |
| 现状 | 无 `transport` 字段；v1.1 设计含 `transport=hy2`、`hy2_transport_enabled`、`outboundPolicy=forceHy2`、`manualSwitchTargets=["reality","hy2"]` |
| 拟改成 | `transport` 取值只有 `reality` / `awg`；`manualSwitchTargets=["reality"]`；`target` 只接受 `reality`；删除 `hy2_transport_enabled` 与 `outboundPolicy`；新增 awg 块与健康字段；切换必须带原因、影响确认、`expectedFromTransport` 乐观锁并写审计 |
| 为什么要改 | 用户决策 D3：Hy2 保持现状、不进入切换目标；同时消除 SC-07/SC-08 的“双真相”和“未验收能力当生产目标” |
| 不改的替代方案 | 保留 hy2 作为目标——与 `TEST_PLAN.md` 的“Hysteria 未验证、不得当作已交付”冲突，且与 `live_mode` 语义重叠 |
| 影响面 | API 兼容（旧前端字段）、前端切换弹窗、审计模型；节点/盒子 payload 渲染 |
| 回滚方式 | 保留旧字段读取兼容；切换接口降级为仅 reality；不回滚已产生的审计记录 |
| 风险等级 | **中** |

---

## D-11 切回 AWG 的入口与语义

| 项 | 内容 |
|---|---|
| 涉及文件与位置 | `gfc-platform/control-plane/api/app/admin.py`（`switch-transport` 的目标校验）、`schemas.py`（`TransportSwitchIn.target`）、拟新增 `docs/PAYLOAD_SCHEMA.md`；`rollout-plan-v1.2.md` §5.1 / §10 T12 |
| 现状 | v1.2 把 `target` 限定为 `reality`，因此“从 REALITY 切回 AWG”没有正式入口；若直接 PATCH `transport` 又与“禁止直接改 transport”冲突 |
| 拟改成（方案 A，建议） | 本期把“切回 AWG”定义为**独立配置变更**：`POST /lines/{id}/transport/reapply-awg`（或等价），要求线路已有可用 `AwgPeer` 与盒子 `awg_capable=true`，同样写 `TransportSwitchLog`（`from=reality` / `to=awg`）与原因、影响确认、前后快照、验证；**不把它列进 `manualSwitchTargets`**，UI 上表述为“恢复 AWG 配置”而非“切换传输” |
| 拟改成（方案 B，备选） | 把 `target` 扩展为 `reality` / `awg`，但仍不包含 hy2；这样“切换”与“恢复”同一入口。代价：与“本期只定 REALITY”的表述需要额外解释 |
| 为什么要改 | 没有任何恢复入口会导致“切走后只能人工重建线路”，运维成本高且易出错 |
| 不改的替代方案 | 仅靠删除并重建 awg 线路恢复——会释放 `/32`、重生成密钥，中断时间长且审计不连续 |
| 影响面 | 控制面 API 与 UI；审计模型；payload 重下发；不影响 nft/unbound/sing-box 设计 |
| 回滚方式 | 关闭该入口，回到“仅删除重建”；已产生的审计保留 |
| 风险等级 | **中**（不改也能运行，但运维路径不完整） |

---

## 审批记录（由用户填写）

| 编号 | 结论（确认 / 否决 / 暂缓） | 备注 | 日期 |
|---|---|---|---|
| D-01 |  |  |  |
| D-02 |  |  |  |
| D-03 |  |  |  |
| D-04 |  |  |  |
| D-05 |  |  |  |
| D-06 |  |  |  |
| D-07 |  |  |  |
| D-08 |  |  |  |
| D-09 |  |  |  |
| D-10 |  |  |  |
| D-11 |  |  |  |

> 固定口令：先读本清单与 `rollout-plan-v1.2.md`；只改我点名的文件；先差异清单，我确认后再写代码。任何新增 mark / 新增路由表的方案一律不接受。
