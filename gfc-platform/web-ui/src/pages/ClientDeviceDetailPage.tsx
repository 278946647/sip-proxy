import { ArrowLeftOutlined, DeleteOutlined } from "@ant-design/icons";
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Col,
  Descriptions,
  Input,
  Modal,
  Progress,
  Radio,
  Row,
  Select,
  Space,
  Statistic,
  Tag,
  Typography,
  message,
} from "antd";
import { useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { formatApiTime, formatApiTimeFromNow } from "../utils/datetime";
import { apiDelete, apiGet, apiPatch, apiPost } from "../api/client";
import { openRemoteTarget } from "../lib/openRemote";
import { confirmHardRetire, confirmSoftFactoryReset } from "../utils/dangerousConfirm";
import {
  confirmClientLineChange,
  confirmClientLineUnbind,
  confirmRoutingSchemeChange,
} from "../utils/clientLineConfirm";
import { getUser } from "../api/auth";
import { canWrite, isOperatorDeletableClient, permissionsFromUser } from "../utils/permissions";
import {
  lineBindingLabel,
  mapClientDeviceDetail,
  mapLineItem,
  type ClientDeviceDetail,
  type DeviceProxyMode,
  type DeviceRoutingScheme,
  type LineListItem,
} from "../types";

const SERVICE_REASON_LABEL: Record<string, string> = {
  line_disabled: "线路已禁用",
  line_deleted: "线路已删除",
  line_unbound: "未绑线",
  awaiting_line: "托管·待分配",
  node_offline: "节点离线",
  agent_not_active: "Agent 未就绪",
};

const PROXY_MODE_LABEL: Record<DeviceProxyMode, string> = {
  gateway: "网关模式",
  bypass: "旁路模式",
  transparent: "透明模式",
};

const ROUTING_SCHEME_LABEL: Record<DeviceRoutingScheme, string> = {
  split: "规则分流",
  global: "全局代理",
  direct: "直连",
};

function serviceTag(item: ClientDeviceDetail) {
  if (item.serviceReason === "awaiting_line") {
    return <Tag color="blue">托管·待分配</Tag>;
  }
  const map: Record<ClientDeviceDetail["serviceState"], { color: string; label: string }> = {
    active: { color: "green", label: "业务正常" },
    suspended: { color: "orange", label: "业务关停" },
    unbound: { color: "default", label: "未绑线" },
    degraded: { color: "volcano", label: "业务异常" },
    unknown: { color: "default", label: "—" },
  };
  const meta = map[item.serviceState] ?? map.unknown;
  return <Tag color={meta.color}>{meta.label}</Tag>;
}

function pct(n: number | undefined) {
  return typeof n === "number" && !Number.isNaN(n) ? n : undefined;
}

function formatMbps(n: number | undefined) {
  if (n == null || Number.isNaN(n)) return "—";
  return `${n.toFixed(2)} Mbps`;
}

function metricDashPercent(n: number | undefined) {
  return pct(n) ?? 0;
}

function egressTargetLabel(target: string | null | undefined) {
  if (target === "awg") return "AWG";
  if (target === "vless") return "VLESS";
  if (target === "unknown") return "未知";
  return target || "-";
}

function formatDriftDuration(since: string) {
  const start = new Date(since).getTime();
  if (Number.isNaN(start)) return "-";
  const sec = Math.max(0, Math.floor((Date.now() - start) / 1000));
  if (sec < 60) return `${sec} 秒`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} 分钟`;
  return `${Math.floor(min / 60)} 小时 ${min % 60} 分钟`;
}

export function ClientDeviceDetailPage() {
  const { id } = useParams();
  const nav = useNavigate();
  const [device, setDevice] = useState<ClientDeviceDetail | null>(null);
  const [lines, setLines] = useState<LineListItem[]>([]);
  const [nameDraft, setNameDraft] = useState("");
  const [routingDraft, setRoutingDraft] = useState<DeviceRoutingScheme>("split");
  const [lineModalOpen, setLineModalOpen] = useState(false);
  const [lineDraft, setLineDraft] = useState<number | undefined>();
  const [savingName, setSavingName] = useState(false);
  const [savingRouting, setSavingRouting] = useState(false);
  const [artifacts, setArtifacts] = useState<{ id: number; version: string; arch: string; is_enabled: boolean }[]>([]);
  const [upgradeArtifactId, setUpgradeArtifactId] = useState<number | undefined>();
  const [upgrading, setUpgrading] = useState(false);
  const [objectGroups, setObjectGroups] = useState<
    { id: number; name: string; group_type: string; description: string | null; is_enabled: boolean; version: number }[]
  >([]);
  const [subscribedDraft, setSubscribedDraft] = useState<number[]>([]);
  const [savingSubscriptions, setSavingSubscriptions] = useState(false);
  const perms = permissionsFromUser(getUser());
  const writable = canWrite(getUser());

  const load = async () => {
    const raw = await apiGet<Record<string, unknown>>(`/admin/client-devices/${id}`);
    const mapped = mapClientDeviceDetail(raw);
    setDevice(mapped);
    setNameDraft(mapped.name);
    setRoutingDraft(mapped.routingScheme);
    setSubscribedDraft(mapped.subscribedObjectGroupIds ?? []);
  };

  const loadLines = async () => {
    const lineRes = await apiGet<{ total: number; items: Record<string, unknown>[] }>(
      "/admin/lines?page_size=200"
    );
    setLines(lineRes.items.map(mapLineItem));
  };

  const loadArtifacts = async () => {
    const rows = await apiGet<{ id: number; version: string; arch: string; is_enabled: boolean }[]>(
      "/admin/artifacts?enabled_only=true"
    );
    setArtifacts(rows);
  };

  const loadObjectGroups = async () => {
    try {
      const rows = await apiGet<
        { id: number; name: string; group_type: string; description: string | null; is_enabled: boolean; version: number }[]
      >("/admin/objects/groups?include_disabled=true");
      setObjectGroups(rows);
    } catch {
      /* admin role might not be needed; silently ignore */
    }
  };

  const saveSubscriptions = async () => {
    if (!device || !id) return;
    setSavingSubscriptions(true);
    try {
      await apiPatch(
        `/admin/client-devices/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        { subscribed_object_group_ids: subscribedDraft }
      );
      message.success("对象订阅已保存，盒子下次同步时生效");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSavingSubscriptions(false);
    }
  };

  const removeDevice = async () => {
    if (!id) return;
    try {
      const res = await apiDelete<{ ok: boolean; message?: string }>(
        `/admin/client-devices/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}&confirm=true`
      );
      message.success(res.message || "已硬退库");
      nav("/client-devices");
    } catch (e) {
      message.error(String(e));
    }
  };

  const softFactoryReset = async () => {
    if (!id) return;
    try {
      await apiPost(`/admin/client-devices/${id}/factory-reset-soft`, {});
      message.success("已下发软恢复出厂；设备将清除线路码并保持平台托管");
      await load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const queueUpgrade = async () => {
    if (!id || !upgradeArtifactId) {
      message.warning("请选择目标制品版本");
      return;
    }
    setUpgrading(true);
    try {
      await apiPost(`/admin/client-devices/${id}/upgrade`, { artifact_id: upgradeArtifactId });
      message.success("已排队升级，将在设备下次心跳时下载安装");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setUpgrading(false);
    }
  };

  useEffect(() => {
    void load().catch((e) => message.error(String(e)));
    void loadLines().catch(() => undefined);
    void loadArtifacts().catch(() => undefined);
    void loadObjectGroups().catch(() => undefined);
    const timer = window.setInterval(() => void load().catch(() => undefined), 15000);
    return () => window.clearInterval(timer);
  }, [id]);

  const clientLines = useMemo(
    () => lines.filter((l) => l.lineType === "client"),
    [lines]
  );

  const currentLineLabel = useMemo(() => {
    if (!device?.lineId) return "未绑线";
    return lineBindingLabel(device.lineTid, device.nodeName, device.lineCountry);
  }, [device]);

  const saveName = async () => {
    if (!device || !id) return;
    const trimmed = nameDraft.trim();
    if (!trimmed) {
      message.warning("设备名称不能为空");
      return;
    }
    setSavingName(true);
    try {
      await apiPatch(
        `/admin/client-devices/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        { name: trimmed }
      );
      message.success("设备名称已保存");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSavingName(false);
    }
  };

  const applyLineChange = async (lineId: number | null) => {
    if (!device || !id) return;
    try {
      await apiPatch(
        `/admin/client-devices/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        { line_id: lineId }
      );
      message.success("线路关联已更新，客户端将在下次拉取配置后生效");
      setLineModalOpen(false);
      await load();
    } catch (e) {
      message.error(String(e));
    }
  };

  const openLineChangeModal = () => {
    setLineDraft(device?.lineId ?? undefined);
    setLineModalOpen(true);
  };

  const confirmLineChange = () => {
    if (!device) return;
    const targetLine = clientLines.find((l) => l.id === lineDraft);
    if (!targetLine) {
      message.warning("请选择目标线路");
      return;
    }
    if (targetLine.id === device.lineId) {
      setLineModalOpen(false);
      return;
    }
    const toLabel = lineBindingLabel(targetLine.tid, targetLine.nodeName, targetLine.country);
    confirmClientLineChange(device.name, currentLineLabel, toLabel, () =>
      applyLineChange(targetLine.id)
    );
  };

  const confirmUnbind = () => {
    if (!device || !device.lineId) return;
    confirmClientLineUnbind(device.name, currentLineLabel, () => applyLineChange(null));
  };

  const deleteBoundLine = () => {
    if (!device || !device.lineId || !id) return;
    const lineId = device.lineId;
    const lineLabel = device.lineTid || `#${lineId}`;
    Modal.confirm({
      title: `删除线路 ${lineLabel}？`,
      width: 520,
      content:
        "将先解除与当前设备的绑定，再删除该线路记录与线路码。\n\n" +
        "设备会回到「托管·待分配」，需重新分配线路后才能恢复代理。此操作不可恢复。",
      okText: "确认删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: async () => {
        try {
          await apiPatch(
            `/admin/client-devices/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`,
            { line_id: null }
          );
          await apiDelete(`/admin/lines/${lineId}`);
          message.success("线路已删除，设备已回到待分配状态");
          await load();
        } catch (e) {
          message.error(String(e));
          throw e;
        }
      },
    });
  };

  const saveRoutingScheme = () => {
    if (!device || !id) return;
    if (routingDraft === device.routingScheme) return;
    confirmRoutingSchemeChange(
      device.name,
      ROUTING_SCHEME_LABEL[device.routingScheme],
      ROUTING_SCHEME_LABEL[routingDraft],
      async () => {
        setSavingRouting(true);
        try {
          await apiPatch(
            `/admin/client-devices/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}`,
            { routing_scheme: routingDraft }
          );
          message.success("代理模式已保存");
          await load();
        } catch (e) {
          message.error(String(e));
        } finally {
          setSavingRouting(false);
        }
      }
    );
  };

  if (!device) return null;

  const m = device.metrics;
  const memPct = pct(m?.memoryPercent) ?? (m?.memoryUsedMb && m?.memoryTotalMb
    ? (m.memoryUsedMb / m.memoryTotalMb) * 100
    : undefined);
  const metricsOnline = device.managementState === "online";
  const hasMetrics = metricsOnline && m != null;

  return (
    <div>
      <Space style={{ marginBottom: 16 }} wrap>
        <Button icon={<ArrowLeftOutlined />} onClick={() => nav("/client-devices")}>
          返回列表
        </Button>
        {perms.canRemoteAccess && device.reverseSshPort && device.sshPublicKeyRegistered && device.managementState === "online" && (
          <Space>
            <Button type="primary" onClick={() => void openRemoteTarget(device.id, "ssh", device.name)}>
              远程 SSH
            </Button>
            <Button onClick={() => void openRemoteTarget(device.id, "web", device.name)}>Web 管理</Button>
            <Button onClick={() => void openRemoteTarget(device.id, "flash", device.name)}>刷码协助</Button>
          </Space>
        )}
        {writable ? (
          <Button
            danger
            onClick={() =>
              confirmSoftFactoryReset(
                device.name,
                device.lineTid || device.name,
                () => softFactoryReset()
              )
            }
          >
            软恢复出厂
          </Button>
        ) : null}
        {perms.canDeleteStructural || isOperatorDeletableClient(device) ? (
          <Button
            danger
            icon={<DeleteOutlined />}
            onClick={() =>
              confirmHardRetire(device.name, () => removeDevice(), {
                codeCleared: device.codeCleared,
                lineBound: !!device.lineId,
              })
            }
          >
            硬退库
          </Button>
        ) : null}
      </Space>

      <Space align="center" style={{ marginBottom: 8 }} wrap>
        {writable ? (
          <Input
            value={nameDraft}
            onChange={(e) => setNameDraft(e.target.value)}
            style={{ width: 280, fontSize: 18, fontWeight: 600 }}
          />
        ) : (
          <Typography.Title level={4} style={{ margin: 0 }}>
            {device.name}
          </Typography.Title>
        )}
        {writable && nameDraft.trim() !== device.name ? (
          <Button type="primary" size="small" loading={savingName} onClick={() => void saveName()}>
            保存名称
          </Button>
        ) : null}
        <Tag color={device.managementState === "online" ? "green" : "red"}>
          {device.managementState === "online" ? "在线" : "离线"}
        </Tag>
        {serviceTag(device)}
      </Space>

      <Typography.Paragraph type="secondary" style={{ marginBottom: 16 }}>
        设备 ID：{device.deviceId || device.deviceKey} | Agent：{device.agentVersion || "-"} |
        最后在线：
        {device.lastSeenAt
          ? `${formatApiTime(device.lastSeenAt)} (${formatApiTimeFromNow(device.lastSeenAt)})`
          : "-"}
        {device.serviceReason ? (
          <> | 关停原因：{SERVICE_REASON_LABEL[device.serviceReason] ?? device.serviceReason}</>
        ) : null}
      </Typography.Paragraph>

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={12}>
          <Card title="关联线路">
            {device.lineId ? (
              <Descriptions column={1} size="small">
                <Descriptions.Item label="线路">
                  {lineBindingLabel(device.lineTid, device.nodeName, device.lineCountry)}
                </Descriptions.Item>
                {device.lineName ? (
                  <Descriptions.Item label="名称">{device.lineName}</Descriptions.Item>
                ) : null}
                <Descriptions.Item label="状态">
                  {device.lineEnabled === false ? (
                    <Tag color="orange">已禁用</Tag>
                  ) : (
                    <Tag color="green">已启用</Tag>
                  )}
                </Descriptions.Item>
              </Descriptions>
            ) : (
              <Typography.Text type="secondary">当前未绑定线路，设备处于直连管控模式。</Typography.Text>
            )}
            <Space style={{ marginTop: 12 }}>
              {device.lineId ? (
                <Link to={`/lines/${device.lineId}`}>
                  <Button type="link" style={{ padding: 0 }}>
                    查看线路详情
                  </Button>
                </Link>
              ) : null}
              {perms.actions.includes("write_critical") ? (
                <>
                  <Button size="small" onClick={openLineChangeModal}>
                    更换线路
                  </Button>
                  {device.lineId ? (
                    <Button size="small" danger onClick={confirmUnbind}>
                      解绑线路
                    </Button>
                  ) : null}
                </>
              ) : null}
              {device.lineId && perms.canDeleteStructural ? (
                <Button size="small" danger type="link" style={{ padding: 0 }} onClick={deleteBoundLine}>
                  删除线路
                </Button>
              ) : null}
            </Space>
          </Card>
        </Col>

        <Col xs={24} lg={12}>
          <Card title="出口状态">
            {device.lineTransport !== "awg" ? (
              <Typography.Text type="secondary">
                {device.lineTransport === "reality"
                  ? "当前线路为 Reality/VLESS 直连出口，没有期望/实际出口切换。"
                  : "未绑定 AWG 线路，无出口状态。"}
              </Typography.Text>
            ) : !device.egress ? (
              <Typography.Text type="secondary">
                设备 Agent 未上报出口状态（需 agent 2.1.1 及以上）。
              </Typography.Text>
            ) : (
              <Descriptions column={1} size="small">
                <Descriptions.Item label="期望出口">
                  <Tag color="geekblue">{egressTargetLabel(device.egress.desired)}</Tag>
                  {device.egress.desiredIface ? (
                    <Typography.Text type="secondary">{device.egress.desiredIface}</Typography.Text>
                  ) : null}
                </Descriptions.Item>
                <Descriptions.Item label="实际出口">
                  {device.egress.actualIface || device.egress.actual ? (
                    <>
                      <Tag color="blue">{egressTargetLabel(device.egress.actual)}</Tag>
                      <Typography.Text type="secondary">
                        {device.egress.actualIface || device.egress.actual}
                      </Typography.Text>
                    </>
                  ) : (
                    <Tag color="orange">未取到策略路由默认路由</Tag>
                  )}
                </Descriptions.Item>
                <Descriptions.Item label="一致性">
                  {device.egress.drift ? (
                    <Space size={8}>
                      <Tag color="orange">漂移</Tag>
                      <Typography.Text type="secondary">
                        {device.egressDriftSince
                          ? `已持续 ${formatDriftDuration(device.egressDriftSince)}`
                          : "等待累计持续时长"}
                      </Typography.Text>
                    </Space>
                  ) : (
                    <Tag color="green">一致</Tag>
                  )}
                </Descriptions.Item>
              </Descriptions>
            )}
          </Card>
        </Col>

        <Col xs={24}>
          <Card title="代理模式（分流范围）">
            <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
              与盒子「代理模式」三档一一对应：规则分流 / 全局代理 / 直连。任一端修改都会同步到另一端。
            </Typography.Paragraph>
            <Radio.Group
              value={routingDraft}
              onChange={(e) => setRoutingDraft(e.target.value)}
              disabled={!writable}
              style={{ display: "flex", flexDirection: "column", gap: 8 }}
            >
              <Radio value="split">
                <Typography.Text strong>规则分流</Typography.Text>
                <div style={{ color: "#64748b", fontSize: 13, marginLeft: 24 }}>
                  国内直连，国际流量走代理（默认）
                </div>
              </Radio>
              <Radio value="global">
                <Typography.Text strong>全局代理</Typography.Text>
                <div style={{ color: "#64748b", fontSize: 13, marginLeft: 24 }}>
                  全部流量走国际出口
                </div>
              </Radio>
              <Radio value="direct">
                <Typography.Text strong>直连</Typography.Text>
                <div style={{ color: "#64748b", fontSize: 13, marginLeft: 24 }}>
                  全部流量走本地出口，仅命中策略的流量走代理
                </div>
              </Radio>
            </Radio.Group>
            {writable && routingDraft !== device.routingScheme ? (
              <Button
                type="primary"
                size="small"
                style={{ marginTop: 12 }}
                loading={savingRouting}
                onClick={saveRoutingScheme}
              >
                保存代理模式
              </Button>
            ) : null}
          </Card>
        </Col>

        <Col xs={24}>
          <Card
            title="运行指标"
            extra={
              hasMetrics && m?.updatedAt ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  更新于 {formatApiTime(m.updatedAt, "HH:mm:ss")}
                </Typography.Text>
              ) : (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {metricsOnline ? "等待设备上报" : "设备离线"}
                </Typography.Text>
              )
            }
          >
            <Row gutter={[16, 16]}>
              <Col xs={24} sm={12} md={6}>
                <Card type="inner" title="CPU">
                  <Statistic
                    value={hasMetrics ? (pct(m?.cpuPercent)?.toFixed(1) ?? "—") : "—"}
                    suffix={hasMetrics && m?.cpuPercent != null ? "%" : undefined}
                  />
                  <Progress
                    type="dashboard"
                    size={80}
                    percent={metricDashPercent(m?.cpuPercent)}
                    format={(p) => (hasMetrics && m?.cpuPercent != null ? `${p?.toFixed(0)}%` : "—")}
                    style={{ marginTop: 8 }}
                  />
                </Card>
              </Col>
              <Col xs={24} sm={12} md={6}>
                <Card type="inner" title="内存">
                  <Statistic
                    value={
                      hasMetrics && m?.memoryUsedMb != null && m?.memoryTotalMb != null
                        ? `${m.memoryUsedMb} / ${m.memoryTotalMb}`
                        : "—"
                    }
                    suffix={hasMetrics && m?.memoryUsedMb != null ? "MB" : undefined}
                  />
                  <Progress
                    type="dashboard"
                    size={80}
                    percent={metricDashPercent(memPct)}
                    strokeColor="#722ed1"
                    format={(p) => (hasMetrics && memPct != null ? `${p?.toFixed(0)}%` : "—")}
                    style={{ marginTop: 8 }}
                  />
                </Card>
              </Col>
              <Col xs={24} sm={12} md={6}>
                <Card type="inner" title="连接数">
                  <Statistic
                    value={hasMetrics && m?.connectionCount != null ? m.connectionCount : "—"}
                    suffix={hasMetrics && m?.connectionCount != null ? "条" : undefined}
                  />
                </Card>
              </Col>
              <Col xs={24} sm={12} md={6}>
                <Card type="inner" title="隧道流量">
                  <div style={{ marginBottom: 8 }}>
                    <Typography.Text type="secondary">下行 </Typography.Text>
                    {formatMbps(m?.downloadMbps)}
                  </div>
                  <div>
                    <Typography.Text type="secondary">上行 </Typography.Text>
                    {formatMbps(m?.uploadMbps)}
                  </div>
                </Card>
              </Col>
            </Row>
          </Card>
        </Col>

        <Col xs={24}>
          <Card title="软件版本 / 升级">
            <Descriptions column={{ xs: 1, sm: 2 }} size="small" style={{ marginBottom: 12 }}>
              <Descriptions.Item label="Agent 版本">{device.agentVersion || "—"}</Descriptions.Item>
              <Descriptions.Item label="最近升级">
                {device.lastUpgrade
                  ? `${String(device.lastUpgrade.status || "")} · ${String(device.lastUpgrade.version || "")} · ${String(device.lastUpgrade.message || "")}`
                  : "—"}
              </Descriptions.Item>
            </Descriptions>
            {writable ? (
              <Space wrap>
                <Select
                  style={{ minWidth: 280 }}
                  placeholder="选择制品版本"
                  value={upgradeArtifactId}
                  onChange={setUpgradeArtifactId}
                  options={artifacts.map((a) => ({
                    value: a.id,
                    label: `${a.version} (${a.arch})`,
                  }))}
                />
                <Button type="primary" loading={upgrading} onClick={() => void queueUpgrade()}>
                  下发升级
                </Button>
                <Typography.Link onClick={() => window.open("/settings/artifacts", "_blank")}>
                  管理制品
                </Typography.Link>
              </Space>
            ) : null}
            <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>
              一期仅支持单设备下发。设备需已安装含 OTA 能力的 Agent；老设备请先人工 install.sh 打底。
            </Typography.Paragraph>
          </Card>
        </Col>

        <Col xs={24}>
          <Card title="对象订阅" extra={objectGroups.length > 0 && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              勾选后盒子下次同步（5 分钟）拉取这些对象组
            </Typography.Text>
          )}>
            {objectGroups.length === 0 ? (
              <Typography.Text type="secondary">
                暂无对象组可用。请先在「对象目录」中创建。
              </Typography.Text>
            ) : (
              <>
                <Checkbox.Group
                  style={{ display: "flex", flexDirection: "column", gap: 8 }}
                  value={subscribedDraft}
                  onChange={(v) => setSubscribedDraft(v as number[])}
                >
                  {objectGroups.map((g) => (
                    <Checkbox key={g.id} value={g.id} disabled={!g.is_enabled}>
                      <Space>
                        <Tag color={
                          g.group_type === "ip" ? "blue" :
                          g.group_type === "domain" ? "cyan" :
                          g.group_type === "app" ? "purple" :
                          g.group_type === "geosite" ? "orange" :
                          g.group_type === "geoip" ? "gold" : "default"
                        }>
                          {g.group_type}
                        </Tag>
                        <Typography.Text strong>{g.name}</Typography.Text>
                        <Tag style={{ marginLeft: 4 }}>v{g.version}</Tag>
                        {!g.is_enabled && <Tag color="default">已禁用</Tag>}
                        {g.description && (
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            — {g.description}
                          </Typography.Text>
                        )}
                      </Space>
                    </Checkbox>
                  ))}
                </Checkbox.Group>
                {writable && (
                  <Space style={{ marginTop: 16 }}>
                    <Button
                      type="primary"
                      size="small"
                      loading={savingSubscriptions}
                      disabled={JSON.stringify([...subscribedDraft].sort((a, b) => a - b)) === JSON.stringify([...(device?.subscribedObjectGroupIds ?? [])].sort((a, b) => a - b))}
                      onClick={() => void saveSubscriptions()}
                    >
                      保存订阅
                    </Button>
                    <Button
                      size="small"
                      onClick={() => setSubscribedDraft(device?.subscribedObjectGroupIds ?? [])}
                    >
                      重置
                    </Button>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      已选 {subscribedDraft.length} / {objectGroups.length} 组
                    </Typography.Text>
                  </Space>
                )}
              </>
            )}
          </Card>
        </Col>

        <Col xs={24}>
          <Card title="远程接入与设备信息">
            <Descriptions column={{ xs: 1, sm: 2 }} size="small">
              <Descriptions.Item label="LAN MAC">
                <Typography.Text code copyable={!!device.lanMac}>
                  {device.lanMac || "-"}
                </Typography.Text>
              </Descriptions.Item>
              <Descriptions.Item label="路由工作模式">
                {PROXY_MODE_LABEL[device.proxyMode] ?? device.proxyMode}
              </Descriptions.Item>
              <Descriptions.Item label="代理模式">
                {ROUTING_SCHEME_LABEL[device.routingScheme]}
              </Descriptions.Item>
              <Descriptions.Item label="反代 SSH 端口">
                <Typography.Text code>{device.reverseSshPort ?? "-"}</Typography.Text>
              </Descriptions.Item>
              <Descriptions.Item label="反代 HTTP 端口">
                <Typography.Text code>{device.reverseHttpPort ?? "-"}</Typography.Text>
              </Descriptions.Item>
              <Descriptions.Item label="SSH 公钥">
                {device.sshPublicKeyRegistered ? (
                  <Tag color="green">已注册</Tag>
                ) : (
                  <Tag color="warning">未注册</Tag>
                )}
              </Descriptions.Item>
              <Descriptions.Item label="反代会话">
                {device.reverseSshSessionState || "idle"}
              </Descriptions.Item>
            </Descriptions>
            {!device.sshPublicKeyRegistered ? (
              <Alert
                type="warning"
                showIcon
                style={{ marginTop: 12 }}
                message="设备尚未注册 SSH 公钥，远程接入不可用。"
              />
            ) : null}
          </Card>
        </Col>
      </Row>

      <Modal
        title="更换关联线路"
        open={lineModalOpen}
        onCancel={() => setLineModalOpen(false)}
        onOk={confirmLineChange}
        okText="确认更换"
        cancelText="取消"
      >
        <Typography.Paragraph type="secondary">
          当前：{currentLineLabel}
        </Typography.Paragraph>
        <Select
          showSearch
          placeholder="选择目标线路"
          style={{ width: "100%" }}
          value={lineDraft}
          onChange={setLineDraft}
          optionFilterProp="label"
          options={clientLines.map((l) => ({
            label: `${lineBindingLabel(l.tid, l.nodeName, l.country)}${!l.isEnabled ? " (已禁用)" : ""}${
              l.clientDeviceId && l.clientDeviceId !== device.id ? " (已占用)" : ""
            }`,
            value: l.id,
            disabled: !!l.clientDeviceId && l.clientDeviceId !== device.id,
          }))}
        />
      </Modal>
    </div>
  );
}
