import {
  Alert,
  Button,
  Card,
  DatePicker,
  Descriptions,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Statistic,
  Table,
  Tag,
  Typography,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  DownloadOutlined,
  ReloadOutlined,
  SettingOutlined,
} from "@ant-design/icons";
import dayjs, { type Dayjs } from "dayjs";
import { useCallback, useEffect, useMemo, useState } from "react";
import { apiDownload, apiGet, apiPut } from "../api/client";
import { getUser } from "../api/auth";
import { isAdmin } from "../utils/permissions";
import { formatApiTime } from "../utils/datetime";
import { ColumnSettings } from "../components/ColumnSettings";

interface OpLog {
  id: number;
  username: string;
  action: string;
  action_label: string;
  module: string;
  module_label: string;
  risk: string;
  target: string;
  detail: string | null;
  source_ip: string | null;
  result: string;
  created_at: string;
}

interface Stats {
  today_total: number;
  today_high_risk: number;
  today_users: number;
  total: number;
}

type ActionMeta = {
  value: string;
  label: string;
  module: string;
  module_label: string;
  risk: string;
};

const COLUMN_STORAGE_KEY = "gfc_oplogs_visible_columns";
const COLUMN_OPTIONS = [
  { key: "time", label: "时间" },
  { key: "user", label: "用户" },
  { key: "module", label: "模块" },
  { key: "action", label: "操作" },
  { key: "risk", label: "风险" },
  { key: "target", label: "对象" },
  { key: "detail", label: "详情" },
  { key: "ip", label: "来源 IP" },
  { key: "result", label: "结果" },
  { key: "ops", label: "查看" },
];
const ALL_COLUMN_KEYS = COLUMN_OPTIONS.map((c) => c.key);

export function LogsPage() {
  const [rows, setRows] = useState<OpLog[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [stats, setStats] = useState<Stats>({
    today_total: 0,
    today_high_risk: 0,
    today_users: 0,
    total: 0,
  });
  const [loading, setLoading] = useState(false);
  const [range, setRange] = useState<[Dayjs, Dayjs]>([
    dayjs().subtract(7, "day").startOf("day"),
    dayjs().endOf("day"),
  ]);
  const [username, setUsername] = useState<string | null>(null);
  const [moduleKey, setModuleKey] = useState<string | null>(null);
  const [actionKey, setActionKey] = useState<string | null>(null);
  const [risk, setRisk] = useState<string | null>(null);
  const [keyword, setKeyword] = useState("");
  const [meta, setMeta] = useState<{ users: string[]; actions: ActionMeta[] }>({
    users: [],
    actions: [],
  });
  const [detailRow, setDetailRow] = useState<OpLog | null>(null);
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
  const admin = isAdmin(getUser());

  const [retentionOpen, setRetentionOpen] = useState(false);
  const [retentionDays, setRetentionDays] = useState<number>(90);
  const [retentionSaving, setRetentionSaving] = useState(false);
  const [retentionForm] = Form.useForm();

  const query = useMemo(() => {
    const params = new URLSearchParams();
    params.set("page", String(page));
    params.set("page_size", String(pageSize));
    if (range?.[0]) params.set("start", range[0].toISOString());
    if (range?.[1]) params.set("end", range[1].toISOString());
    if (username) params.set("username", username);
    if (moduleKey) params.set("module", moduleKey);
    if (actionKey) params.set("action", actionKey);
    if (risk) params.set("risk", risk);
    if (keyword.trim()) params.set("keyword", keyword.trim());
    return params;
  }, [page, pageSize, range, username, moduleKey, actionKey, risk, keyword]);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiGet<{
        items: OpLog[];
        total: number;
        page: number;
        page_size: number;
        stats: Stats;
      }>(`/admin/operation-logs?${query.toString()}`);
      setRows(res.items);
      setTotal(res.total);
      setStats(res.stats);
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  }, [query]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    localStorage.setItem(COLUMN_STORAGE_KEY, JSON.stringify(visibleCols));
  }, [visibleCols]);

  useEffect(() => {
    void apiGet<{ users: string[]; actions: ActionMeta[] }>("/admin/operation-logs/meta")
      .then(setMeta)
      .catch(() => undefined);
  }, []);

  useEffect(() => {
    void apiGet<{ retention_days: number }>("/admin/settings/operation-log")
      .then((r) => setRetentionDays(r.retention_days))
      .catch(() => undefined);
  }, []);

  const moduleOptions = useMemo(() => {
    const map = new Map<string, string>();
    meta.actions.forEach((a) => map.set(a.module, a.module_label));
    return Array.from(map.entries()).map(([value, label]) => ({ value, label }));
  }, [meta.actions]);

  const actionOptions = useMemo(() => {
    return meta.actions
      .filter((a) => !moduleKey || a.module === moduleKey)
      .map((a) => ({ value: a.value, label: a.label }));
  }, [meta.actions, moduleKey]);

  const openRetention = async () => {
    setRetentionOpen(true);
    try {
      const res = await apiGet<{ retention_days: number }>("/admin/settings/operation-log");
      setRetentionDays(res.retention_days);
      retentionForm.setFieldsValue({ retentionDays: res.retention_days });
    } catch (e) {
      message.error(String(e));
    }
  };

  const saveRetention = async () => {
    const v = await retentionForm.validateFields();
    setRetentionSaving(true);
    try {
      await apiPut("/admin/settings/operation-log", { retention_days: v.retentionDays });
      setRetentionDays(v.retentionDays);
      message.success(`日志保留策略已更新为 ${v.retentionDays} 天`);
      setRetentionOpen(false);
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setRetentionSaving(false);
    }
  };

  const columns: ColumnsType<OpLog> = [
    {
      title: "时间",
      dataIndex: "created_at",
      width: 170,
      render: (v) => formatApiTime(v),
    },
    { title: "用户", dataIndex: "username", width: 110 },
    {
      title: "模块",
      dataIndex: "module_label",
      width: 110,
      render: (v) => <Tag>{v}</Tag>,
    },
    {
      title: "操作",
      dataIndex: "action_label",
      width: 160,
      render: (v, r) => (r.risk === "high" ? <Typography.Text strong>{v}</Typography.Text> : v),
    },
    {
      title: "风险",
      dataIndex: "risk",
      width: 80,
      render: (v: string) =>
        v === "high" ? <Tag color="red">高危</Tag> : <Tag color="default">普通</Tag>,
    },
    { title: "对象", dataIndex: "target", width: 160, ellipsis: true },
    { title: "详情", dataIndex: "detail", ellipsis: true, render: (v) => v || "-" },
    {
      title: "来源 IP",
      dataIndex: "source_ip",
      width: 130,
      render: (v) => v || "-",
    },
    {
      title: "结果",
      dataIndex: "result",
      width: 80,
      render: (v: string) => (v === "success" ? <Tag color="green">成功</Tag> : <Tag color="red">{v}</Tag>),
    },
    {
      title: "查看",
      width: 70,
      render: (_, r) => (
        <Button type="link" size="small" onClick={() => setDetailRow(r)}>
          详情
        </Button>
      ),
    },
  ];
  const columnByKey: Record<string, ColumnsType<OpLog>[number]> = {
    time: columns[0],
    user: columns[1],
    module: columns[2],
    action: columns[3],
    risk: columns[4],
    target: columns[5],
    detail: columns[6],
    ip: columns[7],
    result: columns[8],
    ops: columns[9],
  };
  const visibleColumns = ALL_COLUMN_KEYS.filter(
    (k) => visibleCols.includes(k) || k === "time" || k === "action"
  ).map((k) => columnByKey[k]);

  return (
    <div>
      <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16 }}>
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>
            操作日志
          </Typography.Title>
          <Typography.Text type="secondary">
            记录平台内的配置、删除、批量运维等写操作，默认保留 {retentionDays} 天
            {admin ? "（可在「保留设置」中调整）" : ""}
          </Typography.Text>
        </div>
        <Space wrap>
          <Button icon={<ReloadOutlined />} onClick={() => void load()}>
            刷新
          </Button>
          <Button
            icon={<DownloadOutlined />}
            onClick={() =>
              void apiDownload(
                `/admin/operation-logs/export?${query.toString()}`,
                `operation-logs-${dayjs().format("YYYYMMDD-HHmmss")}.csv`
              ).catch((e) => message.error(String(e)))
            }
          >
            导出
          </Button>
          {admin ? (
            <Button icon={<SettingOutlined />} onClick={() => void openRetention()}>
              保留设置
            </Button>
          ) : null}
        </Space>
      </div>

      <Space size={16} style={{ marginBottom: 16 }} wrap>
        <Card size="small" style={{ minWidth: 150 }}>
          <Statistic title="今日操作" value={stats.today_total} />
        </Card>
        <Card size="small" style={{ minWidth: 150 }}>
          <Statistic title="今日高危" value={stats.today_high_risk} valueStyle={{ color: "#cf1322" }} />
        </Card>
        <Card size="small" style={{ minWidth: 150 }}>
          <Statistic title="今日活跃用户" value={stats.today_users} />
        </Card>
        <Card size="small" style={{ minWidth: 150 }}>
          <Statistic title="日志总量" value={stats.total} />
        </Card>
      </Space>

      <Card>
        <Space wrap style={{ marginBottom: 12 }}>
          <ColumnSettings
            columns={COLUMN_OPTIONS}
            value={visibleCols}
            onChange={setVisibleCols}
            onReset={() => setVisibleCols(ALL_COLUMN_KEYS)}
          />
          <DatePicker.RangePicker
            showTime
            value={range}
            onChange={(v) => {
              if (v?.[0] && v?.[1]) {
                setRange([v[0], v[1]]);
                setPage(1);
              }
            }}
          />
          <Select
            allowClear
            placeholder="用户"
            style={{ width: 130 }}
            value={username}
            onChange={(v) => {
              setUsername(v ?? null);
              setPage(1);
            }}
            options={meta.users.map((u) => ({ value: u, label: u }))}
          />
          <Select
            allowClear
            placeholder="模块"
            style={{ width: 130 }}
            value={moduleKey}
            onChange={(v) => {
              setModuleKey(v ?? null);
              setActionKey(null);
              setPage(1);
            }}
            options={moduleOptions}
          />
          <Select
            allowClear
            showSearch
            optionFilterProp="label"
            placeholder="操作类型"
            style={{ width: 170 }}
            value={actionKey}
            onChange={(v) => {
              setActionKey(v ?? null);
              setPage(1);
            }}
            options={actionOptions}
          />
          <Select
            allowClear
            placeholder="风险级别"
            style={{ width: 120 }}
            value={risk}
            onChange={(v) => {
              setRisk(v ?? null);
              setPage(1);
            }}
            options={[
              { value: "high", label: "仅高危" },
              { value: "normal", label: "普通" },
            ]}
          />
          <Input.Search
            allowClear
            placeholder="搜索对象 / 详情 / 用户"
            style={{ width: 240 }}
            onSearch={(v) => {
              setKeyword(v);
              setPage(1);
            }}
          />
        </Space>
        <Table
          rowKey="id"
          loading={loading}
          dataSource={rows}
          columns={visibleColumns}
          scroll={{ x: "max-content" }}
          pagination={{
            current: page,
            pageSize,
            total,
            showSizeChanger: true,
            showTotal: (t) => `共 ${t} 条`,
            onChange: (p, ps) => {
              setPage(p);
              setPageSize(ps);
            },
          }}
        />
      </Card>

      <Drawer
        title="操作日志详情"
        width={520}
        open={!!detailRow}
        onClose={() => setDetailRow(null)}
      >
        {detailRow ? (
          <>
            <Descriptions column={1} size="small" bordered>
              <Descriptions.Item label="时间">{formatApiTime(detailRow.created_at)}</Descriptions.Item>
              <Descriptions.Item label="用户">{detailRow.username}</Descriptions.Item>
              <Descriptions.Item label="模块">{detailRow.module_label}</Descriptions.Item>
              <Descriptions.Item label="操作">{detailRow.action_label}</Descriptions.Item>
              <Descriptions.Item label="动作代码">{detailRow.action}</Descriptions.Item>
              <Descriptions.Item label="风险">
                {detailRow.risk === "high" ? <Tag color="red">高危</Tag> : <Tag>普通</Tag>}
              </Descriptions.Item>
              <Descriptions.Item label="对象">{detailRow.target}</Descriptions.Item>
              <Descriptions.Item label="来源 IP">{detailRow.source_ip || "-"}</Descriptions.Item>
              <Descriptions.Item label="结果">{detailRow.result}</Descriptions.Item>
            </Descriptions>
            <Typography.Title level={5} style={{ marginTop: 16 }}>
              详细内容
            </Typography.Title>
            <pre style={{ whiteSpace: "pre-wrap", wordBreak: "break-all", margin: 0 }}>
              {detailRow.detail || "(无)"}
            </pre>
          </>
        ) : null}
      </Drawer>

      <Modal
        title="日志保留策略"
        open={retentionOpen}
        onCancel={() => setRetentionOpen(false)}
        onOk={() => void saveRetention()}
        confirmLoading={retentionSaving}
        okText="保存"
        width={460}
        destroyOnClose
      >
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          message="超过保留天数的日志会每天自动清理；建议 90~180 天。"
        />
        <Form form={retentionForm} layout="vertical">
          <Form.Item
            name="retentionDays"
            label="保留天数"
            rules={[{ required: true, message: "请输入保留天数" }]}
            initialValue={90}
          >
            <InputNumber min={7} max={3650} style={{ width: "100%" }} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
