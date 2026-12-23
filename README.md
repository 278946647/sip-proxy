# GFC — Global Forwarding Control







---

---

## 文档索引

### 部署与运维

| 文档 | 说明 |
|------|------|
| [平台开局与升级](gfc-platform/docs/SETUP_AND_UPGRADE.md) | 控制面 / 转发节点主手册 |
| [转发节点部署](gfc-platform/docs/NODE_DEPLOY.md) | 节点安装细节 |
| [运维手册](gfc-platform/docs/OPS.md) | 日志、修复、故障排查 |
| [远程访问](gfc-platform/docs/REMOTE_ACCESS.md) | 反向 SSH · WebSSH · LuCI 反代 |
| [客户端部署](gfc-client/docs/CLIENT_DEPLOY.md) | Ubuntu 安装 · 离线包 |
| [ImmortalWrt 部署](gfc-client/deploy/immortalwrt/README.md) | runtime 打包 · LuCI · 验收 |
| [网关核心](gfc-client/docs/GATEWAY_CORE.md) | kernel-split 数据流说明 |
| [网络 Apply 规范](gfc-client/docs/NETWORK_APPLY.md) | WAN 配置安全 apply / 回滚 |

### 数据面架构（修改前必读）

| 文档 | 说明 |
|------|------|
| [NFT 架构](docs/NFT_ARCHITECTURE.md) | nftables 表/链/mark — 唯一真相 |
| [Unbound 架构](docs/UNBOUND_ARCHITECTURE.md) | LAN DNS 分流规范 |
| [Sing-box 架构](docs/SINGBOX_ARCHITECTURE.md) | kernel-split / 转发节点契约 |

---

## 设计原则

- **Monorepo 开发、分目录交付** — 一个 Git 仓库；客户端 `deploy/pack-offline.sh` / `deploy/immortalwrt/pack-runtime.sh` 独立打包。
- **控制面与数据面分离** — 配置本地渲染；平台故障不影响已激活网关转发。
- **客户端直连转发节点** — VLESS + Reality + Vision；每客户端独立 UUID。
- **中外分流在内核** — nft `TO_CN` + Unbound DNS 分流；sing-box 不做 geo rule_set 中外分流。
- **接口动态发现** — 不硬编码 `eth0` / `192.168.1.0/24`；运行时读取 UCI / netlink。

---

## 本地开发

```bash
# 控制平台（三进程）
cd gfc-platform/scripts && bash start-all.sh

# 控制平台 API 单独
cd gfc-platform/control-plane/api
python -m venv .venv && source .venv/bin/activate
pip install -r requirements.txt && uvicorn app.main:app --reload --port 8080

# Web UI
cd gfc-platform/web-ui && npm install && npm run dev

# 客户端 Go 编译
cd gfc-client && bash deploy/build.sh
```

Docker 方式：`cd gfc-platform && cp .env.example .env && ./deploy/control/gfc-compose.sh up -d`（勿直接用 `docker-compose up` 替换运行中容器）。

---

## 版本与里程碑

| Tag | 说明 |
|-----|------|
| `v1.0.0` | 平台 + 网关模式（kernel-split）功能实现交付 |
| `v0.3.0` | 数据面 kernel-split 生产验证基线 |
| `gfc-remote-ssh-web-v1.0.0` | 远程 SSH / WebSSH / LuCI 反代里程碑 |

---

## 许可证

企业内部项目。部署与二次开发请遵循 `docs/*_ARCHITECTURE.md` 中的变更协议；未经评审不得修改 nft / unbound / sing-box 数据面契约。
