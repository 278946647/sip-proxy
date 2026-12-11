import { Alert, Button, Card, Col, Form, InputNumber, Row, Space, Switch, Typography, message } from "antd";
import { useEffect, useState } from "react";
import { apiGet, apiPut } from "../api/client";
import { getUser } from "../api/auth";
import { permissionsFromUser } from "../utils/permissions";

type ThresholdForm = {
  enabled: boolean;
  cpu_warn_percent: number;
  cpu_critical_percent: number;
  mem_warn_percent: number;
  mem_critical_percent: number;
  disk_warn_percent: number;
  disk_critical_percent: number;
  inode_warn_percent: number;
  inode_critical_percent: number;
  sustain_samples: number;
};

const DEFAULTS: ThresholdForm = {
  enabled: true,
  cpu_warn_percent: 85,
  cpu_critical_percent: 95,
  mem_warn_percent: 85,
  mem_critical_percent: 95,
  disk_warn_percent: 85,
  disk_critical_percent: 92,
  inode_warn_percent: 85,
  inode_critical_percent: 95,
  sustain_samples: 3,
};

export function SettingsNodeHealthPage() {
  const [form] = Form.useForm<ThresholdForm>();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const perms = permissionsFromUser(getUser());
  const canEdit = perms.canDeleteStructural;

  const load = async () => {
    setLoading(true);
    try {
      const res = await apiGet<Record<string, unknown>>("/admin/settings/node-health");
      form.setFieldsValue({
        enabled: (res.enabled as boolean) ?? true,
        cpu_warn_percent: (res.cpu_warn_percent as number) ?? DEFAULTS.cpu_warn_percent,
        cpu_critical_percent:
          (res.cpu_critical_percent as number) ?? DEFAULTS.cpu_critical_percent,
        mem_warn_percent: (res.mem_warn_percent as number) ?? DEFAULTS.mem_warn_percent,
        mem_critical_percent:
          (res.mem_critical_percent as number) ?? DEFAULTS.mem_critical_percent,
        disk_warn_percent: (res.disk_warn_percent as number) ?? DEFAULTS.disk_warn_percent,
        disk_critical_percent:
          (res.disk_critical_percent as number) ?? DEFAULTS.disk_critical_percent,
        inode_warn_percent: (res.inode_warn_percent as number) ?? DEFAULTS.inode_warn_percent,
        inode_critical_percent:
          (res.inode_critical_percent as number) ?? DEFAULTS.inode_critical_percent,
        sustain_samples: (res.sustain_samples as number) ?? DEFAULTS.sustain_samples,
      });
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const save = async () => {
    const v = await form.validateFields();
    setSaving(true);
    try {
      await apiPut(
        `/admin/settings/node-health?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        v
      );
      message.success("节点健康阈值已保存，约 30 秒内生效");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSaving(false);
    }
  };

  const pair = (warnName: keyof ThresholdForm, criticalName: keyof ThresholdForm) => (
    <Space>
      <Form.Item name={warnName} label="警告阈值 (%)" style={{ marginBottom: 0 }}>
        <InputNumber min={1} max={100} disabled={!canEdit} style={{ width: 120 }} />
      </Form.Item>
      <Form.Item name={criticalName} label="严重阈值 (%)" style={{ marginBottom: 0 }}>
        <InputNumber min={1} max={100} disabled={!canEdit} style={{ width: 120 }} />
      </Form.Item>
    </Space>
  );

  return (
    <Card
      loading={loading}
      title="节点健康阈值"
      extra={
        canEdit ? (
          <Button type="primary" loading={saving} onClick={() => void save()}>
            保存
          </Button>
        ) : (
          <Typography.Text type="secondary">只读：仅管理员可修改</Typography.Text>
        )
      }
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="适用于所有转发节点，需要 gfc-node-agent 0.4.0+ 上报 CPU/内存/磁盘/inode 指标"
        description="连续 N 次心跳（默认 3 次，约 30 秒）超过阈值才触发告警，回落即恢复，避免瞬时毛刺误报。告警会进入「健康与告警」并走邮件通知。"
      />
      <Form form={form} layout="vertical" initialValues={DEFAULTS} disabled={!canEdit}>
        <Row gutter={24}>
          <Col span={4}>
            <Form.Item name="enabled" label="启用资源告警" valuePropName="checked">
              <Switch />
            </Form.Item>
          </Col>
          <Col span={8}>
            <Form.Item
              name="sustain_samples"
              label="连续超阈次数"
              extra="每次心跳约 10 秒"
            >
              <InputNumber min={1} max={10} style={{ width: 120 }} />
            </Form.Item>
          </Col>
        </Row>
        <Row gutter={24}>
          <Col span={8}>
            <Typography.Text strong>CPU</Typography.Text>
            <div style={{ marginTop: 8 }}>{pair("cpu_warn_percent", "cpu_critical_percent")}</div>
          </Col>
          <Col span={8}>
            <Typography.Text strong>内存</Typography.Text>
            <div style={{ marginTop: 8 }}>{pair("mem_warn_percent", "mem_critical_percent")}</div>
          </Col>
          <Col span={8}>
            <Typography.Text strong>磁盘（根分区与 /var 取高值）</Typography.Text>
            <div style={{ marginTop: 8 }}>
              {pair("disk_warn_percent", "disk_critical_percent")}
            </div>
          </Col>
        </Row>
        <Row gutter={24} style={{ marginTop: 24 }}>
          <Col span={8}>
            <Typography.Text strong>inode（防小文件打满）</Typography.Text>
            <div style={{ marginTop: 8 }}>
              {pair("inode_warn_percent", "inode_critical_percent")}
            </div>
          </Col>
        </Row>
      </Form>
    </Card>
  );
}
