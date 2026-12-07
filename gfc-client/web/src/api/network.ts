import { get, post, put } from './http'

export const networkApi = {
  summary: () => get<Record<string, unknown>>('/network'),
  interfaces: () => get<Record<string, unknown>>('/network/interfaces'),
  routingTable: () => get<Record<string, unknown>>('/network/routing-table'),
  uci: () => get<Record<string, unknown>>('/network/uci'),
  updateIface: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/interface', payload),
  updateDevice: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/device', payload),
  deleteIface: (name: string) => post<Record<string, unknown>>('/network/interface/delete', { name, confirm_timeout_sec: 90 }),
  applyGateway: (payload: Record<string, unknown>) => post<Record<string, unknown>>('/network/gateway/apply', payload),
  confirmIface: (token: string) => post<Record<string, unknown>>('/network/interface/confirm', { token }),
  rollbackIface: () => post<Record<string, unknown>>('/network/interface/rollback', {}),
  bridge: () => get<Record<string, unknown>>('/network/bridge'),
  updateBridge: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/bridge', payload),
  wan: () => get<Record<string, unknown>>('/network/wan'),
  updateWan: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/wan', payload),
  dhcp: () => get<Record<string, unknown>>('/network/dhcp'),
  updateDhcp: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/dhcp', payload),
  ifaceDhcp: (name: string) => get<Record<string, unknown>>(`/network/dhcp/iface?name=${encodeURIComponent(name)}`),
  updateIfaceDhcp: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/dhcp/iface', payload),
  routes: () => get<Record<string, unknown>>('/network/routes'),
  updateRoutes: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/routes', payload),
  routeDevices: () => get<Record<string, unknown>>('/network/route-devices'),
  vlan: () => get<Record<string, unknown>>('/network/vlan'),
  updateVlan: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/network/vlan', payload),
  trafficHistory: (hours = 24, iface = 'gfctun') =>
    get<Record<string, unknown>>(`/network/traffic/history?hours=${hours}&iface=${encodeURIComponent(iface)}`),
  trafficInterfaces: (includeTunnel = true) =>
    get<Record<string, unknown>>(`/network/traffic/interfaces?include_tunnel=${includeTunnel ? '1' : '0'}`),
}
