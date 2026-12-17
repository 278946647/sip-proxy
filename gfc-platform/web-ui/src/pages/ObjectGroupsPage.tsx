import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  Modal,
  Radio,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  Upload,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  DownloadOutlined,
  InboxOutlined,
  PlusOutlined,
  UploadOutlined,
} from "@ant-design/icons";
import { useEffect, useMemo, useState } from "react";
import { apiDelete, apiDownload, apiGet, apiPost, apiPut } from "../api/client";
import { getUser } from "../api/auth";
import { canWrite } from "../utils/permissions";
import { formatApiTime } from "../utils/datetime";
import { ColumnSettings } from "../components/ColumnSettings";

const GROUP_TYPES: { value: string; label: string; color: string; hint: string }[] = [
  { value: "ip", label: "IP/网段", color: "blue", hint: "每行一条 CIDR 或 IP，如 192.168.0.0/16" },
  { value: "domain", label: "域名", color: "cyan", hint: "每行一条域名，如 www.google.com 或 *.github.com" },
  { value: "app", label: "应用条目", color: "purple", hint: "每行 JSON 对象: {\"type\":\"domain\",\"value\":\"...\"} 或 {\"type\":\"ip\",\"value\":\"...\"}" },
  { value: "geosite", label: "GeoSite", color: "orange", hint: "盒子本地解析，items 留空或写 geosite 标签名" },
  { value: "geoip", label: "GeoIP", color: "gold", hint: "盒子本地解析，items 留空或写国家代码如 CN, US" },
];

interface ObjectGroup {
  id: number;
  name: string;
  group_type: string;
  description: string | null;
  items: unknown[];
  version: number;
  is_enabled: boolean;
  created_at: string | null;
  updated_at: string | null;
  ref_count?: number;
  ref_clients?: string[];
}

type ImportResult = {
  created: number;
  updated: number;
  skipped: number;
  errors: { line: number; name?: string; message: string }[];
  dry_run?: boolean;
};

const COLUMN_STORAGE_KEY = "gfc_objects_visible_columns";
const COLUMN_OPTIONS = [
  { key: "id", label: "#" },
  { key: "name", label: "名称" },
  { key: "type", label: "类型" },
  { key: "count", label: "条目数" },
  { key: "preview", label: "内容预览" },
  { key: "version", label: "版本" },
  { key: "enabled", label: "启用" },
  { key: "refs", label: "订阅数" },
  { key: "description", label: "描述" },
  { key: "updated", label: "更新时间" },
  { key: "actions", label: "操作" },
];
const ALL_COLUMN_KEYS = COLUMN_OPTIONS.map((c) => c.key);

function groupTypeMeta(t: string) {
  return GROUP_TYPES.find((g) => g.value === t) ?? { value: t, label: t, color: "default", hint: "" };
}

function parseItemsInput(text: string, groupType: string): unknown[] {
  const lines = text
    .split("\n")
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
  if (groupType === "app") {
    const out: unknown[] = [];
    for (const line of lines) {
      // 优先尝试 JSON 对象
      if (line.startsWith("{") || line.startsWith("[")) {
        try {
          out.push(JSON.parse(line));
          continue;
        } catch {
          /* fallback */
        }
      }
      // 简化格式: "domain:xxx" 或 "ip:xxx"
      const colon = line.indexOf(":");
      if (colon > 0) {
        const t = line.slice(0, colon).trim();
        const v = line.slice(colon + 1).trim();
        if ((t === "domain" || t === "ip") && v) {
          out.push({ type: t, value: v });
          continue;
        }
      }
      // 默认按 domain 处理
      out.push({ type: "domain", value: line });
    }
    return out;
  }
  // ip / domain / geosite / geoip → 纯字符串数组
  return lines;
}

function formatItemsPreview(items: unknown[], groupType: string): string {
  if (!items || items.length === 0) return "(空)";
  const head = items.slice(0, 3);
  const tail = items.length > 3 ? ` ... (+${items.length - 3})` : "";
  const render = (x: unknown) => {
    if (typeof x === "string") return x;
    try {
      return JSON.stringify(x);
    } catch {
      return String(x);
    }
  };
  void groupType;
  return head.map(render).join(", ") + tail + `  (共 ${items.length} 条)`;
}

export function ObjectGroupsPage() {
  const [rows, setRows] = useState<ObjectGroup[]>([]);
  const [loading, setLoading] = useState(false);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<ObjectGroup | null>(null);
  const [form] = Form.useForm();
  const [itemsText, setItemsText] = useState("");
  const writable = canWrite(getUser());

  const [q, setQ] = useState("");
  const [typeFilter, setTypeFilter] = useState<string | null>(null);
  const [statusFilter, setStatusFilter] = useState<"all" | "enabled" | "disabled">("all");
  const [visibleCols, setVisibleCols] = useState<string[]>(() => {
    try {
      const raw = localStorage.getItem(COLUMN_STORAGE_KEY);
      if (raw) {
        const saved = (JSON.parse(raw) as string[]).filter((k) => ALL_COLUMN_KEYS.includes(k));
        if (saved.length > 0) return saved;
      }
    } catch {
      /* use defaults */
    }
    return ALL_COLUMN_KEYS;
  });

  const [importOpen, setImportOpen] = useState(false);
  const [importText, setImportText] = useState("");
  const [importFileName, setImportFileName] = useState("");
  const [importDup, setImportDup] = useState<"skip" | "overwrite">("skip");
  const [importing, setImporting] = useState(false);
  const [importResult, setImportResult] = useState<ImportResult | null>(null);
  const [selectedKeys, setSelectedKeys] = useState<number[]>([]);
  const [batchRunning, setBatchRunning] = useState(false);

  useEffect(() => {
    localStorage.setItem(COLUMN_STORAGE_KEY, JSON.stringify(visibleCols));
  }, [visibleCols]);

  const load = async () => {
    setLoading(true);
    try {
      const data = await apiGet<ObjectGroup[]>("/admin/objects/groups?include_disabled=true");
      setRows([...data].sort((a, b) => a.id - b.id));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load().catch((e) => message.error(String(e)));
  }, []);

  const stats = useMemo(() => {
    const enabled = rows.filter((r) => r.is_enabled).length;
    return { total: rows.length, enabled, disabled: rows.length - enabled };
  }, [rows]);

  const filtered = useMemo(() => {
    const kw = q.trim().toLowerCase();
    return rows.filter((r) => {
      if (typeFilter && r.group_type !== typeFilter) return false;
      if (statusFilter === "enabled" && !r.is_enabled) return false;
      if (statusFilter === "disabled" && r.is_enabled) return false;
      if (!kw) return true;
      const haystack = [
        r.name,
        r.description ?? "",
        (r.items ?? [])
          .map((x) => (typeof x === "string" ? x : JSON.stringify(x)))
          .join(" "),
      ]
        .join(" ")
        .toLowerCase();
      return haystack.includes(kw);
    });
  }, [rows, q, typeFilter, statusFilter]);

  const submit = async () => {
    try {
      const v = await form.validateFields();
      const items = parseItemsInput(itemsText, v.group_type);
      const body = {
        name: v.name as string,
        group_type: v.group_type as string,
        description: (v.description as string) || null,
        items,
        is_enabled: v.is_enabled !== false,
      };
      if (editing) {
        await apiPut(`/admin/objects/groups/${editing.id}`, body);
        message.success("已更新");
      } else {
        await apiPost("/admin/objects/groups", body);
        message.success("已创建");
      }
      setOpen(false);
      setEditing(null);
      form.resetFields();
      setItemsText("");
      await load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const download = async (path: string, filename: string) => {
    try {
      await apiDownload(path, filename);
    } catch (e) {
      message.error(String(e));
    }
  };

  const runImport = async (dryRun: boolean) => {
    if (!importText.trim()) {
      message.warning("请先选择 CSV 文件或粘贴 CSV 内容");
      return;
    }
    setImporting(true);
    setImportResult(null);
    try {
      const res = await apiPost<ImportResult>(
        `/admin/objects/groups/import?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        { csv_text: importText, duplicate: importDup, dry_run: dryRun }
      );
      setImportResult(res);
      if (dryRun) {
        if (res.errors.length === 0) {
          message.success("预校验通过，可开始导入");
        } else {
          message.warning(`预校验发现 ${res.errors.length} 行问题`);
        }
      } else {
        if (res.errors.length === 0) {
          message.success(`导入完成：新增 ${res.created}，更新 ${res.updated}，跳过 ${res.skipped}`);
        } else {
          message.warning(`导入完成，但有 ${res.errors.length} 行失败`);
        }
        await load();
      }
    } catch (e) {
      message.error(String(e));
    } finally {
      setImporting(false);
    }
  };

  const batch = async (action: "enable" | "disable" | "delete") => {
    setBatchRunning(true);
    try {
      const res = await apiPost<{ done: number; errors: { id: number; message: string }[] }>(
        `/admin/objects/groups/batch?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        { action, ids: selectedKeys }
      );
      if (res.errors.length > 0) {
        message.warning(`完成 ${res.done} 项，${res.errors.length} 项失败`);
      } else {
        message.success(`已完成 ${res.done} 项`);
      }
      setSelectedKeys([]);
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setBatchRunning(false);
    }
  };

  const confirmBatchDelete = () => {
    const targets = rows.filter((r) => selectedKeys.includes(r.id));
    const refs = targets.reduce((sum, r) => sum + (r.ref_count ?? 0), 0);
    Modal.confirm({
      title: `批量删除 ${targets.length} 个对象组？`,
      content:
        refs > 0
          ? `这些对象组共被 ${refs} 个客户端订阅，删除后对应客户端下次同步将丢弃这些对象组数据。`
          : "删除后客户端下次同步会自动丢弃这些对象组数据。",
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: () => batch("delete"),
    });
  };

  const columns: ColumnsType<ObjectGroup> = [
    {
      title: "#",
      dataIndex: "id",
      width: 56,
      sorter: (a, b) => a.id - b.id,
      defaultSortOrder: "ascend",
    },
    { title: "名称", dataIndex: "name", width: 180 },
    {
      title: "类型",
      dataIndex: "group_type",
      width: 110,
      render: (v: string) => {
        const m = groupTypeMeta(v);
        return <Tag color={m.color}>{m.label}</Tag>;
      },
    },
    {
      title: "条目数",
      dataIndex: "items",
      width: 90,
      render: (v: unknown[]) => (v ? v.length : 0),
    },
    {
      title: "内容预览",
      dataIndex: "items",
      ellipsis: true,
      render: (v: unknown[], r: ObjectGroup) => formatItemsPreview(v, r.group_type),
    },
    {
      title: "版本",
      dataIndex: "version",
      width: 70,
      render: (v: number) => <Tag>{v}</Tag>,
    },
    {
      title: "启用",
      dataIndex: "is_enabled",
      width: 80,
      render: (v: boolean) =>
        v ? <Tag color="green">启用</Tag> : <Tag color="default">禁用</Tag>,
    },
    { title: "描述", dataIndex: "description", ellipsis: true, render: (v) => v || "-" },
    {
      title: "更新时间",
      dataIndex: "updated_at",
      width: 170,
      render: (v) => (v ? formatApiTime(v) : "-"),
    },
    {
      title: "订阅数",
      dataIndex: "ref_count",
      width: 90,
      render: (v: number | undefined, r: ObjectGroup) => {
        const n = v ?? 0;
        if (n === 0) return <Tag>0</Tag>;
        const clients = (r.ref_clients ?? []).join("、");
        return (
          <Tooltip title={`订阅客户端：${clients}${n > (r.ref_clients?.length ?? 0) ? " 等" : ""}`}>
            <Tag color="blue">{n}</Tag>
          </Tooltip>
        );
      },
    },
    {
      title: "操作",
      width: 180,
      render: (_, r) => (
        <>
          {writable && (
            <Button
              type="link"
              onClick={() => {
                setEditing(r);
                form.setFieldsValue({
                  name: r.name,
                  group_type: r.group_type,
                  description: r.description,
                  is_enabled: r.is_enabled,
                });
                const arr = (r.items ?? []) as unknown[];
                setItemsText(
                  arr.map((x) => (typeof x === "string" ? x : JSON.stringify(x))).join("\n")
                );
                setOpen(true);
                setTimeout(() => form.setFieldsValue({ group_type: r.group_type }), 0);
              }}
            >
              编辑
            </Button>
          )}
          {writable && (
            <Button
              type="link"
              danger
              onClick={async () => {
                Modal.confirm({
                  title: `删除对象组 "${r.name}"?`,
                  content:
                    (r.ref_count ?? 0) > 0
                      ? `该组正被 ${r.ref_count} 个客户端订阅（${(r.ref_clients ?? []).join("、")}${(r.ref_count ?? 0) > (r.ref_clients?.length ?? 0) ? " 等" : ""}），删除后这些客户端下次同步将丢弃该组数据。`
                      : "删除后盒子下次同步会自动丢弃这条对象组数据",
                  okText: "删除",
                  okButtonProps: { danger: true },
                  cancelText: "取消",
                  onOk: async () => {
                    await apiDelete(`/admin/objects/groups/${r.id}`);
                    message.success("已删除");
                    await load();
                  },
                });
              }}
            >
              删除
            </Button>
          )}
        </>
      ),
    },
  ];
  const columnByKey: Record<string, ColumnsType<ObjectGroup>[number]> = {
    id: columns[0],
    name: columns[1],
    type: columns[2],
    count: columns[3],
    preview: columns[4],
    version: columns[5],
    enabled: columns[6],
    description: columns[7],
    updated: columns[8],
    refs: columns[9],
    actions: columns[10],
  };
  const visibleColumns = ALL_COLUMN_KEYS.filter(
    (k) => visibleCols.includes(k) || k === "name" || k === "actions"
  ).map((k) => columnByKey[k]);

  return (
    <div>
      <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16 }}>
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>
            对象目录中心
          </Typography.Title>
          <Typography.Text type="secondary">
            集中维护 IP/域名/应用/GeoSite/GeoIP 对象供客户端订阅，支持 CSV 模板批量导入导出
          </Typography.Text>
        </div>
        <Space wrap>
          <Button
            icon={<DownloadOutlined />}
            onClick={() =>
              void download("/admin/objects/groups/import-template", "object-groups-template.csv")
            }
          >
            模板下载
          </Button>
          <Button
            icon={<DownloadOutlined />}
            onClick={() =>
              void download(
                `/admin/objects/groups/export?operator=${localStorage.getItem("gfc_user") || "admin"}`,
                "object-groups.csv"
              )
            }
          >
            导出
          </Button>
          {writable && (
            <Button
              icon={<UploadOutlined />}
              onClick={() => {
                setImportOpen(true);
                setImportResult(null);
              }}
            >
              导入
            </Button>
          )}
          {writable && (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing(null);
                form.resetFields();
                setItemsText("");
                setOpen(true);
              }}
            >
              添加对象组
            </Button>
          )}
        </Space>
      </div>

      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        message="对象组仅在订阅到客户端设备后才会同步下发到盒子"
        description="请到「客户端管理」的设备详情中订阅对象组；未订阅的对象组不会出现在盒子上，编辑对象组内容后，已订阅的设备下次同步会自动更新。"
      />

      <Space size="middle" style={{ marginBottom: 16 }} wrap>
        <Tag
          color={statusFilter === "all" ? "processing" : "default"}
          style={{ cursor: "pointer" }}
          onClick={() => setStatusFilter("all")}
        >
          总计 {stats.total}
        </Tag>
        <Tag
          color={statusFilter === "enabled" ? "success" : "default"}
          style={{ cursor: "pointer" }}
          onClick={() => setStatusFilter(statusFilter === "enabled" ? "all" : "enabled")}
        >
          启用 {stats.enabled}
        </Tag>
        <Tag
          color={statusFilter === "disabled" ? "warning" : "default"}
          style={{ cursor: "pointer" }}
          onClick={() => setStatusFilter(statusFilter === "disabled" ? "all" : "disabled")}
        >
          禁用 {stats.disabled}
        </Tag>
      </Space>

      <Card>
        <Space wrap style={{ marginBottom: 12 }}>
          <ColumnSettings
            columns={COLUMN_OPTIONS}
            value={visibleCols}
            onChange={setVisibleCols}
            onReset={() => setVisibleCols(ALL_COLUMN_KEYS)}
          />
          <Input.Search
            allowClear
            placeholder="搜索名称 / 描述 / 条目内容"
            style={{ width: 260 }}
            onChange={(e) => setQ(e.target.value)}
          />
          <Select
            allowClear
            placeholder="类型"
            style={{ width: 140 }}
            value={typeFilter}
            onChange={(v) => setTypeFilter(v ?? null)}
            options={GROUP_TYPES.map((t) => ({ value: t.value, label: t.label }))}
          />
          <Select
            style={{ width: 120 }}
            value={statusFilter}
            onChange={(v) => setStatusFilter(v)}
            options={[
              { value: "all", label: "全部状态" },
              { value: "enabled", label: "仅启用" },
              { value: "disabled", label: "仅禁用" },
            ]}
          />
          <Typography.Text type="secondary">匹配 {filtered.length} / {rows.length}</Typography.Text>
        </Space>
        {selectedKeys.length > 0 && writable ? (
          <Space wrap style={{ marginBottom: 12 }}>
            <Typography.Text strong>已选 {selectedKeys.length} 项</Typography.Text>
            <Button size="small" loading={batchRunning} onClick={() => void batch("enable")}>
              批量启用
            </Button>
            <Button size="small" loading={batchRunning} onClick={() => void batch("disable")}>
              批量禁用
            </Button>
            <Button size="small" danger loading={batchRunning} onClick={confirmBatchDelete}>
              批量删除
            </Button>
            <Button size="small" type="link" onClick={() => setSelectedKeys([])}>
              取消选择
            </Button>
          </Space>
        ) : null}
        <Table
          rowKey="id"
          loading={loading}
          dataSource={filtered}
          rowSelection={
            writable
              ? {
                  selectedRowKeys: selectedKeys,
                  onChange: (keys) => setSelectedKeys(keys as number[]),
                }
              : undefined
          }
          columns={visibleColumns}
          scroll={{ x: "max-content" }}
          expandable={{
            rowExpandable: (r) => (r.items?.length ?? 0) > 0,
            expandedRowRender: (r) => (
              <pre style={{ margin: 0, maxHeight: 240, overflow: "auto", fontSize: 12 }}>
                {(r.items ?? [])
                  .map((x) => (typeof x === "string" ? x : JSON.stringify(x)))
                  .join("\n")}
              </pre>
            ),
          }}
        />
      </Card>

      <Modal
        title={editing ? `编辑对象组 #${editing.id}` : "新建对象组"}
        open={open}
        onOk={() => void submit()}
        onCancel={() => {
          setOpen(false);
          setEditing(null);
          form.resetFields();
          setItemsText("");
        }}
        destroyOnClose
        width={640}
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="name"
            label="名称"
            rules={[{ required: true, message: "请输入名称" }, { max: 128 }]}
          >
            <Input placeholder="如 GitHub 域名组 / OneDrive IP 段" />
          </Form.Item>
          <Form.Item
            name="group_type"
            label="类型"
            rules={[{ required: true }]}
          >
            <Select
              options={GROUP_TYPES.map((t) => ({
                value: t.value,
                label: `${t.label}  (${t.value})`,
              }))}
            />
          </Form.Item>
          <Form.Item noStyle shouldUpdate={(prev, cur) => prev.group_type !== cur.group_type}>
            {({ getFieldValue }) => {
              const gt = getFieldValue("group_type") as string;
              const hint = groupTypeMeta(gt).hint;
              return (
                <Form.Item label="条目列表" extra={hint}>
                  <Input.TextArea
                    value={itemsText}
                    onChange={(e) => setItemsText(e.target.value)}
                    rows={8}
                    placeholder={
                      gt === "app"
                        ? "{\"type\":\"domain\",\"value\":\"github.com\"}\n{\"type\":\"ip\",\"value\":\"140.82.114.4/32\"}"
                        : "每行一条"
                    }
                  />
                </Form.Item>
              );
            }}
          </Form.Item>
          <Form.Item name="description" label="描述">
            <Input.TextArea rows={2} placeholder="可选" />
          </Form.Item>
          <Form.Item name="is_enabled" label="启用" valuePropName="checked" initialValue={true}>
            <Switch />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="导入对象组（CSV）"
        open={importOpen}
        onCancel={() => setImportOpen(false)}
        width={680}
        destroyOnClose={false}
        footer={(_, { CancelBtn }) => (
          <Space style={{ width: "100%", justifyContent: "space-between" }}>
            <Button
              onClick={() => void runImport(true)}
              loading={importing}
              disabled={!importText.trim()}
            >
              预校验（不写库）
            </Button>
            <Space>
              <CancelBtn />
              <Button
                type="primary"
                onClick={() => void runImport(false)}
                loading={importing}
                disabled={!importText.trim()}
              >
                开始导入
              </Button>
            </Space>
          </Space>
        )}
      >
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          message="使用「模板下载」的格式：name, group_type, description, is_enabled, items；items 为单元格内多行条目。"
        />
        <Upload.Dragger
          accept=".csv,text/csv"
          maxCount={1}
          showUploadList={false}
          beforeUpload={async (file) => {
            const text = await file.text();
            setImportText(text);
            setImportFileName(file.name);
            setImportResult(null);
            return false;
          }}
        >
          <p style={{ fontSize: 28, margin: 0 }}>
            <InboxOutlined />
          </p>
          <p style={{ margin: "8px 0 0" }}>点击或拖拽 CSV 文件到此，或在下方直接粘贴内容</p>
        </Upload.Dragger>
        {importFileName ? (
          <Typography.Text type="secondary" style={{ display: "block", marginTop: 8 }}>
            已选择：{importFileName}
          </Typography.Text>
        ) : null}
        <Input.TextArea
          style={{ marginTop: 12, fontFamily: "monospace" }}
          rows={6}
          placeholder="也可以直接粘贴 CSV 文本（首行为表头）"
          value={importText}
          onChange={(e) => {
            setImportText(e.target.value);
            setImportResult(null);
          }}
        />
        <Space style={{ marginTop: 12 }}>
          <Typography.Text>同名对象组：</Typography.Text>
          <Radio.Group
            value={importDup}
            onChange={(e) => setImportDup(e.target.value)}
            options={[
              { value: "skip", label: "跳过（保留现有）" },
              { value: "overwrite", label: "覆盖更新（条目变化自动升版本）" },
            ]}
          />
        </Space>
        {importResult ? (
          <div style={{ marginTop: 16 }}>
            <Alert
              type={importResult.errors.length ? "warning" : "success"}
              showIcon
              message={`${importResult.dry_run ? "预校验（未写库）" : "导入"}：新增 ${importResult.created}，更新 ${importResult.updated}，跳过 ${importResult.skipped}，失败 ${importResult.errors.length}`}
            />
            {importResult.errors.length > 0 ? (
              <div style={{ maxHeight: 160, overflow: "auto", marginTop: 8 }}>
                {importResult.errors.map((err) => (
                  <Typography.Text key={err.line} type="danger" style={{ display: "block" }}>
                    第 {err.line} 行{err.name ? `（${err.name}）` : ""}：{err.message}
                  </Typography.Text>
                ))}
              </div>
            ) : null}
          </div>
        ) : null}
      </Modal>
    </div>
  );
}
