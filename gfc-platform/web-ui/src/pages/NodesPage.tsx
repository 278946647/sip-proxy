import {
  Alert,
  Button,
  Card,
  Checkbox,
  Descriptions,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Steps,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  message,
} from "antd";
import { MinusCircleOutlined, PlusOutlined as PlusIcon } from "@ant-design/icons";
import { useEffect, useMemo, useRef, useState } from "react";
import { apiDelete, apiGet, apiPatch, apiPost, apiPut } from "../api/client";
import { getUser } from "../api/auth";
import { canWrite, permissionsFromUser } from "../utils/permissions";
import { formatApiTime } from "../utils/datetime";
import { copyToClipboard } from "../utils/clipboard";
import { formatBytes } from "../components/TrafficChart";
import { trafficUsageLabel, trafficUsageTagColor } from "../types";
import type { StaticRoute } from "../types";

type VpnSummary = {
  enabled: boolean;
  remote: string | null;
  port: number;
  proto: string;
  dev: string;
  remoteNetworks: string[];
  tunnelNetwork: string | null;
  autoStaticRoutes: boolean;
  authMode: string;
  hasCerts: boolean;
  hasStaticKey: boolean;
};

type SystemDisk = {
  path?: string;
  total_bytes?: number;
  used_bytes?: number;
  percent?: number | null;
  inode_percent?: number | null;
};

type SystemMetrics = {
  cpu_percent?: number | null;
  cpu_count?: number | null;
  load1?: number | null;
  load5?: number | null;
  load15?: number | null;
  mem_percent?: number | null;
  mem_used_bytes?: number | null;
  mem_total_bytes?: number | null;
  swap_percent?: number | null;
  disk_root?: SystemDisk | null;
  disk_var?: SystemDisk | null;
  uptime_seconds?: number | null;
};

type HealthSample = {
  id: number;
  sampledAt: string;
  cpuPercent: number | null;
  memPercent: number | null;
  diskPercent: number | null;
};

const AGENT_HEALTH_MIN_VERSION = "0.4.0";
const AGENT_UPDATE_CMD =
  "cd /opt/sip-proxy && sudo git pull && cd gfc-platform && sudo bash deploy/node/install.sh --yes --skip-verify";

function usageColor(pct?: number | null) {
  if (pct == null) return "default";
  if (pct >= 95) return "red";
  if (pct >= 85) return "orange";
  return "green";
}

function usageText(pct?: number | null) {
  return pct == null ? "未上报" : `${Math.round(pct)}%`;
}

function agentNeedsUpgrade(version: string | null) {
  if (!version) return false;
  const cur = version.split(".").map((x) => Number(x) || 0);
  const min = AGENT_HEALTH_MIN_VERSION.split(".").map((x) => Number(x) || 0);
  for (let i = 0; i < min.length; i += 1) {
    const c = cur[i] ?? 0;
    const m = min[i] ?? 0;
    if (c > m) return false;
    if (c < m) return true;
  }
  return false;
}

function Sparkline({ values, color }: { values: (number | null)[]; color: string }) {
  const points = values.filter((v): v is number => v != null);
  if (points.length < 2) {
    return <Typography.Text type="secondary">数据不足（每 10 分钟采样一次，至少需要 2 个点）</Typography.Text>;
  }
  const w = 560;
  const h = 80;
  const pad = 4;
  const path = points
    .map((v, i) => {
      const x = pad + (i / (points.length - 1)) * (w - 2 * pad);
      const y = h - pad - (Math.min(100, Math.max(0, v)) / 100) * (h - 2 * pad);
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
  return (
    <svg
      width="100%"
      viewBox={`0 0 ${w} ${h}`}
      preserveAspectRatio="none"
      style={{ background: "#fafafa", borderRadius: 6, display: "block" }}
    >
      <line x1={pad} y1={h / 2} x2={w - pad} y2={h / 2} stroke="#eee" strokeWidth={1} />
      <polyline fill="none" stroke={color} strokeWidth={2} points={path} />
    </svg>
  );
}

type NodeRow = {
  id: number;
  nodeKey: string;
  name: string;
  region: string;
  publicIp: string | null;
  // 出口探针：false 表示节点境外出口被阻断（可解析但请求被重置），平台会拦截新激活
  egressOk: boolean;
  egressReason: string | null;
  egressCheckedAt: string | null;
  online: boolean;
  heartbeatSeen: boolean;
  connectMode: string;
  vpnSummary: VpnSummary | null;
  agentVersion: string | null;
  currentConfigVersion: string | null;
  lastSeenAt: string | null;
  createdAt: string | null;
  staticRoutes: StaticRoute[];
  lastMetrics: {
    services?: Record<string, { active: boolean; status: string; message?: string | null }>;
    system?: SystemMetrics;
    dns?: {
      ok?: Record<string, boolean>;
      fallback_active?: string[];
      fallback_total?: number;
      updated_at?: number;
    };
  } | null;
  monthlyQuotaGb: number | null;
  quotaUsedPercent: number | null;
  vlessListenPort: number;
  awgListenPort: number;
};

type VpnConfig = {
  enabled?: boolean;
  auth_mode?: string;
  remote?: string;
  port?: number;
  proto?: string;
  dev?: string;
  ca?: string;
  cert?: string;
  key?: string;
  static_key?: string;
  tls_auth?: string | null;
  extra_config?: string | null;
  remote_networks?: string[];
  tunnel_network?: string | null;
  auto_static_routes?: boolean;
};

export function NodesPage() {
  const [nodes, setNodes] = useState<NodeRow[]>([]);
  const [detailOpen, setDetailOpen] = useState(false);
  const [detailNode, setDetailNode] = useState<NodeRow | null>(null);
  const [editOpen, setEditOpen] = useState(false);
  const [vpnOpen, setVpnOpen] = useState(false);
  const [vyosOpen, setVyosOpen] = useState(false);
  const [vyosText, setVyosText] = useState("");
  const [routesOpen, setRoutesOpen] = useState(false);
  const [current, setCurrent] = useState<NodeRow | null>(null);
  const [pkiLoading, setPkiLoading] = useState(false);
  const [staticKeyLoading, setStaticKeyLoading] = useState(false);
  const [healthNode, setHealthNode] = useState<NodeRow | null>(null);
  const [healthSamples, setHealthSamples] = useState<HealthSample[]>([]);
  const [healthLoading, setHealthLoading] = useState(false);
  const [form] = Form.useForm();
  const [vpnForm] = Form.useForm();
  const [routesForm] = Form.useForm();
  const [addOpen, setAddOpen] = useState(false);
  const [addLoading, setAddLoading] = useState(false);
  const [addCmd, setAddCmd] = useState("");
  const [addForm] = Form.useForm();
  const [addPhase, setAddPhase] = useState<"form" | "waiting">("form");
  const [waitNodeName, setWaitNodeName] = useState("");
  const [waitStartedAt, setWaitStartedAt] = useState(0);
  const [waitBaselineIds, setWaitBaselineIds] = useState<number[]>([]);
  const [waitNode, setWaitNode] = useState<NodeRow | null>(null);
  const [heartbeatOk, setHeartbeatOk] = useState(false);
  const [nowTs, setNowTs] = useState(() => Date.now());
  const lastSeenRef = useRef<string | null | undefined>(undefined);
  const addPortsAppliedRef = useRef(false);
  const perms = permissionsFromUser(getUser());
  const writable = canWrite(getUser());
  const isAdmin = getUser()?.role === "admin";
  const defaultApiUrl = useMemo(() => {
    const scheme = window.location.protocol === "https:" ? "https" : "http";
    return `${scheme}://${window.location.hostname}:8181`;
  }, []);
  const defaultRepoUrl = "https://github.com/278946647/sip-proxy.git";

  const openAddNodeModal = async () => {
    if (!isAdmin) {
      message.error("仅管理员可生成转发节点安装命令");
      return;
    }
    setAddOpen(true);
    setAddCmd("");
    setAddPhase("form");
    setWaitNode(null);
    setHeartbeatOk(false);
    lastSeenRef.current = undefined;
    addPortsAppliedRef.current = false;
    setAddLoading(true);
    try {
      const s = await apiGet<{ bootstrap_tokens: string }>("/admin/settings/security");
      const tokens = (s.bootstrap_tokens || "")
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean);
      const primary = tokens[0] || "";
      const defaultNodeName = `gfc-node-${Math.floor(Date.now() / 1000)}`;
      await addForm.resetFields();
      addForm.setFieldsValue({
        repoUrl: defaultRepoUrl,
        nodeName: defaultNodeName,
        region: "ap-southeast-1",
        serverUrl: defaultApiUrl,
        serverUrlFallback: "",
        bootstrapToken: primary,
        tproxyIface: "",
        snatIface: "",
        vlessPort: 1443,
        awgPort: 51820,
      });
      if (!primary) {
        message.warning("Bootstrap Token 未配置或为空，请先在「平台安全」里确认");
      }
    } catch (e) {
      message.error(String(e));
      setAddOpen(false);
    } finally {
      setAddLoading(false);
    }
  };

  const buildInstallCommand = (v: {
    repoUrl: string;
    serverUrl: string;
    serverUrlFallback?: string;
    bootstrapToken: string;
    nodeName: string;
    region: string;
    tproxyIface: string;
    snatIface: string;
  }) => {
    // Single-quote escape for bash:  'foo'"'"'bar'
    const shEscape = (value: string) => `'${value.replace(/'/g, `'"'"'`)}'`;
    const repoUrl = v.repoUrl.trim();
    const serverUrl = v.serverUrl.trim();
    const serverUrlFallback = (v.serverUrlFallback || "").trim();
    const bootstrapToken = v.bootstrapToken.trim();
    const nodeName = v.nodeName.trim();
    const region = v.region.trim();
    const tproxyIface = v.tproxyIface.trim();
    const snatIface = v.snatIface.trim();

    // Bootstrap Token 是“转发节点激活”所需的唯一凭证（install.sh 内会写入 /etc/gfc-node/gfc.env）。
    // 统一目录：源码拉到 /opt/sip-proxy；运行目录默认 /opt/gfc-node。
    return [
      "sudo apt-get update -qq",
      "sudo apt-get install -y -qq git",
      `if [ -d /opt/sip-proxy/.git ]; then git -C /opt/sip-proxy pull origin main; else git clone ${shEscape(repoUrl)} /opt/sip-proxy; fi`,
      "cd /opt/sip-proxy/gfc-platform",
      [
        `SERVER_URL=${shEscape(serverUrl)}`,
        `SERVER_URL_FALLBACK=${shEscape(serverUrlFallback)}`,
        `BOOTSTRAP_TOKEN=${shEscape(bootstrapToken)}`,
        `NODE_NAME=${shEscape(nodeName)}`,
        `REGION=${shEscape(region)}`,
        `GFC_TPROXY_IFACE=${shEscape(tproxyIface)}`,
        `GFC_SNAT_IFACE=${shEscape(snatIface)}`,
        "bash deploy/node/install.sh --yes",
      ].join(" "),
    ].join(" && ");
  };

  const openHealthTrend = async (r: NodeRow) => {
    setHealthNode(r);
    setHealthLoading(true);
    setHealthSamples([]);
    try {
      const res = await apiGet<Record<string, unknown>[]>(
        `/admin/nodes/${r.id}/health-samples?hours=24&limit=500`
      );
      setHealthSamples(
        res.map((x) => ({
          id: x.id as number,
          sampledAt: x.sampled_at as string,
          cpuPercent: (x.cpu_percent as number | null) ?? null,
          memPercent: (x.mem_percent as number | null) ?? null,
          diskPercent: (x.disk_percent as number | null) ?? null,
        }))
      );
    } catch (e) {
      message.error(String(e));
    } finally {
      setHealthLoading(false);
    }
  };

  const load = async () => {    const rows = await apiGet<Record<string, unknown>[]>("/admin/nodes");
    setNodes(
      rows.map((r) => ({
        id: r.id as number,
        nodeKey: (r.nodeKey as string) || "",
        name: r.name as string,
        region: r.region as string,
        publicIp: (r.publicIp as string) || null,
        egressOk: r.egressOk !== false,
        egressReason: (r.egressReason as string) || null,
        egressCheckedAt: (r.egressCheckedAt as string) || null,
        online: r.online as boolean,
        heartbeatSeen: r.heartbeatSeen === true,
        createdAt: (r.createdAt as string) || null,
        connectMode: (r.connectMode as string) || "ethernet",
        vpnSummary: (r.vpnSummary as VpnSummary) || null,
        agentVersion: r.agentVersion as string | null,
        currentConfigVersion: r.currentConfigVersion as string | null,
        lastSeenAt: r.lastSeenAt as string | null,
        staticRoutes: (r.staticRoutes as StaticRoute[]) || [],
        lastMetrics: r.lastMetrics as NodeRow["lastMetrics"],
        monthlyQuotaGb: (r.monthlyQuotaGb as number | null) ?? null,
        quotaUsedPercent: (r.quotaUsedPercent as number | null) ?? null,
        vlessListenPort: (r.vlessListenPort as number) || 1443,
        awgListenPort: (r.awgListenPort as number) || 51820,
      }))
    );
  };

  const suggestTunnelNetwork = async (nodeId: number) => {
    const res = await apiGet<{
      tunnelNetwork: string;
      vyosTunnelIp: string;
      nodeTunnelIp: string;
      pool: string;
    }>(`/admin/nodes/${nodeId}/vpn/tunnel-suggest`);
    vpnForm.setFieldValue("tunnelNetwork", res.tunnelNetwork);
    message.info(`建议网段 ${res.tunnelNetwork}（VyOS ${res.vyosTunnelIp} ↔ 节点 ${res.nodeTunnelIp}）`);
    return res.tunnelNetwork;
  };

  const openVpnModal = async (r: NodeRow) => {
    setCurrent(r);
    try {
      const detail = await apiGet<Record<string, unknown>>(`/admin/nodes/${r.id}`);
      const vpn = detail.vpnConfig as VpnConfig | null;
      const suggested = vpn?.tunnel_network
        ? null
        : await apiGet<{ tunnelNetwork: string }>(`/admin/nodes/${r.id}/vpn/tunnel-suggest`);
      if (vpn) {
        vpnForm.setFieldsValue({
          authMode: vpn.auth_mode ?? "pki",
          remote: vpn.remote,
          port: vpn.port ?? 1194,
          proto: vpn.proto ?? "udp",
          dev: vpn.dev ?? "tun0",
          ca: vpn.ca,
          cert: vpn.cert,
          key: vpn.key,
          staticKey: vpn.static_key,
          tlsAuth: vpn.tls_auth,
          extraConfig: vpn.extra_config,
          tunnelNetwork: vpn.tunnel_network ?? suggested?.tunnelNetwork ?? "",
          autoStaticRoutes: vpn.auto_static_routes !== false,
          remoteNetworks:
            vpn.remote_networks && vpn.remote_networks.length > 0
              ? vpn.remote_networks
              : [""],
        });
      } else {
        vpnForm.resetFields();
        vpnForm.setFieldsValue({
          authMode: "pki",
          port: 1194,
          proto: "udp",
          dev: "tun0",
          tunnelNetwork: suggested?.tunnelNetwork ?? "",
          autoStaticRoutes: true,
          remoteNetworks: [""],
        });
      }
      setVpnOpen(true);
    } catch (e) {
      message.error(String(e));
    }
  };

  const dupNames = useMemo(() => {
    const c = new Map<string, number>();
    nodes.forEach((n) => c.set(n.name, (c.get(n.name) || 0) + 1));
    return new Set([...c.entries()].filter(([, n]) => n > 1).map(([k]) => k));
  }, [nodes]);

  useEffect(() => {
    void load().catch((e) => message.error(String(e)));
    const t = setInterval(() => void load(), 5000);
    return () => clearInterval(t);
  }, []);

  // 「添加节点」等待上线：监听安装后新出现的同名节点及心跳
  useEffect(() => {
    if (addPhase !== "waiting") return;
    const found = nodes
      .filter((n) => n.name === waitNodeName && !waitBaselineIds.includes(n.id))
      .sort((a, b) => b.id - a.id);
    const node = found[0] ?? null;
    setWaitNode(node);
    if (!node) return;
    if (!addPortsAppliedRef.current) {
      addPortsAppliedRef.current = true;
      const v = addForm.getFieldsValue();
      if (v.vlessPort && v.awgPort) {
        apiPatch(`/admin/nodes/${node.id}`, {
          vless_listen_port: v.vlessPort,
          awg_listen_port: v.awgPort,
        })
          .then(() => {
            message.success(`已应用端口：VLESS ${v.vlessPort} / AWG ${v.awgPort}`);
            void load();
          })
          .catch((e) => message.error(`应用端口失败：${String(e)}`));
      }
    }
    if (node.heartbeatSeen) setHeartbeatOk(true);
    if (
      node.lastSeenAt &&
      lastSeenRef.current !== undefined &&
      node.lastSeenAt !== lastSeenRef.current
    ) {
      setHeartbeatOk(true);
    }
    lastSeenRef.current = node.lastSeenAt;
  }, [nodes, addPhase, waitNodeName, waitBaselineIds]);

  useEffect(() => {
    if (addPhase !== "waiting") return;
    const t = setInterval(() => setNowTs(Date.now()), 1000);
    return () => clearInterval(t);
  }, [addPhase]);

  const waitElapsed = addPhase === "waiting" ? Math.max(0, Math.floor((nowTs - waitStartedAt) / 1000)) : 0;
  const formatWaitElapsed = (s: number) => `${Math.floor(s / 60)} 分 ${s % 60} 秒`;

  return (
    <div>
      <div
        style={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          marginBottom: 16,
          gap: 12,
        }}
      >
        <Typography.Title level={4} style={{ margin: 0 }}>
          转发节点管理
        </Typography.Title>
        {isAdmin && perms.canDeleteStructural && (
          <Button type="primary" icon={<PlusIcon />} onClick={() => void openAddNodeModal()}>
            添加转发节点
          </Button>
        )}
      </div>
      <Tabs
        defaultActiveKey="nodes"
        items={[
          {
            key: "nodes",
            label: "节点与线路",
            children: (
              <>
      <Card>
        <Table
          rowKey="id"
          dataSource={nodes}
          columns={[
            { title: "ID", dataIndex: "id", width: 56 },
            {
              title: "名称",
              render: (_, r) => (
                <Space>
                  {r.name}
                  {dupNames.has(r.name) && (
                    <Tooltip title="存在同名节点，请用 ID / 公网 IP 区分">
                      <Tag color="orange">重名</Tag>
                    </Tooltip>
                  )}
                </Space>
              ),
            },
            { title: "公网 IP", dataIndex: "publicIp", render: (v) => v || "-" },
            {
              title: "出口",
              render: (_, r) =>
                r.egressOk ? (
                  <Tag color="green">正常</Tag>
                ) : (
                  <Tooltip
                    title={`${r.egressReason || "探针失败"}${
                      r.egressCheckedAt ? ` · ${new Date(r.egressCheckedAt).toLocaleString()}` : ""
                    }；该节点会拦截新设备激活`}
                  >
                    <Tag color="red">被阻断</Tag>
                  </Tooltip>
                ),
            },
            {
              title: "端口",
              render: (_, r) => (
                <Tooltip title={`VLESS/Reality TCP ${r.vlessListenPort} · AWG UDP ${r.awgListenPort}`}>
                  <span style={{ fontFamily: "monospace" }}>
                    V {r.vlessListenPort} · A {r.awgListenPort}
                  </span>
                </Tooltip>
              ),
            },
            { title: "Region", dataIndex: "region" },
            {
              title: "连通",
              render: (_, r) =>
                r.online ? <Tag color="green">在线</Tag> : <Tag color="red">离线</Tag>,
            },
            {
              title: "资源",
              render: (_, r) => {
                const sys = r.lastMetrics?.system;
                if (!sys) {
                  return (
                    <Tooltip title="节点 Agent 未上报系统指标，需升级到 0.4.0 及以上">
                      <Tag>未上报</Tag>
                    </Tooltip>
                  );
                }
                const items = [
                  { label: "CPU", pct: sys.cpu_percent },
                  { label: "内存", pct: sys.mem_percent },
                  { label: "磁盘", pct: sys.disk_root?.percent },
                ];
                const top = items.reduce(
                  (a, b) => (b.pct != null && (a.pct == null || b.pct > a.pct) ? b : a),
                );
                return (
                  <Tooltip
                    title={`CPU ${usageText(sys.cpu_percent)} · 内存 ${usageText(
                      sys.mem_percent
                    )} · 磁盘 ${usageText(sys.disk_root?.percent)}`}
                  >
                    <Tag color={usageColor(top.pct)}>
                      {top.label} {usageText(top.pct)}
                    </Tag>
                  </Tooltip>
                );
              },
            },
            {
              title: "流量用度",
              render: (_, r) => {
                const label = trafficUsageLabel(r);
                const hasQuota = Boolean(r.monthlyQuotaGb);
                const pct = hasQuota ? r.quotaUsedPercent : null;
                return (
                  <Tag color={trafficUsageTagColor(pct, hasQuota)}>{label}</Tag>
                );
              },
            },
            {
              title: "操作",
              render: (_, r) => (
                <Space wrap>
                  <Button
                    type="link"
                    onClick={() => {
                      setDetailNode(r);
                      setDetailOpen(true);
                    }}
                  >
                    详情
                  </Button>
                  {writable && (
                  <Button
                    type="link"
                    onClick={() => {
                      setCurrent(r);
                      form.setFieldsValue({
                        name: r.name,
                        region: r.region,
                        connectMode: r.connectMode,
                        vlessPort: r.vlessListenPort,
                        awgPort: r.awgListenPort,
                      });
                      setEditOpen(true);
                    }}
                  >
                    改名/模式
                  </Button>
                  )}
                  {perms.canDeleteStructural && (
                  <>
                  <Button
                    type="link"
                    onClick={() => {
                      setCurrent(r);
                      routesForm.setFieldsValue({
                        routes: r.staticRoutes.length
                          ? r.staticRoutes
                          : [{ prefix: "", next_hop: "", device: "", comment: "" }],
                      });
                      setRoutesOpen(true);
                    }}
                  >
                    回程路由
                  </Button>
                  <Button type="link" onClick={() => void openVpnModal(r)}>
                    OpenVPN
                  </Button>
                  {!r.online && (
                    <Popconfirm
                      title={`删除节点 #${r.id}？`}
                      description="仅可删除无线路绑定的离线节点"
                      onConfirm={async () => {
                        try {
                          await apiDelete(`/admin/nodes/${r.id}`);
                          message.success("已删除");
                          await load();
                        } catch (e) {
                          message.error(String(e));
                        }
                      }}
                    >
                      <Button type="link" danger>
                        删除
                      </Button>
                    </Popconfirm>
                  )}
                  </>
                  )}
                </Space>
              ),
            },
          ]}
        />
      </Card>
              </>
            ),
          },
          {
            key: "health",
            label: "健康状态",
            children: (
              <>
                <Card
                  title="资源健康（CPU / 内存 / 磁盘 / inode）"
                  style={{ marginBottom: 16 }}
                  extra={
                    <Typography.Text type="secondary">
                      来自 gfc-node-agent 0.4.0+ 心跳；每 10 分钟落一条趋势采样
                    </Typography.Text>
                  }
                >
                  <Table
                    rowKey="id"
                    dataSource={nodes}
                    pagination={false}
                    scroll={{ x: "max-content" }}
                    columns={[
                      { title: "节点", dataIndex: "name" },
                      {
                        title: "连通",
                        width: 80,
                        render: (_, r) =>
                          r.online ? <Tag color="green">在线</Tag> : <Tag color="red">离线</Tag>,
                      },
                      {
                        title: "CPU",
                        width: 90,
                        render: (_, r) => (
                          <Tag color={usageColor(r.lastMetrics?.system?.cpu_percent)}>
                            {usageText(r.lastMetrics?.system?.cpu_percent)}
                          </Tag>
                        ),
                      },
                      {
                        title: "内存",
                        width: 150,
                        render: (_, r) => {
                          const s = r.lastMetrics?.system;
                          if (!s) return "未上报";
                          return (
                            <Space direction="vertical" size={0}>
                              <Tag color={usageColor(s.mem_percent)}>{usageText(s.mem_percent)}</Tag>
                              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                                {formatBytes(s.mem_used_bytes ?? 0)} /{" "}
                                {formatBytes(s.mem_total_bytes ?? 0)}
                              </Typography.Text>
                            </Space>
                          );
                        },
                      },
                      {
                        title: "磁盘 /",
                        width: 150,
                        render: (_, r) => {
                          const d = r.lastMetrics?.system?.disk_root;
                          if (!d) return "未上报";
                          return (
                            <Space direction="vertical" size={0}>
                              <Tag color={usageColor(d.percent)}>{usageText(d.percent)}</Tag>
                              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                                {formatBytes(d.used_bytes ?? 0)} / {formatBytes(d.total_bytes ?? 0)}
                              </Typography.Text>
                            </Space>
                          );
                        },
                      },
                      {
                        title: "磁盘 /var",
                        width: 150,
                        render: (_, r) => {
                          const d = r.lastMetrics?.system?.disk_var;
                          if (!d) return "-";
                          return (
                            <Space direction="vertical" size={0}>
                              <Tag color={usageColor(d.percent)}>{usageText(d.percent)}</Tag>
                              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                                {formatBytes(d.used_bytes ?? 0)} / {formatBytes(d.total_bytes ?? 0)}
                              </Typography.Text>
                            </Space>
                          );
                        },
                      },
                      {
                        title: "inode",
                        width: 90,
                        render: (_, r) => {
                          const s = r.lastMetrics?.system;
                          const root = s?.disk_root?.inode_percent;
                          const varInode = s?.disk_var?.inode_percent;
                          const maxInode =
                            root == null && varInode == null
                              ? null
                              : Math.max(root ?? -1, varInode ?? -1);
                          return <Tag color={usageColor(maxInode)}>{usageText(maxInode)}</Tag>;
                        },
                      },
                      {
                        title: "负载",
                        width: 90,
                        render: (_, r) => {
                          const v = r.lastMetrics?.system?.load1;
                          return v == null ? "-" : v.toFixed(2);
                        },
                      },
                      {
                        title: "Agent",
                        width: 120,
                        render: (_, r) => (
                          <Space direction="vertical" size={0}>
                            <span>{r.agentVersion || "-"}</span>
                            {agentNeedsUpgrade(r.agentVersion) ? (
                              <Tag color="orange">需升级</Tag>
                            ) : null}
                          </Space>
                        ),
                      },
                      {
                        title: "操作",
                        width: 90,
                        render: (_, r) => (
                          <Button type="link" onClick={() => void openHealthTrend(r)}>
                            24h 趋势
                          </Button>
                        ),
                      },
                    ]}
                    locale={{ emptyText: "暂无节点" }}
                  />
                  <Alert
                    style={{ marginTop: 12 }}
                    type="info"
                    showIcon
                    message={`Agent 升级（CPU/内存/磁盘指标需要 ${AGENT_HEALTH_MIN_VERSION}+）`}
                    description={
                      <div>
                        <Typography.Paragraph type="secondary" style={{ marginBottom: 6 }}>
                          在节点服务器执行以下命令后，约 10 秒内即可在列表看到资源数据：
                        </Typography.Paragraph>
                        <Typography.Text code copyable>
                          {AGENT_UPDATE_CMD}
                        </Typography.Text>
                      </div>
                    }
                  />
                </Card>
                <Card
                  title="节点探活（2 分钟内有心跳视为在线）"
                  style={{ marginBottom: 16 }}
                  extra={
                    <Typography.Text type="secondary">
                      离线只代表心跳中断，不代表转发流量异常
                    </Typography.Text>
                  }
                >
                  <Table
                    rowKey="id"
                    dataSource={nodes}
                    columns={[
                      { title: "节点", dataIndex: "name" },
                      { title: "Region", dataIndex: "region", width: 110 },
                      {
                        title: "状态",
                        width: 90,
                        render: (_, r) =>
                          r.online ? (
                            <Tag color="green">在线</Tag>
                          ) : (
                            <Tooltip title="超过 2 分钟未收到心跳">
                              <Tag color="red">离线</Tag>
                            </Tooltip>
                          ),
                      },
                      { title: "公网 IP", dataIndex: "publicIp", render: (v) => v || "-" },
                      {
                        title: "最近心跳",
                        dataIndex: "lastSeenAt",
                        render: (v) => formatApiTime(v),
                      },
                      {
                        title: "配置版本",
                        dataIndex: "currentConfigVersion",
                        ellipsis: true,
                        render: (v) => v || "-",
                      },
                    ]}
                  />
                </Card>
              </>
            ),
          },
        ]}
      />

      <Modal
        title={
          addPhase === "waiting"
            ? `等待节点上线 — ${waitNodeName}`
            : "添加转发节点（生成一键安装命令）"
        }
        open={addOpen}
        onCancel={() => {
          setAddOpen(false);
          setAddPhase("form");
        }}
        width={920}
        confirmLoading={addLoading}
        okText="生成安装命令"
        footer={
          addPhase === "waiting" ? (
            <Space>
              <Button onClick={() => setAddPhase("form")}>返回修改</Button>
              <Button
                type="primary"
                onClick={() => {
                  setAddOpen(false);
                  setAddPhase("form");
                }}
              >
                关闭
              </Button>
            </Space>
          ) : undefined
        }
        onOk={async () => {
          try {
            const v = await addForm.validateFields();
            const nodeName = (v.nodeName as string).trim();
            setAddCmd(
              buildInstallCommand({
                repoUrl: v.repoUrl,
                serverUrl: v.serverUrl,
                serverUrlFallback: v.serverUrlFallback,
                bootstrapToken: v.bootstrapToken,
                nodeName,
                region: v.region,
                tproxyIface: v.tproxyIface,
                snatIface: v.snatIface,
              })
            );
            setWaitNodeName(nodeName);
            setWaitBaselineIds(nodes.map((n) => n.id));
            setWaitNode(null);
            setHeartbeatOk(false);
            lastSeenRef.current = undefined;
            setWaitStartedAt(Date.now());
            setNowTs(Date.now());
            setAddPhase("waiting");
            message.success("已生成安装命令（请在转发节点上执行）");
          } catch (e) {
            message.error(String(e));
          }
        }}
      >
        {addPhase === "form" ? (
          <>
            <Form form={addForm} layout="vertical">
              <Form.Item name="repoUrl" label="Git 仓库 URL（含 gfc-platform）" rules={[{ required: true }]}>
                <Input />
              </Form.Item>
              <Form.Item name="nodeName" label="节点名称 NODE_NAME" rules={[{ required: true }]}>
                <Input />
              </Form.Item>
              <Form.Item name="region" label="Region" rules={[{ required: true }]}>
                <Input />
              </Form.Item>
              <Form.Item name="serverUrl" label="控制平台 API 地址 SERVER_URL" rules={[{ required: true }]}>
                <Input />
              </Form.Item>
              <Form.Item name="serverUrlFallback" label="备用控制平台 API 地址 SERVER_URL_FALLBACK（可选）">
                <Input />
              </Form.Item>
              <Form.Item
                name="bootstrapToken"
                label="Bootstrap Token（转发节点激活）"
                rules={[{ required: true }]}
              >
                <Input.Password disabled />
              </Form.Item>
              <Form.Item
                name="tproxyIface"
                label="TPROXY 入向网卡 GFC_TPROXY_IFACE（选填；仅以太网/VyOS 接入时需要）"
              >
                <Input placeholder="例如: ens224 / eth0；不接骨干可留空" />
              </Form.Item>
              <Form.Item
                name="snatIface"
                label="SNAT 出口网卡 GFC_SNAT_IFACE（必填）"
                rules={[{ required: true, message: "请填写 SNAT 出口网卡" }]}
              >
                <Input placeholder="例如: eth0 / ens160；如确需自动探测可手填 auto" />
              </Form.Item>
              <Space style={{ display: "flex" }} align="start">
                <Form.Item
                  name="vlessPort"
                  label="VLESS 监听端口"
                  rules={[{ required: true, message: "必填" }]}
                  extra="节点上线后自动应用，默认 1443"
                >
                  <InputNumber min={1} max={65535} style={{ width: 150 }} />
                </Form.Item>
                <Form.Item
                  name="awgPort"
                  label="AWG 监听端口（UDP）"
                  rules={[{ required: true, message: "必填" }]}
                  extra="默认 51820"
                >
                  <InputNumber min={1} max={65535} style={{ width: 150 }} />
                </Form.Item>
              </Space>
              <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
                端口会在节点上线后自动写入并触发一次数据面重建；请提前在云安全组放行 TCP（VLESS）与 UDP（AWG）对应端口。
              </Typography.Paragraph>
            </Form>

            <Typography.Paragraph type="secondary" style={{ marginTop: 14 }}>
              生成命令的源码目录固定为 <code>/opt/sip-proxy</code>，运行目录默认 <code>/opt/gfc-node</code>。
              请将整段命令粘贴到目标转发节点的 shell 执行；安装完成后节点会自动激活并出现在列表中。
            </Typography.Paragraph>
            <Typography.Paragraph type="secondary">
              <code>auto</code> 的含义是由安装脚本按系统 IPv4 默认路由自动识别出网口。为减少多网卡机器误判，平台不再默认填
              <code>auto</code>；如你确认节点只有单一默认出口，可手工填写 <code>auto</code>。
            </Typography.Paragraph>

            <Input.TextArea
              value={addCmd || ""}
              readOnly
              rows={7}
              style={{ fontFamily: "monospace" }}
              placeholder="点击「生成安装命令」后这里会显示可复制的一键命令"
            />
            <Space style={{ marginTop: 10 }}>
              <Button
                disabled={!addCmd}
                onClick={() => {
                  void copyToClipboard(addCmd)
                    .then(() => message.success("已复制"))
                    .catch((e) => message.error(String(e)));
                }}
              >
                复制命令
              </Button>
            </Space>
          </>
        ) : (
          <>
            <Steps
              size="small"
              current={waitNode ? (heartbeatOk ? 4 : 2) : 1}
              status={heartbeatOk ? "finish" : "process"}
              items={[
                { title: "生成命令", description: "已生成" },
                { title: "节点安装", description: waitNode ? "已激活" : "执行中" },
                { title: "节点激活", description: waitNode ? `#${waitNode.id}` : "等待中" },
                { title: "心跳上线", description: heartbeatOk ? "正常" : "等待中" },
              ]}
              style={{ marginBottom: 18 }}
            />
            <Alert
              type={heartbeatOk ? "success" : "info"}
              showIcon
              message={
                heartbeatOk
                  ? `节点已上线：${waitNode?.name} (#${waitNode?.id})，可关闭窗口继续配置线路`
                  : waitNode
                    ? `节点已激活（#${waitNode.id}${waitNode.publicIp ? ` · ${waitNode.publicIp}` : ""}），等待首次心跳…`
                    : "等待节点激活：请先在目标服务器执行下面的安装命令"
              }
              description={`已等待 ${formatWaitElapsed(waitElapsed)}`}
              style={{ marginBottom: 14 }}
            />
            {!waitNode && waitElapsed >= 90 && (
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 14 }}
                message="超过 90 秒仍未看到节点激活，按顺序排查"
                description={
                  <div style={{ fontSize: 12, lineHeight: 1.9 }}>
                    <div>1. 安装命令是否完整执行且退出码为 0（末尾应出现 activate 成功日志）</div>
                    <div>2. 节点能否访问控制平台：<code>curl -m 5 {defaultApiUrl}/health</code></div>
                    <div>3. Bootstrap Token 是否与「平台安全」中的一致（命令里不要带多余空格）</div>
                    <div>4. 节点日志：<code>sudo journalctl -u gfc-node-agent -n 100 --no-pager</code></div>
                    <div>5. 磁盘是否被日志打满：<code>df -h /var</code>（满盘会导致 agent 退出码 120 反复重启）</div>
                    <div>6. 若节点曾装过：清理 <code>/opt/gfc-node/node-agent/state/node_state.json</code> 后重跑命令</div>
                  </div>
                }
              />
            )}
            {waitNode && !heartbeatOk && waitElapsed >= 45 && (
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 14 }}
                message="节点已激活但未收到心跳，按顺序排查"
                description={
                  <div style={{ fontSize: 12, lineHeight: 1.9 }}>
                    <div>1. 确认节点到控制平台 8181 可达：<code>curl -m 5 {defaultApiUrl}/health</code></div>
                    <div>2. 检查 <code>/etc/gfc-node/gfc.env</code> 中 SERVER_URL / NODE_TOKEN 是否写入</div>
                    <div>3. 查看服务状态：<code>systemctl status gfc-node-agent --no-pager</code></div>
                    <div>4. 心跳间隔约 10 秒；若 agent 在重启循环，优先看 <code>journalctl -u gfc-node-agent -n 100</code></div>
                  </div>
                }
              />
            )}
            <Typography.Paragraph type="secondary" style={{ marginTop: 4 }}>
              安装命令（可在节点上重复执行）：
            </Typography.Paragraph>
            <Input.TextArea
              value={addCmd || ""}
              readOnly
              rows={6}
              style={{ fontFamily: "monospace" }}
            />
            <Space style={{ marginTop: 10 }}>
              <Button
                disabled={!addCmd}
                onClick={() => {
                  void copyToClipboard(addCmd)
                    .then(() => message.success("已复制"))
                    .catch((e) => message.error(String(e)));
                }}
              >
                复制命令
              </Button>
            </Space>
          </>
        )}
      </Modal>

      <Modal
        title="修改节点"
        open={editOpen}
        onOk={async () => {
          const v = await form.validateFields();
          await apiPatch(`/admin/nodes/${current!.id}`, {
            name: v.name,
            region: v.region,
            connect_mode: v.connectMode,
            vless_listen_port: v.vlessPort,
            awg_listen_port: v.awgPort,
          });
          message.success("已保存；端口变更会触发节点重建数据面（短暂断流）");
          setEditOpen(false);
          await load();
        }}
        onCancel={() => setEditOpen(false)}
      >
        <Form form={form} layout="vertical">
          <Form.Item name="name" label="节点名称" rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item name="region" label="Region">
            <Input />
          </Form.Item>
          <Form.Item name="connectMode" label="骨干接入">
            <Select
              options={[
                { label: "以太网直通", value: "ethernet" },
                { label: "OpenVPN Site-to-Site", value: "openvpn" },
              ]}
            />
          </Form.Item>
          <Space style={{ display: "flex" }} align="start">
            <Form.Item
              name="vlessPort"
              label="VLESS 监听端口"
              rules={[{ required: true, message: "必填" }]}
              extra="盒子通过此端口连接，默认 1443"
            >
              <InputNumber min={1} max={65535} style={{ width: 150 }} />
            </Form.Item>
            <Form.Item
              name="awgPort"
              label="AWG 监听端口（UDP）"
              rules={[{ required: true, message: "必填" }]}
              extra="默认 51820"
            >
              <InputNumber min={1} max={65535} style={{ width: 150 }} />
            </Form.Item>
          </Space>
          <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
            修改端口后节点会在下次拉取配置时重建数据面，已连接盒子会有短暂断流；请同时确认云安全组已放行新端口（VLESS 为 TCP，AWG 为 UDP）。
          </Typography.Paragraph>
        </Form>
      </Modal>

      <Modal
        title={`回程静态路由 — ${current?.name} (#${current?.id})`}
        open={routesOpen}
        width={720}
        onOk={async () => {
          const v = await routesForm.validateFields();
          const routes = (v.routes as StaticRoute[]).filter((r) => r.prefix?.trim());
          await apiPut(`/admin/nodes/${current!.id}/routes`, routes);
          message.success("回程路由已下发，节点下次拉取配置时生效");
          setRoutesOpen(false);
          await load();
        }}
        onCancel={() => setRoutesOpen(false)}
      >
        <Typography.Paragraph type="secondary">
          将<strong>客户源网段</strong>的回复流量从转发节点送回 VyOS/骨干。OpenVPN 模式下可勾选「自动生成回程路由」，
          由平台根据线路 source_cidrs 与 remote_networks 合并下发（device=tun0）。
        </Typography.Paragraph>
        <Form form={routesForm} layout="vertical">
          <Form.List name="routes">
            {(fields, { add, remove }) => (
              <>
                {fields.map(({ key, name, ...rest }) => (
                  <Space key={key} align="baseline" style={{ display: "flex", marginBottom: 8 }}>
                    <Form.Item
                      {...rest}
                      name={[name, "prefix"]}
                      rules={[{ required: true, message: "CIDR" }]}
                    >
                      <Input placeholder="10.0.0.0/24" style={{ width: 150 }} />
                    </Form.Item>
                    <Form.Item {...rest} name={[name, "next_hop"]}>
                      <Input placeholder="VyOS 网关" style={{ width: 130 }} />
                    </Form.Item>
                    <Form.Item {...rest} name={[name, "device"]}>
                      <Input placeholder="eth1 / tun0" style={{ width: 90 }} />
                    </Form.Item>
                    <Form.Item {...rest} name={[name, "comment"]}>
                      <Input placeholder="备注" style={{ width: 100 }} />
                    </Form.Item>
                    <MinusCircleOutlined onClick={() => remove(name)} />
                  </Space>
                ))}
                <Button type="dashed" onClick={() => add()} block icon={<PlusIcon />}>
                  添加路由
                </Button>
              </>
            )}
          </Form.List>
        </Form>
      </Modal>

      <Modal
        title={`OpenVPN — ${current?.name} (#${current?.id})`}
        open={vpnOpen}
        width={760}
        onOk={async () => {
          const v = await vpnForm.validateFields();
          const remoteNetworks = ((v.remoteNetworks as string[]) || [])
            .map((s) => s.trim())
            .filter(Boolean);
          const authMode = (v.authMode as string) || "pki";
          await apiPut(`/admin/nodes/${current!.id}/vpn`, {
            enabled: true,
            auth_mode: authMode,
            remote: v.remote,
            port: v.port,
            proto: v.proto,
            dev: v.dev || "tun0",
            ca: authMode === "pki" ? v.ca : null,
            cert: authMode === "pki" ? v.cert : null,
            key: authMode === "pki" ? v.key : null,
            static_key: authMode === "static_key" ? v.staticKey : null,
            tls_auth: authMode === "pki" ? v.tlsAuth || null : null,
            extra_config: v.extraConfig || null,
            remote_networks: remoteNetworks,
            tunnel_network: (v.tunnelNetwork as string)?.trim() || null,
            auto_static_routes: v.autoStaticRoutes !== false,
          });
          message.success("OpenVPN 已下发，节点约 10 秒内拉取并应用");
          setVpnOpen(false);
          await load();
        }}
        onCancel={() => setVpnOpen(false)}
        footer={(_, { OkBtn, CancelBtn }) => (
          <>
            {perms.canDeleteStructural && (
            <Button
              danger
              onClick={async () => {
                try {
                  await apiDelete(`/admin/nodes/${current!.id}/vpn`);
                  message.success("已清除 OpenVPN 配置");
                  setVpnOpen(false);
                  await load();
                } catch (e) {
                  message.error(String(e));
                }
              }}
            >
              清除 VPN
            </Button>
            )}
            <CancelBtn />
            <OkBtn />
          </>
        )}
      >
        <Typography.Paragraph type="secondary">
          转发节点作为 OpenVPN <strong>客户端</strong> 连接 VyOS 骨干；保存后 Agent 自动写密钥/证书与配置并重启
          <code> openvpn@gfc-backbone</code>。VyOS 服务端需在路由器上手工应用（可点「导出 VyOS 配置」参考）。
          VyOS 1.2 推荐使用 <strong>Static Key</strong> 模式；PKI 证书模式适合需要 CA 管理的场景。
        </Typography.Paragraph>
        <Space style={{ marginBottom: 16 }} wrap>
          <Button
            loading={pkiLoading}
            onClick={async () => {
              setPkiLoading(true);
              try {
                const res = await apiPost<Record<string, unknown>>(
                  `/admin/nodes/${current!.id}/vpn/pki`,
                  { save: true, common_name: `gfc-node-${current!.id}` }
                );
                message.success(`已签发并保存客户端证书 CN=${res.commonName}`);
                await openVpnModal(current!);
              } catch (e) {
                message.error(String(e));
              } finally {
                setPkiLoading(false);
              }
            }}
          >
            生成客户端证书 (PKI)
          </Button>
          <Button
            loading={staticKeyLoading}
            onClick={async () => {
              setStaticKeyLoading(true);
              try {
                await apiPost(`/admin/nodes/${current!.id}/vpn/static-key`, { save: true });
                message.success("已生成并保存 Static Key，请将同一密钥上传到 VyOS");
                await openVpnModal(current!);
              } catch (e) {
                message.error(String(e));
              } finally {
                setStaticKeyLoading(false);
              }
            }}
          >
            生成 Static Key
          </Button>
          <Button
            onClick={async () => {
              try {
                const res = await apiGet<{ config: string }>(
                  `/admin/nodes/${current!.id}/vpn/vyos`
                );
                setVyosText(res.config);
                setVyosOpen(true);
              } catch (e) {
                message.error(String(e));
              }
            }}
          >
            导出 VyOS 配置
          </Button>
        </Space>
        <Form
          form={vpnForm}
          layout="vertical"
          initialValues={{
            authMode: "pki",
            port: 1194,
            proto: "udp",
            dev: "tun0",
            tunnelNetwork: "",
            autoStaticRoutes: true,
            remoteNetworks: [""],
          }}
        >
          <Form.Item name="authMode" label="认证方式">
            <Select
              options={[
                { value: "pki", label: "PKI 证书 (CA + 客户端证书)" },
                { value: "static_key", label: "Static Key (VyOS 1.2 预共享密钥)" },
              ]}
              style={{ width: 320 }}
            />
          </Form.Item>
          <Form.Item name="remote" label="VyOS 公网地址 (remote)" rules={[{ required: true }]}>
            <Input placeholder="203.0.0.1" />
          </Form.Item>
          <Space wrap>
            <Form.Item name="port" label="端口">
              <InputNumber min={1} max={65535} />
            </Form.Item>
            <Form.Item name="proto" label="协议">
              <Select options={[{ value: "udp" }, { value: "tcp" }]} style={{ width: 100 }} />
            </Form.Item>
            <Form.Item name="dev" label="隧道接口 (TPROXY 入口)">
              <Input placeholder="tun0" style={{ width: 100 }} />
            </Form.Item>
            <Form.Item
              name="tunnelNetwork"
              label="隧道网段 (VyOS 导出用)"
              extra="留空保存时自动从 10.255.0.0/16 池分配 /30，并规避与其他节点/线路网段冲突"
            >
              <Space>
                <Input placeholder="留空自动分配" style={{ width: 160 }} />
                <Button
                  onClick={() => void suggestTunnelNetwork(current!.id).catch((e) => message.error(String(e)))}
                >
                  自动分配
                </Button>
              </Space>
            </Form.Item>
          </Space>
          <Form.Item name="autoStaticRoutes" valuePropName="checked">
            <Checkbox>自动生成回程静态路由（线路 source_cidrs + 下方网段，经 tun0）</Checkbox>
          </Form.Item>
          <Form.Item label="骨干/客户网段 (remote_networks)">
            <Form.List name="remoteNetworks">
              {(fields, { add, remove }) => (
                <>
                  {fields.map(({ key, name, ...rest }) => (
                    <Space key={key} align="baseline" style={{ display: "flex", marginBottom: 8 }}>
                      <Form.Item {...rest} name={name} style={{ flex: 1, marginBottom: 0 }}>
                        <Input placeholder="10.10.10.0/30" />
                      </Form.Item>
                      <MinusCircleOutlined onClick={() => remove(name)} />
                    </Space>
                  ))}
                  <Button type="dashed" onClick={() => add()} block icon={<PlusIcon />}>
                    添加网段
                  </Button>
                </>
              )}
            </Form.List>
          </Form.Item>
          <Form.Item noStyle shouldUpdate={(prev, cur) => prev.authMode !== cur.authMode}>
            {({ getFieldValue }) =>
              getFieldValue("authMode") === "static_key" ? (
                <Form.Item
                  name="staticKey"
                  label="OpenVPN Static Key"
                  rules={[{ required: true, message: "请填写或点击「生成 Static Key」" }]}
                  extra="与 VyOS 侧 shared-secret-key-file 使用同一密钥文件内容"
                >
                  <Input.TextArea rows={6} placeholder="-----BEGIN OpenVPN Static key V1-----" />
                </Form.Item>
              ) : (
                <>
                  <Form.Item name="ca" label="CA 证书 (PEM)" rules={[{ required: true }]}>
                    <Input.TextArea rows={3} />
                  </Form.Item>
                  <Form.Item name="cert" label="客户端证书 (PEM)" rules={[{ required: true }]}>
                    <Input.TextArea rows={3} />
                  </Form.Item>
                  <Form.Item name="key" label="客户端私钥 (PEM)" rules={[{ required: true }]}>
                    <Input.TextArea rows={3} />
                  </Form.Item>
                  <Form.Item name="tlsAuth" label="tls-auth (可选)">
                    <Input.TextArea rows={2} />
                  </Form.Item>
                </>
              )
            }
          </Form.Item>
          <Form.Item name="extraConfig" label="额外 openvpn 指令">
            <Input.TextArea rows={2} placeholder="例: route-nopull" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={`VyOS 参考配置 — ${current?.name}`}
        open={vyosOpen}
        width={720}
        onCancel={() => setVyosOpen(false)}
        footer={[
          <Button key="close" onClick={() => setVyosOpen(false)}>
            关闭
          </Button>,
          <Button
            key="copy"
            type="primary"
            onClick={() => {
              void copyToClipboard(vyosText)
                .then(() => message.success("已复制"))
                .catch((e) => message.error(String(e)));
            }}
          >
            复制
          </Button>,
        ]}
      >
        <Typography.Paragraph type="secondary">
          以下为根据当前节点与线路生成的 VyOS CLI 参考，需在骨干路由器上手工调整证书路径后 commit。
        </Typography.Paragraph>
        <Input.TextArea value={vyosText} rows={18} readOnly style={{ fontFamily: "monospace" }} />
      </Modal>
      <Modal
        title={`资源趋势（24h）— ${healthNode?.name ?? ""} (#${healthNode?.id ?? "-"})`}
        open={healthNode != null}
        onCancel={() => setHealthNode(null)}
        footer={null}
        width={680}
      >
        {healthLoading ? (
          <Typography.Text type="secondary">加载中…</Typography.Text>
        ) : (
          <Space direction="vertical" size={18} style={{ width: "100%" }}>
            <div>
              <Typography.Text strong>
                CPU（当前 {usageText(healthNode?.lastMetrics?.system?.cpu_percent)}）
              </Typography.Text>
              <Sparkline values={healthSamples.map((s) => s.cpuPercent)} color="#1677ff" />
            </div>
            <div>
              <Typography.Text strong>
                内存（当前 {usageText(healthNode?.lastMetrics?.system?.mem_percent)}）
              </Typography.Text>
              <Sparkline values={healthSamples.map((s) => s.memPercent)} color="#52c41a" />
            </div>
            <div>
              <Typography.Text strong>
                磁盘（当前 {usageText(healthNode?.lastMetrics?.system?.disk_root?.percent)}）
              </Typography.Text>
              <Sparkline values={healthSamples.map((s) => s.diskPercent)} color="#faad14" />
            </div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              采样点 {healthSamples.length} 个，数据保留 7 天；升级 Agent 后需积累约 20
              分钟才会出现趋势。
            </Typography.Text>
          </Space>
        )}
      </Modal>
      <Drawer
        title={detailNode ? `节点详情 — ${detailNode.name}（#${detailNode.id}）` : "节点详情"}
        open={detailOpen}
        onClose={() => setDetailOpen(false)}
        width={560}
        extra={
          detailNode ? (
            <Button size="small" onClick={() => void openHealthTrend(detailNode)}>
              24h 资源趋势
            </Button>
          ) : null
        }
      >
        {detailNode ? (
          <Space direction="vertical" size={20} style={{ width: "100%" }}>
            <div>
              <Typography.Title level={5} style={{ margin: "0 0 8px" }}>
                基本信息
              </Typography.Title>
              <Descriptions size="small" column={1} bordered>
                <Descriptions.Item label="名称">{detailNode.name}</Descriptions.Item>
                <Descriptions.Item label="节点 Key">{detailNode.nodeKey}</Descriptions.Item>
                <Descriptions.Item label="公网 IP">{detailNode.publicIp || "-"}</Descriptions.Item>
                <Descriptions.Item label="Region">{detailNode.region}</Descriptions.Item>
                <Descriptions.Item label="状态">
                  {detailNode.online ? <Tag color="green">在线</Tag> : <Tag color="red">离线</Tag>}
                  {!detailNode.heartbeatSeen && detailNode.online ? (
                    <Typography.Text type="secondary"> · 心跳未上报</Typography.Text>
                  ) : null}
                </Descriptions.Item>
                <Descriptions.Item label="接入方式">
                  {detailNode.connectMode === "openvpn" ? (
                    <Tag color="blue">
                      OpenVPN
                      {detailNode.vpnSummary?.remote
                        ? ` → ${detailNode.vpnSummary.remote}:${detailNode.vpnSummary.port}`
                        : ""}
                    </Tag>
                  ) : (
                    <Tag>以太网直通</Tag>
                  )}
                </Descriptions.Item>
                <Descriptions.Item label="监听端口">
                  <span style={{ fontFamily: "monospace" }}>
                    VLESS {detailNode.vlessListenPort} · AWG {detailNode.awgListenPort}
                  </span>
                </Descriptions.Item>
                <Descriptions.Item label="AWG MTU">
                  <span style={{ fontFamily: "monospace" }}>1280</span>
                  <Typography.Text type="secondary"> · 盒子/节点全链路统一，MSS 1240</Typography.Text>
                </Descriptions.Item>
                <Descriptions.Item label="Agent 版本">
                  {detailNode.agentVersion || "-"}
                </Descriptions.Item>
                <Descriptions.Item label="配置版本">
                  {detailNode.currentConfigVersion || "-"}
                </Descriptions.Item>
                <Descriptions.Item label="最近心跳">
                  {detailNode.lastSeenAt ? formatApiTime(detailNode.lastSeenAt) : "-"}
                </Descriptions.Item>
                <Descriptions.Item label="创建时间">
                  {detailNode.createdAt ? formatApiTime(detailNode.createdAt) : "-"}
                </Descriptions.Item>
              </Descriptions>
            </div>

            <div>
              <Typography.Title level={5} style={{ margin: "0 0 8px" }}>
                服务状态
              </Typography.Title>
              {detailNode.lastMetrics?.services ? (
                <Space size={[8, 8]} wrap>
                  {Object.entries(detailNode.lastMetrics.services).map(([k, v]) => (
                    <Tooltip key={k} title={v.message || v.status || "-"}>
                      <Tag color={v.active ? "green" : "red"}>{k}</Tag>
                    </Tooltip>
                  ))}
                </Space>
              ) : (
                <Typography.Text type="secondary">Agent 未上报服务状态</Typography.Text>
              )}
            </div>

            <div>
              <Typography.Title level={5} style={{ margin: "0 0 8px" }}>
                DNS 解析
              </Typography.Title>
              {detailNode.lastMetrics?.dns ? (
                (() => {
                  const dns = detailNode.lastMetrics!.dns!;
                  const fallback = dns.fallback_active || [];
                  return (
                    <>
                      <Space size={[8, 8]} wrap>
                        {fallback.length ? (
                          <Tag color="orange">回退：节点 WAN 直连 DoH</Tag>
                        ) : (
                          <Tag color="green">正常：经 SOCKS DoH</Tag>
                        )}
                        {Object.entries(dns.ok || {}).map(([tag, healthy]) => (
                          <Tag key={tag} color={healthy ? "green" : "orange"}>
                            {tag} · {healthy ? "socks-doh" : "node-direct-doh"}
                          </Tag>
                        ))}
                      </Space>
                      <div style={{ marginTop: 8 }}>
                        <Typography.Text type="secondary">
                          累计回退 {dns.fallback_total ?? 0} 次
                          {dns.updated_at
                            ? ` · 更新于 ${formatApiTime(
                                new Date(dns.updated_at * 1000).toISOString(),
                              )}`
                            : ""}
                        </Typography.Text>
                      </div>
                    </>
                  );
                })()
              ) : (
                <Typography.Text type="secondary">Agent 未上报 DNS 健康</Typography.Text>
              )}
            </div>

            <div>
              <Typography.Title level={5} style={{ margin: "0 0 8px" }}>
                资源详情
              </Typography.Title>
              {detailNode.lastMetrics?.system ? (
                (() => {
                  const sys = detailNode.lastMetrics!.system!;
                  return (
                    <Descriptions size="small" column={1} bordered>
                      <Descriptions.Item label="CPU">
                        <>
                          <Tag color={usageColor(sys.cpu_percent)}>{usageText(sys.cpu_percent)}</Tag>
                          <Typography.Text type="secondary">
                            {" "}· 负载 {sys.load1 ?? "-"}/{sys.load5 ?? "-"}/{sys.load15 ?? "-"} ·{" "}
                            {sys.cpu_count ?? "-"} 核
                          </Typography.Text>
                        </>
                      </Descriptions.Item>
                      <Descriptions.Item label="内存">
                        <>
                          <Tag color={usageColor(sys.mem_percent)}>{usageText(sys.mem_percent)}</Tag>
                          <Typography.Text type="secondary">
                            {" "}· {formatBytes(sys.mem_used_bytes ?? 0)} /{" "}
                            {formatBytes(sys.mem_total_bytes ?? 0)}
                          </Typography.Text>
                        </>
                      </Descriptions.Item>
                      <Descriptions.Item label={`磁盘 ${sys.disk_root?.path ?? "/"}`}>
                        <>
                          <Tag color={usageColor(sys.disk_root?.percent)}>
                            {usageText(sys.disk_root?.percent)}
                          </Tag>
                          <Typography.Text type="secondary">
                            {" "}· {formatBytes(sys.disk_root?.used_bytes ?? 0)} /{" "}
                            {formatBytes(sys.disk_root?.total_bytes ?? 0)} · inode{" "}
                            {sys.disk_root?.inode_percent ?? "-"}%
                          </Typography.Text>
                        </>
                      </Descriptions.Item>
                      {sys.disk_var ? (
                        <Descriptions.Item label={`磁盘 ${sys.disk_var.path}`}>
                          <>
                            <Tag color={usageColor(sys.disk_var.percent)}>
                              {usageText(sys.disk_var.percent)}
                            </Tag>
                            <Typography.Text type="secondary">
                              {" "}· {formatBytes(sys.disk_var.used_bytes ?? 0)} /{" "}
                              {formatBytes(sys.disk_var.total_bytes ?? 0)}
                            </Typography.Text>
                          </>
                        </Descriptions.Item>
                      ) : null}
                      <Descriptions.Item label="运行时长">
                        {sys.uptime_seconds != null
                          ? `${Math.floor(sys.uptime_seconds / 86400)} 天 ${Math.floor(
                              (sys.uptime_seconds % 86400) / 3600
                            )} 小时`
                          : "-"}
                      </Descriptions.Item>
                    </Descriptions>
                  );
                })()
              ) : (
                <Typography.Text type="secondary">
                  Agent 未上报系统指标（需升级到 0.4.0 及以上）
                </Typography.Text>
              )}
            </div>
          </Space>
        ) : null}
      </Drawer>
    </div>
  );
}
