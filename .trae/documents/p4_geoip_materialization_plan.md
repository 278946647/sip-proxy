# P4 GeoIP 物化 实施计划

依据 ADR-0002 §6 P4 / D4 / §1.2-5。P3 已完成，本计划承接 P3 的 `Kind*` 组模型。

## 一、调研结论（含实测证据）

1. **数据源与 ADR 措辞冲突（需确认）**
   - ADR §8-3 写「MetaCubeX geoip 文本仓（cidr 格式）」，但实测该仓**不提供文本**：
     `raw.githubusercontent.com/MetaCubeX/meta-rules-dat/{sing,meta}/geo/geoip/cn.txt` → **HTTP 404**（2026-12-08 构建机实测）。
     该仓只有二进制 `.srs`/`.dat`，而 ADR 明确要「免解析二进制」。
   - **可用替代（已实测）**：`https://raw.githubusercontent.com/Loyalsoldier/geoip/release/text/<cc>.txt`
     → 纯 CIDR 行（`1.0.16.0/20`…），全 ISO 国家可访问；jp ≈ 309 KB，cn 可用仓库自带 `share/easymosdns/rules/china_ip_list.txt` 兜底。
   - **盒子直连实测通过**（192.168.88.186 可直接 GET 该 URL）。
   - → 建议：默认用 Loyalsoldier 文本源，URL 前缀做成 `GFC_GEOIP_TEXT_BASE` 可配，将来若有 MetaCubeX 文本源可无缝切换。**这是对 ADR 措辞的唯一偏离，请批准。**

2. **现有链路（P3 后）**
   - 组模型 [types.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/types.go)：`src_cidr | dst_cidr | domain`，`Group.Members []string` 直接进 nft。
   - [apply.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/apply.go)：
     - `ApplyDataplane` → `collectNeededGroups` 只取启用策略引用到的组 → `syncUserSet(g, elems)`；
     - `setNameFor`：src→`usr_src_`、dst→`usr_dst_`、domain→`usr_dom_`；
     - `buildReloadShell` 在 `inet gfc` 表重建后按同一份组数据重放集合；
     - 非 domain 组一律 `flags interval` 的 `ipv4_addr` 集合 —— **geoip 物化后可直接复用**。
   - [members.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/members.go)：`normalizeMembers` 按 kind 校验；`normalizeIPOrCIDR` 已做 IPv4 CIDR 规范化。
   - [validate.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/policyrouting/validate.go)：组 kind 白名单 + 策略「目的组必须是 dst_cidr」的硬校验，**需放开 geoip**。
   - [rules.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/rules/rules.go)：已有「下载→落盘→比对是否变化」的成熟模式，可参照（不复用其 Specs，geoip 是国家维度动态集合）。
   - 路径：`Paths.RulesDir` = `{Lib}/rules`（盒子 `/gfc-client/lib/rules`），P4 用 `RulesDir/geoip/<cc>.txt`。

3. **关键设计取舍**
   - 国家 CIDR **不写进 groups.json**（us 可达数万行，会污染 1MB 级 JSON 且 UI 卡顿）。
   - `Group.Members` 只存 **ISO 国家码**（`jp`、`us`），apply 时从本地缓存文本展开为 CIDR 并合并；缓存缺失时按需下载一次。
   - 集合名复用 `usr_dst_<id>`，因此 `matchExpr` / `syncUserSet` / overlay 规则生成**零改动**，只改「组成员如何展开」这一处。

## 二、目标态

- 可在「策略路由 → 组」中新建 `geoip` 组（成员=国家码），策略可把它当作目的组匹配。
- apply 时把国家码展开为合并后的 CIDR，写入 `inet gfc usr_dst_<id>`（interval 集合），overlay 链 `ip daddr @usr_dst_<id>` 生效。
- 数据源页可见每个已缓存国家的 CIDR 条数/更新时间，并可手动「同步」。
- 缺失缓存时不阻断 apply：集合为空 + `dataplane_note` 明确告警。

## 三、改动文件清单

### 后端（新增）
- `internal/policyrouting/geoip.go`
  - `const KindGeoIP = "geoip"`（迁到 types.go 更合适，见下）
  - `GeoIPDir() = filepath.Join(cfg.Paths.RulesDir, "geoip")`
  - `LoadCountryCIDRs(cfg, cc) ([]string, error)`：读 `<cc>.txt`，容错解析（纯 CIDR、`IP-CIDR,x/y`、`IP-CIDR6` 跳过、`#` 注释、空行），仅 IPv4，规范化（复用 `normalizeIPOrCIDR`），去重 + **合并**（同名前缀包含/相邻合并，输出 `a.b.c.0/24` 形式），排序稳定。
  - `SyncCountries(cfg, ccs []string) (updated, errors)`：下载 `GFC_GEOIP_TEXT_BASE/<cc>.txt`（默认 Loyalsoldier），60s 超时，内容 `<64B` 视为失败，原子写（tmp+rename），写 `geoip/index.json` 记录 `{cc,count,bytes,updated_at}`。
  - `GeoIPIndex(cfg) []GeoIPEntry`：供 API/UI。
  - `ccOK(cc)`：`^[a-z]{2}$`。
- `internal/policyrouting/geoip_test.go`：解析容错、CIDR 合并（相邻/包含/不合并）、`ccOK`。

### 后端（修改）
- `types.go`：`KindGeoIP` 常量；`SetPrefix` 不变。
- `members.go`：`normalizeMembers` 增加 `case KindGeoIP` → 国家码校验/去重小写。
- `validate.go`：组 kind 白名单加 `geoip`；策略目的组校验改为 `KindDstCIDR || KindGeoIP`（错误文案同步）；`membersMayMatchSameQName` 等 domain 专用逻辑不受影响。
- `apply.go`：
  - 新增 `groupElements(g, resolved)`：domain→解析 IP（现有），geoip→`LoadCountryCIDRs` 合并展开，cidr→`g.Members`；
  - `ApplyDataplane` 中 geoip 展开失败 → 计入 `geoipWarn`，集合为空继续，note 追加告警（不返回 error）；
  - `syncUserSet` 对超大集合（>4000 条）**分批** `add element`（每批 4000），避免单条 nft 命令过长；
  - `buildReloadShell` 同样走 `groupElements`，保证表重建后 geoip 集合可复原。
- `probe.go`（如按 kind 判断匹配）：目的组匹配允许 `geoip`。
- `internal/api/policy_routing.go` + `server.go`：
  - `GET /api/v1/policy-routing/geoip` → `{countries:[...]}`
  - `POST /api/v1/policy-routing/geoip/sync` body `{"countries":["jp"]}`（空=同步所有 geoip 组用到的国家）
  - 路由注册沿用现有 `policy:routing:read` 权限点。

### 前端
- `web/src/api/types/policy-routing.ts`：`GroupKind` 加 `'geoip'`；新增 `GeoIPCountry`、`GeoIPSyncResult`。
- `web/src/api/policy-routing.ts`：`geoipList()` / `geoipSync(countries)`。
- `web/src/views/policy/policy-routing/index.vue`：
  - 组表单 kind 下拉增加「GeoIP 国家」；选中时成员输入占位提示 `jp, us`，并提示「成员为国家码，apply 时展开为 CIDR」；
  - 组列表 `KIND_LABEL` 增加 GeoIP；成员数显示国家码个数，并提示展开量（来自 geoip 索引，可选）。
- `web/src/views/policy/data-sources/index.vue`：新增第 4 个 Tab「GeoIP 国家库」：表格列（国家码 / CIDR 条数 / 更新时间 / 操作-同步），顶部「同步全部」。

## 四、实施步骤（依赖序）

1. 后端：`KindGeoIP` + members/validate 放开 + `geoip.go` 解析/合并/同步 + 单测。
2. 后端：apply 展开与分批写入、reload 脚本、probe 兼容。
3. 后端：API 两个端点 + server 注册。
4. 构建机：`go test ./internal/policyrouting/...`、`go vet ./...`、`go build ./...`。
5. 前端：类型/客户端 → 组表单 + 数据源 Tab → `vue-tsc` + `npm run build`。
6. 部署盒子烟测（见下）→ 交付清单 + diff 摘要，不 commit。

## 五、验证方案（盒子 192.168.88.186）

1. **同步**：`POST .../geoip/sync {"countries":["jp"]}` → 返回 updated 含 jp；`ls /gfc-client/lib/rules/geoip/jp.txt`；`index.json` 条数 > 1000。
2. **物化**：建 `geoip` 组 `geo_jp`（members `jp`）+ 策略 dst=`geo_jp` action=proxy → apply →
   `nft list set inet gfc usr_dst_geo_jp` 元素数 > 1000 且为 CIDR 段；`nft list chain inet gfc output_user_overlay` 含 `ip daddr @usr_dst_geo_jp`。
3. **匹配**：`POST .../probe {"probe_dst":"1.0.16.1"}` 命中该策略；`{"probe_dst":"111.63.65.103"}` 不命中。
4. **容错**：断言缺失国家（如 `zz` 不可下载）→ apply 不失败，`dataplane_note` 含 geoip 告警，集合为空。
5. **不变量**：`ip rule show` 含 `pref 100 … lookup 2022`；`ip route show table 2022` 含 `default dev awg0`；`nslookup baidu.com 127.0.0.1` 与 google 结果与 P3 一致。
6. **清理**：删除测试策略/组、`nft delete set`；恢复 groups/policies 为空；确认 gfc-api 正常。
7. **回归**：P3 的 legacy 导入不因新增 kind 失效（启动日志/空 objects 无异常）。

## 六、风险与缓解

| 风险 | 缓解 |
|---|---|
| 单国 CIDR 数万条，nft 单条命令过长/慢 | 合并 CIDR + 每 4000 条一批 `add element`；集合 interval 合并 |
| apply 时联网下载拖慢/失败 | 优先本地缓存；下载 60s 超时；失败仅告警不阻断；支持先手动同步 |
| 组 JSON 被 CIDR 撑大 | members 仅存国家码，CIDR 只在缓存文件 |
| 数据源与 ADR 措辞不一致 | 默认 Loyalsoldier 文本源 + `GFC_GEOIP_TEXT_BASE` 可配，计划中显式确认 |
| 表重建后 geoip 集合丢失 | `buildReloadShell` 与 apply 共用 `groupElements`，重放同一份展开结果 |
| 破坏 P3 行为 | geoip 为新 kind，默认无组即无影响；P2 DNS/路由不变量回归 |

## 七、不做（范围守卫）

- 不做 geosite 物化（域名仍走 P2 的 dnsmasq nftset + unbound 解析）。
- 不做 sing-box 分流下线（P6）、不做反向模式（P5）。
- 不做 geoip 自动定时刷新（本轮仅手动/apply 按需；如需要可后续加 cron）。
- 不删除 `objects.json`，不碰 P3 导入逻辑。
