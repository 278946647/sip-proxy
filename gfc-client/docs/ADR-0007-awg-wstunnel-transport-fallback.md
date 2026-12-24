# ADR-0007 AWG 线路 WSS（wstunnel）传输回退：突破 UDP 封堵

- **状态**: 已实施（2026-12-24 随 v2.3.0 全量固件发布，gfc_client 2.3.0-r2）；r2 验证发现 WSS 拉起等问题，已于 gfc_client 2.3.0-r3 修复收敛，实施期踩坑见 [§9](#9-实施验证与踩坑补充2026-12-24实现与验证阶段)（[PROJECT_CONSTRAINTS.md L17](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)）
- **日期**: 2026-12-24
- **关联文档**: [PROJECT_CONSTRAINTS.md](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)、[ADR-0002 国际出站主备切换](file:///c:/Users/哈哈/sip-proxy/gfc-client/docs/ADR-0002-egress-manual-failover.md)、[ADR-0005 传输协议切换双向同步](file:///c:/Users/哈哈/sip-proxy/gfc-client/docs/ADR-0005-transport-switch-bidirectional-sync.md)、[NFT_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/NFT_ARCHITECTURE.md)、[SINGBOX_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/SINGBOX_ARCHITECTURE.md)
- **提出背景**: 部分客户网络环境对 UDP 封堵或限速严重，AWG（UDP 51820）无法建立或极不稳定，但 TCP 443 通常放行。现有 Reality（VLESS+TLS 443/8443）虽能走 TCP，但 [L91](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) 规定分流出口仅支持 AWG，Reality 不能做 split egress；且 [L21/L29/L31](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) 禁止 sing-box 做分流/故障切换。需要一种**不改变 `transport=awg`、不碰 sing-box/nft/路由**的方式，让 AWG 流量改走 TCP 443。wstunnel 把 UDP 字节流封装进 WebSocket-over-TLS(TCP 443)，可作为 AWG 的外层传输包装，且其混淆后的 AWG 报文能原样穿透。本 ADR 记录 PoC 实测结论与实现决策。

---

## 1. 背景与现状事实（2026-12-24 实测核查 + PoC）

### 1.1 测试链路拓扑（实测）

| 项 | 实测事实 |
|----|----------|
| 盒子 | `192.168.88.182`，awg0 UP / MTU 1280，内层 `10.66.0.19/32`，table 2022 `default dev awg0`，peer endpoint `103.78.41.15:51820/UDP`；盒子公网出口 `103.153.113.234` |
| 节点 | `103.78.41.15`，AWG server 监听 UDP 51820，内层 `10.66.0.1`；**已启用 AWG 原生混淆**（Jc=4 Jmin=40 Jmax=70 S1=30 S2=40 H1..H4）；Reality(sing-box) 走 TCP **8443**；**TCP 443 空闲**（未被占用，对 wstunnel 有利） |
| 出口 NAT | 节点侧国际流量出口 IP 为 `107.155.15.180`（节点 SNAT 后的公网 IP，非盒子 WAN） |
| 盒子→节点 TCP 443 | 可达：`curl -k https://103.78.41.15:443` connect 0.049s，wstunnel server 对非 WS 请求返回 400（证明 443 开放 + 服务响应） |
| 盒子→节点 UDP 51820 | AWG 握手正常（raw UDP 基线） |

### 1.2 相关硬约束（本方案必须满足）

| 约束 | 原文要点 | 本方案如何满足 |
|------|----------|----------------|
| [L16](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) | 主线仅用内核 kmod AmneziaWG | 不动 AWG 内核模块，wstunnel 是用户态外层包装 |
| [L17](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) | 架构变更无 ADR 不得开工 | 本文档即 ADR，获批后才实现 |
| [L21/L29/L31](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) | 分流在 nft 侧；sing-box 仅建 vless+reality 隧道、不得做分流/故障切换 | 本方案不改 sing-box 一行配置，不新增任何 sing-box 分流/切换逻辑；AWG 仍是唯一 split egress 传输 |
| [L85](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) | 单盒出口上限 5（分流最多 4 条） | wstunnel client 按线路实例化，不突破该上限 |
| [L88/L89](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) | 分流隧道 iface/mark/table/pref 本地自动分配；SNAT/MSS 由 gfc-routing 遍历所有隧道接口统一配置 | 本方案只改 awg peer 的 endpoint 指向，不新增接口/mark/table，SNAT/MSS 逻辑不动 |
| [L91](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) | Reality 分流出口暂不实现，仅支持 AWG 分流隧道 | **关键**：`transport` 仍为 `awg`，wstunnel 只是 awg 的传输层包装，L91 不被突破 |
| [L92](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) | 三端 awg MTU 恒 1280，MSS 固定 1240，不提供修改入口 | PoC 实测 MTU 1280 过 WSS 无 PMTU 黑洞 → **v1 不放宽 L92**，保持 1280（见 §2 D6） |
| [L312](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)（Lessons Learned） | AWG 外层套 UDPSpeeder 类 FEC 工具因性能/稳定性代价被否决 | 见 §2 D7：wstunnel 与 UDPSpeeder 本质不同（透传 vs FEC），并用实测数据回应 |

### 1.3 PoC 实测结论（2026-12-24，真实链路，工具 wstunnel v11.1.0 linux-amd64）

> 工具：`wstunnel` v11.1.0（md5 `cb1121b08dcdce1988e82542072ad349`），节点侧 systemd 常驻 server，盒子侧手工起 client；测试后已全部清理，盒子/节点恢复原状。

| # | 验证项 | 结果 | 关键证据 |
|---|--------|------|----------|
| 1 | AWG **全新握手**能否走 WSS（含 junk 混淆） | ✅ 通过 | 盒子 `ip link set awg0 down/up` 强制重握手后，`awg show` 显示 `latest handshake: 17 seconds ago`——完整带混淆的握手在 WSS 上完成 |
| 2 | 双向数据能否走 WSS | ✅ 通过 | 盒子 ping 节点内层 `10.66.0.1`：4/4 通，0% 丢包，rtt 50ms |
| 3 | 流量是否真在隧道内（非 WAN 直连） | ✅ 确认 | 盒子经隧道访问公网返回出口 IP `107.155.15.180`（节点侧），不是盒子 WAN `103.153.113.234` |
| 4 | 吞吐对比 raw UDP vs WSS | ✅ 无可见劣化 | 同条件下载 20MB（speed.cloudflare）：raw UDP **15.2 Mbps** / WSS **17.1 Mbps**——链路瓶颈在盒子 WAN 上行（≈15–17M），WSS 的 TLS+WS 封装开销（约 1–2%）被 WAN 淹没 |
| 5 | MTU 1280 过 WSS 是否 PMTU 黑洞 | ✅ 无黑洞 | MTU 1280 下 20MB 下载无卡顿（内层 1280 + WSS/TLS 开销 ≈50B ≈ 1330 < 1500） |
| 6 | 一个节点端口能否**复用服务多条 AWG 线** | ✅ 通过 | 节点单 wstunnel server（:8444）`--restrict-config` yaml 按 path-prefix 把两条连接分别路由：`line1-awg → 127.0.0.1:51820`、`line2-dummy → 127.0.0.1:51822`（journal 有 `matched restriction` 明文记录）；落到 51822 的是 32 字节带混淆的 AWG 握手包（`\x04...`），证明混淆报文完整穿透且按 prefix 分流 |

**PoC 附带确认的 wstunnel 行为（实现时需注意）**：
- client 是**懒连接**：仅在收到首个 UDP 包时才建立 WSS。AWG 的 persistent-keepalive（25s）会持续驱动，无需额外保活。
- `-L udp://...?timeout_sec=0` 禁用 UDP 关联超时，AWG 长连接必须用 0。
- client 默认绑定 `127.0.0.1`（仅本地可达，安全）。
- `--tls-verify-certificate` 默认关闭（接受自签证书）；prod 若要证书校验需显式开启 + 节点配证书。
- `--restrict-config` 的 yaml 用 **YAML tag 语法**（`!PathPrefix` / `!Tunnel`），非 map key（详见 §3.3）。
- 本地监听端口必须 < 65536（PoC 早期误用 151820 导致解析失败，实现时端口分配器需校验）。

---

## 2. 决策

| 编号 | 决策 | 说明 |
|------|------|------|
| **D1** | **wstunnel 作为 AWG 的外层传输包装，`transport=awg` 不变** | 盒子侧 awg 接口、内核 kmod、junk 混淆参数、table 2022 路由、nft mark 全部不动；唯一变化是 awg peer 的 `endpoint` 从「节点公网:51820/UDP」改为「`127.0.0.1:<本地 wstunnel 监听端口>/UDP`」，由本地 wstunnel client 封装成 WSS 发往节点 443。L91 不被突破 |
| **D2** | **盒子侧：每条开启 WSS 的 AWG 线路起一个 wstunnel client 进程（procd 托管）** | client 监听 `127.0.0.1:<auto_port>`，`-L udp://<auto_port>:127.0.0.1:<节点该线 AWG 端口>?timeout_sec=0 -P <path_prefix> --tls-sni-override <伪装域名> wss://<节点公网>:443`。由 gfc-routing 在 apply 该线路时启停，并同步改 awg peer endpoint；线路关闭/删除时停进程、还原 endpoint |
| **D3** | **节点侧：常驻 wstunnel server 监听 TCP 443，`--restrict-config` 鉴权 + 路由** | server 跑 systemd，`wss://0.0.0.0:443`，`--restrict-config /etc/wstunnel/restrict.yaml`（文件变更自动热重载）。yaml 把每个 path-prefix 映射到该线路在节点上的 AWG UDP 端口（默认均为 51820，或按线路分配独立端口，见 D4）。未携带合法 prefix 的 WSS 升级请求被拒绝（400） |
| **D4** | **path-prefix = 每线路鉴权密钥 + 可选路由判别符** | 平台为每条 AWG 线路生成一个不可猜测的 path-prefix（如 `<lineId>-<random16>`），同时下发给盒子（写进 bundle 的 awg 块）和渲染进节点 restrict.yaml。prefix 既是 WSS 升级的鉴权密钥（防未授权接入 443），又可在 restrict.yaml 中把不同 prefix 路由到不同节点 AWG 端口（若未来为每条线分配独立端口做隔离）。v1 所有 prefix 可路由到同一个 51820（节点 AWG server 按 peer 公钥区分），保留按 prefix 分端口的能力 |
| **D5** | **v1 仅手动开关，默认 raw UDP；不做自动探测/自动切换** | 平台线路详情页对 AWG 线路增加「WSS 传输」开关，默认关闭（raw UDP，零行为变更）。管理员在确认该网络环境 UDP 不通时手动开启。符合 [L15](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)「回退机制纯手动、不得保留自动切换」。自动探测/自动切换留待 v2 评估（需先解决抖动与误判） |
| **D6** | **MTU 保持 1280，v1 不放宽 L92** | PoC 证明 MTU 1280 过 WSS 无 PMTU 黑洞，故 v1 不动 [L92](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) 的硬约束（三端恒 1280 / MSS 1240）。若后续在某些 PMTU 更小的路径上发现黑洞，再单独提 ADR 评估是否对开启 WSS 的线路放宽到 ~1230（需同时改盒子、节点、平台三处收敛，见 L92） |
| **D7** | **回应 L312：wstunnel ≠ UDPSpeeder，不触发已否决的 FEC 代价** | L312 否决的是「外层套 FEC 工具（UDPSpeeder 做前向纠错+冗余重传）与内核 AWG 组合」，其代价来自 FEC 的冗余带宽与重传抖动。wstunnel **不做 FEC、不加重传、不加冗余**，只是把 AWG 的 UDP 报文原样封装进 WS 帧 + TLS + TCP，是纯透传（可靠传输由 TCP 保证，但 AWG 本身是 UDP 语义，TCP 层的重传对 AWG 来说只是延迟波动，不改变协议语义）。PoC 实测吞吐无可见劣化（§1.3 #4）。**注意**：该结论基于盒子 WAN 上行 ≈15–17M 的瓶颈场景；若部署环境盒子上行远高于此（如 ≥100M），需在上线前补测 WSS 在高速 WAN 下的吞吐上限与 CPU 开销，再确认「仅手动回退」的定位是否足够 |
| **D8** | **TLS 伪装：SNI override + 自签证书（v1）** | client 用 `--tls-sni-override <常见域名>`（如 `www.cloudflare.com`）伪装 SNI；server 用 wstunnel 内嵌自签证书，client 默认不校验证书（`--tls-verify-certificate` 关闭）。v1 接受自签（AWG 自身有端到端加密+混淆，WSS 层主要是穿墙，安全性不依赖 WSS 证书）；若要求 WSS 层证书校验，v2 可给节点配真实证书并开启 client 校验 |
| **D9** | **不改 sing-box / nft / 策略路由 / DNS** | 本方案零改动 sing-box 配置、nft 表/链/mark/hook、table 2022 路由、ip rule、unbound/dnsmasq。仅：(a) 盒子新增 wstunnel 进程 + awg peer endpoint 改写；(b) 节点新增 wstunnel server 进程；(c) 平台 line 模型 + bundle + 节点配置渲染加字段。数据面架构（[NFT_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/NFT_ARCHITECTURE.md)、[SINGBOX_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/SINGBOX_ARCHITECTURE.md)）不变 |
| **D10** | **wstunnel 二进制纳入固件/部署包，不依赖外部下载** | 盒子固件镜像内置 wstunnel 静态二进制（linux 对应架构，musl 兼容）；节点部署脚本内置同二进制。版本随固件/节点部署版本锁定，不允许运行时自动升级 |

---

## 3. 设计

### 3.1 数据流拓扑

```
raw UDP（默认，开关关）:
  LAN → 盒子 nft mark → table 2022 → awg0 ──UDP 51820──→ 节点 AWG server → 互联网

WSS（开关开）:
  LAN → 盒子 nft mark → table 2022 → awg0 ──UDP 127.0.0.1:<port>──→ 盒子 wstunnel client
                                                                      │ (WS+TLS, SNI 伪装, path-prefix 鉴权)
                                                                      ▼
                                                          节点 wstunnel server :443
                                                                      │ (restrict.yaml 按 prefix 路由)
                                                                      ▼
                                                          节点 AWG server :51820 → 互联网
```

关键点：盒子 awg0 看到的对端永远是 `127.0.0.1:<port>`（本地），真实网络传输由 wstunnel 完成；AWG 协议层（含混淆、握手、密钥）完全不变。

### 3.2 平台侧改动

**数据模型**：
- `lines` 表新增字段（或复用 json 列）：`wstunnel_enabled` (bool, 默认 false)、`wstunnel_path_prefix` (varchar, 生成后不可变)、`wstunnel_sni` (varchar, 默认 `www.cloudflare.com`，可空=用默认)。是否新增独立表 vs 加列见 §7 待确认。
- path-prefix 在创建 AWG 线路时生成一次（或在首次开启 WSS 时生成），存库后不可变。

**API / 业务**：
- 线路详情：`GET/PUT` 增加 `wstunnel_*` 字段；仅当 `transport=awg` 时允许操作（reality 线路 400）。
- 开启 WSS：校验该线路 transport=awg、节点已部署 wstunnel（或平台标记支持）；写库 →  bump 该设备配置版本 → 盒子拉新 bundle 生效。
- 关闭 WSS：写库 → 盒子 apply 还原 endpoint、停 wstunnel client。
- 节点配置渲染：节点部署/刷新配置时，平台把该节点下所有 AWG 线路的 `(path_prefix → 节点 AWG 端口)` 渲染成 restrict.yaml 下发（或节点侧脚本从平台拉取）。

**前端**：
- 线路详情页对 AWG 线路显示「WSS 传输」开关 + 说明文字（「仅当 UDP 被封堵时开启，会增加少量延迟」）；reality 线路隐藏该开关。
- 开关切换带二次确认（说明影响：短暂中断握手重建）。

### 3.3 节点侧改动

**新增 systemd 服务** `wstunnel-server`：
```
ExecStart=/usr/local/bin/wstunnel server \
  --restrict-config /etc/wstunnel/restrict.yaml \
  --websocket-ping-frequency 25s \
  --log-lvl INFO \
  wss://0.0.0.0:443
```
- 二进制放 `/usr/local/bin/wstunnel`（部署脚本内置）。
- 与现有 Reality(sing-box :8443)、AWG(:51820) 端口不冲突；443 当前空闲。
- `--restrict-config` 文件变更自动热重载，无需重启。

**`/etc/wstunnel/restrict.yaml` 格式**（PoC 实测可用，注意 YAML tag 语法）：
```yaml
restrictions:
  - name: line-<lineId>
    match:
      - !PathPrefix "^<path_prefix>$"
    allow:
      - !Tunnel
          cidr: ["127.0.0.1/32"]
          port: ["51820"]      # 节点该线路 AWG UDP 端口；v1 均为 51820
```
- 每条 AWG 线路一个 entry；path-prefix 不匹配的 WSS 升级被拒。
- v1 所有线路 port 均为 51820（节点单 AWG server 按 peer 公钥区分多线路）；若未来为隔离给每条线独立 AWG 端口，只需改这里的 port，盒子 bundle 里对应 awg 块的节点端口同步变更。

**节点部署脚本**：幂等安装 wstunnel 二进制 + 渲染 restrict.yaml + 起/重启 systemd 服务；失败不影响现有 reality/AWG（[L14](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md) 节点部署脚本必须幂等可回滚）。

### 3.4 盒子侧改动

**二进制**：固件内置 `/gfc-client/app/bin/wstunnel`（或 `/usr/bin/wstunnel`），静态链接。

**procd 服务** `/etc/init.d/wstunnel-<lineRef>`（每线路一个）：
- 启动参数来自该线路 bundle awg 块里的 `wstunnel` 子对象：`{enabled, node_host, node_port:443, path_prefix, sni, local_port, upstream_port}`。
- `local_port` 由盒子本地分配器分配（避免冲突，< 65536，不占系统端口），持久化避免重启漂移。
- `upstream_port` = 节点该线路 AWG 端口（默认 51820）。
- 进程以 root 跑（绑定 127.0.0.1 即可，无需特殊能力）。

**gfc-routing apply 逻辑**（AWG 线路 apply 时）：
- 若 `wstunnel.enabled=true`：(a) 确保对应 wstunnel client procd 服务 running；(b) `awg set <iface> peer <pubkey> endpoint 127.0.0.1:<local_port>`（替换原 raw endpoint）；(c) persistent-keepalive 保持 25s。
- 若 `wstunnel.enabled=false`（或线路关闭）：(a) 停对应 wstunnel client 服务；(b) `awg set <iface> peer <pubkey> endpoint <节点公网>:<upstream_port>` 还原。
- endpoint 改写入与 awg 接口 bring-up 同原子 apply 流程，避免半生效；失败回滚到 raw endpoint。

**与 ADR-0002/0005 的关系**：egress 切换（awg↔reality）时，wstunnel client 仅在 transport=awg 且该线路启用 WSS 时运行；切到 reality 时停掉。ADR-0005 的双向状态同步不感知 wstunnel（`line.transport` 仍是 awg，wstunnel 是 awg 的子属性），不冲突。

### 3.5 path-prefix 的生成与下发

```
平台创建/启用 AWG 线路 WSS:
  生成 path_prefix = <lineId>-<random_hex_16>  (不可变，存库)
  → 写进该设备的 config bundle: awg 块增加 wstunnel{enabled,node_host,node_port:443,path_prefix,sni,local_port:null}
  → 渲染进节点 restrict.yaml（节点部署/刷新时）
盒子拉 bundle apply:
  awg.wstunnel.enabled=true → 分配/读取 local_port → 起 wstunnel client(-P path_prefix) → 改 awg endpoint→127.0.0.1:local_port
节点 wstunnel server:
  已加载 restrict.yaml → 该 prefix 的 WSS 升级被接受并路由到 51820
```

盒子 `local_port` 由盒子分配并在本地持久化（不依赖平台），平台不需要知道。

### 3.6 不改动项（明确边界）

- sing-box 配置、[SINGBOX_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/SINGBOX_ARCHITECTURE.md) 的 route.final / auto_route 规则：不动。
- nft 表/链/mark/hook、[NFT_ARCHITECTURE.md](file:///c:/Users/哈哈/sip-proxy/docs/NFT_ARCHITECTURE.md)：不动。
- table 2022 默认路由、ip rule、策略路由模式（[L22](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)）：不动。
- unbound / dnsmasq DNS 拓扑：不动。
- `line.transport` 枚举（awg/reality）：不动，wstunnel 不新增 transport 值。
- AWG 混淆参数、MTU、MSS：不动（D6）。

---

## 4. 影响面

| 域 | 影响 | 评估 |
|----|------|------|
| 数据面（nft/路由/DNS/sing-box） | 零改动（D9/D10 不改动项） | **无新增风险** |
| 盒子 AWG | peer endpoint 改写为本地 wstunnel 监听；新增用户态进程 | 低风险；endpoint 切换会触发一次握手重建（约 1–2s 中断），可接受 |
| 盒子资源 | 每开启线路多一个 wstunnel client 进程（轻量，Rust 单二进制） | 低风险；受 L85 上限 5 条约束，进程数 ≤5 |
| 节点 | 新增 wstunnel server :443；与 reality :8443、AWG :51820 端口不冲突 | 低风险；443 原本空闲 |
| 平台 DB | lines 表加 2–3 字段（或 json 列）；无新表 | 低风险，向后兼容（旧行默认 false） |
| 平台 → 盒子 bundle | awg 块增 `wstunnel` 子对象 | 向后兼容（旧盒子忽略未知字段，行为=raw UDP） |
| 节点配置渲染 | 新增 restrict.yaml 渲染 | 低风险 |
| 旧盒子兼容 | 无 wstunnel 二进制 / 不识别 wstunnel 字段 → 忽略，保持 raw UDP | 安全降级（WSS 不生效，但 raw UDP 正常，不中断） |
| 安全 | path-prefix 鉴权防止 443 被未授权接入；AWG 自身端到端加密不变 | 需确保 prefix 不可猜测、不写日志明文 |
| 性能 | PoC 在 15–17M WAN 下无可见劣化；高速 WAN 未测 | 见 D7，上线前补测（§7） |

---

## 5. 回滚方案

1. **开关回滚（用户操作）**：平台线路详情关闭「WSS 传输」→ bump 配置版本 → 盒子 apply 还原 awg peer endpoint 为 raw、停 wstunnel client → 恢复 raw UDP。这是日常回滚路径，**无需改代码/重新部署**。
2. **盒子二进制回滚**：固件回退到不含 wstunnel 的旧版本 → 盒子不识别 wstunnel 字段 → 自动降级 raw UDP（§4 旧盒子兼容），不中断。
3. **节点服务回滚**：`systemctl stop wstunnel-server` → 443 释放；盒子侧 WSS 线路会因连不上 443 而握手失败，此时管理员在平台关闭 WSS 开关即可恢复 raw UDP。节点部署脚本支持 `--no-wstunnel` 跳过安装。
4. **平台回滚**：迁移脚本可删 `wstunnel_*` 字段（或置 false）；前端开关隐藏；bundle 不再下发 wstunnel 子对象 → 全部盒子回退 raw UDP。
5. **数据回滚**：path-prefix 是只增配置，删除线路时级联清理；无需数据修复。

回滚验证：关闭 WSS 后盒子 `awg show` endpoint 恢复 `<节点公网>:51820`、握手刷新、业务正常；节点 `ss -tlnp` 确认 443 释放（若停服务）。

---

## 6. 验证步骤（对应验收标准 AC）

1. **开启 WSS 生效**：平台开「WSS 传输」→ 盒子拉 bundle → 盒子起 wstunnel client（`ps` 可见）、`awg show` endpoint 变 `127.0.0.1:<port>` → 握手刷新（`latest handshake` 秒级）→ 业务访问国际站点正常，出口 IP 为节点侧。
2. **关闭 WSS 回滚**：平台关开关 → 盒子停 wstunnel client、endpoint 还原 raw → 握手刷新 → 业务正常。
3. **多线复用**：同一盒子开启 2 条 AWG 线路的 WSS → 两个 wstunnel client 分别监听不同本地端口、各自 prefix → 节点单 443 server 同时服务两条线（journal 各有 `matched restriction`）→ 两条线业务均通。
4. **鉴权**：盒子用错误 prefix 连节点 443 → 被拒（journal 拒绝记录），该线不通；正确 prefix 即通。
5. **回归 raw UDP**：未开启 WSS 的 AWG 线路行为与本 ADR 前完全一致（endpoint 公网:51820、无 wstunnel 进程）。
6. **回归 reality**：reality 线路不受影响（无 wstunnel 进程、sing-box 配置不变）。
7. **旧盒子兼容**：旧固件盒子收到含 wstunnel 字段的 bundle → 忽略 → raw UDP 正常，不报错不中断。
8. **吞吐与延迟（上线前，高速 WAN 环境）**：在盒子上行 ≥100M 的链路上测 raw UDP vs WSS 吞吐与 rtt，量化 WSS 开销（回应 D7 的保留项）。
9. **PMTU（可选）**：在开启 WSS 的线路上 `ping -M do -s 1252` 验证无黑洞；若发现黑洞再走 D6 的后续评估。
10. **故障恢复**：盒子重启 → wstunnel client 自启、endpoint 自动指向本地 → 握手恢复；节点 wstunnel server 重启 → 盒子 client 重连（WSS 懒连接 + AWG keepalive 驱动）→ 业务恢复。

---

## 7. 待确认

- [ ] **实现范围**：v1 是否只做「平台开关 + 盒子 client + 节点 server」三件套，不含自动探测/自动切换？（建议是，符合 L15）
- [ ] **path-prefix 生成时机**：创建线路时生成 vs 首次开启 WSS 时生成？（建议首次开启时生成，避免未用线路占 prefix）
- [ ] **节点 AWG 端口**：v1 是否所有线路共用节点 51820（按 peer 公钥区分），还是每条线分配独立端口？（建议共用 51820，最简；独立端口留作未来隔离选项，restrict.yaml 已支持）
- [ ] **DB  schema**：`wstunnel_*` 加列到 `lines` 表 vs 存进现有 json 列？（需 DBA 评估，倾向加列以利查询与索引）
- [ ] **证书策略**：v1 接受节点自签证书（client 不校验）是否可接受？还是必须配真实证书 + client 校验？（建议 v1 自签，AWG 自身加密已保障安全；v2 可选真实证书）
- [ ] **高速 WAN 性能补测**：是否在本 ADR 获批前先补测 ≥100M 上行的吞吐/CPU 开销，再决定 v1 能否上线？（D7 保留项；建议至少在一台高速链路上测一组数据再上线）
- [ ] **本 ADR 内容经用户确认后，方可进入代码实现**（L17）

---

## 8. 方案对比（决策依据）

| 方案 | 能否穿墙(TCP443) | 是否保持 transport=awg | 改动面 | 性能代价 | 结论 |
|------|------------------|------------------------|--------|----------|------|
| 现状 raw UDP AWG | ❌ UDP 被封即断 | ✅ | 无 | 0 | 不解决问题 |
| **wstunnel 包装 AWG（本方案）** | ✅ | ✅ | 仅 endpoint 改写 + 新增进程 | 实测 ≈0（WAN 瓶颈） | **采纳（v1 手动）** |
| 切 Reality(TCP443) | ✅ | ❌（变 reality，违反 L91 split egress） | 走 ADR-0005 切换 | 0 | 仅主线可用，不能用于分流出口；且切换有中断 |
| sing-box 内做 UDP-over-TCP | ✅ | ❌（违反 L21/L29/L31 禁 sing-box 分流/切换） | 大 | 中 | 违反硬约束，否决 |
| UDPSpeeder 外层 FEC | 部分（仍 UDP，遇 UDP 全封无效） | ✅ | 中 | 高（L312 已否决） | L312 否决，且不解决 UDP 全封 |

---

## 9. 实施验证与踩坑补充（2026-12-24，实现与验证阶段）

> 本节记录本 ADR 获批进入实现后，在真机 bring-up 与 r2 验证中踩到的坑与对应修复，作为本 ADR 的活契约补充；通用教训已同步写入 [PROJECT_CONSTRAINTS.md Lessons Learned](file:///c:/Users/哈哈/sip-proxy/docs/PROJECT_CONSTRAINTS.md)（L381–L386）。

**状态更新**：本方案已实现并随 v2.3.0 全量固件发布（gfc_client 2.3.0-r2）；r2 真机验证发现 3 个问题（WSS 开启后隧道未拉起、策略路由选不了接口、策略路由保存不生效），根因与修复在 r3（gfc_client 2.3.0-r3）收敛——其中后两者是 WSS/AWG 隧道未起来的下游现象（隧道接口不存在 → 接口下拉为空 → 选不了/保存不生效），隧道拉起后即恢复。

### 9.1 坑：coalesce 合并窗口吞掉 `gfc-awg.sh apply` → WSS 永久卡死

- **现象**：在传输切换后 10s 内（`GFC_ROUTING_COALESCE_WINDOW`）开启 WSS，盒子 bundle 里 `wstunnel.enabled=true`，但 awg peer endpoint 仍是 raw 公网:51820、无 wstunnel client 进程 → WSS 隧道从未建立；且因 agent apply 成功后 ack、版本匹配不再重 apply，状态**永久卡死**，不会自愈。
- **根因**：`maybe_coalesce_start` 的 coalesce-skip 路径只跳过 nft 重建，连带跳过了 `gfc-awg.sh apply`，而 WSS 启停 + awg peer endpoint 改写**完全依赖** gfc-awg.sh apply（见 §3.4）。
- **修复**（commit `002572c`，[gfc-routing.sh](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/gfc-routing.sh) coalesce-skip 分支）：coalesce-skip 路径补调幂等的 `gfc-awg.sh apply`——参数未变时仅比对 no-op、不 flap，安全。
- **通用规则**（已入 PROJECT_CONSTRAINTS L381，推广 L374）：合并/去抖窗口只能跳过昂贵的非幂等重建（nft 删表重建），任何有副作用的状态收敛（WSS apply、table 2022 策略路由补装、主默认路由收敛）必须在「完整路径」与「skip 路径」两条路径都执行。
- **验证**：开启 WSS 后盒子 `ps` 可见 wstunnel client、`awg show` endpoint=`127.0.0.1:<port>`、`latest handshake` 秒级刷新、国际出口为节点侧。

### 9.2 伴随发现的 AWG bring-up 不变量（一并修复入 r3）

实现 WSS/AWG 拉起过程中同步暴露并修复了两个相关缺陷，记录在此以防回归：

1. **`AwgParams.H1–H4` 类型契约 = `flexInt`**（[internal/tunnels/types.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/tunnels/types.go)、[uci.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/tunnels/uci.go)）：控制平台下发 JSON 数字（`{"h1":1}`），盒子 web UI 编辑产出字符串/空串；任一端用单类型（纯 int 或纯 string）都会导致对端反序列化失败、AWG 混淆参数落盘失败、隧道起不来。统一用 `flexInt` 兼容两者：空串/`null`→0，marshal 输出字符串（保持持久化状态与 web `.trim()` 编辑流兼容），uci 写入仅非 0 落盘。
2. **隧道内层 IP 源路由**（[internal/tunnels/apply.go](file:///c:/Users/哈哈/sip-proxy/gfc-client/internal/tunnels/apply.go)）：盒子自身从某隧道内层 IP 发出的流量若走 main 表（从 awg0 出），会被对端 allowed-ips 防 spoof 丢弃回包，表现为转发节点 ping 不通盒子 awg 内层 IP（如 `10.66.0.17`）。`programRules` 为每条隧道装 `ip rule add from <inner_ip> lookup <table> pref <t.Pref+1000>`（pref 高于 endpoint 直连规则 90、低于 main 32766），`RemoveRules` 同步删除；inner 取地址列表首个 IPv4（去 `/` 前缀、跳过 IPv6）。

### 9.3 构建/发布注意（r2→r3）

- r3 是同一产品版本 2.3.0 下的 gfc_client **包修订号递增**（[package/Makefile](file:///c:/Users/哈哈/sip-proxy/gfc-client/deploy/immortalwrt/package/Makefile) `PKG_RELEASE` 2→3），**非新 git tag**（version_matrix `policy.forbid_retag: true`）；盒子上报版本仍为 2.3.0，`/gfc-client/app/VERSION == 2.3.0` 探针不变，[version_matrix.json](file:///c:/Users/哈哈/sip-proxy/gfc-platform/control-plane/api/app/data/version_matrix.json) `components.gfc_client` 钉 `2.3.0-r3`。
- **必须核对修复进了产物**：r2 编译（约 15:10）发生在 flexInt（15:59）与源路由（17:09）修复之前，这两项未进 r2；全量编译后须 `strings <binary> | grep <修复特征串>`（如「添加源路由」、`flexInt` 相关路径、gfc-routing.sh 的 apply reconcile 块）核对，不能凭「工作区有改动」宣称已修复（PROJECT_CONSTRAINTS L384）。
