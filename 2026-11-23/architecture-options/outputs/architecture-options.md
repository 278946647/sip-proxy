# GFC（sip-proxy）四项产品改造 · 代码级可行性评估

- 分析对象：`c:\Users\哈哈\sip-proxy`
- 分析方式：**只读静态分析**（源码、部署脚本、构建脚本、文档），未编译、未运行、未修改代码
- 代码基线：`main` @ `03e7237`（2026-09-17），产品版本 `v2.1.0`
- 文档定位：供需求讨论与决策使用，不替代技术方案评审

> 标注约定：**【事实】** = 代码/配置可直接证实；**【判断】** = 基于事实的可行性推断；**【建议】** = 候选动作，不含决策。
> 工作量量级：**S**（单模块，局部脚本/函数级）、**M**（单子系统，1–2 个模块协同）、**L**（跨端：控制面 + 节点 + 客户端 + 文档契约）、**XL**（架构级，牵动产品形态与运维模型）。

---

## 0. 结论摘要

| # | 改造 | 可行性 | 关键结论 | 量级 |
|---|---|---|---|---|
| 1 | 转发节点也上 ImmortalWrt，同镜像角色切换 | **有条件可行** | 技术上能做「同一 rootfs + 角色开关」，但当前**没有任何角色抽象**；节点 Agent 是 Python + systemd + apt 形态，OpenWrt 无 systemd、镜像未含 Python；公网云主机上最大的障碍不是系统而是**攻击面**（LuCI 80、dropbear 密码登录 + 硬编码出厂密码、无主机防火墙） | XL |
| 2 | 终端↔节点改三层隧道（替代 VLESS+REALITY） | **部分可行，但收益有限** | 终端侧本来就是 L3（sing-box TUN + 内核 policy routing）；节点侧**没有 TUN**，是 TPROXY + 用户态 SOCKS 出口。改成 WG 只能省掉终端侧一次用户态转发，**节点侧 sing-box 仍无法去掉**（上游是 SOCKS）。跨境抗封锁上 WG 是明显退步 | L→XL |
| 3 | 替换节点 sing-box | **不建议整体替换** | 节点当前有 2 段用户态中转（终端 sing-box + 节点 sing-box），真正瓶颈是 **gvisor 栈 + TLS + SOCKS UDP-over-TCP**。换 Xray 会丢 Hysteria2 且终端无 TUN；换 mihomo 会丢 `auth_user` 多线路由；「WireGuard + nftables」只有在**上游也变 L3** 时才成立，否则仍需用户态代理 | S（调优）/ XL（换上游） |
| 4 | 独立管理后台（对标 FortiGate） | **可行，且是四项里 ROI 最高的** | 后端 API 覆盖度高（56 条 admin 路由 + 完整 RBAC + 配置版本/ack），可复用约 70–80%；前端 20 个页面约 190KB TSX，视觉与交互需重写，可复用约 30%。缺的是**审计中间件、会话治理、任务/回滚模型、统一错误码、多租户/站点作用域** | L（底座）+ L（前端） |

**一句话结论**：四项里 **第 4 项** 是「补底座 + 换界面」的确定性工程，风险最低；**第 1、2、3 项互相耦合**（同镜像 → 角色 → 隧道协议 → 节点数据面），应作为一个「数据面重构」议题整体做 PoC，而不是逐项并行开工。当前最紧急的仍是既有安全债（设备 API 无鉴权、出厂弱口令、OTA 可跳过校验）。

---

## 1. 现状基线（改造的事实起点）

### 1.1 sing-box 是怎么集成的

#### 1.1.1 客户端（终端盒子）：**TUN 出站 + 内核分流**

| 环节 | 位置 | 事实 |
|---|---|---|
| 配置生成 | `gfc-client/internal/render/singbox/singbox.go:107` `RenderActive` | 生成 `log/inbounds/outbounds/route` 四段 JSON |
| 入站 | `singbox.go:475` `buildInbounds` | 只有 **TUN**：`interface_name=gfctun`、`address=172.19.0.1/30`、`mtu=1500`、`stack=gvisor`、`auto_route=false`、`strict_route=false`；`byst-redirect` 方案额外加 `redirect` 入站（11800） |
| 出站 | `singbox.go:358` `buildVLESSFromPayload` | VLESS + REALITY（`flow=xtls-rprx-vision`、`utls=fingerprint chrome`），默认端口 8443 |
| 备用出站 | `singbox.go:403` `buildHysteria2FromPayload` | Hysteria2（QUIC/UDP），默认端口 18443，可带 salamander 混淆 |
| 选路 | `singbox.go:519` `preferProxyGroup` | `urltest` 组，但注释明确「只能放代理成员，不能放 direct，否则会泄漏」 |
| 配置校验 | `singbox.go:855` `CheckConfig` | `sing-box check -c <path>` |
| 落盘 | `singbox.go:749` `WriteConfig` | 0640 + chown root:singbox |
| 模式对齐 | `singbox.go:769` `AlignBindWithProxyMode` | 透明模式删 `bind_interface`，网关/旁路恢复 WAN 绑定 |
| 进程管理 | `gfc-client/deploy/immortalwrt/package/files/etc/init.d/gfc-sing-box:41-47` | procd，`user=singbox`，`respawn 5 10 0`；启动前 `setcap cap_net_admin,cap_net_raw,cap_net_bind_service+ep`；启动后延迟调用 `gfc-routing.sh start` 装 fwmark 规则（`:56`） |
| 内核分流 | `gfc-client/deploy/immortalwrt/gfc-routing.sh:50-62` | `TUN_IFACE=gfctun`、`MARK=0x2023`、`TABLE=2022`、`REDIRECT_PORT=11800`；`ip rule fwmark 0x2023 → table 2022`（`:2236`），把标记流量导入 gfctun |
| 编排 | `gfc-client/internal/orchestrator/orchestrator.go:146,153` | `ApplyPayload` → unbound 渲染/校验 → sing-box 渲染/校验 → 写 bundle → `gfc-routing.sh` → 重启服务；`:94` 另有 `ApplyDirect`（payload 级 direct 降级） |

**关键事实**：终端的 sing-box 是**纯出站**（`auto_route=false`），路由决策在 **nft + ip rule**，不在 sing-box 内部；sing-box 只负责把落进 gfctun 的包用 gvisor 栈还原成 TCP/UDP 流，再套 VLESS/Hy2 发往节点。所以终端侧「三层能力」已经存在。

#### 1.1.2 转发节点：**TPROXY 入站 + SOCKS 出站 + Reality/Hy2 服务端**

| 环节 | 位置 | 事实 |
|---|---|---|
| nft 入向 | `gfc-platform/node-agent/node_agent/nft_render.py:35-58` | `table inet gfc`，`prerouting` hook mangle：命中 `tproxy_iface` 的 TCP/UDP 打 `meta mark 0x100` 并 `tproxy ip to :12345`；`output` 链给本机流量打 `0x1` |
| TPROXY 策略路由 | `node_agent/routes.py:74` `ensure_tproxy_policy` | `ip rule fwmark 0x100 → table 100`，`table 100` 里 `local 0.0.0.0/0 dev lo`（TPROXY 回包必需） |
| 本机出站策略 | `node_agent/routes.py:106` | `fwmark 0x1 → table 1`，`default dev <wan>` |
| SNAT | `node_agent/routes.py:45` `apply_egress_snat` | 独立 `table ip gfc-nat` postrouting masquerade |
| sing-box 配置 | `node_agent/singbox.py:230` `render_singbox_config` | 入站只有 `tproxy`（12345）；出站为每条线路一个 `socks`（`:255-272`）；按 `source_ip_cidr` 分流（`:279`）；DNS 走 SOCKS 内 DoH（`:277`）+ `hijack-dns`（`:316`） |
| 客户端入站 | `node_agent/singbox.py:359` `_render_client_ingress_only` / `:403` | VLESS+Reality 入站（8443），按 **`auth_user`** 把不同线路用户路由到 `direct` 或各自 SOCKS（`:126`、`:574`）；Hysteria2 入站（18443，`:158`）同样按 `auth_user` 路由（`:148`） |
| UDP 处理 | `node_agent/singbox.py:224` | 上游 SOCKS 默认 `udp_over_tcp=True` |
| 应用顺序 | `node_agent/apply.py:59` | sysctl → OpenVPN（`:66-74`）→ 静态路由 → 渲染/校验 sing-box → SNAT → TPROXY 策略 → 写 `gfc.nft` 并 **delete table 再 `nft -f`**（`:119-131`）→ `systemctl restart gfc-sing-box`（`:133-141`） |
| 进程管理 | `gfc-platform/deploy/node/install-ubuntu.sh:177-194` | systemd `gfc-sing-box.service`，`AmbientCapabilities=CAP_NET_ADMIN CAP_NET_BIND_SERVICE` |
| 已有 L3 隧道（重要） | `node_agent/vpn.py:55` `apply_openvpn`；`node_config.py:200-225` | 节点已支持 `connectMode=openvpn`：把 **tun0 当作 tproxy_iface**，即已经存在「VPN 隧道 + TPROXY over tun」的现成范式（历史 VyOS backbone 形态） |

**关键事实**：节点侧 sing-box 同时承担 3 件事——① TPROXY 接客、② 多线路按源 CIDR/`auth_user` 分流、③ 作为 VLESS/Hy2 **服务端**。这三件事耦合在同一个进程与同一份配置里，是「换 sing-box」最大的阻力。

#### 1.1.3 转发链路上的用户态中转次数

```
应用 → [终端内核 nft/ip rule] → [终端 sing-box gvisor 栈] → TLS(VLESS)/QUIC(Hy2)
     → [节点 nft TPROXY] → [节点 sing-box 用户态] → SOCKS5(默认 UDP over TCP) → 上游代理 → 目标
```

- 用户态代理进程：**2 个**（终端、节点各一）；
- 用户态 TCP 栈：**1 个**（终端 gvisor）；
- 加密层：**1 层 TLS/QUIC**（终端↔节点）；
- DNS：终端 unbound → 节点侧 DoH **经 SOCKS detour**（`singbox.py:278`），即 DNS 也吃一次代理转发。

### 1.2 部署形态与「角色」划分

| 维度 | 终端（客户端） | 转发节点 |
|---|---|---|
| OS | ImmortalWrt（x86_64 OEM 镜像） | Ubuntu（裸机/云主机） |
| 包管理 | opkg/apk + 自建 ipk | apt + Python venv |
| 服务管理 | procd（`/etc/init.d/gfc-*`） | systemd（`gfc-node-agent.service`、`gfc-sing-box.service`） |
| 主程序 | Go 三件套 `gfc-api`/`gfc-agent`/`gfc-bootstrap` | Python `gfc-node-agent`（`run_agent.py`） |
| 配置目录 | `/etc/gfc-client`、`/etc/gfc-client/lib` | `/etc/gfc-node`、`/opt/gfc-node` |
| 入网方式 | 线路码（`linecode`）→ `/clients/activate` | bootstrap token → `/nodes/activate`（`main.py:159`） |
| 控制面对象 | `ClientDevice` 表 | `Node` 表 |
| 数据面形态 | TUN + nft 分流 | TPROXY + SOCKS + Reality/Hy2 服务端 |
| 本地 UI | LuCI 应用（18 个 JS 文件，约 120KB） | 无（只有 systemd 日志） |

**【事实】项目里没有「设备角色」这个概念。**
- `nodes` 与 `client_devices` 是两张独立表、两套激活流程（`main.py:159` vs `clients.py`）；
- `grep` 到的 `role` 只有两类：控制面 RBAC（`permissions.py:21`）与透明模式里的 ISP/CPE 线缆角色（`transparent/learn.go:24-28`）；
- 终端只有 `proxy_mode`（gateway/bypass/transparent）与 payload 级 `dataplaneMode=direct`（`payload/mode.go:5`）。

### 1.3 控制面与前端技术栈、可复用度

- 后端：FastAPI + SQLAlchemy(async) + SQLite；`admin.py` **56 条路由**覆盖 dashboard/nodes/lines/socks/alerts/traffic/settings/users/logs/client-devices/reverse-ssh/line-code；另 `clients.py`（设备侧）、`remote_proxy.py`（LuCI 反代）、`webssh.py`、`artifacts.py`。
- 权限：`permissions.py` 三级角色 + 6 种 action（`read/read_sensitive/write_safe/write_critical/delete/admin`，`:21-36`），字段级 patch 白名单（`:38-66`），角色菜单（`:68-110`）。
- 配置一致性：`payload_version()` 对 payload 做 sha256 取前 16 位（`node_config.py:258`）；`pull_config` 命中缓存返回（`main.py:251`），ack 后写 `current_config_version`（`main.py:276`）；任何编辑把它置空以触发重拉（`admin.py` 多处）。
- 审计：`OperationLog` 模型（`models.py:453`）+ `_log_op()`（`admin.py:182`），**仅在 `admin.py` 中被调用 28 次**；`clients.py`/`remote_proxy.py`/`webssh.py`/登录流程没有审计。
- 前端：React 18 + Ant Design 5 + Vite；`App.tsx:43-67` 共 20 个页面路由；`api/client.ts` 提供 `apiGet/apiPost/apiPut/apiPatch/apiDelete`；权限工具 `utils/permissions.ts`。

**可复用度【判断】**：后端数据模型/路由/权限/配置版本 ≈ **70–80%** 可直接复用；前端 API 层、类型、权限工具、WebSSH 页、图表 ≈ **30%** 可复用，布局、表格、表单、导航需按 FortiGate 风格重写。

---

## 2. 改造一：转发节点改用 ImmortalWrt，同镜像角色切换

### 2.1 可行性判断

**【判断】有条件可行，但不是「加个开关」的量级。**

- **能做**：镜像已经是 x86_64 combined-EFI，且文档明确支持 VMware/VGA 控制台（`deploy/immortalwrt/image/README.md:35-50`），rootfs 扩缩容、uci-defaults 首启都有现成机制（`image/files/etc/uci-defaults/95/96`）。
- **难在**：
  1. 节点 Agent 是 **Python 3 + venv + systemd + apt**（`deploy/node/install-ubuntu.sh:58`），OpenWrt 没有 systemd、没有 apt、镜像**未含 Python**（`rebuild-gfc-image.sh:172-178` 的包列表里没有 `python3`）；
  2. `apply.py:133` 用 `Path("/bin/systemctl").exists()` 决定是否重启 sing-box —— 在 OpenWrt 上会走 `else` 分支，**永不重启**；
  3. `vpn.py:10,106` 依赖 `openvpn@gfc-backbone` 这个 systemd 实例；
  4. 节点用 `iptables/nft` 直配，终端已**关闭 fw4**（`disable-immortalwrt-fw4.sh`），两边网络模型不同但可共存；
  5. 节点无本地 UI，镜像自带 LuCI + uhttpd 反而多一套攻击面。

### 2.2 现有角色相关代码能否抽象成同一套 build profile

**【事实】不能直接抽象，需要新增一层。**

| 现状 | 冲突点 |
|---|---|
| 两套控制面对象（`Node` / `ClientDevice`）与两套激活（bootstrap token / 线路码） | 同镜像需要一个「角色声明 → 走哪条注册流」的入口 |
| 两套配置目录（`/etc/gfc-node` vs `/etc/gfc-client`） | 同镜像可保留两目录，但需角色决定谁启 |
| 两套服务管理（systemd vs procd） | 必须为节点侧补 procd 脚本（或把节点 Agent 改成 Go） |
| 两套数据面（TPROXY vs TUN+nft） | 「build profile」只能复用 **OS + 内核模块 + 二进制**，**不能复用数据面逻辑** |

**【建议】最小可行的「同一套 profile」定义：**
1. 镜像内同时带 `gfc-client` 运行时（Go）与节点 Agent（若保留 Python 则需 `python3-light` + `python3-requests`，镜像增重明显）；
2. 新增 `/etc/gfc/role`（或 UCI `gfc.role=forward|gateway`），首启按角色启用对应 init 脚本；
3. 控制面新增 `role` 字段与统一 enrollment（保留两条 API，但返回带 role 的引导信息）；
4. 节点侧补 `procd` 脚本：`gfc-node-agent`、`gfc-sing-box`、`gfc-openvpn`；
5. `apply.py` 的服务重启改为「有 `/etc/init.d/gfc-sing-box` 用 procd，有 systemd 用 systemctl」。

### 2.3 云主机部署 ImmortalWrt 的实际障碍

**【判断】可行但运维成本高，且有几个硬坑：**

| 障碍 | 具体表现 | 证据/说明 |
|---|---|---|
| 镜像导入 | 云厂商一般只接受 qcow2/raw + cloud-init；ImmortalWrt 无 cloud-init，需自建镜像并注入 SSH key/网络配置 | 现有镜像为 combined-EFI，需 `qemu-img convert` 与厂商格式适配 |
| 网络配置 | 云上通常 DHCP + 元数据服务；OpenWrt 默认 `br-lan/wan` 端口映射按物理网卡顺序（`configure-network-ports.sh`），多网卡/弹性网卡命名不确定 | 首启脚本假设 WAN=第一块、LAN=最后一块 |
| 虚拟化驱动 | 需要 virtio-net/virtio-blk；镜像默认可能缺 `kmod-virtio-*` | 包列表未显式包含 virtio 驱动 |
| 控制台 | ImmortalWrt 24.10 x86 强制 `console=ttyS0` 在最后，已由 `rebuild-gfc-image.sh` 注入 `console=tty1` 修复（`image/README.md:37-48`） | 云上无 VGA 时需反过来保留串口 |
| 磁盘扩容 | 依赖 `expand_root` + 两次自动重启（`95/96` 脚本） | 云盘在线扩容行为需验证 |
| 升级模型 | OpenWrt 用 `sysupgrade`，云主机无带外恢复；升级失败即失联 | 现有 OTA 只覆盖 runtime，不覆盖固件（`gfc-upgrade.sh`） |
| 运维习惯 | 无 apt、无 systemd、日志在 `logread`/`/tmp`（tmpfs） | 与现有 Ubuntu 运维手册冲突 |

### 2.4 同一镜像对公网节点攻击面的影响

**【事实】攻击面显著扩大，且当前默认配置不适合公网。**

| 暴露面 | 现状（Ubuntu 节点） | 同镜像后（ImmortalWrt） | 风险 |
|---|---|---|---|
| SSH | 22（Ubuntu 默认） | **dropbear 212**，且 `PasswordAuth`/`RootPasswordAuth` 可开（`configure-dropbear-ssh.sh:28-30`） | 高 |
| 出厂 root 密码 | 无统一出厂口令 | **硬编码 `Wgh@125434`**（`image/files/etc/uci-defaults/99-gfc-firstboot:92`） | **极高**（公网 = 已知口令） |
| LuCI | 无 | `uhttpd` 80，LuCI + rpcd | 高 |
| 刷码门户 | 无 | 80 端口 `/gfc/activate.html` 与 `/api/v1/activation*` 无鉴权 | 中 |
| 本机 API | 无 | `gfc-api` 8080（且鉴权为空实现，见既有分析） | 高 |
| 业务端口 | VLESS 8443 / Hy2 18443 | 相同 | 中 |
| 主机防火墙 | 可用 ufw/安全组 | **fw4 被禁用**（`disable-immortalwrt-fw4.sh`），只能依赖云安全组 | 高 |

**【判断】**：若不做裁剪，**云上公网节点 = 已知 root 口令 + 无主机防火墙 + 开放 LuCI + 无鉴权 API**，属于不可接受的风险组合。

### 2.5 必须改动的位置清单

1. 镜像构建：`deploy/immortalwrt/scripts/rebuild-gfc-image.sh`（包列表、role 首启、节点所需的 `python3`/`wireguard-tools`/`openvpn`）；
2. 首启：`image/files/etc/uci-defaults/99-gfc-firstboot`（角色分支、禁用 LuCI/门户、SSH 仅公钥、强制改密）；
3. 节点 Agent：`node_agent/apply.py:133`、`vpn.py:106`、新增 `deploy/immortalwrt/node/init.d/*`；
4. 控制面：`models.py`（`Node.role` 或统一 `Device`）、`main.py:159` 激活、`admin.py` 节点/设备列表、`schemas.py`；
5. 客户端：`config.go` 增加 role 读取、`cmd/gfc-api` 启动分支、`cmd/gfc-agent` 是否在 forward 角色下禁用；
6. 文档/契约：`docs/NFT_ARCHITECTURE.md`、`docs/CLIENT_STATE.md`、新增 `ROLE_PROFILE.md`。

### 2.6 主要风险

- **安全**：出厂口令、LuCI、无鉴权 API 上公网（最高）；
- **运维**：云主机升级/失联不可恢复，sysupgrade 与云盘语义冲突；
- **性能**：OpenWrt 内核模块/BBR/多队列与 Ubuntu 有差异，需重测；
- **组织**：Python Agent 迁 OpenWrt 的包体与依赖维护成本高，可能反推「用 Go 重写节点 Agent」；
- **契约**：同镜像意味着两套数据面的 nft 表可能共用 `inet gfc` 名，角色切换时必须确保互斥。

### 2.7 工作量量级

- 「同一镜像 + 角色开关 + 节点 procd 化 + 裁剪 LuCI」：**XL**（跨 OS 构建、Agent 运行时、控制面、文档）；
- 折中方案「节点仍用独立镜像，只统一产物与版本号」：**M**；
- 若把节点 Agent 重写为 Go 以复用同一二进制：**XL**，但可同时解决第 3 项的部分问题。

---

## 3. 改造二：终端↔节点改三层路由隧道（替代 VLESS+REALITY）

### 3.1 现有链路是否已具备三层能力

**【事实】具备一半。**

| 能力 | 终端 | 节点 |
|---|---|---|
| TUN 设备 | 有（`gfctun`，`singbox.go:480-489`） | **无**（入站只有 tproxy/vless/hy2） |
| 内核策略路由 | 有（`fwmark 0x2023 → table 2022`，`gfc-routing.sh:54-55,2236`） | 有（`fwmark 0x100 → table 100`，`routes.py:74`） |
| 路由转发/SNAT | 有（网关/旁路模式） | 有（`routes.py:45` masquerade） |
| 已有 VPN 范式 | 无 | **有**：`connectMode=openvpn` 时 `tproxy_iface=tun0`（`node_config.py:218-225`），OpenVPN 客户端连上游 backbone（`vpn.py:55`） |

**【判断】**：把「终端↔节点」换成 WG/OpenVPN 后：
- 终端侧：省掉 gvisor + TLS，由内核 WG 处理，**性能提升明确**；
- 节点侧：需要在 wg0 上继续 TPROXY → sing-box → SOCKS，**用户态代理不会消失**；
- 因此「三层化」的真实收益是**终端 CPU/吞吐**与**运维简化**，不是「去掉 sing-box」。

### 3.2 换协议要动哪些层次

1. **控制面数据模型**：`Line` 增加 `transport`（`reality|hy2|wireguard|amneziawg|openvpn|ipsec`）与密钥材料；`node_config.py:182` 生成对应 payload；`client_config.py` 下发客户端参数；
2. **节点 Agent**：新增 WG/AmneziaWG 服务端配置生成（keys、peers、AllowedIPs、MTU），`nft_render.py` 的 `tproxy_iface` 改为 `wg0`，`routes.py` 增加 `fwmark → wg0` 与回程路由，`apply.py` 增删服务；
3. **终端**：`render/singbox` 改为按 transport 渲染（或新增 `render/wg`），`orchestrator` 写内核接口与策略路由，`gfc-routing.sh` 的 mark 目标从 gfctun 改为 wg0；
4. **密钥生命周期**：控制面生成/轮换/吊销，`line_code` 带公钥，节点侧 `authorized_keys` 类机制；
5. **DNS**：现有 DNS 走节点 DoH→SOCKS（`singbox.py:278`），改 L3 后需决定 DNS 是否仍经代理（否则污染回归）；
6. **文档**：`docs/SINGBOX_ARCHITECTURE.md`、`docs/NFT_ARCHITECTURE.md` 的「唯一真相」需同步修订。

### 3.3 协议选型（落到本项目）

| 协议 | 性能 | 稳定性 | 抗封锁（跨境） | 与本项目适配度 | 结论 |
|---|---|---|---|---|---|
| **WireGuard** | ★★★★★ 内核态、低 CPU、低延迟 | ★★★★☆ 无状态、易重连；UDP 丢包敏感 | ★☆☆☆☆ UDP + 固定握手特征，易被识别/限速 | 镜像已编 `kmod-wireguard` + `wireguard-tools`，但明确「OEM future VPN; not dataplane」（`rebuild-gfc-image.sh:513-527`），**改造量最小** | 适合**节点↔上游**或**受信链路**；不适合作为跨境唯一通道 |
| **AmneziaWG** | ★★★★☆ 接近 WG（用户态略降） | ★★★☆☆ 依赖 out-of-tree 模块/用户态实现 | ★★★☆☆ 混淆可绕过简单 DPI | 需自维护内核补丁或 `amneziawg-go`；OpenWrt 打包成本高 | 可作为「WG + 抗封锁」折中，需 PoC |
| **IPsec/IKEv2** | ★★★★★ 内核 xfrm，可硬件卸载 | ★★★★☆ 成熟但配置复杂 | ★★☆☆☆ 500/4500 特征明显 | 镜像**未装 strongswan**；多线路由/多租户复杂 | 不推荐（投入产出比低） |
| **OpenVPN** | ★★☆☆☆ 用户态 TLS，吞吐低 | ★★★☆☆ TCP 模式易「TCP meltdown」 | ★★☆☆☆ 特征明显 | **已编入镜像**且节点已有 `vpn.py` 实现，改造量小 | 仅适合作为**过渡/备份**通道，不适合主力 |
| **Hysteria2 / TUIC** | ★★★★☆ QUIC，弱网好 | ★★★☆☆ UDP 被 QoS 时限速 | ★★★★☆ 有混淆（salamander） | **已在用**（`buildHysteria2FromPayload`、节点 `hysteria2-in`） | 保留为「弱网/抗封锁」通道，无需替换 |
| **VLESS+REALITY** | ★★★☆☆ 用户态 TLS + gvisor | ★★★★☆ 成熟 | ★★★★★ TCP/443 伪装，当前最优 | 已深度集成 | **跨境主力不建议替换** |

**【判断】结论：**
1. 如果目标是「跨境稳定 + 抗封锁」，**VLESS+REALITY 与 Hysteria2 已是本项目最合适的两个点**，改成 WG 是能力倒退；
2. 如果目标是「终端性能/简化」，优先做 **客户端单侧优化**（见 4.2 的 gvisor/TLS 调优），而不是换链路协议；
3. 若必须 L3，建议 **双栈**：跨境线路保留 REALITY/Hy2，**境内/受信/大流量线路**用 WireGuard（镜像已具备内核模块），由 `Line.transport` 决定；
4. **AmneziaWG** 是唯一值得做 PoC 的「WG 抗封锁」候选，但要先解决 OpenWrt 内核补丁/用户态二进制的打包与升级。

### 3.4 主要风险

- 抗封锁能力下降（最大产品风险）；
- 密钥分发与轮换引入新的凭证面（与既有 SOCKS 明文、出厂口令叠加）；
- 节点侧仍需 sing-box，架构并未简化，只是多了一套 VPN 栈；
- MTU/分片、UDP 被 QoS、双栈 IPv6 的边角问题会显著增加现场排障成本。

### 3.5 工作量量级

- 仅加 WireGuard 作为**可选 transport**（保留 REALITY）：**L**；
- 全面替换 REALITY：**XL**，且不建议。

---

## 4. 改造三：替换节点 sing-box

### 4.1 当前转发路径的用户态中转与瓶颈

**【事实】** 见 §1.1.3：**2 个用户态代理 + 1 个用户态 TCP 栈（gvisor）+ 1 层 TLS**，DNS 再吃一次 SOCKS detour。

**【判断】瓶颈排序：**
1. **终端 gvisor 栈**：所有 TUN 流量走用户态 TCP/IP，单进程，CPU 密集；`mtu=1500` 且无 GSO/GRO 卸载（`singbox.go:480-489`）；
2. **终端 TLS/REALITY**：每连接握手 + 用户态加解密；
3. **节点 SOCKS UDP-over-TCP**：`singbox.py:224` 默认把 UDP 塞进 TCP，QUIC/Hy2 业务会二次受损，且很多 SOCKS 提供商不支持；
4. **节点单进程多线路**：所有线路共享一个 sing-box 进程的调度与内存；
5. **DNS 经 SOCKS DoH**：增加首包延迟（`singbox.py:278`）。

### 4.2 四条路线对比

| 路线 | 要改的代码范围 | 风险 | 收益 |
|---|---|---|---|
| **A. 保留 sing-box（调优）** | `singbox.go:480-489`（stack/MTU）、`singbox.py:224`（UDP 策略）、`gfc-routing.sh`（GSO/多队列）、节点 systemd 资源限制 | 低 | 中：可拿回 10–30% 吞吐（需实测） |
| **B. 换 Xray-core** | 节点：重写 `node_agent/singbox.py` 全部渲染（VLESS Reality 入站、`user`/email 路由、SOCKS 出站、TPROXY 用 dokodemo-door + sockopt）；客户端：**Xray 无 TUN**，需 tun2socks，等于多一个用户态进程 | 中高 | 低：失去 Hysteria2 入站（Xray 不支持），终端更复杂 |
| **C. 换 mihomo** | 节点：重写渲染；**mihomo 不支持按 `auth_user` 做多线路由**，`_vless_auth_user_route`（`singbox.py:126`）语义不可移植 → 多租户分流会坏 | 高（功能缺口） | 低 |
| **D. WireGuard + nftables** | 只有当**上游从 SOCKS 改为 L3 对端**才成立；否则 nftables 无法终结 SOCKS，仍需 redsocks/ss-local 且 **UDP 不支持** | 极高（改上游产品） | 高（内核转发） |

**【判断】结论：**
- **不建议整体替换**。节点 sing-box 的核心价值不是「代理协议实现」，而是**多线路 `auth_user` 分流 + TPROXY + 双协议服务端**的组合能力；Xray/mihomo 都无法完整平移。
- 真正能显著降低开销的是 **D 的前提——上游从 SOCKS 变 L3**。如果产品能接受「上游节点 = WG 对端」，则节点可以变成「内核转发 + nftables」，sing-box 才能被移除；这已经超出「替换 sing-box」，属于**上游供应链改造**。
- 在不改上游的前提下，优先做 **A**：终端 gvisor→system 栈评估、MTU/GSO、SOCKS UDP 策略可配置、节点多实例/CPU 绑核。

### 4.3 主要风险

- Xray/mihomo 迁移期需要**双跑对照**，否则线上分流错误难回滚；
- `auth_user` 是多租户的核心语义，迁移丢失会导致**跨线路串流**（安全事故级）；
- 内核转发方案需要重新验证 conntrack/NAT/回程，且 `docs/NFT_ARCHITECTURE.md` 是「唯一真相」，改动成本高。

### 4.4 工作量量级

- A 调优：**S–M**；
- B/C 替换：**L**，且功能回退；
- D 改上游：**XL**。

---

## 5. 改造四：独立管理系统后台（对标 FortiGate）

### 5.1 现有控制面 API 完备度

**【事实】** 56 条 admin 路由（`admin.py`），加设备侧/远程/WebSSH/制品，覆盖：

- 资产：nodes（CRUD/路由/VPN/预览）、lines、socks、client-devices、live-catalog；
- 运营：dashboard、alerts、flow-stats、node-traffic、traffic-billing；
- 系统：settings（email/security）、users、operation-logs、meta/countries；
- 远程：reverse-ssh session、WebSSH、LuCI 反代（`nginx.conf:53-80`，`/cgi-bin/` 与 `/luci-static/`）。

**缺口【事实】：**
- **无统一错误码/错误信封**：到处 `HTTPException(detail="...")`；
- **无任务模型**：配置下发是「拉取 + version + ack」，没有 job/rollout/canary/回滚；
- **分页不一致**：部分接口分页（`PaginatedLines`），部分全量返回（nodes/socks/users）；
- **无 OpenAPI 客户端生成**：前端手写调用（`api/client.ts`）；
- **无幂等键**：重复点击会重复写；
- **无租户/站点作用域**：单租户模型。

### 5.2 前端可复用比例

**【判断】约 30%。**

| 可复用 | 需重写 |
|---|---|
| `api/client.ts`（请求封装）、类型定义、`utils/permissions.ts`、`RequireAuth`/`RequirePasswordChange`、`ClientWebSSHPage`（xterm）、图表库 | `MainLayout`（导航/信息架构）、所有列表/表单/详情页的密度与交互、策略编辑器、Dashboard、登录页视觉 |
| 20 个页面共约 **190KB TSX**（`NodesPage.tsx` 31.3KB、`ClientDeviceDetailPage.tsx` 26.1KB、`LineDetailPage.tsx` 16.3KB、`LiveCatalogPage.tsx` 15.2KB 为最大头） | FortiGate 风格：左侧分级导航、列表内联编辑、策略表（源/目的/服务/动作/日志）、对象引用图、顶部全局搜索与「CLI 控制台」感 |

### 5.3 多节点配置下发的一致性保障

**【事实】** 已有：
- `payload_version()`（`node_config.py:258`）sha256 前 16 位；
- 节点 `current_config_version`（`models.py:39`）；
- 拉取命中缓存（`main.py:251`）、ack 落版本（`main.py:276`）；
- 任何编辑置空版本以触发重拉（`admin.py:450-689`）。

**缺口【事实】：**
- **无群体推送事务**：节点各自轮询，先后生效，窗口期内配置不一致；
- **无灰度/批次/回滚**：只能靠人工改字段反推；
- **无期望状态对账**：没有周期性 diff「DB 期望 vs 节点回报」；
- **无乐观锁/修订号**：并发编辑 last-write-wins；
- **无变更审计**：`current_config_version` 变化不记 `OperationLog`。

### 5.4 鉴权与审计缺失

| 项 | 现状 | 缺口 |
|---|---|---|
| 登录 | HMAC token，7 天，无状态（`security.py`） | 无登出失效、无刷新、无并发会话管理、无 2FA、无 IP 白名单、无失败锁定 |
| 审计 | `OperationLog` + `_log_op`（`admin.py:182`），**28 处** | 登录/登出/失败登录、配置拉取、远程 SSH、WebSSH、线码查看（`read_sensitive`）均未审计；无操作前后 diff；无日志分页/筛选/导出/保留策略 |
| 密钥 | 首启生成（`platform_secrets.py:106`） | 初始口令 `admin123` 且 `/auth/setup-hint` 公开返回；`GFC_TOKEN_SALT` 默认值 |
| 传输 | nginx 80 反代 8181 | 无 TLS |

### 5.5 重做后台前必须先补齐的底座

**【建议】按依赖顺序：**
1. **认证与会话**：短 token + refresh、服务端会话表（可吊销）、2FA、登录限速/锁定、密码策略；
2. **审计中间件**：统一记录 actor/action/target/before/after/结果/IP，覆盖所有写接口与敏感读；
3. **API 规范**：统一错误码与信封、分页/排序/过滤规范、幂等键、OpenAPI 生成前端 SDK；
4. **变更模型**：`ConfigRevision`（期望状态快照）、`ConfigJob`（下发任务）、节点 ack 对账、灰度批次与一键回滚；
5. **作用域**：租户/站点/设备组，RBAC 到资源级（现为字段级）；
6. **可观测**：结构化日志、指标、trace id、健康检查聚合；
7. **部署底座**：TLS、备份/恢复、SQLite→Postgres（如需多实例）。

### 5.6 主要风险

- **换皮不换底**：只重写前端而不补审计/会话/任务模型，会把「不可审计、不可回滚」带到新界面；
- **双后台并存**：新后台 + LuCI + 设备本地 API 三套入口，权限模型不一致；
- **迁移期**：旧前端 190KB TSX 的隐性业务规则（如 `clientLineConfirm.ts`、`lineEnableConfirm.ts` 的确认文案与危险操作门禁）容易漏迁。

### 5.7 工作量量级

- 底座补齐：**L**；前端重写：**L**；整体：**L–XL**（取决于是否同步做多租户与 Postgres）。

---

## 6. 分阶段推进建议

### 阶段 0：低风险、明确收益（不依赖四项改造）

| 动作 | 依据 | 风险 |
|---|---|---|
| 设备 API 鉴权生效 / 收敛监听 | `gfc-client/internal/api/server.go:299-323` 空实现；`0.0.0.0:8080` | 低 |
| 关闭 `/auth/setup-hint` 公开初始口令；首启强制改密 | `auth_routes.py:30-39`、`platform_secrets.py:120` | 低 |
| 注入 `GFC_TOKEN_SALT`、控制面 TLS、OTA 强制 sha256 + 签名 | `security.py:34`、`upgrade.go:263` | 低–中 |
| sing-box 调优基线测量（stack/MTU/UDP 策略） | §4.1 | 低（先测量再改） |
| README 端口/版本校正 | 8080 vs 8181 | 低 |

这些动作**不需要等任何架构决策**，且直接降低第 1、4 项的上线风险。

### 阶段 1：底座能力（为第 4 项铺路，也服务第 1 项）

1. 认证会话改造 + 审计中间件；
2. 统一错误信封 + OpenAPI；
3. `ConfigRevision` / `ConfigJob` / 对账 / 回滚；
4. 角色与 enrollment 抽象（`role` 字段 + 统一引导），但**先不改部署形态**。

### 阶段 2：技术验证（PoC，不承诺上线）

| PoC | 验证问题 | 退出条件 |
|---|---|---|
| WG / AmneziaWG 终端↔节点 | 吞吐、CPU、跨境可用性、OpenWrt 内核模块/用户态打包 | 与 REALITY/Hy2 同条件对比；抗封锁不达标则只用于境内段 |
| 节点 sing-box 替代（Xray/mihomo） | `auth_user` 多线路由能否等价；Hy2 是否必须 | 无法等价即放弃 |
| 上游 L3 化（WG 对端） | 去掉 SOCKS 后的吞吐与运维 | 依赖供应链决策 |
| 同镜像 forward 角色 | cloud VM 启动、驱动、磁盘扩容、升级失联恢复 | 只能在隔离环境验证 |

### 阶段 3：产品化决策（需业务拍板）

- 是否接受「跨境链路仍用 REALITY/Hy2，L3 只用于境内/受信段」；
- 是否接受「上游从 SOCKS 迁到 L3」以换取节点去 sing-box；
- 同镜像是否只用于**私有云/受控机房**，公网节点继续独立镜像；
- 新后台是否同步做多租户与 Postgres。

### 收益/风险矩阵（速览）

| 动作 | 收益确定性 | 风险 | 建议顺序 |
|---|---|---|---|
| 安全债修复 | 高 | 低 | 立即 |
| 新后台底座 + 前端 | 高 | 中 | 1 |
| 终端数据面调优 | 中（需实测） | 低 | 1 |
| WG 境内/受信段 | 中 | 中 | 2 |
| 同镜像 forward | 低–中（运维收益） | 高（攻击面） | 2（仅受控环境） |
| 节点换 Xray/mihomo | 低 | 高 | 不建议 |
| 全面 L3 替代 REALITY | 低（抗封锁倒退） | 高 | 不建议 |

---

## 7. 待验证清单（PoC 前必须先有答案）

1. 终端 gvisor → system 栈是否可行（是否会与 `fwmark 0x2023 → table 2022` 形成回环；`singbox.go:476-489` 注释已说明曾因回环选 gvisor）；
2. 上游 SOCKS 是否支持 UDP ASSOCIATE / UDP-over-TCP 的真实比例（决定 Hysteria2 业务可用性）；
3. AmneziaWG 在 ImmortalWrt 24.10 的内核 ABI 与打包方式；
4. 云厂商是否允许导入自定义 x86_64 EFI 镜像、是否支持自定义内核模块；
5. `auth_user` 分流迁移到 Xray `user` 的等价性（含 Hy2 用户映射）；
6. 新后台是否需要「设备本地离线管理」——若需要，LuCI 不能直接删，只能隐藏。

---

## 8. 追加评估：awgm-box + AmneziaWG 三层隧道方案（2026-11-23 补充）

> 本节针对新设想做核实：**固件编入 AmneziaWG 与 sing-box 分支 awgm-box，用 awgm-box 同时提供 AmneziaWG 三层隧道与 VLESS+REALITY；两端都开 system 栈；对端公网地址走本地 WAN；节点考虑改用 Ubuntu。**
> 核实方式：读取 `hoaxisr/awgm-box` 与其上游 `amnezia-vpn/amnezia-box` 的源码与构建说明（2026-11-23 时点）。凡源码未覆盖的，明确标注「未核实」。

### 8.1 核实结论速览

| 问题 | 结论 | 依据 |
|---|---|---|
| awgm-box 是什么 | `hoaxisr/awgm-box`，89★、2026-11-16 仍在更新；上游是 `amnezia-vpn/amnezia-box`（"Amnezia's sing-box fork with the AWG endpoint"），再上游是 `SagerNet/sing-box` | 仓库元数据、amnezia-box README |
| 只能做 outbound？ | **不是。AWG 是 endpoint，支持 `listen_port` 与多 peer，能接收对端流量并交给路由器** → **可做服务端** | `protocol/awg/endpoint.go` 的 `NewConnectionEx`/`NewPacketConnectionEx`、`genIpcConfig` 的 `listen_port` |
| 有没有 `stack: system/gvisor/mixed` | **没有这个选项**。只有一个布尔 `useIntegratedTun`（注意是驼峰命名） | `option/awg.go` |
| TUN 的两种模式 | `useIntegratedTun=false`（默认）→ `amneziawg-go/v3/tun/netstack`（**gVisor 纯用户态，内核不可见**）；`true` → `sing-tun` 创建**真实系统 TUN** | `transport/awg/tun_network.go`、`tun_system.go`、`device.go` |
| 能否同时承载 AWG 与 VLESS+REALITY | **能**，同一份配置内 endpoint（awg）+ outbound（vless/reality）可共存；构建标签含 `with_awg,with_utls,with_quic,with_gvisor` | `docs/amnezia/build.md` |
| 底层是内核 WG 还是用户态 | **用户态**：`amneziawg-go/v3/device`（wireguard-go 的 Amnezia 分叉），加解密与隧道收发包都在用户态 | `transport/awg/device.go` |
| 有无用户文档 | **几乎没有**：`docs/amnezia/` 只有 build/consumer/maintenance/release，没有 AWG endpoint 的配置文档 | `docs/amnezia` 目录列表 |
| 版本成熟度 | 分支/版本形如 `1.15.0-alpha.13-awgm.N`，是 **alpha 基线** | 默认分支名、OpenWrt 打包说明 |

**对用户表述的两处修正：**
1. 「awgm-box 开 system 栈」应写成 **`useIntegratedTun: true`**；它不是 sing-box TUN 入站那种 `stack` 枚举，配置项名也不同（驼峰）。
2. 「系统栈 = 性能更好」不成立：系统 TUN 只解决**可达性**（内核可见、可 ping、可转发），加解密仍是用户态，且 `systemTun.BatchSize()` 返回 **1**（关闭批量收发），吞吐需实测，不能假设优于现有 gvisor 方案。

### 8.2 awgm-box 的 AWG 能力细节

**出站/客户端能力（事实）：**
- endpoint 通过 `dialer.NewWithOptions(... DirectOutbound: true)` 建立外层 UDP；可通过 `DialerOptions` 指定 `bind_interface` / `routing_mark`，这就是「对端公网地址走本地 WAN 出局」的落点；
- 构造 endpoint 时会遍历 peers，把每个 **peer.address（纯 IP）** 加入 `excludedIps`，并据此生成 TUN 路由排除项（`endpoint.go` 中 `excludedPrefixBuilder.Add(addr)`）。**注意：只有合法 IP 才会被排除；若 peer 地址填域名，`netip.ParseAddr` 失败 → 默认路由可能把去往对端的 UDP 也吸进隧道，形成环路。**
- 默认 `MTU=1408`，并强制 `UDPFragmentDefault=true`。

**入站/服务端能力（事实）：**
- `listen_port` 写入 wireguard-go IPC 配置 → 设备进入监听状态；
- 收到的连接/包通过 `NewConnectionEx` / `NewPacketConnectionEx` 注入 `adapter.Router`，并带上 `Inbound = endpoint.tag`、`Source`、`Destination`；
- **但仅限 `useIntegratedTun=false`（netstack）路径**；`true` 时数据由内核 TUN 直接进出，**不经过 sing-box 路由**。
- AWG 没有 `auth_user` 概念（认证靠公钥）；一条线路一个 peer、分配一个内层 `/32`，仍可用 `source_ip_cidr` 做分流。

**AWG 参数（事实）：**
- 支持 `Jc/Jmin/Jmax`（垃圾包）、`S1-S4`、`H1-H4`、`I1-I5`、`header_protection_key`、`content_padding_addition`、`random_trailers`、`disable_cookies`、rekey 相关参数；
- **这些混淆参数必须两端完全一致**（S1-S4、H1-H4、HeaderProtectionKey），否则握手失败；控制面必须成组下发，轮换需协调重启。

**未核实项（明确标注）：**
- AWG 在 OpenWrt 24.10 上的内核模块可用性/预编译包；`hoaxisr/awgm-box` 是否有 x86_64 构建（第三方 OpenWrt 打包明确说「x86 不编译」，面向路由器架构）；
- 该 fork 在 `useIntegratedTun=true` + 多 peer 场景下的稳定性（无公开文档、无 issue 证据）；
- 实际上限吞吐与 PPS（必须真机测）。

### 8.3 若 awgm-box 不能/不适合做服务端，节点侧替代

| 方案 | 形态 | 对现有节点架构的影响 |
|---|---|---|
| **内核 `amneziawg` 模块 + `awg`/`awg-quick`** | 树外 DKMS 模块；接口名由配置文件名决定（如 `awg0`） | 最贴近现状：等价于把 `connectMode=openvpn` 的 tun0 分支换成 awg0；TPROXY/SNAT/静态路由逻辑可复用；性能最好；但依赖 DKMS 与内核版本 |
| `amneziawg-go`（standalone） | 用户态二进制 + tun | 与 awgm-box 同为用户态，接口名可控（`awg-quick` 风格），但多一个进程要托管 |
| 继续用 awgm-box 做服务端 | 同二进制，`useIntegratedTun=true` | 少一个组件，但接口名**不可配**（见 8.4），节点 Agent 需动态发现接口名 |

**结论**：节点侧优先 **内核 amneziawg + awg-quick**；awgm-box 更适合放在**终端侧**（因为它同时要 VLESS+REALITY）。

### 8.4 三层可达的真实条件（用户设想中「必要但不充分」的清单）

**硬前提（缺一不可）：**
1. 两端都用 `useIntegratedTun: true`（否则只有用户态 netstack，内核看不到接口）；
2. `net.ipv4.ip_forward=1`，且 `net.ipv4.conf.<awg_if>.forwarding=1`；
3. FORWARD 链放行（OpenWrt 已禁用 fw4，需自建 nft 规则；Ubuntu 需 ufw/nft 放行）；
4. `allowed_ips` 正确：客户端需含目标前缀（或 0.0.0.0/0）；服务端每个 peer 的 `allowed_ips` 必须含该客户端的**内层地址**，否则回程被丢；
5. 回程路由/NAT：站点互访时，要么客户端对 LAN 做 SNAT，要么服务端加回到客户端 LAN 的路由；
6. `rp_filter` 建议置 2（非严格），否则非对称路径会被丢；
7. MTU 与 MSS：外层 1500 → 隧道默认 1408；若开 `content_padding_addition` / `random_trailers` 还要再降；必须在两端加 TCP MSS clamp（`nft ... tcp option maxseg size set rt mtu` 或路由器 MSS 规则），否则大包黑洞、能 ping 不能开网页；
8. 接口名：awgm-box 的 AWG endpoint **没有 `name` 字段**，系统 TUN 名由 `tun.CalculateInterfaceName("")` 自动生成。现有 `gfc-routing.sh` 硬编码 `gfctun`（`gfc-routing.sh:50-62`），必须改为 fwmark 路由或在启动后动态发现接口名，否则规则全落空。

**必要但不充分（用户设想里容易漏的）：**
- 只设 `ip_forward` 不设 FORWARD/rp_filter → 不通；
- 只配 `allowed_ips` 不配服务端回程 `allowed_ips` → 单向通；
- 只配 TUN 地址不配路由 → 只有本机可达；
- 只开 system TUN 但 `allowed_ips` 用了域名/错误前缀 → 路由不进隧道或环路；
- 只配 MTU 不做 MSS clamp → 小包通、大包挂。

**ARP/二层广播：不会穿过 L3 隧道。** AWG 是 IP-over-UDP，只承载单播 IP。ARP、DHCP 广播、mDNS/SSDP、依赖 L2 邻居发现的协议都不会跨隧道。因此：
- 若需求是「对端盒子能 ping 通、能 SSH、能访问对端 LAN 的 IP 服务」→ L3 足够；
- 若需求是「像同一交换机一样发现设备/自动分配 IP」→ L3 不满足，必须保留 L2 桥接（与透明模式当前依赖 ARP/MAC 的做法冲突，见 §1 与 `docs/TRANSPARENT_MODE.md`）；
- `proxy ARP` 只在「客户端把网关指向一个并不在本链路的 IP」时才需要，属于特定拓扑的补丁，不是通用解法。

### 8.5 关键判断：节点换 AWG 后，sing-box 能不能去掉？

**不能。** 分层如下：

| 层次 | 现状 | AWG 能否替代 | 说明 |
|---|---|---|---|
| 终端↔节点传输 | VLESS+REALITY / Hysteria2 | ✅ 可替代 | AWG 成为新的加密传输 |
| 终端侧 L3 入口 | sing-box TUN（gvisor） | ✅ 可替代 | 内核 TUN + 路由 |
| 节点侧接客 | nft TPROXY :12345 | ✅ 可替代（改为 awg0 上 TPROXY） | 现有 openvpn→tun0 分支就是模板 |
| **IP → SOCKS 转换** | 节点 sing-box `tproxy` 入站 + `socks` 出站 | ❌ **不能** | 上游是 SOCKS5；内核/nft 无法终结 SOCKS，必须有用户态代理 |
| **多线路由** | `source_ip_cidr` 分流 + VLESS `auth_user` | ⚠️ 部分 | `auth_user` 消失；但 TPROXY 保留源 IP，`source_ip_cidr` 仍可用；AWG 侧按内层 /32 区分线路 |
| DNS | 节点 DoH 经 SOCKS | ❌ 不能 | 仍需用户态代理链 |

**两种 TUN 模式的取舍（最关键的技术结论）：**

| 目标 | `useIntegratedTun=false`（netstack） | `useIntegratedTun=true`（系统 TUN） |
|---|---|---|
| 内核可见接口、同机 ping、路由转发 | ❌ | ✅ |
| AWG 入站走 sing-box 路由（可链到 VLESS/其它 outbound） | ✅ | ❌（内核旁路） |
| 节点按源 IP 分流到 SOCKS | ✅（sing-box 规则） | ✅（nft TPROXY 后再进 sing-box，源 IP 保留） |
| 性能 | gVisor 用户态 | 内核 TUN + 用户态 crypto，`BatchSize=1` 无批量 |

所以用户设想的「system 栈 + 对端可达」与「sing-box 内做多线路由」**不能在同一条入站路径上同时成立**：要么内核直通（需 nft TPROXY 补回代理链），要么 sing-box 路由（失去内核可达性）。

**对现有代码的改动范围（事实映射）：**
- 客户端 `gfc-routing.sh`：TUN 目标从 `gfctun` 改为 AWG 接口（或改为纯 fwmark/路由匹配）；`gfc-sing-box` 的 `setcap`/`/dev/net/tun` 逻辑需兼容 AWG endpoint；若同时保留 VLESS，需要两套路由域（按 mark 或 metric 选择）；
- 客户端 `render/singbox`：新增 `awg` endpoint 渲染（`useIntegratedTun`、peers、混淆参数），并处理「AWG + VLESS 两个出口的 route 规则」；
- 节点 `singbox.py`：新增 AWG endpoint（若用内核 awg，则改为外部接口）+ `tproxy_iface=awg0`；`nft_render.py`/`routes.py` 基本不动（沿用 openvpn tun0 范式）；
- 控制面：`Line.transport`、密钥/混淆参数下发、`node_config.py`/`client_config.py`/`line_code.py`、`models.py`、`admin.py` 线路表单；
- 状态机：`proxymode` 的 gateway/bypass/transparent 与「AWG 在线/离线」不是同一维度，需要新增健康检查与回退（AWG 挂掉时回 VLESS 不是 `urltest` 能完成的，属于模式切换）。

### 8.6 Ubuntu 作为转发节点底座

**推荐：Ubuntu 24.04 LTS（内核 6.8，或 HWE 6.11/6.14），仅用于节点；终端继续 ImmortalWrt。**

| 维度 | Ubuntu 24.04 节点 | ImmortalWrt 节点 |
|---|---|---|
| AmneziaWG | 官方 PPA `ppa:amnezia/ppa` + `amneziawg`，依赖 `linux-headers-$(uname -r)`，`modinfo amneziawg` 验证；树外模块 | 需 OpenWrt kmod，未见官方预编译包（未核实） |
| 内核升级 | DKMS 自动重建；若 headers 缺失/云内核变体（`linux-aws`/`linux-virtual`）不匹配 → **重启后模块丢失、隧道不通** | 内核与模块同发布，无 DKMS；但升级要整机 sysupgrade |
| 镜像/写放大 | 1.5–3GB，ext4 日志写放大 | ~100–200MB squashfs + overlay，写放大低 |
| 启动 | 10–20s 量级 | 秒级 |
| OTA | apt / 需自建编排 | sysupgrade 保留配置 |
| 攻击面 | sshd + 业务端口，无 Web UI | **LuCI 80、dropbear 212、刷码门户 80、无鉴权 API 8080、fw4 已禁用**（见 §2.4） |
| 运维 | 团队熟悉、工具链全 | 嵌入式经验要求高、云上易失联 |

**结论：一套系统双角色不成立；应采用「双系统分工」**——终端 ImmortalWrt（硬件适配、LuCI、低写放大），节点 Ubuntu LTS（内核模块、运维成熟、无 GUI 暴露面）。这与上一轮 §2 的判断一致，只是把「同镜像」降级为「同版本策略 + 共享配置模型」。

### 8.7 抗封锁现实性

| 维度 | AmneziaWG | VLESS+REALITY | Hysteria2 |
|---|---|---|---|
| 传输 | UDP（任意端口） | TCP/443，真实 TLS 握手伪装 | QUIC/UDP |
| 被动识别 | 已混淆 WG 特征，强于原生 WG | 弱特征，最像正常 HTTPS | 中等，需混淆 |
| 主动探测 | 无应用层响应伪装，探测可区分 | REALITY 回落真实站点，最强 | 有 salamander，但仍是 QUIC |
| UDP 封锁/QoS | **致命**：UDP 被限速/阻断即全断 | 不受影响 | 同样受 UDP QoS 影响 |
| 高丢包弱网 | 无 FEC，TCP-in-UDP 易崩 | TCP 重传，尚可 | Brutal 拥塞控制，最好 |
| 与本项目契合 | 新增一套栈；不替代 SOCKS | 已深度集成 | 已集成 |

**判断**：AWG 的混淆只解决「WG 指纹识别」，**解决不了 UDP 被限速/封锁**，也没有 REALITY 的主动探测防护。跨境主链路用它，抗封锁能力**低于**现有 REALITY/Hy2；只适合「UDP 可用、对端可信、需要 L3 可达」的线路。

### 8.8 这条路线要改的文件与验证清单

**改动文件（按端）：**
- 终端：`internal/render/singbox/singbox.go`（新增 AWG endpoint）、`internal/orchestrator/orchestrator.go`、`deploy/immortalwrt/gfc-routing.sh:50-62,2236`、`deploy/immortalwrt/package/files/etc/init.d/gfc-sing-box`、`internal/network/`（接口与路由）、`internal/config/config.go`（transport）；
- 节点：`node_agent/singbox.py`（AWG endpoint 或外部接口）、`node_agent/nft_render.py:35-58`、`node_agent/routes.py:74`、`node_agent/apply.py:59`、`deploy/node/install-ubuntu.sh`（amneziawg PPA/DKMS）；
- 控制面：`models.py`（Line.transport/AWG 参数）、`node_config.py:182`、`client_config.py`、`line_code.py`、`admin.py` 线路接口、`web-ui` 线路表单；
- 文档：新增 `docs/AWG_TRANSPORT.md`，修订 `docs/NFT_ARCHITECTURE.md`、`docs/SINGBOX_ARCHITECTURE.md`。

**真机验证清单：**
1. `modinfo amneziawg` 在目标内核（含云内核）可用；重启后仍可用；apt 升级内核后 DKMS 重建成功；
2. 两端 `useIntegratedTun=true` 时能否 `ping` 对端内层地址、能否访问对端 LAN 服务；
3. 接口名实际值，`gfc-routing.sh` 是否命中；fwmark 路由是否仍正确；
4. 双向吞吐/PPS（对比现有 REALITY/Hy2 与内核 WG）；
5. MTU 1280/1360/1408 三档 + MSS clamp 的大包测试；
6. `content_padding_addition`/`random_trailers` 开启后的吞吐与 MTU；
7. 混淆参数不一致时的失败表现（应有明确日志，而不是黑洞）；
8. 网络切换（Wi-Fi/4G/重拨）后的重握手时间；
9. 多 peer / 多线路：内层 /32 与 `source_ip_cidr` 分流是否正确、有无串线；
10. UDP 被限速环境下的表现；AWG 掉线时回退 VLESS 的切换时间；
11. OpenWrt 上 awgm-box 二进制体积/内存（UPX 压缩版运行需解压到内存）；
12. `useIntegratedTun=true` 下 AWG 入站与 nft TPROXY 是否形成环路（重点）。

### 8.9 本节参考来源

- [hoaxisr/awgm-box](https://github.com/hoaxisr/awgm-box)（实际仓库，fork 自 amnezia-box）
- [amnezia-vpn/amnezia-box](https://github.com/amnezia-vpn/amnezia-box) 及 [README](https://github.com/amnezia-vpn/amnezia-box/blob/master/README.md)
- [option/awg.go](https://github.com/amnezia-vpn/amnezia-box/blob/master/option/awg.go)、[protocol/awg/endpoint.go](https://github.com/amnezia-vpn/amnezia-box/blob/master/protocol/awg/endpoint.go)
- [transport/awg/device.go](https://github.com/amnezia-vpn/amnezia-box/blob/master/transport/awg/device.go)、[tun_network.go](https://github.com/amnezia-vpn/amnezia-box/blob/master/transport/awg/tun_network.go)、[tun_system.go](https://github.com/amnezia-vpn/amnezia-box/blob/master/transport/awg/tun_system.go)
- [AmneziaWG 官方说明](https://amnezia-vpn.org/documentation/amnezia-wg/)、[AWG 参数说明](https://wiki.amnezia.host/awg-parameters.html)
- [AmneziaWG 内核模块安装（Ubuntu/Debian）](https://docs.amnezia.org/documentation/instructions/install-amneziawg-kernel-module-linux/)
- [sing-box WireGuard endpoint 文档（对照）](https://sing-box.sagernet.org/configuration/endpoint/wireguard/)

---

## 9. awgm-box 路线最终结论

### 9.1 值不值得走

**作为主线替换：不值得。作为可选的一条 L3 传输做小范围 PoC：值得。**

**不走的理由（按权重）：**
1. **抗封锁倒退**：AWG 是 UDP，混淆只对「WG 指纹」有效；遇到 UDP 限速/封锁即全断，且没有 REALITY 的主动探测防护。当前跨境主链路用它是降级。
2. **去不掉 sing-box**：上游是 SOCKS，IP→SOCKS 的转换必须在用户态完成。AWG 只替代「传输 + 接客」，节点仍需用户态代理与多线路由。
3. **依赖 alpha 分叉**：87★、`1.15.0-alpha` 基线、无用户文档、无 x86 构建（第三方 OpenWrt 打包明确不编 x86），维护与升级风险高。
4. **两种 TUN 模式互斥**：`useIntegratedTun=true` 拿到内核可达性，但同时失去 sing-box 路由；要补回代理链必须再加 nft TPROXY，架构反而更绕。
5. **接口名不可配**：AWG endpoint 没有 `name`，与 `gfc-routing.sh` 硬编码 `gfctun` 冲突，必须引入动态发现或改路由模型。
6. **同镜像双角色不成立**：节点与终端的内核、服务管理、攻击面差异没有因为 AWG 而消失（§8.6）。

**可以走的条件（同时满足才做）：**
- 目标是「对端 LAN 可达、可 ping、可路由转发」这类**L3 运维需求**，而不是提升抗封锁；
- 线路的 UDP 未被限速/封锁，且对端可信；
- 能接受「AWG 只作为可选 transport，REALITY/Hy2 继续保留」；
- 先把节点改成 Ubuntu 24.04 + **内核 amneziawg + awg-quick**（确定性接口名、性能更好），终端再评估 awgm-box。

### 9.2 若走，最小可行改造（MVC）

1. **不换现有 sing-box 角色**：新增 `transport=awg` 作为第 4 种线路传输，保留 reality/hy2；
2. **节点**：Ubuntu 24.04 + `amneziawg` 内核模块 + `awg-quick`（接口固定 `awg0`）+ 现有 nft TPROXY（`tproxy_iface=awg0`），复用 `connectMode=openvpn` 的 tun0 分支代码路径；
3. **终端**：优先内核 amneziawg（若 OpenWrt kmod 可用）；不可用时才用 awgm-box 的 AWG endpoint，并**只用 `useIntegratedTun=true`**；
4. **路由**：终端把目标流量按 fwmark/路由导入 AWG 接口；节点 TPROXY 后再进 sing-box → SOCKS，保持 `source_ip_cidr` 分流；
5. **控制面**：`Line.transport` + AWG 参数组（两端一致的 S/H/HeaderProtectionKey）+ 每线路内层 /32；line code 携带客户端公钥与服务端参数；
6. **回退**：AWG 健康检查失败 → 线路标记降级 → 终端切回 reality（按模式切换处理，不做 urltest 混组）；
7. **只开一条试点线路**，用 §8.8 的 12 项清单验收后再谈推广。

### 9.3 一句话结论

> **awgm-box 确实能提供 AmneziaWG 服务端与三层可达，但它的「system 栈」只买到达性、买不到性能，也买不到去 sing-box 或抗封锁；它适合做一条可选的 L3 线路，不适合替代现有跨境主链路。节点继续用 Ubuntu LTS 是正确的，终端继续用 ImmortalWrt 也是正确的——应放弃「一套镜像双角色」，改为「双系统 + 共享配置模型 + 可选 AWG 传输」。**

---

## 10. 目标架构核实：awgm-box 单实例承载「AWG 服务端 + 接客 + 转 SOCKS」

本节针对新明确的目标链路：客户流量进入 GFC 盒子 → 盒子按 nft 规则送进 AmneziaWG 隧道（两端都是 awgm-box）→ 节点收到后按路由规则送到对应国家/地区的 SOCKS 出网；并讨论用 awgm-box 在节点替代现有 sing-box 入站与传输。

**结论先行：有条件可实现，但必须先纠正三个前提。**

1. **awgm-box 本身就是 sing-box**（`amnezia-box` → `sing-box` 的分叉），所以「用 awgm-box 替代 sing-box」准确说法是「用 AWG endpoint 替代 VLESS/Hy2 入站与跨境传输」，**IP→SOCKS 的转换仍然由同一个 sing-box 路由引擎完成**，并没有减少对 sing-box 的依赖。
2. **节点侧不需要用 TPROXY 去「接」AWG 隧道流量**。在 `useIntegratedTun=false`（非集成 / 用户态栈）下，AWG endpoint 解密后的连接会直接进入 sing-box 路由引擎；TPROXY 只对「内核网络接口上的流量」才有意义。把 TPROXY 当成 AWG 的接客层，是概念错位。
3. **`auth_user` 在 AWG 场景不可用**。按线路分流必须从「鉴权用户」退回到「内层源 IP（`source_ip_cidr`）」，这会改变控制面的线路身份模型，是本路线最大的隐性成本（见 §10.3）。

### 10.1 单实例能力逐项核对

核对基线为 `hoaxisr/awgm-box` 默认分支 `awg-1.15.0-alpha.13` 的源码（fork 自 `amnezia-vpn/amnezia-box`，后者 fork 自 `SagerNet/sing-box`）。

| 能力 | 结论 | 源码依据 | 关键限制 |
|---|---|---|---|
| AWG 服务端（`listen_port`） | **支持** | `option/awg.go` 的 `AwgEndpointOptions.ListenPort uint16`；`protocol/awg/endpoint.go` 的 `genIpcConfig` 写入 `listen_port=` | 需为每个客户端配置 `peers[].public_key` + `peers[].allowed_ips`；未在官方文档中看到 server 场景说明，生产验证需自做 |
| 多 peer / 多线路 | **支持** | `peers []AwgPeerOptions`；UAPI 逐 peer 下发 `public_key`/`allowed_ip` | peer 的 `allowed_ips` 不能大面积重叠（见 §10.2） |
| `tproxy` 入站 | **支持（TCP+UDP）** | `include/registry.go` 无条件 `redirect.RegisterTProxy(registry)`；`protocol/redirect/tproxy.go` 用 `tun.UDPNat` 处理 UDP | 仅 Linux；需 `CAP_NET_ADMIN` + TPROXY 策略路由 |
| `redirect` 入站 | **支持，但仅 TCP** | `protocol/redirect/redirect.go` 的 `Network: []string{N.NetworkTCP}` | 不能用于 UDP/DNS/QUIC，不建议作为主接客方式 |
| 多个 SOCKS 出站 | **支持** | `include/registry.go` 注册 `socks.RegisterOutbound`；现有节点已按线路生成多个 `socks-<lineId>` 出站（`node_agent/singbox.py:255-272`） | 无 |
| `route` 按 `source_ip_cidr` 分流 | **支持** | `protocol/awg/endpoint.go` 的 `NewConnectionEx`/`NewPacketConnectionEx` 设置 `metadata.Source = source`；现有节点已用 `source_ip_cidr`（`singbox.py:279-286`） | 依赖客户端不 NAT 或按线路分配唯一内层 IP |
| 同实例共存（endpoint + tproxy inbound + socks outbound + route） | **有条件支持** | 配置层面 `endpoints`/`inbounds`/`outbounds`/`route` 可同时存在；AWG 入站是否进路由取决于 `useIntegratedTun` | `useIntegratedTun=false` 才进路由；`true` 时内核 TUN 绕过路由引擎（见下） |
| `useIntegratedTun=true` 时 AWG 入站进路由 | **不支持** | `transport/awg/device.go`：`newSystemTun(...)` 不接收 `Handler`；`systemTun.SetDevice` 为空；注释明确「Handler 只被非集成 tun 使用」 | 必须再加 nft TPROXY 把内核 TUN 流量拉回 sing-box |
| 接口名可控 | **不支持** | `option/awg.go` 无 `name` 字段；`transport/awg/tun_system.go` 用 `tun.CalculateInterfaceName("")` | 与 `gfc-routing.sh` 的固定接口名模型冲突 |
| 每 peer 统计 | **支持** | `transport/awg/device.go` 的 `IpcGet()`；`experimental/clashapi/awg.go` 暴露 `GET /awg/{tag}/peers` | 仅公钥/握手/收发字节；无逐连接信息（见 §10.6） |

**对 §8 的一处技术修正**：`amnezia-box` master 的非集成模式确实用 `amneziawg-go/v3/tun/netstack`；但 `awgm-box` 的 `awg-1.15.0` 分支已改为 `sing-tun` 的 Go 栈（`transport/awg/tun_network_stack.go` 的 `tun.NewGo` + `peerRouter`），并通过 `tun.Handler` 把入站交给 endpoint。两者都是用户态 TCP/IP 栈，**结论不变**：非集成模式可以把 AWG 入站送进 sing-box 路由，集成模式不能。

**底层实现**：两种模式用的都是 `amneziawg-go/v3/device`（`wireguard-go` 衍生）**用户态**实现，不是内核 `amneziawg` 模块。因此「开 system 栈」只改变数据包的去向（内核 TUN vs 用户态栈），不改变加解密仍在用户态这一事实。该分支也没有正式 release notes，以上能力以源码为准。

### 10.2 AWG 服务端交给路由引擎时，源 IP 是否保留

| 路径 | 源 IP 表现 | 依据 |
|---|---|---|
| 非集成（`useIntegratedTun=false`） | **保留内层源 IP**：`metadata.Source = source`，`source` 来自隧道内层 IP 头 | `protocol/awg/endpoint.go` |
| 集成（`useIntegratedTun=true`） | **保留内层源 IP**：解密后的 IP 包写入内核 TUN，内核按原始源地址转发 | `transport/awg/tun_system.go` |
| nft TPROXY（对内核 TUN 或 LAN） | **保留源 IP**：TPROXY 不做 NAT；`NewPacketConnectionEx` 显式 `metadata.Source = source` | `protocol/redirect/tproxy.go` |

**会丢失源 IP 的配置：**

1. **客户端对 AWG 接口做 MASQUERADE/SNAT**：所有 LAN 设备变成同一个隧道 IP，节点只能看到「一条线路」，看不到单设备。这是最常见、也最容易被忽略的丢法。
2. **节点对 `awgX` 做 SNAT**：节点再送 SOCKS 前若做源地址转换，`source_ip_cidr` 规则会失效或串线。
3. **`redirect`（REDIRECT）**：只改目的地址、不改源地址，源 IP 仍保留；但它只支持 TCP，不能覆盖 UDP。
4. **WireGuard 的 cryptokey routing 源校验**：服务端 peer 的 `allowed_ips` 必须覆盖该 peer 发来的内层源地址，否则 amneziawg-go 会丢弃「invalid source address」的包。这不是 NAT，但会表现为「能握手、不能上网」。

**关键约束（必须写进控制面模型）：**

- 若客户端不 NAT，则每个 peer 的 `allowed_ips` 必须包含其 LAN CIDR；而多个客户端的 LAN 常常都是 `192.168.1.0/24`，**重叠的 `allowed_ips` 会让服务端无法按源地址区分 peer**，返回流量也会走错 peer。
- 因此推荐：**每条线路分配唯一内层 `/32`，客户端把 LAN 流量 NAT 到该 `/32`**。这样服务端 peer 的 `allowed_ips` 只需写该 `/32`，`source_ip_cidr` 也稳定等于线路身份；代价是失去「单设备」粒度。
- 若产品必须保留单设备分流，则必须给每个设备分配不重叠的内层地址，或放弃「所有客户端共用同一 AWG 服务端口」的做法（例如每线路一个 endpoint/端口/实例），复杂度显著上升。

### 10.3 peer 身份：路由层、统计层与 `auth_user`

**路由层：拿不到公钥，只能拿到源 IP。**

- `protocol/awg/endpoint.go` 只设置 `metadata.Inbound`（endpoint tag）、`InboundType`、`Source`、`Destination`，**没有设置 `metadata.User`**。
- sing-box 的 `route` 规则没有「peer 公钥」字段；可用的等价物只有：
  - `inbound: "awg"`：匹配该 endpoint 的全部 peer；
  - `source_ip_cidr`：匹配内层源 IP（推荐，配合每线路唯一 `/32`）；
  - `auth_user`：**永远为空**，写了也不会命中。
- `auth_user` 不可用的原因：它是 VLESS/Hysteria2/Trojan 等「有用户鉴权的入站」在握手后写入的字段；AWG 的鉴权单位是公钥，endpoint 不产生用户名。现有节点正是靠 `auth_user` 做按线路分流（`node_agent/singbox.py:126-155`），迁到 AWG 后这段逻辑必须重写为 `source_ip_cidr`。

**统计层：可以拿到每 peer 数据，但要自己做映射。**

- `transport/awg/device.go` 的 `IpcGet()` 返回 WireGuard UAPI 文本，含每个 peer 的 `public_key`、`last_handshake_time_sec`、`tx_bytes`、`rx_bytes`；`experimental/clashapi/awg.go` 将其暴露为 `GET /awg/{tag}/peers`。
- 该文件注释明确：**endpoint 的流量不会出现在 Clash API 的 `/connections` 里**（"endpoint, not inbound"）。因此不能用现有的连接级统计去计量 AWG 线路。
- 控制面需要维护 `peer public_key ↔ line_id ↔ 内层 /32` 三元组，才能把 `/awg/{tag}/peers` 的字节数记账到线路。

**排障含义：**

- 可按线路看「最近握手时间 / 收发字节」，判断隧道是否活着；
- 不能按设备看连接、不能看域名、不能按用户鉴权；
- 单设备排障只能依赖节点 debug 日志里的 `inbound connection from <source>`，或客户端侧抓包。

### 10.4 客户端侧：TPROXY 还是 fwmark + ip rule + 路由到隧道接口

**推荐：fwmark + ip rule + 路由到 AWG 接口，不要用 TPROXY。**

现有终端已经是这个模型，而不是 TPROXY：

- `gfc-routing.sh:50-55`：`TUN_IFACE`、`MARK=0x2023`、`TABLE=2022`；
- `gfc-routing.sh:2236-2238`：`ip rule add pref 100 fwmark 0x2023 lookup 2022` + `ip route replace default dev $TUN_IFACE table 2022`；
- nft 侧对 LAN/本机流量设置 `meta mark`，再由上面的规则送入 TUN。

| 维度 | fwmark + ip rule + 路由到接口 | TPROXY |
|---|---|---|
| 数据路径 | 内核直接按路由把包送进隧道接口，无用户态拷贝 | 内核 TPROXY 把包交给本地监听 socket，进用户态代理 |
| 是否需要本地代理进程 | 不需要（客户端只做转发） | 需要（sing-box/其他代理监听端口） |
| 原始目的地址 | 不需要保留（隧道对端按 IP 头转发） | 必须保留（`tproxy` + `IP_TRANSPARENT`） |
| 源 IP | 保留（不做 NAT 时） | 保留（TPROXY 不做 NAT） |
| UDP | 原生支持 | 需 TPROXY UDP + `udp_nat`，配置更复杂 |
| 额外要求 | `ip_forward=1`、策略路由、MTU/MSS、`rp_filter` | `ip rule fwmark 0x1 lookup 100`、`local 0.0.0.0/0 dev lo table 100`、`CAP_NET_ADMIN` |
| 适用 | **L3 隧道网关（本方案）** | 本机透明代理 / 需要保留原目的地址的代理入站 |

**结论**：客户端应沿用现有 `MARK/TABLE` 机制，把 `TABLE` 的默认路由从 `gfctun` 换成 AWG 接口（或按模式二选一）。TPROXY 只在「客户端也要跑本地代理入站」时才需要，与 AWG 的 L3 转发是两套东西。

**与现有代码的冲突点：**

| 位置 | 现状 | 冲突 / 改法 |
|---|---|---|
| `gfc-routing.sh:50` | `TUN_IFACE="${GFC_TUN_INTERFACE:-gfctun}"` | 已是环境变量可覆盖，但 AWG endpoint **不能指定接口名**，必须先发现实际名字再注入 |
| `gfc-routing.sh:2229-2238` | `wait_tun` + 默认路由到 `$TUN_IFACE` | AWG 接口名动态，`wait_tun` 需改为按名字/类型发现 |
| `gfc-routing.sh:2021-2031,2039-2048` | nft output/nat 链 `oifname/iifname $TUN_IFACE return` | 同上；名字不对会把隧道流量再次劫持，形成环路 |
| `node_agent/nft_render.py:44-45` | 仅 `iifname "$tproxy_iface"` 做 TPROXY | 非集成 AWG 没有内核接口，规则永不命中；集成模式需动态接口名 |
| `node_agent/apply.py:49-56,98-114` | 无 `tproxy_iface` 就不生成 nft / 不下策略路由 | 非集成 AWG 可不需要 nft，但 `ensure_local_egress_policy` 也不会执行，需单独处理本地出站 |
| `node_agent/routes.py:74-95` | `fwmark 0x100 → table 100` + `local default dev lo` | 仅 TPROXY 回复路径需要；非集成 AWG 不需要，集成模式可复用 |
| `control-plane/api/app/node_config.py:217-225` | 只有 `connect_mode=openvpn` 才设置 `tproxyIface` | 需新增 `awg` 分支；集成模式还要把动态接口名回传 |
| `node_agent/singbox.py:247-336` | 固定 `tproxy-in` + `socks-*` + `source_ip_cidr` | 新增 `endpoints`；非集成模式要给 AWG 入站加 `sniff`，否则 DNS/域名规则不生效 |

**MTU/MSS**：AWG 默认 `mtu=1408`（`protocol/awg/endpoint.go`），比现有 sing-box TUN 的 1420 更低；项目里目前没有显式 MSS clamp（`grep maxseg/mss` 无结果）。走 AWG 必须补 MSS clamp 或确保客户端 TCP MSS 由路由 MTU 推导，否则会出现「能 ping、网页打不开」的典型 PMTU 黑洞。

### 10.5 若「同实例共存」不成立，替代架构

「同实例共存」在**非集成模式**下成立；不成立的是「既要内核可见的 AWG 接口，又要同一个实例里的路由规则直接处理 AWG 流量」。这时有三条路：

| 方案 | 组成 | 复杂度 | 性能 | 适用 |
|---|---|---|---|---|
| A. 单 awgm-box，非集成（`useIntegratedTun=false`） | 1 个进程：AWG endpoint + socks outbounds + route | **低**：无内核模块、无 nft（AWG 路径） | 用户态加密 + Go 栈，`BatchSize=1`，吞吐一般 | 节点只做代理出口，不需要内核可见 `awg0` |
| B. 单 awgm-box，集成 TUN + TPROXY | 1 个进程 + nft TPROXY + 策略路由 | **中**：接口名动态、TPROXY 环路、MTU/MSS | 用户态加密 + TPROXY 用户态拷贝，最差 | 必须在同一实例里同时要内核可达与代理链 |
| C. 内核 `amneziawg` + 薄 sing-box | 2 个组件：内核模块/`awg-quick` + 稳定版 sing-box（仅 tproxy 入站 + socks 出站） | **中高**：DKMS、双进程、配置同步 | **最好**：内核加密、GSO/GRO、固定 `awg0` | 节点要 L3 转发/可达，或高吞吐/高 PPS |

**建议**：

- 如果节点只需要「把隧道流量转成 SOCKS 出网」——选 **A**，这是用户目标最直接的实现，且不需要 TPROXY。
- 如果节点还要「被 ping、访问节点 LAN、给其他设备做路由」——选 **C**，不要选 B。B 把 alpha 分叉、动态接口名、TPROXY 环路三件事叠在一起，运维成本最高。
- C 的复杂度主要不在 sing-box，而在**内核模块生命周期**（DKMS、云主机内核升级、Secure Boot 签名）与**双组件配置一致性**；性能收益主要来自内核加密和批处理，但上游 SOCKS 的 RTT 往往才是瓶颈，实际提升需要真机对比。

### 10.6 可观测性对比：VLESS+REALITY vs AmneziaWG

| 维度 | VLESS+REALITY | AmneziaWG |
|---|---|---|
| 传输 | TCP/TLS，连接有明确生命周期 | UDP，无连接状态 |
| 逐连接可见性 | Clash API `/connections` 可见源/目的/出站/上下行 | **不可见**（endpoint 流量不进 `/connections`） |
| 按用户计量 | `auth_user` / inbound 用户，天然按线路 | 只有公钥与内层 IP；需控制面映射 |
| 握手/健康 | TLS 握手失败有明确错误；可 `curl`/`openssl` 探测 | 只有 `last_handshake_time_sec`；失败常表现为静默丢包 |
| 抓包 | 443/TCP 可直接 tcpdump，TLS 元数据可读 | UDP 加密载荷，只能看五元组/包长/时序 |
| 故障定位 | `ss`、`curl -v`、连接日志、错误码 | UAPI 统计 + debug 日志 + 两端 MTU 探测 |
| 新增盲区 | 无 | UDP 被 QoS、MTU 黑洞、ICMP 丢失、NAT 重绑定、握手静默失败 |

**AWG 能提供的指标（来自 `IpcGet` / `/awg/{tag}/peers`）：**

- `public_key`：peer 身份；
- `last_handshake_time_sec`：最近握手（0 = 从未）；
- `tx_bytes` / `rx_bytes`：累计收发；
- `persistent_keepalive_interval`：UAPI 原文里有，但 `/awg/{tag}/peers` 的解析器只提取前三组，**未暴露 keepalive**；要采集需直接读 `IpcGet` 或扩展解析器。
- 设备级：接口不存在（非集成），只能看进程与 UAPI；集成模式可加 `ip -s link`。

**最小可观测指标集（建议直接进节点 agent 采集）：**

| 指标 | 来源 | 用途 / 告警 |
|---|---|---|
| `peer_last_handshake_age` | `/awg/{tag}/peers` | > 180s 告警（隧道可能断） |
| `peer_tx_bytes` / `peer_rx_bytes` 增量 | 同上，按周期差分 | rx 长期为 0 而 tx 增长 → 单向不通 |
| `peer_count_expected/actual` | 控制面线路数 vs `/peers` 返回数 | 缺失 peer 告警 |
| `awg_process_up` / `restart_count` | systemd | 进程崩溃/重启 |
| `tunnel_iface_rx/tx`（仅集成/内核） | `ip -s link` / `/proc/net/dev` | 与 peer 字节对账，发现丢包 |
| `nft_tproxy_counter`（仅 TPROXY） | nft 规则 counter | 规则是否命中；为 0 说明接口名/规则错 |
| `socks_outbound_traffic` | Clash API 或节点自有统计 | 按线路出网量、与 peer 字节对账 |
| `dns_success_rate` / `dns_latency` | 现有 DoH 健康检查 | 区分「隧道通但 DNS 坏」 |
| `tcp_connect_success/latency` | 主动探测（每线路） | UDP 隧道下的端到端可用性 |
| `mtu_probe_1280/1360/1408` | `ping -M do -s` | PMTU 黑洞预警 |
| `cpu/mem` | 进程/系统 | 用户态加密的容量规划 |

### 10.7 可行性结论、最小配置骨架与真机验证清单

**结论：有条件可实现。**

满足以下条件时，用户描述的链路成立：

1. **节点用非集成模式**（`useIntegratedTun=false`）：AWG 入站直接进 sing-box 路由，`source_ip_cidr` 命中，socks 出站可用；此时不需要 TPROXY 接 AWG。
2. **若节点必须内核可达**（ping/转发/节点 LAN）：改用集成 TUN + TPROXY，或直接用内核 AWG + 薄 sing-box；前者要解决动态接口名，后者更稳。
3. **线路身份改为内层 `/32`**：每条线路唯一地址，客户端 NAT 到该地址；`auth_user` 规则删除或改为 `source_ip_cidr`。
4. **两端混淆参数完全一致**：`jc/jmin/jmax/s1-s4/h1-h4/i1-i5/header_protection_key/content_padding_addition/random_trailers` 任一不一致都会静默失败；`random_trailers` 还要求两端都是 AWG 3.1。
5. **UDP 未被限速/封锁**，且接受 alpha 分叉的维护风险；否则只作为可选 transport，不替代 REALITY/Hy2 主线。

**与 §9 的关系**：§9 回答的是「是否值得用 awgm-box 替代跨境主线」，结论是「不值得作为主线，值得做可选 L3 PoC」，并推荐节点走内核 `amneziawg` + `awg-quick`（方案 C）。本节回答的是「用户给定的 awgm-box 单实例形态在技术上是否成立」，结论是「方案 A/B 成立，但有条件」。两者不矛盾：**技术成立 ≠ 生产上划算**。节点后期跑在稳定云主机上时，长期维护性优先，方案 C（内核模块 + 稳定版 sing-box）比 alpha 分叉更适合作为生产底座；awgm-box 更适合终端侧或一次性 PoC。

**最小可行配置骨架（仅关键字段）：**

```jsonc
{
  "endpoints": [{
    "type": "awg",
    "tag": "awg-in",
    "useIntegratedTun": false,          // 节点：false 才能进路由；终端要内核可达则 true
    "private_key": "<server_private_key>",
    "address": ["10.66.0.1/24"],        // 服务端内层地址
    "listen_port": 51820,
    "mtu": 1408,
    "jc": 3, "jmin": 50, "jmax": 1000,  // 两端必须一致
    "s1": 30, "s2": 40, "s3": 0, "s4": 0,
    "h1": "1234567", "h2": "2345678", "h3": "3456789", "h4": "4567890",
    "peers": [{
      "public_key": "<client_public_key>",
      "allowed_ips": ["10.66.0.2/32"],  // 服务端：客户端内层 /32；不要写 0.0.0.0/0
      "persistent_keepalive_interval": "25"
    }],
    "bind_interface": "eth0"            // 对端公网地址走本地 WAN；也可用 routing_mark
  }],
  "inbounds": [
    // 仅集成 TUN / LAN 接客需要；非集成 AWG 路径不需要
    { "type": "tproxy", "tag": "tproxy-in", "listen": "0.0.0.0", "listen_port": 12345 }
  ],
  "outbounds": [
    { "type": "direct", "tag": "direct" },
    { "type": "socks", "tag": "socks-jp", "server": "203.0.113.10", "server_port": 1080,
      "version": "5", "username": "<user>", "password": "<pass>",
      "udp_over_tcp": { "enabled": true } }
  ],
  "route": {
    "rules": [
      { "inbound": ["awg-in"], "action": "sniff" },          // 非集成模式必须加，否则 DNS/域名规则不生效
      { "source_ip_cidr": ["10.66.0.2/32"], "action": "route", "outbound": "socks-jp" },
      { "protocol": "dns", "action": "hijack-dns" }
    ],
    "final": "direct",                       // 生产应按现有 defaultAction 设 reject，避免泄漏
    "auto_detect_interface": true,
    "default_domain_resolver": "local-dns"   // 需同时提供 dns.servers（local-dns + 按线路 DoH）
  },
  "experimental": {
    "clash_api": { "external_controller": "127.0.0.1:9090", "secret": "<secret>" }
  }
}
```

**真机验证清单（按优先级）：**

1. `awgm-box check` 通过；`run` 后 `listen_port` 可被客户端握手；两端 `last_handshake` 正常。
2. 两个 peer、两个唯一内层 `/32`：`/awg/awg-in/peers` 返回两条；`source_ip_cidr` 分别命中两个 socks，无串线。
3. 客户端 **NAT 与不 NAT 各测一次**：节点日志 `inbound connection from` 的源地址分别应为隧道 IP / LAN IP；确认 `allowed_ips` 源校验是否放行。
4. 两个客户端使用相同 LAN CIDR（如都 `192.168.1.0/24`）：确认服务端是否串线；这是设计约束的真机验证。
5. 非集成模式下 `ping` 节点内层地址、访问节点 LAN：记录哪些通、哪些不通（Go 栈 ICMP 行为**未核实**）。
6. 集成模式下接口名实际值：`ip -o link` 捕获；`gfc-routing.sh` 的 `GFC_TUN_INTERFACE` 能否命中；nft `iifname` 是否生效。
7. 集成模式 + TPROXY：确认无环路（隧道流量不会再次被劫持回 TPROXY），nft counter 增长。
8. MTU 1280/1360/1408 三档 + 大包 TCP + UDP DNS/QUIC；确认是否需要 MSS clamp。
9. 混淆参数逐项不一致（`h1`、`s1`、`random_trailers`）：确认失败表现是明确日志还是静默黑洞。
10. WAN 切换/重拨：`BindUpdate` 后重握手时间；`bind_interface` 是否仍走正确出口。
11. UDP 被限速/丢包（`tc netem`）：吞吐、重传、页面打开时间；与 REALITY/Hy2 对比。
12. 吞吐/CPU/内存：非集成 vs 集成 vs 内核 AWG，对比现有 VLESS/Hy2；重点看 `BatchSize=1` 的实际上限。
13. 统计对账：`/awg/{tag}/peers` 的 tx/rx 与节点实际出网字节、与 `/connections`（应为空）对比。
14. 长稳：24h 握手保持、peer 重连、进程重启后配置恢复。

### 10.8 本节来源与未核实项

**已核实（源码级）：**

- [hoaxisr/awgm-box](https://github.com/hoaxisr/awgm-box)（默认分支 `awg-1.15.0-alpha.13`）：`option/awg.go`、`protocol/awg/endpoint.go`、`transport/awg/device.go`、`transport/awg/tun_system.go`、`transport/awg/tun_network_stack.go`、`transport/awg/peer_router.go`、`protocol/redirect/tproxy.go`、`protocol/redirect/redirect.go`、`include/registry.go`、`experimental/clashapi/awg.go`、`experimental/clashapi/server.go`；
- [amnezia-vpn/amnezia-box](https://github.com/amnezia-vpn/amnezia-box)（master，用于对照非集成实现差异）；
- [sing-box TProxy 文档](https://sing-box.sagernet.org/configuration/inbound/tproxy/)（TCP/UDP、Linux only）。

**未核实 / 需真机确认：**

- awgm-box 非集成 Go 栈对**发往自身内层地址的 ICMP echo** 是否响应；`ping` 是否可用。
- `listen_port` 服务端模式在 awgm-box 中是否有官方测试/生产案例（源码支持，文档缺失）。
- `source_ip_cidr` 对 endpoint 入站在所有协议（TCP/UDP/ICMP）下是否一致命中。
- `random_trailers` 与旧版 peer 的失败表现是否如注释所述「静默丢弃」。
- `experimental.clashapi` 的 `/awg/{tag}/peers` 是否包含在目标 OpenWrt/Ubuntu 构建的 `with_clash_api` 标签中。
- 内核 `amneziawg` 在目标云主机内核（`linux-azure`/`linux-aws`/`linux-gcp`）上的 DKMS 可用性与升级后重建成功率。
- `bind_interface`/`routing_mark` 在 AWG endpoint 的 UDP bind 上是否完全等效于「对端公网地址走本地 WAN」。

---

## 附录 A：本报告引用的关键文件

| 主题 | 文件:位置 |
|---|---|
| 终端 sing-box 渲染 | `gfc-client/internal/render/singbox/singbox.go:107,146,358,403,475,519,749,769,855` |
| 终端编排 | `gfc-client/internal/orchestrator/orchestrator.go:94,146,153,330` |
| 终端 nft/mark/TPROXY | `gfc-client/deploy/immortalwrt/gfc-routing.sh:50-62,2236` |
| 终端 sing-box 服务 | `gfc-client/deploy/immortalwrt/package/files/etc/init.d/gfc-sing-box:41-58` |
| 节点 sing-box 渲染 | `gfc-platform/node-agent/node_agent/singbox.py:126,148,158,224,230,359,403` |
| 节点 nft | `gfc-platform/node-agent/node_agent/nft_render.py:4,20,35` |
| 节点应用顺序 | `gfc-platform/node-agent/node_agent/apply.py:59,66,119,133` |
| 节点策略路由 | `gfc-platform/node-agent/node_agent/routes.py:31,45,74,106,117` |
| 节点 OpenVPN | `gfc-platform/node-agent/node_agent/vpn.py:55` |
| 节点 payload | `gfc-platform/control-plane/api/app/node_config.py:99,144,182,218,244,258` |
| 节点安装 | `gfc-platform/deploy/node/install-ubuntu.sh:58,157,177` |
| 镜像构建 | `gfc-client/deploy/immortalwrt/scripts/rebuild-gfc-image.sh:172-178,513-527` |
| 出厂首启/口令 | `gfc-client/deploy/immortalwrt/image/files/etc/uci-defaults/99-gfc-firstboot:20,92,103` |
| SSH 端口 | `gfc-client/deploy/immortalwrt/configure-dropbear-ssh.sh:20-30` |
| 控制面路由 | `gfc-platform/control-plane/api/app/admin.py`（56 条）、`main.py:159,199,223,283`、`clients.py:507` |
| RBAC | `gfc-platform/control-plane/api/app/permissions.py:21-66` |
| 配置版本 | `models.py:39`、`main.py:251,276` |
| 前端路由/页面 | `gfc-platform/web-ui/src/App.tsx:43-67`、`src/pages/*` |
| 前端请求层 | `gfc-platform/web-ui/src/api/client.ts:34-66` |

## 附录 B：分析局限

- 未编译、未运行、未做网络实测；吞吐/延迟数字均未测量，报告中不给出性能百分比承诺（括号内百分比均为需实测的假设）。
- 未阅读 `gfc-routing.sh` 全部 2000+ 行，只核对了常量、TPROXY/mark、start/stop 与 fwmark 规则；透明模式细节以其权威文档为准。
- 行号基于当前工作区快照，代码变动后会偏移。
