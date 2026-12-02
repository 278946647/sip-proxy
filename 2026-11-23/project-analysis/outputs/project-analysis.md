# sip-proxy（GFC）项目现状分析报告

- 分析对象：`c:\Users\哈哈\sip-proxy`
- 分析方式：**只读静态分析**（源码、配置、部署脚本、文档、Git 历史）；未运行、未修改任何代码
- 分析时间：2026-11-23
- 代码基线：`main` @ `03e7237`（2026-09-17），最近产品 tag `v2.1.0`，累计 333 次提交
- 规模：约 579 个文件；Go 约 18.6k 行、Python 约 13k 行、Shell 脚本 90 个、TS/TSX/Vue 约 113 个文件

> 说明：本报告只陈述从代码与文档中能直接证实的事实。凡属推测会明确标注「推测」。数据面协议类文档（NFT / Unbound / sing-box / 透明模式）在仓库中被声明为「唯一真相」，本报告只引用、不评判其正确性。

---

## 1. 项目定位与用途

### 1.1 实际在做什么

`README.md` 自称 **GFC — Global Forwarding Control**：企业级跨境网络边缘网关与管控平台 monorepo。从代码看，这是三条真实存在的产品线：

| 组件 | 目录 | 实际职责 | 部署形态 |
|---|---|---|---|
| 控制平台 | `gfc-platform/control-plane/api` + `web-ui` | 线路/节点/SOCKS/客户设备编排、配置下发、心跳监控、远程 SSH/WebSSH、OTA 制品管理、告警、RBAC | Docker（API 8181 + nginx Web 5173），SQLite |
| 转发节点 | `gfc-platform/node-agent` | 在 Ubuntu 裸机上用 nftables TPROXY 接客户流量，按源 CIDR 选择上游 SOCKS 出口；同时提供 VLESS+Reality 入站 | systemd / 手工 |
| 客户端网关 | `gfc-client` | 部署在 ImmortalWrt / Ubuntu 软路由上，做 DNS 分流（Unbound）、内核分流（nftables）、国际流量隧道（sing-box TUN + VLESS Reality） | Go 二进制 + LuCI + shell |

核心业务闭环：**控制平台生成「线路码」→ 现场盒子刷码激活 → 盒子拉取配置并在本地渲染 → 国际流量经转发节点 / SOCKS 出境**。控制面与数据面刻意解耦：平台宕机不影响已激活网关继续转发（`README.md:36`）。

### 1.2 「sip-proxy」这个名字与实际内容不符

仓库名是 `sip-proxy`，但代码中**没有任何 SIP 协议实现**（无 SIP 注册/代理/信令代码）。实际是 **TCP/UDP 透明代理 + 分流网关**，SIP 仅可能作为「被转发的业务流量」之一。讨论需求时建议统一用「GFC / 跨境网关」称呼，避免误解。

### 1.3 产品阶段

- 网关模式：`v1.0.0` 起为基线；
- 旁路模式（bypass）：`v2.0.0` 起可运行（`docs/releases/CHANGELOG.md:98`）；
- 透传模式（transparent）：**当前主线**，规格已冻结、实现进行中（`docs/TRANSPARENT_MODE.md`、`docs/SESSION_HANDOFF_2026-09-17_TRANSPARENT_HITCH_SPARE.md`）；
- OEM 固件构建：有专门脚本与交接文档（`gfc-client/deploy/immortalwrt/`）。

---

## 2. 技术栈、依赖、运行与配置

### 2.1 技术栈总览

| 层 | 技术 | 证据 |
|---|---|---|
| 控制面 API | Python 3.12 + FastAPI 0.115 + SQLAlchemy 2.0(async) + aiosqlite + Pydantic v2 | `gfc-platform/control-plane/api/requirements.txt`、`Dockerfile` |
| 控制面 Web | React 18 + TypeScript + Vite 5 + Ant Design 5 + xterm | `gfc-platform/web-ui/package.json` |
| 控制面辅助 | cryptography、paramiko、httpx、websockets、prometheus-client | `requirements.txt` |
| 节点 Agent | Python 3（仅 `requests`），直接调 `nft` / `ip` / `sing-box` / `openvpn` | `gfc-platform/node-agent/requirements.txt`、`node_agent/apply.py` |
| 客户端 | Go 1.22（gin、modernc sqlite、x/net、x/sys），CGO 关闭静态编译 | `gfc-client/go.mod`、`deploy/build.sh` |
| 客户端 UI | LuCI（Lua/JS）+ 设备本地 REST（gin） | `gfc-client/deploy/immortalwrt/luci-app-gfc` |
| 数据面 | nftables、unbound、sing-box（TUN/VLESS-Reality/Hysteria2） | `docs/NFT_ARCHITECTURE.md`、`docs/UNBOUND_ARCHITECTURE.md`、`docs/SINGBOX_ARCHITECTURE.md` |
| 反向访问 | OpenSSH 反向隧道 + sshd + WebSSH(xterm) | `control-plane/api/app/reverse_ssh.py`、`webssh.py`、`gfc-client/internal/reversessh` |
| CI | GitHub Actions：仅 `gfc-client` 构建 + `go vet` | `.github/workflows/gfc-client.yml` |

### 2.2 构建与启动

**控制平台（Docker）**

```bash
cd gfc-platform
cp .env.example .env
./deploy/control/gfc-compose.sh up -d      # 不要直接 docker-compose up（README.md:225）
```

- `docker-compose.yml`：API 用 `network_mode: host`，监听 **8181**；Web 容器 nginx 监听 80，宿主映射 **5173**；nginx 把 `/api/` 反代到 `host.docker.internal:8181`（`web-ui/nginx.conf:21-36`）。
- 数据持久化：`gfc-data` volume → `/data`（SQLite `gfc.db`、PKI、OTA 制品、reverse-ssh authorized_keys）。
- **文档不一致**：根 `README.md:105` 写 API 是 `http://<IP>:8080/healthz`，实际是 8181（`settings.py:36`、`Dockerfile:13`、`start-all.sh:23`）。这是明显的文档漂移。

**控制平台（本地开发）**

```bash
cd gfc-platform/scripts && bash start-all.sh      # API + Web + Node Agent 三进程
```

**转发节点**

```bash
cd gfc-platform && sudo bash deploy/node/install.sh
sudo bash deploy/node/verify-node.sh
```

**客户端**

```bash
cd gfc-client && bash deploy/build.sh                      # bin/gfc-api|gfc-agent|gfc-bootstrap
GOARCH=arm64 bash deploy/immortalwrt/pack-runtime.sh       # 打 runtime 包
# 设备侧：解包后 ./install.sh；管理入口 LuCI /cgi-bin/luci/admin/gfc，激活页 :80/gfc/activate.html
```

### 2.3 关键配置项（控制面）

`control-plane/api/app/settings.py` 用 `GFC_` 前缀环境变量：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `GFC_DATABASE_URL` | `sqlite+aiosqlite:///./gfc.db` | 单文件 SQLite |
| `GFC_BOOTSTRAP_TOKENS` | `demo-bootstrap` | 节点激活用；首次启动会替换为随机值并落库 |
| `GFC_ADMIN_DEFAULT_PASSWORD` | `admin123` | 首次启动会**原样**作为初始密码，并在登录页提示 |
| `GFC_AUTH_SECRET` | `dev-auth-secret-change-me` | 登录 token HMAC 密钥；首次启动生成随机值落库 |
| `GFC_TOKEN_SALT` | `dev-salt-change-me`（`security.py:34`） | 节点/客户端 token 哈希盐；**docker-compose 未注入** |
| `GFC_PUBLIC_URL` / `PUBLIC_PORT` | `http://127.0.0.1:8181` | 写进线路码，客户端据此回连 |
| `GFC_REVERSE_SSH_CLIENT_SHELL_PASSWORD` | 空 | WebSSH 登录设备用的 root 密码（配合 sshpass） |

### 2.4 客户端关键运行时约定

- 状态目录在 OpenWrt 上落到 `/etc/gfc-client/lib`（因为 `/var` 是 tmpfs），见 `gfc-client/internal/config/config.go:18-19,150-162`；
- `gfc-agent` 默认 3s 轮询、2s 快轮询；`gfc-api` 默认 8080（Web/API 模式）、80（刷码模式）；
- 版本常量 `config.Version = "2.1.0"`（`config.go:13`），与 CHANGELOG 最后一个产品版本一致。

---

## 3. 目录结构、模块职责与调用链

### 3.1 目录主干

```
sip-proxy/
├── docs/                        # 数据面权威架构 + 交接文档 + 发版记录
│   ├── NFT_ARCHITECTURE.md      # nft 表/链/hook/mark 唯一真相
│   ├── UNBOUND_ARCHITECTURE.md
│   ├── SINGBOX_ARCHITECTURE.md
│   ├── TRANSPARENT_MODE.md      # 透明模式产品契约（当前主线）
│   ├── BYPASS_MODE.md           # 旁路模式契约
│   ├── USER_POLICY_ROUTING.md
│   └── SESSION_HANDOFF_*.md     # 按时间线的人工交接
├── gfc-platform/
│   ├── control-plane/api/app/   # 41 个 Python 模块（控制面 API）
│   ├── web-ui/src/              # React 管理台（pages/components/api/utils）
│   ├── node-agent/node_agent/   # 16 个 Python 模块（转发节点）
│   ├── deploy/{control,node,dataplane,vm,k8s,scripts,systemd,journald,logrotate}
│   └── scripts/start-all.sh
├── gfc-client/
│   ├── cmd/{gfc-api,gfc-agent,gfc-bootstrap}/
│   ├── internal/                # 34 个 Go 包（渲染/编排/网络/透明/升级/反连…）
│   ├── deploy/                  # 约 40 个 shell + Python 脚本 + ImmortalWrt 适配
│   ├── share/                   # unbound 模板、nft 规则数据、geo 规则
│   └── web/                     # 已废弃的 Vue3 独立后台（75 个文件，仍留在仓库）
└── .github/workflows/gfc-client.yml
```

### 3.2 控制面模块职责（`control-plane/api/app`）

| 模块 | 职责 |
|---|---|
| `main.py` | 应用装配、DB 初始化、节点侧端点（activate / heartbeat / pull_config / live-resolve / metrics） |
| `admin.py`（71.8KB，最大） | 管理台全部业务路由：节点、线路、SOCKS、客户设备、用户、告警、设置、VPN、流量计费 |
| `clients.py` | 客户端设备激活/心跳/配置拉取/OTA 制品下载 |
| `client_config.py` / `node_config.py` | 客户端配置包与节点配置包构造（含 Reality/Hysteria2 密钥注入） |
| `live_catalog.py` / `live_catalog_admin.py` | 「实时目录」：节点侧域名解析结果回收与合并 |
| `reverse_ssh.py` / `webssh.py` / `remote_proxy.py` / `webssh_keys.py` | 反向 SSH、端口池、WebSSH、设备 LuCI 反代 |
| `security.py` / `auth_deps.py` / `permissions.py` / `platform_secrets.py` | 口令哈希、HMAC token、RBAC、首启密钥生成 |
| `monitor.py` / `node_health.py` / `alerts.py` / `node_traffic.py` / `active_alerts.py` | 后台监控循环、心跳指标、邮件告警、流量计费 |
| `migrate.py` / `models.py` / `db.py` | 手写 SQLite 迁移 + ORM 模型 |
| `artifacts.py` / `line_code.py` / `reality_util.py` / `hy2_util.py` / `socks_*` | OTA 制品、线路码 Base32 编解码、协议参数生成、SOCKS 探测 |

### 3.3 客户端（`gfc-client/internal`）职责

- `orchestrator`：**核心编排器**。`ApplyPayload` → 渲染 unbound → 校验 → 渲染 sing-box → 校验 → 写 bundle → 写 routing mode → 执行 `gfc-routing.sh` → 重启服务（`orchestrator.go:146-228`）。
  注意存在 **payload 级**的 `dataplaneMode=direct` 分支（`payload/mode.go:5`，无节点地址时的直连降级），它与用户可见的 `proxy_mode`（gateway/bypass/transparent）不是同一维度，讨论时需区分。
- `dataplane`：只是 `orchestrator` 的薄封装（`dataplane/engine.go`）。
- `render/{singbox,unbound}`：配置渲染；`AlignBindWithProxyMode` 负责在网关/旁路/透明间切换绑定接口。
- `transparent`：透明模式的被动学习（ARP/IPv4 嗅探）、hitch 身份、Supervisor（`supervisor.go`，AF_PACKET 抓包 + 200ms 防抖）。
- `proxymode`：三模式切换状态机，含「切换后超时未确认自动回滚」（`switch.go`）。
- `network`：WAN/bridge/VLAN 配置 apply 与回滚（`NETWORK_APPLY.md` 规定）。
- `reversessh` / `upgrade` / `traffic` / `stats` / `metrics` / `policyrouting` / `dnslists` / `rules` / `store` / `activation` / `linecode` / `controlplane`。
- `deploy/immortalwrt/gfc-routing.sh`（**77KB**）：真正落 nft 规则的巨型脚本。

### 3.4 核心调用链

**A. 节点（转发节点）配置下发链**

```
node-agent run_loop (runner.py:127)
  → client.check_reachable / heartbeat (control-plane main.py:199)
  → client.pull_config (main.py:223)  → build_node_payload + live_catalog → ConfigBundle 缓存表
  → need_apply 判定（版本 / 路由 / sing-box 校验 / bootstrap token 漂移）
  → apply_payload (apply.py:59)
       → render_singbox_config → sing-box check
       → render_forward_nft → nft apply
       → apply_static_routes / OpenVPN
  → ack_config (main.py:283)，失败发邮件 + 告警
```

**B. 客户端（盒子）配置下发链**

```
gfc-agent Runner.Run (agent/runner.go:48)
  → activation.ReadActivation / SaveClientState
  → 无 token：controlplane.Activate（线路码）→ 落 client_state.json（0600）
  → Heartbeat（上报 metrics、reverse ssh 状态、device command 结果）
  → PullConfig (clients.py:507) → 本地 merge proxyMode（设备 Web 优先）
  → needApply ? engine.ApplyPayload → AckConfig("applied"/"failed")
       → orchestrator.applyPayload → unbound/sing-box 渲染 + 校验
       → gfc-routing.sh start（nft/路由/hitch）
       → 重启 gfc-unbound / gfc-sing-box / gfc-routing
```

**C. 登录 / RBAC 链**

```
POST /auth/login (auth_routes.py) → verify_password(PBKDF2 120k)
  → create_access_token（HMAC-SHA256, 7 天）
  → 前端带 Bearer → get_current_user (auth_deps.py) → require_action(...) (permissions.py)
```

**D. 透明模式数据面（当前主线）链**

```
gfc-api NewServer → proxymode.Controller.Resume()
  → transparent.Supervisor.Notify("transparent") → beginCapture(isp,cpe)
  → AF_PACKET 被动学习（ARP/IPv4）→ 维护 host_mac / hitct 身份
  → gfc-routing.sh 生成 netdev gfc_trans + inet gfc 规则，把「国际 TCP / 53」punt 进三层栈
  → 0x2023 → table 2022 → gfctun → sing-box → VLESS Reality
```

---

## 4. 当前完成度

### 4.1 已实现且可从代码确认的功能

**控制平台**
- 节点激活（bootstrap token）、心跳、配置拉取与版本缓存、配置失败告警；
- 线路/节点/SOCKS/客户设备完整 CRUD，RBAC（admin/operator/auditor）；
- 客户端线路码生成（v2，Base32 JSON），平台码刷新；
- 实时目录（live catalog）下发与节点解析结果回收校验；
- 反向 SSH 端口池 + authorized_keys 同步 + WebSSH（xterm）+ 设备 LuCI 反代；
- OTA 运行时制品上传/下载/下发；
- Prometheus `/metrics`、`/healthz`、节点/客户离线监控、邮件告警、SMTP 设置、用户管理；
- 首启自动生成 bootstrap token / auth secret，并落库（`platform_secrets.py:106-162`）。

**转发节点**
- nft TPROXY 规则渲染与应用、sing-box 渲染（含 VLESS Reality 入站 + 按 user 分流到 SOCKS/direct）；
- 静态路由、OpenVPN 连接、sysctl/BBR 调优、SOCKS DNS 健康检查、live-resolve 上报；
- 安装/修复/验收脚本齐全（`deploy/node/` 21 个文件）。

**客户端网关**
- 三进程（api/agent/bootstrap）、激活、心跳、配置拉取、回滚快照（5 代）；
- unbound / sing-box / nft / 路由策略本地渲染与校验；
- 网关、旁路、透明三种 `proxy_mode`，设备 Web 切换 + 超时自动回滚；
- 策略路由（含 `*.example.com` 泛域名与 DNS 嗅探学习）、DNS 列表管理、流量整形（tc-htb）；
- 运行时 OTA 升级（先落盘、sha256 校验、后台 install.sh）；
- LuCI 应用、OEM 固件构建/打包脚本、验收脚本。

### 4.2 半成品 / 正在推进

以 `docs/SESSION_HANDOFF_2026-09-17_TRANSPARENT_HITCH_SPARE.md:32-43` 的「规范 vs 实现」对照表与最近 15 次提交为准：

| 项 | 状态（文档/提交证据） |
|---|---|
| 透明模式方案 A（下联关机/待机继续搭车） | 已按 2026-09-17 规范调整；`supervisor.go:17` 防抖已是 200ms（交接里曾记为客户 gap，代码已对齐） |
| 透明模式方案 B（cpe 口 down 时 DHCP 取租约） | 交接明确标记 **未做**；`docs/TRANSPARENT_MODE.md:159-185` 为契约，代码未见 DHCP 客户端实现 |
| 方案 B ↔ A 切回（make-before-break ≤200ms） | 交接标记 **未做** |
| 旧 CE `/32` 残留清理 | 交接标记为「已知债」：`apply_trans_addrs` 只 replace 不删除 |
| `learn.go` 对「上联 who-has CE ×5」的处理 | 交接标记为 **与规范不符的 bug**；本次未逐行验证是否已修 |
| 控制面拒绝写 `proxy_mode` | 文档要求「控制面只读、API 拒绝写入为后续」；`docs/BYPASS_MODE.md` 与 CHANGELOG 均写明这是后续任务 |
| OEM 正式数据面发版 | 仍未按 Dataplane-Arch 正式发版；试编不升号（`docs/VERSION_AND_RELEASE.md §1.5`） |
| `docs/draft/` 下的 SINGBOX/UNBOUND 架构稿 | Git 中为 **untracked** 文件，处于草稿/待合入状态 |

### 4.3 「TODO/FIXME」的真实分布

全仓库 `TODO|FIXME|XXX|HACK|未实现` 仅 **9 处、5 个文件**，且集中在文档与 2 个构建脚本：
`.cursor/rules/transparent-mode.mdc`、`docs/TRANSPARENT_MODE.md`、`gfc-client/docs/ARCHITECTURE.md`、`rebuild-gfc-image.sh`、`gfc-base-files-lib.sh`。

**结论：本项目不用代码注释跟踪待办，而是用 `docs/SESSION_HANDOFF_*.md` + `.cursor/rules/*.mdc` 做人工交接与变更审批。** 后续需求讨论应以这些交接文档为准，而不是搜 TODO。

---

## 5. 技术问题与风险

> 分级：**高** = 可导致设备被接管/凭证泄露/大面积故障；**中** = 影响稳定性或运维效率；**低** = 可维护性/一致性问题。

### 5.1 安全（高）

1. **设备管理 API 实际无鉴权（高）**
   `gfc-client/internal/api/server.go:299-323` 的 `authMiddleware` 是空实现：`X-GFC-Token` 比较后**什么都不做**（注释写着 "allow LAN without token for now"），`GFC_ADMIN_TOKEN` 在代码里只出现在这一处。而 `gfc-api` 以 `0.0.0.0:8080` 监听（`cmd/gfc-api/main.go:55`）。
   后果：同一网段内任意主机可直接调用 `/api/v1/network/wan`、`/network/dhcp`、`/settings/proxy-mode`、`/upgrade/apply-*`、`/dataplane/apply` 等接口改写网关配置或触发升级。LuCI 自身有登录，但绕过 LuCI 直连 API 不受限。

2. **控制面初始口令与公开提示（高）**
   首启时 `generated_admin_password = "admin123"`（`platform_secrets.py:48-51,120-122`），同时 `auth_routes.py:30-39` 有**无需登录**的 `GET /auth/setup-hint` 端点，会把未修改的初始密码直接返回给任何访问者，直到管理员改密。首次部署窗口内存在被接管风险。

3. **服务端 token 盐是公开默认值且未注入（中高）**
   `security.py:34` 的盐默认 `dev-salt-change-me`，`docker-compose.yml` 未设置 `GFC_TOKEN_SALT`。节点/客户端 token 是 32 字节随机数（熵够），但盐固定意味着一旦 DB 泄露，哈希失去「跨环境不可复用」的防护；也说明部署清单里漏了这项密钥管理。

4. **控制面与节点/客户端之间默认明文 HTTP（中高）**
   线路码里的 `GFC_PUBLIC_URL` 默认 `http://127.0.0.1:8181`（`settings.py:33`），compose 没有 TLS 终止；客户端 `controlplane` 包也没有证书固定逻辑。Bearer token、配置包（含每客户端 UUID/Reality 参数）在公网上以明文传输，除非部署者自行加反代 TLS。文档中未见强制要求。

5. **CORS 配置为 `*` + `allow_credentials=True`（中）**
   `main.py:109-115`。这既是无效组合（浏览器会拒绝带凭证的 `*`），也放宽了攻击面；若后续改成具体 origin，容易误配成反射。

6. **SOCKS 账号密码明文存储并回显（中）**
   `admin.py:287,291,803,998,1261` 直接把 `sp.password` 放进 API 响应（`socks_password`、`format_socks_address`）。DB 是明文 SQLite。拥有 operator「read_sensitive」权限即可看到全部上游凭证。

7. **WebSSH 依赖设备 root 密码（中）**
   `GFC_REVERSE_SSH_CLIENT_SHELL_PASSWORD` + Dockerfile 安装 `sshpass`。密码存在容器环境变量中，可被 `docker inspect` 读取；相较公钥方案，凭证面更大（客户端侧已有 `EnsureWebSSHAuthorizedKey`，说明公钥通道存在，但密码通道仍保留）。

8. **OTA 完整性校验可被跳过（中高）**
   `upgrade.go:263`：`if expectSHA != ""` 才校验；为空则**不校验直接解包执行**。解包后执行 `install.sh`（`upgrade.go:125`）以 root 运行，只有 sha256、无签名。若控制面被入侵或制品记录被改，可在设备上执行任意代码。

9. **登录无失败限速/锁定（中）**
   `auth_routes.py` 登录仅有密码校验；token TTL 7 天（`security.py:90`）。暴露在公网时存在口令爆破面（PBKDF2 120k 迭代可减缓，但无限尝试仍可打）。

10. **刷码端口 80 无鉴权（设计如此，需知悉）**
    `flash` 模式下 `/api/v1/activation*` 与 `/api/line-code` 放行（`server.go:301-311`）。同网段可重刷线路码或软复位。

### 5.2 可靠性与资源（中）

- **单点 SQLite**：控制面所有状态在一个 `gfc.db`，`network_mode: host` 单实例，无高可用；迁移是手写 `migrate.py`，无版本化迁移框架。备份/恢复完全依赖人工（文档有 OPS 手册）。
- **Go 侧大量忽略错误**：`runner.go` 里 `_ = r.saveState(...)`、`_ = r.store.SaveDevice(...)`、`_ = client.AckConfig(...)`；`orchestrator.go` 里 `_ = o.dnsLists.EnsureDefaults()`、`o.rules.EnsureLocal(true)` 不检查返回值。状态落盘失败可能导致「配置已应用但版本未记录 → 反复重放」。
- **切换模式是异步的、错误只进日志**：`server.go:99-110` 的 `applyProxyModeDataplane` 立即返回 200，实际 apply 在 goroutine 里；失败只 `log.Printf`，LuCI 看不到原因。
- **节点 Agent 异常处理粗**：`node-agent/node_agent/runner.py:222` 用 `except Exception` 包住整个循环体，出错只打印然后固定 `sleep(poll_seconds)`，无指数退避、无本地错误计数。
- **数据面 shell 脚本承担主要风险**：`gfc-routing.sh`（77KB）一次执行大量 `nft`/`ip` 命令，缺少事务性；中途失败可能留下半套规则（有 `repair-dataplane.sh`、`unstick-services.sh` 作为补偿脚本，说明这是已知运维现实）。
- **Supervisor 生命周期**：`transparent/supervisor.go` 启停 AF_PACKET 抓包与 refresh 子进程，`Notify` 里手工管理 cancel/timer；`killRefreshLocked` 若失败会残留子进程（推测，未运行时验证）。
- **无运行时集成测试**：CI 只做 `go build` + `go vet`，**不跑** `go test`，也完全没有 Python CI。23 个 Go 测试、15 个 Python 测试文件均未在流水线中执行。

### 5.3 可维护性（中/低）

1. **数据面逻辑多语言重复**：同一套 nft 语义同时存在于 `docs/NFT_ARCHITECTURE.md`、`gfc-client/deploy/immortalwrt/gfc-routing.sh`、`gfc-client/deploy/gen-nft-policy.py`、Go 的 `render/singbox` 与 `orchestrator`，以及节点侧 `node_agent/nft_render.py`。仓库用 `.cursor/rules/*-no-change-without-approval.mdc` 强制「改前审批」，这是**用流程弥补架构耦合**，新人上手成本高。
2. **超大单文件**：`gfc-routing.sh` 77KB、`rebuild-gfc-image.sh` 71KB、`admin.py` 71.8KB、`api/server.go` 40KB、`NodesPage.tsx` 31KB。阅读、评审、测试都困难。
3. **遗留物未清理**：`gfc-client/web/`（75 个文件的废弃 Vue 后台，README 明确说不再构建）、`config.go:38-40` 的 MosDNS 兼容别名、`server.go:212` 的 `easymosdns` 兼容路由、`docs/draft/` 与 `docs/` 重复的架构稿（且为 untracked）。
4. **文档与实现漂移**：根 README 的 API 端口 8080 vs 实际 8181；`gfc-client/README.md:10` 写 `gfc-api :8080`，而 `config.DefaultAPIPort=8787`（8787 仅部分脚本使用）；README 的「当前交付」与 CHANGELOG 的 v2.1.0 也未互相引用。
5. **组件版本号不一致**：`config.Version=2.1.0`、`web-ui/package.json` 0.2.0、API `api_version=0.1.0`、node-agent `0.3.1`。虽有 CHANGELOG「组件钉扎」解释，但排查线上问题时容易误判。
6. **Git 工作区不干净**：`git status` 显示 `docs/draft/` 下 4 个未跟踪文件；`git log` 显示 333 次提交的日期被压平成同一天（疑似 rebase/squash 结果），历史可追溯性下降。

### 5.4 架构层面的固有风险（非 bug，但需知晓）

- **数据面契约高度耦合内核与厂商**：nft 表/链/hook/mark、`bridge-nf-call-iptables=0`、`rp_filter=2`、veth/dummy 命名等都是硬契约，任何内核/固件升级都可能破坏转发（CHANGELOG 与交接文档反复出现「冻结」「不得擅自改名」）。
- **透明模式是全局最复杂路径**：涉及 ARP 让权、MAC 伪装、hitch 五元组、DHCP 租约、DNS VIP，且要求 ≤200ms 切换。它没有单元测试覆盖真实数据面，只能靠实验室验收脚本（`verify-dataplane-dns.sh`）。
- **过度依赖公网可达性安装**：安装脚本需要访问 GitHub / Docker Hub / go.dev（README.md:168），纯内网需要离线包，而离线包构建依赖另一台联网机器。

---

## 6. 后续可推进方向（候选，不含决策）

以下均只列「有事实支撑」的候选，供后续需求讨论取舍：

**A. 安全整改（与现有代码直接对应）**
1. 让 `GFC_ADMIN_TOKEN` 真正生效，或改为 LuCI 会话校验；把 `gfc-api` 默认监听收敛到 `127.0.0.1` / LAN，并明确 WAN 侧不可达。
2. 取消 `/auth/setup-hint` 返回初始密码；首启强制改密前禁止其他写操作（现有 `RequirePasswordChange` 前端组件已存在，可评估后端是否同样强制）。
3. 部署清单补齐 `GFC_TOKEN_SALT`；文档写明必须轮换。
4. 控制面加 TLS（nginx 443 + 证书），线路码默认 `https://`；客户端校验证书。
5. SOCKS 凭证加密存储（或用外部 secret），API 只返回值不回显密码；WebSSH 优先公钥，密码通道默认关闭。
6. OTA 强制 sha256 + 增加签名校验（如 minisign/cosign）。
7. 登录失败限速 / 账户锁定 / 审计日志补全。

**B. 透明模式收口（沿用现有交接文件）**
8. 按 `SESSION_HANDOFF_2026-09-17` §3 点名文件实现方案 B（cpe down → DHCP）与 make-before-break 切回；清理旧 CE `/32`；校准 `learn.go` 的 who-has 行为。
9. 把透明模式纳入实验室验收脚本与回归清单（现有 `verify-dataplane-dns.sh` 可扩展）。

**C. 工程质量**
10. CI 增加 `go test ./...`、`pytest`、`shellcheck`；为 `gfc-routing.sh` 增加 dry-run/幂等校验。
11. 拆分巨型文件（`gfc-routing.sh`、`admin.py`、`server.go`），至少把「渲染」与「执行」分层，便于单测。
12. 把 `docs/draft/` 合入或删除；清理 `gfc-client/web/` 与 MosDNS 兼容分支；统一 README 端口与版本号。

**D. 运维与可观测**
13. SQLite 备份/恢复自动化（定时 dump + 制品归档），或迁移到 Postgres 以支持多实例。
14. 控制面模式切换改为可查询的异步任务（返回 task id + 状态 + 错误原因），而不是「200 + 日志」。
15. 节点/客户端离线、配置 apply 失败、DNS 健康等已有告警通道，可评估是否补上指标看板与趋势。

**E. 产品能力（需业务确认优先级）**
16. 控制面写 `proxy_mode` 的只读约束落到 API（当前仅文档约定）。
17. OEM 固件的正式数据面发版流程（当前「试编不升号」）。

---

## 7. 一页速览（给需求讨论用）

| 维度 | 结论 |
|---|---|
| 是什么 | 跨境网络边缘网关 + 管控平台（控制面 / 转发节点 / 客户端网关三件套），非 SIP 协议项目 |
| 成熟度 | 控制面与网关模式可用；旁路模式已发版；透明模式规格冻结、实现进行中 |
| 技术栈 | FastAPI + React + SQLite；Go + LuCI + unbound + sing-box TUN；Python 节点 Agent + nft TPROXY |
| 最大亮点 | 控制面/数据面解耦；本地渲染 + 回滚；三模式共用策略模型；完善的中文架构契约文档 |
| 最大短板 | 设备管理 API 无鉴权；默认口令/密钥治理弱；明文传输；数据面 shell 巨型脚本难测；CI 不跑测试 |
| 讨论时最该先定的事 | ① 设备 API 鉴权与网络暴露面；② 控制面 TLS 与令牌/SOCKS 凭证治理；③ 透明模式一期收口范围；④ 是否要把 SQLite 与 shell 数据面纳入重构 |

---

## 附录 A：关键文件索引

| 主题 | 文件 |
|---|---|
| 总览 | `README.md`、`HANDOFF.md`（2026-08-25） |
| 当前主线交接 | `docs/SESSION_HANDOFF_2026-09-17_TRANSPARENT_HITCH_SPARE.md` |
| 透明模式契约 | `docs/TRANSPARENT_MODE.md` |
| 旁路模式契约 | `docs/BYPASS_MODE.md` |
| 数据面权威 | `docs/NFT_ARCHITECTURE.md`、`docs/UNBOUND_ARCHITECTURE.md`、`docs/SINGBOX_ARCHITECTURE.md` |
| 发版 | `docs/VERSION_AND_RELEASE.md`、`docs/releases/CHANGELOG.md` |
| 控制面入口 | `gfc-platform/control-plane/api/app/main.py` |
| 控制面管理路由 | `gfc-platform/control-plane/api/app/admin.py` |
| 客户端入口 | `gfc-client/cmd/{gfc-api,gfc-agent,gfc-bootstrap}/main.go` |
| 客户端编排 | `gfc-client/internal/orchestrator/orchestrator.go` |
| 客户端 agent 循环 | `gfc-client/internal/agent/runner.go` |
| 设备 API 鉴权（空实现） | `gfc-client/internal/api/server.go:299-323` |
| 透明学习/搭车 | `gfc-client/internal/transparent/{learn.go,supervisor.go,hitch.go}` |
| 数据面巨型脚本 | `gfc-client/deploy/immortalwrt/gfc-routing.sh` |
| 节点 Agent 循环 | `gfc-platform/node-agent/node_agent/runner.py` |
| 节点 apply | `gfc-platform/node-agent/node_agent/apply.py` |
| 密钥与口令 | `gfc-platform/control-plane/api/app/{security.py,platform_secrets.py}` |
| OTA | `gfc-client/internal/upgrade/upgrade.go` |
| CI | `.github/workflows/gfc-client.yml` |

## 附录 B：分析方法与局限

- 已执行：目录/文件清点、Git log/tag/status、关键文件通读（控制面入口与路由、客户端编排与 agent、透明 supervisor、节点 apply/runner、安全模块、compose/nginx/Dockerfile、CI、核心文档）。
- 未执行：编译、单元测试、容器启动、真实网络环境验证、动态抓包。
- 因此本报告对「是否能在真实设备上跑通」不做断言；对运行时资源竞争/泄漏的结论若标注「推测」，需在实际环境复核。
- 文件中引用的行号基于当前工作区快照，后续代码变动后可能偏移。
