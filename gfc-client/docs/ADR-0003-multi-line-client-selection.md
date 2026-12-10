# ADR-0003 多线路接入与终端自助选择

- **状态**: 已定稿 · **排入后续开发计划，暂不开发**（2026-12-09 确认）
- **日期**: 2026-12-09
- **前置**: ADR-0002（国际出站主备，已实施）
- **核心需求**: 控制平台按需下发多个节点 → 盒子建立多条 AWG 隧道 → LAN 终端自助选择线路
- **已确认前提**: ① 客户端 = 终端自助门户；② 粒度 = 按设备源 IP；③ 节点由平台受控下发（不全量）；④ 首期仅 AWG 多线；⑤ 切换清 conntrack；⑥ 门户独立路径 `/line`；⑦ 本期不做网段默认线路

---

## 1. 背景与现有能力

| 能力 | 现状 | 结论 |
|------|------|------|
| 平台节点下发 | 设备绑定单一 `line_id`，bundle 仅 `payload.node` 一个节点 | 需平台侧扩展为节点集合 |
| 系统隧道 | `sys_proxy` = `awg0`，只读占用 `mark 0x2023 / table 2022 / pref 100` | 作为「默认线路」保留 |
| 自定义隧道 | `internal/tunnels` 已支持多条 WG/AWG，独立 `mark 0x2024+ / table 2023+ / pref 150+`，写 UCI + `tunnels.json` | **可直接复用作多线路载体** |
| 打标分流 | 统一对 LAN 转发打 `0x2023` → table 2022 | 需新增「按源设备打不同 mark」的 nft 链 |
| 出站切换 | ADR-0002 已实现 awg0 ↔ vless 手动切换 | 未绑定设备沿用此默认出站 |
| 健 | 每节点 24h 丢包/延迟采集 | 复用于线路可用性标注 |

**关键结论**：多出口的底层机制（mark/table/pref 分配、UCI 隧道、策略路由）已经存在，本 ADR 新增的是「节点集合下发 + 设备→线路绑定引擎 + 自助门户」这一层。

---

## 2. 目标 / 非目标

**目标**
1. 平台可对单个设备下发 0..N 个可选节点（受控子集，不全量）。
2. 盒子为每个下发节点建立一条独立 AWG 隧道与路由表。
3. LAN 终端通过内网门户自助选择线路，绑定到本设备。
4. 未绑定/绑定失效的设备自动回落系统默认出站（ADR-0002）。
5. 线路健康状态在门户与后台可见，不可用线路禁止新绑定。

**非目标（本期不做）**
- 不做 vless 多线路（首期仅 AWG）
- 不做按域名/应用维度的线路选择
- 不做跨节点自动负载均衡/自动故障切换（沿用「纯手动 + 检测告警」硬约束）
- 不做公网远程自助（门户仅 LAN）
- 不做网段/VLAN 级默认线路（仅单设备绑定 + 未绑定走默认）

**硬约束（不可妥协）**
- 节点的可见性与下发性**完全由控制平台决定**：平台选择下发哪些节点、下发几条线路，盒子只接收并使用该受控子集。
- 盒子**不得**通过任何接口全量拉取平台节点/线路列表，也不得在 UI 中展示未下发的节点。
- 盒子侧任何"刷新/重试/兜底"逻辑都不得绕过平台下发范围去发现节点。
- 未下发即不可见、不可建隧道、不可绑定。

---

## 3. 决策

| 编号 | 决策 | 理由 |
|------|------|------|
| D1 | 平台在 bundle 中新增 `available_nodes[]`，盒子只对其中节点建隧道 | 符合「平台受控下发、节约设备性能」；与现有 bundle 机制同源 |
| D2 | 每个节点映射为一条 `tunnels` 记录（`source=platform`），复用 mark/table/pref 分配器 | 不新造一套隧道模型；删除/回滚沿用现成的引用保护 |
| D3 | `awg0` 保持系统默认线路；平台节点按 `awg1..awgN` 命名 | 避免侵占 `sys_proxy` 的保留资源 |
| D4 | 绑定主键 = **MAC**，运行态由 ARP 解析为 IP 写入 nft set | DHCP 换 IP 不丢绑定；离线设备绑定保留待生效 |
| D5 | 打标链：`ip saddr @line_<id> → mark <该线路 mark>`，未命中回落 `0x2023` | 复用现有 ip rule/table 体系，改动集中在一条 nft 链 |
| D6 | 门户以服务端 `RemoteAddr` 判定设备，**不接受客户端上传 IP** | 防止冒用他人 IP 改绑 |
| D7 | 绑定持久化到 `/gfc-client/data/line-bindings.json`，原子写 | 重启/重下发可恢复；与 health/egress 同风格 |
| D8 | 线路不可用（隧道 DOWN 或健康失败）时：门户禁止新绑定，已绑定设备自动回落默认出站并标注 | 不黑洞、不自动切换线路 |
| D9 | 变更全部审计到 `line-events.json`（谁、从哪条线到哪条线、来源 IP/MAC、结果） | 可追溯 |
| D10 | 绑定切换后清除该设备 conntrack | 新线路立即生效，避免旧连接残留走旧线路 |
| D11 | 门户固定独立路径 `/line` | 不侵入主控制台导航，便于终端用户直达 |

---

## 4. 架构设计

### 4.1 数据模型

**平台下发（bundle.payload 扩展示例）**
```json
{
  "node": { "id": "1", "name": "hk-node-5", "address": "103.78.41.15", "port": 8443 },
  "available_nodes": [
    { "id": "1", "name": "hk-node-5", "address": "103.78.41.15", "awg_port": 51820, "public_key": "...", "allowed_ips": ["10.66.1.2/32"], "awg": { "jc": 4 } },
    { "id": "2", "name": "sg-node-1", "address": "103.78.50.20", "awg_port": 51820, "public_key": "...", "allowed_ips": ["10.66.1.3/32"], "awg": {} }
  ],
  "default_node_id": "1"
}
```
> 私钥/PSK 仍走现有安全通道，不落 `tunnels.json`（沿用现状）。

**盒子绑定文件**
```json
// /gfc-client/data/line-bindings.json
{ "bindings": [
  { "mac": "aa:bb:cc:dd:ee:01", "ip": "192.168.68.23", "node_id": "2",
    "tunnel_id": "tun_xxx", "updated_at": "2026-12-09T06:00:00Z", "updated_by": "portal" }
] }
```

### 4.2 数据流

```
LAN 终端 (192.168.68.23, MAC aa:..:01)
  → 门户选择「sg-node-1」
  → POST /line/bind  (服务端取 RemoteAddr → 反查 MAC → 校验节点可用)
  → 写 line-bindings.json + 刷新 nft set line_sg
  → 终端后续国际流量：
      nft mangle: ip saddr @line_sg → mark 0x2025
      ip rule: fwmark 0x2025 → table 2023
      table 2023: default dev awg1
  → 节点 sg-node-1
未绑定设备：
      nft mangle 默认 → 0x2023 → table 2022 → 默认出站（ADR-0002：awg0 或 vless）
```

### 4.3 nft 打标链（示意）

```nft
table inet gfc_line_mangle {
  set line_sg { type ipv4_addr; }
  chain prerouting {
    type filter hook prerouting priority mangle - 5; policy accept;
    ip saddr @line_sg meta mark set 0x2025 return
    # 其余继续走既有 0x2023 默认打标
  }
}
```
> 需与现有 `gfc`/`gfc_client_mangle` 表共存，避免重复打标与优先序冲突（实施前先出 nft 差异表）。

### 4.4 API 契约（盒子侧）

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/connectivity/lines` | 下发节点 + 隧道状态 + 健康 + 当前绑定数 |
| GET | `/connectivity/bindings` | 绑定列表（管理视图） |
| POST | `/line/bind` | 门户用：`{"node_id":"2"}`；服务端自取源 IP/MAC |
| DELETE | `/line/bind` | 门户用：解除本设备绑定（回落默认） |
| POST | `/connectivity/bindings` | 管理员改绑：`{"mac":"...","node_id":"1"}` |
| DELETE | `/connectivity/bindings/:mac` | 管理员解绑 |

### 4.5 UI

1. **终端门户**（LAN 内，`/line`）：显示本机 IP/MAC、可选线路卡片（含延迟/丢包/可用性）、当前线路、一键切换。
2. **后台**：在「多线路与故障切换」页新增「线路绑定」区（设备→线路列表、管理员改绑、解绑、审计）。
3. **线路总览**：补充每条线路的隧道状态、绑定设备数、近 24h 丢包/延迟。

---

## 5. 跨端依赖（最大风险）

| 端 | 改动 | 阻塞关系 |
|----|------|----------|
| 控制平台 | 新增「设备可用节点」配置与下发；bundle 增加 `available_nodes[]` | **阻塞盒子侧联调**（可先用静态 bundle 注入验证） |
| 控制平台 | 节点 AWG 参数（公钥、allowed_ips、awg 混淆参数）按节点下发 | 阻塞多隧道建立 |
| 盒子 | 隧道批量渲染、绑定引擎、门户、nft 链、审计 | 本 ADR 主体 |

建议分期：
- **P1 盒子侧**：多隧道预建 + 绑定引擎 + 门户 + API（用静态 bundle 注入 2 个节点验证）
- **P2 平台侧**：节点选择与下发
- **P3 观测**：每线路流量与健康看板

---

## 6. 规范 vs 当前实现 差异表

| 项 | 当前实现 | 目标 |
|----|----------|------|
| 节点下发 | 单 `payload.node` | `available_nodes[]` 集合，平台受控 |
| 隧道数量 | 1 条系统 `awg0` | N 条平台隧道 `awg1..N` |
| 打标 | 统一 `0x2023` | 按源 IP 差异化 mark，未命中回落 `0x2023` |
| 设备选线 | 无 | MAC 绑定 + LAN 门户 |
| 绑定持久化 | 无 | `line-bindings.json` |
| 审计 | 无 | `line-events.json` |
| 线路不可用处理 | 无 | 禁止新绑定；已绑定回落默认并标注 |

---

## 7. 影响面

| 域 | 影响 | 评估 |
|----|------|------|
| 国内流量 | 仍走 `main` 表 | 无影响 |
| 国际流量（未绑定） | 走 table 2022 默认出站 | 不变 |
| 国际流量（已绑定） | 走对应线路 table | 新增，按设备隔离 |
| nft | 新增一条 mangle 链/表 | 需与既有表共存验证 |
| DHCP/DNS | 建议为绑定设备配静态租约（IP 稳定）；DNS 不变 | 低 |
| 设备性能 | N 条 AWG 常驻握手 | 平台控制 N（建议 ≤3） |
| 远程运维 | 门户仅 LAN；管理接口沿用现有鉴权 | 低 |
| 平台 | 新配置面与下发字段 | 中 |

---

## 8. 回滚方案

1. **单设备**：门户/后台「解除绑定」→ 回落默认出站，`line-bindings.json` 删除该条。
2. **全量**：清空 `line-bindings.json` + 删除 `gfc_line_mangle` nft 表 → 全部回落 `0x2023/table 2022`。
3. **隧道**：平台取消 `available_nodes` → 盒子删除对应平台隧道（复用现有引用保护，被绑定引用时先解绑）。
4. **代码**：本期为新增模块与新增 nft 表，不改变既有分流语义，可直接回退二进制。

---

## 9. 验证步骤

```sh
# 1. 下发节点与隧道
cat /gfc-client/data/tunnels/tunnels.json
ip -br link show | grep -E 'awg[0-9]+'

# 2. 每线路路由表
for t in 2022 2023 2024; do echo "table $t"; ip -4 route show table $t; done

# 3. 绑定与 nft set
cat /gfc-client/data/line-bindings.json
nft list set inet gfc_line_mangle line_sg

# 4. 端到端（从绑定设备）
#    终端访问门户选择线路 → 国际站点可达；抓 conntrack 确认 mark 为该线路
conntrack -L 2>/dev/null | grep 192.168.68.23

# 5. 回落
#    解绑后确认该设备 mark 回到 0x2023

# 6. 重启恢复
/etc/init.d/gfc-api restart
#    绑定与 nft set 应自动恢复
```

---

## 10. 风险

| 风险 | 等级 | 缓解 |
|------|------|------|
| 平台字段未就绪导致无法联调 | 高 | P1 用静态 bundle 注入先行验证；平台侧并行开发 |
| nft 与既有表冲突/重复打标 | 高 | 实施前出 nft 差异表；priority 明确；灰度单设备 |
| 设备 MAC/IP 漂移 | 中 | 以 MAC 为主键 + ARP 解析；建议 DHCP 静态租约 |
| 门户被内网冒用 | 中 | 服务端取 RemoteAddr；仅允许改本机；审计 |
| 多隧道占用设备性能 | 中 | 平台限制下发数量（建议 ≤3）；只建 enabled 节点 |
| 隧道私钥/PSK 泄露 | 高 | 沿用现状不落 JSON；仅写 UCI；日志脱敏 |
| 绑定线路失效导致断网 | 中 | 健康检测 + 自动回落默认出站 + 门户标注 |

---

## 11. 已确认决策（2026-12-09 全部敲定）

| 编号 | 问题 | 结论 |
|------|------|------|
| Q1 | 平台依赖节奏 | 先盒子侧，静态 bundle 注入 2 个节点验证，再对接平台 `available_nodes` |
| Q2 | 未绑定设备默认出口 | 沿用 ADR-0002 默认（awg0，可切 vless），不引入 `default_node_id` |
| Q3 | 切换是否清 conntrack | **是**：切换后清除该设备 conntrack，避免旧连接残留走旧线路 |
| Q4 | 门户入口 | **独立路径 `/line`**，不侵入主控制台导航 |
| Q5 | 线路上限 | 单设备最多 **3 条**，平台下发超出则拒绝 |
| Q6 | 网段默认线路 | **本期不做**，仅单设备绑定 + 未绑定走默认 |

---

## 12. Out of scope

- vless 多线路 / 混合协议
- 自动负载均衡与自动故障切换
- 按域名/应用选线
- 公网远程门户
- 跨平台节点同步协议重构（沿用现有 bundle 拉取）

---

## 13. 后续开发计划（本 ADR 暂缓，不排入当前迭代）

> 2026-12-09 决定：本 ADR 定稿后**暂不开发**，作为后续计划储备。恢复开发需重新确认。

| 阶段 | 范围 | 状态 |
|------|------|------|
| P1 盒子侧 | 多隧道预建（awg1..N）、绑定引擎（MAC + ARP → nft set）、`/line` 门户、管理 API、conntrack 清理、审计 | 未开始 |
| P2 平台侧 | `available_nodes[]` 受控下发 + 平台配置 UI | 未开始 |
| P3 观测 | 每条线路流量与健康看板 | 未开始 |

**恢复开发前置条件**
1. 用户明确指令恢复本 ADR；
2. 开工前先提交 nft 差异表（`gfc_line_mangle` 与现有 `gfc` / `gfc_client_mangle` 的 priority、重复打标处理）；
3. 确认平台侧 `available_nodes` 字段契约；
4. 静态 bundle 注入方案二次确认。
