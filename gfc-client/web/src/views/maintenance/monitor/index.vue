<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import LineChart from '@/components/common/LineChart.vue'
import DataTable from '@/components/common/DataTable.vue'
import { overviewApi } from '@/api/overview'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

type TabKey = 'resources' | 'traffic' | 'health'
type Point = { t: number; v: number }
type TrafficSample = {
  ts: string
  bytes_in: number
  bytes_out: number
  rate_in_bps: number
  rate_out_bps: number
}

const tab = ref<TabKey>('resources')
const error = ref('')

// ---- 资源趋势 ----
const rangeOptions = [
  { key: '1m', label: '1 分钟', seconds: 60 },
  { key: '10m', label: '10 分钟', seconds: 600 },
  { key: '30m', label: '30 分钟', seconds: 1800 },
  { key: '1h', label: '1 小时', seconds: 3600 },
  { key: '24h', label: '24 小时', seconds: 86400 },
] as const
type RangeKey = typeof rangeOptions[number]['key']
const range = ref<RangeKey>('1m')
const rangeSec = computed(() => rangeOptions.find((r) => r.key === range.value)!.seconds)

const status = ref<Record<string, unknown>>({})
const health = ref<Record<string, unknown>>({})
const alerts = ref<Record<string, unknown>>({})
const cpu = ref<Point[]>([])
const mem = ref<Point[]>([])
const disk = ref<Point[]>([])
const loadingHistory = ref(false)

const system = computed(() => asRecord(status.value.system))
const cpuPct = computed(() => Number(system.value.cpu_percent ?? 0))
const memPct = computed(() => Number(asRecord(system.value.memory).used_percent ?? 0))
const diskPct = computed(() => Number(asRecord(system.value.disk).used_percent ?? 0))
const uptime = computed(() => formatUptime(Number(system.value.uptime_sec ?? 0)))

function formatUptime(sec: number): string {
  if (!sec) return '-'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  return [d ? `${d} 天` : '', h ? `${h} 小时` : '', m ? `${m} 分钟` : ''].filter(Boolean).join(' ') || '< 1 分钟'
}

// 首尾补点：让窗口一打开就画满，而不是等采样攒够一分钟。
function padSeries(data: Point[], windowSec: number): Point[] {
  if (!data.length) return []
  const now = Math.floor(Date.now() / 1000)
  const start = now - windowSec
  const out = data.filter((p) => p.t >= start).slice()
  if (!out.length) {
    const last = data[data.length - 1]
    return [{ t: start, v: last.v }, { t: now, v: last.v }]
  }
  if (out[0].t > start) out.unshift({ t: start, v: out[0].v })
  const last = out[out.length - 1]
  if (last.t < now) out.push({ t: now, v: last.v })
  return out
}

const cpuData = computed(() => padSeries(cpu.value, rangeSec.value))
const memData = computed(() => padSeries(mem.value, rangeSec.value))
const diskData = computed(() => padSeries(disk.value, rangeSec.value))

async function loadHistory() {
  loadingHistory.value = true
  try {
    const hours = rangeSec.value <= 3600 ? 1 : 24
    const res = await overviewApi.systemMetricsHistory(hours)
    if (!res.ok) throw new Error(res.error?.message ?? '加载历史失败')
    const samples = asArray((res.data as Record<string, unknown>)?.samples)
    const c: Point[] = []
    const m: Point[] = []
    const d: Point[] = []
    for (const s of samples) {
      const rec = asRecord(s)
      const t = Math.floor(new Date(textValue(rec.ts)).getTime() / 1000)
      if (!Number.isFinite(t)) continue
      c.push({ t, v: Number(rec.cpu_percent ?? 0) })
      m.push({ t, v: Number(rec.mem_percent ?? 0) })
      d.push({ t, v: Number(rec.disk_percent ?? 0) })
    }
    cpu.value = c
    mem.value = m
    disk.value = d
    error.value = ''
  } catch (err) {
    error.value = String(err)
  } finally {
    loadingHistory.value = false
  }
}

// ---- 接口流量 ----
const iface = ref('')
const ifaces = ref<string[]>([])
const trafficHours = ref(1)
const trafficSamples = ref<TrafficSample[]>([])
const trafficLoading = ref(false)
const trafficRangeOptions = [1, 6, 12, 24, 48]

function toPoint(rows: TrafficSample[], pick: (s: TrafficSample) => number): Point[] {
  return rows
    .map((s) => ({ t: Math.floor(new Date(s.ts).getTime() / 1000), v: pick(s) / 1e6 }))
    .filter((p) => Number.isFinite(p.t))
}

const rxData = computed(() => padSeries(toPoint(trafficSamples.value, (s) => s.rate_in_bps), trafficHours.value * 3600))
const txData = computed(() => padSeries(toPoint(trafficSamples.value, (s) => s.rate_out_bps), trafficHours.value * 3600))
const nowRate = computed(() => {
  const last = trafficSamples.value[trafficSamples.value.length - 1]
  return {
    rx: last?.rate_in_bps ?? 0,
    tx: last?.rate_out_bps ?? 0,
  }
})

async function loadInterfaces() {
  const res = await networkApi.trafficInterfaces()
  if (!res.ok) return
  const data = res.data as Record<string, unknown>
  const list = asArray(data.interfaces).map((v) => textValue(v)).filter(Boolean)
  if (list.length) {
    ifaces.value = list
    if (!iface.value || !list.includes(iface.value)) {
      iface.value = textValue(data.default, list[0])
    }
  }
}

async function loadTraffic() {
  if (!iface.value) return
  trafficLoading.value = true
  try {
    const res = await networkApi.trafficHistory(trafficHours.value, iface.value)
    if (!res.ok) throw new Error(res.error?.message ?? '加载流量失败')
    const data = res.data as Record<string, unknown>
    trafficSamples.value = (data.samples as TrafficSample[]) || []
    error.value = ''
  } catch (err) {
    error.value = String(err)
  } finally {
    trafficLoading.value = false
  }
}

// ---- 服务与告警 ----
const serviceRows = computed(() =>
  Object.entries(health.value).map(([name, value]) => ({ name, ...asRecord(value) })),
)
const alertRows = computed(() => asArray(alerts.value.alerts).map(asRecord))

async function loadStatus() {
  try {
    const [statusRes, healthRes, alertsRes] = await Promise.all([
      overviewApi.status(),
      overviewApi.health(),
      overviewApi.alerts(),
    ])
    if (statusRes.ok) status.value = statusRes.data
    if (healthRes.ok) health.value = healthRes.data
    if (alertsRes.ok) alerts.value = alertsRes.data
  } catch (err) {
    error.value = String(err)
  }
}

function formatBps(v: number) {
  if (v < 1000) return `${Math.round(v)} bit/s`
  if (v < 1e6) return `${(v / 1000).toFixed(2)} Kibit/s`
  return `${(v / 1e6).toFixed(2)} Mbit/s`
}

let statusTimer: ReturnType<typeof setInterval> | null = null
let histTimer: ReturnType<typeof setInterval> | null = null
let trafficTimer: ReturnType<typeof setInterval> | null = null

onMounted(async () => {
  void loadStatus()
  void loadHistory()
  await loadInterfaces()
  void loadTraffic()
  statusTimer = setInterval(() => void loadStatus(), 5000)
  histTimer = setInterval(() => void loadHistory(), 15000)
  trafficTimer = setInterval(() => void loadTraffic(), 60000)
})

onBeforeUnmount(() => {
  if (statusTimer) clearInterval(statusTimer)
  if (histTimer) clearInterval(histTimer)
  if (trafficTimer) clearInterval(trafficTimer)
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>系统监控</h2>
        <p>资源趋势 · 接口流量 · 服务与告警（每 5 秒刷新状态）</p>
      </div>
      <span v-if="error" class="error">{{ error }}</span>
    </header>

    <nav class="tabs">
      <button :class="{ active: tab === 'resources' }" @click="tab = 'resources'">资源趋势</button>
      <button :class="{ active: tab === 'traffic' }" @click="tab = 'traffic'">接口流量</button>
      <button :class="{ active: tab === 'health' }" @click="tab = 'health'">服务与告警</button>
    </nav>

    <template v-if="tab === 'resources'">
      <div class="toolbar">
        <div class="range-switch">
          <button
            v-for="opt in rangeOptions"
            :key="opt.key"
            class="range-btn"
            :class="{ active: range === opt.key }"
            @click="range = opt.key; loadHistory()"
          >{{ opt.label }}</button>
        </div>
        <span class="muted small">运行 {{ uptime }}</span>
      </div>
      <div class="chart-grid">
        <section class="panel">
          <div class="chart-title"><h3>CPU 使用率</h3><strong>{{ cpuPct.toFixed(1) }}%</strong></div>
          <LineChart :data="cpuData" :height="150" color="#2563eb" unit="%" :range-sec="rangeSec" />
        </section>
        <section class="panel">
          <div class="chart-title"><h3>内存使用率</h3><strong>{{ memPct.toFixed(1) }}%</strong></div>
          <LineChart :data="memData" :height="150" color="#d97706" unit="%" :range-sec="rangeSec" />
        </section>
        <section class="panel">
          <div class="chart-title"><h3>磁盘使用率</h3><strong>{{ diskPct.toFixed(1) }}%</strong></div>
          <LineChart :data="diskData" :height="150" color="#059669" unit="%" :range-sec="rangeSec" />
        </section>
      </div>
      <p v-if="loadingHistory" class="muted small">加载中...</p>
    </template>

    <template v-else-if="tab === 'traffic'">
      <div class="toolbar">
        <select v-model="iface" @change="loadTraffic">
          <option v-for="name in ifaces" :key="name" :value="name">{{ name }}</option>
        </select>
        <div class="range-switch">
          <button
            v-for="h in trafficRangeOptions"
            :key="h"
            class="range-btn"
            :class="{ active: trafficHours === h }"
            @click="trafficHours = h; loadTraffic()"
          >{{ h }} 小时</button>
        </div>
        <span class="muted small">
          当前 ↓ {{ formatBps(nowRate.rx) }} · ↑ {{ formatBps(nowRate.tx) }}
        </span>
      </div>
      <div class="chart-grid">
        <section class="panel">
          <div class="chart-title"><h3>下行速率</h3><strong>{{ formatBps(nowRate.rx) }}</strong></div>
          <LineChart :data="rxData" :height="150" color="#2563eb" unit="Mbit/s" :range-sec="trafficHours * 3600" interactive />
        </section>
        <section class="panel">
          <div class="chart-title"><h3>上行速率</h3><strong>{{ formatBps(nowRate.tx) }}</strong></div>
          <LineChart :data="txData" :height="150" color="#7c3aed" unit="Mbit/s" :range-sec="trafficHours * 3600" interactive />
        </section>
      </div>
      <p v-if="trafficLoading" class="muted small">加载中...</p>
    </template>

    <template v-else>
      <div class="health-grid">
        <section class="panel">
          <h3>服务健康</h3>
          <DataTable :columns="[
            { key: 'name', title: '服务' },
            { key: 'unit', title: 'Unit' },
            { key: 'active', title: 'Active' },
            { key: 'sub', title: 'SubState' },
          ]" :rows="serviceRows" />
        </section>
        <section class="panel">
          <h3>告警</h3>
          <DataTable :columns="[
            { key: 'severity', title: '级别' },
            { key: 'source', title: '来源' },
            { key: 'title', title: '标题' },
            { key: 'message', title: '说明' },
          ]" :rows="alertRows" empty-text="当前没有告警" />
        </section>
      </div>
    </template>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; font-size: 12px; color: var(--muted); }
.tabs { display: flex; gap: 4px; border-bottom: 1px solid var(--border); }
.tabs button { background: none; border: 0; border-radius: 6px 6px 0 0; padding: 8px 14px; color: #475569; cursor: pointer; font-size: 13px; }
.tabs button.active { background: var(--panel); color: #1d4ed8; font-weight: 600; }
.toolbar { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.range-switch { display: inline-flex; border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.range-btn { border: 0; background: var(--panel); padding: 6px 10px; font-size: 12px; color: #475569; cursor: pointer; }
.range-btn + .range-btn { border-left: 1px solid var(--border); }
.range-btn.active { background: #2563eb; color: #fff; }
.chart-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(280px, 1fr)); gap: 12px; }
.health-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(320px, 1fr)); gap: 12px; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 10px; padding: 14px 16px; }
.panel h3 { font-size: 14px; font-weight: 600; margin: 0 0 10px; color: #374151; }
.chart-title { display: flex; justify-content: space-between; align-items: baseline; margin-bottom: 6px; }
.chart-title h3 { margin: 0; }
.chart-title strong { font-size: 13px; color: #1d4ed8; }
.muted { color: var(--muted); }
.small { font-size: 12px; }
.error { color: var(--danger); font-size: 12px; }
select { border: 1px solid var(--border); border-radius: 8px; padding: 6px 10px; background: var(--panel); font-size: 13px; }
</style>
