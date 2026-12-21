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
  Tabs,
  Tag,
  Typography,
  Upload,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  ArrowLeftOutlined,
  CloudDownloadOutlined,
  DownloadOutlined,
  ImportOutlined,
  InboxOutlined,
  ThunderboltOutlined,
  UploadOutlined,
} from "@ant-design/icons";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { apiDownload, apiDelete, apiGet, apiPatch, apiPost } from "../api/client";
import { getToken, getUser } from "../api/auth";
import { canWrite, permissionsFromUser } from "../utils/permissions";
import { formatApiTime } from "../utils/datetime";
import { ColumnSettings } from "../components/ColumnSettings";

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

type Artifact = {
  id: number;
  version: string;
  arch: string;
  filename: string;
  sha256: string;
  size_bytes: number;
  kind: string;
  product_version: string | null;
  release_tag: string | null;
  channel: string;
  requires_base: string | null;
  notes: string | null;
  is_enabled: boolean;
  created_by: string;
  created_at: string;
};

type ArtifactMeta = { storage_dir: string; max_size_bytes: number };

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
  archived: "default",
};

function formatBytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

const ARTIFACT_COLUMNS = [
  { key: "version", label: "版本" },
  { key: "kind", label: "类型" },
  { key: "productVersion", label: "产品版本" },
  { key: "channel", label: "通道" },
  { key: "requiresBase", label: "底包要求" },
  { key: "arch", label: "架构" },
  { key: "filename", label: "文件名" },
  { key: "notes", label: "备注" },
  { key: "size", label: "大小" },
  { key: "sha256", label: "SHA256" },
  { key: "status", label: "状态" },
  { key: "createdBy", label: "上传人" },
  { key: "createdAt", label: "上传时间" },
  { key: "ops", label: "操作" },
];
const ARTIFACT_KEYS = ARTIFACT_COLUMNS.map((c) => c.key);
const ARTIFACT_STORAGE = "gfc_artifacts_visible_columns";

const RELEASE_COLUMNS = [
  { key: "version", label: "版本" },
  { key: "status", label: "状态" },
  { key: "channel", label: "客户端通道" },
  { key: "bridge", label: "桥接" },
  { key: "requiresBase", label: "底包要求" },
  { key: "coverage", label: "制品覆盖" },
  { key: "released", label: "发布日期" },
  { key: "ops", label: "操作" },
];
const RELEASE_KEYS = RELEASE_COLUMNS.map((c) => c.key);
const RELEASE_STORAGE = "gfc_releases_visible_columns";

function useVisibleCols(storageKey: string, allKeys: string[]) {
  const [cols, setCols] = useState<string[]>(() => {
    try {
      const raw = localStorage.getItem(storageKey);
      if (raw) {
        const saved = (JSON.parse(raw) as string[]).filter((k) => allKeys.includes(k));
        if (saved.length > 0) return saved;
      }
    } catch {
      /* defaults */
    }
    return allKeys;
  });
  useEffect(() => {
    localStorage.setItem(storageKey, JSON.stringify(cols));
  }, [storageKey, cols]);
  return [cols, setCols] as const;
}

export function SettingsUpgradePage() {
  const nav = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const writable = canWrite(getUser());
  const perms = permissionsFromUser(getUser());
  const tab = searchParams.get("tab") || "plan";
  const setTab = (key: string) => setSearchParams({ tab: key }, { replace: true });

  const [releases, setReleases] = useState<Release[]>([]);
  const [releaseLoading, setReleaseLoading] = useState(false);
  const [artifacts, setArtifacts] = useState<Artifact[]>([]);
  const [artifactLoading, setArtifactLoading] = useState(false);
  const [meta, setMeta] = useState<ArtifactMeta | null>(null);

  const loadReleases = useCallback(async () => {
    setReleaseLoading(true);
    try {
      setReleases(await apiGet<Release[]>("/admin/upgrade/releases"));
    } catch (e) {
      message.error(String(e));
    } finally {
      setReleaseLoading(false);
    }
  }, []);

  const loadArtifacts = useCallback(async () => {
    setArtifactLoading(true);
    try {
      const [rows, m] = await Promise.all([
        apiGet<Artifact[]>("/admin/artifacts"),
        apiGet<ArtifactMeta>("/admin/artifacts/meta").catch(() => null),
      ]);
      setArtifacts(rows);
      if (m) setMeta(m);
    } catch (e) {
      message.error(String(e));
    } finally {
      setArtifactLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadReleases();
    void loadArtifacts();
  }, [loadReleases, loadArtifacts]);

  const coveredVersions = useMemo(() => {
    const set = new Set<string>();
    artifacts.forEach((a) => {
      if (a.is_enabled && (a.kind || "runtime") === "runtime") {
        set.add(a.product_version || a.version);
      }
    });
    return set;
  }, [artifacts]);

  return (
    <div>
      <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16, gap: 16 }}>
        <div>
          <Space style={{ marginBottom: 4 }}>
            <Button size="small" icon={<ArrowLeftOutlined />} onClick={() => nav("/settings")}>
              返回系统设置
            </Button>
          </Space>
          <Typography.Title level={4} style={{ margin: 0 }}>
            升级与固件
          </Typography.Title>
          <Typography.Text type="secondary">
            版本矩阵、升级路径推演与制品库统一维护：矩阵定义规则，制品提供文件，推演判断设备能否直接 OTA。
          </Typography.Text>
        </div>
        <Space wrap>
          <Button onClick={() => void Promise.all([loadReleases(), loadArtifacts()])}>刷新</Button>
        </Space>
      </div>

      <Card>
        <Tabs
          activeKey={tab}
          onChange={setTab}
          items={[
            {
              key: "plan",
              label: "升级路径推演",
              children: (
                <PlanPanel
                  releases={releases}
                  onGoArtifacts={() => setTab("artifacts")}
                />
              ),
            },
            {
              key: "matrix",
              label: "版本矩阵",
              children: (
                <MatrixPanel
                  releases={releases}
                  loading={releaseLoading}
                  covered={coveredVersions}
                  writable={writable}
                  onReload={loadReleases}
                  onUpload={(version) => {
                    setTab("artifacts");
                    setPrefillVersion(version);
                  }}
                />
              ),
            },
            {
              key: "artifacts",
              label: "制品库",
              children: (
                <ArtifactsPanel
                  artifacts={artifacts}
                  loading={artifactLoading}
                  meta={meta}
                  writable={writable}
                  canDelete={perms.canDeleteStructural}
                  onReload={loadArtifacts}
                />
              ),
            },
          ]}
        />
      </Card>
    </div>
  );
}

// 通过模块级变量把「矩阵跳制品库」的预填版本传给面板，避免额外提升状态层级
let _prefillVersion: string | null = null;
function setPrefillVersion(v: string | null) {
  _prefillVersion = v;
}

function PlanPanel({ releases, onGoArtifacts }: { releases: Release[]; onGoArtifacts: () => void }) {
  const [form] = Form.useForm();
  const [plan, setPlan] = useState<Plan | null>(null);
  const [planning, setPlanning] = useState(false);

  const runPlan = async () => {
    const v = await form.validateFields();
    setPlanning(true);
    try {
      const qs = new URLSearchParams({ from_version: v.from_version, to_version: v.to_version });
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

  return (
    <Row gutter={[16, 16]}>
      <Col xs={24} lg={10}>
        <Card size="small" title="升级路径推演" extra={<ThunderboltOutlined />}>
          <Form form={form} layout="vertical" initialValues={{ arch: "amd64", channel: "stable" }}>
            <Form.Item name="from_version" label="当前版本" rules={[{ required: true }]}>
              <Input placeholder="如 2.0.1" />
            </Form.Item>
            <Form.Item name="to_version" label="目标版本" rules={[{ required: true }]}>
              <Input placeholder="如 2.1.0 或最新推荐版本" />
            </Form.Item>
            <Form.Item name="base_version" label="底包版本（可选）">
              <Input placeholder="如 23.05.3" />
            </Form.Item>
            <Space style={{ display: "flex" }} align="start">
              <Form.Item name="arch" label="架构">
                <Select
                  style={{ width: 110 }}
                  options={[
                    { value: "amd64", label: "amd64" },
                    { value: "arm64", label: "arm64" },
                  ]}
                />
              </Form.Item>
              <Form.Item name="channel" label="通道">
                <Select
                  style={{ width: 110 }}
                  options={[
                    { value: "stable", label: "stable" },
                    { value: "beta", label: "beta" },
                    { value: "lab", label: "lab" },
                  ]}
                />
              </Form.Item>
            </Space>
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
                action={
                  plan.steps.some((s) => s.mode === "manual") ? (
                    <Button size="small" onClick={onGoArtifacts}>
                      去补制品
                    </Button>
                  ) : undefined
                }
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
        <Card size="small" title="版本矩阵速览">
          <Table
            rowKey="id"
            size="small"
            pagination={false}
            dataSource={releases.filter((r) => r.is_recommended || r.status === "current").slice(0, 6)}
            columns={[
              {
                title: "版本",
                dataIndex: "version",
                render: (v: string, r) => (
                  <Space size={4}>
                    <Typography.Text strong>{v}</Typography.Text>
                    {r.is_recommended ? <Tag color="green">推荐</Tag> : null}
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
                render: (_, r) =>
                  r.channels?.client_runtime === "ota" ? (
                    <Tag color="green">OTA</Tag>
                  ) : (
                    <Tag color="red">固件</Tag>
                  ),
              },
              { title: "底包要求", dataIndex: "requires_base", render: (v) => v || "—" },
            ]}
          />
        </Card>
      </Col>
    </Row>
  );
}

function MatrixPanel({
  releases,
  loading,
  covered,
  writable,
  onReload,
  onUpload,
}: {
  releases: Release[];
  loading: boolean;
  covered: Set<string>;
  writable: boolean;
  onReload: () => Promise<void>;
  onUpload: (version: string) => void;
}) {
  const [cols, setCols] = useVisibleCols(RELEASE_STORAGE, RELEASE_KEYS);
  const [q, setQ] = useState("");
  const [statusFilter, setStatusFilter] = useState<string | null>(null);
  const [showArchived, setShowArchived] = useState(false);
  const [editRow, setEditRow] = useState<Release | null>(null);
  const [editForm] = Form.useForm();
  const [importOpen, setImportOpen] = useState(false);
  const [importFile, setImportFile] = useState<{ originFileObj?: File; name: string }[]>([]);

  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase();
    return releases.filter((r) => {
      // 显式按状态筛选时，尊重筛选（含 archived 人工审核视图）；否则默认隐藏归档版本。
      if (statusFilter) {
        if (r.status !== statusFilter) return false;
      } else if (!showArchived && r.status === "archived") {
        return false;
      }
      if (!kw) return true;
      return (
        r.version.toLowerCase().includes(kw) ||
        (r.git_tag ?? "").toLowerCase().includes(kw) ||
        (r.requires_base ?? "").toLowerCase().includes(kw)
      );
    });
  }, [releases, q, statusFilter, showArchived]);

  const archivedCount = releases.filter((r) => r.status === "archived").length;

  const doImport = async () => {
    const file = importFile[0]?.originFileObj;
    if (!file) {
      message.warning("请选择 VERSION_MATRIX.json");
      return;
    }
    try {
      const data = JSON.parse(await file.text());
      const res = await apiPost<{ imported: number }>("/admin/upgrade/releases/import", data);
      message.success(`已导入 ${res.imported} 个版本`);
      setImportOpen(false);
      setImportFile([]);
      await onReload();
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
      message.success("已保存（平台覆盖不会被重新导入覆盖）");
      setEditRow(null);
      await onReload();
    } catch (e) {
      message.error(String(e));
    }
  };

  const columns: ColumnsType<Release> = [
    {
      title: "版本",
      dataIndex: "version",
      width: 140,
      render: (v: string, r) => (
        <Space size={4}>
          <Typography.Text strong>{v}</Typography.Text>
          {r.is_recommended ? <Tag color="green">推荐</Tag> : null}
        </Space>
      ),
    },
    {
      title: "状态",
      dataIndex: "status",
      width: 100,
      render: (s: string) => <Tag color={STATUS_COLOR[s] || "default"}>{s}</Tag>,
    },
    {
      title: "客户端通道",
      width: 110,
      render: (_, r) =>
        r.channels?.client_runtime === "ota" ? (
          <Tag color="green">OTA</Tag>
        ) : (
          <Tag color="red">固件</Tag>
        ),
    },
    { title: "桥接", width: 110, render: (_, r) => r.upgrade_path?.bridge || "—" },
    { title: "底包要求", dataIndex: "requires_base", width: 120, render: (v) => v || "—" },
    {
      title: "制品覆盖",
      width: 140,
      render: (_, r) => {
        if (r.channels?.client_runtime !== "ota") return <Tag>固件</Tag>;
        return covered.has(r.version) ? (
          <Tag color="green">已上传</Tag>
        ) : (
          <Button size="small" type="link" onClick={() => onUpload(r.version)}>
            缺制品，去上传
          </Button>
        );
      },
    },
    { title: "发布日期", dataIndex: "released", width: 120, render: (v) => v || "—" },
    {
      title: "操作",
      width: 80,
      render: (_, r) =>
        writable ? (
          <Button
            type="link"
            onClick={() => {
              setEditRow(r);
              editForm.setFieldsValue({
                status: r.status,
                client_runtime: r.channels?.client_runtime || "ota",
                requires_base: r.requires_base || "",
                is_recommended: r.is_recommended,
              });
            }}
          >
            覆盖
          </Button>
        ) : null,
    },
  ];
  const byKey: Record<string, ColumnsType<Release>[number]> = {
    version: columns[0],
    status: columns[1],
    channel: columns[2],
    bridge: columns[3],
    requiresBase: columns[4],
    coverage: columns[5],
    released: columns[6],
    ops: columns[7],
  };
  const visible = RELEASE_KEYS.filter(
    (k) => cols.includes(k) || k === "version" || k === "ops"
  ).map((k) => byKey[k]);

  return (
    <div>
      <Space wrap style={{ marginBottom: 12 }}>
        <ColumnSettings
          columns={RELEASE_COLUMNS}
          value={cols}
          onChange={setCols}
          onReset={() => setCols(RELEASE_KEYS)}
        />
        <Input.Search
          allowClear
          placeholder="搜索版本 / Tag / 底包"
          style={{ width: 240 }}
          onChange={(e) => setQ(e.target.value)}
        />
        <Select
          allowClear
          placeholder="状态"
          style={{ width: 120 }}
          value={statusFilter}
          onChange={(v) => setStatusFilter(v ?? null)}
          options={[
            { value: "current", label: "current" },
            { value: "supported", label: "supported" },
            { value: "planned", label: "planned" },
            { value: "eol", label: "eol" },
            { value: "archived", label: "archived（归档）" },
          ]}
        />
        <Switch
          checked={showArchived}
          onChange={setShowArchived}
          checkedChildren="显示归档"
          unCheckedChildren="隐藏归档"
        />
        <Typography.Text type="secondary">
          匹配 {filtered.length} / {releases.length}
          {archivedCount > 0 ? `（已归档 ${archivedCount} 个，默认隐藏）` : ""}
        </Typography.Text>
        {writable ? (
          <Button icon={<ImportOutlined />} onClick={() => setImportOpen(true)}>
            导入版本矩阵
          </Button>
        ) : null}
      </Space>
      <Table
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={filtered}
        columns={visible}
        scroll={{ x: "max-content" }}
        pagination={{ pageSize: 10, showTotal: (t) => `共 ${t} 个版本` }}
      />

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
        width={560}
      >
        <Form form={editForm} layout="vertical">
          <Form.Item name="status" label="状态" rules={[{ required: true }]}>
            <Select
              options={[
                { value: "current", label: "current" },
                { value: "supported", label: "supported" },
                { value: "planned", label: "planned" },
                { value: "eol", label: "eol" },
                {
                  value: "archived",
                  label: "archived（归档：不占主列表、不作为 OTA 目标）",
                },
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
            <pre style={{ margin: 0, whiteSpace: "pre-wrap", fontSize: 12 }}>
              {JSON.stringify(editRow?.components || {}, null, 2)}
            </pre>
          </Descriptions.Item>
          <Descriptions.Item label="组件底线">
            <pre style={{ margin: 0, whiteSpace: "pre-wrap", fontSize: 12 }}>
              {JSON.stringify(editRow?.floors || {}, null, 2)}
            </pre>
          </Descriptions.Item>
        </Descriptions>
      </Modal>
    </div>
  );
}

function ArtifactsPanel({
  artifacts,
  loading,
  meta,
  writable,
  canDelete,
  onReload,
}: {
  artifacts: Artifact[];
  loading: boolean;
  meta: ArtifactMeta | null;
  writable: boolean;
  canDelete: boolean;
  onReload: () => Promise<void>;
}) {
  const [cols, setCols] = useVisibleCols(ARTIFACT_STORAGE, ARTIFACT_KEYS);
  const [q, setQ] = useState("");
  const [kindFilter, setKindFilter] = useState<string | null>(null);
  const [channelFilter, setChannelFilter] = useState<string | null>(null);
  const [selected, setSelected] = useState<number[]>([]);
  const [batchRunning, setBatchRunning] = useState(false);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [form] = Form.useForm();
  const [fileList, setFileList] = useState<{ originFileObj?: File; name: string }[]>([]);

  useEffect(() => {
    if (_prefillVersion) {
      setUploadOpen(true);
      form.setFieldsValue({ product_version: _prefillVersion });
      _prefillVersion = null;
    }
  }, [form]);

  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase();
    return artifacts.filter((a) => {
      if (kindFilter && (a.kind || "runtime") !== kindFilter) return false;
      if (channelFilter && a.channel !== channelFilter) return false;
      if (!kw) return true;
      return (
        a.version.toLowerCase().includes(kw) ||
        (a.product_version ?? "").toLowerCase().includes(kw) ||
        a.filename.toLowerCase().includes(kw) ||
        (a.notes ?? "").toLowerCase().includes(kw) ||
        a.sha256.toLowerCase().includes(kw)
      );
    });
  }, [artifacts, q, kindFilter, channelFilter]);

  const stats = useMemo(() => {
    const enabled = artifacts.filter((a) => a.is_enabled).length;
    const bytes = artifacts.reduce((s, a) => s + (a.size_bytes || 0), 0);
    return { total: artifacts.length, enabled, disabled: artifacts.length - enabled, bytes };
  }, [artifacts]);

  const doUpload = async () => {
    const v = await form.validateFields();
    const file = fileList[0]?.originFileObj;
    if (!file) {
      message.warning("请选择制品文件");
      return;
    }
    if (meta?.max_size_bytes && file.size > meta.max_size_bytes) {
      message.warning(`文件超过上限（最大 ${formatBytes(meta.max_size_bytes)}）`);
      return;
    }
    setUploading(true);
    try {
      const fd = new FormData();
      fd.append("file", file);
      fd.append("version", v.version);
      fd.append("arch", v.arch);
      fd.append("kind", v.kind || "runtime");
      fd.append("channel", v.channel || "stable");
      if (v.product_version) fd.append("product_version", v.product_version);
      if (v.release_tag) fd.append("release_tag", v.release_tag);
      if (v.requires_base) fd.append("requires_base", v.requires_base);
      if (v.notes) fd.append("notes", v.notes);
      const token = getToken();
      const res = await fetch("/api/admin/artifacts", {
        method: "POST",
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        body: fd,
      });
      if (!res.ok) {
        const t = await res.text();
        throw new Error(t || res.statusText);
      }
      message.success("制品已上传");
      setUploadOpen(false);
      form.resetFields();
      setFileList([]);
      await onReload();
    } catch (e) {
      message.error(String(e));
    } finally {
      setUploading(false);
    }
  };

  const batch = async (action: "enable" | "disable" | "delete") => {
    setBatchRunning(true);
    try {
      const res = await apiPost<{ done: number; errors: { id: number; message: string }[] }>(
        "/admin/artifacts/batch",
        { action, ids: selected }
      );
      if (res.errors.length > 0) {
        message.warning(`完成 ${res.done} 项，${res.errors.length} 项失败`);
      } else {
        message.success(`已完成 ${res.done} 项`);
      }
      setSelected([]);
      await onReload();
    } catch (e) {
      message.error(String(e));
    } finally {
      setBatchRunning(false);
    }
  };

  const columns: ColumnsType<Artifact> = [
    { title: "版本", dataIndex: "version", width: 140 },
    {
      title: "类型",
      dataIndex: "kind",
      width: 110,
      render: (k: string) => (
        <Tag color={k === "firmware" ? "red" : k === "base" ? "gold" : "blue"}>
          {k === "firmware" ? "固件镜像" : k === "base" ? "底包" : "Runtime"}
        </Tag>
      ),
    },
    {
      title: "产品版本",
      dataIndex: "product_version",
      width: 120,
      render: (v: string | null, row) => (v ? `${v}${row.release_tag ? `-${row.release_tag}` : ""}` : "—"),
    },
    { title: "通道", dataIndex: "channel", width: 90, render: (c: string) => <Tag>{c}</Tag> },
    { title: "底包要求", dataIndex: "requires_base", width: 110, render: (v) => v || "—" },
    { title: "架构", dataIndex: "arch", width: 90, render: (a: string) => <Tag>{a}</Tag> },
    { title: "文件名", dataIndex: "filename", ellipsis: true },
    {
      title: "备注",
      dataIndex: "notes",
      width: 240,
      ellipsis: true,
      render: (v: string | null) =>
        v ? <Typography.Text type="secondary">{v}</Typography.Text> : "—",
    },
    { title: "大小", dataIndex: "size_bytes", width: 90, render: (n: number) => formatBytes(n || 0) },
    {
      title: "SHA256",
      dataIndex: "sha256",
      width: 150,
      render: (s: string) => (
        <Typography.Text code copyable={{ text: s }}>
          {s.slice(0, 12)}…
        </Typography.Text>
      ),
    },
    {
      title: "状态",
      dataIndex: "is_enabled",
      width: 80,
      render: (v: boolean, row) =>
        writable ? (
          <Switch
            checked={v}
            size="small"
            onChange={async (checked) => {
              try {
                await apiPatch(`/admin/artifacts/${row.id}`, { is_enabled: checked });
                message.success(checked ? "已启用" : "已停用");
                await onReload();
              } catch (e) {
                message.error(String(e));
              }
            }}
          />
        ) : (
          <Tag color={v ? "green" : "default"}>{v ? "启用" : "停用"}</Tag>
        ),
    },
    { title: "上传人", dataIndex: "created_by", width: 100 },
    {
      title: "上传时间",
      dataIndex: "created_at",
      width: 170,
      render: (t: string) => formatApiTime(t),
    },
    {
      title: "操作",
      width: 130,
      render: (_, row) => (
        <Space>
          <Button
            type="link"
            size="small"
            icon={<DownloadOutlined />}
            onClick={() =>
              void apiDownload(
                `/admin/artifacts/${row.id}/download`,
                row.filename
              ).catch((e) => message.error(String(e)))
            }
          />
          {canDelete ? (
            <Button
              type="link"
              size="small"
              danger
              onClick={() => {
                Modal.confirm({
                  title: `删除制品 ${row.version}/${row.arch}？`,
                  content: "删除后设备将无法再下载该版本。",
                  okText: "删除",
                  okButtonProps: { danger: true },
                  onOk: async () => {
                    await apiDelete(`/admin/artifacts/${row.id}`);
                    message.success("已删除");
                    await onReload();
                  },
                });
              }}
            >
              删除
            </Button>
          ) : null}
        </Space>
      ),
    },
  ];
  const byKey: Record<string, ColumnsType<Artifact>[number]> = {
    version: columns[0],
    kind: columns[1],
    productVersion: columns[2],
    channel: columns[3],
    requiresBase: columns[4],
    arch: columns[5],
    filename: columns[6],
    notes: columns[7],
    size: columns[8],
    sha256: columns[9],
    status: columns[10],
    createdBy: columns[11],
    createdAt: columns[12],
    ops: columns[13],
  };
  const visible = ARTIFACT_KEYS.filter(
    (k) => cols.includes(k) || k === "version" || k === "ops"
  ).map((k) => byKey[k]);

  return (
    <div>
      <Space size={16} style={{ marginBottom: 12 }} wrap>
        <Tag>总数 {stats.total}</Tag>
        <Tag color="green">启用 {stats.enabled}</Tag>
        <Tag>停用 {stats.disabled}</Tag>
        <Tag color="blue">占用 {formatBytes(stats.bytes)}</Tag>
        {meta?.storage_dir ? (
          <Typography.Text type="secondary">存放目录：{meta.storage_dir}</Typography.Text>
        ) : null}
      </Space>

      <Space wrap style={{ marginBottom: 12 }}>
        <ColumnSettings
          columns={ARTIFACT_COLUMNS}
          value={cols}
          onChange={setCols}
          onReset={() => setCols(ARTIFACT_KEYS)}
        />
        <Input.Search
          allowClear
          placeholder="搜索版本 / 产品版本 / 文件名 / 备注 / SHA256"
          style={{ width: 280 }}
          onChange={(e) => setQ(e.target.value)}
        />
        <Select
          allowClear
          placeholder="类型"
          style={{ width: 130 }}
          value={kindFilter}
          onChange={(v) => setKindFilter(v ?? null)}
          options={[
            { value: "runtime", label: "Runtime" },
            { value: "firmware", label: "固件镜像" },
            { value: "base", label: "底包" },
          ]}
        />
        <Select
          allowClear
          placeholder="通道"
          style={{ width: 110 }}
          value={channelFilter}
          onChange={(v) => setChannelFilter(v ?? null)}
          options={[
            { value: "stable", label: "stable" },
            { value: "beta", label: "beta" },
            { value: "lab", label: "lab" },
          ]}
        />
        <Typography.Text type="secondary">
          匹配 {filtered.length} / {artifacts.length}
        </Typography.Text>
        {writable ? (
          <Button type="primary" icon={<UploadOutlined />} onClick={() => setUploadOpen(true)}>
            上传制品
          </Button>
        ) : null}
      </Space>

      {selected.length > 0 ? (
        <Space style={{ marginBottom: 12 }}>
          <Typography.Text strong>已选 {selected.length} 项</Typography.Text>
          <Button size="small" loading={batchRunning} onClick={() => void batch("enable")}>
            批量启用
          </Button>
          <Button size="small" loading={batchRunning} onClick={() => void batch("disable")}>
            批量停用
          </Button>
          {canDelete ? (
            <Button
              size="small"
              danger
              loading={batchRunning}
              onClick={() =>
                Modal.confirm({
                  title: `批量删除 ${selected.length} 个制品？`,
                  content: "删除后设备将无法再下载这些版本，文件也会从磁盘移除。",
                  okText: "删除",
                  okButtonProps: { danger: true },
                  onOk: () => batch("delete"),
                })
              }
            >
              批量删除
            </Button>
          ) : null}
          <Button size="small" type="link" onClick={() => setSelected([])}>
            取消选择
          </Button>
        </Space>
      ) : null}

      <Table
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={filtered}
        columns={visible}
        scroll={{ x: "max-content" }}
        rowSelection={
          writable
            ? {
                selectedRowKeys: selected,
                onChange: (keys) => setSelected(keys as number[]),
              }
            : undefined
        }
        pagination={{ pageSize: 10, showTotal: (t) => `共 ${t} 个制品` }}
      />

      <Modal
        title="上传制品"
        open={uploadOpen}
        onCancel={() => setUploadOpen(false)}
        onOk={() => void doUpload()}
        confirmLoading={uploading}
        okText="上传"
        width={640}
      >
        <Form
          form={form}
          layout="vertical"
          initialValues={{ arch: "amd64", kind: "runtime", channel: "stable" }}
        >
          <Form.Item label="存放目录">
            <Input value={meta?.storage_dir || "（加载中…）"} readOnly disabled />
          </Form.Item>
          <Form.Item label="文件" required>
            <Upload.Dragger
              beforeUpload={() => false}
              maxCount={1}
              accept=".gz,.tgz,.img,.img.gz,.bin"
              fileList={fileList as never[]}
              onChange={({ fileList: fl }) => setFileList(fl as never[])}
            >
              <p style={{ fontSize: 28, margin: 0 }}>
                <InboxOutlined />
              </p>
              <p style={{ margin: "8px 0 0" }}>点击或拖拽文件到此（runtime 仅支持 .tar.gz/.tgz）</p>
            </Upload.Dragger>
          </Form.Item>
          <Space style={{ display: "flex" }} align="start" wrap>
            <Form.Item name="version" label="构建版本" rules={[{ required: true }]}>
              <Input placeholder="如 git short hash" style={{ width: 150 }} />
            </Form.Item>
            <Form.Item name="product_version" label="产品版本">
              <Input placeholder="如 2.1.0" style={{ width: 130 }} />
            </Form.Item>
            <Form.Item name="release_tag" label="发布号">
              <Input placeholder="如 r1" style={{ width: 100 }} />
            </Form.Item>
            <Form.Item name="arch" label="架构" rules={[{ required: true }]}>
              <Select
                style={{ width: 140 }}
                options={[
                  { value: "amd64", label: "amd64" },
                  { value: "arm64", label: "arm64" },
                ]}
              />
            </Form.Item>
          </Space>
          <Space style={{ display: "flex" }} align="start" wrap>
            <Form.Item name="kind" label="类型" rules={[{ required: true }]}>
              <Select
                style={{ width: 190 }}
                options={[
                  { value: "runtime", label: "Runtime（可 OTA）" },
                  { value: "firmware", label: "固件镜像" },
                  { value: "base", label: "底包 / 依赖包" },
                ]}
              />
            </Form.Item>
            <Form.Item name="channel" label="通道">
              <Select
                style={{ width: 110 }}
                options={[
                  { value: "stable", label: "stable" },
                  { value: "beta", label: "beta" },
                  { value: "lab", label: "lab" },
                ]}
              />
            </Form.Item>
            <Form.Item name="requires_base" label="最低底包">
              <Input placeholder="如 23.05.3" style={{ width: 130 }} />
            </Form.Item>
          </Space>
          <Form.Item name="notes" label="备注">
            <Input.TextArea rows={2} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
