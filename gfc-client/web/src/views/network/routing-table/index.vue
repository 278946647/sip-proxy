<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

interface RouteRow {
  family: string
  group: string
  dst: string
  gateway: string
  dev: string
  protocol: string
  src: string
  metric: number
}

const GROUPS: Array<{ key: string; label: string }> = [
  { key: 'default', label: '默认路由' },
  { key: 'static', label: '静态' },
  { key: 'connected', label: '直连' },
  { key: 'dhcp', label: 'DHCP' },
  { key: 'vpn', label: 'VPN/隧道' },
  { key: 'other', label: '其他' },
]

const loading = ref(false)
const error = ref('')
const raw = ref<RouteRow[]>([])
const keyword = ref('')
const family = ref<'all' | 'ipv4' | 'ipv6'>('all')
const enabled = ref<Record<string, boolean>>({
  default: true, static: true, connected: true, dhcp: true, vpn: true, other: true,
})
const lookupIp = ref('')
const lookupResult = ref<RouteRow[]>([])

const rows = computed(() => raw.value.filter((r) => {
  if (!enabled.value[r.group]) return false
  if (family.value !== 'all' && r.family !== family.value) return false
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return true
  return [r.dst, r.gateway, r.dev, r.src, r.protocol, r.group].some((v) => String(v).toLowerCase().includes(kw))
}))

const counts = computed(() => {
  const c: Record<string, number> = {}
  for (const r of raw.value) c[r.group] = (c[r.group] || 0) + 1
  return c
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await networkApi.routingTable()
    if (!res.ok) throw new Error(res.error?.message ?? '加载失败')
    raw.value = asArray(res.data.routes).map((it) => {
      const r = asRecord(it)
      return {
        family: textValue(r.family),
        group: textValue(r.group, 'other'),
        dst: textValue(r.dst),
        gateway: textValue(r.gateway),
        dev: textValue(r.dev),
        protocol: textValue(r.protocol),
        src: textValue(r.src),
        metric: Number(r.metric) || 0,
      }
    })
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

function ipv4ToInt(ip: string): number | null {
  const parts = ip.trim().split('.')
  if (parts.length !== 4) return null
  let v = 0
  for (const p of parts) {
    if (!/^\d{1,3}$/.test(p)) return null
    const n = Number(p)
    if (n > 255) return null
    v = (v * 256) + n
  }
  return v >>> 0
}

// 最长前缀匹配（IPv4），同前缀时 metric 小者优先
function doLookup() {
  lookupResult.value = []
  const ip = lookupIp.value.trim()
  if (!ip) return
  const target = ipv4ToInt(ip)
  if (target === null) {
    error.value = '路由查找目前仅支持 IPv4 地址'
    return
  }
  error.value = ''
  let best: { prefix: number; row: RouteRow } | null = null
  for (const r of raw.value) {
    if (r.family !== 'ipv4') continue
    if (['unreachable', 'blackhole', 'prohibit'].includes(r.dst)) continue
    const [net, prefixRaw] = r.dst === 'default' ? ['0.0.0.0', '0'] : r.dst.split('/')
    const prefix = Number(prefixRaw ?? '32')
    const base = ipv4ToInt(net)
    if (base === null || isNaN(prefix) || prefix < 0 || prefix > 32) continue
    const mask = prefix === 0 ? 0 : (0xffffffff << (32 - prefix)) >>> 0
    if (((target & mask) >>> 0) !== ((base & mask) >>> 0)) continue
    if (!best || prefix > best.prefix || (prefix === best.prefix && r.metric < best.row.metric)) {
      best = { prefix, row: r }
    }
  }
  lookupResult.value = best ? [best.row] : []
}

let poll: number | undefined
onMounted(() => {
  void load()
  poll = window.setInterval(() => { void load() }, 15000)
})
onUnmounted(() => { if (poll) window.clearInterval(poll) })
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>路由表预览</h2>
        <p>内核实时路由表（IPv4 / IPv6），含默认路由、静态、直连、DHCP 与隧道来源。每 15 秒自动刷新。</p>
      </div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>

    <div v-if="error" class="notice err">{{ error }}</div>

    <section class="card lookup">
      <h3>路由查找</h3>
      <div class="lookup-bar">
        <input v-model="lookupIp" placeholder="输入目的 IPv4 地址，如 8.8.8.8" @keyup.enter="doLookup" />
        <button class="primary" @click="doLookup">查找</button>
      </div>
      <div v-if="lookupIp && !lookupResult.length" class="muted">未匹配到路由</div>
      <table v-if="lookupResult.length">
        <thead><tr><th>类型</th><th>网络</th><th>网关 IP</th><th>接口</th><th>管理距离</th></tr></thead>
        <tbody>
          <tr v-for="(r, i) in lookupResult" :key="i" class="hit">
            <td><span class="badge" :class="r.group">{{ GROUPS.find(g => g.key === r.group)?.label || r.group }}</span></td>
            <td class="mono">{{ r.dst }}</td>
            <td class="mono">{{ r.gateway || '-' }}</td>
            <td class="mono">{{ r.dev || '-' }}</td>
            <td>{{ r.metric }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <section class="card">
      <div class="filters">
        <label v-for="g in GROUPS" :key="g.key" class="chk">
          <input type="checkbox" v-model="enabled[g.key]" />
          <span class="badge" :class="g.key">{{ g.label }}</span>
          <span class="muted">{{ counts[g.key] || 0 }}</span>
        </label>
        <select v-model="family">
          <option value="all">全部协议族</option>
          <option value="ipv4">仅 IPv4</option>
          <option value="ipv6">仅 IPv6</option>
        </select>
        <input v-model="keyword" class="search" placeholder="搜索网络 / 网关 / 接口" />
      </div>

      <table>
        <thead>
          <tr><th>类型</th><th>协议族</th><th>网络</th><th>网关 IP</th><th>接口</th><th>协议</th><th>源地址</th><th>管理距离</th></tr>
        </thead>
        <tbody>
          <tr v-for="(r, i) in rows" :key="`${r.family}-${r.dst}-${r.dev}-${i}`">
            <td><span class="badge" :class="r.group">{{ GROUPS.find(g => g.key === r.group)?.label || r.group }}</span></td>
            <td>{{ r.family === 'ipv6' ? 'IPv6' : 'IPv4' }}</td>
            <td class="mono">{{ r.dst }}</td>
            <td class="mono">{{ r.gateway || '-' }}</td>
            <td class="mono">{{ r.dev || '-' }}</td>
            <td>{{ r.protocol || '-' }}</td>
            <td class="mono small">{{ r.src || '-' }}</td>
            <td>{{ r.metric }}</td>
          </tr>
          <tr v-if="!rows.length"><td colspan="8" class="muted">无匹配路由</td></tr>
        </tbody>
      </table>
      <div class="foot muted">共 {{ rows.length }} / {{ raw.length }} 条</div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; grid-template-columns: minmax(0, 1fr); }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: #64748b; font-size: 13px; }
.page-head button { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 6px 12px; cursor: pointer; }
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 8px; padding: 14px; min-width: 0; }
.card h3 { margin: 0 0 10px; font-size: 15px; }
table { width: 100%; border-collapse: collapse; font-size: 13px; }
th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #f1f5f9; }
th { color: #475569; font-weight: 600; background: #f8fafc; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.muted { color: #94a3b8; }
.badge { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 12px; background: #e2e8f0; color: #334155; }
.badge.default { background: #fef3c7; color: #92400e; }
.badge.static { background: #dcfce7; color: #166534; }
.badge.connected { background: #dbeafe; color: #1e40af; }
.badge.dhcp { background: #e0e7ff; color: #3730a3; }
.badge.vpn { background: #fae8ff; color: #86198f; }
.filters { display: flex; flex-wrap: wrap; gap: 12px; align-items: center; margin-bottom: 12px; }
.chk { display: flex; align-items: center; gap: 6px; font-size: 13px; cursor: pointer; }
.filters select, .filters input.search, .lookup-bar input {
  border: 1px solid #cbd5e1; border-radius: 6px; padding: 6px 10px; font-size: 13px;
}
.filters input.search { margin-left: auto; min-width: 200px; }
.lookup-bar { display: flex; gap: 8px; margin-bottom: 10px; }
.lookup-bar input { flex: 1; max-width: 320px; }
.primary { background: #0069d6; color: #fff; border: none; border-radius: 6px; padding: 6px 14px; cursor: pointer; }
tr.hit td { background: #f0f9ff; }
.foot { margin-top: 8px; font-size: 12px; }
.notice.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; border-radius: 8px; padding: 10px 12px; font-size: 13px; }
</style>
