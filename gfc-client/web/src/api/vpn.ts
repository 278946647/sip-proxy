import { get } from './http'

export interface VpnLocalKey {
  role: 'system' | 'outbound'
  tunnel_id?: string
  tunnel_name: string
  type: string
  interface: string
  public_key: string
  fingerprint: string
  ref_count: number
}

export const vpnApi = {
  services: () => get<Record<string, unknown>>('/vpn/services'),
  localKeys: () => get<{ keys: VpnLocalKey[] }>('/vpn/local-keys'),
}
