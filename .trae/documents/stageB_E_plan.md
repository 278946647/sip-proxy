# 阶段 B–E 总实施计划：对象库合并、统一总览、自定义隧道、nft-only

- 状态：**待用户批准（批准前不改代码）**
- 日期：2026-12-08
- 依据：阶段 A 已完成；本轮用户已拍板：
  1. **阶段 D**：做到“含创建 WireGuard/awg 隧道”，GRE tunnel 留到后续。
  2. **阶段 E**：**直接切 nft-only**。
  3. **阶段 B**：对象管理与策略路由组确实重复，**必须合并**。
  4. **阶段 C**：只读统一链，不加命中计数。
- 执行方式：B → C → D → E 顺序实施，每阶段独立构建、部署、验证，再进入下一阶段；全程不 commit/push（除非另行要求）。

---

## 0. 合并后的目标模型（先回答“为什么重复”）

当前确实有两套重复模型：

| 旧对象库 `internal/objects` | 策略路由 `internal/policyrouting` |
|---|---|
| Address（subnet/range/fqdn/geoip） | Group（src_cidr/dst_cidr/domain/geoip，Members 为原始字符串） |
| AddressGroup | Policy 引用 Group |
| AppEntry | 启动时被镜像成 Group |
| 动作字段 `action/kind`（喂 sing-box） | 动作为 direct/proxy（喂 nft） |

阶段 E 后 sing-box 不再做分流，旧对象库失去消费方。因此合并为**唯一对象库 + 组 + 策略**三层：

```
Object（对象）
  id, name, type(subnet|range|fqdn|country), value, description, source
Group（组）
  id, name, kind(src_cidr|dst_cidr|domain), description, source
  member_ids []ObjectID      // 新数据，UI 只选对象
  members    []string        // 旧数据兼容：内联原始值，只读展示
Policy（策略路由）
  match_src_group_id / match_dst_group_id / match_domain_group_id
  action: direct | proxy | tunnel:<id>
```

规则：
- `src_cidr` 组只能含 subnet/range 对象。
- `dst_cidr` 组可含 subnet/range/**country** 对象。
- `domain` 组只能含 fqdn 对象。
- `geoip` 组作为旧版兼容保留读取；UI 不再新建，迁移为“含 country 对象的 dst_cidr 组”。
- 旧 `members` 内联值继续参与 apply/probe，保证 P2–P5 数据不丢；UI 提供“转为对象”按钮逐步收敛。

---

## 1. 阶段 B：对象库合并 + 国家对象

### B1 后端
1. `internal/policyrouting/types.go`
   - 新增 `Object`、`ObjectType` 常量（subnet/range/fqdn/country）。
   - `Group` 增加 `MemberIDs []string`；`members` 保留。
   - `Object.RefCount`、`Group.RefCount` 继续用于 UI。
2. `internal/policyrouting/store.go`
   - 新增 `objects.json` 原子读写（与 groups/policies 同目录）。
3. `internal/policyrouting/service.go`
   - `GetObjects/PutObjects`（含校验：类型、值格式、引用计数）。
   - `PutGroups` 校验 `member_ids` 与 `kind` 匹配。
   - 新增 `DeleteObject`：被组引用时返回结构化 `references`（复用 GroupInUseError 风格）。
4. `internal/policyrouting/apply.go` / `probe.go`
   - 统一解析函数 `resolveGroupValues(g, objMap, geoipCache)`：
     - `members` + 每个 `member_id` 的 Object.Value；
     - `country` 对象展开为合并 CIDR（复用 `ExpandGeoIPMembers` 的缓存/合并逻辑）；
     - `fqdn` 对象进入域名解析流程。
   - `collectNeededGroups`、`buildDomainMap`、`syncUserSet` 全部改为消费解析后的值。
5. `internal/policyrouting/migrate.go`
   - 启动时若 `objects.json`（新）不存在：把旧 `internal/objects` 的 Address 导入为 Object（保留 ID/名称/值）。
   - P3 已生成的 `imp_*` 组：若 `LegacyID` 能对应到单个 Address 对象，则补 `member_ids`；组/应用产生的多值组继续用内联 `members`。
   - 追加应用（AppEntry）→ Group 的镜像保持不变；阶段 E 后仅作为 nft 组使用。
   - 幂等、不覆盖 manual 数据、不删除旧文件。
6. API `internal/api/policy_routing.go` + `server.go`
   - `GET/POST/PUT/DELETE /api/v1/policy-routing/objects`
   - `GET /api/v1/policy-routing/groups` 返回 `member_ids` 与 `ref_count`
   - 旧 `/api/v1/policy/objects*` 保留只读/兼容，阶段 E 再下线。

### B2 前端
1. 重写 `web/src/views/policy/objects/index.vue`
   - 两个 Tab：**对象**、**组**（不再有单独的“应用”管理；应用数据以组形式展示）。
   - 对象表：名称/类型/值/被组引用数/操作；国家类型显示国家名+旗帜。
   - 组表：名称/类型/成员数/被策略引用数/操作；内联旧值用“内联”角标。
2. 新增/改造表单
   - `ObjectForm.vue`：类型选择（子网/范围/FQDN/国家）；国家用**搜索+多选国家选择器**（ISO 代码 + 中文名 + 旗帜）。
   - `GroupForm.vue`：选择类型后，从对象库多选；支持“快速新建对象”；旧内联值只读展示，提供“转为对象”。
3. `web/src/views/policy/policy-routing/index.vue`
   - **移除“组管理”Tab**，组只读加载；新增“管理对象/组”跳转。
   - 策略表单的组选择器显示组类型与成员数。
4. `web/src/api/policy-routing.ts` + `types/policy-routing.ts`
   - 增加 objects CRUD、member_ids、country 类型。

### B3 验证
- `go test ./internal/policyrouting/...`、`go vet ./...`、前端 typecheck/build。
- 盒子：
  - 旧数据启动后对象/组数量正确，无丢失；某旧组仍能 apply。
  - 新建国家对象（如 JP）→ 放入 dst 组 → 建 proxy 策略 → apply 后 `usr_dst_*` 出现日本 CIDR；Probe 命中。
  - 删除被引用对象被阻止并返回引用策略/组。
  - 旧 `/policy/objects` 数据不变。

---

## 2. 阶段 C：只读统一策略总览

### C1 后端
- 新增聚合 API `GET /api/v1/policy/overview`（新文件 `internal/api/policy_overview.go`）：
  ```
  {
    safety:      [ ... ],   // 来自 policyrouting.SystemRules 的安全轨
    user_policy: [ ... ],   // policies + 组名 + rank + status
    firewall:    [ ... ],   // 来自 internal/network firewall policies
    system:      { default_action, proxy_mode, mark_path, dataplane },
    dns:         { domestic, international, counts },
    meta:        { generated_at, dataplane_note }
  }
  ```
- 只读，不新增写接口；不改数据面。

### C2 前端
- 重写 `web/src/views/policy/summary/index.vue` 为统一总览：
  - 顶部状态条：默认动作、数据面是否已应用、DNS 分流状态。
  - 分区表格：安全轨 / 用户策略路由 / 防火墙策略 / 系统默认 / DNS 分流。
  - 每行：优先级/rank、名称、匹配条件、动作、来源角标（手工/旧版导入/系统）、启用状态。
  - 颜色：安全轨灰、用户蓝、防火墙紫、系统橙、DNS 绿。
  - 空态与错误态；不再展示原始 JSON 调试块。
- 删除「策略预览」在对象页的入口（页面文件留到 E 删除）。

### C3 验证
- API 返回与现有 groups/policies/firewall 数量一致；总览页面无控制台错误。
- 不触发任何 apply。

---

## 3. 阶段 D：自定义隧道 / PBR（含创建 WireGuard/awg）

> 盒子已确认支持：`/usr/bin/wg`、`/usr/bin/awg`、netifd `wireguard.sh`/`amneziawg.sh`，内核 `wireguard`/`amneziawg` 已加载。GRE 暂无 netifd 协议，留到后续阶段（本次只留类型占位，不实现创建）。

### D1 后端：隧道模型与生命周期
- 新增 `internal/tunnels/`：
  - `types.go`：`Tunnel{ID,Name,Type(wireguard|amneziawg),IfName,Mark,Table,Pref,Enabled,Source,UCI,Description}`；GRE 类型预留但 API 拒绝创建。
  - `store.go`：`tunnels.json` 原子读写。
  - `uci.go`：通过 `uci -q batch`（stdin，避免密钥出现在命令行）创建/更新接口与 peer：
    - `wireguard`：`private_key`、`listen_port`、`addresses`，peer 段 `public_key`、`allowed_ips`、`endpoint_host/port`、`persistent_keepalive`。
    - `amneziawg`：同上 + 混淆参数（jc/jmin/jmax/s1/s2/h1-h4）。
    - 私钥仅在创建时接收，写入 `/etc/config/network`（0600），API 永不回传；日志脱敏。
    - 失败自动恢复 `/etc/config/network` 快照并 `ifup` 回滚；**禁止 network restart**。
  - `apply.go`：
    - 分配器：mark 从 `0x2024`、table 从 `2023`、pref 从 `150` 起，持久化并校验冲突；**禁用 0x2023/2022/100**。
    - 幂等下发 `ip rule fwmark <mark> lookup <table> pref <pref>`、`ip route replace default dev <ifname> table <table>`。
    - 删除隧道时清理其 rule/route；不触碰系统隧道。
    - 健康：`ip link` 管理态 + `wg/awg show` 最近握手（只读展示）。
- 系统隧道：现有 `awg0` 作为“默认代理出口”只读注册，不参与用户分配。
- 策略动作扩展：
  - `Policy` 增加 `TunnelID string`；`action` 支持 `tunnel`。
  - `buildOverlayChainNFT`：`tunnel` 动作设置该隧道 mark（与 proxy 相同的 mark 机制）。
  - Probe 支持隧道命中展示。
- API：
  - `GET/POST/PUT/DELETE /api/v1/policy-routing/tunnels`
  - `POST /api/v1/policy-routing/tunnels/:id/apply`
  - 删除被策略引用的隧道返回结构化 `references`。

### D2 前端
- 新增「线路 / 出站」页（策略菜单）：
  - 列表：名称、类型、接口、mark/table/pref、状态（up/down、握手）、来源（系统/用户）、引用策略数。
  - 新建：类型（WireGuard / AmneziaWG）、名称、接口名、地址、监听端口、私钥（可选自动生成）、peer 公钥/endpoint/allowed_ips/keepalive；Awg 额外混淆参数。
  - 操作：启用/停用、应用、删除（危险确认）。
- 策略路由表单动作增加“指定隧道”，选择用户隧道；Probe 展示隧道动作。
- 阶段 E 后「分流模式」页删除，默认动作只保留在策略路由页。

### D3 验证（受控，不破坏现网）
- 在盒子创建两个临时 WireGuard 接口 `wgtest0/wgtest1`，互为 peer（endpoint 127.0.0.1，不同端口），验证：
  - 接口创建、密钥不落到 API 响应/日志；
  - `ip rule`/`table` 正确，mark 不冲突；
  - 策略选 `tunnel:wgtest0` 后，overlay 规则设置对应 mark，Probe 命中；
  - 删除隧道后 rule/route/UCI 均清理，现网 awg0、pref 100、table 2022 不变。
- 前端 typecheck/build；后端 test/vet/build；部署后页面可用。

---

## 4. 阶段 E：直接切 nft-only

### E1 后端
1. `internal/render/singbox/singbox.go`
   - 删除 `appendSplitRules` 与 `buildObjectRules` 的调用与实现；sing-box 配置只保留 outbound（direct + proxy/REALITY）与最终路由。
   - 删除 geosite/geoip `.srs` 相关 route 依赖。
   - 保留 `GFC_SINGBOX_SPLIT_ROUTES=1` 作为**紧急回滚开关**；默认 nft-only（用户选择“直接切”）。
2. 分流模式收敛
   - `split/global` 不再驱动 sing-box；映射为策略路由默认动作预设：
     - split → `system`（安全轨：CN 直连、其余代理）
     - global → `proxy`
   - 删除「分流模式」页与 `/routing` 写入入口；`/routing` 仅保留只读诊断或重定向到策略路由。
3. 旧对象/规则集下线
   - 删除 `internal/rules` 中 geosite/geoip 同步与 `/policy/rule-sets|geosite|geoip` API 的路由引用（保留函数可后续清理）。
   - 删除策略预览页及其 API（`objectsApi.applyPolicy`）。
   - 移除 `internal/objects` 的 `Action`/`Kind` 动作语义（保留迁移读取字段或直接忽略）。
   - 数据源页只保留「GeoIP 国家库」；删除 GeoSite/GeoIP/原始响应 Tab。
4. `policyRoutingEnv` 移除 `RoutingMode` 依赖；系统规则视图改用默认动作。

### E2 前端
- 删除「策略预览」页面与对象页过渡按钮。
- 删除「分流模式」菜单/页面；默认动作统一在策略路由页。
- 数据源页只保留国家库。
- 对象页文案改为“对象供策略路由/防火墙引用”，不再提 sing-box。
- 总览页数据源改为 C 的聚合 API。

### E3 验证
1. 构建/部署后端 + 前端；`gfc-api` 重启，不触发 `network restart`。
2. 生成 sing-box 配置，确认 `route.rules` 无 geosite/geoip/对象分流规则，仅保留隧道 outbound。
3. nft 验证：
   - CN 目标直连、非 CN 打标走 awg0；
   - 用户策略 direct/proxy/tunnel 均生效；
   - `ip rule pref 100/table 2022` 完好；
   - DNS 国内/国际解析不变。
4. 回滚：
   - 二进制 `/usr/bin/gfc-api.stageE.bak`、前端 `web.stageE.bak`；
   - 紧急恢复 sing-box 分流：`GFC_SINGBOX_SPLIT_ROUTES=1` + 重启 gfc-sing-box（仅调试用）。

---

## 5. 实施顺序与检查点

| 检查点 | 内容 | 通过标准 |
|---|---|---|
| B-build | 对象库/迁移/API/UI | go test/vet、typecheck/build 通过 |
| B-box | 旧数据、国家对象、apply/probe | 无丢失、JP 集合正确、引用保护生效 |
| C-build | 总览聚合 API/UI | 数量一致、无写操作 |
| D-build | 隧道包/策略动作/UI | 临时 wg 对验证通过、清理干净 |
| E-build | nft-only/菜单清理 | sing-box 无分流规则、nft 行为正确 |
| E-box | 全链路 | 流量、DNS、策略、总览、隧道均正常 |

每阶段完成后再进入下一阶段；任何一步失败先回滚该阶段，不继续叠加。

---

## 6. 风险与默认约定

| 风险 | 缓解 |
|---|---|
| 隧道密钥泄露 | 仅创建时接收；UCI 0600；API/日志不返回；`uci batch` stdin 避免命令行可见 |
| 新建隧道影响现网 | 临时接口测试后删除；不动 awg0/pref100/table2022；不触发 network restart |
| 对象迁移破坏旧数据 | 只新增 `objects.json`，旧 `objects.json`/groups 原样保留；内联成员继续可用 |
| 总览聚合口径不一致 | API 只读，数量与各源接口对齐；不参与数据面 |
| nft-only 覆盖不全 | 切前用 Probe/抓包核对；保留 `GFC_SINGBOX_SPLIT_ROUTES=1` 紧急回滚 |
| 一次改动过大 | B/C/D/E 分检查点构建与盒子验证，失败即停 |

**默认约定（不另行阻塞）**：
- 阶段 D 本次只实现 WireGuard/AmneziaWG 创建；GRE 仅留类型占位。
- 用户隧道 mark/table/pref 从 `0x2024/2023/150` 起分配。
- 阶段 C 不添加 nft 命中计数。
- 阶段 E 默认 nft-only，但保留紧急环境变量回滚开关。
