import { del, get, post } from './http'

export interface NodeEndpoint {
  protocol: string
  port: number
  label: string
}

export interface ConnectivityOverview {
  activation: {
    code_present: boolean
    control_plane: string
    line_id: string
    line_name: string
    device_id: string
    registered: boolean
  }
  agent: Record<string, unknown>
  nodes: {
    total: number
    enabled: number
    by_protocol: Record<string, number>
  }
  singbox: Record<string, unknown>
  generated_at: string
}

export interface NodeLatencyResult {
  id: string
  name: string
  address: string
  port: number
  endpoints: NodeEndpoint[]
  ok: boolean
  latency_ms: number
  loss_rate: number
  packet_count: number
  error?: string
}

export interface ConnectivityHealthSample {
  at: string
  ok: boolean
  latency_ms: number
  loss_rate: number
  packet_count: number
  error?: string
}

export interface ConnectivityHealthNode {
  id: string
  name: string
  address: string
  protocol: string
  port: number
  endpoints?: NodeEndpoint[]
  latest?: ConnectivityHealthSample
  samples: ConnectivityHealthSample[]
  success: number
  total: number
}

export interface ConnectivityHealthEvent {
  at: string
  group_id: string
  group_name: string
  from: string
  to: string
}

export interface ConnectivityHealthSnapshot {
  nodes: ConnectivityHealthNode[]
  events: ConnectivityHealthEvent[]
  last_check: string
}

export interface CollectorNode {
  id: string
  name: string
  address: string
  enabled: boolean
  used_raw_bytes: number
  agg_points: number
}

export interface CollectorStatus {
  paused: boolean
  running: boolean
  mode: string
  interval_ms: number
  packets_per_sec: number
  max_nodes: number
  enabled_count: number
  nodes: CollectorNode[]
  updated_at: string
}

export interface HistorySample {
  at: string
  latency_ms: number
  loss_rate: number
  ok: boolean
}

export interface ConnectivityHistory {
  id: string
  range: string
  from?: number
  to?: number
  resolution_sec: number
  retention_hours: number
  raw_retention_hours?: number
  source: string
  samples: HistorySample[]
}

export interface EgressEvent {
  at: string
  from: string
  to: string
  ok: boolean
  actor?: string
  detail?: string
}

export interface EgressStatus {
  desired: 'awg' | 'vless' | string
  desired_iface: string
  actual: string
  actual_iface: string
  drift: boolean
  table: number
  awg_iface: string
  tun_iface: string
  awg_up: boolean
  tun_up: boolean
  singbox_ok: boolean
  awg_handshake_age_s: number
  updated_at: string
  events: EgressEvent[]
}

export interface CustomerAppSplitItem {
  id: string
  key?: string
  name: string
  builtin: boolean
  source?: string
  description?: string
  domain_count: number
  subnet_count: number
  policy_id?: string
  action: 'direct' | 'proxy' | 'tunnel' | 'unset' | string
  tunnel_id?: string
  policy_enabled: boolean
}

export interface CustomerTunnelOption {
  id: string
  name: string
  enabled: boolean
  link_up: boolean
  if_name: string
}

export interface CustomerAppOption {
  id: string
  name: string
  domain_count: number
  subnet_count: number
  source?: string
}

export interface CustomerAppSplit {
  items: CustomerAppSplitItem[]
  available_apps: CustomerAppOption[]
  hidden_builtins: Array<{ key: string; name: string }>
  tunnels: CustomerTunnelOption[]
  default_action: 'system' | 'direct' | 'proxy'
  egress: {
    actual: string
    actual_iface: string
    awg_iface: string
    tun_iface: string
    exit_id?: string
    exit_name?: string
    exit_region?: string
  }
}

export interface CustomerConnRow {
  id: string
  iface: string
  line: string
  network: string
  host: string
  source: string
  destination: string
  up_bps: number
  down_bps: number
  duration_s: number
  rule?: string
  state?: string
  rates_known: boolean
}

export interface CustomerConnections {
  rows: CustomerConnRow[]
  clash_ok: boolean
  summary: { up_bps: number; down_bps: number; active: number }
  warnings: string[]
  generated_at: string
}

export interface CustomerTraffic {
  egress: { target: string; iface: string; label: string }
  hours: number
  interval_seconds: number
  samples: Array<{ ts: string; rate_in_bps: number; rate_out_bps: number; bytes_in: number; bytes_out: number }>
  summary: Record<string, number>
  month: { month: string; bytes_in: number; bytes_out: number }
}

export const connectivityApi = {
  activation: () => get<Record<string, unknown>>('/activation'),
  flashCode: (code: string, resetState = false) => post<Record<string, unknown>>('/activation/flash', { code, reset_state: resetState }),
  clearActivation: () => del<Record<string, unknown>>('/activation'),
  notifyRebind: () => post<Record<string, unknown>>('/activation/notify-rebind'),
  nodes: () => get<Record<string, unknown>>('/nodes'),
  agent: () => get<Record<string, unknown>>('/agent'),
  overview: () => get<ConnectivityOverview>('/connectivity/overview'),
  testNodes: (ids: string[] = []) =>
    post<{ results: NodeLatencyResult[]; tested_at: string }>('/connectivity/nodes/test', { ids }),
  health: () => get<ConnectivityHealthSnapshot>('/connectivity/health'),
  healthCheck: () => post<ConnectivityHealthSnapshot>('/connectivity/health/check', {}),
  history: (id: string, opts: { range?: string; from?: number; to?: number } = {}) =>
    get<ConnectivityHistory>('/connectivity/history', {
      id,
      range: opts.range,
      from: opts.from,
      to: opts.to,
    }),
  collector: () => get<CollectorStatus>('/connectivity/collector'),
  setCollector: (body: {
    paused?: boolean
    node_id?: string
    enabled?: boolean
    nodes?: Record<string, boolean>
  }) => post<CollectorStatus>('/connectivity/collector', body),
  egress: () => get<EgressStatus>('/connectivity/egress'),
  switchEgress: (target: 'awg' | 'vless') =>
    // 切换到未就绪的 awg0 时后端会触发一次完整数据面 apply（重启 sing-box/unbound），
    // 耗时可达 15~30s；全局 12s 超时会误判为失败（实际切换已在后台完成）。
    post<{ status: EgressStatus; switched: boolean }>('/connectivity/egress/switch', { target }, { timeout: 90000 }),

  // 客户看板
  customerAppSplit: () => get<CustomerAppSplit>('/connectivity/app-split'),
  saveCustomerAppSplit: (body: {
    op: 'save' | 'set-default' | 'set' | 'clear' | 'add' | 'delete' | 'restore_builtin'
    app_id?: string
    action?: 'direct' | 'proxy' | 'system' | 'tunnel' | ''
    tunnel_id?: string
    app_ids?: string[]
    key?: string
    items?: Array<{ app_id: string; action: string; tunnel_id?: string }>
  }) =>
    post<Record<string, unknown>>('/connectivity/app-split', body, {
      // 允许 4xx 正常返回，便于识别 403 auth_required 并弹出鉴权框。
      timeout: 90000,
      validateStatus: (status) => status >= 200 && status < 500,
    }),
  customerConnections: () => get<CustomerConnections>('/connectivity/connections'),
  customerTraffic: (hours = 6) => get<CustomerTraffic>(`/connectivity/traffic?hours=${hours}`),
}
