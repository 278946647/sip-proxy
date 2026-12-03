# 交接文档 — GFC 后台管理 Web（Phase 4：UI 布局与功能逐项优化）

> 生成时间：2026-12-03。新会话请直接引用本文件作为上下文起点。

## 1. 目标与工作约定

**本轮目标**：优化 `gfc-client/web` 管理后台的 UI 布局与功能实现，逐项推进（一次一个优化项，做完验收再下一项）。

**研发治理约定（必须遵守）**
- 一个 workline = 一个 session = 一个 branch；当前工作分支 `feature/box-admin-phase3`。
- 非平凡改动先写 plan 文档到 `.trae/documents/`，用户批准后再编码。
- 每次交付给出**文件清单 + diff 摘要**；不要自动 commit/push（用户明确要求时才做）。
- 不能在命令行/磁盘写明文密码（tenant 策略）。登录验证不要代填密码。
- 本机 Windows **没有 Go**；Go 编译在 `socks` 机器上做。前端在 Windows 本地构建（node v26 / npm 11 可用）。

## 2. 环境与访问

| 项 | 值 |
|---|---|
| 仓库 | `c:\Users\哈哈\sip-proxy`（Windows） |
| 前端目录 | `gfc-client/web` |
| 测试盒子 | `192.168.88.186`，SSH 端口 **212**，root |
| SSH 命令 | `ssh -o BatchMode=yes -o StrictHostKeyChecking=no -i "$env:USERPROFILE\.ssh\gfc_test" -p 212 root@192.168.88.186` |
| 盒子后台地址 | **http://192.168.88.186:8080/** （SPA + API 同端口） |
| LuCI | http://192.168.88.186/（80 端口，保留为回退入口，走 `/cgi-bin/gfc-api-proxy`） |
| socks 构建机 | 用户操作，执行 `go build` + `pack-runtime.sh` |

## 3. Git / 部署状态（重要）

- 远端分支 `origin/feature/box-admin-phase3`，tip **`15c3bf2`**
- 盒子当前运行版本 **`bd7acc8`**（`7f66a17`、`15c3bf2` 尚未打包部署）
- 提交序列（旧→新）：`a180758` → `b30d092` → `bd7acc8` → `7f66a17` → `15c3bf2`

### P0 待办：分支缺少 go.mod/go.sum（未提交）
源码已 import `github.com/golang-jwt/jwt/v5` 和 `golang.org/x/crypto/bcrypt`，但远端 `gfc-client/go.mod` **没有** jwt 依赖、**没有 go.sum**（用户在 socks 上 `go mod tidy` 的改动一直没提交）。后果：干净 clone 无法编译。

修复：在有 Go 的机器上执行
```bash
cd gfc-client && go mod tidy && git add go.mod go.sum && git commit -m "chore(deps): add golang-jwt/v5 and x/crypto" && git push
```

### 盒子上的手工状态（与包内容不同）
- `/gfc-client/data/gfc.env` 被手动改为 `GFC_WEB_MODE=admin`（仓库已同步修正默认值，见 `7f66a17`）
- `/gfc-client/data/admin.json` 已删除（备份 `admin.json.bak`），等用户在 UI 上重新设置密码
- `/gfc-client/data/.jwt-secret`：64 字符 hex 字符串，**文件内容即 HMAC key**（不要改成解码字节）

## 4. 后端架构速览

- 二进制 `gfc-api`（Gin）。模式由 `GFC_WEB_MODE` 决定：`api`（纯 API，非 API 路径 404）/ `admin`（SPA + API，当前部署）/ `both` / `flash`。
- **env 文件优先级**：`config.Load()` 会 `os.Setenv` 加载 `/gfc-client/data/gfc.env`，**覆盖进程环境**。改模式必须改这个文件。
- 静态托管：`server.go` `serveStatic`，WebRoot=`/gfc-client/app/web`，未知路径回退 `index.html`（history 路由可用）。
- 认证：
  - JWT HS256，issuer `gfc-api`，默认 TTL **8h**（env `GFC_JWT_TTL`）
  - `/api/v1/auth/status`（公开，返回 `admin_exists`）、`/auth/login`（公开）、`/auth/change-password`（admin.json 不存在时可无 current 首次设置）
  - 中间件：合法 JWT 放行；非法 JWT 一律 401；**无凭据请求在 admin/api 模式默认放行**（LuCI 兼容）；`GFC_AUTH_ENFORCE=true` 时改为强制鉴权（**当前未开启**）
  - 兼容头：`X-GFC-Token`（LuCI）
- 策略对象（Phase 2）：storage `/gfc-client/data/objects/objects.json`；`objects.Manager` 经 `RenderActive(payload, ruleSets, objs)` 插到 sing-box `route.rules` **最前面**；`/api/v1/policy/{audit,effective,apply}`。
- 其他服务：`gfc-sing-box`、`gfc-unbound`、`gfc-routing`（procd oneshot，status 显示 "active with no instances" 属正常）。

## 5. 前端现状

**技术栈**：Vue 3.5 + Vite 6 + Pinia 2 + vue-router 4 + axios；TypeScript；**无 UI 组件库**，手写 CSS（变量见 `styles/index.css`：`--bg --panel --text --muted --border --brand --brand-soft --ok --warn --danger`）。

**目录要点**
```
web/src/
  api/http.ts        // axios 实例：Bearer、401 清 token 跳 /login（返回 ApiResponse<T>）
  api/auth.ts        // status / login / changePassword / isLoggedIn / logout
  api/objects.ts     // 对象 CRUD + policy audit/effective/apply
  api/types/objects.ts
  utils/auth.ts      // localStorage key: gfc_jwt（兼容旧 gfc_admin_token）
  utils/errors.ts    // errorMessage(err) 提取后端 error.message
  router/routes/async.ts  // 所有菜单路由（meta.auths 控制权限过滤）
  router/routes/static.ts // /login /flash /404
  router/guard.ts    // 有 token 才放行，白名单 /login
  store/modules/user.ts   // ADMIN_PERMISSIONS 列表，新增权限要加这里
  layout/index.vue + layout/components/{Sidebar,Header,Footer}.vue
  views/...          // 页面
```

**Phase 3 新增页面**
- `/policy/objects`：[objects/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/objects/index.vue) + `AddressForm.vue` / `GroupForm.vue` / `AppForm.vue`（三个弹窗，CSS 各自 scoped、有重复）
- `/policy/preview`：[preview/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/preview/index.vue)（audit JSON + 规则表 + 一键应用）
- `/login`：密码登录 + 首次设置密码

**其他页面的真实状态（优化时需注意）**
- `overview/*` 4 个菜单全部复用 `DashboardPage`
- `connectivity/*` 多个菜单复用同一页面
- `maintenance/ssh`、`maintenance/backup` 是 `SectionPlaceholder` 占位页
- `network/interfaces` 等页面存在历史类型错误（见下）

**已知既有问题（非 Phase 3 引入，未修）**
- `npm run typecheck` 报错：`router/index.ts`（`RouteRecordRaw` 类型）、`views/network/interfaces` 等；`npm run build` 可正常通过（vite 不做类型检查）
- 新页面未抽公共组件：弹窗、表格、按钮样式三处重复

## 6. 构建 / 部署 / 验证

**socks 上（Go + 打包）**
```bash
cd ~/sip-proxy
git fetch origin && git checkout feature/box-admin-phase3 && git pull --ff-only
cd gfc-client
go vet ./... && go build ./...
bash deploy/build-web.sh          # 无 node 会自动安装，产出 web/dist
cd ..
GOARCH=amd64 bash deploy/immortalwrt/pack-runtime.sh
```
打包产物含 `app/web`（`pack-runtime.sh` 检测 `web/dist`，缺失时告警；`SKIP_WEB=1` 可跳过）。到盒子解包执行 `./install.sh`（会替换 `app/`，保留 `data/`）。

**本地前端迭代**
```bash
cd gfc-client/web && npm run dev   # 需要把 vite proxy 指到盒子才能联调（见 vite.config.ts）
npm run build                      # 交付前必须通过
```

**接口烟测（盒子本机）**
```bash
curl -s http://127.0.0.1:8080/api/v1/health
curl -s http://127.0.0.1:8080/api/v1/auth/status      # {"admin_exists":true}
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/policy/objects   # 深链接应 200
```

**浏览器验收**：可用浏览器子代理直接打开 `http://192.168.88.186:8080/`（无需密码即可验证登录页渲染）。

## 7. 调试踩坑（务必记住）

1. **PowerShell 5 传参给 ssh 会吃掉内嵌双引号**：远程命令里的 header/JSON 用**单引号**包裹，或采用「本地写 .sh → `Get-Content -Raw | ssh "cat > /tmp/x.sh && ash /tmp/x.sh"`」模式。
2. 上传脚本前必须 `-replace "\`r\`n","\`n"` 去 CRLF，否则 ash 报 `: not found`。
3. 盒子 shell 是 ash：不要用 `timeout`、`[[ ]]`、bash here-string。
4. 改 `GFC_WEB_MODE` 只改 init.d **无效**——`gfc.env` 会覆盖；改完 `gfc.env` 后 `/etc/init.d/gfc-api restart`。
5. JWT 自签验证：key = `.jwt-secret` 文件文本本身（hex 字符串），HS256，claims 需含 `iss=gfc-api`、`sub=admin`、`exp`。
6. 忘记管理密码：删除 `/gfc-client/data/admin.json`（先备份）→ 刷新页面回到「首次设置密码」，无需重启服务。
7. 盒子升级后 gfc-api 的 procd 环境可能滞后，必要时 `restart` 一次。

## 8. Phase 4 UI 优化建议清单（逐项推进，建议顺序）

**A. 基础设施（先做，后面所有页面受益）**
1. 抽公共组件：`AppButton`（主/次/危险/loading）、`AppModal`（遮罩/ESC/焦点）、`AppTable`（空态/加载/斑马纹/列宽）、`AppField`（label+error）；替换 objects 三个弹窗与 preview 的重复样式
2. 全局 Toast + 统一错误呈现（替代 `window.confirm`/行内红字），`http.ts` 统一映射 401/403/500
3. 统一 `PageHeader`（标题/描述/右侧操作区）与内容区最大宽度、滚动行为
4. 修复 `vue-tsc` 既有错误，纳入 CI 前置检查

**B. 布局与导航**
5. Sidebar：分组折叠、当前项高亮、窄屏抽屉化（<1024px）、品牌区
6. Header：面包屑、设备连接状态指示（health 轮询）、登出菜单
7. 清理未实现菜单：`Placeholder` 页面统一「建设中」样式，或在路由层隐藏

**C. 对象管理页**
8. 列表增强：搜索、按 kind/action 筛选、排序、空态引导
9. 表单增强：即时校验（CIDR/域名/IP 范围前端校验）、重复名提示、错误定位到字段
10. 分组页：成员搜索、全选/反选、成员以 chip 展示、查看被哪些规则引用
11. 应用页：域名/网段批量粘贴解析、去重、非法行高亮
12. 删除确认换成 AppModal，展示影响面（如「3 个分组引用」）

**D. 策略预览 / 应用**
13. 规则按来源（address/group/app）分组展示，支持折叠
14. 冲突检测：同一域名/网段同时出现 proxy 与 direct 时高亮
15. 变更 diff：预览 vs 当前 `sing-box.json` 的差异摘要
16. Apply 过程反馈：按钮态 + 步骤进度（后端当前为同步调用，可先做前端计时/分步文案）

**E. 其他页面（按用户优先级逐页推进）**
17. overview 四个菜单复用同一页 → 拆分为真实内容或合并菜单
18. maintenance/ssh、backup 占位页实现或隐藏
19. 表格移动端适配（卡片式降级）

**F. 体验细节**
20. 登录页：密码显隐、Enter 提交、caps lock 提示、错误文案
21. 键盘可达性（Tab 顺序、focus ring）、`prefers-reduced-motion`
22. 深色模式（可选，需先确认产品是否需要）

## 9. 关键文件地图

| 主题 | 文件 |
|---|---|
| API 客户端 / 401 | `web/src/api/http.ts` |
| 认证前端 | `web/src/api/auth.ts`、`views/login/index.vue`、`utils/auth.ts` |
| 对象 CRUD | `web/src/api/objects.ts`、`api/types/objects.ts` |
| 对象页 | `web/src/views/policy/objects/*` |
| 预览页 | `web/src/views/policy/preview/index.vue` |
| 路由/权限 | `web/src/router/routes/async.ts`、`store/modules/user.ts` |
| 布局 | `web/src/layout/**`、`web/src/styles/index.css` |
| 后端鉴权 | `gfc-client/internal/auth/auth.go`、`internal/api/server.go`（authMiddleware） |
| 对象与渲染 | `gfc-client/internal/objects/*`、`internal/render/singbox/singbox.go` |
| 打包/部署 | `deploy/immortalwrt/pack-runtime.sh`、`install-runtime.sh`、`upgrade-runtime.sh`、`package/files/etc/init.d/gfc-api` |
| 设计文档 | `.trae/documents/phase2_objects_and_reconcile_plan.md`、`phase3_admin_console_plan.md` |
