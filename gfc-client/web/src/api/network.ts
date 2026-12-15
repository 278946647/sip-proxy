import { get, post, put } from './http'

// 写网络配置会同步触发 network/dnsmasq/gfc-routing 重启，远超默认 12s。
const APPLY_TIMEOUT = { timeout: 90000 }

export const networkApi = {
  summary: () => get<Record<string, unknown>>('/network'),
  interfaces: () => get<Record<string, unknown>>('/network/interfaces'),
  routingTable: () => get<Record<string, unknown>>('/network/routing-table'),
  uci: () => get<Record<string, unknown>>('/network/uci'),
  updateIface: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/interface', payload),
  updateDevice: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/device', payload),
  deleteDevice: (name: string) => post<Record<string, unknown>>('/network/device/delete', { name }),
  deleteIface: (name: string) => post<Record<string, unknown>>('/network/interface/delete', { name, confirm_timeout_sec: 90 }),
  applyGateway: (payload: Record<string, unknown>) => post<Record<string, unknown>>('/network/gateway/apply', payload),
  confirmIface: (token: string) => post<Record<string, unknown>>('/network/interface/confirm', { token }),
  rollbackIface: () => post<Record<string, unknown>>('/network/interface/rollback', {}),
  bridge: () => get<Record<string, unknown>>('/network/bridge'),
  updateBridge: (payload: Record<string, unknown>) =>
    put<Record<string, unknown>>('/network/bridge', payload, APPLY_TIMEOUT),
  wan: () => get<Record<string, unknown>>('/network/wan'),
  // 切 WAN 只 reload 该接口，不重启 netifd/dnsmasq，超时保持默认。
  updateWan: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/wan', payload),
  dhcp: () => get<Record<string, unknown>>('/network/dhcp'),
  updateDhcp: (payload: Record<string, unknown>) =>
    put<Record<string, unknown>>('/network/dhcp', payload, APPLY_TIMEOUT),
  ifaceDhcp: (name: string) => get<Record<string, unknown>>(`/network/dhcp/iface?name=${encodeURIComponent(name)}`),
  updateIfaceDhcp: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/dhcp/iface', payload),
  zones: () => get<Record<string, unknown>>('/network/zones'),
  updateZones: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/zones', payload),
  firewallPolicies: () => get<Record<string, unknown>>('/network/firewall/policies'),
  updateFirewallPolicies: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/firewall/policies', payload),
  firewallPreview: () => get<Record<string, unknown>>('/network/firewall/preview'),
  routes: () => get<Record<string, unknown>>('/network/routes'),
  // 保存路由会触发 network/dnsmasq/gfc-routing 重启，12s 全局超时必然偶发超时，单独放宽。
  updateRoutes: (payload: Record<string, unknown>) =>
    put<Record<string, unknown>>('/network/routes', payload, APPLY_TIMEOUT),
  routeDevices: () => get<Record<string, unknown>>('/network/route-devices'),
  vlan: () => get<Record<string, unknown>>('/network/vlan'),
  updateVlan: (payload: Record<string, unknown>) =>
    put<Record<string, unknown>>('/network/vlan', payload, APPLY_TIMEOUT),
  trafficHistory: (hours = 24, iface = 'gfctun') =>
    get<Record<string, unknown>>(`/network/traffic/history?hours=${hours}&iface=${encodeURIComponent(iface)}`),
  trafficInterfaces: (includeTunnel = true) =>
    get<Record<string, unknown>>(`/network/traffic/interfaces?include_tunnel=${includeTunnel ? '1' : '0'}`),
}
