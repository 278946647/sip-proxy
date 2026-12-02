# v1.2 §4 改动点只读核查（2026-11-26）

- 目的：按交接文档 §5.2 第 6 项，对 [`rollout-plan-v1.2.md`](./rollout-plan-v1.2.md) §4 的改动清单逐项核对**实际函数名与行号**，确认是否有漂移。
- 方法：只读 `Grep` / `Read`，未修改任何既有文件。
- 结论：**无结构性漂移**；关键函数名全部存在，行号仅有 ±1~2 行偏移（v1.2 标注值来自估算）。实施时以函数名为准。

## 1. 控制面 `gfc-platform/control-plane/api/app`

| v1.2 目标 | 实际符号 | 实际行号 | v1.2 标注 | 漂移 | 阻塞 |
|---|---|---|---|---|---|
| `models.py` `Line` | `class Line` | `:104` | — | — | D-10 |
| `models.py` `Node` | `class Node` | `:21` | — | — | D-10 |
| `models.py` `OperationLog` | `class OperationLog` | `:453` | — | — | D-10 |
| `models.py` 新表 | **不存在** `AwgPeer` / `TransportSwitchLog` | — | 新增 | 无 | D-10 |
| `schemas.py` `LineCreateIn` | `LineCreateIn` | `:174` | — | — | D-10 |
| `schemas.py` `LineUpdateIn` | `LineUpdateIn` | `:190` | — | — | D-10 |
| `schemas.py` `LineListItem` | `LineListItem` | `:210` | — | — | D-10 |
| `schemas.py` `LineDetailOut` | `LineDetailOut` | `:232` | — | — | D-10 |
| `schemas.py` `LineOut` | `LineOut` | `:354` | — | — | D-10 |
| `schemas.py` 新模型 | **不存在** `TransportSwitchIn` / `LineHealthOut` | — | 新增 | 无 | D-10 |
| `admin.py` `_log_op` | `_log_op` | `:182` | `:182` | 0 | D-10 |
| `admin.py` `preview_node_config` | `preview_node_config` | `:701` | `:700` | +1 | D-02 |
| `admin.py` `create_line` | `create_line` | `:816` | `:815` | +1 | D-10 |
| `admin.py` `update_line` | `update_line` | `:881` | `:880` | +1 | D-10 |
| `admin.py` `upgrade_client_device` | `upgrade_client_device` | `:1791` | `:1791` | 0 | D-10 |
| `admin.py` 新接口 | **不存在** `switch-transport` / `health` / `awg` | — | 新增 | 无 | D-10/D-11 |
| `node_config.py` `_build_forward_rules` | 同名 | `:65` | — | — | D-02 |
| `node_config.py` `_build_client_ingress` | 同名 | `:99` | — | — | D-02 |
| `node_config.py` `build_node_payload` | 同名 | `:182` | `:182` | 0 | D-02 |
| `node_config.py` `payload_version` | 同名 | `:258` | `:258` | 0 | D-02 |
| `client_config.py` `build_client_payload` | 同名 | `:113`（异步版 `:96`） | `:113` | 0 | D-10 |
| `permissions.py` 常量 | `OPERATOR_LINE_PATCH_FIELDS` `:38`、`LINE_CRITICAL_PATCH_FIELDS` `:58` | `:38` / `:58` | — | — | D-10 |
| `migrate.py` 入口 | `_migrate_sync` | `:17` | — | — | D-10 |
| `awg_util.py` | **本次已新增**（P1 纯模块） | — | 新增 | 已落地 | 无 |

## 2. 节点 Agent `gfc-platform/node-agent/node_agent`

| v1.2 目标 | 实际符号 | 实际行号 | 说明 |
|---|---|---|---|
| `awg.py`（新增） | **不存在** | — | P2 新增，完全独立，可先写 |
| `nft_render.py` `render_forward_nft` | 同名 | `:20` | 需加 `iifname "awg0"`，阻塞 D-05 |
| `singbox.py` 路由规则 | `_vless_auth_user_route:126`、`_hy2_auth_user_route:148`、`_render_client_ingress_only:359`、`render_singbox_config:230` | — | 需加 `source_ip_cidr=<awg /32>`，阻塞 D-02 |
| `apply.py` | `apply_payload` | `:59` | 需接纳 `awg` 块；P2 |
| `metrics.py` | `collect_metrics` | `:123` | P4 采集扩展 |
| `deploy/node/*` | `install.sh`、`repair-install.sh`、`verify-node.sh` 等 | — | 新增一键脚本，阻塞 P2 设计确认 |

## 3. 盒子 `gfc-client`

| v1.2 目标 | 实际符号 | 实际行号 | 说明 |
|---|---|---|---|
| `policyrouting/apply.go` | `ApplyDataplane` | `:41` | 出口切换落点，阻塞 D-03 |
| `policyrouting/types.go` | `DefaultEnv` | `:77` | 需登记 `awg0`，阻塞 D-03 |
| `policyrouting/snapshot.go` | `CollectSnapshot` | `:13` | 前后快照可复用；D-03 |
| `policyrouting/validate.go` | `NormalizeAndValidateGroups:9`、`NormalizeAndValidatePolicies:49` | — | 不涉及 transport 校验，本次不改 |
| `config/config.go` | `Paths` 结构 `:43`、`StateFile :109`、`EnsureDirs :234` | — | 新增 `transport.json` 路径，阻塞 D-09 |
| `deploy/immortalwrt/gfc-routing.sh` | `TUN_IFACE :50`、`MARK :54`、`stop_proxy_only :218`、`start_direct :227`、`apply_wan_nat :330`、`apply_dns_hijack :421`、`load_proxy_mode :547` | — | 出口切换/SNAT/MSS/封装排除，阻塞 D-03/D-04 |
| 固件包清单 | `config/gfc-packages.config`:33-55 | — | 无 `kmod-amneziawg`/`amneziawg-tools`；阻塞 D-07 |
| 包索引 | `config/gfc-package-index.txt` | — | 需 4 处同步；D-07 |
| 数据面验收 | `deploy/immortalwrt/verify-dataplane-dns.sh` | — | 三模式 DNS 验收；D-01 |

## 4. 文档

| 文档 | 现状 | 需改点 | 阻塞 |
|---|---|---|---|
| `docs/NFT_ARCHITECTURE.md` | `0x2023 → table 2022 → gfctun` 固定 | 登记 default 可切换 | D-03/D-04/D-05 |
| `docs/UNBOUND_ARCHITECTURE.md` | 国际 DNS 固定走 `gfctun` | 改为随 transport | D-01 |
| `docs/SINGBOX_ARCHITECTURE.md` | route rules 需审批 | 新增 `/32` 规则顺序 | D-02 |
| `docs/BYPASS_MODE.md` / `docs/TRANSPARENT_MODE.md` | 下一跳写死 `gfctun` | 改为由 table 2022 default 决定 | D-06 |
| `docs/CLIENT_STATE.md` | 未定义 transport 状态文件 | 新增 `transport.json` / `awg0.conf` 路径 | D-09 |
| `docs/releases/VERSION_MATRIX.json` / `CHANGELOG.md` | 基线 v2.1.0 | 正式发版时定级 Dataplane-Arch | D-08 |
| `docs/PAYLOAD_SCHEMA.md` | **本次已新增草案** | 待 D-10/D-11 冻结 | — |

## 5. 可开工性结论

| 批次 | 内容 | 状态 |
|---|---|---|
| 可开工（本轮） | `awg_util.py` + 单测；`docs/PAYLOAD_SCHEMA.md` 草案；本核查 | ✅ 已完成 |
| 仍需审批 | 控制面 P1（D-10/D-11）、节点 P2（D-02/D-05）、盒子 P3（D-03/D-04/D-07/D-09）、DNS P5（D-01）、发布 D-08 | ⬜ 等确认 |

> 行号会随每次提交漂移，后续实施请以本表“实际符号”列为锚点，不要机械依赖行号。
