import { del, get, post, put } from './http'
import type {
  DefaultAction,
  GeoIPCountry,
  GeoIPSyncResult,
  PRApplyResult,
  PRDataplane,
  PRDomainMap,
  PRApp,
  PRGroup,
  PRObject,
  PRPolicy,
  PRProbeRequest,
  PRPolicyOverview,
  PRProbeResult,
  PRSettings,
  PRSystemRules,
  PRTunnel,
  PRTunnelKeypair,
} from './types/policy-routing'

export const policyRoutingApi = {
  // 统一对象库
  objects: () => get<{ objects: PRObject[] }>('/policy-routing/objects'),
  createObject: (payload: Partial<PRObject>) =>
    post<{ object: PRObject }>('/policy-routing/objects', payload),
  updateObject: (id: string, payload: Partial<PRObject>) =>
    put<{ object: PRObject }>(`/policy-routing/objects/${id}`, payload),
  deleteObject: (id: string) => del<{ ok: boolean }>(`/policy-routing/objects/${id}`),

  // 本地应用库
  apps: () => get<{ apps: PRApp[] }>('/policy-routing/apps'),
  createApp: (payload: Partial<PRApp>) =>
    post<{ app: PRApp }>('/policy-routing/apps', payload),
  updateApp: (id: string, payload: Partial<PRApp>) =>
    put<{ app: PRApp }>(`/policy-routing/apps/${id}`, payload),
  deleteApp: (id: string) => del<{ ok: boolean }>(`/policy-routing/apps/${id}`),

  // 组（src_cidr / dst_cidr / domain）
  groups: () => get<{ groups: PRGroup[] }>('/policy-routing/groups'),
  saveGroups: (groups: PRGroup[]) =>
    put<{ groups: PRGroup[] }>('/policy-routing/groups', { groups }),

  // 策略（按列表顺序即 rank，全量覆盖）
  policies: () => get<{ policies: PRPolicy[] }>('/policy-routing/policies'),
  savePolicies: (policies: PRPolicy[]) =>
    put<{ policies: PRPolicy[] }>('/policy-routing/policies', { policies }),

  // 应用到数据面（nft overlay 链）
  apply: () => post<PRApplyResult>('/policy-routing/apply', {}),

  // 试算
  probe: (body: PRProbeRequest) =>
    post<PRProbeResult>('/policy-routing/probe', body),

  // 系统规则只读视图（集合计数 / 默认规则 / ip rule / table 2022 / overlay 状态）
  systemRules: () => get<PRSystemRules>('/policy-routing/system-rules'),

  // 实时数据面快照（nft 表/链/规则/集合、ip rule、路由表），只读
  dataplane: () => get<PRDataplane>('/policy-routing/dataplane'),

  // 统一策略总览（安全轨 / 用户策略 / 防火墙 / 系统默认 / DNS），只读
  overview: () => get<PRPolicyOverview>('/policy/overview'),

  // 自定义隧道（线路 / 出站）
  tunnels: () => get<{ tunnels: PRTunnel[] }>('/policy-routing/tunnels'),
  createTunnel: (payload: Partial<PRTunnel>) =>
    post<{ tunnel: PRTunnel }>('/policy-routing/tunnels', payload),
  updateTunnel: (id: string, payload: Partial<PRTunnel>) =>
    put<{ tunnel: PRTunnel }>(`/policy-routing/tunnels/${id}`, payload),
  deleteTunnel: (id: string) => del<{ ok: boolean }>(`/policy-routing/tunnels/${id}`),
  applyTunnel: (id: string) => post<{ ok: boolean }>(`/policy-routing/tunnels/${id}/apply`, {}),
  generateTunnelKeypair: () => post<PRTunnelKeypair>('/policy-routing/tunnel-keypair', {}),

  // 默认方向（system / direct / proxy），保存后需调用 apply 生效
  settings: () => get<PRSettings>('/policy-routing/settings'),
  saveSettings: (defaultAction: DefaultAction) =>
    put<PRSettings>('/policy-routing/settings', { default_action: defaultAction }),

  // 域名解析映射
  domainMap: () => get<PRDomainMap>('/policy-routing/domain-map'),

  // GeoIP 国家 CIDR 文本缓存
  geoipList: () => get<{ countries: GeoIPCountry[]; dir: string }>('/policy-routing/geoip'),
  geoipSync: (countries: string[]) =>
    post<GeoIPSyncResult>('/policy-routing/geoip/sync', { countries }),
}
