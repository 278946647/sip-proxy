import { get, post, put } from './http'
import type {
  DefaultAction,
  GeoIPCountry,
  GeoIPSyncResult,
  PRApplyResult,
  PRDomainMap,
  PRGroup,
  PRPolicy,
  PRProbeRequest,
  PRProbeResult,
  PRSettings,
  PRSystemRules,
} from './types/policy-routing'

export const policyRoutingApi = {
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
