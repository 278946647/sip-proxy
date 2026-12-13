import { ArrowLeftOutlined } from "@ant-design/icons";
import {
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Select,
  Space,
  Switch,
  Typography,
  message,
} from "antd";
import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { apiGet, apiPost, apiPut } from "../api/client";

type AlertFilter = {
  min_level: "info" | "warn" | "critical";
  types_allow: string[];
  types_deny: string[];
  quiet_hours: { enabled: boolean; start: string; end: string };
};

type EmailSettings = {
  configured: boolean;
  source: string;
  host?: string;
  port?: number;
  username?: string | null;
  passwordSet?: boolean;
  mailFrom?: string;
  mailTo?: string;
  starttls?: boolean;
  alertFilter?: AlertFilter | null;
};

const DEFAULT_FILTER: AlertFilter = {
  min_level: "info",
  types_allow: [],
  types_deny: [],
  quiet_hours: { enabled: false, start: "22:00", end: "08:00" },
};

const LEVEL_OPTIONS = [
  { value: "info", label: "全部（info 及以上）" },
  { value: "warn", label: "警告及以上（warn / critical）" },
  { value: "critical", label: "仅严重（critical）" },
];

// 类型支持组前缀（node_cpu → node_cpu_warn）和尾星号通配（service_down_*）。
const TYPE_OPTIONS = [
  { value: "node_offline", label: "转发节点离线" },
  { value: "service_down_*", label: "节点服务异常" },
  { value: "node_cpu_*", label: "CPU 使用率" },
  { value: "node_mem_*", label: "内存使用率" },
  { value: "node_disk_*", label: "磁盘使用率" },
  { value: "node_inode_*", label: "inode 使用率" },
  { value: "traffic_quota_*", label: "节点流量配额" },
  { value: "socks_down_*", label: "SOCKS 出口不可用" },
  { value: "client_offline", label: "客户端离线" },
  { value: "tunnel_down", label: "隧道不通" },
  { value: "tunnel_degraded", label: "隧道异常" },
  { value: "egress_down", label: "分流出口不可用" },
  { value: "egress_orphan", label: "分流出口 orphan" },
  { value: "client_egress_drift", label: "客户端出口漂移" },
  { value: "config_apply_failed", label: "配置下发失败" },
];

export function SettingsEmailPage() {
  const nav = useNavigate();
  const [form] = Form.useForm();
  const [loading, setLoading] = useState(false);
  const [meta, setMeta] = useState<EmailSettings | null>(null);
  const [filter, setFilter] = useState<AlertFilter>(DEFAULT_FILTER);

  const load = async () => {
    const s = await apiGet<EmailSettings>("/admin/settings/email");
    setMeta(s);
    setFilter(s.alertFilter ?? DEFAULT_FILTER);
    form.setFieldsValue({
      host: s.host || "",
      port: s.port || 587,
      username: s.username || "",
      mailFrom: s.mailFrom || "",
      mailTo: s.mailTo || "",
      starttls: s.starttls ?? true,
    });
  };

  useEffect(() => {
    void load().catch((e) => message.error(String(e)));
  }, [form]);

  const save = async () => {
    const v = await form.validateFields();
    setLoading(true);
    try {
      await apiPut("/admin/settings/email", {
        host: v.host,
        port: v.port,
        username: v.username || null,
        password: v.password || null,
        mail_from: v.mailFrom,
        mail_to: v.mailTo,
        starttls: v.starttls,
        alert_filter: filter,
      });
      message.success("已保存");
      form.setFieldValue("password", "");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  };

  return (
    <div>
      <Space style={{ marginBottom: 16 }}>
        <Button icon={<ArrowLeftOutlined />} onClick={() => nav("/settings")}>
          返回系统设置
        </Button>
      </Space>
      <Typography.Title level={4}>邮件告警</Typography.Title>
      <Card>
        <Typography.Paragraph type="secondary">
          用于节点离线、服务异常、SOCKS 不可用等告警邮件。保存后写入控制平台数据库；若未配置则回退到环境变量
          GFC_SMTP_*。
          {meta?.configured && (
            <>
              {" "}
              当前来源：<strong>{meta.source === "env" ? "环境变量" : "控制台配置"}</strong>
            </>
          )}
        </Typography.Paragraph>
        <Form form={form} layout="vertical" style={{ maxWidth: 520 }}>
          <Form.Item name="host" label="SMTP 主机" rules={[{ required: true }]}>
            <Input placeholder="smtp.example.com" />
          </Form.Item>
          <Form.Item name="port" label="端口" rules={[{ required: true }]}>
            <InputNumber min={1} max={65535} style={{ width: 120 }} />
          </Form.Item>
          <Form.Item name="username" label="用户名">
            <Input />
          </Form.Item>
          <Form.Item
            name="password"
            label="密码"
            extra={meta?.passwordSet ? "已保存密码；留空表示不修改" : undefined}
          >
            <Input.Password placeholder={meta?.passwordSet ? "留空不修改" : ""} />
          </Form.Item>
          <Form.Item name="mailFrom" label="发件人" rules={[{ required: true, type: "email" }]}>
            <Input placeholder="gfc@example.com" />
          </Form.Item>
          <Form.Item name="mailTo" label="收件人" rules={[{ required: true, type: "email" }]}>
            <Input placeholder="ops@example.com" />
          </Form.Item>
          <Form.Item name="starttls" label="STARTTLS" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Card>

      <Card title="告警筛选" style={{ marginTop: 16 }}>
        <Typography.Paragraph type="secondary">
          不配置即发送全部告警。测试邮件不受筛选影响；被筛掉的告警仍会记录在告警中心。
        </Typography.Paragraph>
        <Form layout="vertical" style={{ maxWidth: 520 }}>
          <Form.Item label="最低级别">
            <Select
              value={filter.min_level}
              options={LEVEL_OPTIONS}
              onChange={(v) => setFilter({ ...filter, min_level: v })}
            />
          </Form.Item>
          <Form.Item
            label="只发送这些类型（白名单）"
            extra="留空表示不按类型限制；优先级低于黑名单。"
          >
            <Select
              mode="tags"
              value={filter.types_allow}
              options={TYPE_OPTIONS}
              placeholder="留空=不限制"
              onChange={(v: string[]) => setFilter({ ...filter, types_allow: v })}
            />
          </Form.Item>
          <Form.Item label="排除这些类型（黑名单）" extra="命中即不发送，优先级最高。">
            <Select
              mode="tags"
              value={filter.types_deny}
              options={TYPE_OPTIONS}
              placeholder="例如 socks_down_*"
              onChange={(v: string[]) => setFilter({ ...filter, types_deny: v })}
            />
          </Form.Item>
          <Form.Item label="静默时段">
            <Space>
              <Switch
                checked={filter.quiet_hours.enabled}
                onChange={(checked) =>
                  setFilter({
                    ...filter,
                    quiet_hours: { ...filter.quiet_hours, enabled: checked },
                  })
                }
              />
              <Input
                style={{ width: 90 }}
                value={filter.quiet_hours.start}
                placeholder="22:00"
                onChange={(e) =>
                  setFilter({
                    ...filter,
                    quiet_hours: { ...filter.quiet_hours, start: e.target.value },
                  })
                }
              />
              <span>至</span>
              <Input
                style={{ width: 90 }}
                value={filter.quiet_hours.end}
                placeholder="08:00"
                onChange={(e) =>
                  setFilter({
                    ...filter,
                    quiet_hours: { ...filter.quiet_hours, end: e.target.value },
                  })
                }
              />
            </Space>
            <Typography.Text type="secondary" style={{ display: "block", marginTop: 4 }}>
              静默时段内不发送告警邮件（支持跨天，如 22:00 至 08:00）。
            </Typography.Text>
          </Form.Item>
        </Form>
      </Card>

      <Space style={{ marginTop: 16 }}>
        <Button type="primary" loading={loading} onClick={() => void save()}>
          保存
        </Button>
        <Button
          onClick={async () => {
            try {
              await apiPost("/admin/settings/email/test", {});
              message.success("测试邮件已发送");
            } catch (e) {
              message.error(String(e));
            }
          }}
        >
          发送测试邮件
        </Button>
      </Space>
    </div>
  );
}
