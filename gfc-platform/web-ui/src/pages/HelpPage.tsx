import { Collapse, Typography } from "antd";

export function HelpPage() {
  return (
    <div>
      <Typography.Title level={4}>使用说明</Typography.Title>
      <Collapse
        defaultActiveKey={["quick"]}
        items={[
          {
            key: "quick",
            label: "快速上手（转发节点 / 代理 / 线路）",
            children: (
              <>
                <Typography.Paragraph>
                  <strong>1. 转发节点上线</strong>
                  <br />
                  在转发节点运行 <code>run_agent.py</code>，使用 bootstrap token 激活；控制台「健康检查」可查看在线状态。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>2. 配置 SOCKS 代理</strong>
                  <br />
                  在「代理配置」添加远端 SOCKS；用于线路出站原生 IP。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>3. 创建客户线路</strong>
                  <br />
                  在「代理线路」创建盒子线路或骨干源 IP 线路：盒子线路绑定节点、SOCKS 与 GFC 盒子；骨干源 IP 线路绑定 OpenVPN 接入的节点、源 IP 段（VyOS 汇聚后可见的客户源地址）和 SOCKS。保存后节点约 10 秒内拉取配置。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>4. 数据面（转发）</strong>
                  <br />
                  VyOS 将客户流量送至转发节点；节点按源 IP 最长前缀匹配，经 TPROXY + sing-box 转发至对应 SOCKS。
                </Typography.Paragraph>
                <Typography.Paragraph type="secondary">
                  自动同步间隔由 NodeAgent <code>--poll-seconds</code> 控制（默认 10 秒）。
                  运维与故障排查详见仓库 <code>docs/OPS.md</code>（日志保留、排查命令、gfc-logs）。
                </Typography.Paragraph>
              </>
            ),
          },
          {
            key: "objects",
            label: "对象目录（对象组 / 搜索筛选 / 导入导出）",
            children: (
              <>
                <Typography.Paragraph>
                  <strong>1. 对象组与类型</strong>
                  <br />
                  对象目录集中维护客户端订阅可用的对象组：<code>ip</code>（IP/网段）、<code>domain</code>（域名）、<code>app</code>（应用混合条目）、<code>geosite</code>、<code>geoip</code>。
                  只有「启用」的组会被客户端拉取；条目变化会自动提升版本号，客户端下次同步生效。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>2. 新增与编辑</strong>
                  <br />
                  点击「添加对象组」，选择类型后每行填写一条条目。<code>app</code> 类型支持每行 JSON（如 <code>{'{"type":"domain","value":"example.com"}'}</code>）或简写 <code>domain:example.com</code>、<code>ip:1.1.1.1/32</code>。
                  列表行左侧可展开查看该组全部条目；右上角齿轮可自定义显示列，勾选结果会本地保存。
                  「订阅数」列展示被多少客户端订阅，删除或批量删除时会提示受影响的客户端；勾选多行后可批量启用、禁用或删除。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>3. 搜索与筛选</strong>
                  <br />
                  支持按名称、描述、条目内容搜索；可按类型、启用状态筛选；点击「总计 / 启用 / 禁用」统计标签可快速切换状态过滤。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>4. CSV 模板批量导入</strong>
                  <br />
                  ① 点击「模板下载」获得 <code>object-groups-template.csv</code>（含各类型示例）；
                  ② 用 Excel 或文本编辑器按表头 <code>name, group_type, description, is_enabled, items</code> 填写，<code>items</code> 为单元格内多行条目（Excel 中按 Alt+Enter 换行）；
                  ③ 点击「导入」选择文件或直接粘贴 CSV 文本，选择同名策略；
                  ④ 先点「预校验（不写库）」查看新增/更新/跳过/失败报告，确认无误后再点「开始导入」。
                  导入会校验 IP/网段与域名格式并自动去除组内重复条目，非法条目会按行报出原因。同名默认「跳过」；选择「覆盖更新」会替换现有组内容，条目变化时自动升版本。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>5. 导出与备份</strong>
                  <br />
                  「导出」下载全部对象组（含禁用）为 CSV，可用于备份或迁移到其他平台，导出文件可直接再次导入。导入、导出与批量操作都会写入「操作日志」便于审计。
                </Typography.Paragraph>
                <Typography.Paragraph type="secondary">
                  注意：对象组名称全局唯一；<code>is_enabled</code> 支持 true/false、1/0、禁用等写法；删除对象组后，客户端下次同步会自动丢弃该组数据。
                </Typography.Paragraph>
              </>
            ),
          },
          {
            key: "oplogs",
            label: "操作日志（记录范围 / 筛选 / 导出 / 保留策略）",
            children: (
              <>
                <Typography.Paragraph>
                  <strong>1. 记录范围</strong>
                  <br />
                  平台内的写操作都会记录：节点更新/删除/静态路由与 VPN 配置、线路创建/更新/删除/传输切换、代理创建/更新/删除、客户端更新与批量运维、固件升级、恢复出厂、反向 SSH、设备分组、对象目录导入导出与批量操作、流量计费与周期重置、用户与系统设置变更、告警清除等。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>2. 动作与风险</strong>
                  <br />
                  日志会同时显示中文操作名、所属模块和风险级别。删除节点、删除线路、切换传输、修改安全设置、删除用户等高危操作会标红，便于快速审计。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>3. 筛选与查看</strong>
                  <br />
                  顶部统计卡展示今日操作数、今日高危操作、今日活跃用户和日志总量；可按时间范围、用户、模块、操作类型、风险级别和关键字（对象/详情/用户）筛选，点击「详情」查看完整内容和来源 IP。
                  右上角齿轮可自定义显示列并本地保存。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>4. 导出与保留策略</strong>
                  <br />
                  「导出」按当前筛选条件导出 CSV（最多 5000 条，Excel 可直接打开）。管理员可在「保留设置」调整日志保留天数，默认 90 天，超过保留期的日志会每天自动清理。
                </Typography.Paragraph>
              </>
            ),
          },
          {
            key: "users",
            label: "用户管理（角色权限 / 密码重置 / 保护规则）",
            children: (
              <>
                <Typography.Paragraph>
                  <strong>1. 角色与权限</strong>
                  <br />
                  平台固定三档角色：超级管理员拥有全部权限；运维可读写日常配置但不能删除结构性数据、不能进入用户管理与系统设置；审计仅只读。点击「角色权限」可查看完整矩阵。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>2. 账号操作</strong>
                  <br />
                  管理员可添加用户、编辑角色、重置密码、启用/禁用、删除账号。重置密码时可「生成随机强密码」并勾选「下次登录强制修改密码」，用户下次登录会被要求先改密。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>3. 登录信息</strong>
                  <br />
                  列表展示每个账号的最后登录时间与登录 IP，便于发现异常登录；支持按用户名、登录 IP、创建人搜索，按角色/状态筛选，右上角齿轮可自定义列。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>4. 保护规则</strong>
                  <br />
                  不能禁用或删除当前登录账号；不能降级或删除最后一个启用的超级管理员；内置账号 admin 只能禁用不能删除。所有账号变更都会写入「操作日志」。
                </Typography.Paragraph>
              </>
            ),
          },
          {
            key: "settings",
            label: "系统设置（安全 / 邮件 / 节点健康 / 升级与固件）",
            children: (
              <>
                <Typography.Paragraph>
                  <strong>1. 设置首页</strong>
                  <br />
                  首页四张卡片固定等高，并显示实时状态：初始密码是否已修改、SMTP 是否配置、当前超阈节点数、制品数量与缺失制品数。点击卡片进入对应配置页。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>2. 平台安全与邮件告警</strong>
                  <br />
                  安全页维护 Bootstrap Token、Auth Secret 与管理员密码，敏感项需解锁后查看；邮件页配置 SMTP 与告警收件人，节点离线、资源超阈会按此发送通知。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>3. 节点健康</strong>
                  <br />
                  调整 CPU、内存、磁盘、inode 的警告/严重阈值与连续超阈次数，修改后约 30 秒生效。
                </Typography.Paragraph>
                <Typography.Paragraph>
                  <strong>4. 升级与固件（三个 Tab）</strong>
                  <br />
                  原「升级制品」与「固件与版本」已合并：<strong>升级路径推演</strong>输入当前/目标版本，判断能否直接 OTA；<strong>版本矩阵</strong>导入 VERSION_MATRIX.json 并维护通道、底包要求、推荐标记，缺失制品可直接跳转上传；<strong>制品库</strong>上传与管理 runtime/固件/底包文件，支持搜索筛选、齿轮列设置、批量启停与删除、下载。
                </Typography.Paragraph>
                <Typography.Paragraph type="secondary">
                  旧地址 /settings/artifacts 会自动跳转到「升级与固件 → 制品库」。
                </Typography.Paragraph>
              </>
            ),
          },
        ]}
      />
    </div>
  );
}
