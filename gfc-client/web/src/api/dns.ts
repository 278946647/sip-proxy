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
  // 仅重新渲染 unbound 配置并 reload，不下载任何数据（ADR-0008 D9 正名）。
  easyUpdate: () => post<Record<string, unknown>>('/dns/unbound/update', {}),
  // ADR-0008: CN 规则数据在线更新（cn_ip → nft TO_CN；cn_domain → unbound）。
  datasets: () => get<Record<string, unknown>>('/rules/datasets'),
  updateDataset: (kind: string, confirm = false) =>
    post<Record<string, unknown>>(`/rules/datasets/${kind}/update`, { confirm }),
  rollbackDataset: (kind: string) => post<Record<string, unknown>>(`/rules/datasets/${kind}/rollback`, {}),
  datasetBackups: (kind: string) => get<Record<string, unknown>>(`/rules/datasets/${kind}/backups`),
}
