import { get, post, put } from './http'

// Unbound DNS 服务：snippet 规则（阻断/静态/国内转发）、CN 列表、校验、解析测试。
export const dnsApi = {
  status: () => get<Record<string, unknown>>('/dns/unbound/status'),
  check: () => post<Record<string, unknown>>('/dns/unbound/check', {}),
  lookup: (q: string) => get<Record<string, unknown>>(`/dns/unbound/lookup?q=${encodeURIComponent(q)}`),
  getSnippet: (kind: string) => get<Record<string, unknown>>(`/dns/unbound/snippets/${kind}`),
  putSnippet: (kind: string, content: string, force = false) =>
    put<Record<string, unknown>>(`/dns/unbound/snippets/${kind}`, { content, force }),
  auditSnippet: (kind: string, content: string) =>
    post<Record<string, unknown>>(`/dns/unbound/snippets/${kind}/audit`, { content }),
  cnSync: () => post<Record<string, unknown>>('/dns/unbound/cn/sync', {}),
  cnBackup: () => post<Record<string, unknown>>('/dns/unbound/cn/backup', {}),
  cnRestore: (backup: string) => post<Record<string, unknown>>('/dns/unbound/cn/restore', { backup }),
  easyUpdate: () => post<Record<string, unknown>>('/dns/unbound/update', {}),
}
