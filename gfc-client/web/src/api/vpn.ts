import { get } from './http'

export const vpnApi = {
  services: () => get<Record<string, unknown>>('/vpn/services'),
}
