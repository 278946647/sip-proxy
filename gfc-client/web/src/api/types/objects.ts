export type AddressKind = 'subnet' | 'range' | 'fqdn' | 'geoip'
export type RuleAction = 'proxy' | 'direct'
export type AppKind = 'proxy' | 'direct'

export interface Address {
  id: string
  name: string
  desc?: string
  created_at?: string
  updated_at?: string
  kind: AddressKind
  cidr?: string
  start_ip?: string
  end_ip?: string
  domain?: string
  country_code?: string
  action?: RuleAction
}

export interface AddressGroup {
  id: string
  name: string
  desc?: string
  created_at?: string
  updated_at?: string
  member_ids: string[]
  action?: RuleAction
}

export interface AppEntry {
  id: string
  name: string
  desc?: string
  created_at?: string
  updated_at?: string
  kind: AppKind
  category?: string
  domains: string[]
  subnets: string[]
}

