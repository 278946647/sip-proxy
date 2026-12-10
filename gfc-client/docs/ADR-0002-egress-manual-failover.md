# ADR-0002 国际出站主备切换（awg0 ↔ vless·reality）— 纯手动

- **状态**: 已实施并验证（2026-12-09，盒子 192.168.88.186）
- **验收记录**: baseline awg `204/3.17s` → 切 vless（`table 2022 default dev gfctun`）`204/0.86s` → 切回 awg `204/0.66s`；`egress.json` 持久化 `desired=awg`；两类切换事件均已审计；`ensure_policy_table_route` 实测保持 `awg0`，不再静默切走
- **日期**: 2026-12-09
- **关联文档**: `docs/GATEWAY_CORE.md`、`docs/DATAPLANE_CHANGE.md`、ADR-0001
- **提出背景**: 线路菜单改进第 3 项；`故障切换策略组` 与 `代理策略组` 已确认冗余（sing-box 单 outbound 空壳）

---

## 1. 背景与现状事实（2026-12-09 盒子实测，192.168.88.186）

| 项 | 实测值 |
|----|--------|
| `ip rule` | `90: to 103.78.41.15/16 lookup main`；`100: fwmark 0x2023 lookup 2022` |
| `table 2022` | `default dev awg0 scope link`；`103.78.41.15/16 via 192.168.88.1 dev eth0 onlink` |
| `awg0` | UP，最近握手约 38s 前（正常） |
| `gfctun` | UP（sing-box TUN），但 **table 2022 未指向它，当前不承载业务流量** |
| `sing-box` | running，仅一个 `proxy` outbound（vless+reality） |
| `gfc.env` | `GFC_POLICY_TABLE=2022`、`GFC_POLICY_MARK=0x2023`、`GFC_TUN_INTERFACE=gfctun`、`GFC_PROXY_MODE=gateway` |

### 关键问题

1. **切换能力缺失**：国际出站由 `table 2022` 的 default 设备决定，当前写死在 awg0，没有任何运行时切换入口；与用户规划「默认 awg0，UDP 传输异常时切到 vless」不符。
2. **现状是漂移态，不可持续（最高优先级）**：
   - `deploy/lib-policy-routing.sh:271` 与 `deploy/apply-network.sh:457` 的 `ensure_policy_table_route()` **硬编码** `ip -4 route replace default dev "$tun" table "$table"`（tun=gfctun）。
   - 而线上实际是 `default dev awg0`，说明该路由由仓库外手工写入。
   - **后果**：任何一次 `/etc/init.d/gfc-routing restart` 或 `apply-network` 都会把国际流量静默切到 vless，且无告知、无记录、无 UI 感知。这本身就是一次未受控的架构变更。
3. **文档与实现不一致**：`docs/GATEWAY_CORE.md:70` 写 `table 2022: default dev gfctun`，与线上 awg0 不符。
4. **UI 缺失**：无法查看当前实际出站、无法手动切换。
5. **冗余已清理**：`故障切换策略组/切换事件` 展示与 `策略-代理策略组` 菜单已下线（sing-box 不承担主备职责），不应再把切换能力塞回 sing-box 策略组。

---

## 2. 决策

| 编号 | 决策 | 说明 |
|------|------|------|
| D1 | 出站选择是**持久化配置**，不是瞬时命令 | 新增 `/gfc-client/data/egress.json`，字段 `desired: "awg" \| "vless"`，原子写 |
| D2 | 切换在**路由层**执行，单点实现 | `ip -4 route replace default dev <awg0\|gfctun> table 2022`；不触碰 sing-box 策略组、不触碰 nft mark 规则 |
| D3 | **纯手动**，不做自动切换 | 符合硬约束「回退纯手动、不得保留自动切换逻辑、仅保留检测与告警」。Awg 握手龄 / 丢包率只用于展示与告警，不驱动切换。**唯一例外**：同一次手动切换请求内的校验失败自动回滚（见 Q1，已确认） |
| D4 | apply 路径改为**读取期望出站** | `ensure_policy_table_route()` 不再硬编码 gfctun，改为读 `egress.json`；彻底消除「重启即静默切走」 |
| D5 | 切换动作写**审计事件** | 追加 `/gfc-client/data/egress-events.json`（时间、from、to、操作者、结果），替代已删除的空壳切换事件 |
| D6 | 切换前 **preflight 校验**，失败不执行 | 目标接口 UP、目标链路可用、sing-box 运行 + vless 可达（切 vless 时） |

---

## 3. 设计

### 3.1 数据模型

```json
// /gfc-client/data/egress.json
{ "desired": "awg", "updated_at": "2026-12-09T05:20:00Z", "updated_by": "local-ui" }
```

```json
// /gfc-client/data/egress-events.json（保留最近 200 条）
{ "events": [ { "at": "...", "from": "awg", "to": "vless", "ok": true, "detail": "table 2022 default dev gfctun" } ] }
```

### 3.2 状态与执行流

```
用户点击「切换到 vless」
  → POST /api/v1/connectivity/egress/switch {target:"vless"}
  → preflight: gfctun UP && sing-box running && vless 探测 OK
      失败 → 返回 4xx，不改变路由，不写 desired
  → 备份当前: ip route show table 2022（写事件 detail）
  → 执行: ip -4 route replace default dev gfctun table 2022
  → 校验: ip -4 route show table 2022 的 default dev == gfctun（且例外 /32 两条仍在）
  → 写 desired=vless（原子写）+ 追加事件 ok=true
  → 返回 { actual:"vless", desired:"vless", events:[...] }
```

分支：切换失败 → 见 §9 待确认 Q1（是否允许事务性回滚）。

### 3.3 API 契约

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/connectivity/egress` | 返回 `actual`（解析 table 2022）、`desired`（读 egress.json）、`awg_handshake_age_s`、`vless_ok`、`singbox_ok`、`events[]` |
| POST | `/connectivity/egress/switch` | body `{"target":"awg"\|"vless"}`；幂等；写审计 |

只读端点纳入现有 `connectivity/overview` 聚合（新增 `egress` 字段）。

### 3.4 UI

在「多线路与故障切换」页新增一张「**国际出站**」卡片（替换已删除的空壳策略组位置）：

- 当前实际出站（解析 `/connectivity/egress.actual`，徽章 awg0 / vless）
- 期望出站（desired）+ 是否一致（不一致=漂移，橙色提示）
- 健康摘要：awg 握手龄、vless 延迟/丢包（复用 24h 采集数据）
- 「切换到 awg0 / 切换到 vless」按钮，二次确认弹窗，展示影响（国际连接会短暂中断）
- 最近切换事件表（真实事件，非空壳）

### 3.5 文件改动清单（预计）

| 文件 | 改动 |
|------|------|
| `internal/api/connectivity_egress.go` | 新增：读/写 `egress.json`、解析实际出站、preflight、切换、事件 |
| `internal/api/connectivity.go` | overview 增加 `egress` 字段 |
| `internal/api/server.go` | 注册 `GET /connectivity/egress`、`POST /connectivity/egress/switch` |
| `deploy/lib-policy-routing.sh` | `ensure_policy_table_route()` 读 `egress.json` 决定 `dev awg0` 或 `dev gfctun`；缺省 awg |
| `deploy/apply-network.sh` | 同上调用点语义统一（不硬编码 gfctun） |
| `web/src/api/connectivity.ts` | 新增 egress 类型与接口 |
| `web/src/views/connectivity/lines/index.vue` | 新增「国际出站」卡片与切换交互 |
| `docs/GATEWAY_CORE.md` | 修正 `table 2022 default` 描述为「由 egress 配置决定，默认 awg0」（改前需你确认） |

---

## 4. 规范 vs 当前实现 差异表（DATAPLANE_CHANGE 要求）

| 项 | 权威文档/规范 | 当前实现（实测） | 本 ADR 目标 |
|----|---------------|------------------|-------------|
| table 2022 default | `GATEWAY_CORE.md`: `dev gfctun` | `dev awg0`（手工漂移） | 由 `egress.json` 决定，默认 `awg0` |
| 出站持久化 | 无定义 | 无 | `egress.json`，原子写 |
| apply 行为 | 硬编码 gfctun | `lib-policy-routing.sh:271` replace 为 gfctun | 读取期望出站，不覆盖用户选择 |
| 切换能力 | 无 | 无 | 手动 API + UI |
| 切换审计 | 空壳策略组事件（已删） | 无 | `egress-events.json` 真实事件 |
| 自动切换 | 硬约束：禁止 | 无 | 保持无 |

---

## 5. 影响面

| 域 | 影响 | 评估 |
|----|------|------|
| 国内流量 | 走 `main` 表，不经 table 2022 | **无影响** |
| 国际流量 | 切换瞬间（毫秒~秒级）丢包，既有 TCP 连接需重连 | 可接受，UI 需提示 |
| LAN DNS | 不涉及 | 无影响 |
| NAT / nft | 不改 mark、不改 nat、不改 nft 表 | 无影响 |
| 端点直连豁免 | `ip rule pref 90`（节点/控制面 /32）不受影响 | 无影响 |
| 远程隧道 | 走 main 表 | 无影响 |
| sing-box | 仅作为 vless 出站，切换 vless 时 gfctun 需 UP | 需 preflight |
| 配置漂移风险 | 消除「重启静默切走」 | **改善** |

---

## 6. 回滚方案

1. **单命令回滚**：`ip -4 route replace default dev awg0 table 2022`
2. **API 回滚**：`POST /connectivity/egress/switch {"target":"awg"}`
3. **配置回滚**：将 `egress.json` 的 `desired` 改为 `awg`，再 `gfc-routing restart`（apply 按配置恢复）
4. **代码回滚**：本次为新增，不改既有数据面脚本语义（除 `ensure_policy_table_route` 读取配置），旧二进制可直接覆盖恢复原行为

回滚验证：`ip -4 route show table 2022` 首行应为 `default dev awg0`；LAN 客户端国际站点可访问。

---

## 7. 验证步骤（设备命令）

```sh
# 1. 当前实际出站
ip -4 route show table 2022

# 2. 期望出站
cat /gfc-client/data/egress.json

# 3. awg 健康（切换 awg 时）
awg show awg0 latest-handshakes   # 与 date +%s 差值应 < 180s

# 4. vless 前置（切换 vless 时）
ip link show gfctun
pgrep -f sing-box
curl -s --max-time 3 127.0.0.1:9090/version

# 5. 切换后校验
ip -4 route show table 2022 | grep -E '^default dev (awg0|gfctun)'
ip -4 route show table 2022 | grep -c 103.78.41   # 例外路由应仍为 2 条

# 6. 端到端
# LAN 下联 PC 访问国际站点；或 ip -4 route get 1.1.1.1 mark 0x2023

# 7. 持久化生效
/etc/init.d/gfc-routing restart
ip -4 route show table 2022   # 应符合 egress.json.desired
```

API 验证：

```sh
curl -s http://127.0.0.1:8080/api/v1/connectivity/egress
curl -s -XPOST -H 'Content-Type: application/json' \
  -d '{"target":"vless"}' \
  http://127.0.0.1:8080/api/v1/connectivity/egress/switch
```

---

## 8. 风险

| 风险 | 等级 | 缓解 |
|------|------|------|
| 切到 vless 后 sing-box 配置异常 → 国际全断 | 高 | D6 preflight；切换后校验；保留单命令回滚 |
| `ensure_policy_table_route` 改动影响旁路/仅路由模式 | 中 | 保持 `gfc_need_proxy_dataplane` 判定不变，仅替换目标设备来源 |
| egress.json 损坏 | 低 | 原子写 + 解析失败回退 awg |
| 与 `apply-network` 并发切换 | 低 | 文件锁；apply 以文件为准 |
| 手工 `ip route` 再次漂移 | 中 | UI 展示 desired vs actual 不一致告警 |

---

## 9. 已确认决策与待确认项

已确认（2026-12-09）：

- **Q1 事务性回滚：允许**。切换后 10s 内校验失败，在**同一请求内**自动回滚到原出站并报错 + 写审计。定位为单次手动操作的原子性，不是周期性自动切换，不违反「禁止自动切换」硬约束。
- **Q2 默认期望出站：`awg`**（与线上现状一致）。
- **Q3 UI 位置：「多线路与故障切换」页内新增「国际出站」卡片**，不新增菜单。

仍待确认：

- **Q4 是否同步修正 `docs/GATEWAY_CORE.md`** 中 `table 2022: default dev gfctun` 的描述为「由 `egress.json` 决定，默认 awg0」？（按 DATAPLANE_CHANGE 约定，改文档需你明确点头）

### 概念澄清（与用户对齐）

切换 = 仅替换 `table 2022` 的 `default` 路由目标设备，在 `awg0` 与 `gfctun` 之间来回：

| 出站 | 数据路径 |
|------|----------|
| `awg0` | 国际流量 → AWG(UDP) 隧道 → 节点 |
| `gfctun` | 国际流量 → sing-box TUN → `vless+reality` outbound → 节点 :8443 |

不改 `ip rule`、不改 nft 打标/NAT、不改 `main` 表（国内流量）、不改 `table 2022` 的两条端点例外路由、不改 sing-box 配置。切换毫秒级完成，在途国际 TCP 连接会短暂中断需重连。

---

## 10. 不做的事（Out of scope）

- 不做自动故障切换、不做健康驱动切换
- 不改 nft mark / nat / 国内分流逻辑
- 不改 sing-box 配置与策略组
- 不做「多节点同步到 GFC 盒子 + 客户端自助选择」的多线路规划（另立 ADR）
- 不做单节点内 awg/vless 同源细粒度（按应用/域名）选择
