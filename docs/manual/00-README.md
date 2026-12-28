# GFC 文档地图

> 版本基线：**v2.2.5**（产品 / 平台 / 盒子统一基线）
> 适用仓库：`sip-proxy`（`gfc-platform/` 控制平台 + `gfc-client/` ImmortalWrt 盒子）

本目录是 GFC 的**面向人的使用与运维手册**。它回答"怎么用、怎么部署、怎么升级"；
**模块的底层契约以 `docs/` 下的权威架构文档为唯一真相**，本目录只做导读，不复述细节。

---

## 1. 我该读哪一份？

| 你是谁 | 先读 | 再读 |
|--------|------|------|
| **运营 / 平台管理员**（管节点、线路、客户、告警） | [01-平台使用手册](01-平台使用手册.md) | [04-部署与构建手册](04-部署与构建手册.md)（部署升级时） |
| **客户 / 现场实施**（装盒子、激活、日常用） | [02-盒子使用手册](02-盒子使用手册.md) | [01](01-平台使用手册.md)（需在平台侧配合时） |
| **运维 / 交付**（部署平台、编译固件、批量升级） | [04-部署与构建手册](04-部署与构建手册.md) | [05-节点刷码故障排查](05-节点刷码故障排查.md)（现场排障）/ [03](03-功能模块实现逻辑.md) |
| **现场实施 / 交付**（新盒子首次装机、Console 口刷机） | [06-Console刷机操作手册](06-Console刷机操作手册.md) | [02-盒子使用手册](02-盒子使用手册.md)（刷完交付时） |
| **现场支持**（盒子刷码后线路不起、上不了网） | [05-节点刷码故障排查](05-节点刷码故障排查.md) | [02-盒子使用手册](02-盒子使用手册.md) |
| **开发 / 排查**（改功能、定位 bug） | [03-功能模块实现逻辑](03-功能模块实现逻辑.md) | 权威架构文档（见 §3） |

---

## 2. 本目录手册清单

| 文件 | 内容 | 读者 |
|------|------|------|
| [00-README.md](00-README.md) | 本文，文档地图与权威边界 | 所有人 |
| [01-平台使用手册.md](01-平台使用手册.md) | 控制平台 Web UI 每个页面的功能与操作 | 运营 / 管理员 |
| [02-盒子使用手册.md](02-盒子使用手册.md) | 盒子激活、Web 控制台、日常操作与故障自查 | 客户 / 现场 |
| [03-功能模块实现逻辑.md](03-功能模块实现逻辑.md) | DNS / 分流 / 隧道 / 下发 / 告警 / OTA 的数据流与调用链导读 | 开发 / 排查 |
| [04-部署与构建手册.md](04-部署与构建手册.md) | 平台部署、硬件选型、构建机搭建、固件编译、OTA 升级 | 运维 / 交付 |
| [05-节点刷码故障排查.md](05-节点刷码故障排查.md) | 盒子刷码后线路不起的 5 分钟定位法（盒子侧 3 文件 + 平台侧核对） | 现场支持 / 运维 |
| [06-Console刷机操作手册.md](06-Console刷机操作手册.md) | 无显示器硬件的 Console 口刷机全流程（MobaXterm / Rufus / 临时 U 盘 / dd / 验收） | 现场实施 / 交付 |

---

## 3. 权威架构文档（唯一真相，手册不替代）

> 改这些领域的代码前，**必须**先读对应权威文档并出差异表。
> 本目录手册若与它们冲突，**以它们为准**。

| 领域 | 权威文档 | 约束 |
|------|----------|------|
| DNS（unbound / 劫持 / 主备） | [../UNBOUND_ARCHITECTURE.md](../UNBOUND_ARCHITECTURE.md) | 禁止 MosDNS/sing-box 替代 unbound 服务 LAN |
| 分流 / nft 数据面 | [../NFT_ARCHITECTURE.md](../NFT_ARCHITECTURE.md) | 禁止改表名/mark/hook「图方便」 |
| sing-box | [../SINGBOX_ARCHITECTURE.md](../SINGBOX_ARCHITECTURE.md) | 禁止 kernel-split `auto_route` |
| 旁路模式契约 | [../BYPASS_MODE.md](../BYPASS_MODE.md) | `proxy_mode` 仅盒子 Web 写，平台只读 |
| 策略路由 | [../USER_POLICY_ROUTING.md](../USER_POLICY_ROUTING.md) | L0/L1/L2 分层、安全轨 |
| 配置契约 | [../PAYLOAD_SCHEMA.md](../PAYLOAD_SCHEMA.md) | payload 版本 / 指纹 / 兼容矩阵 |
| 版本与发布 | [../VERSION_AND_RELEASE.md](../VERSION_AND_RELEASE.md) | 仅正式发版才升 `vX.Y.Z`；禁止改写已发布 tag |
| 多出口 | [../../gfc-client/docs/ADR-0004-device-multi-egress.md](../../gfc-client/docs/ADR-0004-device-multi-egress.md) | 二级出口绑定 / 孤儿保护 / SNAT |
| 固件构建 | [../../gfc-client/deploy/immortalwrt/BUILD-FIRMWARE.md](../../gfc-client/deploy/immortalwrt/BUILD-FIRMWARE.md) | 操作手册 |
| 平台部署 | [../../gfc-platform/docs/SETUP_AND_UPGRADE.md](../../gfc-platform/docs/SETUP_AND_UPGRADE.md) | 开局与升级命令 |

---

## 4. 系统一张图

```
                        ┌─────────────────────────────┐
                        │   控制平台 (Docker)          │
                        │   api :8181   web :5173      │
                        │   SQLite + 配置 + 告警 + OTA  │
                        └───────────┬─────────────────┘
                                    │ 配置下发 / 心跳 / 告警上报
              ┌─────────────────────┼─────────────────────┐
              │                     │                     │
     ┌────────▼────────┐   ┌────────▼────────┐   ┌────────▼────────┐
     │  转发节点        │   │  转发节点        │   │   客户端盒子     │
     │  Ubuntu 裸机     │   │  Ubuntu 裸机     │   │  ImmortalWrt    │
     │  sing-box+nft   │   │  sing-box+nft   │   │  unbound+nft    │
     │  node-agent     │   │  node-agent     │   │  +sing-box      │
     └─────────────────┘   └─────────────────┘   │  Web :8080      │
                                                 │  激活 :8081     │
                                                 └─────────────────┘
```

- **控制平台**：唯一管理入口，管节点 / 线路 / 对象 / 告警 / 用户 / OTA。
- **转发节点**：跑在 Ubuntu 上的出口，执行 sing-box + nft 转发。
- **客户端盒子**：跑在 ImmortalWrt 上的边缘设备，做 DNS 劫持、策略分流、隧道接入。

平台宕机时，**已下发的数据面继续转发**，仅失去管理与配置下发能力。

---

## 5. 文档维护约定

1. **手册不复述权威架构文档的细节**。发现手册与 `docs/*_ARCHITECTURE.md` 不一致时，改手册。
2. 新增功能时：先更新权威文档（若动契约），再在 01/02 补"怎么用"，在 03 补"数据流"。
3. 版本号以 `docs/VERSION_AND_RELEASE.md` 与 `docs/releases/VERSION_MATRIX.json` 为准。
4. 本目录手册基线：**v2.2.5**。
