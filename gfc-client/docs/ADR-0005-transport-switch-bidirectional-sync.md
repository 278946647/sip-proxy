# ADR-0005 传输协议切换的平台-盒子双向状态同步与 vless 监控补全

- **状态**: 已接受（accepted，2026-12-19，生产 e2e 通过）；迭代 2 已收口并随 **v2.2.6** 发布（2026-12-19，收口 §8 Risk 1 + 修复 reality→awg 切换被自动回退，见 §9；双向重启回归与切换往返验证见 §9.5）
- **日期**: 2026-12-19
- **关联文档**: [ADR-0002 国际出站主备切换](file:///c:/Users/哈哈/sip-proxy/gfc-client/docs/ADR-0002-egress-manual-failover.md)、[ADR-0004 设备多出口](file:///c:/Users/哈哈/sip-proxy/gfc-client/docs/ADR-0004-device-multi-egress.md)、[PROJECT_CONSTRAINTS.md](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)
- **提出背景**: 现场把盒子协议从 awg 切到 vless 后隧道已通，但控制平台仍告警「隧道不通」。根因是平台 `line.transport` 未随盒子切换而变 + 平台 vless 监控分支读不到盒子上报的字段。用户要求：以平台为主（带二次确认）、盒子为辅，两边切换互相同步状态。

---

## 1. 背景与现状事实（2026-12-19 只读核查）

| 项 | 实测/代码事实 |
|----|---------------|
| 盒子本地出口 | `/gfc-client/data/egress.json` desired=vless；`status.json` actual/desired=vless；sing-box 连 `34.92.16.253:8443`；`metrics.tun` gfctun up=true |
| 平台线路 | `Line.transport` 仍为 awg（盒子切换后未变）→ `tunnel_health` 走 awg 分支判握手超时 → critical → 告警「隧道不通」 |
| 平台切换 API | 已存在：`admin.py switch_transport`（→reality，要求 confirm_impact + expected_from_transport）、`reapply_awg`（→awg，必要时新建 AWG peer）、`verify_transport_switch`（切换后人工验证）。**但前端无入口** |
| 平台→盒子通道 | 心跳响应 `device_command`（读 `pending_device_command_json`）已存在；但 `switch_transport`/`reapply_awg` 不写指令；盒子 `applyDeviceCommand` 只认 `factory_reset_soft`/`runtime_upgrade` |
| 盒子→平台回写 | 心跳上报 egress desired/actual；平台 `_apply_egress_reports` 只存 `DeviceEgress.runtime_json` 与流量，**从不回写 `line.transport`** |
| vless 监控字段 | 盒子 `EgressStatus()` 不报 `tun_up`/`singbox_ok`；平台 `_client_egress_health` 从 `egress` 读这俩字段 → 全 None → unknown |
| 盒子已有可用数据 | `metrics.tun.up`（TunStatus）与 `connectivity-health.json` 的 vless `ok/latency/loss_rate`，但未进 `metrics.egress` |

**核心矛盾**：`line.transport`（平台）与盒子实际出口是两个独立状态、无同步；vless 监控字段契约对不上。

---

## 2. 决策

| 编号 | 决策 | 说明 |
|------|------|------|
| D1 | **平台为权威源，盒子为辅助；两边状态双向同步** | `line.transport` 是平台侧权威，盒子 `egress.desired` 是盒子侧权威。平台切换（带二次确认）下发到盒子；盒子本地切换（应急/辅助）自动回写平台。任一时刻两者应一致 |
| D2 | **平台→盒子走 device_command** | 平台 `switch_transport`/`reapply_awg` 成功后，向绑定设备写 `pending_device_command_json`：`action=switch_egress, target=<新协议>, requestId=<uuid>`；盒子心跳响应携带，离线排队、ack 清除。盒子执行复用 ADR-0002 的 `/connectivity/egress/switch` 切换逻辑（preflight→换路由→回滚→持久化→写事件） |
| D3 | **盒子→平台走心跳 egress 自动回写** | 平台心跳处理中，若盒子上报的 egress actual 与 `line.transport` 不一致（且无平台在途切换指令），自动更新 `line.transport`/`transport_override` 为盒子值，写 `TransportSwitchLog`（`operator_id=system`、`reason_category=box_sync`、`result=applied`）标记「盒子发起」 |
| D4 | **防回环 / 防覆盖** | ①盒子同步触发的 `line.transport` 更新**不**再写 `pending_device_command_json`（不反向推盒子）；②设备存在 `pending switch_egress` 指令在途时，盒子上报的不一致**不覆盖**平台意图，等指令 ack 完成后再判定 |
| D5 | **字段契约与枚举映射** | 盒子 egress 取值 `awg`/`vless`（vless/reality/singbox/tun 归一化为 vless，见 connectivity_egress.go）；平台 `line.transport` 取值 `awg`/`reality`。同步时统一映射：盒子 `vless` ↔ 平台 `reality`，`awg` ↔ `awg`。映射在平台同步逻辑层做，不改盒子上报枚举 |
| D6 | **vless 监控补字段，awg 路径不动** | 盒子 `metrics.egress` 增加 `tun_up`（当前出口接口的 TunStatus up）与 `singbox_ok`（connectivity-health 当前协议样本 ok，缺失降级为 sing-box 进程存活）；平台 reality 分支读这俩字段，**两字段全缺失判 unknown（不新告警）**。不回退 `metrics.tun.up`——旧盒子无 `singbox_ok` 信号，单凭 `tun_up` 判 healthy 会掩盖 sing-box 宕机，与「旧盒子判 unknown」冲突。awg 分支完全不改 |
| D7 | **不改表结构** | `TransportSwitchLog` 复用现有 `operator_id` 列填 `system` 表示盒子发起，不新增 `source` 列，避免迁移 |
| D8 | **reapply_awg 触发配置刷新** | `reapply_awg` 新建 AWG peer 后，把绑定设备 `current_config_version` 置 None，让盒子重拉配置包拿新 peer 参数；`switch_transport`→reality 仅下发指令（盒子 bundle 已含 reality 参数） |

---

## 3. 设计

### 3.1 两条同步链路时序

**链路 A：平台发起切换（权威）**
```
管理员 UI 点切换（填原因 + confirm_impact + expected_from_transport）
  → POST /admin/lines/{id}/switch-transport 或 reapply-awg
  → 平台：乐观校验 expected_from_transport；改 line.transport；写 TransportSwitchLog(operator=用户)
  → 平台：写 pending_device_command_json {action:switch_egress, target, requestId}
         （reapply_awg 另置 device.current_config_version=None）
  → 盒子下次心跳 → 响应含 device_command
  → 盒子 applyDeviceCommand("switch_egress")：复用 egress 切换逻辑 → ack
  → 平台收到 ack → 清 pending_device_command_json
  → UI 引导人工 verify → verify_transport_switch 标记 verified/failed
```

**链路 B：盒子本地切换（辅助）→ 自动回写**
```
盒子本地 POST /connectivity/egress/switch {target:vless}（ADR-0002 现有行为，不变）
  → 盒子 egress.json desired=vless、actual=vless
  → 盒子下次心跳上报 egress actual=vless
  → 平台心跳：若 pending_device_command 无在途 switch_egress：
        映射 vless→reality；改 line.transport=reality、transport_updated_by=system
        写 TransportSwitchLog(operator_id=system, reason_category=box_sync)
        【不写 pending_device_command】
  → 监控分支随之走 reality，不再误报；UI 显示「盒子发起」+ 可回退
```

### 3.2 数据模型变更

- 无新表、无新列（D7）。
- 盒子 `metrics.egress` map 新增键：`tun_up`(bool)、`singbox_ok`(bool)。
- `TransportSwitchLog.operator_id` 取值扩展：具体用户名 = 平台发起；`system` = 盒子发起自动同步。
- `pending_device_command_json` 新增 action 取值：`switch_egress`，字段 `{action, requestId, target}`。

### 3.3 与现有 ADR 的关系

- **ADR-0002**：本 ADR 不改变盒子本地切换的执行逻辑（路由层单点、preflight、回滚、审计事件），只是给它加了一条「平台远程触发」入口和一条「状态回写平台」出口。D2 明确复用而非重写。
- **ADR-0004**：本 ADR 的 egress 回写发生在 `_apply_egress_reports` 之后，不改变 DeviceEgress 行的存储与流量归集（FR-10 无回归）。
- **ADR-0001 / PROJECT_CONSTRAINTS**：平台仍是权威源（D1），盒子本地切换被标记为「偏离/盒子发起」，平台可随时收回（UI 回退），不违反「配置归属锁」精神。

---

## 4. 影响面

| 域 | 影响 | 评估 |
|----|------|------|
| 数据面（nft/路由/DNS/sing-box） | 切换执行复用 ADR-0002，不改表名/mark/hook/route.final/DNS | **无新增风险** |
| 平台监控 | vless 线路从 unknown→可正确判 healthy/critical；awg 不变 | 改善，消除误报 |
| 平台 DB | 仅写现有表（lines / transport_switch_logs / client_devices.pending_device_command_json），无迁移 | 低风险 |
| 盒子心跳 | metrics.egress 增 2 字段；新增 device_command 分支 | 向后兼容（旧平台忽略多余字段） |
| 旧盒子兼容 | 不报新字段 → 平台 reality 判 unknown（不告警）；旧平台不认 switch_egress → 盒子 applyDeviceCommand 走 default ignored | 安全降级 |
| 并发 | 409 乐观校验 + 在途指令抑制覆盖 | 见 D4 |

---

## 5. 回滚方案

1. **平台回滚**：`switch_transport`/`reapply_awg` 本身可逆（再切一次）；新增的写 `pending_device_command` 逻辑可整体关闭（不写即不触发盒子动作，回退到「只改 DB」旧行为）。
2. **盒子回滚**：`switch_egress` device_command 分支可移除；旧二进制忽略未识别 action（default→ignored），不影响现有指令。
3. **监控回滚**：盒子停止上报 `tun_up`/`singbox_ok` 后，平台 reality 分支自动降级 unknown（与改动前一致），不产生新告警。
4. **数据回滚**：自动同步写入的 `line.transport` 可再用平台切换改回；`TransportSwitchLog` 是只增审计，无需回滚。

回滚验证：awg 线路健康评估与本 ADR 实施前一致；vless 线路在不补字段时回到 unknown（不报 tunnel_down）。

---

## 6. 验证步骤（对应 AC）

1. 平台切 awg→reality：UI 确认 → 盒子 egress.json desired=vless、路由切 gfctun、ack → 平台 metrics.egress 含 tun_up/singbox_ok → health healthy、无告警 → UI verify。
2. 盒子本地切 vless→awg：下次心跳平台 line.transport 自动变 awg、日志 operator=system、UI 显示「盒子发起」+ 可回退。
3. 防回环：平台发起切换在途时，盒子不一致上报不覆盖 line.transport。
4. 回归：纯 awg 线路健康评估不变；旧盒子（无新字段）reality 线路不报 tunnel_down。

---

## 7. 待确认

- [x] 同步模型：盒子本地切换 → 平台自动同步 + 标记来源 + 可回退（用户 2026-12-19 确认）
- [x] vless 监控字段纳入本次（用户 2026-12-19 确认）
- [x] 二次确认 = 切换时确认 + 切换后验证两步（用户 2026-12-19 确认）
- [x] 本 ADR 内容经用户确认后，方可进入 Task 2 及以后的代码实现（用户 2026-12-19 回复「ADR 确认」，实现与生产 e2e 已完成）

---

## 8. 已知限制与后续项（2026-12-19 生产 e2e 后补充）

> 本节记录实施与生产 e2e（43.240.129.162 + 192.168.50.21，live line 3）中发现、但不在本次交付范围内的事项，留待后续迭代。

1. **（迭代 2 收口，见 §9 D9）平台 reality→awg 不持久化盒子 `egress.json` desired，重启可能回退。** 现场真实切换由 `invalidate_config` → 盒子重拉 config bundle → 起接口 + 改路由驱动；`switchEgressCore` 的 preflight 要求目标接口已 UP，reality→awg 时 awg0 未 up 故 preflight 失败、不写 `egress.json` desired（bundle apply 当前也只**读**不**写** desired）。结果：平台切 awg 后盒子 `desired` 仍为 vless、`drift` 残留；若盒子重启按 desired 自愈，可能回退到 vless → 平台又被自动同步回 reality，削弱「平台权威」。**修法**（迭代 2 实施，见 §9 D9）：让 config bundle apply 在确定 transport 时同步写 `egress.json desired`，使 desired 与 applied config 一致。此问题在迭代 2 的生产复现中被确认为「reality→awg 被自动回退」的主因之一（空 actual 回退到 stale desired），故提前收口。
2. **（已修复）生产发现的两个 bug**：①`DeviceCommandOut` 响应 schema 缺 `target` 字段 → 盒子收到空 target；②bundle apply 窗口（~20s）内盒子上报 stale actual 导致 `line.transport` 被回滚/振荡。修复见 `tasks.md` Task 8 证据（加 `target` 字段 + 持久化在途判定 `SWITCH_INFLIGHT_TTL=120s`）。
3. **（已修复，评审后补全）** AC-2 `reapply-awg` 原缺 `expected_from_transport`/409 并发校验（非对称）；AC-7 前端 verify 原未采集备注（后端 `note` 闲置）。两项已补并经生产 API 验证（409 不写库、note 持久化）。
4. **（文档对齐）** D6 已同步为「两字段全缺失判 unknown、不回退 metrics.tun.up」，与 spec FR-9 文本的字面描述不同——以本 ADR/实现为准，spec 文案可在后续同步。

---

## 9. 迭代 2（2026-12-19）：reality→awg 切换被自动回退 — 根因与修复决策

> 生产复现（43.240.129.162 + 192.168.50.21，live line 3，switch #10→#11）：平台切 reality→awg 后约 25s 被自动同步回 reality。根因**不是网络**（awg0 拉起且握手成功 hs=0/1，隧道能建立），而是 `egress.json desired` 未随 bundle apply 更新 + apply 期间 `actual` 瞬态为空 + 在途防回环在 auto-verify 后立即失效三者叠加。完整证据链见 `debug-awg0-not-coming-up.md`。

### 9.1 复现证据（高频轮询盒子 egress API，0.4s 采样）

| 时间 (UTC) | actual | desired | 事件 |
|---|---|---|---|
| 06:50:25.78 | vless | vless | 平台 #10 reality→awg applied |
| 06:50:31 | **''（空）** | vless | gfc-routing 重启，table 2022 默认路由瞬态消失 |
| 06:50:35 | **awg** | vless | awg0 拉起，握手成功 hs=1 |
| 06:50:39 | **''（空）** | vless | 再次重启瞬态 |
| … | awg ↔ '' 反复 ~24s | vless（全程不变） | apply 期间 `desired` 从未更新为 awg |
| 06:50:51.05 | awg | vless | #10 被某次 `actual=awg` 心跳自动 verified |
| 06:50:54.53 | — | — | **#11 自动同步 awg→reality**（空 actual 回退 desired=vless），line 回退 |
| 06:51:01 | vless | vless | 盒子拉到 reality bundle，真回退并稳定 |

**根因链**：
1. 平台切 reality→awg 时，`switch_egress` 指令在盒子 preflight 失败（awg0 不存在），但平台同时 bump config 版本 → 盒子拉新 bundle apply，**实际由 apply 把 awg0 拉起、路由切 awg（切换本身成功）**。
2. bundle apply **不写 `egress.json` desired**（仍 vless）——即 §8 item 1 / Risk 1。
3. apply 期间 gfc-routing 反复重启，table 2022 默认路由多次瞬态消失 → 盒子心跳 `actual=''`。
4. 平台同步取 `egress.actual or egress.desired`：actual 空 → 回退 desired=vless → 判 reality；而 #10 刚被 auto-verify（在途块要求 `verified_at is None`，已失效）→ line 被回写 reality（#11）→ 配置再 bump → 盒子拉到 reality bundle → 真回退。

### 9.2 决策

| 编号 | 决策 | 说明 |
|------|------|------|
| **D9** | **bundle apply 成功后持久化 `egress.json desired` 为本次 applied transport** | apply 成功路径（orchestrator `applyPayload` 成功后）读 payload 的 `transport` 字段，归一化为 `awg`/`vless`（reality/vless/singbox/tun→vless）后写 `egress.json`（`updated_by=bundle-apply`、`updated_at=now`）。收口 §8 item 1：desired 与 applied config 一致 → ①空 actual 回退到正确值，不再误判；②盒子重启自愈不再回退旧协议。写失败不阻塞 apply（降级日志），但记事件。 |
| **D10** | **平台同步忽略瞬态空 actual + auto-verify 后保留 settle 窗口** | ①`_sync_line_transport_from_device`：若盒子上报 `actual` 为空/`unknown`（无法确定实时出口），本次心跳**不触发同步、不回退 desired**，避免 apply 瞬态误判；②在途防回环块在 `verified_at` 写入后仍保留一个 settle 窗口（默认 15s，配置化 `SWITCH_SETTLE_TTL`），期间盒子上报与目标不一致仍不覆盖平台意图，吸收 apply 末期路由重启瞬态。settle 窗口过期后才恢复正常 box→platform 同步。 |
| **D11** | **盒子本地 reality→awg 入口在 awg0 未启用时触发本地 bring-up，而非直接 preflight 失败** | `switchEgressCore` 对 awg 的 preflight 若因 awg0 不存在/未握手而失败，降级为触发一次 transport=awg 的本地 apply（拉起 awg0 + 切路由）并持久化 desired=awg；随后靠盒子→平台自动同步（D9 修复后 desired 正确）使平台 line 对齐为 awg（operator=system）。需验证不被下个 tick 的 bundle 拉取回滚；若回滚或 apply 失败，则退化为原行为（preflight 失败 + 明确提示「awg 隧道未启用，请从平台切换或确认出口配置」）。**使能条件（D11-C，迭代 2 验证发现）**：reality bundle 必须携带 `awg` 块。F3 的 `bringUpAwgLocal` 复制当前 bundle 并强制 `transport=awg`，若原 reality bundle 不含 `awg` 块，`gfc-routing.sh` 会因 awg 块缺失回退 gfctun，形成 `desired=awg / actual=vless` 漂移。故平台 `build_client_payload` 对**存在 active awg peer 的 reality 线路也下发 `payload["awg"]`**（客户端 `/clients/me/config` 始终查询该 peer）；`gfc-routing.sh` 在 `load_transport != awg` 时跳过 awg 分支，该块在 reality 模式被忽略，无数据面副作用。 |

### 9.3 与已有决策的关系

- **D9** 修正 D2 的隐含假设：D2 说盒子执行复用 `switchEgressCore`，但 reality→awg 时该路径 preflight 必然失败、实际切换靠 bundle apply——D9 让 bundle apply 也承担持久化 desired 的职责，使两条入口（switch_egress 成功 / bundle apply）都写 desired。
- **D10** 强化 D4 防回环：原防回环只覆盖「pending 指令在途」与「applied 未 verified」窗口；D10 把覆盖延伸到 verified 后的 settle 期，并显式忽略空 actual，堵住 apply 瞬态漏洞。
- **D11** 补全链路 B（盒子本地切换）的 reality→awg 方向：原链路 B 隐含 awg0 已存在（vless→awg 时 awg0 通常已 up），但 reality 模式下 awg0 被拆除，本地切换无解。D11 让本地入口能触发 bring-up。

### 9.4 影响面与回滚

| 域 | 影响 | 评估 |
|----|------|------|
| 盒子数据面 | apply 成功后多写一次 egress.json（原子写）；F3 改 switchEgressCore 失败分支 | 低风险，向后兼容；不改表名/mark/hook/route.final |
| 平台 | 改 `_sync_line_transport_from_device`（忽略空 actual + settle 窗口），无 DB 迁移 | 低风险 |
| 平台 bundle 契约（D11-C） | `build_client_payload` 对有 active awg peer 的 reality 线路也下发 `payload["awg"]`；`/clients/me/config` 始终查询该 peer | 低风险：仅对曾切过 awg 的 reality 线路增字段，bundle 版本 hash 变化触发盒子一次性重下发（仍 reality，数据面不变）；awg 私钥本就属于该设备自身 peer |
| 旧盒子兼容 | 不写 desired 的旧盒子 → 平台空 actual 仍被忽略（不新告警、不误回退），行为不差于现状 | 安全降级 |
| 回滚 | 盒子回旧二进制即停写 desired；平台去掉空 actual 忽略 + settle 窗口即回退；去掉 reality 线路的 awg 块下发即回退 D11-C（F3 退回「awg0 未启用」提示，需平台切换） | 可逆 |

### 9.5 验证步骤（迭代 2 验收）

1. **平台切 reality→awg 不再回退**：高频轮询确认 `desired` 变为 awg（D9）；`actual` 瞬时空时不触发 #11 式回退（D10）；line 稳定在 awg，#10 verified 后不被 system 回退；`drift` 最终为 false。
2. **盒子本地切 reality→awg**：awg0 被拉起、actual=awg、desired=awg（D11）；1–2 心跳内平台 line 自动变 awg（operator=system），不被下个 tick 回滚。
3. **回归**：平台切 awg→reality 仍正常（desired 变 vless、路由切 gfctun）；旧盒子（不写 desired）平台同步不产生新告警/不误回退。
4. **重启回归**：平台切到 awg 稳定后重启盒子，确认仍为 awg（desired=awg 持久化生效，不自愈回 vless）。

#### 验证结果（2026-12-19 生产，line 3 / box 192.168.50.21，F1/F2/F3 + D11-C 已部署）

| 项 | 结果 | 证据 |
|----|------|------|
| 1. 平台 reality→awg 不回退 | ✅ PASS | switch #12/#14 verified「盒子心跳上报已对齐」；desired 变 awg；无 #11 式回退；drift→false。 |
| 2. 盒子本地 reality→awg（D11） | ✅ PASS（C2） | awg0 拉起、actual/desired→awg、drift→false；平台自动同步 #16 op=system。使能前提：reality bundle 已带 awg 块（D11-C）。 |
| 3. awg→reality 回归 | ✅ PASS | switch #13/#15 verified；actual/desired→vless，路由回 gfctun。 |
| 4. 重启回归（Risk 1 收口） | ✅ PASS（双向） | **awg→reboot→awg**：上线后 desired 立即=awg，actual 恢复 awg，无 vless 停留；**vless→reboot→vless**：desired 立即=vless，actual 恢复 vless，无 awg 停留。两次均无平台误回退。证明 `egress.json desired` 跨重启持久化与 applied transport 一致。 |

最终稳态：盒子 actual=awg / desired=awg / awg0 up / drift=false，平台 line3=awg。
