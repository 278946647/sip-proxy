# ADR-0002：分流统一到 nft 策略路由平面 + 对象模型统一 + UI 重构

- 状态：**Accepted（2026-12-07 用户已批准，P1 已开工）**
- 日期：2026-12-07
- 分支：`feature/box-admin-phase3`（tip `ce6da8a`）
- 关联：ADR-0001（盒子本地控制台与配置归属）

> 本文件为架构决策与方案产出。审批通过后按阶段实施；每阶段交付文件清单 + diff 摘要。

### 已锁定的开放问题（§8，用户 2026-12-07 确认）
1. **D2（sing-box 分流下线）**：先完成 P1–P5 验证 nft 全覆盖后，再单独立项做 P6。✅
2. **D4 对象迁移**：启动时自动把 `objects.json` 映射为 policyrouting 组，旧数据不删。✅
3. **geoip 数据源**：MetaCubeX `geoip` 文本仓（cidr 格式），免解析二进制。✅
4. **反向模式**：P5 单独交付，P1 范围聚焦现有 split/global + 手工策略路由 UI。✅

---

## 0. 用户已确认的决策（输入）

1. DNS→nftset 采用 **A1 方案**（dnsmasq `--nftset` 实时填充），但 **unbound 的国际/国内域名解析分流不可被影响**（默认走国际上游，CN 域名列表优先走国内上游，避免国内应用错误解析到国际服务器）。
2. **域名/geosite/geoip 一律在 nft 层面生效**；sing-box 的引入只为 VLESS+REALITY 隧道，**分流从来不在 sing-box 内解决**（此条为架构原则，须牢记）。
3. UI 要重构；当前 UI **未实现策略路由的配置**。目标流程：前端「创建数据源/IP 对象 → 策略路由里写路由」；后端「创建一组 IP 或域名 → 域名自动解析形成临时 IP set → nft 内打标记 → 写 ip rule → 写 ip route table」。需支持反向模式：默认走国内，仅指定应用/geoip 走国际。
4. Phase4 范围 = UI 清单剩余项（**C8–C12、D13–D16、E19、F21/F22**），与本次重构**并行**，不得遗漏。

---

## 1. 现状调研结论（已核实，附证据）

### 1.1 策略路由后端**已完整存在并已提交**（非从零开发）

`gfc-client/internal/policyrouting/`（17 文件，含 `apply_test.go`/`validate_test.go`/`domain_resolve_test.go`）已实现用户描述的整条链路：

| 能力 | 实现位置 | 状态 |
|---|---|---|
| Group：`src_cidr` / `dst_cidr` / `domain` 三类，含 Members | [types.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/types.go) | ✅ |
| Policy：按 rank 排序、匹配 src/dst/domain 组、action `direct`/`proxy`、可 `OverridesSystem`、含危险确认 | [types.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/types.go)、[validate.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/validate.go) | ✅ |
| 域名经 unbound:53 解析（继承国际/国内分流）→ 写入 nft `usr_dom_*` 集合（`flags timeout; timeout 1h`） | [domain_resolve.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/domain_resolve.go) `resolveViaUnbound`/`buildDomainMap` | ✅（但见 1.3 缺陷） |
| 通配域名经 UDP/53 嗅探实时写入（带 TTL 过期） | [dns_snoop.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/dns_snoop.go)、`recordSnoopHit` | ✅ |
| overlay 链匹配 `@usr_*` → 打 mark `0x2023`（proxy）或 accept（direct） | [apply.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/apply.go) `buildOverlayChainNFT`/`matchExpr`/`actionExpr` | ✅ |
| 复用现有 `ip rule pref 100 fwmark 0x2023 → table 2022 → 隧道`，不新增路由表 | apply.go `actionExpr`（proxy = `ct mark set 0x2023 meta mark set ct mark accept`） | ✅ |
| 系统规则视图（TO_CN/bypass_ip/ext_const/ext + 默认 catch-all）+ Probe 试算 | [service.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/service.go) `SystemRules`/`Probe`、[probe.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/probe.go) | ✅ |

**API 已全部接线**（[server.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/server.go) L243–253）：
```
GET/PUT/POST /api/v1/policy-routing/groups
GET/PUT/POST /api/v1/policy-routing/policies
POST        /api/v1/policy-routing/apply
POST        /api/v1/policy-routing/probe
GET         /api/v1/policy-routing/system-rules
GET         /api/v1/policy-routing/effective
GET         /api/v1/policy-routing/domain-map
```
启动时已拉起 DNS 嗅探（server.go L89 `policyrouting.StartDNSSnoop`）。

**数据面钩子已存在**（[gfc-routing.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh)）：`prerouting_user_overlay`（L1978）、`output_user_overlay`（L1981），分别在 prerouting（L1999）与 output（L2025）被 jump，`load_user_overlay()`（L2216）在启动时调用（L2301）。apply.go 强依赖这两条链存在。

### 1.2 缺失项（本次要补）

1. **无策略路由 UI**。`router/routes/async.ts` L121 的 `routing` 菜单指向 [policy/routing/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/routing/index.vue)，那只是「代理模式 split/global 切换」，**没有 groups/policies/apply/probe 的管理界面**。后端能力空转。
2. **A1（dnsmasq --nftset 实时填充）未实现**。当前域名集合的填充靠两条腿：① apply 时 Go 一次性调 unbound 解析精确域名；② DNS 嗅探覆盖通配域名。见 1.3 缺陷。
3. **对象模型两套并存、未统一**：
   - `internal/objects`（Address/AddressGroup/AppEntry）→ 当前喂给 sing-box route 规则。
   - `internal/policyrouting` Group → 喂给 nft。
   两者无关联，UI 上是两个孤立入口（`/policy/objects` 与未来的 `/policy/policy-routing`）。
4. **`rule-sets` 页面是孤岛**（[policy/rule-sets/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/rule-sets/index.vue)）：只看 `.srs` 下载状态，与对象/策略无任何引用关系。
5. **geoip 物化为 nft 集合未实现**：`policyrouting` 目前只有 `src_cidr/dst_cidr/domain`，**没有 geoip 种类**；geoip 数据当前只有 sing-box 的二进制 `.srs`（[rules.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/rules/rules.go)），没有可写入 nft 的文本 CIDR 源（CN 除外——`china_ip_list.txt` → `TO_CN` 已有）。
6. **sing-box 仍在做分流（与决策 2 冲突）**——见 1.4。

### 1.3 当前域名填充机制的缺陷（为什么需要 A1）

- **精确域名**：只在 `apply` 那一刻解析一次，写入 `usr_dom_*` 并带 `timeout 1h`。**1 小时后过期且不会自动刷新**（没有后台周期任务），除非用户再次点 apply。→ 精确域名会在 1h 后失效。
- **通配域名**：靠 DNS 嗅探（监听 UDP/53 真实查询）实时写入，带 TTL（60s–1h）。这条是活的，但仅覆盖客户端实际查询过的通配。
- A1（dnsmasq `--nftset`）可在**每次解析命中时**把 A 记录按 DNS TTL 写入集合，精确域名与通配后缀都能实时、连续、TTL 感知地维护，比「一次性解析 + 嗅探补漏」更可靠。

### 1.4 必须点明的架构冲突：sing-box 当前在做分流

[singbox.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/render/singbox/singbox.go) 当前会向 sing-box `route.rules` 写入分流规则：

- `appendSplitRules`（L727–737）：`geoip-cn→direct`、`geosite-cn→direct`、`geosite-geolocation-!cn→proxy`（或无 meta 时 `.cn/.中国→direct`）。
- `buildObjectRules`（L880–909）：把 `internal/objects` 的用户对象（domain_suffix/ip_cidr/geoip）插到 route 规则**最前**。

这与决策 2「sing-box 只做 VLESS+REALITY 隧道、分流全在 nft」**直接矛盾**。这是本次要处理的核心之一，但属于**行为变更**，需谨慎（见 3. 风险与 §6 分阶段）。

### 1.5 不可破坏的基线：unbound 分流

[unbound.conf.template](file:///c:/Users/哈哈/sip-proxy/gfc-client/share/unbound/unbound.conf.template)：监听 `0.0.0.0:53`（L12–13）；CN 域名 → `cn.unbound.conf` + `gfc-domestic-forward.conf`（国内上游 223.5.5.5/119.29.29.29）；其余 → Cloudflare DoT `1.1.1.1@853`（L61–66）。`policyrouting` 的 `resolveViaUnbound` 拨号 `127.0.0.1:53`（domain_resolve.go L260），天然继承此分流。**A1 改造不得改变这一上游选择结果。**

当前 dnsmasq 仅做 DHCP（[configure-dnsmasq-dhcp.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/configure-dnsmasq-dhcp.sh) 设 `port=0`），DNS 由 unbound 独占。

---

## 2. 决策（Decision）

### D1：分流单一事实源 = nft 策略路由平面
所有"流量走代理还是直连"的决策在 `policyrouting`（nft mark → ip rule → table 2022 → 隧道）完成。支持两种默认方向：
- **当前默认**：非 CN 走代理（catch-all → mark），用户 policy 可覆盖（`OverridesSystem`）。
- **反向模式**：默认直连，仅命中指定应用/geoip 的走代理——通过把 catch-all 改为 direct、用户 policy 置 proxy 实现（数据面已支持 action direct/proxy，只需 UI 暴露默认方向 + 默认规则可配）。

### D2：sing-box 仅做隧道，移除其分流规则（分阶段、带 feature flag）
- 目标态：sing-box 配置只保留 VLESS+REALITY outbound（及 hysteria2 可选）+ direct 兜底，**不写任何 route 分流规则**（geoip/geosite/对象规则全部移除）。
- 迁移：先加 `GFC_SINGBOX_SPLIT_ROUTES=0` 开关默认关闭新行为、保留旧行为；nft 平面验证覆盖完整后，翻转默认并最终删除 `appendSplitRules`/`buildObjectRules` 的分流注入。
- ⚠️ **此项需用户在审批时额外确认**：是否现在就启动 sing-box 分流规则下线，还是先完成 nft 平面 UI + A1 后再做。

### D3：DNS→nft 实时填充采用 A1（dnsmasq `--nftset`），保留 unbound 分流
- 新拓扑：`客户端 → dnsmasq(:53，缓存 + nftset 写入) → unbound(:127.0.0.1:5353，负责国际/国内上游选择) → 互联网`。
- unbound 仅改监听端口 `53 → 5353`（`interface: 127.0.0.1`），其 forward-zone / CN 分流逻辑**原样不动**。
- dnsmasq 由 `port=0` 改为 `port=53`，`server=127.0.0.1:5353`，并加载由 Go 渲染的 `nftset` 配置（每个 domain 组 → 一条 `--nftset=/模式/#/inet gfc usr_dom_<id>`）。
- DNS 劫持 nft（`redirect to :53`）不变，只是 :53 现在由 dnsmasq 应答 → 再转发 unbound。分流结果与现状一致（unbound 仍选上游）。
- Go 的 apply 时一次性解析保留作为**初始种子/兜底**；DNS 嗅探保留至 A1 验证稳定后评估下线。
- 集合生命周期：`usr_dom_*` 维持 `flags timeout`，TTL 由 dnsmasq 按解析 TTL 写入（替代当前固定 1h）。

### D4：对象模型统一为一个对象库，nft 为主要消费方
- 以 `policyrouting` 的 Group/Policy 作为 nft 平面的生效对象；`internal/objects`（Address/AddressGroup/AppEntry/GeoIP）作为**统一对象库的 UI 与存储模型**，渲染时映射到 policyrouting Group（domain 组 / cidr 组 / geoip 物化组）。
- 关系链（UI 可追溯）：`数据源(.srs/CIDR 列表) → 对象(地址/组/应用/geoip) → 策略(策略路由/防火墙) → 数据面(nft set/rule)`，每层都显示反向引用。
- sing-box 下线分流后，`internal/objects` 不再喂 sing-box，只喂 nft（对象库职责收敛）。

### D5：UI 重构 + 新增策略路由配置页（详见 §5）

### D6：Phase4 UI 剩余项（C8–C12、D13–D16、E19、F21/F22）与本次并行，纳入同一排期（§7）。

---

## 3. 影响面与风险

| 变更 | 影响面 | 风险 | 缓解 |
|---|---|---|---|
| D3 端口搬迁（unbound 53→5353，dnsmasq→53） | DNS 全链路 | 配置错误导致 DNS 中断、业务断网 | 灰度：先在测试盒子验证；unbound 与 dnsmasq 重启不触发 `network restart`（仅 reload 对应服务 + `gfc-routing` 重拉 overlay），不碰策略路由；保留回退脚本 |
| D2 移除 sing-box 分流规则 | 流量行为 | nft 平面未覆盖时出现分流缺失 | feature flag 双轨；先验证 nft 覆盖度（Probe + 真实流量抓包对比）再下线 |
| D5/D4 UI 与模型改动 | 控制台 | 数据迁移（两套对象 → 一套） | 提供迁移映射，旧 `objects.json` 可导入为 policyrouting 组；不删旧数据 |
| geoip 物化 | nft 集合体积 | 非 CN 国家 CIDR 量大、加载慢 | 增量加载、按国家懒加载；集合限 interval 合并 |
| 不可违反的不变量 | — | `network restart` 后必须立即 `gfc-routing restart`（会清 ip rule/nft mark/隧道路由） | 所有 DNS/策略变更走服务 reload，禁止裸 `network restart`；CI/代码审查卡点 |

---

## 4. 回滚方案

- **D3 回滚**：恢复 unbound `port=53`、dnsmasq `port=0`，删除 dnsmasq nftset 配置，`/etc/init.d/gfc-unbound restart` + `/etc/init.d/dnsmasq restart`。不触发 `network restart`。
- **D2 回滚**：`GFC_SINGBOX_SPLIT_ROUTES=1` 恢复 sing-box 分流规则，重启 gfc-sing-box。
- **overlay 回滚**：apply.go 已实现失败自动回滚到上一版 `user-overlay.nft.bak`（apply.go L113–135）；手动 `nft -f user-overlay.nft.bak`。
- 全量回退：`/gfc-client/app` 由 `install.sh` 替换不碰 `data/`，旧包重装即可；`data/` 下策略文件保留。

---

## 5. UI 重构方案（D5）

### 5.1 菜单结构（目标态）

```
策略与对象
├─ 地址对象        (objects，含 subnet/range/fqdn/geoip)
├─ 地址组          (group)
├─ 应用库          (app：domains + subnets)
└─ 数据源          (原 rule-sets 降级：.srs / CIDR 列表的可用性与更新)
策略
├─ 策略路由        (新增：groups/policies/apply/probe/system-rules/domain-map)
├─ 防火墙策略      (firewall-policies，P3)
└─ 代理模式        (routing：split/global + 默认方向)
```
- `rule-sets` 不再是顶级菜单，并入「策略与对象 → 数据源」。
- 原 `policy/firewall`（nftables 原始查看）保留为只读诊断。

### 5.2 策略路由页（新增，消费现有 API）

- **组管理 Tab**：新建/编辑/删除 domain 组 / cidr 组（批量粘贴、去重、非法行高亮——复用 Phase4 C11）。
- **策略 Tab**：列表（rank 排序、启用开关、命中状态/被覆盖提示），新建策略选「源组/目的组/域名组 + 动作 direct/proxy + 是否覆盖系统默认」，危险操作弹确认（DangerAck）。
- **应用**：一键 apply → 显示 `dataplane_applied` 与 `dataplane_note`（含域名未解析告警）。
- **试算 Probe**：输入 src/dst/domain → 返回命中链（safety → user override → system default）与最终动作，辅助排错。
- **系统规则视图**：只读展示 TO_CN/bypass_ip/ext 集合计数、默认规则、`ip rule`/`table 2022` 快照、overlay 应用状态。
- **域名解析视图**：domain-map 展示每组解析到的 IP、来源（unbound/snoop）、过期时间。

### 5.3 关联性（反向引用）
- 对象详情 → 「被 N 条策略路由引用」「被 M 条防火墙策略引用」。
- 数据源详情 → 「被 N 个 geoip/对象引用」。
- 策略编辑 → 对象选择器显示对象类型 + 生效层（nft）。

---

## 6. 实施阶段（按依赖排序，D2 待确认后插入）

| 阶段 | 内容 | 风险 | 前置 |
|---|---|---|---|
| **P0** | 本文档审批 | — | — |
| **P1** | 策略路由 UI（消费现有 API，不动数据面） | 低 | P0 |
| **P2** | A1：unbound 端口搬迁 + dnsmasq `--nftset` 渲染与下发 | 中（DNS） | P0 |
| **P3** | 对象模型统一 + UI 菜单重构 + 数据源页 + 反向引用 | 中 | P1 |
| **P4** | geoip 物化：CIDR 数据源获取 → policyrouting 新增 geoip 组 → 写入 nft 集合 | 中 | P3 |
| **P5** | 反向模式（默认直连）UI + 默认规则可配 | 低 | P1 |
| **P6（待确认）** | sing-box 分流规则下线（feature flag 双轨 → 翻转 → 删除） | 高（行为） | P2+P4 验证 nft 全覆盖 |
| **并行 G** | Phase4 剩余：C8–C12、D13–D16、E19、F21/F22 | 低 | P0 |

### 6.1 改动文件清单（预估，审批后细化）

**后端（Go）**
- `internal/render/dnsmasq/`（新建）：渲染 dnsmasq nftset 配置。
- `internal/render/unbound/unbound.go` + `share/unbound/unbound.conf.template`：端口 53→5353。
- `internal/policyrouting/`：新增 geoip 组种类 + CIDR 物化；domain 集合 TTL 改由 dnsmasq 维护（保留 Go 种子）。
- `internal/render/singbox/singbox.go`：P6 加 flag → 移除分流注入。
- `internal/objects/` + 桥接层：对象库 → policyrouting 组映射与迁移导入。
- `internal/api/server.go` / `policy_routing.go`：补对象↔组同步端点（如需）。

**部署（shell）**
- `deploy/immortalwrt/configure-dnsmasq-dhcp.sh`：dnsmasq 改 DNS 模式 + 加载 nftset 配置。
- `deploy/immortalwrt/gfc-routing.sh`：确认 overlay 链与 `load_user_overlay`（已存在）；dnsmasq 重启后重拉 overlay。
- `deploy/immortalwrt/package/files/etc/init.d/`：gfc-unbound / dnsmasq 重启不触发 network restart。

**前端（Vue）**
- 新建 `web/src/views/policy/policy-routing/`（组/策略/apply/probe/系统规则/域名图）。
- `web/src/api/`：新增 policy-routing 客户端 + 类型。
- `web/src/router/routes/async.ts` + sidebar：菜单重构。
- 改造 `policy/objects/`、`policy/rule-sets/`（降级为数据源）、反向引用展示。
- 并行 G：C8–C12（对象列表/表单/分组/应用/删除确认）、D13–D16（预览分组/冲突/diff/apply 反馈）、E19（移动表格）、F21/F22（a11y/深色）。

---

## 7. 验证方案

每阶段完成后：
1. **编译**：socks 机 `go vet ./... && go build ./...`；前端 `npm run build`（无 vue-tsc 报错）。
2. **部署**：`pack-runtime.sh` → 盒子 `./install.sh`，确认 `data/` 保留。
3. **DNS 分流回归（P2 重点）**：
   - `dig @127.0.0.1 baidu.com` → 应经国内上游解析（对比未改前结果一致）。
   - `dig @127.0.0.1 google.com` → 应经 Cloudflare DoT。
   - DNS 劫持仍生效（LAN 客户端任意 DNS 被重定向到 :53）。
4. **策略路由验证（P1/P3/P4）**：
   - 建 domain 组（如 `*.example.com`）+ policy（proxy）→ apply → `nft list set inet gfc usr_dom_<id>` 有元素；客户端访问该域名 → `ip rule` 命中、走隧道。
   - Probe 端点返回预期命中链。
   - `nft list chain inet gfc prerouting_user_overlay` 规则正确。
5. **不变量回归**：任何改动后 `ip rule show` 含 `pref 100 fwmark 0x2023 lookup 2022`、`table 2022` 有默认隧道路由；业务连通正常。
6. **浏览器烟测**：策略路由页各 Tab 渲染、对象选择器、反向引用展示。

---

## 8. 待用户在审批时确认的开放问题

1. **D2（sing-box 分流规则下线）**：是否现在启动？还是先完成 P1–P5（nft 平面 + A1 + 对象统一）验证全覆盖后，再单独立项做 P6？（建议后者，降低行为变更风险。）
2. **D4 对象统一的迁移策略**：现有 `internal/objects` 数据（`objects.json`）是否自动导入为 policyrouting 组？还是两套并存一段时间、UI 引导用户迁移？
3. **geoip 数据源**：非 CN 国家的 CIDR 列表用哪个源？（可选：MetaCubeX `geoip` 文本仓、MaxMind、或继续用 `.srs` 但需解析二进制——优先建议文本源。）
4. **反向模式（默认直连）**：是否作为 P1 就交付，还是 P5 单独交付？

---

## 9. 关键文件索引

| 主题 | 文件 |
|---|---|
| 策略路由后端 | `gfc-client/internal/policyrouting/*.go` |
| 策略路由 API | `gfc-client/internal/api/policy_routing.go`、`server.go` L243–253 / L89 |
| 数据面 overlay 链 | `gfc-client/deploy/immortalwrt/gfc-routing.sh` L1978–2025、L2216、L2301 |
| unbound 分流 | `gfc-client/share/unbound/unbound.conf.template`、`conf.d/cn.unbound.conf`、`conf.d/gfc-domestic-forward.conf` |
| dnsmasq（当前 DHCP only） | `gfc-client/deploy/immortalwrt/configure-dnsmasq-dhcp.sh` |
| sing-box 分流（待下线） | `gfc-client/internal/render/singbox/singbox.go` L727–737、L874–909 |
| 对象库 | `gfc-client/internal/objects/*` |
| 前端路由 | `gfc-client/web/src/router/routes/async.ts` |
| Phase4 清单 | `.trae/documents/handoff_phase4_web_ui.md` §8 |
