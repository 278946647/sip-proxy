# GFC 会话交接（HANDOFF）

> 写给**完全没有上下文**的新对话。  
> 最后更新：**2026-12-14**  
> 仓库：`sip-proxy`（`gfc-platform/` 控制平台 + `gfc-client/` ImmortalWrt 客户端）  
> **当前基线：v2.2.0（产品 / 平台 / 盒子统一基线，核心功能开发完成）。**

---

## 0. 新会话 30 秒开场

```
面向使用/部署/升级：读 docs/manual/ 手册体系（00 索引 → 01 平台 / 02 盒子 / 03 功能逻辑 / 04 部署构建）。
改数据面代码前：读 docs/NFT_ARCHITECTURE.md §9.3 Option B 与 docs/UNBOUND_ARCHITECTURE.md §4.1，先出差异表，等「确认修改」。
proxy_mode 仅盒子 Web 写；控制面只读。
OEM 出厂 LAN 为 192.168.68.0/24；试编不升版本号（docs/VERSION_AND_RELEASE.md §1.5）。
```

| 文档 | 用途 |
|------|------|
| [`docs/manual/00-README.md`](docs/manual/00-README.md) | **手册地图（先读）** |
| [`docs/manual/01-平台使用手册.md`](docs/manual/01-平台使用手册.md) | 平台 Web UI 操作 |
| [`docs/manual/02-盒子使用手册.md`](docs/manual/02-盒子使用手册.md) | 盒子激活 / 控制台 / 故障自查 |
| [`docs/manual/03-功能模块实现逻辑.md`](docs/manual/03-功能模块实现逻辑.md) | DNS/分流/隧道/下发/告警/OTA 导读 |
| [`docs/manual/04-部署与构建手册.md`](docs/manual/04-部署与构建手册.md) | 部署 / 硬件 / 构建机 / 编译 / 升级 |
| [`docs/BYPASS_MODE.md`](docs/BYPASS_MODE.md) | 旁路 **产品契约** |
| [`docs/NFT_ARCHITECTURE.md`](docs/NFT_ARCHITECTURE.md) | nft 唯一真相 |
| [`docs/UNBOUND_ARCHITECTURE.md`](docs/UNBOUND_ARCHITECTURE.md) | LAN/旁路 DNS |
| [`docs/SINGBOX_ARCHITECTURE.md`](docs/SINGBOX_ARCHITECTURE.md) | kernel-split；不随 proxy_mode 改 final |
| [`docs/VERSION_AND_RELEASE.md`](docs/VERSION_AND_RELEASE.md) | 发版（权威） |
| [`gfc-client/deploy/immortalwrt/FIRMWARE-BUILD-HANDOFF.md`](gfc-client/deploy/immortalwrt/FIRMWARE-BUILD-HANDOFF.md) | 固件 OEM 构建踩坑 |

---

## 1. 当前基线能力（v2.2.0，禁止当未做重开）

- **DNS**：unbound 统一 LAN/客户 DNS，国内/国际分流，逐线路主备 + SOCKS→WAN→local 回退
- **分流**：对象目录/应用库 → nft 集合打标 → fwmark → 路由表 → TUN/隧道；旁路保留 `0x2023 → 2022 → gfctun`
- **隧道**：WireGuard / AmneziaWG / GRE（kmod-gre，绕过 UCI 直接 ip link）；多出口（ADR-0004）二级出口绑定 + SNAT
- **下发**：平台 payload 版本/指纹 → 盒子轮询 reconcile；`proxy_mode` 仅盒子 Web 写，平台只读
- **告警**：设备离线/隧道/CPU/内存/连接数，ACK/静默/延期；平台菜单红点 + 顶部高等级告警条
- **OTA**：Runtime OTA（userland）与全量固件（系统层）双通道；版本门禁 AlreadyAtVersion / ResultSatisfies
- **Web**：平台 React + 盒子 Vue，三段式固定布局 + 回到顶部

**历史冻结项（勿再争论）**

- `transparent` 早期未开放（后续已演进，以代码为准）
- 平台 REST 对 `proxy_mode` 只读；写入拒绝为既定边界
- OEM 出厂管理 LAN **`192.168.68.0/24`**（避开上游 `192.168.1.0/24`）
- 试编 / 排错**不升**产品版本号、不切新 tag（`docs/VERSION_AND_RELEASE.md` §1.5）

当前基线：**v2.2.0**（`gfc-client 2.2.0`，annotated tag `v2.2.0`）。回滚历史快照：`git checkout <旧tag>`。

---

## 2. 踩过的坑（历史参考，仍有效）

| 坑 | 正确做法 |
|----|----------|
| 旁路 = 关策略路由 | 国际仍要 mark→TUN |
| WAN 一律 ct mark | 方案 A 已否决 |
| 只劫持 LAN DNS | 必须 WAN+customer |
| 客户 WAN masquerade | 国内回程打环 |
| 假定客户是 RFC1918 | `@customer_hosts` 可公网；OUTPUT+unbound ACL 必须认集合 |
| 自动灌 WAN `/24` 进 hosts | 公网邻居误伤 |
| 控制面开局切旁路 | 仅设备 Web |
| `verify` 用 `nft list table inet nat postrouting` | 用 `nft list chain inet nat postrouting`；旁路须 `ip saddr <lan>` |
| 用 `docs/draft/*` 或 `GATEWAY_CORE` 旁路表当权威 | `BYPASS_MODE.md` + `*_ARCHITECTURE.md` |

---

## 3. 关键代码锚点

```
docs/BYPASS_MODE.md
gfc-client/internal/proxymode/
gfc-client/deploy/immortalwrt/gfc-routing.sh
gfc-client/deploy/immortalwrt/verify-dataplane-dns.sh
gfc-client/internal/render/unbound/unbound.go
```
