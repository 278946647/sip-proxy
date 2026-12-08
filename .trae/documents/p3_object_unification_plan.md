# P3 对象模型统一与菜单重构 实施计划

依据已批准的 ADR-0002（§6 P3、决策 D4）。本计划为实施辅助，不新增 ADR。

## Repository Research（现状）

**旧对象模型** `internal/objects/`：
- `objects.json` 单文件存三类：`Address`（subnet/range/fqdn/geoip）、`AddressGroup`（member_ids 引用 Address，不嵌套）、`AppEntry`（domains+subnets+kind proxy/direct）。
- `Manager.AllForRender()` 展平成 `RenderRule`，被 `render/singbox/singbox.go` 的 `buildObjectRules` 消费——这是 P6 才下线的 sing-box 分流来源，**P3 不能删 objects.json**。
- 其他消费者：`orchestrator`、`api/server`、`policyrouting/dns_snoop`。

**新对象模型** `internal/policyrouting/`：
- `Group`（Kind: src_cidr / dst_cidr / domain）+ `Policy` 通过 `MatchSrcGroupID/MatchDstGroupID/MatchDomainGroupID` 引用组。
- 组 CRUD API 完整（`api/policy_routing.go`）。
- `withRefCounts()`（`validate.go:295`）已计算 `ref_count` 并随 API 返回——反向引用后端基础已存在，缺前端展示和删除阻断。

**前端菜单**：
- `web/src/layout/components/Sidebar.vue` 由路由表 `menus` 自动渲染，改菜单只需改 `web/src/router/routes/async.ts`。
- `/policy` 下当前平级 13 项：summary、policy-routing、objects、preview、dns-split、domain-lists、geosite、geoip、proxy-groups、routing、firewall-policies、firewall、rule-sets。
- `geosite` / `geoip` / `rule-sets` 三个路由共用同一个 `RuleSetsPage`（`views/policy/rule-sets/index.vue`），仅展示 `GET /rules` JSON + 「更新规则集」按钮。

**ADR 决策 D4**：启动时自动把 `objects.json` 映射为 policyrouting 组，旧数据不删。

## 目标态

- policyrouting `Group` 成为策略路由的统一对象模型；旧 objects.json 保留为 sing-box 兼容数据源（至 P6）。
- 「策略」菜单语义清晰：策略路由 / 对象管理 / 数据源（承载 geosite+geoip+规则集，P4 扩展为真正数据源管理）/ 策略预览；其余项（代理模式、防火墙等）保留。
- 对象/组显示被哪些策略引用，删除被引用项时阻断并给出引用详情。

## Files and Modules

### 后端
- `internal/policyrouting/types.go`：`Group` 增加 `Source string`（`manual`/`legacy_import`，omitempty）和 `LegacyID string`（omitempty）。
- `internal/policyrouting/migrate.go`（新增）：`ImportLegacyObjects(objects *objects.Manager)` 把旧对象映射为 policyrouting 组：
  - `Address`(subnet) → `dst_cidr` 组；`Address`(fqdn) → `domain` 组；`Address`(range) → 展开为 `dst_cidr`（复用 `ipRangeToCIDRs` 逻辑，迁一份或导出）。
  - `AppEntry` → `domain` 组（domains）+ 若有 subnets 另建 `dst_cidr` 组；kind 记录到组 description。
  - `AddressGroup` → 展开成员后合成 `dst_cidr`/`domain` 组。
  - `geoip` 类型 **P3 不导入**（policyrouting 暂无 geoip Kind，P4 再加），仅在数据源页可见。
  - 稳定 ID：`imp_<legacy_kind>_<legacy_id>`，仅覆盖 `Source=legacy_import` 的同 ID 项，绝不碰 `manual` 组；幂等。
- `internal/policyrouting/store.go` / `service.go`：导入走专用写路径，写 groups.json；`effective`/`system-rules` 返回 `source`/`legacy_id`。
- `internal/policyrouting/migrate_test.go`（新增）：覆盖映射、幂等、不覆盖 manual、geoip 跳过。
- `internal/api/policy_routing.go`：删除组时若 `ref_count>0` 返回 409 + 引用策略列表（id/name）；已有校验处复用。
- 启动入口（`internal/orchestrator/orchestrator.go` 或 agent bootstrap）：启动成功后调用一次 `ImportLegacyObjects`，失败仅记日志不阻断。

### 前端
- `web/src/router/routes/async.ts`：菜单重构——
  - 新增子项 `data-sources`（数据源），组件指向新页面。
  - `geosite`/`geoip`/`rule-sets` 改为 `hidden: true` 并 `redirect` 到 `/policy/data-sources`（保书签兼容，不在侧栏重复出现）。
  - 调整 `/policy` children 顺序：策略总览 / 策略路由 / 对象管理 / 数据源 / 策略预览 / …。
- `web/src/views/policy/data-sources/index.vue`（新增）：tab 切换 GeoSite / GeoIP，复用 `policyApi.rules()` / `updateRules()`，展示规则集状态与更新按钮；P4 再扩展数据源来源管理。
- `web/src/views/policy/objects/index.vue`：列表展示 `ref_count` 与被引用策略名；删除时若 `ref_count>0` 弹阻断确认（列出引用策略）。需后端返回引用详情，或前端从 effective 里现算。
- `web/src/api/policy-routing.ts` / 类型：`Group` 加 `source`/`legacy_id`；删除错误响应解析。
- `web/src/api/policy.ts`：数据源页复用 `rules`/`updateRules`。

## Implementation Steps（依赖序）

1. 后端：`Group` 加字段 + `migrate.go` 导入逻辑 + 单测。
2. 后端：删除组返回引用详情；effective/system-rules 透出 source；启动调用导入（失败不阻断）。
3. 后端 socks 机：`go vet ./... && go build ./...` + 单测通过。
4. 前端：`async.ts` 菜单重构 + 新增 `data-sources` 页面并接入。
5. 前端：对象页反向引用展示 + 删除阻断。
6. 前端：`vue-tsc --noEmit` + `npm run build` 通过。
7. 部署盒子烟测：导入后 effective 组列表出现 legacy 项且标 source；manual 组不被覆盖；删除被引用组被阻断并显示引用策略；数据源页正常；baidu/google 解析与 `ip rule pref 100 → 2022` 不变量保持。

## Dependencies and Considerations
- **objects.json 不删**：P6 前 sing-box 仍依赖；导入是单向只读镜像。
- **ID 命名与幂等**：`imp_*` 前缀 + source 标记是防止覆盖用户手动组的唯一保障，单测必须覆盖。
- **geoip 推迟到 P4**：P3 仅在数据源页展示其规则集状态，不导入为组。
- **菜单兼容**：旧路由用 `hidden + redirect` 保留，不硬删，避免外部书签/权限失效；`auths` 字符串原样保留。
- **反向引用前端取值**：优先用后端删除接口返回的引用详情；列表展示的 ref_count 已在 effective 里。

## Validation
- 后端：socks 机 `go test ./internal/policyrouting/...`、`go vet ./...`、`go build ./...` 全绿。
- 前端：`vue-tsc --noEmit` 无错、`npm run build` 成功。
- 盒子：导入幂等（重启两次结果一致）；manual 组不被覆盖；删除阻断；数据源页 `/rules` 正常；DNS 分流与路由不变量回归通过。

## Risks
- **导入误覆盖 manual 组**：靠 `imp_` 前缀 + `source` 字段双重保护，单测锁定。
- **启动导入失败拖垮启动**：调用处 `log only`，不 return error。
- **菜单重构导致权限点失效**：保留原 `auths`，新增项复用 `policy:rules:read`。
- **范围膨胀**：P3 严格不做 geoip 物化（P4）、不做 sing-box 分流下线（P6）、不做反向模式（P5）。
