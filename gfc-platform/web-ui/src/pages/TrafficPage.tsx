import {
  Alert,
  Button,
  Card,
  DatePicker,
  Form,
  Input,
  InputNumber,
  Modal,
  Progress,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import { ReloadOutlined, SettingOutlined } from "@ant-design/icons";
import { useCallback, useEffect, useMemo, useState } from "react";
import { formatApiTime, nowDisplay, parseApiTime, toApiIso } from "../utils/datetime";
import { apiGet, apiPatch, apiPost } from "../api/client";
import { formatBytes } from "../components/TrafficChart";
import { ColumnSettings } from "../components/ColumnSettings";
import { mapNodeTrafficOverview, type NodeTrafficOverview } from "../types";
import { getUser } from "../api/auth";
import { permissionsFromUser } from "../utils/permissions";

const COLUMN_STORAGE_KEY = "gfc_traffic_visible_columns";
const REFRESH_STORAGE_KEY = "gfc_traffic_refresh_seconds";
const GB_BYTES = 1024 ** 3;

const REFRESH_OPTIONS = [
  { label: "每 30 秒", value: 30 },
  { label: "每 60 秒", value: 60 },
  { label: "每 5 分钟", value: 300 },
  { label: "暂停自动刷新", value: 0 },
];

// 节点（首列）与操作列固定展示，其余列可通过齿轮按需勾选。
const OPTIONAL_COLUMNS = [
  { key: "country", label: "国家" },
  { key: "publicIp", label: "公网 IP" },
  { key: "last24h", label: "最近 24 小时" },
  { key: "recent", label: "最近增量 (7分钟)" },
  { key: "billingPeriod", label: "计费周期用量" },
  { key: "quota", label: "流量用度" },
  { key: "cycle", label: "计费周期" },
  { key: "accounting", label: "账务明细" },
  { key: "status", label: "状态" },
] as const;

const DEFAULT_VISIBLE_COLUMNS = [
  "country",
  "publicIp",
  "last24h",
  "billingPeriod",
  "quota",
  "cycle",
  "status",
];

function loadVisibleColumns(): string[] {
  try {
    const raw = localStorage.getItem(COLUMN_STORAGE_KEY);
    if (!raw) return DEFAULT_VISIBLE_COLUMNS;
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return DEFAULT_VISIBLE_COLUMNS;
    return parsed.filter(
      (k): k is string => typeof k === "string" && OPTIONAL_COLUMNS.some((c) => c.key === k)
    );
  } catch {
    return DEFAULT_VISIBLE_COLUMNS;
  }
}

function loadRefreshSeconds(): number {
  try {
    const raw = Number(localStorage.getItem(REFRESH_STORAGE_KEY));
    return REFRESH_OPTIONS.some((o) => o.value === raw) ? raw : 60;
  } catch {
    return 60;
  }
}

function quotaBytesOf(row: NodeTrafficOverview): number | null {
  const gb = row.monthlyQuotaGb;
  if (!gb || gb <= 0) return null;
  return gb * GB_BYTES;
}

/** 实际用量百分比：后端字段封顶 100%，这里按字节重算，便于识别超量。 */
function usedPercentOf(row: NodeTrafficOverview): number | null {
  const quotaBytes = quotaBytesOf(row);
  if (quotaBytes == null) return null;
  return Math.round((row.billingPeriodBytes / quotaBytes) * 100);
}

function riskRank(row: NodeTrafficOverview): number {
  const pct = usedPercentOf(row);
  if (pct == null) return 0;
  if (pct >= 100) return 3;
  if (pct >= 95) return 2;
  if (pct >= 85) return 1;
  return 0;
}

function cycleInfo(row: NodeTrafficOverview) {
  const start = parseApiTime(row.billingCycleStartAt);
  const end = parseApiTime(row.billingCycleEndAt);
  const now = nowDisplay();
  const totalDays = Math.max(1, row.billingCycleDays || 30);
  const elapsedDays = start ? Math.min(totalDays, Math.max(0, now.diff(start, "day", true))) : 0;
  const remainingDays = end ? Math.max(0, Math.ceil(end.diff(now, "day", true))) : 0;
  return { elapsedDays, totalDays, remainingDays };
}

function renderPublicIp(ip: string | null) {
  if (!ip) return "-";
  // 完整展示，不再打码；IPv6 允许换行，保证长地址不被截断，并支持一键复制。
  return (
    <Typography.Text
      copyable={{ text: ip, tooltips: ["复制 IP", "已复制"] }}
      style={{ fontFamily: "Consolas, monospace", wordBreak: "break-all", fontSize: 12 }}
    >
      {ip}
    </Typography.Text>
  );
}

function statusTag(status: string) {
  if (status === "active") return <Tag color="green">活跃</Tag>;
  if (status === "offline") return <Tag color="red">离线</Tag>;
  return <Tag>无数据</Tag>;
}

type SortKey = "risk" | "usage" | "remaining" | "name";

export function TrafficPage() {
  const [rows, setRows] = useState<NodeTrafficOverview[]>([]);
  const perms = permissionsFromUser(getUser());
  const [loading, setLoading] = useState(false);
  const [lastRefresh, setLastRefresh] = useState(nowDisplay());
  const [visibleColumns, setVisibleColumns] = useState<string[]>(loadVisibleColumns);
  const [refreshSeconds, setRefreshSeconds] = useState<number>(loadRefreshSeconds);
  const [search, setSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState<string | undefined>(undefined);
  const [sortKey, setSortKey] = useState<SortKey>("risk");
  const [editOpen, setEditOpen] = useState(false);
  const [editing, setEditing] = useState<NodeTrafficOverview | null>(null);
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm();

  const updateVisibleColumns = (keys: string[]) => {
    setVisibleColumns(keys);
    try {
      localStorage.setItem(COLUMN_STORAGE_KEY, JSON.stringify(keys));
    } catch {
      /* 隐私模式下忽略存储失败 */
    }
  };

  const updateRefreshSeconds = (value: number) => {
    setRefreshSeconds(value);
    try {
      localStorage.setItem(REFRESH_STORAGE_KEY, String(value));
    } catch {
      /* 隐私模式下忽略存储失败 */
    }
  };

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiGet<Record<string, unknown>[]>("/admin/node-traffic/overview");
      setRows(res.map(mapNodeTrafficOverview));
      setLastRefresh(nowDisplay());
    } catch (e) {
      message.error(String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
    if (refreshSeconds <= 0) return;
    const timer = window.setInterval(() => void load(), refreshSeconds * 1000);
    return () => window.clearInterval(timer);
  }, [load, refreshSeconds]);

  const lastCollectAt = useMemo(() => {
    const times = rows.map((r) => r.lastSampleAt).filter(Boolean) as string[];
    if (times.length === 0) return null;
    return times.sort().at(-1) ?? null;
  }, [rows]);

  const overCount = useMemo(
    () => rows.filter((r) => (usedPercentOf(r) ?? 0) >= 100).length,
    [rows]
  );
  const warnCount = useMemo(
    () =>
      rows.filter((r) => {
        const pct = usedPercentOf(r);
        return pct != null && pct >= 85 && pct < 100;
      }).length,
    [rows]
  );

  const filteredRows = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list = rows.filter((r) => {
      if (q) {
        const hay = `${r.nodeName} ${r.country ?? ""} ${r.publicIp ?? ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      if (statusFilter === "warn") {
        const pct = usedPercentOf(r);
        return pct != null && pct >= 85;
      }
      if (statusFilter === "over") return (usedPercentOf(r) ?? 0) >= 100;
      if (statusFilter) return r.status === statusFilter;
      return true;
    });
    const sorted = [...list];
    if (sortKey === "risk") {
      sorted.sort(
        (a, b) => riskRank(b) - riskRank(a) || (usedPercentOf(b) ?? -1) - (usedPercentOf(a) ?? -1)
      );
    } else if (sortKey === "usage") {
      sorted.sort((a, b) => (usedPercentOf(b) ?? -1) - (usedPercentOf(a) ?? -1));
    } else if (sortKey === "remaining") {
      const remaining = (r: NodeTrafficOverview) => {
        const quotaBytes = quotaBytesOf(r);
        return quotaBytes == null ? Number.POSITIVE_INFINITY : quotaBytes - r.billingPeriodBytes;
      };
      sorted.sort((a, b) => remaining(a) - remaining(b));
    } else {
      sorted.sort((a, b) => a.nodeName.localeCompare(b.nodeName, "zh-CN"));
    }
    return sorted;
  }, [rows, search, statusFilter, sortKey]);

  const openEdit = (row: NodeTrafficOverview) => {
    setEditing(row);
    form.setFieldsValue({
      billingCycleStartAt: row.billingCycleStartAt ? parseApiTime(row.billingCycleStartAt) : nowDisplay(),
      billingCycleDays: row.billingCycleDays,
      monthlyQuotaGb: row.monthlyQuotaGb ?? undefined,
      correctionBytes: row.correctionBytes,
      monitorIface: row.monitorIface ?? undefined,
    });
    setEditOpen(true);
  };

  const saveBilling = async () => {
    if (!editing) return;
    const v = await form.validateFields();
    setSaving(true);
    try {
      await apiPatch(
        `/admin/nodes/${editing.nodeId}/traffic-billing?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        {
          billing_cycle_start_at: toApiIso(v.billingCycleStartAt),
          billing_cycle_days: v.billingCycleDays,
          monthly_quota_gb: v.monthlyQuotaGb ?? null,
          correction_bytes: v.correctionBytes ?? 0,
          monitor_iface: v.monitorIface || null,
        }
      );
      message.success("计费配置已保存");
      setEditOpen(false);
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSaving(false);
    }
  };

  const resetCycle = async () => {
    if (!editing) return;
    setSaving(true);
    try {
      await apiPost(
        `/admin/nodes/${editing.nodeId}/traffic-billing/reset-cycle?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        {}
      );
      message.success("已开启新计费周期，用量从零累计");
      setEditOpen(false);
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSaving(false);
    }
  };

  const allColumns = useMemo<Record<string, ColumnsType<NodeTrafficOverview>[number]>>(
    () => ({
      country: { title: "国家", dataIndex: "country", render: (v: string | null) => v || "-" },
      publicIp: {
        title: "公网 IP",
        dataIndex: "publicIp",
        width: 180,
        render: (v: string | null) => renderPublicIp(v),
      },
      last24h: {
        title: "最近 24 小时",
        dataIndex: "last24hBytes",
        render: (v: number) => formatBytes(v),
      },
      recent: {
        title: "最近增量 (7分钟)",
        dataIndex: "recentIncrementBytes",
        render: (v: number) => formatBytes(v),
      },
      billingPeriod: {
        title: "计费周期用量",
        dataIndex: "billingPeriodBytes",
        render: (v: number, row) => (
          <Space direction="vertical" size={0}>
            <span>{formatBytes(v)}</span>
            {row.monthlyQuotaGb ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                配额 {row.monthlyQuotaGb} GB
              </Typography.Text>
            ) : null}
          </Space>
        ),
      },
      quota: {
        title: "流量用度",
        width: 260,
        render: (_, row) => {
          const quotaBytes = quotaBytesOf(row);
          if (quotaBytes == null) {
            return <Tag>无限制</Tag>;
          }
          const pct = usedPercentOf(row);
          if (pct == null) return "—";
          const remaining = Math.max(0, quotaBytes - row.billingPeriodBytes);
          const { elapsedDays, totalDays, remainingDays } = cycleInfo(row);
          const forecastPct =
            elapsedDays > 0
              ? Math.round(((row.billingPeriodBytes / elapsedDays) * totalDays) / quotaBytes * 100)
              : null;
          return (
            <Space direction="vertical" size={2} style={{ minWidth: 220 }}>
              <Progress
                percent={Math.min(100, pct)}
                size="small"
                status={pct >= 95 ? "exception" : "active"}
                strokeColor={pct >= 85 && pct < 95 ? "#faad14" : undefined}
                format={() => `${pct}%`}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                已用 {formatBytes(row.billingPeriodBytes)} / {row.monthlyQuotaGb} GB · 剩余{" "}
                {formatBytes(remaining)}
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                周期剩 {remainingDays} 天
                {forecastPct != null ? ` · 月末预计 ${forecastPct}%` : ""}
                {pct >= 100 ? " · 已超量" : ""}
              </Typography.Text>
            </Space>
          );
        },
      },
      cycle: {
        title: "计费周期",
        width: 200,
        render: (_, row) => {
          const { totalDays, remainingDays } = cycleInfo(row);
          return (
            <Space direction="vertical" size={0}>
              <span style={{ fontSize: 12 }}>
                {formatApiTime(row.billingCycleStartAt, "YYYY-MM-DD")} ~{" "}
                {formatApiTime(row.billingCycleEndAt, "YYYY-MM-DD")}
              </span>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                共 {totalDays} 天 · 剩余 {remainingDays} 天
              </Typography.Text>
            </Space>
          );
        },
      },
      accounting: {
        title: "账务明细",
        width: 160,
        render: (_, row) => (
          <Space direction="vertical" size={0}>
            <Typography.Text style={{ fontSize: 12 }} title="用于补偿云厂商账单与采集偏差">
              修正 {formatBytes(row.correctionBytes)}
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12 }} title="尚未写入采样记录的上报增量">
              待入账 {formatBytes(row.pendingBytes)}
            </Typography.Text>
          </Space>
        ),
      },
      status: { title: "状态", dataIndex: "status", render: (v: string) => statusTag(v) },
    }),
    []
  );

  const columns = useMemo<ColumnsType<NodeTrafficOverview>>(() => {
    const picked = OPTIONAL_COLUMNS.filter((c) => visibleColumns.includes(c.key)).map(
      (c) => allColumns[c.key]
    );
    return [
      { title: "节点", dataIndex: "nodeName", fixed: "left" },
      ...picked,
      {
        title: "操作",
        width: 110,
        render: (_, row) =>
          perms.canWriteTrafficBilling ? (
            <Button size="small" icon={<SettingOutlined />} onClick={() => openEdit(row)}>
              计费设置
            </Button>
          ) : null,
      },
    ];
  }, [visibleColumns, allColumns, perms.canWriteTrafficBilling]);

  return (
    <div>
      <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 16 }}>
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>
            节点流量
          </Typography.Title>
          <Typography.Text type="secondary">
            按月/按流量计费的转发节点用量监测 · 每 5 分钟采集一次
            {lastCollectAt ? ` | 最后采集：${formatApiTime(lastCollectAt)}` : ""}
            {` | 最后刷新：${lastRefresh.format("HH:mm:ss")}`}
          </Typography.Text>
        </div>
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          刷新
        </Button>
      </div>

      {overCount > 0 ? (
        <Alert
          type="error"
          showIcon
          banner
          style={{ marginBottom: 12 }}
          message={`${overCount} 个节点本计费周期流量已超出配额${
            warnCount > 0 ? `，另有 ${warnCount} 个节点接近配额` : ""
          }`}
          description="请核对云厂商账单并调整配额或修正值，避免产生超量费用或服务被限速。"
        />
      ) : warnCount > 0 ? (
        <Alert
          type="warning"
          showIcon
          banner
          style={{ marginBottom: 12 }}
          message={`${warnCount} 个节点流量使用已超过 85%`}
          description="可提前调整配额、切换线路或补充流量包，避免周期末超量。"
        />
      ) : null}

      <div className="gfc-filter-bar">
        <Space wrap>
          <ColumnSettings
            columns={OPTIONAL_COLUMNS.map((c) => ({ key: c.key, label: c.label }))}
            value={visibleColumns}
            onChange={updateVisibleColumns}
            onReset={() => updateVisibleColumns([...DEFAULT_VISIBLE_COLUMNS])}
          />
          <Input.Search
            placeholder="节点 / 国家 / 公网 IP"
            allowClear
            style={{ width: 220 }}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <Select
            placeholder="状态"
            allowClear
            style={{ width: 140 }}
            value={statusFilter}
            onChange={setStatusFilter}
            options={[
              { label: "预警（≥85%）", value: "warn" },
              { label: "已超量", value: "over" },
              { label: "在线活跃", value: "active" },
              { label: "离线", value: "offline" },
              { label: "无数据", value: "no_data" },
            ]}
          />
          <Select<SortKey>
            style={{ width: 170 }}
            value={sortKey}
            onChange={setSortKey}
            options={[
              { label: "风险优先", value: "risk" },
              { label: "用量高到低", value: "usage" },
              { label: "剩余额度少到多", value: "remaining" },
              { label: "节点名称", value: "name" },
            ]}
          />
          <Select<number>
            style={{ width: 150 }}
            value={refreshSeconds}
            onChange={updateRefreshSeconds}
            options={REFRESH_OPTIONS}
          />
        </Space>
      </div>

      <Card>
        <Table
          rowKey="nodeId"
          loading={loading}
          dataSource={filteredRows}
          pagination={false}
          scroll={{ x: "max-content" }}
          locale={{
            emptyText: rows.length === 0 ? "暂无转发节点，请先在节点管理中添加节点" : "没有匹配的节点",
          }}
          columns={columns}
        />
      </Card>

      <Modal
        title={editing ? `计费设置 — ${editing.nodeName}` : "计费设置"}
        open={editOpen}
        onCancel={() => setEditOpen(false)}
        onOk={() => void saveBilling()}
        confirmLoading={saving}
        width={560}
        destroyOnClose
        footer={(_, { OkBtn, CancelBtn }) => (
          <Space style={{ width: "100%", justifyContent: "space-between" }}>
            <Button danger onClick={() => void resetCycle()} loading={saving}>
              开启新计费周期
            </Button>
            <Space>
              <CancelBtn />
              <OkBtn />
            </Space>
          </Space>
        )}
      >
        <Form form={form} layout="vertical">
          <Form.Item name="billingCycleStartAt" label="计费开始时间" rules={[{ required: true }]}>
            <DatePicker showTime style={{ width: "100%" }} />
          </Form.Item>
          <Form.Item name="billingCycleDays" label="计费周期（天）" rules={[{ required: true }]}>
            <InputNumber min={1} max={365} style={{ width: "100%" }} />
          </Form.Item>
          <Form.Item name="monthlyQuotaGb" label="月流量配额 (GB)">
            <InputNumber min={1} max={102400} placeholder="例如 5120 (=5TB)" style={{ width: "100%" }} />
          </Form.Item>
          <Form.Item
            name="correctionBytes"
            label="流量校正 (字节)"
            extra="用于补偿云厂商账单与采集偏差，计入当前计费周期"
          >
            <InputNumber style={{ width: "100%" }} />
          </Form.Item>
          <Form.Item name="monitorIface" label="监控网卡（可选）">
            <Input placeholder="留空则由节点 Agent 自动探测 WAN/TPROXY 网卡" />
          </Form.Item>
          {editing && usedPercentOf(editing) != null ? (
            <Form.Item label="配额使用">
              <Progress
                percent={Math.min(100, usedPercentOf(editing) ?? 0)}
                status={(usedPercentOf(editing) ?? 0) >= 95 ? "exception" : "active"}
                strokeColor={
                  (usedPercentOf(editing) ?? 0) >= 85 && (usedPercentOf(editing) ?? 0) < 95
                    ? "#faad14"
                    : undefined
                }
                format={() => `${usedPercentOf(editing)}%`}
              />
            </Form.Item>
          ) : null}
        </Form>
      </Modal>
    </div>
  );
}
