// 轻量前端校验工具：仅做提交前拦截，最终仍以后端校验为准。

/** 是否为合法 IPv4 点分十进制 */
export function isIPv4(v: string): boolean {
  const s = (v || '').trim()
  if (!s) return false
  const parts = s.split('.')
  if (parts.length !== 4) return false
  return parts.every((p) => {
    if (!/^\d{1,3}$/.test(p)) return false
    const n = Number(p)
    return n >= 0 && n <= 255 && String(n) === p
  })
}

/** IPv4 → uint32，用于范围比较 */
export function ipToInt(v: string): number {
  const [a, b, c, d] = v.trim().split('.').map(Number)
  return ((a << 24) >>> 0) + (b << 16) + (c << 8) + d
}

/** 是否为合法 CIDR（仅 IPv4） */
export function isCIDR(v: string): boolean {
  const s = (v || '').trim()
  const idx = s.indexOf('/')
  if (idx <= 0) return false
  const ip = s.slice(0, idx)
  const len = s.slice(idx + 1)
  if (!/^\d{1,2}$/.test(len)) return false
  const n = Number(len)
  return isIPv4(ip) && n >= 0 && n <= 32
}

/** 是否为合法 FQDN（允许最左一层通配符 *.） */
export function isFQDN(v: string): boolean {
  let s = (v || '').trim().toLowerCase()
  if (!s) return false
  if (s.startsWith('*.')) s = s.slice(2)
  if (s.includes('*')) return false
  if (s.length > 253 || !s.includes('.')) return false
  return s.split('.').every((label) => {
    if (!label || label.length > 63) return false
    if (label.startsWith('-') || label.endsWith('-')) return false
    return /^[a-z0-9-]+$/.test(label)
  })
}

/** 两位国家/地区代码 */
export function isCountryCode(v: string): boolean {
  return /^[A-Za-z]{2}$/.test((v || '').trim())
}

/** 按换行/逗号/空白切分（批量粘贴） */
export function splitTokens(v: string): string[] {
  return (v || '')
    .split(/[\s,;，]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

/** 去重但保持顺序 */
export function dedupe(list: string[]): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const item of list) {
    if (seen.has(item)) continue
    seen.add(item)
    out.push(item)
  }
  return out
}

/** 规则签名，用于 diff 比较 */
export function ruleSignature(rule: {
  Action?: string
  domain_suffix?: string[]
  ip_cidr?: string[]
  geoip?: string[]
}): string {
  const norm = (l?: string[]) => [...(l ?? [])].sort().join(',')
  return [
    (rule.Action || '').toLowerCase(),
    norm(rule.domain_suffix),
    norm(rule.ip_cidr),
    norm(rule.geoip),
  ].join('|')
}
