import { ArrowLeftOutlined, CloudDownloadOutlined, ImportOutlined, ThunderboltOutlined } from "@ant-design/icons";
import {
  Alert,
  Button,
  Card,
  Col,
  Descriptions,
  Form,
  Input,
  Modal,
  Row,
  Select,
  Space,
  Steps,
  Switch,
  Table,
  Tag,
  Typography,
  Upload,
  message,
} from "antd";
import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { apiGet, apiPatch, apiPost } from "../api/client";
import { getUser } from "../api/auth";
import { canWrite } from "../utils/permissions";

type Release = {
  id: number;
  version: string;
  status: string;
  git_tag: string | null;
  released: string | null;
  components: Record<string, unknown>;
  floors: Record<string, unknown>;
  upgrade_path: { bridge?: string | null; migration_doc?: string | null };
  channels: { client_runtime?: string; dataplane_arch?: string };
  requires_base: string | null;
  is_recommended: boolean;
  source: string;
  notes: string | null;
};

type PlanStep = {
  from_version: string;
  to_version: string;
  mode: "ota" | "firmware" | "manual";
  artifact_id: number | null;
  requires_base: boolean;
  firmware_artifact_id: number | null;
  firmware_download_path: string | null;
  reason: string | null;
};

type Plan = {
  from_version: string;
  to_version: string;
  allowed: boolean;
  reason: string | null;
  steps: PlanStep[];
  firmware_required: boolean;
  base_version: string | null;
  arch: string | null;
};

const MODE_LABEL: Record<string, { text: string; color: string }> = {
  ota: { text: "可 OTA", color: "green" },
  firmware: { text: "需刷固件/底包", color: "red" },
  manual: { text: "缺制品", color: "gold" },
};

const STATUS_COLOR: Record<string, string> = {
  current: "green",
  supported: "blue",
  planned: "gold",
  eol: "default",
};

export function UpgradeCenterPage() {
  const nav = useNavigate();
  const writable = canWrite(getUser());
  const [releases, setReleases] = useState<Release[]>([]);
  const [loading, setLoading] = useState(false);
  const [plan, setPlan] = useState<Plan | null>(null);
  const [planning, setPlanning] = useState(false);
  const [form] = Form.useForm();
  const [editRow, setEditRow] = useState<Release | null>(null);
  const [editForm] = Form.useForm();
  const [importOpen, setImportOpen] = useState(false);
  const [importFile, setImportFile] = useState<{ originFileObj?: File; name: string }[]>([]);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setReleases(await apiGet<Release[]>("/admin/upgrade/releases"));
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const runPlan = async () => {
    const v = await form.validateFields();
    setPlanning(true);
    try {
      const qs = new URLSearchParams({
        from_version: v.from_version,
        to_version: v.to_version,
      });
      if (v.arch) qs.set("arch", v.arch);
      if (v.base_version) qs.set("base_version", v.base_version);
      if (v.channel) qs.set("channel", v.channel);
      setPlan(await apiGet<Plan>(`/admin/upgrade/plan?${qs.toString()}`));
    } catch (e) {
      message.error(String(e));
    } finally {
      setPlanning(false);
    }
  };

  const doImport = async () => {
    const file = importFile[0]?.originFileObj;
    if (!file) {
      message.warning("请选择 VERSION_MATRIX.json");
      return;
    }
    try {
      const text = await file.text();
      const data = JSON.parse(text);
      const res = await apiPost<{ imported: number }>("/admin/upgrade/releases/import", data);
      message.success(`已导入 ${res.imported} 个版本`);
      setImportOpen(false);
      setImportFile([]);
      void load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const saveEdit = async () => {
    if (!editRow) return;
    const v = await editForm.validateFields();
    try {
      await apiPatch(`/admin/upgrade/releases/${editRow.id}`, {
        status: v.status,
        channels: { ...editRow.channels, client_runtime: v.client_runtime },
        requires_base: v.requires_base || null,
        is_recommended: v.is_recommended,
      });
      message.success("已保存（平台覆盖，重新导入不会覆盖这些字段）");
      setEditRow(null);
      void load();
    } catch (e) {
      message.error(String(e));
    }
  };

  return (
    <div>
      <Space style={{ marginBottom: 16 }} wrap>
        <Button icon={<ArrowLeftOutlined />} onClick={() => nav("/settings")}>
          返回系统设置
        </Button>
        {writable ? (
          <Button icon={<ImportOutlined />} onClick={() => setImportOpen(true)}>
            导入版本矩阵 JSON
          </Button>
        ) : null}
        <Button onClick={() => void load()}>刷新</Button>
      </Space>
      <Typography.Title level={4}>固件与版本</Typography.Title>
      <Typography.Paragraph type="secondary">
        版本矩阵来自仓库 <Typography.Text code>docs/releases/VERSION_MATRIX.json</Typography.Text>
        ，导入后可在本页覆盖通道、底包要求与推荐标记。制品文件在
        <Typography.Link onClick={() => nav("/settings/artifacts")}> 升级制品 </Typography.Link>
        页维护。
      </Typography.Paragraph>

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={10}>
          <Card title="升级路径推演" extra={<ThunderboltOutlined />}>
            <Form form={form} layout="vertical" initialValues={{ arch: "amd64", channel: "stable" }}>
              <Form.Item name="from_version" label="当前版本" rules={[{ required: true }]}>
                <Input placeholder="如 2.0.1" />
              </Form.Item>
              <Form.Item name="to_version" label="目标版本" rules={[{ required: true }]}>
                <Input placeholder="如 2.1.0" />
              </Form.Item>
              <Form.Item name="base_version" label="底包版本（可选）">
                <Input placeholder="如 23.05.3" />
              </Form.Item>
              <Form.Item name="arch" label="架构">
                <Select
                  options={[
                    { value: "amd64", label: "amd64" },
                    { value: "arm64", label: "arm64" },
                  ]}
                />
              </Form.Item>
              <Form.Item name="channel" label="通道">
                <Select
                  options={[
                    { value: "stable", label: "stable" },
                    { value: "beta", label: "beta" },
                    { value: "lab", label: "lab" },
                  ]}
                />
              </Form.Item>
              <Button type="primary" loading={planning} onClick={() => void runPlan()}>
                推演
              </Button>
            </Form>

            {plan ? (
              <div style={{ marginTop: 16 }}>
                <Alert
                  type={plan.allowed ? (plan.firmware_required ? "warning" : "success") : "error"}
                  showIcon
                  message={
                    plan.allowed
                      ? `${plan.from_version} → ${plan.to_version} 共 ${plan.steps.length} 步`
                      : "不可直接升级"
                  }
                  description={plan.reason || undefined}
                />
                <Steps
                  style={{ marginTop: 16 }}
                  direction="vertical"
                  size="small"
                  current={plan.steps.length}
                  items={plan.steps.map((s) => ({
                    title: `${s.from_version} → ${s.to_version}`,
                    description: (
                      <Space direction="vertical" size={2}>
                        <Space wrap>
                          <Tag color={MODE_LABEL[s.mode]?.color}>{MODE_LABEL[s.mode]?.text}</Tag>
                          {s.requires_base ? <Tag color="volcano">需底包支持</Tag> : null}
                          {s.artifact_id ? <Tag>制品 #{s.artifact_id}</Tag> : null}
                        </Space>
                        {s.reason ? <Typography.Text type="secondary">{s.reason}</Typography.Text> : null}
                        {s.firmware_download_path ? (
                          <Typography.Text type="secondary">
                            固件镜像：{s.firmware_download_path}
                          </Typography.Text>
                        ) : null}
                      </Space>
                    ),
                  }))}
                />
              </div>
            ) : null}
          </Card>
        </Col>

        <Col xs={24} lg={14}>
          <Card title="版本矩阵" extra={<Typography.Text type="secondary">平台可覆盖</Typography.Text>}>
            <Table
              rowKey="id"
              size="small"
              loading={loading}
              dataSource={releases}
              pagination={{ pageSize: 10 }}
              columns={[
                {
                  title: "版本",
                  dataIndex: "version",
                  render: (v: string, row) => (
                    <Space size={4}>
                      <Typography.Text strong>{v}</Typography.Text>
                      {row.is_recommended ? <Tag color="green">推荐</Tag> : null}
                    </Space>
                  ),
                },
                {
                  title: "状态",
                  dataIndex: "status",
                  render: (s: string) => <Tag color={STATUS_COLOR[s] || "default"}>{s}</Tag>,
                },
                {
                  title: "客户端通道",
                  render: (_, row) =>
                    row.channels?.client_runtime === "ota" ? (
                      <Tag color="green">OTA</Tag>
                    ) : (
                      <Tag color="red">固件</Tag>
                    ),
                },
                { title: "桥接", render: (_, row) => row.upgrade_path?.bridge || "—" },
                { title: "底包要求", dataIndex: "requires_base", render: (v: string | null) => v || "—" },
                {
                  title: "操作",
                  render: (_, row) =>
                    writable ? (
                      <Button
                        type="link"
                        onClick={() => {
                          setEditRow(row);
                          editForm.setFieldsValue({
                            status: row.status,
                            client_runtime: row.channels?.client_runtime || "ota",
                            requires_base: row.requires_base || "",
                            is_recommended: row.is_recommended,
                          });
                        }}
                      >
                        覆盖
                      </Button>
                    ) : null,
                },
              ]}
            />
          </Card>
        </Col>
      </Row>

      <Modal
        title="导入版本矩阵"
        open={importOpen}
        onCancel={() => setImportOpen(false)}
        onOk={() => void doImport()}
        okText="导入"
      >
        <Typography.Paragraph type="secondary">
          选择仓库中的 <Typography.Text code>docs/releases/VERSION_MATRIX.json</Typography.Text>
          ，导入后仅刷新矩阵字段；平台手工覆盖过的行保留覆盖值。
        </Typography.Paragraph>
        <Upload
          beforeUpload={() => false}
          maxCount={1}
          accept=".json"
          fileList={importFile as never[]}
          onChange={({ fileList: fl }) => setImportFile(fl as never[])}
        >
          <Button icon={<CloudDownloadOutlined />}>选择 JSON</Button>
        </Upload>
      </Modal>

      <Modal
        title={`覆盖版本 ${editRow?.version || ""}`}
        open={editRow !== null}
        onCancel={() => setEditRow(null)}
        onOk={() => void saveEdit()}
        okText="保存"
      >
        <Form form={editForm} layout="vertical">
          <Form.Item name="status" label="状态" rules={[{ required: true }]}>
            <Select
              options={[
                { value: "current", label: "current" },
                { value: "supported", label: "supported" },
                { value: "planned", label: "planned" },
                { value: "eol", label: "eol" },
              ]}
            />
          </Form.Item>
          <Form.Item name="client_runtime" label="客户端通道" rules={[{ required: true }]}>
            <Select
              options={[
                { value: "ota", label: "ota（可运行时升级）" },
                { value: "firmware", label: "firmware（需整机刷新）" },
              ]}
            />
          </Form.Item>
          <Form.Item name="requires_base" label="要求最低底包版本">
            <Input placeholder="留空表示无要求，如 23.05.3" />
          </Form.Item>
          <Form.Item name="is_recommended" label="标记为推荐版本" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
        <Descriptions size="small" column={1} labelStyle={{ width: 110 }}>
          <Descriptions.Item label="Git Tag">{editRow?.git_tag || "—"}</Descriptions.Item>
          <Descriptions.Item label="发布日期">{editRow?.released || "—"}</Descriptions.Item>
          <Descriptions.Item label="组件">
            <Typography.Text code style={{ fontSize: 12 }}>
              {JSON.stringify(editRow?.components || {})}
            </Typography.Text>
          </Descriptions.Item>
          <Descriptions.Item label="组件底线">
            <Typography.Text code style={{ fontSize: 12 }}>
              {JSON.stringify(editRow?.floors || {})}
            </Typography.Text>
          </Descriptions.Item>
        </Descriptions>
      </Modal>
    </div>
  );
}
