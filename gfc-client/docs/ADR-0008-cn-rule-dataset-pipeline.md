# ADR-0008 CN 规则数据生产线（nft CN-IP / unbound CN-Domain 在线更新）

- **状态**: 已批准，实施中（2026-12-29）
- **日期**: 2026-12-29
- **关联文档**: [PROJECT_CONSTRAINTS.md](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)、[NFT_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/NFT_ARCHITECTURE.md)、[UNBOUND_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/UNBOUND_ARCHITECTURE.md)、[方案草案](../draft/cn-rule-update-design.md)
- **提出背景**: CN 分流依赖两份数据 —— nft 侧 `china_ip_list.txt`（决定 `TO_CN` 与透明模式 `no_steal_dst`）与 unbound 侧 `cn.unbound.conf`（国内域名转发）。两份都是**仓库内静态文件**，没有任何同步机制、没有生成器、没有 UI、没有校验与回滚。每次上游变动都要「改仓库 → 重编 runtime → OTA 刷盒」，运维成本高且无法审计。本 ADR 固化"数据生产线 + 三层落盘 + 联动应用"的架构决策。

---

## 1. 现状事实（2026-12-29 实测核查）

### 1.1 两份数据

| 项 | nft 侧 CN IP | unbound 侧 CN 域名 |
|---|---|---|
| 文件 | `share/easymosdns/rules/china_ip_list.txt` | `share/unbound/conf.d/cn.unbound.conf` |
| 体积 | 147,574 B / 9,432 行 | 5,875,171 B / 252,029 行 |
| 有效条目 | **IPv4 7,419 + IPv6 2,013** | **63,007 个 forward-zone**（每 zone 4 行） |
| Git 最后变更 | `5423b79` 2026-06-13 | `8789f9d` 2026-07-20 |
| 生产者 | 无（静态文件） | **无（离线手工产物，过程已丢失）** |

### 1.2 实测：IPv6 是死重量

- 两个消费点都只读 IPv4：[gfc-routing.sh:1987](../../gfc-client/deploy/immortalwrt/gfc-routing.sh) / [:2544](../../gfc-client/deploy/immortalwrt/gfc-routing.sh) 的 awk 正则 `^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+`；`policyrouting.ParseGeoIPText` 解析失败即跳过 IPv6。
- 即每次 `gfc-routing start` 读 9,432 行只为得到 7,419 条，**2,013 行（21%）纯属 I/O 浪费**。
- 现网 `no_steal_dst` 实测 7,424 元素，与 IPv4 行数吻合（差异来自 RFC1918/127 剔除）。

### 1.3 实测：候选上游源对比（现抓现算，非估算）

| 源 | 文件 | IPv4 条数 | 覆盖地址数 | 结论 |
|---|---|---|---|---|
| **fernvenue/chn-cidr-list** | `ipv4.txt` | **5,626** | 345,709,312 | **选定主源** |
| Loyalsoldier/geoip | `text/cn.txt` | 4,111 | 285,107,711 | 少 1.28 亿地址，会误判国内段 |
| gaoyifan/china-operator-ip | `ip-lists/china.txt` | 4,109 | 285,236,991 | 只覆盖三大运营商主干 |
| 现网文件 | `china_ip_list.txt` | 7,419 | 355,347,497 | 含 892 条 /25–/32 碎片 |

- fernvenue 首 5 行与现网文件逐字节一致（同源血统）；`43.240.128.0/21` 被其超网覆盖。
- 现网有、上游无的部分：按**地址空间差集的最小 CIDR 覆盖**计为 **956 条 / 1,143 万地址**（占现网 3.2%）。注意：逐条求和会因 /10 与旗下 /12 重叠而重复计数得到 2,264 万，不可用；逐条"不被上游完整覆盖"的现网条目为 2,496 条。明细见 `docs/draft/cn-ip-extra-review-20261229.csv`。
- 对这 956 条做 APNIC RDAP 归属核查：**RDAP=CN 的仅 54 条 / 567.7 万地址**；其余约 576 万地址为境外归属，其中阿里云海外（ASEPL-SG 等）合计约 **468 万地址**被现网 CN 表当作"国内直连"。
- fernvenue 有 **622 条 / 1,159 万地址**现网没有。
- `现网 ∪ fernvenue` 聚合后 = **6,443 条 / 3.571 亿地址**：比现网 7,419 条**更少**、覆盖**更多**。
- 结论：换源 + 聚合后集合元素数**下降**，此前"会涨到 2 万+"的估计被实测否证。

### 1.4 实测：CN 域名的规模落差

| 项 | 条数 |
|---|---|
| 现网 `cn.unbound.conf` zone 数 | 63,007（规范化去尾点后 63,007，父域剪枝后 62,980） |
| 上游 `dnsmasq-china-list/accelerated-domains.china.conf` | 107,611（去重后 107,611，父域剪枝后 107,592） |
| 交集 | 46,319（现网 16,688 条上游没有；上游 61,292 条现网没有） |

- 上游全量会带来 **+70% zone 数**（约 10 MB 配置），unbound reload 抖动与内存占用同步上升。
- 因此**不允许静默全量替换**：超过阈值必须显式确认（见 D6）。

### 1.5 关键约束（决定方案形态）

| # | 事实 | 位置 | 后果 |
|---|---|---|---|
| A | Render 每次从 bundle 覆盖 `/etc/unbound/conf.d/cn.unbound.conf` | [unbound.go `EnsureTree` syncAlways](../../gfc-client/internal/render/unbound/unbound.go) | 只改生效位置的数据会被下次渲染打回 |
| B | OTA `install.sh` 把 `/gfc-client/app/share` 整体 mv 成 `.bak` 再拷新 | [pack-runtime.sh](../../gfc-client/deploy/immortalwrt/pack-runtime.sh) | 写进 app 目录的运行期数据会被 OTA 冲掉 |
| C | CN IP 有两个事实源：nft 用 `china_ip_list.txt`，`policyrouting.LoadCountryCIDRs("cn")` 优先 `$GFC_LIB/rules/geoip/cn.txt` | [geoip.go](../../gfc-client/internal/policyrouting/geoip.go) | 同一次"国内判定"可能命中两份不同数据 |
| D | 国内 DNS 主备靠字符串替换 `223.5.5.5` / `119.29.29.29` | [unbound.go `patchDomesticInclude`](../../gfc-client/internal/render/unbound/unbound.go) | 生成器必须原样保留这两个地址作占位 |
| E | 纯 CIDR 无生成器 → 不可复现 | — | 本 ADR 的核心是重建生产线，不是加按钮 |

---

## 2. 决策

| 编号 | 决策 |
|---|---|
| **D1** | **单一生产线**：`fetch → normalize → validate → manifest → 原子替换 → apply`。构建期（`gfc-bootstrap rules gen`）与运行期（API）调**同一函数**，禁止出现第二种产物形态 |
| **D2** | **三层落盘 + 覆盖层优先**：捆绑默认 `$GFC_ROOT/share/rules/…`（构建期产出，OTA 会替换）→ 运行期覆盖层 `$GFC_ETC/rules/…`（持久，OTA 保留，**优先级更高**）→ 生效位置（nft 集合 / `/etc/unbound/conf.d/`）。解决 A、B |
| **D3** | **只产出 IPv4 且做聚合**：IPv6 不入库；输出等价 `ipaddress.collapse_addresses` |
| **D4** | **CN IP 主源 = `fernvenue/chn-cidr-list` 的 `ipv4.txt`**，并 `∪ $GFC_ETC/rules/cn_ip_extra.txt`（本地增量白名单，人工核定，不参与自动更新）。源可用 `GFC_CNIP_SOURCE` 覆盖 |
| **D5** | **CN IP 更新必须联动**：重建 `TO_CN`（`flush set` + `add element` 同一 `nft -f` 事务）+ 回灌 `no_steal_dst`（透明模式下走 `refresh_trans` → `apply_trans_netdev` → `fill_netdev_no_steal`）。**不新增/改名任何表、链、mark、hook** |
| **D6** | **CN 域名生产线重建 + 规模护栏**：条数变化超过 ±50%（或超过 `max_entries`）时，未带 `confirm` 一律拒绝并回显预估条数，由管理员在 UI 二次确认。默认拒绝上游全量（63,007 → 107,592 属 +70%） |
| **D7** | **校验与回滚是一等公民**：结构校验、条数下限、锚点抽查、UTF-8/LF、体积上限；备份保留最近 5 份；apply 失败自动回滚并重放 |
| **D8** | **自动更新默认关闭**：仅手动 + 可选定时（低峰），开启需二次确认 |
| **D9** | **修正误导命名**：`POST /dns/unbound/update` 语义收敛为"仅重新渲染 + reload"，前端"更新 easymosdns"改为"重新渲染并重载 DNS" |
| **D10** | **构建期永不联网（`GFC_RULES_GEN=0` 为默认）**：数据更新责任归运行期 UI。仓库内的 `china_ip_list.txt` 已于 2026-12-29 一次性重出并入库（6,443 条纯 IPv4，含 956 条白名单），此后编译不再拉上游、不依赖 go 与网络。仅当人工显式 `GFC_RULES_GEN=1` 才在打包时刷新 |

---

## 3. 设计

### 3.1 落盘与优先级

| 层 | 路径 | 写入方 | OTA 后 |
|---|---|---|---|
| 捆绑默认 | `/gfc-client/app/share/rules/china_ip_list.txt`<br>`/gfc-client/app/share/unbound/conf.d/cn.unbound.conf` | 构建期 | 被新镜像替换（兜底基线） |
| 运行期覆盖 | `/gfc-client/data/rules/china_ip_list.txt`<br>`/gfc-client/data/rules/cn.unbound.conf`<br>`/gfc-client/data/rules/cn_ip_extra.txt`<br>`/gfc-client/data/rules/manifest-*.json` | 运行期 API | **保留** |
| 生效位置 | `inet gfc TO_CN`、`netdev gfc_trans no_steal_dst`<br>`/etc/unbound/conf.d/cn.unbound.conf` | apply | 按覆盖层优先重新落盘 |

优先级：**`GFC_CN_IP_LIST` 显式环境变量 > 覆盖层 > 捆绑默认**。

### 3.2 联动契约

```
CN IP:     覆盖层写入成功
           → nft flush set inet gfc TO_CN + add element（同一事务，200 条/批）
           → 透明模式：refresh_trans（重建 netdev gfc_trans，含 no_steal_dst 回灌）
           → 失败：回滚文件 + 重放（不允许停在半截状态）

CN 域名:   覆盖层写入成功
           → Render（覆盖层优先落盘到 /etc/unbound/conf.d/）
           → ReloadDNS
           → 失败：回滚文件 + 再次 reload
```

`no_steal_dst` 铁律（沿用 2.3.3-r1 透明桥故障教训）：**单 IP 与覆盖它的区间不得放进同一 `nft -f` 事务**，`fill_netdev_no_steal` 的 200 条/批独立提交保持不变。聚合后区间变宽，该约束更不可放松。

### 3.3 API

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/rules/datasets` | 两类数据状态：来源、条数、更新时间、sha256 前 8 位、生效层、上次错误 |
| `POST` | `/rules/datasets/:kind/update` | `kind ∈ {cn_ip, cn_domain}`；`confirm:true` 用于越过规模护栏 |
| `POST` | `/rules/datasets/:kind/rollback` | 回滚最近备份；无备份则删除覆盖层回落捆绑 |
| `GET` | `/rules/datasets/:kind/backups` | 备份列表 |

并发：进程内互斥 + `gfc-routing` flock（不引入第二把锁）；数据 sha256 与现网一致时返回 `no_change` 且不 reload。

### 3.4 UI

DNS 服务页新增「规则数据」卡片：两行（国内 IP 库 / 国内域名库），字段为条数·更新时间·来源·生效层·sha256 前 8 位，操作为立即更新 / 回滚 / 查看备份 / 自动更新开关。更新按钮二次确认，文案写明影响面（"将重建 TO_CN 并重灌 no_steal_dst"）。

---

## 4. 风险与缓解

| # | 风险 | 缓解 |
|---|---|---|
| 1 | 聚合后区间变宽，更多单 IP 落入 CN 区间 → nft 事务冲突 | 保留逐批独立提交 + bypass 后置添加；纳入回归用例 |
| 2 | unbound 63k→107k zone 时 reload 抖动与内存上升 | D6 规模护栏 + 默认拒绝 + 低峰手动 |
| 3 | 上游改格式/宕机 | 三层校验 + 条数下限 + 现网不动 + `last_error` 可见 |
| 4 | 覆盖层被 Render/OTA 打回 | D2 设计 + 验证清单第 9 步 |
| 5 | 用户自定义规则被大列表覆盖 | 更新前冲突审计 + diff 展示 |
| 6 | CN IP 双事实源不一致 | `geoip/cn.txt` 若存在必须与覆盖层同源，否则以覆盖层为准并告警 |

---

## 5. 验证清单

1. 单测：CIDR 合并、dnsmasq→unbound 转换（含默认 DNS 替换为 223.5.5.5/119.29.29.29）、校验器拒绝空/腰斩/非法行/BOM/CRLF、回滚路径。
2. 盒子：基线记录 `TO_CN` / `no_steal_dst` 元素数与 unbound reload 抖动窗口。
3. `cn_ip` 更新：测装载耗时与下联抖动；`no_steal_dst` 元素数与新文件条数一致。
4. `cn_domain` 更新：不确认时被护栏拒绝；确认后 reload 后国内解析正常。
5. 故障注入：上游 404、生成物 3 条 → 现网不动。
6. 回滚演练：`TO_CN` / `no_steal_dst` / DNS 回到基线。
7. OTA 演练：更新后刷 runtime 包，覆盖层数据不被冲掉。

---

## 7. 实测记录与踩坑（2026-12-29，盒子 192.168.50.21，transparent）

| # | 现象 | 结论 / 处置 |
|---|---|---|
| 1 | 首次 `reload-cn` 后立刻读 `no_steal_dst` 只有 2604，看似"整表回滚" | **不是故障，是采样过早**。`fill_netdev_no_steal` 按 200 条/批独立提交，回灌是渐进过程；实测 11 秒收敛（采样：604 → 1804 → 3004 → 4204 → 5204 → 6204 → 6448）。UI 与排障口径必须按"回灌中"看待，不能立刻判定失败 |
| 2 | 固件里**没有 `nohup`**（busybox 精简） | 后台执行改用 `setsid`（`setsid y / nohup n / start-stop-daemon y`）。远程验证脚本已改 |
| 3 | 只替换 `gfc-routing.sh`、镜像仍是旧路径时，`CN_LIST` 会解析到不存在的文件 → 下次 `start` 落成**空 TO_CN** | 脚本增加第三级兜底 `$GFC_ROOT/share/easymosdns/rules/china_ip_list.txt`；上盒前同时把新数据放到新捆绑路径 |
| 4 | 透明模式 `reload-cn` 会重建 netdev 表，`no_steal_dst` 存在约 10 秒的不完整窗口 | 期间 CN 目的流量可能被劫持进隧道（非断网）。更新入口必须低峰 + 二次确认；后续可评估放大批次或单事务回灌（须重新验证 2.3.3-r1 的事务约束） |

**上盒验证结果（同数据幂等重跑）**：`TO_CN` 7,419 → 6,443（稳定），`no_steal_dst` 7,424 → 6,448 稳定，`in_isp`/`in_cpe` 链在位，`table 2022` default 正常，unbound 正常，盒上 curl 国内 200/0.24s、国际 200/0.97s；回滚（删覆盖层回落捆绑）后仍为 6,443/6,448，无整表回滚、无链条丢失。

## 8. 未决事项

1. ~~`cn_ip_extra.txt` 首版由谁核定~~ **已决（2026-12-29）**：采用"全量 956 条"口径，零行为变化；已入库 `gfc-client/share/rules/cn_ip_extra.txt`。重出验证：6,443 条 / 3.5715 亿地址，**现网原 7,419 条 100% 被新清单覆盖**，另多覆盖 179.8 万地址。待办：阿里云海外约 468 万地址被当"国内直连"的口径问题另立议题。
2. CN 域名上游全量（107,592）是否接受，需盒子实测 reload 抖动与内存后决定；决定前 D10 生效。
3. 镜像是否继续内嵌默认数据 —— 保留（离线兜底），改由流水线生成。
4. **自动更新定时器未实现**：本轮只提供手动更新 + 回滚（默认无自动），D8 的"可选定时"留待下一轮（复用 agent 轮询 + settings 字段，开启需二次确认）。
