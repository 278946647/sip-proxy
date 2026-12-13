# ADR-0004 设备多出口（主出口 + 分流出口）

- **状态**: 已确认 · 进入开发计划（2026-12-13 确认，不做 POC，直接按阶段推进）
- **日期**: 2026-12-13
- **前置**: ADR-0002（国际出站手动切换，已实施）、ADR-0003（多线路接入，已定稿暂缓）
- **核心需求**: 一个盒子除主出口外，可再绑定 1..N 条「分流出口」线路（如越南本地出口），由门店/客户在盒子后台用策略路由把指定站点/网段指向该出口
- **适用范围**: 控制平台（platform）+ 盒子客户端（gfc-client）

---

## 1. 背景与现有能力

### 1.1 业务场景

客户主出口需要香港，但部分资源（越南本地站点、本地支付、本地流媒体）只有越南本地 IP 才能访问。诉求：**同一个盒子同时具备「默认走香港」和「指定站点走越南」两条出口**，分流规则由门店按业务自行维护。

### 1.2 现有能力盘点

| 能力 | 现状 | 结论 |
|------|------|------|
| 平台设备 ↔ 线路 | `ClientDevice.line_id` 唯一、`Line.client_device` 为 `uselist=False`，严格 1:1 | 需扩展为「设备 1..N 出口」 |
| 平台配置下发 | payload 仅含单个 `node` / `vless` / `awg`，`iface` 硬编码 `awg0` | 需新增分流出口字段 |
| 盒子系统隧道 | `sys_proxy = awg0`，只读占用 `mark 0x2023 / table 2022 / pref 100` | 主出口保持不动 |
| 盒子自定义隧道 | `internal/tunnels` 支持多条 WG/AWG/GRE，独立 `mark 0x2024+ / table 2023+ / pref 150+`，UCI + `tunnels.json` 持久化 | **直接作为分流出口载体** |
| 盒子策略路由 | `internal/policyrouting` 支持 `src_cidr / dst_cidr / domain / geoip(国家) / app` 匹配，动作含 `tunnel(tunnel_id)` | **无需新增数据面能力** |
| 平台配置重放 | 仅跟踪 `sing-box.json / unbound.conf / config_bundle` 三个文件 | 不会覆盖 `tunnels.json` / 策略文件，本地策略可安全留存 |
| 平台对象下发 | 平台 address objects 已可 mirror 到盒子 policyrouting（`Source=platform`） | 本期不使用；规则由门店本地维护 |
| DNS | 盒子 unbound 已支持手动指定域名的解析服务器 | 平台不做 DNS 下发 |

**关键结论**：数据面（多隧道 + 目的分流 + 资源分配器）已具备，本期新增的是「平台侧设备多出口模型 + 分流出口下发契约 + 盒子侧平台托管隧道 reconcile」这一层。

---

## 2. 目标 / 非目标

### 目标

1. 平台可将 1..N 条线路绑定为某设备的「分流出口」，与主出口并存。
2. 平台通过现有 config bundle 下发分流出口的隧道参数，盒子自动建立 `awg1..N` 隧道，无需人工抄参数。
3. 门店/客户在盒子后台用现有策略路由把域名/网段/国家组指向分流出口。
4. 平台可展示每个出口的隧道状态、流量、健康，并对异常独立告警。
5. 平台解绑分流出口时，不破坏门店已配置的策略（引用保护 + orphan 语义）。

### 非目标（本期不做）

- 不做分流规则（domain/geoip → 出口）的平台下发，规则完全由门店在盒子后台维护。
- 不做自动故障切换、负载均衡、出口优先级漂移。
- 不做 VLESS 多出口（首期仅 `transport=awg`）。
- 不做终端自助选线（ADR-0003 范畴，本期不恢复）。
- 不做 IPv6 多出口。
- 不做 DNS 分流下发（盒子本地 unbound 自行配置）。

### 硬约束

1. **主出口语义不变**：`awg0`（或 reality 的 `gfctun`）仍是系统默认出口，所有未命中策略的流量继续走主出口。
2. **分流出口只由平台下发**：盒子不得自行发现节点、不得接受未下发线路建立分流隧道。
3. **规则不落平台**：平台只保证隧道可用与身份正确，不解析、不存储、不下发策略规则。
4. **故障不黑洞**：分流隧道不可用时，命中策略的流量沿用盒子的既有行为（回落默认出口或失败），平台不做自动改道。

---

## 3. 决策

| 编号 | 决策 | 理由 |
|------|------|------|
| D1 | 新增 `device_egress` 表表达「设备 1..N 出口」，`line_id` 仍保持唯一 | 一条线路仍只服务一个盒子，避免出现共享出口的资源与计费歧义 |
| D2 | `ClientDevice.line_id` 继续作为「主出口」指针保留 | 心跳、反向 SSH、既有告警等大量逻辑依赖它，避免全量重构 |
| D3 | 下发字段用 `secondary_egresses[]`，**只描述分流出口**；主出口继续走顶层 `node/vless/awg` | 不重复表达主出口，天然向后兼容；未来与 ADR-0003 合并时再统一为 `egresses[]` |
| D4 | **`iface / mark / table / pref` 由盒子分配器决定，平台不下发** | 盒子可能已有手工隧道，平台预分配易冲突；平台只认 `platform_ref ↔ lineId` |
| D5 | 分流隧道 `id = "pline-<lineId>"`，`source = platform`，按 `platform_ref` 做 reconcile | ID 可推导、幂等，重启/重下发可恢复 |
| D6 | 单设备出口总数 **≤ 5**（含主出口，即分流出口 ≤ 4） | 盒子性能与运维复杂度可控 |
| D7 | 出口**线路**必须互不相同；**允许同一转发节点承载多条分流线路** | 节点区分出口的依据是每条线路的 tunnel inner IP，而不是节点本身：一个马来西亚转发节点挂越南/泰国等多条 SOCKS 线路是主要场景；同一线路仍禁止被重复绑定或跨设备共享 |
| D8 | 解绑时若隧道仍被本地策略引用：**保留隧道 + 标记 orphan + 禁止再次新建同 `platform_ref`** | 防止门店策略瞬间指向不存在的隧道导致断网；也避免 orphan 未清理时重复建同名隧道 |
| D9 | DNS 沿用主 DNS 逻辑；需要按域名指定解析服务器的场景由门店在盒子 unbound 手动配置，平台不下发 | 盒子已具备该能力，平台强推会引入不必要的耦合 |
| D10 | 首期仅支持 `transport = awg` 的分流出口 | `awg1..N` 复用现有自定义隧道与分配器；VLESS 多出口复杂度高，后续单独立项 |
| D11 | 分流出口流量**按线路独立计量**（暂定口径） | 与现有 `FlowStat(line_id, iface)` 结构一致；客户合并计费需求出现时再复议 |
| D12 | 不做 POC，直接按「平台 → 盒子 → 观测」三阶段推进 | 数据面已具备，POC 收益低 |

---

## 4. 架构设计

### 4.1 数据模型（平台侧）

```sql
-- 新增表
CREATE TABLE device_egress (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  device_id   INTEGER NOT NULL REFERENCES client_devices(id) ON DELETE CASCADE,
  line_id     INTEGER NOT NULL REFERENCES lines(id) ON DELETE RESTRICT,
  role        VARCHAR(16) NOT NULL DEFAULT 'secondary',   -- primary | secondary
  label       VARCHAR(64),                                -- 展示名，如「越南出口」
  is_enabled  BOOLEAN NOT NULL DEFAULT 1,
  created_by  VARCHAR(64) NOT NULL,
  created_at  DATETIME NOT NULL,
  CONSTRAINT uq_device_egress_line UNIQUE (line_id)
);
CREATE INDEX idx_device_egress_device ON device_egress (device_id);
```

- `ClientDevice.line_id` 保持为「主出口」，绑定/解绑主出口时同步维护一条 `role=primary` 的 `device_egress` 记录（便于统一查询与展示）。
- 分流出口即 `role=secondary` 的记录；`label` 由管理员填写，默认取线路名。
- 建表通过 `Base.metadata.create_all` 自动完成，无需手写 ALTER。

### 4.2 下发契约（config bundle payload 扩展）

```json
{
  "deviceId": 12,
  "lineId": 7,
  "transport": "awg",
  "node": { "id": 1, "name": "hk-node-5", "address": "103.78.41.15", "port": 51820 },
  "awg": { "iface": "awg0", "innerIp": "10.66.1.2", "endpoint": "103.78.41.15:51820" },
  "configSchemaVersion": 2,
  "secondary_egresses": [
    {
      "lineId": 37,
      "platformRef": "pline-37",
      "label": "越南出口",
      "transport": "awg",
      "bandwidthMbps": 20,
      "node": {
        "id": 9,
        "name": "vn-node-1",
        "address": "203.0.113.10",
        "port": 51820
      },
      "awg": {
        "innerIp": "10.66.9.14",
        "endpoint": "203.0.113.10:51820",
        "privateKey": "<box private key>",
        "serverPublicKey": "<node public key>",
        "presharedKey": "<psk or null>",
        "paramsVersion": 1,
        "obfuscation": { "jc": 4, "jmin": 40, "jmax": 70 },
        "checksum": "<awg params checksum>",
        "mtu": 1280,
        "persistentKeepalive": 25
      }
    }
  ]
}
```

约定：

1. 分流条目**不携带 `iface / mark / table / pref`**，由盒子分配器赋值并在心跳中回报（D4）。
2. 分流条目**不携带 `outbound`（SOCKS）字段**：出口落地由该线路所在转发节点按 `line.socks_profile` 完成，盒子只负责建隧道。
3. 多个分流条目**可以指向同一转发节点**（D7）：每条线路各自持有独立的 `awg.innerIp`，节点按该 inner IP 选择 SOCKS 出口，盒子按 `awgN + SNAT` 区分，互不冲突。
4. 私钥/PSK 只出现在下发通道与盒子 UCI，不写入 `tunnels.json`（沿用现状）。
5. `configSchemaVersion` 递增；老固件忽略未知字段，仅按顶层主出口工作（降级安全）。
6. `secondary_egresses` 字段缺省或为空数组都表示「无分流出口」，盒子按 D8 处理存量隧道（删除或 orphan）；平台仅在存在分流条目时才下发该字段，避免无分流设备的 payload 变化触发多余重下发。

### 4.3 盒子侧 reconcile

| 场景 | 行为 |
|------|------|
| 新增 `pline-<id>` | 用分配器取 `awgN / mark / table / pref`，写 UCI + `tunnels.json`（`source=platform`），仅 reload 该隧道 |
| 参数变更（同 `platformRef`） | 原地更新 peer/awg 参数，reload，不重建 iface |
| 下发集合中已不存在该 `platformRef` | 若无策略引用 → 删除隧道并释放资源；若有引用 → 保持 `enabled=true` 并标记 `orphan`，保留资源，上报平台（禁用会让 `policyrouting` 校验拒绝整份策略集，反而阻断后续 apply，故只标记不停用） |
| orphan 存在时收到同 `platformRef` 的新下发 | **拒绝重建**，回报冲突（D8）；需门店先删除相关策略或管理员执行「强制清理 orphan」 |
| 隧道握手失败 | 保持配置，标记 `down`，上报状态；策略命中流量按既有语义回落默认出口 |
| 平台删除线路 | 等同于「下发集合移除」，走上面的 orphan/删除分支 |

实现要点：

- 复用 `internal/tunnels` 的分配器与引用保护，不新造隧道模型。
- 采用 `tunnel_id = pline-<lineId>`，避免与用户手工隧道（`tun_xxx`）混淆。
- reconcile 只影响 `source=platform` 的隧道，**不得触碰用户手工隧道**。
- 隧道增删不触发整机重启，只 reload 相关网络配置；`sing-box` / `unbound` 不重启。

### 4.4 心跳上报扩展

盒子在心跳中回报出口运行态，供平台展示与告警：

```json
{
  "egresses": [
    { "platformRef": "pline-37", "iface": "awg1", "status": "up",
      "lastHandshake": 1734076800, "orphan": false,
      "mark": "0x2024", "table": "2023", "pref": 150,
      "rxBytes": 123456, "txBytes": 654321 }
  ]
}
```

平台侧用途：

1. 设备详情「出口」区块展示隧道状态与最后握手时间。
2. 建立 `iface → line_id` 映射，把 `FlowStat` 的分流流量归集到对应线路（D11）。
3. `orphan=true` 时在平台显著提示，并可用于后续告警类型 `egress_orphan`。

### 4.5 平台 API 契约

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/admin/client-devices/{id}/egresses` | 出口列表（含主出口），附带隧道运行态与 orphan 标记 |
| POST | `/admin/client-devices/{id}/egresses` | 绑定分流出口：`{line_id, label?}`；成功即 bump config 版本 |
| PATCH | `/admin/client-devices/{id}/egresses/{egress_id}` | 修改 `label` / `is_enabled` |
| DELETE | `/admin/client-devices/{id}/egresses/{egress_id}` | 解绑；若对应隧道被引用，返回 `orphan=true` 并保留记录为 disabled |
| POST | `/admin/client-devices/{id}/egresses/{egress_id}/force-clean` | 管理员强制清理 orphan（盒子侧删除隧道） |

绑定校验（POST）：

1. 线路存在且 `is_enabled`；
2. 线路 `transport=awg`；
3. 线路 `line_type=client`（节点按 peer inner IP 选择该线路的 SOCKS 出口，forward 类型不走该路径）；
4. 线路未被任何设备占用（`uq_device_egress_line`）；
5. 该设备出口总数 `< 5`（D6）；
6. 线路与设备现有出口线路不重复；**允许与主出口或其他分流出口共用同一节点**（D7）；
7. 设备固件版本满足 `minFirmwareVersion`（不足返回 400 + 升级提示）；
8. 线路已有 active 的 AWG peer（节点侧资源池可分配 inner IP）。

所有变更写操作日志（`egress_bind` / `egress_unbind` / `egress_force_clean`），并 bump `ConfigBundle.version` 触发设备拉取。

### 4.6 UI

**平台侧**
1. 设备详情页新增「出口」区块：主出口 + 分流出口列表（国家、节点、带宽、SOCKS、隧道状态、最后握手、orphan 标记）。
2. 绑定入口：选择线路（仅列出满足校验条件的 awg 线路），可填展示名。
3. 解绑：如返回 orphan，提示「盒子端仍有策略引用该隧道，已保留；请到盒子后台清理策略后执行强制清理」。
4. 线路列表增加「已被 #设备 绑定为分流出口」标识。

**盒子侧**
1. 「多线路与故障切换 / 隧道管理」页展示平台下发的隧道（只读，标注来源为平台），orphan 隧道标注「平台已解绑但策略仍引用」。
2. 策略路由页可直接选择这些隧道作为 `action=tunnel` 的目标（现有能力，无需新增 UI）。
3. orphan 隧道提供「解除引用并清理」操作（先删策略再删隧道）。

---

## 5. 跨端依赖

| 端 | 改动 | 阻塞关系 |
|----|------|----------|
| 平台 | `device_egress` 表、绑定 API、payload `secondary_egresses[]`、设备详情 UI、心跳 egress 状态接入 | 先行，提供契约与静态 payload |
| 盒子 | `secondary_egresses` 解析、平台隧道 reconcile、orphan/引用保护、心跳上报、隧道管理页只读展示 | 依赖平台契约；可先用静态 bundle 注入验证 |
| 平台 + 盒子 | 固件版本门槛、`configSchemaVersion` 升级 | 需同批发布 |

---

## 6. 实施阶段（不做 POC）

| 阶段 | 范围 | 完成标准 |
|------|------|----------|
| A 平台模型与契约 | `device_egress` 表与迁移、绑定/解绑/强制清理 API、`secondary_egresses[]` 生成、bump 版本、操作日志 | 接口可用，payload 含正确分流条目，校验规则全部生效 |
| B 盒子 reconcile | 解析下发、`pline-<id>` 隧道创建/更新/删除、引用保护与 orphan、资源分配、仅 reload | 平台绑定后盒子出现 `awg1` 且握手成功；解绑按 D8 分支生效 |
| C 观测与告警 | 心跳 `egresses` 上报、设备详情出口态、`iface → line_id` 流量归集、逐出口健康告警 | 分流出口断开可独立告警；流量按线路统计 |
| D 平台展示收尾 | 设备详情出口区块交互、线路侧绑定标识、orphan 提示与强制清理入口 | 运维可自助完成全流程 |

---

## 7. 影响面

| 域 | 影响 | 评估 |
|----|------|------|
| 主出口流量 | 不变 | 无 |
| 未命中策略流量 | 不变（回落主出口） | 无 |
| 分流流量 | 新增 `awg1..N` 出口 | 按 `iface` 归集 |
| nft / ip rule | 复用现有自定义隧道资源段（`0x2024+`），不新增表 | 低 |
| 盒子性能 | 每增加 1 条 AWG 常驻握手，上限 5 条出口 | 中（受 D6 约束） |
| 配置下发体积 | payload 增加分流条目（含密钥） | 低 |
| 计费 | 分流线路独立计量 | 中（D11，口径可复议） |
| 告警 | 逐出口评估，复用 `tunnel_down/tunnel_degraded`（带 line_id） | 低 |
| 反向 SSH / 设备管理 | 不涉及 | 无 |

---

## 8. 回滚方案

1. **单设备回退**：解绑全部分流出口 → 平台下发空 `secondary_egresses` → 盒子删除（或 orphan 保留）对应隧道 → 策略命中流量回落主出口。
2. **全量回退**：平台停止下发 `secondary_egresses` 字段（老 payload），老固件不受影响；新固件收到空数组即进入清理分支。
3. **盒子回退**：回退二进制后 `source=platform` 隧道不再被 reconcile，但 `tunnels.json` 仍存在、策略引用仍有效，业务不中断；可按需手工清理。
4. **数据回退**：`device_egress` 为新增表，删除不影响既有表结构。

---

## 9. 验证步骤

```sh
# 1. 平台绑定分流出口后，盒子隧道与资源
cat /gfc-client/data/tunnels/tunnels.json | grep -A3 pline-
ip -br link show | grep -E 'awg[0-9]+'
cat /etc/config/network | grep -A8 pline-

# 2. 路由表与策略
ip -4 route show table 2023
ip rule show | grep 0x2024

# 3. 分流生效（从 LAN 终端访问越南站点）
nft list ruleset | grep -E 'usr_dst_|usr_dom_'
conntrack -L 2>/dev/null | grep <终端IP>

# 4. 出口 IP 验证
curl --interface awg1 -s https://ifconfig.me

# 5. 解绑与 orphan
#    平台解绑 → 若策略仍引用：tunnels.json 中该条 orphan=true（仍启用），平台显示 orphan
#    清理策略后平台强制清理 → 隧道与 iface 释放

# 6. 重启恢复
/etc/init.d/gfc-api restart
# 隧道、策略、orphan 状态应自动恢复
```

---

## 10. 风险

| 风险 | 等级 | 缓解 |
|------|------|------|
| 分流隧道误删导致门店断网 | 高 | D8 引用保护 + orphan 上报 + 强制清理需二次确认 |
| 平台与盒子隧道资源分配冲突 | 中 | D4：资源由盒子分配器决定，平台不预分配 |
| 同节点多线路共享节点带宽/CPU，单节点故障同时影响多个出口 | 中 | 按线路 inner IP 与盒子 `awgN` 归因；D6 上限 5；节点带宽与负载纳入监控 |
| 固件版本不一致导致字段不生效 | 中 | `configSchemaVersion` + `minFirmwareVersion` 门槛，平台绑定前校验 |
| 掩码/DNS 不当导致越南站点仍解析到境外 CDN | 中 | 文档明确：DNS 由门店在 unbound 自配；验证步骤含出口 IP 与解析核对 |
| 出口数量过多拖垮盒子 | 中 | D6 上限 5 |
| 私钥/PSK 泄露 | 高 | 仅走下发通道与 UCI，不落 JSON、不写日志、UI 脱敏 |
| 计费口径争议 | 低 | D11 暂按线路独立计量，后续可复议 |

---

## 11. 已确认决策（2026-12-13）

| 编号 | 问题 | 结论 |
|------|------|------|
| Q1 | 单设备出口数量上限 | **≤ 5**（含主出口，即分流出口 ≤ 4） |
| Q2 | 解绑但本地策略仍引用 | **保留隧道 + 标 orphan + 禁止再次新建同 `platform_ref`** |
| Q3 | 出口节点是否可相同 | **可以**：同一转发节点可承载多条 SOCKS 线路（节点按各线路 inner IP 区分出口）；仅线路本身不可重复 |
| Q4 | DNS 分流归属 | 默认走主 DNS 逻辑；需要按域名指定解析服务器的场景由门店在盒子 unbound 自配，**平台不下发** |
| Q5 | 是否先做 POC | **不做 POC，直接按阶段推进** |
| Q6 | 首期支持的出口协议 | 仅 `transport = awg` |
| Q7 | 分流流量计费口径 | 暂按线路独立计量（可复议） |

---

## 12. Out of scope

- 平台下发分流规则（domain / geoip / app → 出口）
- 自动故障切换、负载均衡、按延迟选路
- VLESS / GRE 分流出口
- 终端按源 IP 自助选线（ADR-0003）
- IPv6 多出口
- DNS 分流下发
- 分流出口的跨节点迁移自动化（本期仅支持解绑后重新绑定）
