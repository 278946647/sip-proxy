# P5 实施计划：反向模式（默认直连）+ 默认规则可配

- 状态：**待用户批准（批准前不改任何代码/系统状态）**
- 日期：2026-12-08
- 依据：ADR-0002 §6 P5、D1；前置 P1–P4 已完成并部署验证
- 约束：不自动 commit/push；不裸跑 `network restart`；不写明文密码；交付文件清单 + diff 摘要

---

## 1. 目标

1. 新增持久化的「默认方向」设置，支持：
   - `system`（默认，兼容现状）：沿用 `gfc-routing.sh` 系统分流（split：非 CN 走代理；global：全部代理）。
   - `direct`（**反向模式**）：未命中策略路由的流量默认直连，仅命中 `proxy` 策略的流量走代理。
   - `proxy`：未命中策略的流量全部打标走代理。
2. 「代理模式」页暴露该设置（含反向模式危险提示），保存后一键重新 apply 到数据面。
3. 系统规则视图与 Probe 试算同步反映当前默认方向。
4. 不改 `gfc-routing.sh` 的基础 catch-all；通过 overlay 链尾规则实现，`network restart` 后由 `load_user_overlay` 自动恢复。

---

## 2. 现状（已核实证据）

| 事实 | 位置 |
|---|---|
| prerouting 系统默认在 overlay 之后：`ext_const → TO_CN → catch-all 打标` | [gfc-routing.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L1998-L2004) |
| output 系统默认在 overlay 之后：`meta mark set $MARK; ct mark set meta mark` | [gfc-routing.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L2024-L2029) |
| overlay 链由 apply 生成并 flush/重建；direct=`accept`，proxy=`ct mark set MARK meta mark set ct mark accept` | [apply.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/apply.go#L354-L444) |
| `network restart` 后 `load_user_overlay` 重放 `user-overlay.nft` | [gfc-routing.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L2216-L2236) |
| 默认规则视图硬编码 catch-all → 代理 | [service.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/service.go#L189-L195) |
| Probe 系统默认硬编码 split/global | [probe.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/probe.go#L275-L308) |
| 前端「代理模式」页仅 split/global | [routing/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/routing/index.vue) |
| 组/策略/apply/system-rules API 已注册 | [server.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/server.go#L252-L264) |

**关键语义**：`prerouting_user_overlay` / `output_user_overlay` 在 base 链中位于 bypass_ip / RFC1918 / DNS 等安全轨之后、系统默认之前。因此链尾追加规则只影响「已通过安全轨且未命中任何用户策略」的流量；`accept` 会终止该 hook 的后续系统规则（正是反向模式所需）。

---

## 3. 设计

### 3.1 设置模型

新增文件 `{Paths.Etc}/policy-routing/settings.json`：

```json
{ "default_action": "system" }
```

| 值 | 数据面行为 | UI 文案 |
|---|---|---|
| `system` | 不追加链尾规则；沿用 `gfc-routing.sh`（split/global） | 跟随系统分流（当前行为） |
| `direct` | 两条 overlay 链尾追加 `accept` | 默认直连（反向模式）：仅策略命中的走代理 |
| `proxy` | 两条 overlay 链尾追加 `ct mark set MARK meta mark set ct mark accept` | 默认全部代理 |

- 非法/空值归一化为 `system`，保证向后兼容。
- 选择 `direct` 时前端弹出确认，提示「未命中策略的流量将直连，可能改变现有上网行为」。

### 3.2 后端改动

1. `internal/policyrouting/types.go`
   - 新增 `DefaultActionSystem/Direct/Proxy` 常量与 `Settings` 结构。
   - `Env` 增加 `DefaultAction string`。
   - `SystemRules` 增加 `default_action` 字段。
2. `internal/policyrouting/store.go`
   - `settingsPath()`、`LoadSettings()`、`SaveSettings()`（原子写，复用 `writeJSON`）。
3. `internal/policyrouting/service.go`
   - `GetSettings()` / `PutSettings()`。
   - `Apply` / `Probe` / `SystemRules` 在 `env := s.envFn()` 后注入 `env.DefaultAction = LoadSettings().DefaultAction`。
   - `SystemRules.DefaultRules` 末条根据 `default_action` 动态生成名称/动作（`system` 保持现文案；`direct` → 「默认直连（反向模式）」；`proxy` → 「默认全部代理」）。
4. `internal/policyrouting/probe.go`
   - `systemDefault` 优先判断 `env.DefaultAction`：`direct` 返回直连 hop，`proxy` 返回代理 hop；`system` 走现有 split/global 逻辑。
5. `internal/policyrouting/apply.go`
   - `buildOverlayChainNFT` 在策略循环后追加两条链尾规则：
     - `direct`：`add rule inet gfc prerouting_user_overlay accept` + output 同理；
     - `proxy`：`add rule ... ct mark set <mark> meta mark set ct mark accept`；
     - `system`：不追加。
6. `internal/api/policy_routing.go`
   - `GET /api/v1/policy-routing/settings`、`PUT /api/v1/policy-routing/settings`（LuCI 友好 `ok:false` 风格）。
7. `internal/api/server.go`
   - 注册上述两条路由（与现有 policy-routing 路由同组）。
8. 测试
   - `settings` 归一化（空/非法 → system）。
   - `buildOverlayChainNFT` 三种默认方向尾规则断言（system 无尾规则、direct=accept、proxy=mark）。
   - `systemDefault` 在 direct/proxy 下的返回动作。

### 3.3 前端改动

1. `web/src/api/types/policy-routing.ts`
   - 新增 `PRSettings`；`PRSystemRules` 增加 `default_action`。
2. `web/src/api/policy-routing.ts`
   - `settings()` / `saveSettings(defaultAction)`。
3. `web/src/views/policy/routing/index.vue`
   - 新增独立卡片「默认方向（反向模式）」：三选一 + 说明 + 危险确认。
   - 「保存并应用默认方向」：先 `PUT settings`，再 `POST /policy-routing/apply`，展示 `dataplane_applied` / `dataplane_note`；失败时提示但保留已保存设置。
   - 页面加载时读取 settings。
4. `web/src/views/policy/policy-routing/index.vue`
   - 「系统规则」Tab 只读展示当前 `default_action` 及文案（不新增菜单/路由）。

---

## 4. 文件清单（预估）

**后端**
- `gfc-client/internal/policyrouting/types.go`
- `gfc-client/internal/policyrouting/store.go`
- `gfc-client/internal/policyrouting/service.go`
- `gfc-client/internal/policyrouting/probe.go`
- `gfc-client/internal/policyrouting/apply.go`
- `gfc-client/internal/api/policy_routing.go`
- `gfc-client/internal/api/server.go`
- `gfc-client/internal/policyrouting/apply_test.go`（或新增 `settings_test.go`）

**前端**
- `gfc-client/web/src/api/types/policy-routing.ts`
- `gfc-client/web/src/api/policy-routing.ts`
- `gfc-client/web/src/views/policy/routing/index.vue`
- `gfc-client/web/src/views/policy/policy-routing/index.vue`

**不改**：`deploy/immortalwrt/gfc-routing.sh`、unbound/dnsmasq 配置、`sing-box` 渲染。

---

## 5. 构建与部署

1. 本地打包源码 → `gfc-runtime` 构建机 → `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o /tmp/gfc-p5-gfc-api ./cmd/gfc-api`。
2. 构建机 `go vet ./...` + `go test ./...`。
3. 前端 `npm run build`（vue-tsc 无报错）。
4. scp 二进制与 dist 到盒子；备份 `.p5bak` / `web.bak`；仅 `/etc/init.d/gfc-api restart`，**不触发 network restart**。

---

## 6. 盒子验证

1. `GET /policy-routing/settings` 默认返回 `system`。
2. **反向模式**：`PUT direct` → `POST apply`：
   - `nft list chain inet gfc prerouting_user_overlay` 与 `output_user_overlay` 末尾出现无条件 `accept`；
   - Probe 一个未建组的公网 IP → `action=direct`，命中链显示 system_default 直连；
   - `ip rule show` 仍含 `pref 100 fwmark 0x2023 lookup 2022`，`table 2022` 默认隧道路由存在；
   - LAN 客户端直连访问公网正常；DNS 查询正常（不破坏 P2）。
3. **策略仍生效**：临时建 dst 组（如 `1.1.1.1`）+ `proxy` 策略 → apply → 探针命中 `proxy`；客户端访问该 IP 走隧道（并发 `nft list` 确认命中计数/规则存在），验证后删除临时组与策略。
4. **默认全代理**：`PUT proxy` → apply → 未命中策略的探针返回 `proxy`，尾规则为打标动作。
5. **恢复**：`PUT system` → apply → 链尾规则消失，Probe 非 CN 恢复 `proxy`、CN 恢复 `direct`（split 语义）。
6. 清理所有临时组/策略，确认 `groups.json` / `policies.json` 为空且 `settings.json` 为 `system`。
7. 采集：`nft list chain` 首尾、`ip rule`、`ip route show table 2022`、`dig` 结果。

---

## 7. 回滚

- 设置级：`PUT system` + apply（尾规则移除，恢复现状）。
- 数据面级：`nft -f /gfc-client/data/policy-routing/user-overlay.nft.bak`。
- 二进制级：`/usr/bin/gfc-api.p5bak` 覆盖 + `gfc-api restart`；前端 `web.bak` 还原。
- 全程不 `network restart`。

---

## 8. 风险

| 风险 | 缓解 |
|---|---|
| `direct` 改变默认上网行为 | UI 明确文案 + 二次确认；默认值保持 `system` |
| `accept` 终止系统规则（跳过 TO_CN/ext_const） | 属于反向模式预期语义，文档与系统规则视图标注 |
| 设置已保存但 apply 失败导致数据面与 UI 不一致 | 保存后立即 apply，返回并展示 `dataplane_applied/dataplane_note` |
| `network restart` 丢失 overlay | 无需处理：`load_user_overlay` 重放含尾规则的 `user-overlay.nft` |

---

## 9. 交付

- 完成后输出：改动文件清单、diff 摘要、构建/测试结果、盒子验证证据、回滚点。
- **不执行 git commit / push**。
