# 阶段 A 实施计划：菜单与对象模型收敛

- 状态：**待用户批准（批准前不改任何代码）**
- 日期：2026-12-08
- 范围：仅前端 UI / 路由 / 文案；**不改后端行为、不改数据面、不下线 sing-box 分流**
- 依据：上一轮讨论确定的 A→E 路线中的「阶段 A」

---

## 1. 目标

消除旧 sing-box 平面与新 nft 策略路由平面在 UI 上的混淆，做到：

1. 「策略预览」「数据源」不再作为策略顶级菜单。
2. 「代理模式」改名为「分流模式」，只保留 split/global；P5 的“默认动作”迁到「策略路由」页。
3. 地址对象 / 地址分组 / 应用条目不再暴露「匹配动作」；旧值保留兼容，不清空。
4. 不改变任何现有数据面行为，不删除旧页面代码（仅隐藏入口），确保可回退。

---

## 2. 现状证据

| 事实 | 位置 |
|---|---|
| 策略菜单含 策略总览 / 策略路由 / 对象管理 / 数据源 / 策略预览 / 代理策略组 / 代理模式 / 防火墙策略 | [async.ts](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/router/routes/async.ts#L114-L129) |
| 地址对象表单有「匹配动作」`proxy/direct` | [AddressForm.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/objects/AddressForm.vue#L181-L186) |
| 地址分组表单有「匹配动作」 | [GroupForm.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/objects/GroupForm.vue#L145-L150) |
| 应用条目表单/列表把 `kind` 当动作展示 | [AppForm.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/objects/AppForm.vue#L119-L123)、[objects/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/objects/index.vue#L401-L419) |
| 对象页文案仍是“应用后会合并进 sing-box 路由规则” | [objects/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/objects/index.vue#L253-L258) |
| 策略预览页是旧 objects→sing-box 的展开/冲突/diff/apply | [preview/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/preview/index.vue#L139-L152) |
| 数据源页含 geosite/geoip/国家/原始 四个 Tab，默认 geosite | [data-sources/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/data-sources/index.vue#L8-L25) |
| P5 默认方向卡片目前在「代理模式」页 | [routing/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/routing/index.vue#L16-L89) |
| 策略路由页已有 5 个 Tab 与 apply，可承载默认动作 | [policy-routing/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/policy/policy-routing/index.vue#L14-L38) |
| P5 后端 settings API 已存在 | [policy_routing.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/policy_routing.go) |

---

## 3. 菜单调整（目标态）

```
策略
├─ 策略总览        （本阶段不改内容）
├─ 策略路由        （新增「默认动作」卡片）
├─ 对象管理        （隐藏「匹配动作」）
├─ 代理策略组
├─ 分流模式        （原「代理模式」，仅 split/global）
├─ 防火墙策略
└─ nftables
运维
└─ GeoIP 数据源    （原「数据源」页面迁移/改名）
```

- 移除菜单：`策略预览`、`数据源`。
- 兼容跳转：
  - `/policy/data-sources`、`/policy/geosite`、`/policy/geoip`、`/policy/rule-sets` → `/maintenance/geoip-sources`
  - `/policy/preview` 保留为**隐藏路由**，仍可被对象页按钮打开（sing-box 分流的过渡应用能力），阶段 E 再删除。
- 分流模式路径不变：`/policy/routing`。

---

## 4. 具体改动

### 4.1 路由与菜单 `web/src/router/routes/async.ts`
1. `Policy` 菜单：
   - 删除 `summary` 之外的 `preview`、`data-sources` 可见项（`preview` 标记 `hidden: true`；`data-sources` 改为 redirect + hidden）。
   - `routing` 的 `meta.title` 改为「分流模式」。
   - `geosite/geoip/rule-sets` 的 redirect 目标改为 `/maintenance/geoip-sources`。
2. `Maintenance` 菜单新增：
   ```ts
   { path: 'geoip-sources', name: 'MaintenanceGeoipSources',
     component: PolicyDataSourcesPage,
     meta: { title: 'GeoIP 数据源', auths: ['policy:rules:read'] } }
   ```
3. 移除不再使用的 import（如 `PolicyRuleSetsPage` 若仅被 redirect 使用）。

### 4.2 数据源页 `views/policy/data-sources/index.vue`
1. 标题改为「GeoIP 数据源」，说明改为：
   - 国家库用于 nft 策略路由（按国家物化 CIDR）；
   - GeoSite/GeoIP/原始响应为 sing-box 过渡数据，阶段 E 下线。
2. 默认 Tab 从 `geosite` 改为 `country`（突出 nft 用途）。
3. Tab 文案加“（旧版过渡）”后缀（geosite/geoip/raw）。
4. 功能逻辑不变。

### 4.3 策略路由页 `views/policy/policy-routing/index.vue`
1. 在页头下、Tab 上方新增「默认动作」卡片：
   - 下拉：`system` 跟随系统分流 / `direct` 默认直连（反向模式）/ `proxy` 默认全部代理。
   - 按钮「保存并应用」：`saveSettings` → `applyToDataplane()`。
   - `direct` 二次确认；展示成功/失败信息。
2. 复用现有 `system.default_action` 初始化；保存成功后刷新系统规则。
3. 系统规则 Tab 中已有的「默认方向」展示保留。

### 4.4 分流模式页 `views/policy/routing/index.vue`
1. 页面标题/说明改为「分流模式（split/global）」。
2. **移除 P5 默认方向卡片与相关脚本**（settings 读取、保存、确认、样式），恢复为只管理 split/global。
3. 保留原始 `/routing` 响应调试块。

### 4.5 对象管理
1. `AddressForm.vue`：删除「匹配动作」表单项；`form.action` 继续从旧数据初始化并随 payload 提交，**不清空旧值**。
2. `GroupForm.vue`：同上。
3. `AppForm.vue`：删除「动作」表单项；`form.kind` 继续保留并提交。
4. `objects/index.vue`：
   - 删除应用条目列表的「动作」列（及不再使用的 `actionLabel`）。
   - 页头文案改为：对象供策略路由 / 防火墙引用；旧版 sing-box 应用仅作过渡。
   - 「前往策略预览」按钮文案改为「应用对象到数据面（旧版过渡）」，仍指向隐藏的 `/policy/preview`。

### 4.6 后端
- **不改代码**。`objects` 的 `Action` 字段保留兼容；策略路由 settings API 复用 P5 实现。
- 因此本阶段**不重新构建/部署后端二进制**。

---

## 5. 明确不做（留给后续阶段）

- 不做“国家选择器 + 自动物化”对象 UX（阶段 B）。
- 不做统一策略总览 / 颜色 / 优先级 / 命中（阶段 C）。
- 不做自定义隧道 / ip rule→table 自动化（阶段 D）。
- 不下线 sing-box 分流规则（阶段 E）。
- 不删除旧页面文件（仅隐藏入口），保留回退能力。

---

## 6. 验证

1. 前端 `npm run typecheck`、`npm run build` 通过。
2. 部署前端 dist 后：
   - 策略菜单不再出现「策略预览」「数据源」；运维出现「GeoIP 数据源」。
   - 「代理模式」显示为「分流模式」，页面只有 split/global。
   - `/policy/data-sources`、`/policy/geosite`、`/policy/geoip`、`/policy/rule-sets` 正确跳转到 `/maintenance/geoip-sources`。
   - 地址对象 / 地址分组 / 应用条目表单无「动作」字段；编辑旧对象保存后，API 返回的旧 `action/kind` 未被清空。
   - 策略路由页「默认动作」：读取为 system；切 direct 并应用后，`nft list chain` 两条 overlay 链尾出现 `accept`；切回 system 后消失。
   - 浏览器控制台无报错。
3. 不触发 `network restart`。

---

## 7. 部署与回滚

- 仅替换前端：盒子 `/gfc-client/app/web` → `web.stageA.bak`，解压新 dist；`/etc/init.d/gfc-api restart`（不触发 network restart）。
- 回滚：恢复 `web.stageA.bak`；后端二进制不变，无需回滚。

---

## 8. 风险

| 风险 | 缓解 |
|---|---|
| 隐藏对象动作后，用户误以为新对象在 sing-box 中一定直连 | 页头/表单文案标明“旧版过渡”；策略动作统一在策略路由配置 |
| 删除策略预览入口导致旧对象无法应用 | 保留隐藏路由 + 对象页过渡按钮 |
| 数据源位置变化导致旧书签失效 | 全部旧路径 301/前端 redirect 到新路径 |
| 默认动作迁移后保存不生效 | 保存后立即 apply，并展示 `dataplane_applied/note` |
