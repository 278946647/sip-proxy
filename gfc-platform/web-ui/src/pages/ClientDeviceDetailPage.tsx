import { ArrowLeftOutlined, DeleteOutlined, MoreOutlined } from "@ant-design/icons";
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Col,
  Descriptions,
  Dropdown,
  Input,
  Modal,
  Radio,
  Row,
  Select,
  Space,
  Steps,
  Switch,
  Table,
  Tabs,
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
  egressStatusMeta,
  lineBindingLabel,
  mapClientDeviceDetail,
  mapDeviceEgressRow,
  mapLineItem,
  type ClientDeviceDetail,
  type DeviceEgressRow,
  type DeviceProxyMode,
  type DeviceRoutingScheme,
  type LineListItem,
} from "../types";
import { isBoxInitiated, transportLabel } from "../utils/transport";

const SERVICE_REASON_LABEL: Record<string, string> = {
  line_disabled: "线路已禁用",
  line_deleted: "线路已删除",
  line_unbound: "未绑线",
  awaiting_line: "托管·待分配",
  node_offline: "节点离线",
  agent_not_active: "Agent 未就绪",
  tunnel_down: "隧道不通",
  tunnel_degraded: "隧道异常",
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

/** 资源指标按告警阈值染色：超严重阈值红、超警告阈值橙。 */
function metricColor(
  value: number | null | undefined,
  warn?: number,
  critical?: number
) {
  if (value == null || warn == null || critical == null) return undefined;
  if (value >= critical) return "#cf1322";
  if (value >= warn) return "#d46b08";
  return undefined;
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

function formatAgeSec(sec: number | null) {
  if (sec == null) return "—";
  if (sec < 60) return `${sec} 秒前`;
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`;
  return `${Math.floor(sec / 3600)} 小时前`;
}

function formatBytes(n: number | null) {
  if (n == null) return "—";
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = n / 1024;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value.toFixed(1)} ${units[unit]}`;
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
  const [dnsPrimary, setDnsPrimary] = useState("1.1.1.1");
  const [dnsSecondary, setDnsSecondary] = useState("");
  const [dnsMode, setDnsMode] = useState<"doh" | "plain">("doh");
  const [dnsFallback, setDnsFallback] = useState(true);
  const [dnsUpdated, setDnsUpdated] = useState<string | null>(null);
  const [savingDns, setSavingDns] = useState(false);
  const [artifacts, setArtifacts] = useState<{ id: number; version: string; arch: string; is_enabled: boolean }[]>([]);
  const [upgradeArtifactId, setUpgradeArtifactId] = useState<number | undefined>();
  const [upgrading, setUpgrading] = useState(false);
  const [plan, setPlan] = useState<{
    from_version: string;
    to_version: string;
    allowed: boolean;
    reason: string | null;
    firmware_required: boolean;
    steps: { from_version: string; to_version: string; mode: string; reason: string | null }[];
  } | null>(null);
  const [objectGroups, setObjectGroups] = useState<
    { id: number; name: string; group_type: string; description: string | null; is_enabled: boolean; version: number }[]
  >([]);
  const [egresses, setEgresses] = useState<DeviceEgressRow[]>([]);
  const [egressModalOpen, setEgressModalOpen] = useState(false);
  const [egressLineId, setEgressLineId] = useState<number | undefined>();
  const [egressLabel, setEgressLabel] = useState("");
  const [savingEgress, setSavingEgress] = useState(false);
  const [subscribedDraft, setSubscribedDraft] = useState<number[]>([]);
  const [savingSubscriptions, setSavingSubscriptions] = useState(false);
  const [objectQuery, setObjectQuery] = useState("");
  const [objectTypeFilter, setObjectTypeFilter] = useState("all");
  const perms = permissionsFromUser(getUser());
  const writable = canWrite(getUser());

  const objectTypes = useMemo(
    () => Array.from(new Set(objectGroups.map((g) => g.group_type))),
    [objectGroups]
  );

  const filteredObjectGroups = useMemo(() => {
    const kw = objectQuery.trim().toLowerCase();
    return objectGroups.filter((g) => {
      if (objectTypeFilter !== "all" && g.group_type !== objectTypeFilter) return false;
      if (!kw) return true;
      return (
        g.name.toLowerCase().includes(kw) ||
        (g.description ?? "").toLowerCase().includes(kw)
      );
    });
  }, [objectGroups, objectQuery, objectTypeFilter]);

  const load = async () => {
    const raw = await apiGet<Record<string, unknown>>(`/admin/client-devices/${id}`);
    const mapped = mapClientDeviceDetail(raw);
    setDevice(mapped);
    setNameDraft(mapped.name);
    setRoutingDraft(mapped.routingScheme);
    setSubscribedDraft(mapped.subscribedObjectGroupIds ?? []);
    if (mapped.lineId) {
      try {
        const rawLine = await apiGet<Record<string, unknown>>(`/admin/lines/${mapped.lineId}`);
        setDnsPrimary((rawLine.dns_intl_primary as string) || "1.1.1.1");
        setDnsSecondary((rawLine.dns_intl_secondary as string) || "");
        setDnsMode(rawLine.dns_intl_mode === "plain" ? "plain" : "doh");
        setDnsFallback(rawLine.dns_intl_fallback !== false);
        const by = rawLine.dns_updated_by as string | null;
        const at = rawLine.dns_updated_at as string | null;
        setDnsUpdated(by ? `${by}${at ? " · " + formatApiTime(at) : ""}` : null);
      } catch {
        // 线路 DNS 读取失败不阻塞设备详情
      }
    }
  };

  const loadLines = async () => {
    const lineRes = await apiGet<{ total: number; items: Record<string, unknown>[] }>(
      "/admin/lines?page_size=200"
    );
    setLines(lineRes.items.map(mapLineItem));
  };

  const loadEgresses = async () => {
    const rows = await apiGet<Record<string, unknown>[]>(`/admin/client-devices/${id}/egresses`);
    setEgresses(rows.map(mapDeviceEgressRow));
  };

  // 可绑定的分流线路：AWG、启用、未被占用。允许多条线路共用同一转发节点
  // （不同 SOCKS 出口，区分靠每条线路的隧道 inner IP），但线路本身不可重复。
  const egressCandidates = useMemo(() => {
    if (!device) return [];
    const usedLineIds = new Set(egresses.map((r) => r.lineId));
    return lines.filter(
      (ln) =>
        ln.transport === "awg" &&
        ln.isEnabled &&
        ln.id !== device.lineId &&
        ln.clientDeviceId == null &&
        !usedLineIds.has(ln.id)
    );
  }, [device, egresses, lines]);

  const openEgressModal = () => {
    setEgressLineId(undefined);
    setEgressLabel("");
    setEgressModalOpen(true);
    // 打开弹窗时刷新一次线路列表：用户刚在「代理线路」把某条线切到 AWG 并下发参数后，
    // 回到本页直接开弹窗就能看到，不必手动整页刷新（页面 15s 轮询不包含 loadLines）。
    void loadLines().catch(() => undefined);
  };

  const bindEgress = async () => {
    if (!id || !egressLineId) return;
    setSavingEgress(true);
    try {
      await apiPost(`/admin/client-devices/${id}/egresses`, {
        line_id: egressLineId,
        label: egressLabel.trim() || null,
      });
      message.success("已绑定分流出口，配置将在设备下次心跳时下发");
      setEgressModalOpen(false);
      await loadEgresses();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSavingEgress(false);
    }
  };

  const unbindEgress = (row: DeviceEgressRow) => {
    Modal.confirm({
      title: `解绑分流出口 #${row.lineId}？`,
      content:
        "将停止下发该出口；若盒子端仍有策略引用该隧道，隧道会保留并标记 orphan，需到盒子删除策略后执行强制清理。",
      okText: "解绑",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          const res = await apiDelete<{ message?: string }>(
            `/admin/client-devices/${id}/egresses/${row.id}`
          );
          message.info(res?.message || "已解绑，等待盒子侧清理隧道");
          await loadEgresses();
        } catch (e) {
          message.error(String(e));
        }
      },
    });
  };

  const forceCleanEgress = (row: DeviceEgressRow) => {
    Modal.confirm({
      title: `强制清理分流出口 #${row.lineId}？`,
      content:
        "仅在盒子端已删除引用该隧道的策略后使用。清理后平台记录删除、线路释放，可再次绑定到其他设备。",
      okText: "强制清理",
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await apiPost(`/admin/client-devices/${id}/egresses/${row.id}/force-clean`, {});
          message.success("已强制清理该分流出口记录");
          await loadEgresses();
        } catch (e) {
          message.error(String(e));
        }
      },
    });
  };

  const loadArtifacts = async () => {
    const rows = await apiGet<{ id: number; version: string; arch: string; is_enabled: boolean }[]>(
      "/admin/artifacts?enabled_only=true&kind=runtime"
    );
    setArtifacts(rows);
  };

  const loadPlan = async () => {
    try {
      setPlan(await apiGet(`/admin/upgrade/plan/device/${id}`));
    } catch {
      setPlan(null);
    }
  };

  const applyPlan = async () => {
    if (!id || !plan) return;
    setUpgrading(true);
    try {
      const res = await apiPost<{ queued: boolean; done: boolean; reason: string | null }>(
        `/admin/upgrade/plan/device/${id}/apply`,
        { target_version: plan.to_version }
      );
      if (res.queued) {
        message.success("已按路径排队下一步，设备下次心跳时执行");
      } else if (res.done) {
        message.info("已是最新版本");
      } else {
        message.warning(res.reason || "该步骤无法通过 OTA 完成");
      }
      await load();
      await loadPlan();
    } catch (e) {
      message.error(String(e));
    } finally {
      setUpgrading(false);
    }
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

  const removeDevice = async (force = false) => {
    if (!id) return;
    try {
      const res = await apiDelete<{ ok: boolean; message?: string }>(
        `/admin/client-devices/${id}?operator=${localStorage.getItem("gfc_user") || "admin"}&confirm=true${
          force ? "&force=true" : ""
        }`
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
    void loadPlan().catch(() => undefined);
    void loadObjectGroups().catch(() => undefined);
    void loadEgresses().catch(() => undefined);
    const timer = window.setInterval(() => {
      void load().catch(() => undefined);
      void loadEgresses().catch(() => undefined);
    }, 15000);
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

  const saveDns = async () => {
    if (!device?.lineId) return;
    setSavingDns(true);
    try {
      await apiPatch(
        `/admin/lines/${device.lineId}?operator=${localStorage.getItem("gfc_user") || "admin"}`,
        {
          dns_intl_primary: dnsPrimary.trim() || "1.1.1.1",
          dns_intl_secondary: dnsSecondary.trim(),
          dns_intl_mode: dnsMode,
          dns_intl_fallback: dnsFallback,
        }
      );
      message.success("国际 DNS 已保存，盒子与转发节点将在下次拉取配置后生效");
      await load();
    } catch (e) {
      message.error(String(e));
    } finally {
      setSavingDns(false);
    }
  };

  if (!device) return null;

  const m = device.metrics;
  const memPct = pct(m?.memoryPercent) ?? (m?.memoryUsedMb && m?.memoryTotalMb
    ? (m.memoryUsedMb / m.memoryTotalMb) * 100
    : undefined);
  const metricsOnline = device.managementState === "online";
  const hasMetrics = metricsOnline && m != null;
  const th = device.metricsThresholds;
  const metricHint =
    hasMetrics && m?.updatedAt
      ? `更新于 ${formatApiTime(m.updatedAt, "HH:mm:ss")}`
      : metricsOnline
        ? "等待设备上报指标"
        : "设备离线";

  return (
    <div>
      <Space style={{ marginBottom: 12 }} wrap>
        <Button icon={<ArrowLeftOutlined />} onClick={() => nav("/client-devices")}>
          返回列表
        </Button>
        {perms.canRemoteAccess && device.reverseSshPort && device.sshPublicKeyRegistered && device.managementState === "online" && (
          <>
            <Button type="primary" onClick={() => void openRemoteTarget(device.id, "ssh", device.name)}>
              远程 SSH
            </Button>
            <Button onClick={() => void openRemoteTarget(device.id, "web", device.name)}>Web 管理</Button>
            <Button onClick={() => void openRemoteTarget(device.id, "flash", device.name)}>刷码协助</Button>
          </>
        )}
        {writable || perms.canDeleteStructural || isOperatorDeletableClient(device) ? (
          <Dropdown
            menu={{
              items: [
                ...(device.lineId && perms.actions.includes("write_critical")
                  ? [{ key: "unbind", danger: true, label: "解除线路绑定" }]
                  : []),
                ...(writable ? [{ key: "reset", danger: true, label: "软恢复出厂" }] : []),
                ...(perms.canDeleteStructural || isOperatorDeletableClient(device)
                  ? [
                      {
                        key: "retire",
                        danger: true,
                        label: (
                          <span>
                            <DeleteOutlined /> 硬退库
                          </span>
                        ),
                      },
                    ]
                  : []),
              ],
              onClick: ({ key }) => {
                if (key === "unbind") {
                  confirmUnbind();
                } else if (key === "reset") {
                  confirmSoftFactoryReset(
                    device.name,
                    device.lineTid || device.name,
                    () => softFactoryReset()
                  );
                } else if (key === "retire") {
                  confirmHardRetire(device.name, () => removeDevice(), {
                    codeCleared: device.codeCleared,
                    lineBound: !!device.lineId,
                    onForce: () => removeDevice(true),
                  });
                }
              },
            }}
          >
            <Button icon={<MoreOutlined />}>更多</Button>
          </Dropdown>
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

      <Tabs
        defaultActiveKey="overview"
        items={[
          {
            key: "overview",
            label: "概览",
            children: (
              <Row gutter={[16, 16]} align="stretch">
                <Col xs={24} lg={12}>
                  <Card title="关联线路" style={{ height: "100%" }}>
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
                <Descriptions.Item label="隧道">
                  {device.tunnelState === "healthy" ? (
                    <Tag color="green">隧道正常</Tag>
                  ) : device.tunnelState === "degraded" ? (
                    <Tag color="orange">隧道异常</Tag>
                  ) : device.tunnelState === "critical" ? (
                    <Tag color="red">隧道不通</Tag>
                  ) : (
                    <Tag>未上报</Tag>
                  )}
                  {device.tunnelDetail ? (
                    <Typography.Text type="secondary" style={{ marginLeft: 8, fontSize: 12 }}>
                      {device.tunnelDetail}
                    </Typography.Text>
                  ) : null}
                </Descriptions.Item>
              </Descriptions>
            ) : device.bindingRevokedAt ? (
              <Alert
                type="warning"
                showIcon
                message="待分配线路"
                description="线路绑定已解除，设备处于直连管控模式，隧道与分流已停止。分配线路后即可恢复代理。"
              />
            ) : (
              <Typography.Text type="secondary">当前未绑定线路，设备处于直连管控模式。</Typography.Text>
            )}
            <Space style={{ marginTop: 12 }} wrap>
              {device.lineId ? (
                <Link to={`/lines/${device.lineId}`}>
                  <Button type="link" style={{ padding: 0 }}>
                    查看线路详情
                  </Button>
                </Link>
              ) : null}
              {perms.actions.includes("write_critical") ? (
                <Button
                  size="small"
                  type={device.lineId ? "default" : "primary"}
                  onClick={openLineChangeModal}
                >
                  {device.lineId ? "更换线路" : "分配线路"}
                </Button>
              ) : null}
            </Space>
          </Card>
        </Col>

        <Col xs={24} lg={12}>
          <Card
            title="出口状态"
            style={{ height: "100%" }}
            extra={
              device.lineId ? (
                <Link to={`/lines/${device.lineId}`}>
                  <Button type="link" size="small" style={{ padding: 0 }}>
                    切换协议 →
                  </Button>
                </Link>
              ) : null
            }
          >
            {!device.lineId ? (
              <Typography.Text type="secondary">未绑定线路，无出口状态。</Typography.Text>
            ) : (
              <Descriptions column={1} size="small">
                <Descriptions.Item label="当前协议">
                  <Tag color={device.lineTransport === "awg" ? "geekblue" : "purple"}>
                    {transportLabel(device.lineTransport)}
                  </Tag>
                  {device.transportUpdatedBy ? (
                    isBoxInitiated(device) ? (
                      <Tag color="purple">盒子同步</Tag>
                    ) : (
                      <Tag>{device.transportUpdatedBy}</Tag>
                    )
                  ) : null}
                  {device.transportUpdatedAt ? (
                    <Typography.Text type="secondary" style={{ marginLeft: 8 }}>
                      {formatApiTimeFromNow(device.transportUpdatedAt)}
                    </Typography.Text>
                  ) : null}
                </Descriptions.Item>
                {!device.egress ? (
                  <Descriptions.Item label="出口运行态">
                    <Typography.Text type="secondary">
                      设备 Agent 未上报出口状态（需 agent 2.2.x 及以上，Reality/AWG 均上报）。
                    </Typography.Text>
                  </Descriptions.Item>
                ) : (
                  <>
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
                    <Descriptions.Item label="隧道接口">
                      {device.egress.tunUp === true ? (
                        <Tag color="green">UP</Tag>
                      ) : device.egress.tunUp === false ? (
                        <Tag color="red">DOWN</Tag>
                      ) : (
                        <Tag>未上报</Tag>
                      )}
                    </Descriptions.Item>
                    <Descriptions.Item label="sing-box">
                      {device.egress.singboxOk === true ? (
                        <Tag color="green">连通正常</Tag>
                      ) : device.egress.singboxOk === false ? (
                        <Tag color="red">异常</Tag>
                      ) : (
                        <Tag>未上报</Tag>
                      )}
                    </Descriptions.Item>
                    {device.egress.updatedAt ? (
                      <Descriptions.Item label="上报时间">
                        <Typography.Text type="secondary">
                          {formatApiTimeFromNow(device.egress.updatedAt)}
                        </Typography.Text>
                      </Descriptions.Item>
                    ) : null}
                  </>
                )}
              </Descriptions>
            )}
          </Card>
        </Col>

        <Col xs={24}>
          <Card
            title="出口与分流（多线路）"
            extra={
              writable ? (
                <Button
                  size="small"
                  type="primary"
                  onClick={openEgressModal}
                  disabled={!device.lineId || egressCandidates.length === 0}
                  title={
                    !device.lineId
                      ? "请先绑定主出口线路"
                      : egressCandidates.length === 0
                        ? "没有满足条件的 AWG 线路（需启用、未被占用）"
                        : undefined
                  }
                >
                  绑定分流出口
                </Button>
              ) : null
            }
          >
            <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
              主出口为设备当前绑定线路；分流出口由平台下发、盒子自动建隧道，状态来自心跳。orphan 需到盒子删除策略后强制清理。
            </Typography.Paragraph>
            {writable && egressCandidates.length === 0 ? (
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 12 }}
                message="暂无可绑定的分流出口线路"
                description={
                  <span>
                    需 AWG、启用且未被占用的线路。请到「代理线路」将目标线路切为 AWG 并完成参数下发后重试。
                  </span>
                }
              />
            ) : null}
            <Table<DeviceEgressRow>
              size="small"
              rowKey={(r) => `${r.role}-${r.lineId}`}
              pagination={false}
              dataSource={egresses}
              locale={{ emptyText: "暂无出口记录（未绑定线路或未配置分流出口）" }}
              columns={[
                {
                  title: "角色",
                  width: 150,
                  render: (_, r) => (
                    <Space size={4} wrap>
                      <Tag color={r.role === "primary" ? "blue" : "geekblue"}>
                        {r.role === "primary" ? "主出口" : "分流出口"}
                      </Tag>
                      {r.orphan ? <Tag color="volcano">orphan</Tag> : null}
                    </Space>
                  ),
                },
                {
                  title: "线路",
                  render: (_, r) => (
                    <Space direction="vertical" size={0}>
                      <span>
                        #{r.lineId} {r.lineName || "-"}
                      </span>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {[r.nodeName, r.country, r.label, r.platformRef]
                          .filter(Boolean)
                          .join(" · ") || "-"}
                      </Typography.Text>
                    </Space>
                  ),
                },
                {
                  title: "隧道",
                  render: (_, r) => {
                    const meta = egressStatusMeta(r.tunnelStatus, r.orphan, r.isEnabled);
                    return (
                      <Space direction="vertical" size={0}>
                        <Space size={4} wrap>
                          <Tag color={meta.color}>{meta.label}</Tag>
                          {r.iface ? (
                            <Typography.Text type="secondary">{r.iface}</Typography.Text>
                          ) : null}
                        </Space>
                        {r.message ? (
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            {r.message}
                          </Typography.Text>
                        ) : null}
                      </Space>
                    );
                  },
                },
                {
                  title: "最后握手",
                  width: 110,
                  render: (_, r) => formatAgeSec(r.lastHandshakeAgeSec),
                },
                {
                  title: "流量（收 / 发）",
                  width: 170,
                  render: (_, r) =>
                    r.rxBytes == null && r.txBytes == null
                      ? "—"
                      : `${formatBytes(r.rxBytes)} / ${formatBytes(r.txBytes)}`,
                },
                {
                  title: "操作",
                  width: 130,
                  render: (_, r) => {
                    if (r.role === "primary") return "—";
                    if (!writable) return "—";
                    return r.isEnabled ? (
                      <Button size="small" danger type="link" onClick={() => unbindEgress(r)}>
                        解绑
                      </Button>
                    ) : (
                      <Button size="small" danger type="link" onClick={() => forceCleanEgress(r)}>
                        强制清理
                      </Button>
                    );
                  },
                },
              ]}
            />
          </Card>
        </Col>

                <Col xs={24}>
                  <Card
                    title="运行指标"
                    extra={
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {metricHint}
                      </Typography.Text>
                    }
                  >
                    <Row gutter={[16, 16]}>
                      <Col xs={12} md={6}>
                        <Typography.Text type="secondary">CPU</Typography.Text>
                        <div
                          style={{
                            fontSize: 22,
                            fontWeight: 600,
                            color: hasMetrics
                              ? metricColor(m?.cpuPercent, th?.cpuWarn, th?.cpuCritical)
                              : undefined,
                          }}
                        >
                          {hasMetrics && m?.cpuPercent != null
                            ? `${m.cpuPercent.toFixed(0)}%`
                            : "—"}
                        </div>
                      </Col>
                      <Col xs={12} md={6}>
                        <Typography.Text type="secondary">内存</Typography.Text>
                        <div
                          style={{
                            fontSize: 22,
                            fontWeight: 600,
                            color: hasMetrics
                              ? metricColor(memPct, th?.memWarn, th?.memCritical)
                              : undefined,
                          }}
                        >
                          {hasMetrics && memPct != null ? `${memPct.toFixed(0)}%` : "—"}
                        </div>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          {hasMetrics &&
                          m?.memoryUsedMb != null &&
                          m?.memoryTotalMb != null
                            ? `${m.memoryUsedMb} / ${m.memoryTotalMb} MB`
                            : " "}
                        </Typography.Text>
                      </Col>
                      <Col xs={12} md={6}>
                        <Typography.Text type="secondary">连接数</Typography.Text>
                        <div
                          style={{
                            fontSize: 22,
                            fontWeight: 600,
                            color:
                              hasMetrics && th?.connEnabled
                                ? metricColor(
                                    m?.connectionCount,
                                    th.connWarn,
                                    th.connCritical
                                  )
                                : undefined,
                          }}
                        >
                          {hasMetrics && m?.connectionCount != null
                            ? m.connectionCount
                            : "—"}
                        </div>
                      </Col>
                      <Col xs={12} md={6}>
                        <Typography.Text type="secondary">隧道流量</Typography.Text>
                        <div style={{ fontSize: 16, fontWeight: 600 }}>
                          下行 {formatMbps(m?.downloadMbps)}
                        </div>
                        <div style={{ fontSize: 16, fontWeight: 600 }}>
                          上行 {formatMbps(m?.uploadMbps)}
                        </div>
                      </Col>
                    </Row>
                  </Card>
                </Col>
              </Row>
            ),
          },
          {
            key: "network",
            label: "分流模式与 DNS",
            children: (
              <Row gutter={[16, 16]} align="stretch">
        <Col xs={24} lg={12}>
          <Card title="代理模式（分流范围）" style={{ height: "100%" }}>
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

        <Col xs={24} lg={12}>
          <Card title="DNS 配置（随线路下发）" style={{ height: "100%" }}>
            {!device.lineId ? (
              <Typography.Text type="secondary">设备尚未分配线路，无法配置线路 DNS。</Typography.Text>
            ) : (
              <>
                <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
                  国际 DNS 跟随线路：节点按「SOCKS 出口 → 节点 WAN 主 → 节点 WAN 备 → 本地解析」逐级探测切换。
                  盒子本地与平台双向同步（last-write-wins）。国内 DNS 只在盒子本地设置，明文 53。
                </Typography.Paragraph>
                <Space direction="vertical" size={12} style={{ width: "100%" }}>
                  <Space wrap>
                    <span>主 DNS</span>
                    <Input
                      value={dnsPrimary}
                      onChange={(e) => setDnsPrimary(e.target.value)}
                      style={{ width: 200 }}
                      placeholder="1.1.1.1"
                      disabled={!writable}
                    />
                    <span>备 DNS</span>
                    <Input
                      value={dnsSecondary}
                      onChange={(e) => setDnsSecondary(e.target.value)}
                      style={{ width: 200 }}
                      placeholder="可选，如 9.9.9.9"
                      disabled={!writable}
                    />
                  </Space>
                  <Space wrap>
                    <span>解析协议</span>
                    <Select
                      value={dnsMode}
                      onChange={(v) => setDnsMode(v)}
                      style={{ width: 220 }}
                      disabled={!writable}
                      options={[
                        { value: "doh", label: "DoH（443，推荐）" },
                        { value: "plain", label: "明文 53（当地 DNS）" },
                      ]}
                    />
                    <Switch
                      checked={dnsFallback}
                      onChange={setDnsFallback}
                      disabled={!writable}
                      checkedChildren="允许回退"
                      unCheckedChildren="禁止回退"
                    />
                    <Typography.Text type="secondary">
                      允许回退：SOCKS/主 DNS 不可用时用节点 WAN 解析
                    </Typography.Text>
                  </Space>
                  <Space wrap>
                    <Button
                      type="primary"
                      size="small"
                      loading={savingDns}
                      disabled={!writable}
                      onClick={() => void saveDns()}
                    >
                      保存 DNS
                    </Button>
                    {dnsUpdated ? (
                      <Typography.Text type="secondary">最近修改：{dnsUpdated}</Typography.Text>
                    ) : null}
                  </Space>
                </Space>
              </>
            )}
          </Card>
        </Col>
              </Row>
            ),
          },
          {
            key: "version",
            label: "固件与应用订阅",
            children: (
              <Row gutter={[16, 16]} align="stretch">
        <Col xs={24} lg={12}>
          <Card title="软件版本 / 升级" style={{ height: "100%" }}>
            <Descriptions column={{ xs: 1, sm: 3 }} size="small" style={{ marginBottom: 12 }}>
              <Descriptions.Item label="产品版本">{device.agentVersion || "—"}</Descriptions.Item>
              <Descriptions.Item label="底包版本">{device.baseVersion || "未上报"}</Descriptions.Item>
              <Descriptions.Item label="架构">{device.deviceArch || "—"}</Descriptions.Item>
              <Descriptions.Item label="硬件型号">{device.boardModel || "—"}</Descriptions.Item>
              <Descriptions.Item label="固件兼容">
                {device.firmwareCompat === "ok" ? (
                  <Tag color="green">兼容</Tag>
                ) : device.firmwareCompat === "too_old" ? (
                  <Tag color="red">版本过低（要求 ≥ {device.minFirmwareVersion || "?"}）</Tag>
                ) : (
                  <Tag>未知</Tag>
                )}
              </Descriptions.Item>
              <Descriptions.Item label="推荐版本">
                {device.recommendedVersion ? (
                  <Tag color="green">{device.recommendedVersion}</Tag>
                ) : (
                  "已是最新"
                )}
              </Descriptions.Item>
              <Descriptions.Item label="最近升级">
                {device.lastUpgrade
                  ? `${String(device.lastUpgrade.status || "")} · ${String(device.lastUpgrade.version || "")} · ${String(device.lastUpgrade.message || "")}`
                  : "—"}
              </Descriptions.Item>
            </Descriptions>
            {plan ? (
              <Alert
                style={{ marginBottom: 12 }}
                type={plan.allowed ? (plan.firmware_required ? "warning" : "success") : "error"}
                showIcon
                message={
                  plan.allowed
                    ? `升级路径：${plan.from_version} → ${plan.to_version}（${plan.steps.length} 步）`
                    : "无法按当前路径升级"
                }
                description={plan.reason || undefined}
              />
            ) : null}
            {plan && plan.steps.length > 0 ? (
              <Steps
                direction="vertical"
                size="small"
                style={{ marginBottom: 12 }}
                current={-1}
                items={plan.steps.map((s) => ({
                  title: `${s.from_version} → ${s.to_version}`,
                  description: (
                    <Space size={6} wrap>
                      <Tag color={s.mode === "ota" ? "green" : s.mode === "firmware" ? "red" : "gold"}>
                        {s.mode === "ota" ? "可 OTA" : s.mode === "firmware" ? "需刷固件/底包" : "缺制品"}
                      </Tag>
                      {s.reason ? <Typography.Text type="secondary">{s.reason}</Typography.Text> : null}
                    </Space>
                  ),
                }))}
              />
            ) : null}
            {writable ? (
              <Space wrap>
                <Button
                  type="primary"
                  loading={upgrading}
                  disabled={!plan || !plan.allowed}
                  onClick={() => void applyPlan()}
                >
                  按路径升级
                </Button>
                <Select
                  style={{ minWidth: 240 }}
                  placeholder="或指定制品版本"
                  value={upgradeArtifactId}
                  onChange={setUpgradeArtifactId}
                  options={artifacts.map((a) => ({
                    value: a.id,
                    label: `${a.version} (${a.arch})`,
                  }))}
                />
                <Button loading={upgrading} onClick={() => void queueUpgrade()}>
                  下发指定制品
                </Button>
                <Typography.Link onClick={() => window.open("/settings/upgrade", "_blank")}>
                  路径推演
                </Typography.Link>
                <Typography.Link onClick={() => window.open("/settings/artifacts", "_blank")}>
                  管理制品
                </Typography.Link>
              </Space>
            ) : null}
            <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>
              版本与底包均由盒子心跳上报；路径由平台版本矩阵推演，跨大版本需先刷桥接版本或固件。
            </Typography.Paragraph>
          </Card>
        </Col>

        <Col xs={24} lg={12}>
          <Card
            title="对象订阅"
            style={{ height: "100%" }}
            styles={{ body: { display: "flex", flexDirection: "column" } }}
            extra={objectGroups.length > 0 && (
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
                <Space wrap style={{ marginBottom: 10 }}>
                  <Input.Search
                    allowClear
                    placeholder="搜索对象组名称 / 描述"
                    style={{ width: 260 }}
                    value={objectQuery}
                    onChange={(e) => setObjectQuery(e.target.value)}
                  />
                  <Select
                    style={{ width: 150 }}
                    value={objectTypeFilter}
                    onChange={(v) => setObjectTypeFilter(v)}
                    options={[
                      { value: "all", label: "全部类型" },
                      ...objectTypes.map((t) => ({ value: t, label: t })),
                    ]}
                  />
                  {writable ? (
                    <Space.Compact>
                      <Button
                        size="small"
                        onClick={() =>
                          setSubscribedDraft((prev) =>
                            Array.from(
                              new Set([
                                ...prev,
                                ...filteredObjectGroups
                                  .filter((g) => g.is_enabled)
                                  .map((g) => g.id),
                              ])
                            )
                          )
                        }
                      >
                        选中筛选结果
                      </Button>
                      <Button
                        size="small"
                        onClick={() =>
                          setSubscribedDraft((prev) =>
                            prev.filter(
                              (id) => !filteredObjectGroups.some((g) => g.id === id)
                            )
                          )
                        }
                      >
                        取消筛选结果
                      </Button>
                    </Space.Compact>
                  ) : null}
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    显示 {filteredObjectGroups.length} / {objectGroups.length} 组
                  </Typography.Text>
                </Space>
                <div
                  style={{
                    flex: 1,
                    minHeight: 200,
                    maxHeight: 420,
                    overflowY: "auto",
                    border: "1px solid #f0f0f0",
                    borderRadius: 6,
                    padding: "8px 12px",
                  }}
                >
                  <Checkbox.Group
                    style={{ display: "flex", flexDirection: "column", gap: 8 }}
                    value={subscribedDraft}
                    onChange={(v) => setSubscribedDraft(v as number[])}
                  >
                    {filteredObjectGroups.map((g) => (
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
                  {filteredObjectGroups.length === 0 ? (
                    <Typography.Text type="secondary">
                      没有匹配的对象组
                    </Typography.Text>
                  ) : null}
                </div>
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
              </Row>
            ),
          },
          {
            key: "device",
            label: "设备与接入",
            children: (
              <Row gutter={[16, 16]}>
        <Col xs={24}>
          <Card title="远程接入与设备信息">
            <Descriptions column={{ xs: 1, sm: 2 }} size="small">
              <Descriptions.Item label="MAC">
                <Typography.Text code copyable={!!device.lanMac}>
                  {device.lanMac || "-"}
                </Typography.Text>
              </Descriptions.Item>
              <Descriptions.Item label="路由工作模式">
                {PROXY_MODE_LABEL[device.proxyMode] ?? device.proxyMode}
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
            ),
          },
        ]}
      />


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

      <Modal
        title="绑定分流出口"
        open={egressModalOpen}
        onCancel={() => setEgressModalOpen(false)}
        onOk={() => void bindEgress()}
        okText="绑定"
        cancelText="取消"
        confirmLoading={savingEgress}
        okButtonProps={{ disabled: !egressLineId }}
      >
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message={
            <span>
              仅支持 <strong>AWG</strong> 线路，Reality / VLESS 暂不可用。下拉为空时，请到「代理线路」将目标线路切为 AWG 并完成参数下发。
            </span>
          }
        />
        <Typography.Paragraph type="secondary">
          绑定后盒子自动建隧道并按策略路由分流；仅列出未被占用的 AWG 线路（含主出口最多 5 个）。
        </Typography.Paragraph>
        <Space direction="vertical" style={{ width: "100%" }}>
          <Select
            showSearch
            placeholder="选择线路"
            style={{ width: "100%" }}
            value={egressLineId}
            onChange={setEgressLineId}
            optionFilterProp="label"
            notFoundContent="没有满足条件的 AWG 线路（需启用、未被占用）"
            options={egressCandidates.map((ln) => ({
              value: ln.id,
              label: `${lineBindingLabel(ln.tid, ln.nodeName, ln.country)}${ln.name ? ` · ${ln.name}` : ""}`,
            }))}
          />
          <Input
            placeholder="展示名（可留空，默认使用线路名）"
            value={egressLabel}
            onChange={(e) => setEgressLabel(e.target.value)}
            maxLength={64}
          />
        </Space>
      </Modal>
    </div>
  );
}
