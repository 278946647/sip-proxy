# GFC 控制平台 UI 优化 + 备份还原 实施计划

## 一、仓库研究结论

### 菜单与权限
- 前端菜单定义在 `web-ui/src/layout/MainLayout.tsx` 的 `allMenuItems`，路由在 `App.tsx`。
- 菜单可见性由后端下发：`control-plane/api/app/permissions.py` 的 `MENU_KEYS_BY_ROLE`（admin/operator/auditor 三个角色各一份 `menus` 列表），前端 `canMenu(user, key)` 过滤。
- 列表里已有一个未被前端使用的 `"health"` key（前端把 `/health` 重定向到 `/nodes`）。

### 告警现状
- 后端：`GET /admin/alerts?active_only=true` 返回**全局混合告警**（`node_offline`、`service_down_*`、资源超阈、`socks_down_*`、`client_egress_drift` 等），字段 `id/node_id/line_id/level/type/message/created_at`；`DELETE /admin/alerts` 清空历史。实现在 `active_alerts.py` + `admin.py`。
- 前端有**两处**展示告警：
  1. `DashboardPage` 的「最近告警」卡（前 10 条，已区分 socks 类别）；
  2. `NodesPage` 第二个 Tab「健康与告警」里的「当前告警」卡（与仪表盘重复，且语义上告警不属于「转发节点」）。
- `types.ts` 已有 `AlertEvent`、`alertCategory()`、`alertTypeLabel()` 可复用。

### 转发节点标签现状
- `NodesPage` 第一个 Tab「节点与线路」主表堆了 6+ 个 Tag 列：端口（V/A，固定 width 150）、连通、接入方式、服务状态（动态遍历一堆绿/红 Tag）、资源（CPU/内存/磁盘 三个 Tag，固定 width 230）、流量用度。固定列宽 + `wrap`，窄屏换行杂乱。
- 目前**没有节点详情抽屉**，所有信息硬塞在主表行内。

### 备份还原现状（关键约束）
- 后端 `control-plane/api/app` **完全没有** backup/restore 路由。
- `deploy/control/backup.sh` / `restore.sh` 是**宿主机脚本**（cron 以 root 在宿主机跑），归档存宿主机 `/var/lib/gfc/backups`。
- `docker-compose.yml` 中 api 容器只挂载了 `gfc-data:/data` 和 `/var/lib/gfc/reverse-ssh`：
  - **看不到**宿主机 `/var/lib/gfc/backups`；
  - **没有** `/var/run/docker.sock`；
  - 镜像里**没有** docker CLI、没有 backup.sh/restore.sh。
- `restore.sh` 会 `compose stop api` 停掉 api 容器自身，并有**交互式确认**（要求输入 `RESTORE`）——不能在 api 容器内直接跑完（会自杀）。

## 二、改动范围与文件

### 模块 A：告警中心（顶级菜单）
| 文件 | 改动 |
|---|---|
| `control-plane/api/app/permissions.py` | `MENU_KEYS_BY_ROLE` 三个角色都加 `"alerts"`（只读浏览对三角色开放） |
| `web-ui/src/pages/AlertsPage.tsx` | **新建**：完整告警表 + 筛选（级别/类型/仅活跃/关键字）+ 清空 + 自动刷新 |
| `web-ui/src/layout/MainLayout.tsx` | 加菜单项「告警中心」（`BellOutlined`，perm `alerts`，路径 `/alerts`，置于仪表盘之后） |
| `web-ui/src/App.tsx` | 加路由 `/alerts` |
| `web-ui/src/pages/DashboardPage.tsx` | 「最近告警」卡加「查看全部 →」链到 `/alerts` |
| `web-ui/src/pages/NodesPage.tsx` | 删除「健康与告警」Tab 内的「当前告警」卡；该 Tab 改名「健康状态」 |

### 模块 B：转发节点标签精简（详情抽屉）
| 文件 | 改动 |
|---|---|
| `web-ui/src/pages/NodesPage.tsx` | 主表精简为：ID / 名称 / 端口（V·A 合并单行、去固定宽）/ Region / 连通 / 资源概览（单 Tag 显示最高占用）/ 流量用度 / 操作；移除「服务状态」「接入方式」列；新增节点详情 **Drawer**（端口、接入方式、服务状态明细、资源详情含已用/总量/inode/负载、心跳、配置版本、Agent 版本、24h 趋势入口）；点行或「详情」按钮打开 |

### 模块 C：备份还原全套（系统设置下）
#### 基础设施
| 文件 | 改动 |
|---|---|
| `docker-compose.yml` | api 服务 volumes 增加：`/var/run/docker.sock:/var/run/docker.sock`、`/var/lib/gfc/backups:/var/lib/gfc/backups`、`/opt/sip-proxy/gfc-platform:/opt/sip-proxy/gfc-platform:ro` |
| `control-plane/api/Dockerfile` | 安装 docker CLI + compose 插件；`COPY deploy/control/backup.sh restore.sh backup.conf.example` 到镜像 |
| `deploy/control/restore.sh` | 支持非交互：环境变量 `GFC_RESTORE_CONFIRM=1` 时跳过 `read` 交互（手动跑仍要求输入） |
| `gfc-platform/deploy/control/apply.sh`（部署脚本，本地生成） | 同步上述文件并重建 api 镜像 |

#### 后端 API
| 文件 | 改动 |
|---|---|
| `control-plane/api/app/permissions.py` | admin 菜单加 `"backup"` |
| `control-plane/api/app/backup.py` | **新建**：admin 子路由（见下） |
| `control-plane/api/app/main.py` | 挂载 backup router |
| `control-plane/api/app/settings.py` | 加 `backup_dir` 配置（默认 `/var/lib/gfc/backups`） |

`backup.py` 路由（写操作 `require_admin`）：
- `GET /admin/backups` — 扫描目录返回归档列表（文件名/大小/mtime/含制品）+ `last.json` 摘要 + 进行中任务状态
- `POST /admin/backups` — 触发备份（body 可选 `full: true`），后台 subprocess 跑 `backup.sh`，写状态文件，返回任务 id
- `GET /admin/backups/tasks/{id}` — 读状态文件（running/success/failed + 日志）
- `GET /admin/backups/{filename}` — `FileResponse` 下载（严格校验路径不穿越 `backup_dir`，文件名匹配 `gfc-backup-*.tar.gz`）
- `POST /admin/backups/{filename}/restore` — 触发还原：校验 → 写「进行中」状态 → `docker run --rm --network host` 启动一次性旁车容器（当前 api 镜像，挂载 docker.sock + backups + compose 目录，`GFC_RESTORE_CONFIRM=1`）执行 `restore.sh` → 旁车写状态文件后退出

#### 前端
| 文件 | 改动 |
|---|---|
| `web-ui/src/pages/SettingsBackupPage.tsx` | **新建**：备份列表（时间/大小/含制品/sha256）+「立即备份」（可选强制含制品）+ 下载 + 还原（高危：输入确认语 + 二次确认，提示服务将中断）+ 任务进度 |
| `web-ui/src/pages/SettingsPage.tsx` | Hub 加「备份与还原」卡片（adminOnly），状态显示最近备份时间 |
| `web-ui/src/App.tsx` | 加路由 `/settings/backup` |

## 三、实施步骤（依赖顺序）
1. **后端**：`permissions.py` 加 `alerts`（三角色）+ `backup`（admin）菜单；新建 `backup.py` + `main.py` 挂载 + `settings.py` 配置；`restore.sh` 非交互模式。
2. **基础设施**：`docker-compose.yml` 加挂载；`Dockerfile` 装 docker CLI/compose + COPY 脚本。
3. **前端告警中心**：`AlertsPage` + 菜单 + 路由 + 仪表盘链接 + 节点页去重。
4. **前端节点抽屉**：`NodesPage` 主表精简 + Drawer。
5. **前端备份页**：`SettingsBackupPage` + 设置 Hub 卡片 + 路由。
6. **本地验证**：`npx tsc --noEmit`；后端文件部署后在容器内 `py_compile`。
7. **部署**：生成 apply.sh 部署到服务器（重建 api 镜像）→ 冒烟验证 → 实跑备份/下载；还原在确认窗口谨慎验证。

## 四、依赖与注意事项
- **docker.sock 挂载 = 安全降级**：api 容器获得宿主机 docker 控制权。本平台是自托管管理面，api 本身即管理面，可接受；需在 OPS 文档标注。
- **还原会中断服务**：`restore.sh` 停 api 再拉起，约 30–60s 不可用，前端会断线。必须强提示 + 仅 admin + 二次确认；`restore.sh` 已自动把当前库备份到 `/var/lib/gfc/pre-restore-*.db` 可回滚。
- **旁车还原**：用 `docker run --rm --network host`（host 网络才能 `curl 127.0.0.1:8181/healthz` 探测 api）；镜像含 restore.sh + docker CLI + compose 插件。
- **与现有 cron 兼容**：宿主机 cron 仍跑 backup.sh，归档到同一目录，API 只读/触发互不冲突。
- **文件名安全**：下载/还原接口对 filename 做白名单正则 + `resolve()` 后校验在 `backup_dir` 内，防路径穿越。

## 五、验证
- 前端 `npx tsc --noEmit` 通过（exit 0）。
- 部署后 `/healthz` 返回 ok；api 镜像重建成功。
- 告警中心：列表加载、筛选生效、清空（非 admin 看不到清空按钮）。
- 节点页：主表列精简无杂乱换行；点行/详情打开抽屉，信息完整；24h 趋势仍可用。
- 备份页：列表显示已有归档；「立即备份」生成新归档、`last.json` 更新、状态变 success；下载得到有效 tar.gz（含 `gfc.db`）。
- 还原（谨慎）：触发后 api 短暂中断，恢复后页面自动重连，状态显示 success；库内容为所选归档。
- 回归：仪表盘、设置页、节点健康页正常。

## 六、风险与回退
- **还原失败致平台不可用**：`restore.sh` 自动 pre-restore 备份；失败时用 `pre-restore-*.db` 手动恢复 + `docker compose up -d api`。前端强提示不在业务高峰还原。
- **docker.sock 安全**：限自托管部署；文档标注，不对外暴露 api 容器。
- **旁车启动失败**：状态文件写 failed，前端报错，不影响主 api（还原未执行，原库完好）。
- **范围蔓延**：除上述 A/B/C 三块，不顺手做大规模重构；其他页面的小问题在实施中若发现明显瑕疵再单独提出，不并入本次。

## 七、其他可优化点（实施中审视，不扩张本次范围）
- NodesPage「健康与告警」Tab 告警移走后改名为「健康状态」，避免名不副实。
- 仪表盘「最近告警」与告警中心去重，仅作概览 + 跳转。
- 若发现设置页/日志页有明显不一致，记录后单独确认，不在本次自动改。
