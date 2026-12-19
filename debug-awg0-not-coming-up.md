# Debug Session: awg0-not-coming-up

- **症状**：盒子侧切换报「awg 隧道 awg0 未启用，无法切换」；平台端切 reality→awg 后被自动同步回 reality，看似未切换成功。
- **复现时序（平台截图，2026-12-19）**：
  - `#8` 14:39:43 admin 切 reality→awg → result=**verified**
  - `#9` 14:40:05（+22s）盒子自动同步 awg→reality，note=`box_auto_sync: device reported egress actual/desired=reality`
- **影响**：reality→awg 切换无法稳定完成，回落到 reality。
- **环境**：live 盒子 `root@192.168.50.21`（line 3），平台 `43.240.129.162:8181`。当前时间约 14:40（北京时间，疑似高峰）。
- **已知背景**：awg=AmneziaWG/WireGuard(UDP)；reality=TCP/TLS。此前 12-18 非高峰时路径1（reality→awg）曾成功（switch_id=6 verified）。ADR-0005 Risk 1：平台发起 reality→awg 时盒子 `egress.json desired` 未更新为 awg（仍 vless）。

## 假设（待证据证伪/证实）

| ID | 假设 | 证伪/证实观测点 |
|----|------|----------------|
| H1 | GFW 高峰期阻挡 awg(UDP) → awg0 握手失败/接口 down → reality→awg 无法完成 | `wg show awg0` latest-handshake=0、无 transfer；非高峰时恢复；`awg_handshake_age_s=-1` |
| H2 | awg0 配置/密钥/endpoint 不匹配（peer 公钥不符）→ 握手始终不成功 | 盒子 awg 公钥 ≠ 服务端注册的 peer 公钥；`wg show` handshake 长期为 0（含非高峰） |
| H3 | config bundle apply 未把 awg0 拉起（bundle 缺 awg 参数 / 版本未更新）→ switchEgressCore preflight 失败且 apply 无效 | agent 日志显示 apply 但 awg0 未创建/未 up；盒子 bundle 无 awg endpoint |
| H4 | 盒子健康检测发现 awg 失败后自愈回 vless（desired 未持久化为 awg，Risk 1）→ 上报 reality → 平台同步回退 | agent 日志有 egress fallback/self-heal；egress.json desired 仍为 vless |
| H5 | 平台在途判定（120s fail-open）过早放行同步 → 但 #8 已 verified 说明盒子曾短暂上报 awg，属次生现象非根因 | switch-history 时序；盒子曾报 actual=awg 后又变 reality |

## 证据采集（只读，不改业务逻辑）

- 盒子：`/api/v1/connectivity/egress`、`egress.json`、`wg show awg0`、`ip link/addr show awg0`、`logread` 近期 gfc-agent、route table 2022、`connectivity-health.json`
- 平台：line 3 当前 state、switch-history、盒子最近心跳 metrics.egress 原始值（含 awg_up/awg_handshake_age_s）

## 证据与结论

### 复现（2026-12-19 06:50 UTC，switch #10→#11）
高频轮询盒子 egress API（0.4s）+ 触发平台 reapply-awg，完整复现：
- 平台 #10 reality→awg applied（06:50:25.78）。
- 06:50:31 起 `actual` 反复在 `awg` 与 `''`(空) 之间翻转 ~24s；`desired` 全程 `vless`。
- `awg0` 成功拉起且握手成功（awg_handshake_age_s=1、0）→ 隧道能建立，**排除 GFW/密钥问题**。
- 06:50:51.05 #10 自动 verified（采到 actual=awg）。
- 06:50:54.53 **#11 自动同步 awg→reality**（盒子上报 actual/desired=reality）→ 回退。
- 06:51:01 盒子拉到 reality bundle，actual 回到 vless，稳定。

### 假设判定（证据门）

| ID | 假设 | 结论 | 证据 |
|----|------|------|------|
| H1 | GFW 高峰挡 awg(UDP) → 握手失败 | **REJECTED** | 复现中 awg0 up 且 hs=0/1，actual=awg；隧道能建立。回退由同步 bug 造成，非网络。 |
| H2 | awg0 密钥/endpoint 不匹配 | **REJECTED** | 握手成功（age 0/1s）；peer 已在平台开通（inner=10.66.0.17/32，endpoint=34.92.16.253:51820）。 |
| H3 | bundle apply 没拉起 awg0 | **REJECTED** | 盒子日志 `awg: up awg0 ...`；复现 awg_up=True、actual=awg。 |
| H4 | desired 未持久化为 awg（Risk 1）→ 空 actual 回退到 vless | **CONFIRMED（主因）** | egress.json desired 全程 vless；平台同步用 `egress.get("actual") or egress.get("desired")`，actual 瞬时空时回退 vless→reality。 |
| H5 | 在途防回环在 auto-verify 后立即失效，缺 settle 窗口 | **CONFIRMED（次因/放大器）** | 代码要求 `latest.verified_at is None` 才拦截；#10 一被 verify，下一个空 actual 心跳即放行同步 → #11。 |

### 根因链
1. 平台切 reality→awg：`switch_egress` 指令在盒子 preflight 失败（awg0 不存在），但平台同时 bump config 版本 → 盒子拉新 bundle apply，**实际由 apply 把 awg0 拉起、路由切 awg（切换成功）**。
2. bundle apply **不写 egress.json desired**（仍 vless）—— Risk 1。
3. apply 期间 gfc-routing 反复重启，table 2022 默认路由多次瞬态消失 → 盒子心跳 `actual=''`。
4. 平台同步 `actual or desired`：actual 空 → 回退 desired=vless → target=reality；而 #10 刚被 auto-verify（在途块要求 verified_at is None，已失效）→ line 被回写 reality（#11）。
5. #11 改 line.transport=reality → 配置再 bump → 盒子拉到 reality bundle → 真回退。

### 盒子侧切换（独立问题 RC-B）
`switchEgressCore` 切 awg 的 preflight 要求 awg0 已存在且可读握手；但 awg0 只在 bundle apply(transport=awg) 时创建，reality 模式下被拆除。**盒子本地 UI 从 reality 切 awg 永远 preflight 失败**（"awg 隧道 awg0 未启用"），因为没有触发创建 awg0 的路径。设计缺口：盒子本地入口应能触发 awg0 bring-up（等价于拉 transport=awg 的 bundle）。

### 待修复项（需 ADR-0005 §8 收口 + 新发现）
- F1（主）：盒子 bundle apply 确定 transport 后写 egress.json desired=对应值，使 desired 与 applied config 一致 → 空 actual 回退也不会误判。
- F2（次）：平台在途防回环在 auto-verify 后保留一个 settle 窗口（如 N 秒）不允许 box→platform 回写，吸收路由重启瞬态；或同步时 `actual=''` 直接忽略本次（不回退到 desired）。
- F3（RC-B）：盒子本地 reality→awg 切换入口触发 awg0 bring-up（复用 bundle apply / 调起 gfc-awg），而非直接 preflight 失败。

## 修复后验证（Post-fix，2026-12-19 07:xx UTC）

### 实现与部署
- **F1（D9）**：盒子 `orchestrator.applyPayload` 成功路径调用 `stats.WriteEgressDesired`（读改写 `egress.json`，保留 exit_* 字段，原子写），desired=本次 applied transport。`updated_by=bundle-apply`。
- **F2（D10）**：平台 `_sync_line_transport_from_device`：①`actual` 为空/`unknown` 时直接 return（不同步、不回退 desired）；②auto-verify 后保留 settle 窗口（默认 15s，`SWITCH_SETTLE_TTL`），期间目标不一致不覆盖平台意图。
- **F3（D11）**：盒子 `switchEgressCore` awg preflight 失败且 `s.engine!=nil` → 调 `bringUpAwgLocal()`（`LoadBundle()` 复制后强制 `transport=awg` → `ApplyPayload`），拉起 awg0；成功后重跑 preflight，仍失败则 502 提示从平台切换。平台指令路径（`s.engine==nil`）跳过 F3，靠版本 bump 的 bundle apply。
- **F3 使能条件（D11-C，验证中发现）**：见下「F3 首次失败根因」。
- 部署：盒子二进制（gfc-api/gfc-agent，linux/amd64）→ 192.168.50.21；平台 api 容器重建 → 43.240.129.162:8181，/health 200。

### 验证结果（`.tmp/verify_fixes*.py`，0.5s 轮询盒子 + 平台 line 3）
| 用例 | 结果 | 关键证据 |
|------|------|----------|
| A 平台 reality→awg（F1+F2） | ✅ PASS | desired 在 07:18:18 变 awg；无 #11 式回退；#12 verified「盒子心跳上报已对齐」；drift→false。A2 复测（#14）同样稳定。 |
| B 平台 awg→reality 回归 | ✅ PASS | actual/desired→vless，路由回 gfctun；#13/#15 verified。 |
| C 盒子本地 reality→awg（F3，首轮） | ❌ FAIL→已修复 | 首轮返回 502「本地拉起未生效」：awg0 未起，desired=awg 但 actual=vless（漂移）。根因见下。 |
| **C2 盒子本地 reality→awg（F3+D11-C）** | ✅ **PASS** | 07:36:43 awg0 up（awg_up=True）；07:37:13 desired→awg；07:37:21 drift→false；平台自动同步 **#16 op=system** reality→awg；最终盒子 actual=awg/desired=awg/drift=false、握手活跃（age 32s），line3=awg，无回滚。 |

**使能检查**：B2 后确认盒子 `/etc/gfc-client/lib/state/config_bundle.json` 在 transport=reality 时已含 `awg` 块（`jsonfilter @.awg` 返回完整 checksum/endpoint 块）——D11-C 生效。

### F3 首轮失败根因（迭代 2 验证新发现）
首轮 F3 的 `bringUpAwgLocal` 复制的是**当前 reality bundle**，而平台 `build_client_payload` 仅在 `transport=="awg"` 时下发 `payload["awg"]`——reality bundle 不含 awg 块。于是 `gfc-routing.sh` 读到 `transport=awg` 但 awg 块缺失 → `ERROR: awg: incomplete awg block (missing field)` → 回退 gfctun。`applyPayload`「成功」（渲染、写 bundle、F1 写 desired=awg），但实际路由仍是 gfctun → 形成 `desired=awg / actual=vless` 漂移。且 `configMatches` 不比较 transport，runner 拉回 reality bundle（同版本）不重 apply → 漂移滞留，直到版本 bump 才自愈。

**修复（D11-C / Option C）**：`build_client_payload` 对**存在 active awg peer 的 reality 线路也下发 `payload["awg"]`**；`/clients/me/config` 始终查询该 peer（transport=awg 时仍要求 peer 存在否则 409）。`gfc-routing.sh` 在 `load_transport != awg` 时 `return 0` 跳过 awg 分支，reality 模式下该块被忽略，无数据面副作用。仅对曾切过 awg 的 reality 线路增字段，bundle 版本 hash 变化触发盒子一次性重下发（仍 reality）。

### 假设最终判定
| ID | 结论 | 备注 |
|----|------|------|
| H1/H2 | REJECTED | awg0 握手成功，非网络/密钥问题。 |
| H3 | REJECTED（平台路径）；RC-B 变体为 D11-C 根因 | 平台路径 apply 能拉起 awg0；盒子本地路径首轮因 reality bundle 缺 awg 块失败，已由 D11-C 修复。 |
| H4 | CONFIRMED → FIXED（F1/D9） | apply 现持久化 desired。 |
| H5 | CONFIRMED → FIXED（F2/D10） | 空 actual 忽略 + settle 窗口。 |

### 已知次要遗留（非阻塞，未在本轮迭代 2 范围）
- C2 本地切换即时 HTTP 响应为 **500「替换默认路由失败: exit status 1」**，但 ~30s 后自愈到稳定 awg（awg0 已起、平台同步 #16）。原因：F3 `bringUpAwgLocal` apply 一次后，正常切换流再 apply 一次 → gfc-routing 默认路由替换步骤瞬时竞争（exit 1），`ApplyPayload` 返回 ok=false 导致 F1 未在首轮写 desired；随后平台版本 bump 的 bundle apply 成功 → 写 desired、对齐。属 UX 瑕疵（成功却报 500），不影响最终一致性；可在后续迭代让 F3 在 awg0 确认 up 后短路返回 200，避免二次 apply。

### 重启回归（ADR-0005 §9.5 item4 / Risk 1 收口）— ✅ 双向通过（2026-12-19 08:xx UTC）
在 line3 稳态下对盒子 `reboot`，通过盒子本地 HTTP API（:8080）+ 平台 API 独立可观测验证（不依赖 SSH 输出）：
- **awg → reboot → awg**：上线后 `desired` 立即=awg（F1 持久化生效），`actual` 瞬态空后恢复 awg、drift→false，**无 vless 停留、无平台误回退**。PASS。
- **vless → reboot → vless**：`desired` 立即=vless，`actual` 恢复 vless，无 awg 停留。PASS。
- 两次 reboot 期间 `actual=''` 瞬态均被 F2 忽略，未触发平台回写。证明「在哪个协议重启就稳定在哪个协议、不乱跳」的目标成立。
- 验证后恢复最终态：平台切回 awg（switch #18），盒子稳定 awg。

## progress_status
fixed & verified（F1/F2/F3 + D11-C 已部署生产并通过 A/B/C2 + 双向重启回归验证；Risk 1 收口。遗留：C2 500 UX 瑕疵待后续迭代、车队推广需走正式发版编 OTA）
