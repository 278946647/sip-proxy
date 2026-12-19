# AGENTS.md — AI 协作入口

本文件供 AI 编码助手（Trae / Cursor / Copilot 等）自动加载，是项目协作的入口索引。**开始任何改动前请先通读下方约束规范。**

## 必须遵守的约束规范
- **项目约束规范（权威镜像）**：[`docs/PROJECT_CONSTRAINTS.md`](docs/PROJECT_CONSTRAINTS.md)
  - 分层：**Hard Constraints**（红线·必须/禁止）/ **Engineering Conventions**（约定）/ **ADR**（架构决策）/ **Lessons Learned**（踩坑）
  - 领域标签覆盖：业务逻辑 / 底层实现 / nft 数据面 / DNS / 路由 / 对象 / 功能模块 / UI / 测试 / 部署
  - 架构级变更必须先有 ADR，无 ADR 不得开工（见 PROJECT_CONSTRAINTS.md 的 ADR 节）

## 数据面权威架构文档（实现与代码生成必须以之为准，冲突时禁止用历史文档覆盖）
- [`docs/NFT_ARCHITECTURE.md`](docs/NFT_ARCHITECTURE.md) — nft 表/链/mark/hook（禁止改表名/mark/hook「图方便」）
- [`docs/UNBOUND_ARCHITECTURE.md`](docs/UNBOUND_ARCHITECTURE.md) — LAN DNS / unbound（禁止 MosDNS / sing-box DNS inbound 替代 unbound）
- [`docs/SINGBOX_ARCHITECTURE.md`](docs/SINGBOX_ARCHITECTURE.md) — sing-box kernel-split（禁止随 proxy_mode 改 route.final / 禁 auto_route）
- [`docs/TRANSPARENT_MODE.md`](docs/TRANSPARENT_MODE.md) / [`docs/BYPASS_MODE.md`](docs/BYPASS_MODE.md) — 透明 / 旁路模式
- [`docs/VERSION_AND_RELEASE.md`](docs/VERSION_AND_RELEASE.md) — 版本与发布流程

## 研发治理约定
- 一条工作线 = 一个会话 = 一个分支；改动前列文件清单，改完给 diff 摘要
- 数据面底层（nft / 路由 / DNS / sing-box / unbound）变更须经申请确认，见 `.cursor/rules/` 与 `docs/draft/*-no-change-without-approval.mdc`
- 改动前先核对 `docs/PROJECT_CONSTRAINTS.md`，避免偏离已固化的约束；发现文档与代码冲突时，先核实再改，不得静默覆盖

## 已归档的历史文档（仅供参考，不得作为实现依据）
- `gfc-client/docs/ARCHITECTURE.legacy.md` — Phase 1 设计，含已下线的 MosDNS 叙述
