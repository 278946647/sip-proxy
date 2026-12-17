import { get, getBlob, post, put } from './http'

export const maintenanceApi = {
  services: () => get<Record<string, unknown>>('/services'),
  restartService: (name: string) => post<Record<string, unknown>>(`/services/${name}/restart`),
  logs: (params: {
    service?: string
    level?: string
    q?: string
    lines?: number
    compact?: boolean
    events?: boolean
  } = {}) =>
    get<Record<string, unknown>>('/logs', {
      service: params.service ?? '',
      level: params.level ?? '',
      q: params.q ?? '',
      lines: params.lines ?? 200,
      compact: params.compact ? 1 : 0,
      events: params.events ? 1 : 0,
    }),
  dnsStats: () => get<Record<string, unknown>>('/dns/stats'),
  singboxStats: () => get<Record<string, unknown>>('/singbox/stats'),
  dataplaneReload: () => post<Record<string, unknown>>('/dataplane/reload'),
  dataplaneRollback: () => post<Record<string, unknown>>('/dataplane/rollback'),
  upgradeStatus: () => get<Record<string, unknown>>('/upgrade/status'),
  upgradeCheck: (manifestUrl = '') => post<Record<string, unknown>>('/upgrade/check', { manifest_url: manifestUrl }),
  settings: () => get<Record<string, unknown>>('/settings'),
  updateSettings: (payload: Record<string, unknown>) => put<Record<string, unknown>>('/settings', payload),
  confirmProxyMode: (token?: string) => post<Record<string, unknown>>('/settings/proxy-mode/confirm', { token: token || '' }),
  rollbackProxyMode: () => post<Record<string, unknown>>('/settings/proxy-mode/rollback', {}),
  updateSingboxLogging: (level: string) => put<Record<string, unknown>>('/settings/singbox/logging', { level }),
  diagnostic: (type: 'dns' | 'ping' | 'tun', payload: Record<string, unknown> = {}) => post<Record<string, unknown>>(`/diagnostics/${type}`, payload),
  exportConfig: (includeSecrets: boolean) =>
    getBlob('/maintenance/config/export', { secrets: includeSecrets ? 1 : 0 }),
  importConfig: (file: File) => {
    const form = new FormData()
    form.append('file', file)
    return post<Record<string, unknown>>('/maintenance/config/import', form)
  },
  previewConfig: (file: File) => {
    const form = new FormData()
    form.append('file', file)
    return post<Record<string, unknown>>('/maintenance/config/preview', form)
  },
  systemTime: () => get<Record<string, unknown>>('/system/time'),
  updateSystemTime: (payload: { zonename?: string; epoch?: number }) =>
    put<Record<string, unknown>>('/system/time', payload),
}
