# Phase 3 — Local Admin Console（前端）实现计划

## 目标
在已有 Vue 3 SPA（`gfc-client/web`）上落地对象管理与策略应用界面，接 Phase 2 的 `/api/v1/objects/*`、`/api/v1/policy/*`、`/api/v1/auth/*`，并把登录从「粘贴 X-GFC-Token」改为「密码 → JWT」。

## Repository Research（现状事实）

| 项 | 现状 |
|---|---|
| 前端技术栈 | Vue 3.5 + Vite 6 + Pinia 2 + vue-router 4 + axios 1.7，TS，纯 JS 无 UI 组件库 |
| 入口 | `web/src/main.ts` → `App.vue` → `router`，`layout/index.vue`（Sidebar/Header/Footer） |
| 现有页面 | overview / network(9) / policy(6) / maintenance(6) / connectivity(3) / login / flash / 404 |
| HTTP 客户端 | [http.ts](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/api/http.ts)：baseURL `/api/v1`，请求拦截器只加 `X-GFC-Token` |
| Token 存储 | [utils/auth.ts](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/utils/auth.ts)：localStorage `gfc_admin_token` |
| 登录页 | [login/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/login/index.vue)：手填 Token 或「本地设备模式」写死 `local-admin` |
| 路由守卫 | [guard.ts](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/router/guard.ts)：只看 localStorage 有无 token，白名单 `/login`、`/flash.html` |
| 路由表 | `router/routes/async.ts`（动态，按 permission 过滤）+ `static.ts` |
| 后端静态托管 | [server.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/server.go#L1467-L1516) `serveStatic`：`mode=admin` 时托管 `cfg.Paths.WebRoot`（`/gfc-client/app/web`），`mode=api` 时一律 404 并提示用 LuCI |
| 当前部署 | init.d gfc-api 设 `GFC_WEB_MODE=api`（[init.d/gfc-api](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/package/files/etc/init.d/gfc-api#L27)），因此盒子目前**不托管 SPA**，UI 是 LuCI（`luci-app-gfc` + `/cgi-bin/gfc-api-proxy`） |
| 打包 | [pack-runtime.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/pack-runtime.sh) 只拷 `deploy/`、`share/`、`VERSION`，**不含 `web/dist`** |
| 构建机 | 开发机 Windows：node v26 / npm 11 可用（可本地 build）；socks 是否有 node 未知 |

## 决策

- **D1 独立 SPA 挂在 8080，LuCI 保持不变**。gfc-api 由 `GFC_WEB_MODE=api` 改为 `admin`，同一端口同时提供 SPA + API；LuCI（80 端口 + `/cgi-bin/gfc-api-proxy`）继续可用，作为回退入口。
- **D2 登录改为密码 → JWT**。流程：`GET /auth/status` 判断 `admin_exists` → 首次进入显示「设置管理密码」（`POST /auth/change-password` 无 current）→ 之后显示密码登录（`POST /auth/login`）→ 存 JWT 到 localStorage `gfc_jwt` → 所有请求带 `Authorization: Bearer <jwt>`；收到 401 清 token 回登录页。
- **D3 不做 UI 组件库**。沿用现有手写 CSS 变量（`styles/index.css`）与 `DataTable/PageWrapper` 等通用组件，控制体积。
- **D4 新页面只加三块**：
  1. `policy/objects`：Tabs = 地址对象 / 地址分组 / 应用条目，表格 + 新建/编辑弹窗 + 删除确认；地址类型 subnet/range/fqdn/geoip 按 kind 切换字段。
  2. `policy/preview`：调用 `/policy/audit`（dry-run 规则 JSON）+ `/policy/effective`（展开后的规则/计数），提供「应用到设备」按钮调 `/policy/apply`，展示耗时与结果、失败原文。
  3. 登录页重写（见 D2）。
- **D5 JWT 有效期放宽到 8h（可 env 覆盖 `GFC_JWT_TTL`）**，30min 对管理台过于频繁；不改算法与 secret 机制。
- **D6 鉴权收紧分批**：新增 env `GFC_AUTH_ENFORCE`（默认 off）。off 时维持当前行为（无凭据放行，非法 JWT 拒绝）；on 时除白名单（health/auth/activation/静态资源）外一律要求合法 JWT 或匹配的 `X-GFC-Token`。Phase 3 第一轮**默认 off**，浏览器验收通过后再单独开。
- **D7 打包**：`pack-runtime.sh` 增加「存在 `web/dist` 则拷到 `gfc-client/app/web`，不存在则 `SKIP_WEB=1` 下告警继续」。SPA 在开发机（有 node）构建，不在设备上构建。
- **D8 升级保留数据**：`app/web` 属包内资产，升级整体替换；`objects.json`、`admin.json`、`.jwt-secret` 在 `data/` 下，不受影响。

## 文件清单

### 新增
| 文件 | 说明 |
|---|---|
| `web/src/api/objects.ts` | 地址/分组/应用 CRUD + policy apply/audit/effective 封装 |
| `web/src/api/types/objects.ts` | TS 类型：Address / AddressGroup / AppEntry / RenderRule |
| `web/src/views/policy/objects/index.vue` | 对象管理主页面（三 Tab） |
| `web/src/views/policy/objects/AddressForm.vue` | 地址表单（按 kind 切换字段） |
| `web/src/views/policy/objects/GroupForm.vue` | 分组表单（成员多选） |
| `web/src/views/policy/objects/AppForm.vue` | 应用表单（domains/subnets 行编辑） |
| `web/src/views/policy/preview/index.vue` | 策略预览 + 应用 |

### 修改
| 文件 | 改动 |
|---|---|
| `web/src/api/http.ts` | 请求带 `Authorization: Bearer`；响应 401 → 清 token + 跳 `/login` |
| `web/src/utils/auth.ts` | token key 改 `gfc_jwt`（保留读旧 key 兼容一次） |
| `web/src/views/login/index.vue` | 密码登录 + 首次设置密码；删除「本地设备模式」写死 token |
| `web/src/api/auth.ts` | 增加 `fetchAuthStatus/login/changePassword` |
| `web/src/router/routes/async.ts` | 注册 `/policy/objects`、`/policy/preview` |
| `web/src/layout/components/Sidebar.vue` | 菜单加「对象管理」「策略预览」 |
| `internal/api/server.go` | `GFC_AUTH_ENFORCE` 开关（D6）；`GFC_JWT_TTL`（D5） |
| `internal/auth/auth.go` | TTL 从 env 读取，默认 8h |
| `deploy/immortalwrt/package/files/etc/init.d/gfc-api` | `GFC_WEB_MODE=admin` |
| `deploy/immortalwrt/pack-runtime.sh` | 拷贝 `web/dist`（D7） |
| `deploy/immortalwrt/upgrade-runtime.sh` | 升级时替换 `app/web`（如已有该逻辑则确认） |

### 不动
- LuCI（`deploy/immortalwrt/luci-app-gfc`）与 `/cgi-bin/gfc-api-proxy`
- 现有 30+ 页面与它们的 API
- Phase 2 的对象存储 / reconcile 管线

## 实施步骤（依赖顺序）

1. **auth TTL 可配置**：`auth.go` 读 `GFC_JWT_TTL`（默认 `8h`），`Login` 用它。
2. **鉴权开关**：`server.go` 加 `GFC_AUTH_ENFORCE=true` 分支（白名单 + JWT/X-GFC-Token），默认关闭。
3. **API 封装**：`api/objects.ts` + 类型；`http.ts` 加 Bearer 与 401 处理；`utils/auth.ts` key 迁移。
4. **登录页**：`/auth/status` → 首次设置 / 密码登录；登录后跳转 redirect 或 dashboard。
5. **对象管理页**：三 Tab 表格 + 三个表单组件 + 删除确认；错误信息直接展示后端 message。
6. **策略预览页**：audit JSON 展示（JsonBlock）+ effective 计数 + Apply 按钮（loading/耗时/结果）。
7. **路由与菜单**：async routes + Sidebar 入口。
8. **打包与部署脚本**：pack 拷 dist；init.d 切 admin 模式。
9. **构建**：`cd gfc-client/web && npm ci && npm run typecheck && npm run build`（开发机 Windows）。
10. **浏览器验收**（盒子）：登录 → 建 subnet/fqdn/range → 分组 → 应用 → 校验 sing-box.json 规则与顺序 → 错误路径（空名、非法 CIDR、重复成员）→ 401 过期跳转。

## 验证

- `npm run typecheck` 0 error；`npm run build` 产出 `web/dist`
- `go vet ./... && go build ./...`（socks）
- 盒子 `http://192.168.88.186:8080/` 打开 SPA（mode=admin）
- `POST /policy/apply` 后 `grep 114.114.114.0/24 /gfc-client/data/sing-box.json` 命中且在 route.rules 前部
- 无凭据请求仍 200（`GFC_AUTH_ENFORCE` off）；`GFC_AUTH_ENFORCE=true` 后无凭据 401、合法 JWT 200
- LuCI（80 端口）回归：菜单与 `/cgi-bin/gfc-api-proxy` 正常

## 风险与对策

| 风险 | 对策 |
|---|---|
| mode 从 api→admin 后 8080 首页变成 SPA，影响现有脚本 | API 路径 `/api/v1/*` 不变；仅非 API 路径托管 SPA；保留 `GFC_WEB_MODE=api` 回滚开关 |
| `GFC_AUTH_ENFORCE` 误开导致 LuCI 失效 | 默认 off；LuCI 走 X-GFC-Token 分支，若 AdminToken 未配置则需先配好再开 |
| socks 构建机无 node | SPA 在开发机构建，dist 随包；`SKIP_WEB=1` 可跳过 |
| 前端包体积 | 手动 chunk（已有配置），不引 UI 库 |
| JWT 过期体验 | 8h 默认；401 统一回登录页 |

## 计划边界（本轮不做）
- ❌ 平台 objects 同步（agent PullConfig）
- ❌ geoip/域名清单 render
- ❌ unblock/block 列表
- ❌ i18n / 深色主题改造
- ❌ 强制鉴权默认开启（先留开关）
