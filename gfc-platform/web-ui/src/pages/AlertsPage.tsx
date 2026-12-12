import { ReloadOutlined } from "@ant-design/icons";
import {
  Button,
  Card,
  Checkbox,
  Empty,
  Input,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { apiDelete } from "../api/client";
import { getUser } from "../api/auth";
import { canWrite } from "../utils/permissions";
import { formatApiTime } from "../utils/datetime";
import { alertCategory, alertTypeLabel, type AlertEvent } from "../types";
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
        if (keyword && !`${a.message} ${a.type}`.toLowerCase().includes(keyword.toLowerCase())) return false;
        return true;
      }),
    [alerts, level, typeFilter, keyword]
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

  const columns: ColumnsType<AlertEvent> = [
    {
      title: "级别",
      dataIndex: "level",
      width: 80,
      render: (v: string) => <Tag color={LEVEL_COLOR[v] || "default"}>{v}</Tag>,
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
          pagination={{ pageSize: 20, showSizeChanger: true, showTotal: (t) => `共 ${t} 条` }}
          locale={{ emptyText: <Empty description="暂无告警" /> }}
        />
      </Card>
    </div>
  );
}
