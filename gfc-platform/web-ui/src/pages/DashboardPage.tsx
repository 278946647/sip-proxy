import {
  ClusterOutlined,
  DatabaseOutlined,
  GlobalOutlined,
  MobileOutlined,
  PlusOutlined,
} from "@ant-design/icons";
import { Button, Card, Col, Row, Space, Statistic, Table, Tag, Tooltip, Typography } from "antd";
import { useEffect, useState } from "react";
import { useNavigate, Link } from "react-router-dom";
import { formatApiTime } from "../utils/datetime";
import { apiGet } from "../api/client";
import { alertCategory, mapDashboard, type AlertEvent, type NodeRow } from "../types";

function alertTypeLabel(type: string): string {
  if (type.startsWith("socks_down_")) return "SOCKS 故障";
  if (type.startsWith("service_down_")) return `服务 ${type.replace("service_down_", "")}`;
  if (type === "node_offline") return "节点离线";
  if (type === "client_egress_drift") return "出口漂移";
  if (type === "config_apply_failed") return "配置失败";
  return type;
}

function countSuffix(ok: number, bad: number, okLabel: string, badLabel: string) {
  return (
    <span style={{ fontSize: 14, fontWeight: "normal" }}>
      / {okLabel} <span style={{ color: "#3f8600" }}>{ok}</span>
      {bad > 0 && (
        <>
          {" "}
          / {badLabel} <span style={{ color: "#cf1322" }}>{bad}</span>
        </>
      )}
    </span>
  );
}

// 相对时间：在线判定看 2 分钟内是否有心跳，因此这里精确到分钟即可。
function relativeAgo(iso: string | null | undefined): string {
  if (!iso) return "从未上报";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "-";
  const sec = Math.max(0, Math.round((Date.now() - t) / 1000));
  if (sec < 90) return "刚刚";
  const min = Math.round(sec / 60);
  if (min < 60) return `${min} 分钟前`;
  const hour = Math.round(min / 60);
  if (hour < 48) return `${hour} 小时前`;
  return `${Math.round(hour / 24)} 天前`;
}

export function DashboardPage() {
  const nav = useNavigate();
  const [stats, setStats] = useState({
    nodeTotal: 0,
    nodeOnline: 0,
    lineTotal: 0,
    lineActive: 0,
    socksTotal: 0,
    socksOnline: 0,
    socksOffline: 0,
    alertOpen: 0,
    socksAlertOpen: 0,
  });
  const [nodes, setNodes] = useState<NodeRow[]>([]);
  const [alerts, setAlerts] = useState<AlertEvent[]>([]);

  useEffect(() => {
    const load = async () => {
      const d = await apiGet<Record<string, unknown>>("/admin/dashboard");
      setStats(mapDashboard(d));
      setNodes(await apiGet<NodeRow[]>("/admin/nodes"));
      const a = await apiGet<Record<string, unknown>[]>("/admin/alerts?limit=50&active_only=true");
      const mapped = a.map((x) => ({
        id: x.id as number,
        nodeId: x.node_id as number | null,
        lineId: x.line_id as number | null,
        deviceId: (x.device_id as number | null) ?? null,
        level: x.level as string,
        type: x.type as string,
        message: x.message as string,
        createdAt: x.created_at as string,
      }));
      mapped.sort((x, y) => {
        const xs = alertCategory(x.type) === "socks" ? 0 : 1;
        const ys = alertCategory(y.type) === "socks" ? 0 : 1;
        if (xs !== ys) return xs - ys;
        return new Date(y.createdAt).getTime() - new Date(x.createdAt).getTime();
      });
      setAlerts(mapped.slice(0, 10));
    };
    void load();
    const t = setInterval(() => void load(), 5000);
    return () => clearInterval(t);
  }, []);

  return (
    <div>
      <Typography.Title level={4} style={{ marginTop: 0 }}>
        仪表盘
      </Typography.Title>

      <Row gutter={16}>
        <Col span={6}>
          <Card className="gfc-stat-card">
            <Statistic
              title="转发节点"
              value={stats.nodeTotal}
              suffix={countSuffix(
                stats.nodeOnline,
                stats.nodeTotal - stats.nodeOnline,
                "在线",
                "离线"
              )}
            />
          </Card>
        </Col>
        <Col span={6}>
          <Card className="gfc-stat-card">
            <Statistic
              title="客户线路"
              value={stats.lineTotal}
              suffix={countSuffix(
                stats.lineActive,
                stats.lineTotal - stats.lineActive,
                "激活",
                "未激活"
              )}
            />
          </Card>
        </Col>
        <Col span={6}>
          <Card className="gfc-stat-card">
            <Statistic
              title="SOCKS 代理"
              value={stats.socksTotal}
              suffix={countSuffix(stats.socksOnline, stats.socksOffline, "在线", "离线")}
            />
          </Card>
        </Col>
        <Col span={6}>
          <Card className="gfc-stat-card">
            <Statistic
              title="待处理告警"
              value={stats.alertOpen}
              suffix={
                stats.socksAlertOpen > 0 ? (
                  <span style={{ fontSize: 14 }}>含 SOCKS {stats.socksAlertOpen}</span>
                ) : undefined
              }
              valueStyle={{ color: stats.alertOpen ? "#cf1322" : undefined }}
            />
          </Card>
        </Col>
      </Row>

      <Card size="small" style={{ marginTop: 16 }}>
        <Space wrap>
          <span style={{ color: "#888" }}>快捷入口：</span>
          <Button icon={<PlusOutlined />} onClick={() => nav("/nodes")}>
            转发节点
          </Button>
          <Button icon={<GlobalOutlined />} onClick={() => nav("/lines")}>
            代理线路
          </Button>
          <Button icon={<MobileOutlined />} onClick={() => nav("/client-devices")}>
            客户端
          </Button>
          <Button icon={<DatabaseOutlined />} onClick={() => nav("/object-groups")}>
            对象目录
          </Button>
        </Space>
      </Card>

      <Row gutter={16} style={{ marginTop: 16 }}>
        <Col span={14}>
          <Card
            title={
              <Space>
                <ClusterOutlined />
                节点健康
              </Space>
            }
            extra={<Typography.Text type="secondary">在线 = 2 分钟内有心跳</Typography.Text>}
          >
            <Table
              size="small"
              rowKey="id"
              pagination={false}
              dataSource={nodes}
              columns={[
                { title: "名称", dataIndex: "name" },
                { title: "Region", dataIndex: "region", width: 110 },
                {
                  title: "状态",
                  width: 90,
                  render: (_, r) =>
                    r.online ? (
                      <Tag color="green">在线</Tag>
                    ) : (
                      <Tooltip title="离线仅表示心跳中断，不代表转发流量异常">
                        <Tag color="red">离线</Tag>
                      </Tooltip>
                    ),
                },
                {
                  title: "最近心跳",
                  dataIndex: "lastSeenAt",
                  render: (v: string | null) => (
                    <Tooltip title={v ? formatApiTime(v) : "平台从未收到该节点心跳"}>
                      {relativeAgo(v)}
                    </Tooltip>
                  ),
                },
              ]}
            />
          </Card>
        </Col>
        <Col span={10}>
          <Card title="最近告警">
            <Table
              size="small"
              rowKey="id"
              pagination={false}
              dataSource={alerts}
              columns={[
                {
                  title: "级别",
                  dataIndex: "level",
                  width: 72,
                  render: (v: string) => (
                    <Tag color={v === "critical" ? "red" : v === "warn" ? "orange" : "blue"}>
                      {v}
                    </Tag>
                  ),
                },
                {
                  title: "类型",
                  dataIndex: "type",
                  width: 100,
                  render: (t: string) => {
                    const cat = alertCategory(t);
                    const color =
                      cat === "socks"
                        ? "volcano"
                        : cat === "node"
                          ? "blue"
                          : cat === "client"
                            ? "gold"
                            : "default";
                    return <Tag color={color}>{alertTypeLabel(t)}</Tag>;
                  },
                },
                {
                  title: "设备",
                  dataIndex: "deviceId",
                  width: 72,
                  render: (v: number | null) =>
                    v ? <Link to={`/client-devices/${v}`}>#{v}</Link> : "-",
                },
                { title: "消息", dataIndex: "message", ellipsis: true },
                {
                  title: "时间",
                  dataIndex: "createdAt",
                  width: 92,
                  render: (v: string) => formatApiTime(v, "MM-DD HH:mm"),
                },
              ]}
            />
          </Card>
        </Col>
      </Row>
    </div>
  );
}
