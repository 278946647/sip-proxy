import { DownOutlined, ReloadOutlined } from "@ant-design/icons";
import {
  Button,
  Card,
  Checkbox,
  Dropdown,
  Empty,
  Input,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  message,
} from "antd";
import type { MenuProps } from "antd";
import type { ColumnsType } from "antd/es/table";
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { apiDelete, apiPost } from "../api/client";
import { getUser } from "../api/auth";
import { canWrite } from "../utils/permissions";
import { formatApiTime } from "../utils/datetime";
import { alertCategory, alertTypeLabel, type AlertEvent, type AlertHandling } from "../types";
import { fetchAlertsOnce, useActiveAlerts } from "../hooks/useActiveAlerts";

const LEVEL_COLOR: Record<string, string> = {
  critical: "red",
  warn: "orange",
  info: "blue",
};

const LEVEL_OPTIONS = [
  { value: "critical", label: "严重" },
  { value: "warn", label: "警告" },
  { value: "info", label: "信息" },
];

const STATUS_OPTIONS = [
  { value: "open", label: "未处理" },
  { value: "ack", label: "已确认" },
  { value: "snoozed", label: "已挂起" },
  { value: "deferred", label: "已延后" },
];

const HANDLE_ITEMS: MenuProps["items"] = [
  { key: "ack:", label: "确认" },
  { type: "divider" },
  { key: "snooze:60", label: "挂起 1 小时" },
  { key: "snooze:240", label: "挂起 4 小时" },
  { key: "snooze:1440", label: "挂起 24 小时" },
  { key: "snooze:0", label: "挂起（不限期，手动恢复）" },
  { type: "divider" },
  { key: "defer:30", label: "延后 30 分钟再提醒" },
  { key: "defer:120", label: "延后 2 小时再提醒" },
  { key: "defer:1440", label: "延后 24 小时再提醒" },
  { type: "divider" },
  { key: "resume:", label: "恢复未处理" },
];

function statusTag(h?: AlertHandling | null) {
  if (!h) return <Tag>未处理</Tag>;
  if (h.status === "ack") {
    return (
      <Tooltip title={`${h.handledBy} 于 ${formatApiTime(h.handledAt)} 确认`}>
        <Tag color="blue">已确认</Tag>
      </Tooltip>
    );
  }
  const label = h.status === "snoozed" ? "已挂起" : "已延后";
  const text = h.expiresAt ? `${label}至 ${formatApiTime(h.expiresAt)}` : `${label}（不限期）`;
  return (
    <Tooltip title={`${h.handledBy} 于 ${formatApiTime(h.handledAt)} 处理`}>
      <Tag color={h.status === "snoozed" ? "orange" : "purple"}>{text}</Tag>
    </Tooltip>
  );
}

export function AlertsPage() {
  // 活跃告警走共享 hook（与顶部条/菜单点同源，全局 30s 轮询）
  const { alerts: activeAlerts, loading: activeLoading, refresh } = useActiveAlerts();
  const writable = canWrite(getUser());

  // 历史告警单独拉取（不进共享缓存），按需查看
  const [showHistory, setShowHistory] = useState(false);
  const [historyAlerts, setHistoryAlerts] = useState<AlertEvent[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);

  const loadHistory = async () => {
    setHistoryLoading(true);
    try {
      setHistoryAlerts(await fetchAlertsOnce(false));
    } catch (e) {
      message.error(String(e));
    } finally {
      setHistoryLoading(false);
    }
  };

  useEffect(() => {
    if (showHistory) void loadHistory();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [showHistory]);

  const alerts = showHistory ? historyAlerts : activeAlerts;
  const loading = showHistory ? historyLoading : activeLoading;

  const [level, setLevel] = useState<string | undefined>();
  const [typeFilter, setTypeFilter] = useState<string | undefined>();
  const [statusFilter, setStatusFilter] = useState<string | undefined>();
  const [keyword, setKeyword] = useState("");

  const typeOptions = useMemo(() => {
    const set = new Set(alerts.map((a) => a.type));
    return [...set].map((t) => ({ value: t, label: alertTypeLabel(t) }));
  }, [alerts]);

  const filtered = useMemo(
    () =>
      alerts.filter((a) => {
        if (level && a.level !== level) return false;
        if (typeFilter && a.type !== typeFilter) return false;
        if (statusFilter === "open" && a.handling) return false;
        if (statusFilter && statusFilter !== "open" && a.handling?.status !== statusFilter)
          return false;
        if (keyword && !`${a.message} ${a.type}`.toLowerCase().includes(keyword.toLowerCase())) return false;
        return true;
      }),
    [alerts, level, typeFilter, statusFilter, keyword]
  );

  const clearAll = async () => {
    try {
      await apiDelete("/admin/alerts");
      message.success("已清空历史告警");
      void refresh();
      if (showHistory) void loadHistory();
    } catch (e) {
      message.error(String(e));
    }
  };

  const handleAlert = async (a: AlertEvent, action: string, minutes: string) => {
    try {
      await apiPost("/admin/alerts/handle", {
        action,
        dedup_key: a.dedupKey ?? null,
        alert_type: a.type,
        minutes: minutes ? Number(minutes) : null,
      });
      const label =
        action === "ack"
          ? "已确认"
          : action === "resume"
            ? "已恢复未处理"
            : action === "snooze"
              ? "已挂起"
              : "已延后";
      message.success(label);
      void refresh();
    } catch (e) {
      message.error(String(e));
    }
  };

  const columns: ColumnsType<AlertEvent> = [
    {
      title: "级别",
      dataIndex: "level",
      width: 80,
      render: (v: string) => <Tag color={LEVEL_COLOR[v] || "default"}>{v}</Tag>,
    },
    {
      title: "处理状态",
      width: 170,
      render: (_, r) =>
        showHistory ? <span style={{ color: "#999" }}>-</span> : statusTag(r.handling),
    },
    {
      title: "类型",
      dataIndex: "type",
      width: 130,
      render: (t: string) => {
        const cat = alertCategory(t);
        const color =
          cat === "socks" ? "volcano" : cat === "node" ? "blue" : cat === "client" ? "gold" : "default";
        return <Tag color={color}>{alertTypeLabel(t)}</Tag>;
      },
    },
    {
      title: "关联对象",
      width: 150,
      render: (_, r) => (
        <Space size={4} wrap>
          {r.nodeId != null && (
            <Link to="/nodes">
              <Tag color="blue">#{r.nodeId} 节点</Tag>
            </Link>
          )}
          {r.lineId != null && (
            <Link to="/lines">
              <Tag color="purple">#{r.lineId} 线路</Tag>
            </Link>
          )}
          {r.deviceId != null && (
            <Link to={`/client-devices/${r.deviceId}`}>
              <Tag color="gold">#{r.deviceId} 设备</Tag>
            </Link>
          )}
          {r.nodeId == null && r.lineId == null && r.deviceId == null && <span style={{ color: "#999" }}>-</span>}
        </Space>
      ),
    },
    { title: "消息", dataIndex: "message", ellipsis: true },
    {
      title: "时间",
      dataIndex: "createdAt",
      width: 170,
      render: (v: string) => formatApiTime(v),
    },
  ];

  if (!showHistory) {
    columns.push({
      title: "操作",
      width: 90,
      fixed: "right",
      render: (_, r) =>
        writable ? (
          <Dropdown
            menu={{
              items: HANDLE_ITEMS,
              onClick: ({ key }) => {
                const [action, minutes] = key.split(":");
                void handleAlert(r, action, minutes);
              },
            }}
          >
            <Button size="small">
              处理 <DownOutlined />
            </Button>
          </Dropdown>
        ) : null,
    });
  }

  return (
    <div>
      <Card>
        <Space wrap>
          <Button
            icon={<ReloadOutlined />}
            onClick={() => (showHistory ? loadHistory() : refresh())}
          >
            刷新
          </Button>
          <Checkbox checked={showHistory} onChange={(e) => setShowHistory(e.target.checked)}>
            显示历史告警
          </Checkbox>
          <Select
            allowClear
            placeholder="级别"
            style={{ width: 120 }}
            value={level}
            onChange={setLevel}
            options={LEVEL_OPTIONS}
          />
          {!showHistory && (
            <Select
              allowClear
              placeholder="处理状态"
              style={{ width: 130 }}
              value={statusFilter}
              onChange={setStatusFilter}
              options={STATUS_OPTIONS}
            />
          )}
          <Select
            allowClear
            placeholder="类型"
            style={{ width: 160 }}
            value={typeFilter}
            onChange={setTypeFilter}
            options={typeOptions}
          />
          <Input.Search
            allowClear
            placeholder="搜索消息 / 类型"
            style={{ width: 220 }}
            onSearch={setKeyword}
            onChange={(e) => setKeyword(e.target.value)}
          />
          {writable && (
            <Popconfirm title="确认清空所有历史告警？" onConfirm={clearAll} okText="清空" cancelText="取消">
              <Button danger>清空告警</Button>
            </Popconfirm>
          )}
        </Space>
      </Card>
      <Card style={{ marginTop: 16 }} title={`告警列表（${filtered.length}）`}>
        <Table
          rowKey="id"
          size="small"
          loading={loading}
          dataSource={filtered}
          columns={columns}
          scroll={{ x: 1000 }}
          pagination={{ pageSize: 20, showSizeChanger: true, showTotal: (t) => `共 ${t} 条` }}
          locale={{ emptyText: <Empty description="暂无告警" /> }}
        />
      </Card>
    </div>
  );
}
