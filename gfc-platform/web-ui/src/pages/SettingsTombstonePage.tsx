import { Alert, Button, Card, Form, InputNumber, Space, Switch, Typography, message } from "antd";
import { ArrowLeftOutlined } from "@ant-design/icons";
import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { apiGet, apiPut } from "../api/client";
import { getUser } from "../api/auth";
import { permissionsFromUser } from "../utils/permissions";

type PolicyForm = {
  enabled: boolean;
  afterDays: number;
};

type PolicyResp = {
  force_offline_purge: { enabled: boolean; after_days: number };
};

export function SettingsTombstonePage() {
  const nav = useNavigate();
  const [form] = Form.useForm<PolicyForm>();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const perms = permissionsFromUser(getUser());
  const canEdit = perms.actions.includes("write_critical");

  const load = async () => {
    setLoading(true);
    try {
      const res = await apiGet<PolicyResp>("/admin/settings/tombstone-policy");
      form.setFieldsValue({
        enabled: res.force_offline_purge.enabled,
        afterDays: res.force_offline_purge.after_days,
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
    const values = await form.validateFields();
    setSaving(true);
    try {
      await apiPut("/admin/settings/tombstone-policy", {
        force_offline_purge: {
          enabled: values.enabled,
          after_days: values.afterDays,
        },
      });
      message.success("已保存已退库设备删除策略");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSaving(false);
    }
  };

  const enabled = Form.useWatch("enabled", form);

  return (
    <div>
      <Space style={{ marginBottom: 16 }}>
        <Button icon={<ArrowLeftOutlined />} onClick={() => nav("/settings")}>
          返回设置
        </Button>
      </Space>
      <Typography.Title level={3}>已退库设备删除策略</Typography.Title>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="防止误删仍在客户现场的设备"
        description={
          <div>
            设备被硬退库后，只要还上电就会向平台上报存活（已退库列表可见「在线」）。
            默认<strong>仅在线设备可删除</strong>，确保运维确认设备在控后再清理，避免设备从平台彻底失联。
            开启下方选项后，退库超过指定天数仍未上线的离线设备，才允许带二次确认强制删除。
          </div>
        }
      />

      <Card title="离线强制删除">
        <Form form={form} layout="vertical" initialValues={{ enabled: false, afterDays: 90 }}>
          <Form.Item name="enabled" label="允许离线删除" valuePropName="checked">
            <Switch disabled={!canEdit} />
          </Form.Item>
          <Form.Item
            name="afterDays"
            label="退库超过该天数仍未上线，才允许强制删除"
            rules={[{ required: true, message: "请填写天数" }]}
          >
            <InputNumber min={1} max={3650} disabled={!canEdit || !enabled} addonAfter="天" />
          </Form.Item>
          <Typography.Text type="secondary">
            范围 1~3650 天，默认 90。关闭开关即完全禁用离线删除（必须等设备上线）。
          </Typography.Text>
          <div style={{ marginTop: 16 }}>
            <Space>
              <Button type="primary" loading={saving} onClick={() => void save()} disabled={!canEdit}>
                保存
              </Button>
              <Button loading={loading} onClick={() => void load()}>
                重新加载
              </Button>
            </Space>
          </div>
        </Form>
      </Card>
    </div>
  );
}
