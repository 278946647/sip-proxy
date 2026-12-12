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
        ]}
      />
    </div>
  );
}
