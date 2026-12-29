# CN 规则数据（nft CN-IP / unbound CN-Domain）在线更新通道 — 方案（草案）

- 创建日期：2026-12-29
- 状态：**方案已定**（2026-12-29 决策见 §12），待批准开工；未改任何代码
- 是否升级为 ADR：**是**（已拍板，见 §12）
- 涉及模块：nft 数据面（只读消费，不改表/链/mark/hook） / DNS（unbound） / API / UI / 构建打包

---

## 0. 先回答三个问题

**（1）现在是谁在更新 `china_ip_list.txt`？——没有人，AI 也没有。**

`gfc-client/share/easymosdns/rules/china_ip_list.txt` 是**仓库内的静态文件**：

```
git log -1 -- gfc-client/share/easymosdns/rules/china_ip_list.txt
5423b79  2026-06-13 18:11:13 +0800  fix(gfc-client): bootstrap idle dataplane and bundle easymosdns on install
```

工作区对该文件无任何修改。**它没有任何同步机制**，不会自己变新。

**（2）那"新功能镜像里含 `43.240.128.0/21`"是怎么回事？——是我表述错了，向你更正。**

`43.240.128.0/21` 本来就在这份 2026-06-13 的静态文件里（已核对，逐行匹配命中）。你昨天刷的镜像里出现它，只能说明**文件一直包含它**，不能说明镜像"捆绑了新版"。我此前的说法不成立。

同样地，`gfc-client/share/unbound/conf.d/cn.unbound.conf` 也是静态文件，最后变更 `8789f9d 2026-07-20`（把 google.com 从国内转发里删掉），**5,875,171 B / 252,029 行 / 约 5 万条 forward-zone**。

**（3）现状缺 UI、更新靠改仓库重编译 —— 同意，这是个结构性缺口，应当补一条数据生产线。**

现在"更新的唯一路径"是：改仓库文件 → 重新构建 runtime 包 → OTA 刷盒 → 生效。每次域名/IP 变动都要走一遍全链路，且没有校验、没有回滚、没有可比对的状态。

---

## 1. 现状与缺口

### 1.1 两套数据，两套消费者

| | nft 侧 CN IP | unbound 侧 CN 域名 |
|---|---|---|
| 文件 | `share/easymosdns/rules/china_ip_list.txt` | `share/unbound/conf.d/cn.unbound.conf` |
| 规模 | 147,574 B / 9,432 行，其中 **IPv4 7,419 条 + IPv6 2,013 条** | 5,875,171 B / **252,029** 行（约 5 万 zone） |
| 格式 | `1.0.1.0/24`（纯 CIDR，一行一条） | `forward-zone:` + `name:"x.cn"` + `forward-addr: 223.5.5.5` / `119.29.29.29` |
| 生效方式 | 灌 nft 集合 `TO_CN` + `no_steal_dst` | `unbound reload` |
| 生效位置 | `inet gfc TO_CN`、`netdev gfc_trans no_steal_dst` | `/etc/unbound/conf.d/cn.unbound.conf` |

### 1.2 数据文件的实际消费点（迁移时必改）

| 消费点 | 位置 | 说明 |
|---|---|---|
| shell 主消费 | [gfc-routing.sh:339-341](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L339-L341) | `CN_LIST` 三级 fallback：`GFC_CN_IP_LIST` → `$GFC_ROOT/share/easymosdns/rules/` → `$GFC_ETC/rules/` |
| `TO_CN` 灌入 | [gfc-routing.sh:2539-2553](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L2539-L2553) | awk 提取 + 生成 `nft add element inet gfc TO_CN` |
| `no_steal_dst` 灌入 | [gfc-routing.sh:1978-1990](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L1978-L1990) | `fill_netdev_no_steal`，取 CN 列表剔除 RFC1918/127 后装入 `netdev gfc_trans no_steal_dst` |
| Go 侧 | [geoip.go:70-80](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/geoip.go#L70-L80) | `geoipBundledFallback`：`cn` 缓存缺失时回退到捆绑 china_ip_list |
| Python 生成器 | [gen-nft-policy.py:102,104](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/gen-nft-policy.py#L102-L104) | 另有 226 行、680 行的缺失告警 |

### 1.3 关键发现（决定方案形态，非零起点）

**A. `cn.unbound.conf` 全仓没有生成器。** 只有消费引用（`unbound.go`、`verify-dataplane-dns.sh`、`manager.go`），没有任何脚本/程序生产它。5.87 MB 是**离线手工产物，生成过程已丢失、不可复现**。所以这次的核心不是"加个按钮"，而是**重建数据生产线**。

**B. `Render` 会覆盖运行期改动。** [unbound.go:129-140](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/render/unbound/unbound.go#L129-L140) 把 `cn.unbound.conf` 放在 `syncAlways` 里：**每次 Render 都从 bundle 覆盖 `/etc/unbound/conf.d/`**。若运行期只改 `/etc/unbound/conf.d/`，下一次渲染就被打回旧数据 —— 这是很多"改了没生效/改了又回退"的根因。

**C. OTA 会清掉 app 目录。** [pack-runtime.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/pack-runtime.sh) 生成的 `install.sh` 把 `/gfc-client/app/share` 整体 `mv` 成 `.bak` 再拷新。**运行期下载的数据绝不能只写进 `/gfc-client/app/share`**，必须落到持久化的数据目录。

**D. CN IP 存在两个独立事实源。** nft `TO_CN` 用 `china_ip_list.txt`；而 `policyrouting` 的 `LoadCountryCIDRs(cfg,"cn")` 优先读 `$GFC_LIB/rules/geoip/cn.txt`（可由 [geoip.go SyncCountries](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/geoip.go#L149-L190) 从 `Loyalsoldier/geoip` 下载合并），**缺失才**回退捆绑文件。同一次"国内判定"可能命中两份不同数据 → 必须收敛成单一事实源。

**E. 国内 DNS 主备是"占位符字符串替换"。** [unbound.go:309-329](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/render/unbound/unbound.go#L309-L329) `patchDomesticInclude` 用 `strings.Replacer` 把 `223.5.5.5` / `119.29.29.29` 换成用户配置。**生成器必须原样保留这两个地址作为占位**，否则用户的"国内 DNS 主备"设置失效。

**F. 现文件的 21% 是 IPv6，而两个消费点都会把它丢掉（纯死重量）。** 实测 `china_ip_list.txt` 共 9,432 行 = **7,419 行 IPv4 + 2,013 行 IPv6**（IPv6 全部聚在文件尾部，如 `2001:250::/30`…`240f:c000::/24`）。而：

- [gfc-routing.sh:1987](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L1987) 与 [:2544](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L2544) 的 awk 正则 `^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+\/[0-9]+` **只匹配 IPv4**；
- [geoip.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/geoip.go) 的 `ParseGeoIPText` 里 `normalizeIPOrCIDR` 失败即跳过 IPv6。

即：每次 `gfc-routing start` 都要读 9,432 行，只为得到 7,419 条，**2,013 行是纯 I/O 与解析浪费**，且这正好印证"我们只用 IPv4"。生产线输出应**只出 IPv4**。（另注：现网 `no_steal_dst` 实测 7,424 个元素，与 IPv4 行数 7,419 基本吻合，差异来自 `<` 剔除 RFC1918/127 的部分。）

### 1.4 已有的半成品能力（复用，不重造）

| 能力 | 位置 | 现状 |
|---|---|---|
| `POST /dns/unbound/cn/sync` | [manager.go:267-281](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/unboundmgr/manager.go#L267-L281) | 仅"从本地 bundle 拷到 `/etc/unbound/conf.d/`"，**不下载** |
| `POST /dns/unbound/cn/backup` / `/restore` | [server.go:342-343](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/server.go#L342-L343) | 可用，备份目录 `$GFC_LIB/dns-backups` |
| `POST /dns/unbound/update` | [server.go:337](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/server.go#L337) | **名字误导**：只 `Render + ReloadDNS`，不下载任何东西 |
| `POST /rules/update` | [server.go:387](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/server.go#L387) | **真下载**（MetaCubeX meta-rules 的 geoip/geosite → `.srs`），可作为"下载型更新"的实现范本 |
| `POST /policy-routing/geoip/sync` | [policy_routing.go:382-419](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/api/policy_routing.go#L382-L419) | **真下载**国家 CIDR 文本（Loyalsoldier），带合并 + index |
| DB 字段 `easymosdns_auto_update` 等 | `internal/store/store.go` | **全仓无消费方**（死字段） |
| 前端按钮 | [dns-service/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/network/dns-service/index.vue) | "同步内置最新 CN 列表" / "更新 easymosdns"（后者按上面第 3 行，实际只是 reload） |

**结论：下载器、备份器、合并器、reload 都已有，缺的是"把它们串成一条可校验、可回滚、可观测的生产线"，以及统一的落盘位置。**

---

## 2. 数据生产线设计

### 2.1 五段式流水线

```
①fetch(上游, 带 ETag/超时/大小上限)
   → ②normalize(格式归一: CIDR 文本 / dnsmasq server= 语法)
   → ③validate(结构 + 条数下限 + 抽样 + 可选 sha256 白名单)
   → ④manifest(来源/时间/条数/sha256/发生器版本)
   → ⑤atomic install(备份→写.tmp→fsync→rename)
   → ⑥apply(联动: nft 回灌 + TO_CN 重建 / unbound reload)
   失败任一环节：保留现网数据不变，记录 last_error
```

**强制原则：现网数据在 ⑤ 成功前一直可用；⑥ 失败则自动回滚到 ④ 之前的备份并重放 apply。**

### 2.2 上游源（已用真实数据实测选定）

四个候选源的实际测量（2026-12-29，全部抓取后本地计算，非估算）：

| 源 | 文件 | IPv4 条数 | 覆盖地址数 | 与现网文件比对 |
|---|---|---|---|---|
| **fernvenue/chn-cidr-list** | `ipv4.txt` | **5,626** | 345,709,312 | 现网有 899 条 / 2,264 万地址它覆盖不到；它有 622 条 / 1,159 万地址现网没有 |
| Loyalsoldier/geoip | `release/text/cn.txt` | 4,111 | 285,107,711 | 少 1.28 亿地址，**主源不可用**（会把大量国内段误判为海外） |
| gaoyifan/china-operator-ip | `ip-lists/china.txt` | 4,109 | 285,236,991 | 同上，只覆盖三大运营商主干，**不可用** |
| 现网捆绑文件 | `china_ip_list.txt` | 7,419 | 355,347,497 | 含 892 条 /25–/32 碎片 + 2,013 条 IPv6 |

**结论：主源选 `fernvenue/chn-cidr-list` 的 `ipv4.txt`。** 理由：

1. **纯 IPv4**（`ip.txt` 才是 v4+v6 混合，`ipv4.txt` 干净），正好符合"只用 IPv4"。
2. **已聚合**：最低到 `/24`，零 `/25`–`/32` 碎片，直接灌 nft 集合更省。
3. 有 GitLab / CODEBERG 镜像，且仓库活跃（最近提交 2026-12-23）。
4. 首 5 行与现网文件完全一致（`1.0.1.0/24`、`1.0.2.0/23`、`1.0.8.0/21`、`1.0.32.0/19`、`1.1.0.0/24`），同源血统，切换风险低；`43.240.128.0/21` 也被它的超网覆盖（已校验 `True`）。

**但单用主源会丢地址空间，所以要加一层增量**

实测（2026-12-29，明细见 `cn-ip-extra-review-20261229.csv`）：现网有、上游无的地址空间，按**最小 CIDR 覆盖**计 **956 条 / 1,143 万地址**（占现网 3.2%）。逐条求和会因 /10 与其下 /12 重叠而重复计数得 2,264 万，勿用。RDAP 归属核查：其中 RDAP=CN 仅 54 条 / 567.7 万地址，其余为境外归属，阿里云海外（ASEPL-SG 等）约 468 万地址被现网当成国内直连。

```
上游主源 (fernvenue ipv4.txt)
  ∪ 本地增量白名单 $GFC_ETC/rules/cn_ip_extra.txt（人工核定，随镜像/OTA 走）
  → collapse/merge（ipaddress.collapse_addresses 等价实现）
  → 输出纯 IPv4 已聚合清单
```

实测：`现网 ∪ fernvenue` 聚合后 = **6,443 条 / 3.571 亿地址**，比现在的 7,419 条**更少**、覆盖**更多**。也就是说换源 + 聚合后 `TO_CN` / `no_steal_dst` 的元素数会**下降**（约 7.4k → 6.4k），装载更快，不存在"涨到 2 万+"。

> `cn_ip_extra.txt` 首版由一次性比对生成（956 条，见 `cn-ip-extra-candidate-20261229.txt`），人工核定后入库。**它不参与自动更新**，只在主源不足以覆盖时兜底。

| 数据 | 源 | 备注 |
|---|---|---|
| CN 域名 | `felixonmars/dnsmasq-china-list` 的 `accelerated-domains.china.conf` | **默认 DNS 是 `114.114.114.114`，生成时必须改写成项目现用的 `223.5.5.5` + `119.29.29.29`**（见 §1.3-E） |

> 备选（不改代码即可切换）：`GFC_CNIP_SOURCE` 环境变量可指向任意镜像（GitLab / CODEBERG / 自建）。`policyrouting` 里已有的 `GFC_GEOIP_TEXT_BASE` 与之同构，二者共用 `ParseGeoIPText` 的解析/合并实现。

### 2.3 落盘位置（三层，这是方案的关键）

| 层 | 路径 | 谁写 | OTA 后 |
|---|---|---|---|
| 捆绑默认（镜像内） | `/gfc-client/app/share/rules/china_ip_list.txt`<br>`/gfc-client/app/share/unbound/conf.d/cn.unbound.conf` | 构建期 | 被替换为新镜像的版本（正常，作为兜底基线） |
| **运行期覆盖（持久）** | `$GFC_ETC/rules/china_ip_list.txt`<br>`$GFC_ETC/rules/cn.unbound.conf` | 运行期更新 API | **保留**（`/gfc-client/data` 在 overlay 上） |
| 生效位置 | nft 集合（内存态，由 apply 重建）<br>`/etc/unbound/conf.d/cn.unbound.conf` | apply | 由 Render 从"覆盖层优先"重新落盘 |

**优先级统一为：运行期覆盖 > 捆绑默认。** 消费方改造点：

- shell：[gfc-routing.sh:339-341](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L339-L341) 把 `$GFC_ETC/rules/` 提到捆绑路径**之前**（现在顺序相反）。
- Go：[geoip.go:70-80](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/geoip.go#L70-L80) 回退列表同步调整，且 `cn.txt` 缓存与 `china_ip_list.txt` 二选一作为唯一事实源（见 §6.1）。
- Render：[unbound.go:129-140](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/render/unbound/unbound.go#L129-L140) `syncAlways` 改为"覆盖层存在则用覆盖层，否则用 bundle"，**避免 §1.3-B 的打回**。

> `share/rules/` 目录已存在（现放 `geoip-cn.srs` 等），因此中文名归位 `share/rules/china_ip_list.txt` 是自然选择，且 [pack-runtime.sh:98](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/pack-runtime.sh#L98) 的 `cp -a "$ROOT/share"` 会自动带上，**打包脚本无需新增行**。

### 2.4 校验规则（拒绝即中止，现网不动）

| 检查 | CN IP | CN 域名 |
|---|---|---|
| 行数下限 | ≥ 5,000 条 CIDR | ≥ 20,000 条 zone |
| 格式 | 每行严格 `a.b.c.d/len`，非法行直接失败（不做静默跳过） | 每个 zone 必须 5 行结构完整、`name:` 非空 |
| 语义 | 必须含 `1.0.1.0/24`、`36.0.0.0/22` 之类已知稳定锚点 ≥ 2 条 | 必须含 `baidu.com`、`qq.com` 等锚点 |
| 规模突变 | 条数与上一版偏差 > ±50% 需 `force=true` | 同 |
| 编码/换行 | UTF-8 无 BOM，LF | 同 |
| 大小上限 | 16 MiB | 64 MiB |

### 2.5 manifest（每份数据一个，供 UI 与排查）

```json
{
  "kind": "cn_ip",
  "source_url": "https://.../chn-cidr-list/.../china_ip_list.txt",
  "fetched_at": "2026-12-29T10:00:00+08:00",
  "upstream_sha256": "…",
  "out_sha256": "…",
  "entries": 6443,
  "prev_entries": 7419,
  "generator_version": "2.3.4",
  "applied_at": "2026-12-29T10:00:03+08:00",
  "apply_result": "ok",
  "last_error": ""
}
```

存放：`$GFC_ETC/rules/manifest-cn_ip.json` / `manifest-cn_domain.json`（供前端展示与幂等判断）。

### 2.6 备份与回滚

- 备份：`$GFC_LIB/backups/rules/{cn_ip,cn_domain}-<UTC时间戳>`，保留最近 5 份。
- 回滚 = 拷贝备份 → 覆盖到"运行期覆盖层" → 重放 apply（§3）。
- 没有备份时（首次运行）回滚退化为"删除覆盖层，回落到捆绑默认"。

---

## 3. apply 联动契约

### 3.1 CN IP 更新后（必须做两件事，缺一即"看起来更了但没生效"）

1. **重建 `TO_CN`**：`nft flush set inet gfc TO_CN` + 批量 `nft -f` 装新元素（沿用 [gfc-routing.sh:2539-2553](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L2539-L2553) 的生成方式）。
2. **回灌 `no_steal_dst`**：走 `fill_netdev_no_steal`（[gfc-routing.sh:1978-1990](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L1978-L1990)），**沿用既有"剔除 RFC1918/127、单 IP 与覆盖它的区间不得同事务"的约束**（这正是 12-28 那次透明桥断网的根因，见 `docs/draft/transparent-dataplane-reload-storm-fix.md` 与对应 Lessons）。

**不新增任何表/链/mark/hook**，只做"灌元素"这一种操作。

### 3.2 CN 域名更新后

`Render()`（会从覆盖层落盘到 `/etc/unbound/conf.d/`）→ `ReloadDNS`。**不要**只拷文件不 reload。

### 3.3 幂等与并发

- apply 复用 `gfc-routing` 的 flock（`/var/run/gfc-routing.lock`），不引入第二把锁。
- 同一 kind 的更新串行（进程内互斥 + 落盘 `.lock`），并限制"最小更新间隔"防止连点。
- 若数据 sha256 与现网一致 → 直接返回 `no_change`，不 reload（避免无谓抖动）。

### 3.4 失败处理

| 失败点 | 行为 |
|---|---|
| fetch/normalize/validate | 现网完全不动，写 `last_error` |
| 原子替换 | 现网不动（rename 前失败） |
| TO_CN 重建 | 回滚数据文件 + 用备份重新灌回 `TO_CN`，**不允许停在半截状态** |
| unbound reload | 回滚文件 + 再次 reload 到备份版本；若第二次仍失败，标记 `dns_degraded` 并在 UI 告警 |

---

## 4. 路径迁移清单（china_ip_list.txt 归位）

| # | 文件 | 改动 |
|---|---|---|
| 1 | `gfc-client/share/easymosdns/rules/china_ip_list.txt` | **移动**到 `gfc-client/share/rules/china_ip_list.txt`（`git mv`，保留历史） |
| 2 | [gfc-routing.sh:339-341](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L339-L341) | 新顺序：`GFC_CN_IP_LIST` → `$GFC_ETC/rules/` → `$GFC_ROOT/share/rules/` |
| 3 | [geoip.go:75-76](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/geoip.go#L75-L76) | 回退路径改为 `share/rules/` + `$GFC_ETC/rules/` |
| 4 | [gen-nft-policy.py:102,104](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/gen-nft-policy.py#L102-L104) | 同 §2.3 优先级；226/680 行告警文案同步 |
| 5 | [pack-runtime.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/pack-runtime.sh) | **无需改**（`cp -a "$ROOT/share"` 已覆盖） |
| 6 | [deploy/immortalwrt/README.md:189](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/README.md#L189)、`gfc-client/docs/GATEWAY_CORE.md:44` | 文档路径更新 |

---

## 5. 新增 / 调整 API

统一到一类资源，避免又是"每个功能一个怪名字"：

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/rules/datasets` | 两类数据的状态：来源/条数/更新时间/sha256 短码/上次错误/是否覆盖层生效 |
| `POST` | `/rules/datasets/:kind/update` | `kind ∈ {cn_ip, cn_domain}`；body 可带 `force:true`；**异步任务 + 返回 task_id** |
| `POST` | `/rules/datasets/:kind/rollback` | 回滚到最近备份（或删除覆盖层回落捆绑） |
| `GET` | `/rules/datasets/:kind/backups` | 备份列表 |
| `GET` | `/tasks/:id` | 任务进度/结果（若现有任务机制已有，复用） |

**同时修正两处误导命名（本轮范围内，已拍板）：**

- `POST /dns/unbound/update` → 保留但改为"仅重新渲染+reload"的明确语义，前端按钮文案不再是"更新 easymosdns"。
- `POST /dns/unbound/cn/sync` → 语义收敛为"从覆盖层/捆绑重新同步到生效位置"，不再暗示"拉取最新"。

DB：新增 `rules_auto_update`、`rules_auto_update_hour`（低峰时刻），复用/清理现有 `easymosdns_*` 死字段（见 §12 待定）。

---

## 6. 两份数据的一致性约束

**6.1 CN IP 单一事实源。** 改造后 `china_ip_list.txt`（覆盖层/捆绑）是**唯一权威**；`$GFC_LIB/rules/geoip/cn.txt` 若存在，必须由同一流水线生成（同 sha256），否则以 `china_ip_list.txt` 为准并告警。避免 §1.3-D 的"两套国内判定"。

**6.2 CN 域名不与自定义规则打架。** 大列表刷新后可能把用户放在 `gfc-domestic-forward` / `gfc-block` 里的域名吞掉。更新前用现有 conflict 审计（`PutSnippet` 已实现冲突预检）生成差异报告，UI 展示"本次新增 N 条、与你的自定义规则冲突 M 条"。

---

## 7. UI 变更

在 [dns-service/index.vue](file:///c:/Users/哈哈/sip-proxy/gfc-client/web/src/views/network/dns-service/index.vue) 新增一张「规则数据」卡片（替换现有误导的三个按钮）：

| 行 | 状态列 | 操作 |
|---|---|---|
| 国内 IP 库（nft TO_CN / no_steal） | 条数 · 更新时间 · 来源 · 覆盖层/捆绑 · sha256 前 8 位 | 立即更新 / 回滚 / 查看备份 / 自动更新开关 |
| 国内域名库（unbound） | zone 数 · 更新时间 · 来源 · 生效层 · sha256 | 同上 |

要求：
- 更新过程有进度（fetch → 校验 → 替换 → 灌集合 → reload），任一步失败就地红字给出原因。
- "更新"按钮二次确认（改数据面行为），文案写明影响面（"将重建 TO_CN 并重灌 no_steal_dst"）。
- 顶部展示"数据新鲜度"：超过 N 天未更新给出黄色提示。

---

## 8. 构建期与运行期共用同一条链

**这是本方案最重要的一条工程约束。** 现在 `cn.unbound.conf` 之所以失控，就是因为"构建期产物没有生成器"。

做法：
- 提供 CLI：`gfc-bootstrap rules gen --kind=cn_ip|cn_domain --out=<path>`（与 API 调**同一函数**）。
- `pack-runtime.sh` 打包前调用它刷新 `share/rules/china_ip_list.txt` 与 `share/unbound/conf.d/cn.unbound.conf`；离线/无网时 `--allow-cached` 沿用仓库现有文件并写 manifest 标记 `stale`。
- 结果：镜像内文件 = "构建那一刻流水线产出"，运行期更新 = "同一流水线再来一遍"，**永不出现第二种产物形态**。

---

## 9. 验证步骤

**本机（无盒子）**
1. 单测：上游样本 → 生成物（CIDR 合并正确性、dnsmasq→unbound 转换正确性、默认 DNS 已被替换为 223.5.5.5/119.29.29.29）。
2. 单测：校验器对"空文件 / 只含注释 / 条数腰斩 / 非法行 / BOM / CRLF"全部拒绝。
3. 单测：回滚路径（有备份 / 无备份两种）。

**盒子（192.168.50.21，走 212 带外）**
4. 记录基线：`nft list set inet gfc TO_CN | wc`、`no_steal_dst` 元素数、`unbound reload` 前后解析可用性。
5. 执行 `POST /rules/datasets/cn_ip/update`，测量：`nft -f` 装载耗时、`no_steal_dst` 灌入耗时、期间下联是否抖动。
6. 执行 `cn_domain` 更新，测量 unbound reload 的抖动窗口（秒级），确认国内解析恢复。
7. 故障注入：把上游 URL 改成 404 → 确认现网不动、UI 报错；把生成物改成 3 条 → 确认被校验拦截。
8. 回滚演练：改回上一版，确认 `TO_CN` / `no_steal_dst` 与 DNS 都回到基线。
9. OTA 演练：更新后刷一次 runtime 包，确认**覆盖层数据未被冲掉**（验证 §2.3 落盘位置正确）。

---

## 10. 风险与缓解

| # | 风险 | 影响 | 缓解 |
|---|---|---|---|
| 1 | ~~BGP 全量导致 CN IP 涨到 2 万+~~ **实测已否证** | — | 实测主源 5,626 条、`现网 ∪ 主源` 聚合后仅 6,443 条，元素数**下降**。真实风险转为：聚合后区间变宽，**更多单 IP 会被区间覆盖** → 加剧风险 5，故仍需保留 `cn_ip_extra.txt` 逐条比对与元素数上限（如 20,000）告警 |
| 2 | 5 万+ zone 的 unbound reload | 1–2 秒解析抖动 | 低峰执行 + 自动更新默认关闭 + 二次确认；抖动窗口内不叠加其他数据面 reload |
| 3 | 上游换了格式/挂了 | 更新失败 | 三层校验 + 条数下限 + 现网不动 + `last_error` 可见 |
| 4 | 运行期数据被 Render / OTA 打回 | "改了又回去" | §2.3 覆盖层设计 + §9 第 9 步显式验证 |
| 5 | `no_steal_dst` 单 IP 与覆盖它的区间同事务 | nft 事务整体回滚 → 透明桥国内断网（已发生过一次） | 严格沿用既有剔除与分批约束，纳入回归用例 |
| 6 | 用户自定义规则被大列表覆盖 | DNS 行为异常 | 更新前冲突审计 + diff 展示（§6.2） |
| 7 | 误删仓库内 6 个疑似死文件 | 不可逆的数据丢失 | **本轮不动**，列待定（§12） |

---

## 11. 文件改动清单（预估，批准后按此执行）

**Go**
- `internal/rules/`（新：`dataset.go` 生产线编排、`manifest.go`）
- `internal/rules/cnip.go`（fetch/normalize/validate；复用 `policyrouting.ParseGeoIPText`）
- `internal/rules/cndomain.go`（dnsmasq `server=` → unbound `forward-zone` 转换）
- `internal/unboundmgr/manager.go`（CN 生效路径改为"覆盖层优先"）
- `internal/render/unbound/unbound.go`（`syncAlways` 覆盖层优先）
- `internal/api/server.go` + 新 handler 文件（`/rules/datasets*`）
- `internal/api/policy_routing.go`（`cn` 与 `china_ip_list.txt` 事实源对齐）
- `internal/config/config.go`（新增 `RulesOverrideDir` 之类路径常量）
- `cmd/gfc-bootstrap`（新增 `rules gen`）

**Shell / 打包**
- `deploy/immortalwrt/gfc-routing.sh`（`CN_LIST` 优先级）
- `deploy/gen-nft-policy.py`（路径 + 告警）
- `deploy/immortalwrt/pack-runtime.sh`（打包前调 `rules gen`）

**数据 / 文档**
- `git mv share/easymosdns/rules/china_ip_list.txt share/rules/china_ip_list.txt`
- 新增 `share/rules/cn_ip_extra.txt`（主源覆盖不到的本地增量白名单，人工核定，不参与自动更新）
- `share/unbound/conf.d/cn.unbound.conf`（由生成器重出，首次会与现文件 diff）
- `deploy/immortalwrt/README.md`、`gfc-client/docs/GATEWAY_CORE.md`
- 新增 `docs/adr/` 条目（本方案升级版）

**前端**
- `web/src/views/network/dns-service/index.vue`（规则数据卡片）
- `web/src/api/*`（datasets 接口）

---

## 12. 决策记录

### 已拍板（2026-12-29）

| # | 决策 | 结论 |
|---|---|---|
| 1 | 是否升级为 ADR | **升级**。ADR 写明：不新增/改名任何 nft 表、链、mark、hook，只新增"集合元素灌入"通道；写入 `no_steal_dst` 仍受既有剔除约束 |
| 2 | 运行期覆盖层目录 | **`$GFC_ETC/rules/`**（`/gfc-client/data/rules/`）。shell 侧沿用 [gfc-routing.sh:340](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh#L340) 已有引用；Go 侧新增常量指向它，**不再使用 `$GFC_LIB/rules` 作为覆盖层** |
| 3 | 自动更新默认值 | **默认关闭**。仅手动 + 可选定时；开启需二次确认 |
| 4 | 本轮是否修误导按钮 | **一并修掉**：`POST /dns/unbound/update` 语义收敛为"仅重新渲染 + reload"，前端"更新 easymosdns"文案改为"重新渲染并重载 DNS" |
| 5 | 5 个疑似死文件 | **本轮不动**（`china_domain_list.txt` / `ad_domain_list.txt` / `cdn_domain_list.txt` / `gfw_domain_list.txt` / `gfw_ip_list.txt`），留到生产线落地后单独清理 |
| 6 | CN IP 主源 | **`fernvenue/chn-cidr-list` 的 `ipv4.txt`**（实测依据见 §2.2） |
| 7 | IP 版本 | **只处理 IPv4**；生成器输出不含 IPv6（现网 2,013 行 IPv6 属死重量，见 §1.3-F） |

### 仍待确认

1. **`cn_ip_extra.txt` 首版由谁核定**：建议我先跑一次"主源覆盖不到的 899 条"清单，你过一遍确认哪些保留（预计是部分 CNNIC 老段 + 云厂商细分段）。
2. **镜像是否继续内嵌默认数据**：建议**保留**（离线兜底 + 首刷即有分流能力），只是改为"构建期由流水线生成"。
3. **更新窗口**：手动更新随时可做；自动更新若开启，建议固定低峰时段（如 04:00）。
4. **CN 域名表规模取舍**：上游 `accelerated-domains.china.conf` 与现网 5 万 zone 的差异需先跑一次比对，若上游明显更小需确认是否可接受（可能导致部分站点走国际 DNS 更慢）。

---

## 附：与既有约束的关系

- 不改 `inet gfc` / `netdev gfc_trans` 的表名、链名、mark、hook —— 只做集合元素灌入。
- unbound 仍是 LAN DNS 唯一实现，不引入 MosDNS / sing-box DNS inbound。
- 数据面变更（nft 集合灌入路径）需你确认后方可开工；本次是"新增更新通道"，不改分流语义。
- 参考资料：[`docs/NFT_ARCHITECTURE.md`](../NFT_ARCHITECTURE.md)、[`docs/UNBOUND_ARCHITECTURE.md`](../UNBOUND_ARCHITECTURE.md)、[`docs/PROJECT_CONSTRAINTS.md`](../PROJECT_CONSTRAINTS.md)。
