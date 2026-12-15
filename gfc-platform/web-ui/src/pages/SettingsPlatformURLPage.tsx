import { Alert, Button, Card, Col, Form, Input, Row, Space, Typography, message } from "antd";
import { useEffect, useState } from "react";
import { apiGet, apiPut } from "../api/client";
import { getUser } from "../api/auth";
import { permissionsFromUser } from "../utils/permissions";

type URLRowForm = {
  primary: string;
  fallback: string;
  fallback_ip: string;
  fallback_port: number;
};

type PlatformURLsForm = {
  client: URLRowForm;
  node: URLRowForm;
};

const DEFAULTS: URLRowForm = {
  primary: "",
  fallback: "",
  fallback_ip: "",
  fallback_port: 8181,
};

const ROLE_LABEL: Record<"client" | "node", string> = {
  client: "客户端设备（gfc 盒子）",
  node: "转发节点",
};

const ROLE_HINT: Record<"client" | "node", string> = {
  client: "盒子心跳出口 —— 通常走国内 NAT。国内公网 IP 变更时改这里；已激活盒子下次心跳自动切换。",
  node: "节点心跳出口 —— 通常走国际 NAT。国际出口没变的话留空自动复用 client 的值。",
};

function pairFields(prefix: "client" | "node") {
  const f = `${prefix}`;
  return (
    <>
      <Form.Item
        name={[f, "primary"]}
        label="主地址 SERVER_URL"
        rules={[{ required: true, message: "请填主地址" }]}
      >
        <Input placeholder="http://43.240.129.162:8181 或 https://platform.example.com" disabled={false} />
      </Form.Item>
      <Space size={16} align="start" style={{ width: "100%" }}>
        <Form.Item name={[f, "fallback"]} label="备用完整 URL" style={{ marginBottom: 0, flex: 1 }}>
          <Input placeholder="可选，http://<国际IP>:8181" />
        </Form.Item>
        <Form.Item name={[f, "fallback_ip"]} label="备用 IP（快速填）" style={{ marginBottom: 0, flex: 1 }}>
          <Input placeholder="留空则用 fallback" />
        </Form.Item>
        <Form.Item name={[f, "fallback_port"]} label="端口" style={{ marginBottom: 0 }}>
          <Input type="number" min={1} max={65535} style={{ width: 100 }} />
        </Form.Item>
      </Space>
    </>
  );
}

export function SettingsPlatformURLPage() {
  const [form] = Form.useForm<PlatformURLsForm>();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const perms = permissionsFromUser(getUser());
  const canEdit = perms.canDeleteStructural;

  const load = async () => {
    setLoading(true);
    try {
      const res = await apiGet<Record<string, unknown>>("/admin/settings/platform-urls");
      const setRole = (key: "client" | "node") => {
        const row = ((res[key] as Record<string, unknown>) ?? {}) as Record<string, unknown>;
        form.setFieldsValue({
          [key]: {
            primary: (row.primary as string) ?? "",
            fallback: (row.fallback as string) ?? "",
            fallback_ip: (row.fallback_ip as string) ?? "",
            fallback_port: (row.fallback_port as number) ?? DEFAULTS.fallback_port,
          },
        } as PlatformURLsForm);
      };
      setRole("client");
      setRole("node");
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
    const body: Record<string, unknown> = {};
    for (const key of ["client", "node"] as const) {
      const row = (values[key] ?? {}) as Partial<URLRowForm>;
      if (!row.primary) {
        message.error(`${ROLE_LABEL[key]} 主地址必填`);
        return;
      }
      body[key] = {
        primary: String(row.primary || "").trim(),
        fallback: String(row.fallback || "").trim(),
        fallback_ip: String(row.fallback_ip || "").trim(),
        fallback_port: Number(row.fallback_port || 8181),
      };
    }
    setSaving(true);
    try {
      await apiPut("/admin/settings/platform-urls", body);
      message.success("已保存 —— 已激活盒子/节点下次心跳自动切换");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div>
      <Typography.Title level={3}>控制平台对外地址</Typography.Title>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="心跳响应自动推送"
        description={
          <div>
            已激活盒子 / 转发节点在每次心跳（约 3~15 秒一次）时会收到平台下发的这组地址。
            若与本地 <code>SERVER_URL</code> 不同，会自动更新 gfc.env 并立即切换，无需手动 SSH。
            若盒子已连不上平台（老 IP 失效），请在路由器上临时保留老 IP 的 NAT，或手动
            <code>sed -i</code> 改 env 文件并重启 <code>gfc-api</code> / <code>gfc-agent</code>。
          </div>
        }
      />

      <Form form={form} layout="vertical" initialValues={{ client: DEFAULTS, node: DEFAULTS }}>
        <Row gutter={24}>
          <Col xs={24} lg={12}>
            <Card title={ROLE_LABEL.client} style={{ height: "100%" }}>
              <Alert
                type="warning"
                showIcon
                message={ROLE_HINT.client}
                style={{ marginBottom: 12 }}
              />
              {pairFields("client")}
            </Card>
          </Col>
          <Col xs={24} lg={12}>
            <Card title={ROLE_LABEL.node} style={{ height: "100%" }}>
              <Alert
                type="warning"
                showIcon
                message={ROLE_HINT.node}
                style={{ marginBottom: 12 }}
              />
              {pairFields("node")}
            </Card>
          </Col>
        </Row>

        <Space style={{ marginTop: 16 }}>
          <Button type="primary" loading={saving} onClick={() => void save()} disabled={!canEdit}>
            保存
          </Button>
          <Button loading={loading} onClick={() => void load()}>
            重新加载
          </Button>
        </Space>
      </Form>
    </div>
  );
}
