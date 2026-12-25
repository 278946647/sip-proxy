export type Dashboard = {
  nodeTotal: number;
  nodeOnline: number;
  lineTotal: number;
  lineActive: number;
  socksTotal: number;
  socksOnline: number;
  socksOffline: number;
  alertOpen: number;
  socksAlertOpen: number;
};

export type NodeRow = {
  id: number;
  nodeKey: string;
  name: string;
  region: string;
  country: string;
  publicIp: string | null;
  isActive: boolean;
  online: boolean;
  connectMode: string;
  lastSeenAt: string | null;
  currentConfigVersion: string | null;
  createdAt: string | null;
  monthlyQuotaGb: number | null;
  quotaUsedPercent: number | null;
};

export type LineListItem = {
  id: number;
  tid: string;
  name: string;
  nodeId: number;
  nodeName: string;
  country: string;
  bandwidthMbps: number;
  labels: string[];
  remark: string | null;
  isEnabled: boolean;
  status: string;
  createdAt: string;
  socksProfileId: number | null;
  socksName: string | null;
  lineType: string;
  clientDeviceId: number | null;
  clientDeviceName: string | null;
  // 线路被设备当作分流出口（device_egress secondary）占用时的信息；主线路绑定见 clientDevice*。
  egressDeviceId: number | null;
  egressDeviceName: string | null;
  egressRole: string | null;
  transport: "reality" | "awg";
  awgInnerIp: string | null;
  awgParamsVersion: number | null;
  // ADR-0007: WSS(wstunnel) 传输回退开关；仅 transport=awg 时有意义。
  wstunnelEnabled: boolean;
  healthStatus: string;
  deviceEgressActual: string | null;
  transportUpdatedBy: string | null;
  transportUpdatedAt: string | null;
};

export type PaginatedLines = {
  total: number;
  items: LineListItem[];
};

export type LineDetail = LineListItem & {
  sourceCidrs: string[];
  socksRemark: string | null;
  createdBy: string;
  socksHost: string | null;
  socksPort: number | null;
  socksUsername: string | null;
  socksPassword: string | null;
  clientSocksDisplay: string;
  currentConfigVersion: string | null;
  clientUuid: string | null;
  lineCodeB32: string | null;
  flowStatsEnabled: boolean;
  socksUdpOverTcp: boolean;
  // 线路级国际 DNS（节点按 SOCKS 主 → WAN 主 → WAN 备 → local 探测切换）
  dnsIntlPrimary: string;
  dnsIntlSecondary: string;
  dnsIntlMode: "doh" | "plain";
  dnsIntlFallback: boolean;
  dnsUpdatedAt: string | null;
  dnsUpdatedBy: string | null;
};

export type DeviceProxyMode = "gateway" | "bypass" | "transparent";
export type DeviceRoutingScheme = "split" | "global" | "direct";

export type ClientDeviceListItem = {
  id: number;
  name: string;
  deviceKey: string;
  lanMac: string | null;
  deviceId: string | null;
  lineId: number | null;
  lineTid: string | null;
  reverseSshPort: number | null;
  reverseHttpPort: number | null;
  sshPublicKeyRegistered: boolean;
  reverseSshSessionState: string;
  proxyMode: DeviceProxyMode;
  routingScheme: DeviceRoutingScheme;
  nameSource: "auto" | "admin";
  codeCleared: boolean;
  lastUpgrade: Record<string, unknown> | null;
  online: boolean;
  /** 线路绑定被撤销（解绑/软恢复/认领）且尚未重新分配线路时非空 */
  bindingRevokedAt: string | null;
  managementState: "online" | "offline";
  serviceState: "active" | "suspended" | "unbound" | "degraded" | "unknown";
  serviceReason: string | null;
  lineEnabled: boolean | null;
  lastSeenAt: string | null;
  agentVersion: string | null;
  baseVersion: string | null;
  boardModel: string | null;
  deviceArch: string | null;
  recommendedVersion: string | null;
  /** 线路要求的最低固件版本（无线路/未设置时为 null） */
  minFirmwareVersion: string | null;
  /** 盒子固件与线路要求的兼容状态 */
  firmwareCompat: "ok" | "too_old" | "unknown";
  createdAt: string;
  subscribedObjectGroupIds: number[] | null;
  /** 所属设备分组 id（多对多，平台组织维度） */
  groupIds: number[];
};

export type ClientDeviceDetail = ClientDeviceListItem & {
  metrics: ClientDeviceMetrics | null;
  lineName: string | null;
  lineCountry: string | null;
  lineTransport: string | null;
  nodeName: string | null;
  /** 客户端 ↔ 转发节点隧道连通判定 */
  tunnelState: "healthy" | "degraded" | "critical" | "unknown";
  tunnelDetail: string | null;
  tunnelHandshakeAgeSec: number | null;
  /** 期望出口与实际策略路由不一致的起始时间 */
  egressDriftSince: string | null;
  /** 当前线路传输协议最近一次变更来源：system=盒子自动同步，其余为平台操作员 */
  transportUpdatedBy: string | null;
  transportUpdatedAt: string | null;
  egress: DeviceEgress | null;
  sshConnectUrl: string | null;
  webRemoteUrl: string | null;
  flashRemoteUrl: string | null;
  /** 设备资源告警阈值：CPU/内存按百分比、连接数按绝对值 */
  metricsThresholds: MetricsThresholds | null;
};

export type MetricsThresholds = {
  enabled: boolean;
  cpuWarn: number;
  cpuCritical: number;
  memWarn: number;
  memCritical: number;
  connEnabled: boolean;
  connWarn: number;
  connCritical: number;
};

export function normalizeMetricsThresholds(
  raw: Record<string, unknown> | null | undefined
): MetricsThresholds | null {
  if (!raw || typeof raw !== "object") return null;
  const num = (value: unknown, fallback: number) =>
    typeof value === "number" && !Number.isNaN(value) ? value : fallback;
  return {
    enabled: raw.enabled !== false,
    cpuWarn: num(raw.cpu_warn, 85),
    cpuCritical: num(raw.cpu_critical, 95),
    memWarn: num(raw.mem_warn, 85),
    memCritical: num(raw.mem_critical, 95),
    connEnabled: raw.conn_enabled === true,
    connWarn: num(raw.conn_warn, 1500),
    connCritical: num(raw.conn_critical, 3000),
  };
}

export type DeviceGroup = {
  id: number;
  name: string;
  description: string | null;
  color: string | null;
  memberCount: number;
  onlineCount: number;
  offlineCount: number;
  degradedCount: number;
  suspendedCount: number;
  routingCounts: Record<string, number>;
  versionCounts: Record<string, number>;
  createdBy: string | null;
  createdAt: string | null;
  updatedAt: string | null;
};

export type DeviceGroupDetail = DeviceGroup & {
  items: ClientDeviceListItem[];
};

export type DeviceEgress = {
  desired: string | null;
  desiredIface: string | null;
  actual: string | null;
  actualIface: string | null;
  drift: boolean;
  /** 当前出口接口 TunStatus up（reality 下为 gfctun） */
  tunUp: boolean | null;
  /** sing-box 连通性样本 ok（缺失降级为进程存活） */
  singboxOk: boolean | null;
  updatedAt: string | null;
};

export function normalizeDeviceEgress(raw: unknown): DeviceEgress | null {
  if (!raw || typeof raw !== "object") return null;
  const x = raw as Record<string, unknown>;
  return {
    desired: (x.desired as string | undefined) ?? null,
    desiredIface: (x.desired_iface as string | undefined) ?? null,
    actual: (x.actual as string | undefined) ?? null,
    actualIface: (x.actual_iface as string | undefined) ?? null,
    drift: Boolean(x.drift),
    tunUp: typeof x.tun_up === "boolean" ? x.tun_up : null,
    singboxOk: typeof x.singbox_ok === "boolean" ? x.singbox_ok : null,
    updatedAt: (x.updated_at as string | undefined) ?? null,
  };
}

export type ClientDeviceMetrics = {
  cpuPercent?: number;
  cpuCores?: number;
  memoryUsedMb?: number;
  memoryTotalMb?: number;
  memoryPercent?: number;
  connectionCount?: number;
  uploadMbps?: number;
  downloadMbps?: number;
  uploadPeakMbps?: number;
  downloadPeakMbps?: number;
  updatedAt?: string;
};

export function normalizeClientDeviceMetrics(
  raw: Record<string, unknown> | null | undefined
): ClientDeviceMetrics | null {
  if (!raw || typeof raw !== "object") return null;

  const system = raw.system as Record<string, unknown> | undefined;
  const memory = system?.memory as Record<string, unknown> | undefined;
  const tunnel = raw.tunnel_traffic as Record<string, unknown> | undefined;

  const cpuPercent =
    (raw.cpu_percent as number | undefined) ??
    (raw.cpuPercent as number | undefined) ??
    (system?.cpu_percent as number | undefined);

  let memoryUsedMb = raw.memory_used_mb as number | undefined;
  let memoryTotalMb = raw.memory_total_mb as number | undefined;
  let memoryPercent = raw.memory_percent as number | undefined;

  if (memory) {
    const usedBytes = memory.used_bytes as number | undefined;
    const totalBytes = memory.total_bytes as number | undefined;
    if (usedBytes != null) memoryUsedMb = Math.round(usedBytes / 1024 / 1024);
    if (totalBytes != null) memoryTotalMb = Math.round(totalBytes / 1024 / 1024);
    if (memory.used_percent != null) memoryPercent = memory.used_percent as number;
  }

  let connectionCount =
    (raw.connection_count as number | undefined) ??
    (raw.connectionCount as number | undefined);
  if (connectionCount == null && tunnel?.active_conns != null) {
    connectionCount = Number(tunnel.active_conns);
  }

  let uploadMbps = raw.upload_mbps as number | undefined;
  let downloadMbps = raw.download_mbps as number | undefined;
  if (tunnel) {
    const windowSec = Number(tunnel.window_seconds) || 1;
    const bytesIn = Number(tunnel.bytes_in) || 0;
    const bytesOut = Number(tunnel.bytes_out) || 0;
    if (uploadMbps == null && bytesOut > 0) {
      uploadMbps = (bytesOut * 8) / windowSec / 1_000_000;
    }
    if (downloadMbps == null && bytesIn > 0) {
      downloadMbps = (bytesIn * 8) / windowSec / 1_000_000;
    }
  }

  return {
    cpuPercent,
    cpuCores: (raw.cpu_cores as number | undefined) ?? (system?.cpu_cores as number | undefined),
    memoryUsedMb,
    memoryTotalMb,
    memoryPercent,
    connectionCount,
    uploadMbps,
    downloadMbps,
    uploadPeakMbps: raw.upload_peak_mbps as number | undefined,
    downloadPeakMbps: raw.download_peak_mbps as number | undefined,
    updatedAt: (raw.ts as string | undefined) ?? (raw.updated_at as string | undefined),
  };
}

export function lineBindingLabel(
  tid: string | null | undefined,
  nodeName: string | null | undefined,
  country: string | null | undefined
): string {
  if (!tid) return "未绑线";
  const parts = [tid, nodeName, country].filter(Boolean);
  return parts.join(" · ");
}

export type StaticRoute = {
  prefix: string;
  next_hop?: string | null;
  device?: string | null;
  comment?: string | null;
};

export type SocksProfile = {
  id: number;
  name: string;
  host: string;
  port: number;
  username: string | null;
  password: string | null;
  country: string | null;
  channel: string | null;
  remark: string | null;
  addressDisplay: string;
  isHealthy: boolean;
  lastProbeAt: string | null;
  lastProbeMs: number | null;
  lastExitIp: string | null;
  lineBindingCount: number;
  createdAt: string | null;
};

/** 告警处理状态：ack 已确认 / snoozed 已挂起 / deferred 已延后。 */
export type AlertHandling = {
  status: "ack" | "snoozed" | "deferred";
  handledBy: string;
  handledAt: string;
  expiresAt: string | null;
};

export type AlertEvent = {
  id: number;
  nodeId: number | null;
  lineId: number | null;
  deviceId: number | null;
  level: string;
  type: string;
  message: string;
  createdAt: string;
  dedupKey?: string | null;
  handling?: AlertHandling | null;
};

export type FlowStat = {
  id: number;
  nodeId: number;
  lineId: number | null;
  windowStart: string;
  windowSeconds: number;
  bytesIn: number;
  bytesOut: number;
  activeConns: number;
  iface: string | null;
};

export type NodeTrafficOverview = {
  nodeId: number;
  nodeName: string;
  country: string | null;
  publicIp: string | null;
  online: boolean;
  last24hBytes: number;
  recentIncrementBytes: number;
  billingPeriodBytes: number;
  billingCycleStartAt: string | null;
  billingCycleEndAt: string | null;
  billingCycleDays: number;
  monthlyQuotaGb: number | null;
  quotaUsedPercent: number | null;
  correctionBytes: number;
  pendingBytes: number;
  monitorIface: string | null;
  status: string;
  lastSampleAt: string | null;
};

export function mapNodeTrafficOverview(raw: Record<string, unknown>): NodeTrafficOverview {
  return {
    nodeId: raw.node_id as number,
    nodeName: raw.node_name as string,
    country: (raw.country as string | null) ?? null,
    publicIp: (raw.public_ip as string | null) ?? null,
    online: raw.online as boolean,
    last24hBytes: raw.last_24h_bytes as number,
    recentIncrementBytes: raw.recent_increment_bytes as number,
    billingPeriodBytes: raw.billing_period_bytes as number,
    billingCycleStartAt: (raw.billing_cycle_start_at as string | null) ?? null,
    billingCycleEndAt: (raw.billing_cycle_end_at as string | null) ?? null,
    billingCycleDays: raw.billing_cycle_days as number,
    monthlyQuotaGb: (raw.monthly_quota_gb as number | null) ?? null,
    quotaUsedPercent: (raw.quota_used_percent as number | null) ?? null,
    correctionBytes: raw.correction_bytes as number,
    pendingBytes: (raw.pending_bytes as number | null) ?? 0,
    monitorIface: (raw.monitor_iface as string | null) ?? null,
    status: raw.status as string,
    lastSampleAt: (raw.last_sample_at as string | null) ?? null,
  };
}

export type PlatformUser = {
  id: number;
  username: string;
  role: string;
  isActive: boolean;
  createdAt: string;
};

export type OperationLog = {
  id: number;
  username: string;
  action: string;
  target: string;
  detail: string | null;
  createdAt: string;
};

/** API returns snake_case; map to camelCase for UI */
export function mapLineItem(raw: Record<string, unknown>): LineListItem {
  return {
    id: raw.id as number,
    tid: raw.tid as string,
    name: raw.name as string,
    nodeId: raw.node_id as number,
    nodeName: raw.node_name as string,
    country: raw.country as string,
    bandwidthMbps: raw.bandwidth_mbps as number,
    labels: Array.isArray(raw.labels) ? (raw.labels as string[]) : [],
    remark: raw.remark as string | null,
    isEnabled: raw.is_enabled as boolean,
    status: raw.status as string,
    createdAt: raw.created_at as string,
    socksProfileId: (raw.socks_profile_id as number | null) ?? null,
    socksName: (raw.socks_name as string | null) ?? null,
    lineType: (raw.line_type as string) || "client",
    clientDeviceId: (raw.client_device_id as number | null) ?? null,
    clientDeviceName: (raw.client_device_name as string | null) ?? null,
    egressDeviceId: (raw.egress_device_id as number | null) ?? null,
    egressDeviceName: (raw.egress_device_name as string | null) ?? null,
    egressRole: (raw.egress_role as string | null) ?? null,
    transport: raw.transport === "awg" ? "awg" : "reality",
    awgInnerIp: (raw.awg_inner_ip as string | null) ?? null,
    awgParamsVersion: (raw.awg_params_version as number | null) ?? null,
    wstunnelEnabled: Boolean(raw.wstunnel_enabled),
    healthStatus: (raw.health_status as string) || "unknown",
    deviceEgressActual: (raw.device_egress_actual as string | null) ?? null,
    transportUpdatedBy: (raw.transport_updated_by as string | null) ?? null,
    transportUpdatedAt: (raw.transport_updated_at as string | null) ?? null,
  };
}

export function mapLineDetail(raw: Record<string, unknown>): LineDetail {
  const base = mapLineItem(raw);
  return {
    ...base,
    sourceCidrs: raw.source_cidrs as string[],
    socksRemark: raw.socks_remark as string | null,
    createdBy: raw.created_by as string,
    socksHost: (raw.socks_host as string | null) ?? null,
    socksPort: (raw.socks_port as number | null) ?? null,
    socksUsername: raw.socks_username as string | null,
    socksPassword: raw.socks_password as string | null,
    clientSocksDisplay: (raw.client_socks_display as string) || "N/A",
    currentConfigVersion: raw.current_config_version as string | null,
    clientUuid: (raw.client_uuid as string | null) ?? null,
    lineCodeB32: (raw.line_code_b32 as string | null) ?? null,
    flowStatsEnabled: raw.flow_stats_enabled !== false,
    socksUdpOverTcp: raw.socks_udp_over_tcp !== false,
    dnsIntlPrimary: (raw.dns_intl_primary as string) || "1.1.1.1",
    dnsIntlSecondary: (raw.dns_intl_secondary as string) || "",
    dnsIntlMode: raw.dns_intl_mode === "plain" ? "plain" : "doh",
    dnsIntlFallback: raw.dns_intl_fallback !== false,
    dnsUpdatedAt: (raw.dns_updated_at as string | null) ?? null,
    dnsUpdatedBy: (raw.dns_updated_by as string | null) ?? null,
  };
}

export type TransportSwitchOut = {
  switchId: number;
  lineId: number;
  fromTransport: string;
  toTransport: string;
  result: string;
  beforeState: Record<string, unknown>;
  afterState: Record<string, unknown>;
};

export type SwitchHistoryRow = {
  id: number;
  operatorId: string | null;
  fromTransport: string;
  toTransport: string;
  reasonCategory: string;
  reasonText: string | null;
  result: string;
  requestedAt: string | null;
  appliedAt: string | null;
  verifiedAt: string | null;
  note: string | null;
};

export function mapSwitchHistory(raw: Record<string, unknown>): SwitchHistoryRow {
  return {
    id: raw.id as number,
    operatorId: (raw.operator_id as string | null) ?? null,
    fromTransport: (raw.from_transport as string) || "",
    toTransport: (raw.to_transport as string) || "",
    reasonCategory: (raw.reason_category as string) || "",
    reasonText: (raw.reason_text as string | null) ?? null,
    result: (raw.result as string) || "",
    requestedAt: (raw.requested_at as string | null) ?? null,
    appliedAt: (raw.applied_at as string | null) ?? null,
    verifiedAt: (raw.verified_at as string | null) ?? null,
    note: (raw.note as string | null) ?? null,
  };
}

export function mapClientDevice(raw: Record<string, unknown>): ClientDeviceListItem {
  return {
    id: raw.id as number,
    name: raw.name as string,
    deviceKey: raw.device_key as string,
    lanMac: (raw.lan_mac as string | null) ?? null,
    deviceId: (raw.device_id as string | null) ?? null,
    lineId: (raw.line_id as number | null) ?? null,
    lineTid: (raw.line_tid as string | null) ?? null,
    reverseSshPort: (raw.reverse_ssh_port as number | null) ?? null,
    reverseHttpPort: (raw.reverse_http_port as number | null) ?? null,
    sshPublicKeyRegistered: Boolean(raw.ssh_public_key_registered),
    reverseSshSessionState: String(raw.reverse_ssh_session_state || "idle"),
    proxyMode: ((raw.proxy_mode as string) || "gateway") as DeviceProxyMode,
    routingScheme: ((raw.routing_scheme as string) || "split") as DeviceRoutingScheme,
    nameSource: ((raw.name_source as string) || "auto") === "admin" ? "admin" : "auto",
    codeCleared: Boolean(raw.code_cleared),
    lastUpgrade: (raw.last_upgrade as Record<string, unknown> | null) ?? null,
    online: raw.online as boolean,
    bindingRevokedAt: (raw.binding_revoked_at as string | null) ?? null,
    managementState: (raw.management_state as ClientDeviceListItem["managementState"]) || (raw.online ? "online" : "offline"),
    serviceState: (raw.service_state as ClientDeviceListItem["serviceState"]) || "unknown",
    serviceReason: (raw.service_reason as string | null) ?? null,
    lineEnabled: (raw.line_enabled as boolean | null) ?? null,
    lastSeenAt: (raw.last_seen_at as string | null) ?? null,
    agentVersion: (raw.agent_version as string | null) ?? null,
    baseVersion: (raw.base_version as string | null) ?? null,
    boardModel: (raw.board_model as string | null) ?? null,
    deviceArch: (raw.device_arch as string | null) ?? null,
    recommendedVersion: (raw.recommended_version as string | null) ?? null,
    minFirmwareVersion: (raw.min_firmware_version as string | null) ?? null,
    firmwareCompat: ((raw.firmware_compat as string) || "unknown") as ClientDeviceListItem["firmwareCompat"],
    createdAt: raw.created_at as string,
    subscribedObjectGroupIds: (raw.subscribed_object_group_ids as number[] | null) ?? null,
    groupIds: (raw.group_ids as number[] | null) ?? [],
  };
}

export function mapClientDeviceDetail(raw: Record<string, unknown>): ClientDeviceDetail {
  const base = mapClientDevice(raw);
  const rawMetrics = raw.metrics as Record<string, unknown> | null | undefined;
  return {
    ...base,
    metrics: normalizeClientDeviceMetrics(rawMetrics),
    lineName: (raw.line_name as string | null) ?? null,
    lineCountry: (raw.line_country as string | null) ?? null,
    lineTransport: (raw.line_transport as string | null) ?? null,
    nodeName: (raw.node_name as string | null) ?? null,
    tunnelState: (raw.tunnel_state as ClientDeviceDetail["tunnelState"]) || "unknown",
    tunnelDetail: (raw.tunnel_detail as string | null) ?? null,
    tunnelHandshakeAgeSec: (raw.tunnel_handshake_age_sec as number | null) ?? null,
    egressDriftSince: (raw.egress_drift_since as string | null) ?? null,
    transportUpdatedBy: (raw.transport_updated_by as string | null) ?? null,
    transportUpdatedAt: (raw.transport_updated_at as string | null) ?? null,
    egress: normalizeDeviceEgress(rawMetrics?.egress),
    sshConnectUrl: (raw.ssh_connect_url as string | null) ?? null,
    webRemoteUrl: (raw.web_remote_url as string | null) ?? null,
    flashRemoteUrl: (raw.flash_remote_url as string | null) ?? null,
    metricsThresholds: normalizeMetricsThresholds(
      raw.metrics_thresholds as Record<string, unknown> | null | undefined
    ),
  };
}

/** 设备出口（主出口 + 分流出口），含盒子心跳上报的运行态（ADR-0004）。 */
export type DeviceEgressRow = {
  id: number;
  deviceId: number;
  lineId: number;
  role: "primary" | "secondary" | string;
  label: string | null;
  isEnabled: boolean;
  platformRef: string | null;
  lineName: string | null;
  nodeId: number | null;
  nodeName: string | null;
  country: string | null;
  transport: string | null;
  bandwidthMbps: number | null;
  tunnelStatus: string | null;
  iface: string | null;
  mark: string | null;
  table: string | null;
  pref: number | null;
  lastHandshakeAgeSec: number | null;
  rxBytes: number | null;
  txBytes: number | null;
  message: string | null;
  orphan: boolean;
  runtimeAt: string | null;
};

export function mapDeviceEgressRow(raw: Record<string, unknown>): DeviceEgressRow {
  return {
    id: Number(raw.id ?? 0),
    deviceId: Number(raw.device_id ?? 0),
    lineId: Number(raw.line_id ?? 0),
    role: String(raw.role ?? "secondary"),
    label: (raw.label as string | null) ?? null,
    isEnabled: raw.is_enabled !== false,
    platformRef: (raw.platform_ref as string | null) ?? null,
    lineName: (raw.line_name as string | null) ?? null,
    nodeId: (raw.node_id as number | null) ?? null,
    nodeName: (raw.node_name as string | null) ?? null,
    country: (raw.country as string | null) ?? null,
    transport: (raw.transport as string | null) ?? null,
    bandwidthMbps: (raw.bandwidth_mbps as number | null) ?? null,
    tunnelStatus: (raw.tunnel_status as string | null) ?? null,
    iface: (raw.iface as string | null) ?? null,
    mark: (raw.mark as string | null) ?? null,
    table: (raw.table as string | null) ?? null,
    pref: (raw.pref as number | null) ?? null,
    lastHandshakeAgeSec: (raw.last_handshake_age_sec as number | null) ?? null,
    rxBytes: (raw.rx_bytes as number | null) ?? null,
    txBytes: (raw.tx_bytes as number | null) ?? null,
    message: (raw.message as string | null) ?? null,
    orphan: Boolean(raw.orphan),
    runtimeAt: (raw.runtime_at as string | null) ?? null,
  };
}

export function egressStatusMeta(
  status: string | null,
  orphan: boolean,
  isEnabled: boolean
): { color: string; label: string } {
  if (orphan) return { color: "volcano", label: "orphan（已解绑·策略仍引用）" };
  switch (status) {
    case "up":
    case "healthy":
      return { color: "green", label: "运行中" };
    case "degraded":
      return { color: "orange", label: "降级" };
    case "down":
    case "critical":
      return { color: "red", label: "不通" };
    case "conflict":
      return { color: "volcano", label: "冲突（禁止重建）" };
    case "invalid":
      return { color: "red", label: "配置无效" };
    case "orphan":
      return { color: "volcano", label: "orphan（已解绑·策略仍引用）" };
    case "disabled":
      return { color: "default", label: "已停用" };
    default:
      return { color: "default", label: isEnabled ? "待上报" : "未启用" };
  }
}

export function mapDeviceGroup(raw: Record<string, unknown>): DeviceGroup {
  return {
    id: raw.id as number,
    name: raw.name as string,
    description: (raw.description as string | null) ?? null,
    color: (raw.color as string | null) ?? null,
    memberCount: Number(raw.member_count ?? 0),
    onlineCount: Number(raw.online_count ?? 0),
    offlineCount: Number(raw.offline_count ?? 0),
    degradedCount: Number(raw.degraded_count ?? 0),
    suspendedCount: Number(raw.suspended_count ?? 0),
    routingCounts: (raw.routing_counts as Record<string, number> | null) ?? {},
    versionCounts: (raw.version_counts as Record<string, number> | null) ?? {},
    createdBy: (raw.created_by as string | null) ?? null,
    createdAt: (raw.created_at as string | null) ?? null,
    updatedAt: (raw.updated_at as string | null) ?? null,
  };
}

export function mapDeviceGroupDetail(raw: Record<string, unknown>): DeviceGroupDetail {
  const items = Array.isArray(raw.items)
    ? (raw.items as Record<string, unknown>[]).map(mapClientDevice)
    : [];
  return { ...mapDeviceGroup(raw), items };
}

export function mapNode(raw: Record<string, unknown>): NodeRow {
  return {
    id: raw.id as number,
    nodeKey: (raw.nodeKey as string) || "",
    name: raw.name as string,
    region: raw.region as string,
    country: (raw.country as string) || raw.region as string,
    publicIp: (raw.publicIp as string) || null,
    isActive: raw.isActive as boolean,
    online: raw.online as boolean,
    connectMode: (raw.connectMode as string) || "ethernet",
    lastSeenAt: (raw.lastSeenAt as string) || null,
    currentConfigVersion: (raw.currentConfigVersion as string) || null,
    createdAt: (raw.createdAt as string) || null,
    monthlyQuotaGb: (raw.monthlyQuotaGb as number | null) ?? null,
    quotaUsedPercent: (raw.quotaUsedPercent as number | null) ?? null,
  };
}

export function quotaPercentInt(percent: number | null | undefined): number | null {
  if (percent == null) return null;
  return Math.round(percent);
}

export function trafficUsageTagColor(
  percent: number | null,
  hasQuota: boolean
): "default" | "green" | "orange" | "red" {
  if (!hasQuota) return "default";
  if (percent == null) return "default";
  if (percent >= 95) return "red";
  if (percent >= 85) return "orange";
  return "green";
}

export function trafficUsageLabel(node: Pick<NodeRow, "monthlyQuotaGb" | "quotaUsedPercent">): string {
  if (!node.monthlyQuotaGb) return "无限制";
  const pct = quotaPercentInt(node.quotaUsedPercent);
  return pct == null ? "—" : `${pct}%`;
}

export function nodeOptionLabel(n: NodeRow): string {
  const ip = n.publicIp ? ` ${n.publicIp}` : "";
  const st = n.online ? "在线" : "离线";
  let traffic = "";
  if (n.monthlyQuotaGb) {
    const pct = quotaPercentInt(n.quotaUsedPercent);
    if (pct != null) {
      const warn = pct >= 95 ? " ⚠⚠" : pct >= 85 ? " ⚠" : "";
      traffic = ` · 流量 ${pct}%${warn}`;
    }
  } else {
    traffic = " · 无限制";
  }
  return `#${n.id} ${n.name} (${n.region})${ip} [${st}]${traffic}`;
}

export function mapDashboard(raw: Record<string, unknown>): Dashboard {
  return {
    nodeTotal: raw.node_total as number,
    nodeOnline: raw.node_online as number,
    lineTotal: raw.line_total as number,
    lineActive: raw.line_active as number,
    socksTotal: raw.socks_total as number,
    socksOnline: (raw.socks_online as number) ?? 0,
    socksOffline: (raw.socks_offline as number) ?? 0,
    alertOpen: raw.alert_open as number,
    socksAlertOpen: (raw.socks_alert_open as number) ?? 0,
  };
}

export function alertCategory(type: string): "socks" | "node" | "client" | "other" {
  if (type.startsWith("socks_down_")) return "socks";
  if (
    type === "client_egress_drift" ||
    type === "client_offline" ||
    type === "tunnel_down" ||
    type === "tunnel_degraded" ||
    type === "egress_down" ||
    type === "egress_orphan"
  ) {
    return "client";
  }
  if (
    type.startsWith("service_down_") ||
    type === "node_offline" ||
    type === "config_apply_failed" ||
    type.startsWith("traffic_quota_")
  ) {
    return "node";
  }
  return "other";
}

export function alertTypeLabel(type: string): string {
  if (type.startsWith("socks_down_")) return "SOCKS 故障";
  if (type.startsWith("service_down_")) return `服务 ${type.replace("service_down_", "")}`;
  if (type === "node_offline") return "节点离线";
  if (type === "client_egress_drift") return "出口漂移";
  if (type === "client_offline") return "客户端离线";
  if (type === "tunnel_down") return "隧道不通";
  if (type === "tunnel_degraded") return "隧道异常";
  if (type === "egress_down") return "分流出口不可用";
  if (type === "egress_orphan") return "分流出口 orphan";
  if (type === "config_apply_failed") return "配置失败";
  if (type.startsWith("traffic_quota_")) return "流量配额";
  return type;
}

export function mapSocks(raw: Record<string, unknown>): SocksProfile {
  return {
    id: raw.id as number,
    name: raw.name as string,
    host: raw.host as string,
    port: raw.port as number,
    username: raw.username as string | null,
    password: raw.password as string | null,
    country: (raw.country as string) || null,
    channel: (raw.channel as string) || null,
    remark: raw.remark as string | null,
    addressDisplay: (raw.address_display as string) || "",
    isHealthy: raw.is_healthy as boolean,
    lastProbeAt: (raw.last_probe_at as string | null) ?? null,
    lastProbeMs: (raw.last_probe_ms as number | null) ?? null,
    lastExitIp: (raw.last_exit_ip as string | null) ?? null,
    lineBindingCount: (raw.line_binding_count as number) ?? 0,
    createdAt: raw.created_at as string | null,
  };
}
