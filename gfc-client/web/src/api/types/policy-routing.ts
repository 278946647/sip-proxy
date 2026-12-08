// 策略路由（nft 平面）类型，与 internal/policyrouting 对齐。
// 所有分流决策在 nft 完成：命中组 → 打 mark 0x2023 → ip rule → table 2022 → 隧道。

export type GroupKind = 'src_cidr' | 'dst_cidr' | 'domain' | 'geoip'
export type PolicyAction = 'direct' | 'proxy'
export type DefaultAction = 'system' | 'direct' | 'proxy'

// 默认方向：system=沿用系统 split/global；direct=反向模式（默认直连）；proxy=默认全部代理
export interface PRSettings {
  default_action: DefaultAction
}

export interface PRGroup {
  id: string
  name: string
  kind: GroupKind
  members: string[]
  description?: string
  ref_count?: number
  // "" | "manual" = user-created; "legacy_import" = mirrored from objects.json
  // at startup. Imported groups are read-only here — edit the source object in
  // 「对象管理」 and it will be re-imported on restart.
  source?: 'manual' | 'legacy_import'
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
  action: PolicyAction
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
