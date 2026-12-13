// 策略路由（nft 平面）类型，与 internal/policyrouting 对齐。
// 所有分流决策在 nft 完成：命中组 → 打 mark 0x2023 → ip rule → table 2022 → 隧道。

export type GroupKind = 'src_cidr' | 'dst_cidr' | 'domain' | 'geoip'
export type PolicyAction = 'direct' | 'proxy' | 'tunnel'
export type DefaultAction = 'system' | 'direct' | 'proxy'

// 统一对象库：对象由组引用，组由策略引用。
export type ObjectType = 'subnet' | 'range' | 'fqdn' | 'country'

// 本地应用库：一条记录 = 一组域名 + 一组网段，策略按「目的 IP ∈ 网段 或 域名命中」匹配。
export interface PRApp {
  id: string
  name: string
  category?: string
  description?: string
  domains?: string[]
  subnets?: string[]
  source?: string
  ref_count?: number
}

export interface PRObject {
  id: string
  name: string
  type: ObjectType
  value: string
  description?: string
  source?: string
  ref_count?: number
}

// 默认方向：system=沿用系统 split/global；direct=反向模式（默认直连）；proxy=默认全部代理
export interface PRSettings {
  default_action: DefaultAction
}

export interface PRGroup {
  id: string
  name: string
  kind: GroupKind
  // 新数据：引用对象库的 ID；members 为旧版内联原始值（只读展示）。
  member_ids?: string[]
  members: string[]
  description?: string
  ref_count?: number
  // "" | "manual" = user-created; "legacy_import" = mirrored from objects.json
  // at startup; "platform" = mirrored from control-plane subscription.
  // Imported / platform groups are read-only here — edit the source object in
  // 「对象管理」 and it will be re-imported on restart / next sync.
  source?: 'manual' | 'legacy_import' | 'platform'
  legacy_id?: string
}

// GeoIP 国家 CIDR 文本缓存（apply 时展开为 nft 集合）
export interface GeoIPCountry {
  country: string
  count: number
  bytes: number
  updated_at?: string
  cached: boolean
}

export interface GeoIPSyncResult {
  updated: string[]
  errors: string[]
  countries: GeoIPCountry[]
}

export interface PRPolicy {
  id: string
  enabled: boolean
  name: string
  rank: number
  match_src_group_id?: string
  match_dst_group_id?: string
  match_domain_group_id?: string
  match_app_id?: string
  action: PolicyAction
  tunnel_id?: string
  overrides_system?: boolean
  danger_ack?: boolean
  notes?: string
  status?: string
  reason?: string
  danger_texts?: string[]
}

export interface PRDomainResolveEntry {
  ips: string[]
  error?: string
  source: string // unbound:5353 (OpenWrt) | unbound:53 | wildcard
}

export interface PRLearnedDomain {
  qname: string
  pattern: string
  ips: string[]
  expires_at: string
  source: string
}

export interface PRDomainGroupMap {
  group_id: string
  group_name: string
  usr_dom_set: string
  domains: Record<string, PRDomainResolveEntry>
  learned?: PRLearnedDomain[]
  ips: string[]
}

export interface PRDomainMap {
  resolver: string
  snoop?: string
  updated_at: string
  groups: Record<string, PRDomainGroupMap>
}

export interface PRApplyResult {
  groups: PRGroup[]
  policies: PRPolicy[]
  dataplane_applied: boolean
  dataplane_note: string
  domain_map: PRDomainMap
}

export interface PRProbeRequest {
  probe_src?: string
  probe_dst?: string
  probe_domain?: string
  resolved_ips?: string[]
}

export interface PRProbeHop {
  layer: string // safety_rail | user_override | system_default
  id?: string
  name?: string
  action?: string
  tunnel_id?: string
  tunnel_name?: string
  matched: boolean
  reason: string
}

export interface PRProbeResult {
  ingress_eligible: boolean
  ingress_reason: string
  proxy_mode: string
  resolved_ips?: string[]
  usr_dom_sets?: string[]
  resolve_source?: string
  chain: PRProbeHop[]
  winner_id: string
  winner_layer: string
  winner_name?: string
  action: string
  reason: string
  dataplane_note?: string
}

export interface PRSetView {
  name: string
  count: number
  sample: string[]
  writable: string
}

export interface PRSystemRule {
  id: string
  name: string
  action: string
  layer: string
  covered_by?: string
  covered_by_name?: string
}

// —— 自定义隧道（线路 / 出站） ——
export type TunnelType = 'wireguard' | 'amneziawg' | 'system' | 'gre'

export interface PRTunnelPeer {
  public_key: string
  preshared_key?: string
  endpoint_host?: string
  endpoint_port?: number
  allowed_ips: string[]
  persistent_keepalive?: number
}

export interface PRAwgParams {
  jc?: number
  jmin?: number
  jmax?: number
  s1?: number
  s2?: number
  s3?: number
  s4?: number
  h1?: string
  h2?: string
  h3?: string
  h4?: string
}

export interface PRTunnelStatus {
  link_up: boolean
  last_handshake?: number
}

export interface PRTunnel {
  id: string
  name: string
  type: TunnelType
  if_name: string
  mark: string
  table: string
  pref: number
  enabled: boolean
  addresses: string[]
  listen_port?: number
  peers: PRTunnelPeer[]
  awg?: PRAwgParams
  description?: string
  source?: string
  public_key?: string
  private_key?: string
  status?: PRTunnelStatus
  // ADR-0004：平台下发的分流出口隧道标记。
  platform_ref?: string
  orphan?: boolean
  mtu?: number
}

export interface PRTunnelKeypair {
  private_key: string
  public_key: string
  fingerprint: string
}

export interface PROverviewUserPolicy {
  id: string
  name: string
  enabled: boolean
  rank: number
  action: string
  tunnel_id?: string
  src_group?: string
  dst_group?: string
  domain_group?: string
  app?: string
  status?: string
  reason?: string
}

export interface PROverviewFirewall {
  id: string
  name: string
  enabled: boolean
  rank: number
  action: string
  nat?: string
  src_zones?: string[]
  dst_zones?: string[]
  src_cidrs?: string[]
  dst_cidrs?: string[]
  services?: string[]
  comment?: string
}

export interface PRNFTRule {
  handle: number
  expr: string
  comment?: string
  kind: 'user' | 'system' | 'firewall'
  policy_id?: string
  policy_name?: string
}

export interface PRNFTChain {
  table: string
  name: string
  type?: string
  hook?: string
  priority?: string
  policy?: string
  rules: PRNFTRule[]
}

export interface PRNFTSet {
  name: string
  type?: string
  flags?: string
  count: number
}

export interface PRNFTTable {
  name: string
  chains: PRNFTChain[]
  sets: PRNFTSet[]
}

export interface PRIPRule {
  priority: number
  fwmark?: string
  lookup?: string
  raw: string
}

export interface PRRouteTable {
  table: string
  lines: string[]
}

export interface PRDataplane {
  available: boolean
  tables: PRNFTTable[]
  ip_rules: PRIPRule[]
  routes: PRRouteTable[]
  error?: string
  generated_at: string
}

export interface PRPolicyOverview {
  safety: PRSystemRule[]
  system_rules: PRSystemRule[]
  user_policy: PROverviewUserPolicy[]
  firewall: PROverviewFirewall[]
  dataplane: PRDataplane
  system: {
    default_action: DefaultAction
    proxy_mode: string
    routing_mode: string
    mark_path: string
    dataplane_applied: boolean
    dataplane_note: string
  }
  dns: { domestic: number; international: number; block: number }
  meta: { generated_at: string; readonly: boolean }
}

export interface PRSystemRules {
  proxy_mode: string
  routing_mode: string
  default_action: DefaultAction
  mark_path: string
  safety_rail_health: Record<string, unknown>
  sets: Record<string, PRSetView>
  customer_hosts_hint: string
  default_rules: PRSystemRule[]
  user_overrides: PRPolicy[]
  ip_rules: string
  table_2022: string
  dataplane_applied: boolean
  dataplane_note: string
  snapshot_source: string
  domain_map: PRDomainMap
}
