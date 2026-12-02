# Phase 2 — 对象存储 / Reconcile / Config API 实现计划

## Repository Research

### 现有架构（Phase 2 要嵌入的地方）
- **路由注册**：`internal/api/server.go` 的 `Router()` 在 gin `/api/v1` group 下注册所有端点，`authMiddleware()` 现在只检查 `X-GFC-Token`，对 Lan 默认放行——Phase 2 加 admin 密码 + JWT 后在此升级
- **Orchestrator（核心引擎）**：`internal/orchestrator/orchestrator.go` 暴露 `ApplyPayload / ReapplyLocal / ReloadSingbox / ReloadDNS / ReloadRoutingPolicy / Rollback / LoadBundle`。**Phase 2 reconcile 就是扩展这个管线——本地 objects 在 RenderActive 时 merge 进 route rules，然后调已有的 reload**
- **policyrouting.Store（模板）**：`internal/policyrouting/store.go` 用 JSON 文件存到 `s.cfg.Paths.Etc`（Phase 1 后 = `/gfc-client/data/policy-routing/groups.json` + `policies.json`），atomic write（tmp + rename），short hex ID（6 字节 rand → 12 hex），sync.Mutex 保护。**对象存储直接照搬这个模式**
- **sing-box Render**：`internal/render/singbox/singbox.go` 现有 `RenderActive(payload, ruleSets)` —— ruleSets 来自 `rules.Manager.Entries()`。Phase 2 加 objects 后的 render 变成：`render(context{bundle, ruleSets, objects})`
- **config.Paths**：Phase 1 后 `Paths.Etc = /gfc-client/data`，Phase 2 在下面加 `objects/` 子目录
- **agent runner 同步**：`internal/agent/runner.go` 已有 PullConfig → ApplyPayload → ack 管线；Phase 2 reconcile 不走 agent，而是 **gfc-api 本地触发**（用户在 LuCI/Console 编辑完对象后点"应用"）
- **authMiddleware 当前实现**：对 flash 模式做 3 个路径白名单；对 admin token 只检查 header 存在但**不强制**（Lan 不带 token 也能访问）。Phase 2 升级为：admin 登录 → 签发 JWT → 中间件强制校验（但保留 LuCI X-GFC-Token 兼容 + activation 路径白名单）

### 数据平面管线现状
```
platform config bundle → Orchestrator.ApplyPayload
  → unbound.Render(payload) → unbound.conf
  → singbox.RenderActive(payload, rules.Entries()) → sing-box.json
  → saveBundle(payload) → config_bundle.json
  → postDataplaneRepair() → gfc-routing.sh start (nft + awg)
  → restartDataplaneServices() → sing-box/unbound/routing restart
```
Phase 2 在 sing-box render 之前插入 objects merge：
```
  → singbox.RenderActive(payload, rules.Entries(), objects.All()) → sing-box.json  // objects 生成 route rules + domain sets
```
nft CN IP set 和 bypass IP set 已经由 gfc-routing.sh 处理，Phase 2 不引入新的 nft chain，只用现有 chain 里的 set（`TO_CN`、`bypass`）加 objects 生成的 domain set（通过 dnsmasq redirect-tag 或 sing-box route 实现）。

### 对象类型（Phase 2 首批）
| 类型 | 存储字段 | 渲染目标 |
|---|---|---|
| address-subnet | id, name, cidr, desc | nft set `TO_CN` 合并 / sing-box route ip_cidr |
| address-range | id, name, start_ip, end_ip | 同上（展开为 start-end 或转 CIDR 列表） |
| address-fqdn | id, name, domain | sing-box route domain_suffix / unblock-list |
| address-geoip | id, name, country_code | sing-box route geoip（需要 sing-box 版本支持，先存不 render） |
| address-group | id, name, member_ids | 展开成员后合并渲染 |
| app-proxy | id, name, category, domains[], subnets[] | 直接生成 route rules → proxy outbound |
| app-direct | id, name, category, domains[], subnets[] | 直接生成 route rules → direct outbound |

## Files and Modules

### 新增（Phase 2 专属）
- `internal/objects/types.go` — 对象数据结构（AddressSubnet / AddressRange / AddressFQDN / AddressGeoIP / AddressGroup / AppEntry）
- `internal/objects/store.go` — `Store`（照搬 policyrouting/store.go 模式：JSON 文件 + atomic write + newID + 读写锁），路径 `/gfc-client/data/objects/{addresses,groups,apps}.json`
- `internal/objects/validate.go` — 校验：CIDR 格式 / FQDN 合法性 / 成员 ID 存在性 / app domain/subnet 非空
- `internal/objects/expand.go` — 展开 groups → 扁平列表；range → CIDR；geoip 存根
- `internal/objects/manager.go` — CRUD 高层方法 + `AllForRender()` 返回 sing-box/unbound/nft 消费的扁平结果
- `internal/auth/auth.go` — admin 密码文件 + JWT token 签发/校验（独立小模块）

### 修改（扩展现有）
- `internal/render/singbox/singbox.go` — `RenderActive` 签名加 `objects.Manager`（nil-safe 兼容），route 的 rules 里 merge objects 生成的 domain_suffix / ip_cidr / geoip 规则
- `internal/api/server.go` — Router() 里 `/api/v1/objects/*` 6 条路由（GET/POST/PUT/DELETE addresses）、`/api/v1/objects/groups/*`、`/api/v1/apps/*`、`/api/v1/policy/apply`、`/api/v1/auth/login / auth/status / auth/change-password`；authMiddleware 升级为 JWT 校验（保留 X-GFC-Token + activation 路径白名单）
- `cmd/gfc-api/main.go` — Server 构造时注入 objects.Manager 和 auth.Service
- `internal/config/config.go` — Paths 加 `ObjectsDir = Etc/objects`

### 不变
- Orchestrator.ApplyPayload / ReapplyLocal — 继续作为数据平面 apply 的唯一入口（sing-box render 函数内部扩展后自动生效）
- 所有现有 API 路由 — 完全不动
- LuCI 前端 — Phase 2 只加 API，前端 UI 在 Phase 3 做

## Implementation Steps

### Step 1 — config + types（无依赖）
1. config.go 加 `ObjectsDir = filepath.Join(Etc, "objects")`
2. objects/types.go 定义结构体（id/name/created_at/updated_at 通用字段 + 各类型特有字段），所有类型带 `Validate() error` 方法

### Step 2 — objects store + manager（依赖 Step 1）
3. objects/store.go 写 JSON 读写（照搬 policyrouting/store.go 的 writeJSON / newID / 模式），每个实体一个文件？不——**一个文件存全类型**（`objects.json` 里分 addresses/groups/apps 三个数组），减少文件数和 sync 复杂度
4. objects/validate.go — 各类型校验逻辑
5. objects/expand.go — group 展开 / range→CIDR（用 net.IPNet 扩展算法）
6. objects/manager.go — 公开 CRUD（ListAddresses / GetAddress / CreateAddress / UpdateAddress / DeleteAddress / ...）+ `AllForRender()`

### Step 3 — auth（无依赖）
7. auth/auth.go — AdminFile 默认 `/gfc-client/data/admin.json`（`{"password_hash": "<bcrypt>", "created_at": "..."}`）；Login 校验密码 → 签发 JWT（HS256, 30 分钟 expire, claims.sub="admin"）；Middleware 校验 Authorization: Bearer xxx → 放行或 401

### Step 4 — sing-box render 扩展（依赖 Step 2）
8. singbox.go 里 RenderActive 签名加 `objs *objects.Manager`（nil 走老逻辑，完全向后兼容）
9. objs 非空时，调用 objs.AllForRender() 拿到 domain_suffix/ip_cidr/geoip 三个列表，**插到 sing-box route.rules 的 proxy-prefer 规则前面**（user objects 优先级高于默认代理规则）

### Step 5 — authMiddleware 升级（依赖 Step 3）
10. server.go authMiddleware 加 JWT 校验分支：有 `Authorization: Bearer` 就校验 JWT；有 `X-GFC-Token` 就走老逻辑（LuCI 兼容）；flash 模式白名单不变

### Step 6 — 新 API 路由（依赖 Step 2 + Step 4 + Step 5）
11. 在 v1 group 下加路由：
    ```
    v1.GET    "/objects/addresses"             s.listAddresses
    v1.POST   "/objects/addresses"             s.createAddress
    v1.PUT    "/objects/addresses/:id"         s.updateAddress
    v1.DELETE "/objects/addresses/:id"         s.deleteAddress
    v1.GET    "/objects/groups"                s.listAddressGroups
    v1.POST   "/objects/groups"                s.createAddressGroup
    v1.PUT    "/objects/groups/:id"            s.updateAddressGroup
    v1.DELETE "/objects/groups/:id"            s.deleteAddressGroup
    v1.GET    "/apps"                          s.listApps
    v1.POST   "/apps"                          s.createApp
    v1.PUT    "/apps/:id"                      s.updateApp
    v1.DELETE "/apps/:id"                      s.deleteApp
    v1.POST   "/policy/apply"                  s.applyPolicy   // 重新 render + reload
    v1.POST   "/policy/audit"                  s.auditPolicy   // dry-run render，返回生成的 sing-box rules 片段（不 apply）
    v1.GET    "/policy/effective"              s.effectivePolicy // 显示展开后的 rules + group 成员
    v1.POST   "/auth/login"                    s.login          // body {"password": "..."} → 返回 JWT
    v1.GET    "/auth/status"                   s.authStatus
    v1.POST   "/auth/change-password"          s.changePassword
    ```
12. handler 实现：每个 handler 调 objects.Manager → error 转换为 HTTP status → ok/fail 统一响应（已有 s.ok / s.fail）
13. applyPolicy handler：调 engine.ReapplyLocal(true) —— 自动走新的 render 管线，reload sing-box + unbound + routing

### Step 7 — main.go 注入（依赖 Step 2 + Step 3）
14. cmd/gfc-api/main.go 里 NewServer 后，`s.objects = objects.NewManager(cfg)`，`s.authSvc = auth.New(cfg)`

### Step 8 — 设备启动引导（依赖 Step 3）
15. init.d gfc-api 的 start_service 里：如果 admin.json 不存在，**生成一个随机初始密码 + 打印到 logread**（或直接强制首次 SSH 进去设置——更安全）。方案选：首次启动时 logread 输出一次性密码，LuCI/Console 登录后改。

## Dependencies and Considerations
- **sing-box route 规则顺序**：sing-box route.rules 是**先匹配先生效**。用户 objects 生成的规则插到 proxy-prefer 默认规则前面，这样如果一个域名同时匹配用户规则和默认 proxy-prefer，**用户规则优先**。但如果用户写了 direct 规则在 proxy-prefer 前，而默认 proxy-prefer 也能命中，direct 规则会先吃掉——这是期望行为。
- **objects store 同步**：objects.json 文件用 atomic write（tmp + rename），和 policyrouting 一致。进程内 sync.Mutex 保护读写。**不需要 sqlite**——对象量小（百级），JSON 文件更简单、可 diff、可 grep。
- **平台 objects 同步**：**Phase 2 不做**！ADR-0001 里"app library 从平台同步"是 Phase 3 或 Phase 2.5 的事——Phase 2 只做本地 CRUD + apply。agent runner 不动。
- **nft set 扩展**：Phase 2 首批 objects（subnet/range/fqdn）**只走 sing-box route rules**，不碰 nft set。原因：gfc-routing.sh 的 nft TO_CN set 是 7000+ 条前缀的大 set，用户对象量小（百级），走 sing-box route 就够了。如果后续要让路由层也 bypass 某些 IP，再加 nft set 同步——但 Phase 2 不做。
- **unbound domain list**：fqdn 类型 objects **Phase 2 只存不渲染**（先让用户能建），Phase 3 再接进 unblock/block list。
- **auth token 兼容**：现有 LuCI 前端用 `X-GFC-Token` header——**必须保留这个兼容通道**，LuCI 升级到 Phase 3 才切 JWT。authMiddleware 里 JWT / X-GFC-Token 双轨并行。
- **password hash**：用 bcrypt（golang.org/x/crypto/bcrypt，go.mod 已有？检查）。如果没有就加。
- **并发 apply**：多个 API 请求同时调 /policy/apply 时，engine.ReapplyLocal 内部有没有锁？看 Orchestrator——没有显式锁，但 atomic write 保护了 config 文件。Phase 2 在 applyPolicy handler 里加 `s.dpMu.Lock()`（Server 已有 dpMu，Phase 1 用于 proxy mode）——复用上。
- **版本兼容**：singbox.go 的 RenderActive 签名变了，但 Go 是静态类型语言，所有调用方（orchestrator、server.go 的 setRouting 里？）都要同步。grep 现有调用点——应该只有 orchestrator.go 的 applyPayload 和 ReloadSingbox 两处。

## Validation
- `go build ./...` 无编译错误（用户机器上跑）
- `go vet ./...` 无警告
- 在测试盒子上：
  1. `curl -X POST http://127.0.0.1:8080/api/v1/objects/addresses -H 'Content-Type: application/json' -d '{"name":"test-cn","cidr":"114.114.114.0/24"}'` → 返回 id
  2. `curl -X POST http://127.0.0.1:8080/api/v1/policy/apply` → sing-box.json 里的 route.rules 出现 `ip_cidr: ["114.114.114.0/24"]` 且 outbound 正确
  3. sing-box reload 后 `ip link show gfctun` 仍 UP
  4. auth login → 拿到 JWT → 用 JWT 调 /objects 端点成功 → 过期 JWT 401
  5. 旧 X-GFC-Token 仍能访问（LuCI 兼容）

## Risks
- **sing-box route 规则冲突**：如果用户 objects 生成的规则与默认 proxy-prefer 规则冲突（同一域名既匹配 direct 又匹配 proxy-prefer），**先匹配先生效**——用户规则插前面所以用户优先。这是设计行为，API 文档要说明。
- **applyPolicy 耗时**：re-render + sing-box restart 约 3-5 秒（跟 Phase 1 验证时一样）。HTTP POST /policy/apply 同步等待（不 goroutine），LuCI 前端超时 15s 足够。如果后续要异步，加 progress endpoint（Phase 3 做）。
- **并发写 race**：objects.Manager 里的 sync.Mutex 和 writeJSON 的 atomic rename 应该安全，但如果多个 goroutine 同时 CRUD 不同类型（address vs group vs app），**单个文件**（objects.json）会被多个写者竞争——用**一个全局锁**保护整个 objects.json 读写就好（已经这么设计）。
- **密码丢失**：admin.json 丢失后无法登录——解决方案：init.d gfc-api 启动时如果 admin.json 不存在，**允许一次空密码登录**（5 分钟内有效），登录后强制设密码。或者更简单：SSH 进盒子手动 `echo '{"password_hash":"..."}' > /gfc-client/data/admin.json` 重置。选后者——更安全。
- **JWT secret 持久化**：JWT signing key 不能硬编码在代码里——Phase 2 写一个固定的 32 字节 key 到 `/gfc-client/data/.jwt-secret`（首次启动自动生成）。升级时保留不覆盖。
- **内存占用**：所有对象 store 在内存里（JSON load → slice）——百级对象零压力。
- **未来可扩展性**：如果后续平台 objects 要同步，只需在 agent runner 的 PullConfig payload 里加 `objects` 字段，然后 MergeObjects() 覆盖/合并本地 store——Phase 2 的 store 结构足够支撑。

## 计划边界
- ✅ 首批地址对象 CRUD + sing-box route render + apply
- ✅ admin JWT 鉴权（双轨兼容）
- ✅ 可 diff JSON 文件（便于回滚）
- ❌ 平台 objects 同步（Phase 3）
- ❌ geoip render（sing-box 版本验证后加）
- ❌ unblock/block domain list（Phase 3）
- ❌ 前端 UI（Phase 3 Local Admin Console）
