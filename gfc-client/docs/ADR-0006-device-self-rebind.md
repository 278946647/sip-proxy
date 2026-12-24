# ADR-0006 盒子自助换绑（清除激活后保留管控 + 二次刷码）

- **状态**: 已接受（accepted，2026-12-23，生产 e2e 通过）；随 **v2.3.0** 全量固件发布（2026-12-24）
- **日期**: 2026-12-23
- **关联文档**: [PROJECT_CONSTRAINTS.md](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)、[VERSION_AND_RELEASE.md](file:///c:/Users/哈哈/sip-proxy/docs/VERSION_AND_RELEASE.md)、`docs/releases/CHANGELOG.md` v2.3.0
- **提出背景**: 现场需要把已激活的盒子换到另一条线路（同平台或跨平台）。原流程：盒子「清除激活」→ 平台把设备 `binding_revoked_at` 置位 → `/clients/me` 鉴权拒绝 → 盒子 token 失效、心跳停止 → 必须管理员手动在平台重新分配线路才能再用，无法自助二次刷码。用户要求：清除激活后平台不撤销管控，盒子可自助发起「换码通知」释放当前线路绑定，再刷入新码完成换绑。

---

## 1. 背景与现状事实

| 项 | 事实 |
|----|------|
| 设备绑定状态 | `client_device` 行：`line_id`（当前绑定线路，可空）、`binding_revoked_at`（管理员吊销时间戳，可空）、`code_cleared_at`、`device_key`/token |
| 原清除激活行为 | 清除后平台置 `binding_revoked_at` → 盒子 `/clients/me`（token 鉴权）被拒 → 管控中断，无法自助换绑 |
| 盒子激活态 | StateFile 有 token 即 `registered=true`；「换码通知」按钮在 `!code_present && registered` 时可用 |
| 二次刷码入口 | `/clients/activate` 命中 `existing.line_id is None` 分支即绑定新线路；只要 `line_id` 被置空即可重绑 |

---

## 2. 决策

| 编号 | 决策 | 说明 |
|------|------|------|
| D1 | **清除激活 ≠ 吊销管控** | 清除激活后**不**置 `binding_revoked_at`；`/clients/me` 不再因 `binding_revoked_at` 拒绝，盒子保留 token、心跳继续上报 |
| D2 | **新增盒子自助释放端点** `POST /clients/me/release-for-rebind` | token 鉴权；将设备 `line_id`/`binding_revoked_at`/`code_cleared_at` 置空，写 `OperationLog`，幂等；释放后设备进入「可重绑态」，下次 `/clients/activate` 绑定新线路 |
| D3 | **管理员吊销权威不削弱** | `binding_revoked_at` 非空时自助释放返回 **403** 拒绝；吊销是平台权威动作，只能由管理员解除，盒子不得自助取消吊销 |
| D4 | **盒子端** `POST /api/v1/activation/notify-rebind` | 调平台 release-for-rebind，成功后 5s 轮询激活态并自动跳转刷码页；controlplane client 新增 `ReleaseForRebind()` |
| D5 | **清除激活二次确认** | 清除弹窗加「我已知晓清除后果，确认继续」勾选，确认按钮勾选后才可用；access/flash/activate.html 加换码说明提示 |
| D6 | **不改表结构** | 复用 `client_device` 现有列与 `OperationLog`，不新增迁移 |

---

## 3. 设计（换绑时序）

```
盒子清除激活（勾选确认）
  → 平台不撤销管控，盒子保留 token、registered=true
  → 盒子 UI 显示「换码通知」按钮（!code_present && registered）
  → 用户点换码通知 → 盒子 POST /api/v1/activation/notify-rebind
  → 盒子 controlplane 调平台 POST /clients/me/release-for-rebind（token 鉴权）
      ├─ binding_revoked_at 非空 → 403（管理员已吊销，拒绝自助释放）
      └─ 正常 → line_id / binding_revoked_at / code_cleared_at 置空，写 OperationLog，返回 released=true
  → 盒子 5s 轮询激活态 → 自动跳刷码页
  → 用户刷入新线路码 → /clients/activate 命中 line_id is None 分支 → 绑定新线路
```

与 ping 重新认领协作：盒子清除激活后被 ping 重新签发 token，凭该 token 调用 release-for-rebind 通知平台释放原线路；刷入新码后即完成换绑。

---

## 4. 不变量（实现 / 排障 / 后续迭代必须遵守）

1. `binding_revoked_at` 是管理员吊销的**唯一权威标记**；自助释放（D2）与清除激活都**不得**在管理员已吊销时解除它，也不得绕过 403。
2. 释放是**幂等**的：已处于 `line_id=None 且 binding_revoked_at=None` 时返回 `released=false`，不重复写 OperationLog。
3. 释放只清线路绑定（`line_id` 等），**不删设备身份**（`device_key`/token），使二次刷码能在同一设备上完成。
4. `registered` 仅表示 StateFile 有 token，**不等于**已绑定线路；UI 按钮可用性以 `!code_present && registered` 判定。
5. 释放写 `OperationLog`（`action=release_for_rebind`，`username` 前缀 `box:`），保留审计轨迹。

---

## 5. 验收探针

- 盒子清除激活后 `GET /api/v1/activation` 返回 `registered=true`，「换码通知」按钮可用
- 盒子发起换码通知 → 平台 `POST /clients/me/release-for-rebind` 返回 200，线路被释放（`line_id=null`、`binding_revoked_at=null`）
- 已被管理员吊销（`binding_revoked_at` 非空）的设备调用 release-for-rebind → 403，线路不被释放
- 释放后刷入新线路码可正常激活并绑定新线路（二次刷码）
