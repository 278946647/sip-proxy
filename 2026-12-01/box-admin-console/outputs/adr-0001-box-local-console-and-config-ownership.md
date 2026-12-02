# ADR-0001：盒子本地控制台与配置归属模型

- **状态**：已确认（Q1–Q6 已答复，可执行 Phase 0；少量细节见 §12）
- **日期**：2026-12-01
- **代码基线**：`main` @ `7ec7e2c`，产品版本 `v2.1.0`
- **文档性质**：架构决策 + 实施方案（影响面 / 回滚 / 验证 / 模块与页面清单）
- **编写方式**：只读代码分析 + 已确认决策落地；**本文件不修改任何代码**
- **标注约定**：【决策】用户已拍板；【建议】推荐做法，需评审；【待定】需真机验证或业务确认，不臆测

---

## 0. 决策摘要

| # | 决策 | 状态 |
|---|---|---|
| D1 | 盒子新起独立本地控制台（FortiGate 式），挂 `/gfc/`，只通过 gfc-api 读写 | 【决策】 |
| D2 | 盒子内新增配置对象库，作为配置的单一事实源；平台 payload 降级为其中一个写入方 | 【决策】 |
| D3 | 对象归属锁 + 来源标记：平台下发（蓝）/ 本地配置（绿）/ 漂移待确认（橙） | 【决策】 |
| D4 | 漂移判定采用对象级字段 diff + 上次应用基线 | 【决策】 |
| D5 | AWG 隧道角色（server/client）绑定在隧道对象上，创建时手工选择，保存后锁定 | 【决策】 |
| D6 | `/gfc-client` 作为唯一真身目录，系统路径只放符号链接或薄 wrapper | 【决策】 |
| D7 | LuCI 降级为救援控制台，GFC 业务页下线 | 【决策】 |
| D8 | 上线前补齐 gfc-api 认证（session + CSRF + 仅 LAN） | 【决策】 |
| D9 | 所有配置写入统一经 gfc-api config service，禁止双写 UCI | 【决策】 |
| D10 | 平台本期不做 Forti 化，仅增加「本地对象只读收录」的对接能力 | 【决策】 |
| D11 | 网络/DHCP/静态路由保持 UCI 原生，GFC 业务对象进自有存储 | 【决策】 |
| D12 | 盒子控制台技术栈：Preact + TypeScript，静态资源 < 500KB gzip | 【决策】 |
| D13 | 策略与对象模型：地址对象（子网/范围/FQDN/geo-ip）与应用库（本地创建 + 平台同步），可被策略路由与分流策略引用 | 【决策】 |
| D14 | 地址池分配：平台下发由平台统一分配；本地手动可本地分配或向平台池租约，租约同步防冲突 | 【决策】 |
| D15 | 日志默认保留 7 天且不持久化；提供持久化开关，开启后写入 `/gfc-client/log` 并设磁盘配额 | 【决策】 |
| D16 | 旧路径兼容链接保留 2 个主版本周期，提供 `gfc-layout-migrate --back` | 【决策】 |
| D17 | 本地对象上报平台：新增 object-reports 端点，按 revision 幂等 upsert，平台只读收录 | 【决策】 |

---

## 1. 背景

### 1.1 现状事实

| 事实 | 位置 |
|---|---|
| gfc-api 的鉴权中间件实际不生效，token 校验是空分支 | `gfc-client/internal/api/server.go` L299-L323 |
| gfc-agent 拉取平台 payload 后直接渲染 sing-box / nft / Unbound，中间无可编辑层 | `gfc-client/internal/agent/runner.go`、`internal/orchestrator/` |
| 配置与状态路径硬编码且分散 | `internal/config/config.go` L16-L19、`deploy/immortalwrt/lib-gfc-paths.sh` |
| 产物散落在 8 类系统目录：`/usr/bin`、`/usr/lib/gfc-client`、`/etc/gfc-client`、`/etc/init.d`、`/etc/hotplug.d`、`/etc/uci-defaults`、`/www`、`/usr/share/luci` | `deploy/immortalwrt/package/Makefile` |
| LuCI 已有 6 个业务配置页与 4 个运维/诊断页 | `deploy/immortalwrt/luci-app-gfc/root/usr/share/luci/menu.d/luci-app-gfc.json` |
| 存在运行时覆盖 `/www/index.html` 的抢占系统路径做法 | `package/Makefile` 注释、`99-gfc-firstboot` |

### 1.2 要解决的问题

1. 盒子要能脱离平台独立当网关路由器使用：网口、DHCP、静态路由、策略路由、DNS、分流/防火墙、AWG 组网。
2. 平台下发与本地手工配置要**同时生效**，可自动同步，且能一眼区分来源。
3. 人工可定位盒子上所有 GFC 文件，不再散落在系统目录。

### 1.3 非目标

- 不重做平台 UI 风格，不把控制平台 Forti 化。
- 不改 AWG / Reality / sing-box / Unbound 数据面协议与转发路径。
- 不做自动切换、自动回退（沿用既有约束，仅检测与告警）。

---

## 2. 核心决策

### D1 新起独立盒子控制台【决策】

- 新前端放 `/gfc-client/app/web`，uhttpd 通过 `/www/gfc` 软链暴露为 `/gfc/`。
- 只调用 gfc-api（同源经 `/cgi-bin/gfc-api-proxy`），不直接读写 UCI、不直连 ubus。
- 不复用平台 `web-ui` 的 React + Ant Design 栈：固件体积与内存不允许。

### D2 配置对象库为单一事实源【决策】

- 所有可管理配置抽象为「对象」，统一登记类型、ID、来源、归属、版本、基线。
- 平台 payload 不再直接驱动渲染，而是转成对象写入；渲染器统一从对象库取数。
- 渲染产物仍落到现有路径与现有数据面，不改变运行时行为。

### D3 归属锁与三种来源【决策】

| 来源 | 颜色 | 含义 | 编辑权 |
|---|---|---|---|
| `platform` | 蓝 | 平台生成并下发 | 本机只读；平台可改 |
| `local` | 绿 | 本机控制台创建/修改 | 本机可改；平台只读收录 |
| `drift` | 橙 | 实际配置偏离基线，来源未登记 | 人工确认（接受/回滚/提升） |

- 归属锁落在对象和字段两级：`owner` 决定整对象编辑权，`locked_fields` 锁定密钥、PSK、分配地址等单端生成字段。
- 同名对象创建冲突返回 409，不做静默覆盖。
- 明确修正：LuCI / SSH 的改动**无法可靠区分**，统一进入 `drift` 待确认；救援场景下这正是期望行为。只有新控制台与平台两条已登记通道可直接写入归属。

### D4 对象级字段 diff + 基线【决策】

- 每个对象保存 `baseline`（上次成功应用后的字段快照 + 规范化哈希）。
- 对账周期：文件变更触发（inotify/hotplug）+ 定时兜底 + 应用前后各一次，避免与应用过程竞争。
- 比较语义分离：防火墙规则、策略路由顺序敏感；bypass IP、DNS 域名集合顺序不敏感。
- 前置改造：UCI 匿名 section（firewall rule、dhcp host）必须规范为命名 section 或建立稳定 ID 映射，否则 diff 抖动误报。
- 每种对象类型实现一个 projector（实际配置 → 对象字段），首批只做 2 种验证模型。

### D5 AWG 角色绑定隧道对象【决策】

- 隧道对象字段：`role`、`iface`、`listen_port`、`address_pool`、`server_public_key`、`psk`、`peers[]`、`endpoint`、`assigned_cidr`、`keepalive`、`mtu`。
- `role=server`：持有监听端口、地址池、PSK 与 `/32` 分配权，生成密钥对。
- `role=client`：只引用 endpoint、server 公钥、PSK、被分配的 `/32`，这些字段蓝标只读。
- 角色创建时选择，保存后锁定；改角色等价于重建隧道，需二次确认。
- 角色是隧道属性，不是设备属性：一台盒子可同时是 A 隧道 server、B 隧道 client。

### D6 目录布局【决策】

- `/gfc-client` 为唯一真身目录，分 `bin` / `app` / `data` / `run` / `log`。
- 系统侧只留约 20 个入口（符号链接或 3 行 wrapper），全部可枚举、可审计。
- 详见 §4。

### D7 LuCI 降级为救援控制台【决策】

- 保留：网络/接口、DHCP 基础、防火墙基础、系统日志、改密、复位。
- 下线：`admin/gfc` 下全部业务配置页与运维页。
- 理由：LuCI 的 UCI section + 表单模型无法承载对象、归属、版本、diff；继续双维护会持续产生冲突。

### D8 认证补强【决策】

- gfc-api 增加 session 登录（复用 root 密码 / PAM）、CSRF 校验、仅 LAN 网段访问、登录限速。
- 未认证访问一律 401/403；刷码模式（`mode=flash`）白名单维持现状。
- 这是新控制台上线的前置门槛，不能后补。

### D9 写入路径收敛【决策】

- 唯一写入口：`configsvc`（校验 → 生成计划 → 应用 → 验证 → 提交 → 更新基线）。
- 任何 UI 或脚本都不得直接 `uci set && uci commit`，必须经 configsvc。
- 现有 `gfc-bootstrap`、`gfc-agent`、修复脚本改为调用 configsvc 或登记为受控写入方。

### D10 平台侧边界【建议】

- 本期平台只增加：接收并展示本地对象（只读，绿标）、下发对象带来源元数据、payload schema 增加 `schema_version` 与 `source`。
- 平台 UI 结构与交互不在本期范围。

### D11 存储边界【决策】

| 配置域 | 存储 | 理由 |
|---|---|---|
| 接口/网口、DHCP、静态路由、策略路由 | UCI 原生 + 对象索引 | netifd / dnsmasq / LuCI 救援都直接依赖 `/etc/config` |
| 分流/防火墙策略、DNS 规则、AWG 隧道、Reality 线路 | GFC 自有 JSON/SQLite | 无系统组件依赖，需要版本、归属、diff |

### D12 前端技术栈【决策】

- Preact + TypeScript + 自建轻组件，设计 token 与平台一致。
- 构建产物必须内联进 ipk，无 CDN、无外链字体、无 sourcemap。
- 体积红线：gzip 后 < 500KB；超限则裁剪图表库与图标字体。

### D13 策略与对象模型【决策】

- 地址对象（`address`）支持四类：`subnet`（CIDR）、`range`（起止 IP）、`fqdn`（域名）、`geo`（国家 / ASN）。
- 地址组（`address_group`）为地址对象的有序引用集合，可被策略路由、分流策略、防火墙规则复用。
- FQDN / geo 为「解析型对象」：设备侧解析得到实际 IP 集并带 TTL，渲染时展开为 nft / sing-box 规则；原对象保持可编辑。
- 应用库（`application`）维护应用的匹配规则集（域名后缀 / 关键词、IP 段、协议特征），来源为本地创建或平台目录同步。
- 应用对象被分流策略引用（按应用匹配 → 动作），渲染映射到 sing-box rule_set 与 DNS 规则。
- 所有对象带来源色标与使用方反查（被哪些策略引用），删除前校验引用。

### D14 地址池分配与冲突防护【决策】

- 平台下发的隧道 `/32`：由控制平台从全局地址池统一分配，设备只读引用（蓝标）。
- 本地手动创建的隧道，地址来源二选一：
  - 本地池：设备自行分配，记录在本地并上报平台为 local 对象；与平台池 CIDR 段必须物理分离。
  - 平台池租约：设备调用平台分配 API 原子租约一个 `/32`，平台记录租约防止重复分配；设备离线时租约带 TTL，过期前不可重用。
- 冲突防护：平台维护池的权威占用表；设备侧禁止在已租约 / 已分配地址上重复创建，重复请求返回 409。

### D15 日志留存与持久化开关【决策】

- 默认：日志存 tmpfs（`/tmp/gfc-log`），按 7 天滚动，重启丢失，不写 flash。
- 持久化开关：控制台「系统 → 日志」可开启，开启后写入 `/gfc-client/log`（随 sysupgrade 保留），并设磁盘配额上限（默认 32MB）防止写满 flash；关闭则切回 tmpfs。
- 轮转与配额由 log rotate 脚本统一处理，不依赖额外包。

### D16 旧路径兼容窗口【决策】

- 旧路径（`/etc/gfc-client/*`、`/usr/lib/gfc-client/*` 等）以兼容软链保留 2 个主版本周期（v2.x 全程保留，v3.0 移除）。
- 提供 `gfc-layout-migrate --back` 回退脚本，至少在 v3.x 之前可获取。
- 代码内禁止新增对旧路径的依赖；构建期静态扫描告警。

### D17 本地对象上报平台【决策】

- 新增控制平台端点 `POST /api/v1/devices/{client_id}/object-reports`，鉴权沿用现有设备激活 token。
- 请求体：`{ schema_version, objects:[{id,type,revision,body,source,origin_ref}], deleted_ids:[] }`，按 `revision` 幂等 upsert，旧版本忽略。
- 触发时机：configsvc 提交后防抖 5s 增量上报 + 每 15 分钟全量快照 + agent 重连后补报。
- 平台存储为 `source=local` 只读镜像，UI 绿标展示，不提供编辑；平台下发对象设备不回传，避免环路。
- 与平台对象同名冲突 → 409，设备侧创建时即要求重命名。

---

## 3. 目标架构

### 3.1 分层

```
控制平台 ──下发 payload──┐
                        ├─→ configsvc ─→ 配置对象库 ─→ renderer ─→ 数据面
盒子控制台 ──REST────────┘        │            │
                                 │            └─→ reconcile（diff / drift）
                                 └─→ outbox ──→ 平台（只读收录）
```

- 三个写入来源：平台、控制台、受控脚本；全部经 configsvc。
- reconcile 只读比对实际文件与基线，产生 drift 事件，不自动改配置。

### 3.2 对象模型

| 字段 | 说明 |
|---|---|
| `type` | `interface` `dhcp` `static_route` `policy_route` `split_policy` `dns_rule` `awg_tunnel` `reality_line` `address` `address_group` `application` |
| `id` | 稳定标识；UCI 侧规范为命名 section |
| `source` | `platform` / `local` / `drift` |
| `owner` | `platform` / `device` |
| `locked_fields` | 单端生成、对端只读的字段列表 |
| `revision` | 单调递增，用于乐观锁 |
| `body` | 对象字段集合，按类型定义 schema |
| `baseline` | 上次应用后的字段快照 + 规范化哈希 |
| `origin_ref` | 平台 line_id / tunnel_id / 本地用户与时间 |
| `target` | `uci:network` `uci:dhcp` `gfc:json` 等适配器标识 |

### 3.3 同步与对账

| 流程 | 步骤 |
|---|---|
| 平台下发 | platform → agent → configsvc(apply, expected_revision) → 渲染 → 验证 → 更新基线 → ack |
| 本地新建/修改 | 控制台 → configsvc(source=local) → 同一管线 → outbox 上报平台（平台只读收录） |
| 漂移发现 | reconcile 发现实际 ≠ 基线 → 生成字段级 diff 事件 → 控制台橙标 → 人工三选一 |
| 漂移处理 | 接受为本地（更新基线并上报）/ 回滚到基线（重新应用）/ 提升为平台值（仅管理员） |

### 3.4 冲突矩阵

| 场景 | 处理 |
|---|---|
| 平台对象在本机被改 | 拒绝，提示只读；如需本地覆盖，复制为新本地对象，原名禁用 |
| 本地对象在平台被改 | 平台侧只读，不允许编辑；需要统一管控时走「提升为平台对象」 |
| 两端口径同时修改 | 以 `revision` 乐观锁为准，后提交方返回 409 并展示 diff |
| 基线外变更 | 标橙，人工确认前不参与渲染覆盖 |

### 3.5 地址对象与应用库

- 地址对象字段：`kind`（subnet/range/fqdn/geo）、`value`、`resolved_ips`（计算字段，不入库编辑）、`ttl`、`tags`。
- 地址组字段：`members[]`（address 对象 id 引用），引用计数校验。
- 应用对象字段：`provider`（local/platform）、`catalog_version`、`rules[]`（domain_suffix / domain_keyword / ip_cidr / protocol）、`icon`、`tags`。
- 平台应用目录：`GET /api/v1/applications/catalog?since=...` 增量同步；设备本地缓存，支持自动 / 手动同步开关；本地自建应用作为 local 对象上报。
- 引用关系：策略路由与分流策略通过 `address_group_ref` / `application_ref` 引用对象；渲染器解析展开，对象本身不直接落数据面。

---

## 4. 目录与部署布局

### 4.1 真身目录

```
/gfc-client/
├── VERSION                  # 版本 + commit + 构建时间
├── manifest.txt             # 安装清单（路径 + 归属 + 校验和）
├── bin/                     # gfc-api · gfc-agent · gfc-bootstrap
├── app/                     # 包资产，升级整体替换
│   ├── scripts/             # 安装、修复、诊断脚本
│   ├── templates/           # singbox / unbound / nft 模板
│   ├── web/                 # 控制台静态资源
│   └── init/                # init.d / hotplug / uci-defaults / cgi 真身
├── data/                    # 设备持久状态
│   ├── env
│   ├── config/              # GFC 自有 UCI 命名空间 gfc
│   ├── objects/             # 对象库与基线
│   ├── state/               # bundle、client_state、升级结果
│   ├── rules/  dns-lists/  backups/
│   └── db/                  # sqlite
├── run/                     # → /tmp/gfc
└── log/                     # → /tmp/gfc-log（默认不写 flash）
```

> **Phase 1 落地说明（实现偏差，非架构变更）**：上图为目标态。Phase 1 仅完成路径根迁移到 `/gfc-client`，`data/` 下**保留现有相对布局**以保证向后兼容与平滑升级，即：`data/gfc.env`、`data/lib/state/*`、`data/lib/rules/`、`data/lib/dns-lists/`、`data/lib/backups/`、`data/lib/gfc-client.db`、`data/sing-box.json` 等沿用旧结构。`data/objects/`（对象库）、`data/env/`、`data/config/`、`data/db/` 的子目录拆分留待 Phase 2 引入 configsvc / 对象存储时再做；届时由一次性迁移脚本归拢，不影响 sysupgrade 保留清单（整个 `data/` 整体保留）。`manifest.txt` 生成也延后到 Phase 2。

### 4.2 系统侧入口（全部软链或 wrapper）

| 系统路径 | 指向 |
|---|---|
| `/etc/init.d/gfc-*`（6） | `/gfc-client/app/init/initd/*` |
| `/etc/hotplug.d/net/99-gfc-tun`、`/etc/hotplug.d/iface/99-gfc-dnsmasq` | `/gfc-client/app/init/hotplug/*` |
| `/etc/uci-defaults/9x-gfc-*`（6） | `/gfc-client/app/init/uci-defaults/*` |
| `/www/gfc` | `/gfc-client/app/web` |
| `/www/cgi-bin/gfc-activation`、`gfc-api-proxy` | `/gfc-client/app/init/cgi/*` |
| `/usr/bin/gfc-*`（3） | `/gfc-client/bin/*` |
| `/etc/gfc-client/gfc.env`（兼容） | `/gfc-client/data/env` |
| `/etc/config/gfc` | `/gfc-client/data/config/gfc` |

### 4.3 持久化矩阵

| 目录 | 重启 | sysupgrade | 出厂复位 | 写入方 |
|---|---|---|---|---|
| `bin/` `app/` | 保留 | 由新固件包重建 | 重建 | 安装/升级 |
| `data/` | 保留 | **必须进保留清单** | 删除后重建 | configsvc |
| `run/` `log/` | 丢失 | 丢失 | 丢失 | 运行时 |

`data/` 若不进 sysupgrade 保留清单，刷机后设备身份、AWG 密钥会全部丢失，属于阻断级风险。

### 4.4 清单与审计

- 构建时生成 `manifest.txt`，记录每个产物的安装路径、指向、sha256。
- 卸载/排障以 manifest 为准，人工不需要再猜文件在哪。

---

## 5. 模块清单

| 模块 | 语言 | 职责 | 类型 |
|---|---|---|---|
| `internal/configstore` | Go | 对象定义、归属、版本、基线、序列化 | 新增 |
| `internal/configstore/adapter/uci` | Go | 命名 section 规范化、读写、commit | 新增 |
| `internal/configstore/adapter/gfcjson` | Go | GFC 业务对象存储 | 新增 |
| `internal/projector` | Go | 实际配置 → 对象字段投影 | 新增 |
| `internal/reconcile` | Go | 基线对账、drift 事件、触发调度 | 新增 |
| `internal/configsvc` | Go | 校验、计划、应用、验证、提交、回滚 | 新增 |
| `internal/auth` | Go | session、PAM、CSRF、LAN 限制 | 新增 |
| `internal/awgrole` | Go | 角色状态机、密钥/PSK/地址池分配 | 新增 |
| `internal/outbox` | Go | 本地变更上报队列 | 新增 |
| `internal/api` | Go | 新增 `/api/v2/*`：objects、diff、apply、drift、auth | 扩展 |
| `internal/agent` | Go | payload 改为经 configsvc 写入 | 改造 |
| `internal/render/*` | Go | 改为从对象库取数 | 改造 |
| `web/console` | Preact+TS | 盒子控制台 | 新增 |
| `internal/address` | Go | FQDN 解析、geo-ip 解析、地址对象展开与 TTL 刷新 | 新增 |
| `internal/appcatalog` | Go | 平台应用目录同步、本地缓存、版本管理 | 新增 |
| `internal/poolclient` | Go | 向平台池租约 /32、本地池分配、冲突校验 | 新增 |
| `control-plane` | Python | object-reports 端点、应用目录 catalog、地址池租约 API、本地对象只读展示 | 改造（后期） |

约束：`configsvc` 是唯一写入口；`reconcile` 只读；`render` 只读。

---

## 6. 页面结构

左侧导航 + 顶部设备状态栏（型号、固件、在线状态、未确认漂移数）。

| 一级 | 二级 | 关键内容 |
|---|---|---|
| 概览 | — | 运行状态、隧道状态、告警、来源统计（蓝/绿/橙计数） |
| 网络 | 接口与网口 / DHCP / 静态路由 | 表格式增删改，带来源标签 |
| 策略与对象 | 策略路由 / 分流与防火墙 / 地址对象 / 地址组 / 应用库 | 策略表：序号、名称、源、目的/应用、服务、动作、命中、来源、状态；地址对象四类创建与组维护；应用库同步与本地创建 |
| DNS | 上游 / fake-ip / 域名规则 | 规则表 + 生效预览 |
| 隧道 | AWG 隧道 / Reality 线路 | 角色徽标、peer 列表、地址池来源、只读字段蓝标 |
| 配置中心 | 变更历史 / 漂移待确认 / 应用与回滚 | 字段级 diff、三选一处理、应用计划预览 |
| 系统 | 升级 / 日志 / 诊断 / 认证 / 设备信息 | 运维入口；日志持久化开关 |
| 救援 | 跳转 LuCI | 仅异常时使用 |

交互约定：所有列表行必须带来源色标；所有只读字段有锁定图标与原因说明；所有写操作先出变更预览再提交。

---

## 7. 分阶段落地

### Phase 0：真机 spike（不改产品代码）

验证项：

1. `service gfc-api enable/start` 经 `/etc/init.d` 软链是否正常。
2. `/etc/hotplug.d` 软链是否被执行。
3. `/etc/uci-defaults` 执行后删除的是链接还是目标。
4. uhttpd 是否允许执行 `cgi-bin` 软链（最可能失败）。
5. LuCI `menu.d` / `rpcd acl.d` 是否读取软链。

任一失败：该入口改为 3 行 wrapper，布局不变。产出：spike 报告写入本目录。

### Phase 1：目录迁移（行为不变）

改动清单：

- `deploy/immortalwrt/package/Makefile`：安装目标改 `/gfc-client/*`，postinst 创建 shim。
- `deploy/immortalwrt/package/files/etc/init.d/*`、`uci-defaults/*`、`hotplug.d/*`：内容路径改真身路径。
- `deploy/immortalwrt/lib-gfc-paths.sh`、`internal/config/config.go`：常量收敛到 `GFC_ROOT`。
- `deploy/immortalwrt/install-luci-app.sh`、`luci-app-gfc/Makefile`：LuCI 资产同样走 shim。
- `deploy/immortalwrt/upgrade-runtime.sh`、`install-runtime.sh`、`pack-runtime.sh`：按 `app/new → 原子替换` 流程。
- 新增 `manifest.txt` 生成逻辑。
- 删除运行时覆盖 `/www/index.html` 的做法。

验收：重启、自启、热插拔、LuCI 救援、数据面全部与迁移前一致；旧路径兼容链接存在。

### Phase 2：对象库与对账

- 新增 configstore / adapter / projector / reconcile / configsvc。
- 首批对象：静态路由（UCI）+ 分流策略（JSON）。
- 新增 `/api/v2/objects`、`/api/v2/diff`、`/api/v2/apply`。
- 补认证模块。
- 开关：`GFC_OBJECT_STORE_ENABLED=0/1`，默认 0。

验收：两种对象可读、可改、可回滚；漂移能检出并给出字段级 diff；关闭开关后行为回到现状。

### Phase 3：控制台与首批业务域

- 控制台骨架：登录、导航、来源色标组件、diff 视图、变更预览。
- 业务域：策略路由、分流/防火墙、DNS、线路/隧道（含 AWG 角色）。
- 对象域：地址对象（四类）、地址组、应用库（本地创建）。
- 控制台交互：地址 / 应用对象的创建、引用选择器、使用方反查；删除引用校验。
- LuCI 菜单收敛只留救援页。

验收：三条写入链路（平台、控制台、LuCI→drift）均可复现；AWG server/client 双盒组网按角色生成参数，client 侧只读字段不可改；地址对象被策略路由正确引用并展开，FQDN / geo 解析刷新生效；本地应用可被分流策略匹配。

### Phase 4：平台对接

- 平台接收本地对象只读收录；payload 携带来源与 schema 版本。
- 平台展示来源标签，不提供编辑入口。
- 平台应用目录 catalog 端点上线，设备同步（自动 / 手动开关）。
- 平台地址池租约 API 上线；本地手动隧道可向平台池租约 /32 并防冲突。

验收：本地新建对象在平台可见且只读；平台下发对象在盒子蓝标只读；应用目录同步版本正确；平台池租约不产生重复 /32。

---

## 8. 影响面

| 面 | 影响 |
|---|---|
| 固件包 | 安装布局变化；需保留一个版本的兼容链接 |
| 升级 | 升级脚本从「复制到系统目录」改为「替换 app/bin + 保 data」 |
| 持久化 | `data/` 必须进 sysupgrade 保留清单，否则设备身份丢失 |
| LuCI | 业务页下线，仅存救援页；用户操作路径改变 |
| 数据面 | 运行时不变，仅配置来源与写入路径变化 |
| 平台 | 旧固件不受影响；新固件需 payload 兼容字段 |
| 安全 | 新增登录与 LAN 限制；现有无鉴权风险关闭 |
| 研发流程 | 一条工作线一个分支；改动前出文件清单，改完出 diff 摘要 |

---

## 9. 回滚方案

| 阶段 | 回滚方式 | 数据影响 |
|---|---|---|
| Phase 1 | 重装上一版 ipk，`gfc-layout-migrate --back` 把 `data/` 迁回旧路径；旧路径在迁移期保留一个版本 | 无（迁移用复制，不删除） |
| Phase 2 | `GFC_OBJECT_STORE_ENABLED=0` 重启，渲染回退到直接读 payload | 对象库保留不动 |
| Phase 3 | 前端入口下线，LuCI 业务页临时恢复（ipk 内置旧页） | 无 |
| Phase 4 | 平台关闭本地对象接收开关 | 无 |
| 整体 | 沿用现有固件升级回退；救援走 LuCI + `gfc-bootstrap --rollback-network` | 配置快照在 `data/backups` |

硬性要求：任何阶段不得删除旧数据目录；升级失败不得影响现有 Reality / AWG 数据面。

---

## 10. 验证步骤

### 10.1 迁移正确性

1. `find /gfc-client -maxdepth 2 -type f` 与 `manifest.txt` 逐项比对。
2. 全部 shim 指向存在且可执行：`readlink -f` 批量校验。
3. 重启后 `logread | grep gfc` 无「not found / permission denied」。
4. 拔插网线触发 hotplug，确认 GFC 脚本执行。
5. LuCI 救援页可登录、可改网络并回滚。

### 10.2 功能

1. 单机网关模式：LAN 终端 DNS、分流、代理全部正常。
2. 双盒 AWG：server 选角色后生成参数；client 引用后只读字段不可改；隧道通。
3. 平台下发对象蓝标只读；控制台新建对象绿标且平台只读可见。
4. 手工 SSH 改 `/etc/config/network` 后 60s 内出现橙色漂移与字段级 diff。
5. 漂移三选一操作后状态与基线正确。
6. 地址对象四类创建成功，策略路由引用后规则展开正确；FQDN / geo 解析与刷新正常。
7. 应用库本地创建可被分流策略匹配；平台目录同步后应用可用且版本正确。

### 10.3 回归

- 现有 `verify-dataplane-dns.sh`、`verify-node.sh` 全通过。
- 从 v2.1.0 升级、sysupgrade 保留 `data/`、出厂复位重建，三条路径都验证。

### 10.4 安全

- 未登录访问 `/api/v2/*` 返回 401。
- 非 LAN 网段访问被拒。
- 跨站请求被 CSRF 拦截。

---

## 11. 风险与缓解

| 风险 | 等级 | 缓解 |
|---|---|---|
| uhttpd 拒绝执行 cgi 软链 | 高 | Phase 0 先验证；失败改 wrapper |
| 路径常量漏改导致运行期找不到文件 | 高 | 先收敛 `GFC_ROOT`，构建期静态扫描硬编码 |
| sysupgrade 丢 `data/` | 高 | 保留清单 + 升级前自动备份 |
| UCI 匿名 section 导致 diff 误报 | 中 | 先规范命名 section，只对托管对象做 diff |
| 双写 UCI 再次出现 | 中 | configsvc 唯一写入口 + 脚本审计 |
| 前端体积超预算 | 中 | Phase 0 出体积基线，超限裁剪依赖 |
| PAM 缺失导致登录不可用 | 中 | 回退到本地 root 密码校验，不依赖额外包 |
| 漂移告警过多造成疲劳 | 中 | 只对托管对象告警；合并事件；阈值提示 |

---

## 12. 待确认事项

Q1–Q6 已于 2026-12-02 全部答复并固化为 D11–D17 决策。剩余实现细节：

| # | 事项 | 需要谁确认 |
|---|---|---|
| N1 | geo-ip 数据库来源（MaxMind / ip2location / 自建）与刷新方式 | 评审 / 平台 |
| N2 | 平台应用目录的规则 schema 与版本治理由谁维护 | 平台 |
| N3 | FQDN 解析与 Unbound / DNS 的集成方式（避免双解析） | 评审 |
| N4 | 日志持久化配额默认值与超限策略（丢新 / 丢旧） | 运维 |
| N5 | 地址池 CIDR 段物理分离的具体划分规则 | 产品 / 评审 |

---

## 13. 文档同步清单（拟改，不在本文件执行）

- `README.md`：目录与入口说明
- `docs/ARCHITECTURE.md`：配置来源与对象库
- `docs/CLIENT_DEPLOY.md`、`docs/NETWORK_APPLY.md`：路径与回滚流程
- `gfc-client/deploy/immortalwrt/README.md`、`BUILD-FIRMWARE.md`：构建与升级
- 新增 `docs/BOX_LAYOUT.md`（或并入 ARCHITECTURE）：`/gfc-client` 目录约定
- 新增 `docs/ADDRESS_OBJECTS.md`：地址对象与应用库模型
- 新增 `docs/LOGGING.md`：日志留存与持久化
