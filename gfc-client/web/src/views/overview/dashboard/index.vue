<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import LineChart from '@/components/common/LineChart.vue'
import DataTable from '@/components/common/DataTable.vue'
import { overviewApi } from '@/api/overview'
import { connectivityApi } from '@/api/connectivity'
import { asArray, asRecord, textValue } from '@/utils/data'

const loading = ref(false)
const error = ref('')
const status = ref<Record<string, unknown>>({})
const health = ref<Record<string, unknown>>({})
const alerts = ref<Record<string, unknown>>({})

// 时间范围
type RangeKey = '1m' | '10m' | '30m' | '1h' | '24h'
const rangeOptions: Array<{ key: RangeKey; label: string; seconds: number }> = [
  { key: '1m', label: '1 分钟', seconds: 60 },
  { key: '10m', label: '10 分钟', seconds: 600 },
  { key: '30m', label: '30 分钟', seconds: 1800 },
  { key: '1h', label: '1 小时', seconds: 3600 },
  { key: '24h', label: '24 小时', seconds: 86400 },
]
const cpuRange = ref<RangeKey>('1m')
const memRange = ref<RangeKey>('1m')

// 采样缓存：后端 SQLite 提供分钟级历史（最长 7 天），页面内每 5 秒补一个实时点
const SAMPLE_INTERVAL = 5
const MAX_SAMPLES = (7 * 86400) / SAMPLE_INTERVAL // 7d / 5s（上限，防止内存膨胀）
const cpuHistory = ref<Array<{ t: number; v: number }>>([])
const memHistory = ref<Array<{ t: number; v: number }>>([])

let pollTimer: ReturnType<typeof setInterval> | null = null
let histTimer: ReturnType<typeof setInterval> | null = null

// ---- 数据解析 ----
const device = computed(() => asRecord(status.value.device))
const system = computed(() => asRecord(status.value.system))
const network = computed(() => asRecord(status.value.network))
const agent = computed(() => asRecord(status.value.agent))
const memObj = computed(() => asRecord(system.value.memory))
const memPct = computed(() => Number(memObj.value.used_percent ?? 0))
const cpuPct = computed(() => Number(system.value.cpu_percent ?? 0))

// ---- 系统信息 ----
const sysInfo = computed(() => {
  // 尝试多个字段名获取 WAN IP
  const wanConfig = asRecord(network.value.wanConfig)
  const wanInterfaces = asArray(network.value.interfaces)
  let wanIp = '-'
  // 从 wanConfig 里找 ipaddr / ip / address
  if (wanConfig.ipaddr) wanIp = textValue(wanConfig.ipaddr)
  else if (wanConfig.ip) wanIp = textValue(wanConfig.ip)
  else if (wanConfig.address) wanIp = textValue(wanConfig.address)
  // 从 interfaces 里找 WAN 接口的 inet 地址
  if (wanIp === '-' && wanInterfaces.length) {
    const wanName = textValue(network.value.wan)
    for (const iface of wanInterfaces) {
      const rec = asRecord(iface)
      if (rec.name === wanName || rec.interface === wanName) {
        const inet = asArray(rec.addresses).find(a => {
          const s = textValue(a)
          return s.includes('.') && !s.includes(':')
        })
        if (inet) wanIp = textValue(inet).split('/')[0]
        break
      }
    }
  }
  // WAN 拿到私网地址时展示国内公网出口（后端后台探测缓存，绑定 WAN 出接口）
  const publicIp = textValue(asRecord(network.value.wanPublicIp).ip)
  if (publicIp && isPrivateIPv4(wanIp)) wanIp = publicIp

  return {
    hostname: textValue(device.value.name || device.value.device_name || device.value.hostname, '-'),
    firmware: textValue(agent.value.version || device.value.firmware || device.value.version, '-'),
    mode: textValue(agent.value.proxy_mode || network.value.mode || 'standard', '-'),
    sysDate: new Date().toLocaleString('zh-CN'),
    uptime: formatUptime(Number(system.value.uptime_sec ?? 0)),
    wanIp,
  }
})

// isPrivateIPv4 判断 RFC1918 / CGNAT / 链路本地 等不可公网路由的 IPv4。
function isPrivateIPv4(ip: string): boolean {
  const m = ip.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/)
  if (!m) return false
  const a = Number(m[1])
  const b = Number(m[2])
  if (a === 10 || a === 127 || a === 0) return true
  if (a === 172 && b >= 16 && b <= 31) return true
  if (a === 192 && b === 168) return true
  if (a === 169 && b === 254) return true
  if (a === 100 && b >= 64 && b <= 127) return true
  return false
}

function formatUptime(sec: number): string {
  if (!sec) return '-'
  const days = Math.floor(sec / 86400)
  const hours = Math.floor((sec % 86400) / 3600)
  const minutes = Math.floor((sec % 3600) / 60)
  const parts: string[] = []
  if (days) parts.push(`${days} 天`)
  if (hours) parts.push(`${hours} 小时`)
  if (minutes) parts.push(`${minutes} 分钟`)
  return parts.join(' ') || '< 1 分钟'
}

// ---- 图表数据裁剪 ----
function cropHistory(history: Array<{ t: number; v: number }>, rangeSec: number) {
  if (!history.length) return []
  const now = history[history.length - 1].t
  const cutoff = now - rangeSec
  return history.filter(p => p.t >= cutoff)
}

const cpuChartData = computed(() => cropHistory(cpuHistory.value, rangeOptions.find(r => r.key === cpuRange.value)!.seconds))
const memChartData = computed(() => cropHistory(memHistory.value, rangeOptions.find(r => r.key === memRange.value)!.seconds))

// ---- 历史数据（后端 SQLite，分钟级，最长 7 天）----
function neededHours(): number {
  const a = cpuRange.value === '24h' ? 24 : 1
  const b = memRange.value === '24h' ? 24 : 1
  return Math.max(a, b)
}

// 后端分钟点 + 页面实时 5s 点合并；同秒时实时点优先
function mergeHistory(target: Ref<Array<{ t: number; v: number }>>, incoming: Array<{ t: number; v: number }>) {
  const map = new Map<number, number>()
  for (const p of incoming) map.set(p.t, p.v)
  for (const p of target.value) map.set(p.t, p.v)
  const cutoff = Math.floor(Date.now() / 1000) - 7 * 86400
  target.value = [...map.entries()]
    .map(([t, v]) => ({ t, v }))
    .filter(p => p.t >= cutoff)
    .sort((a, b) => a.t - b.t)
}

async function loadHistory() {
  try {
    const res = await overviewApi.systemMetricsHistory(neededHours())
    if (!res.ok) return
    const samples = asArray((res.data as Record<string, unknown>)?.samples)
    const cpu: Array<{ t: number; v: number }> = []
    const mem: Array<{ t: number; v: number }> = []
    for (const s of samples) {
      const rec = asRecord(s)
      const t = Math.floor(new Date(textValue(rec.ts)).getTime() / 1000)
      if (!isFinite(t)) continue
      cpu.push({ t, v: Number(rec.cpu_percent ?? 0) })
      mem.push({ t, v: Number(rec.mem_percent ?? 0) })
    }
    mergeHistory(cpuHistory, cpu)
    mergeHistory(memHistory, mem)
  } catch {
    // 历史加载失败不影响实时展示
  }
}

// ---- 服务 & 告警 ----
const serviceRows = computed(() => Object.entries(health.value).map(([name, value]) => ({ name, ...asRecord(value) })))
const alertRows = computed(() => asArray(alerts.value.alerts).map(asRecord))

// ---- 加载 ----
async function load() {
  loading.value = true
  error.value = ''
  try {
    const [statusRes, healthRes, alertsRes] = await Promise.all([
      overviewApi.status(),
      overviewApi.health(),
      overviewApi.alerts(),
    ])
    if (statusRes.ok) status.value = statusRes.data
    if (healthRes.ok) health.value = healthRes.data
    if (alertsRes.ok) alerts.value = alertsRes.data

    // 采集 CPU / 内存历史点
    const now = Math.floor(Date.now() / 1000)
    cpuHistory.value.push({ t: now, v: cpuPct.value })
    memHistory.value.push({ t: now, v: memPct.value })
    // 裁剪
    if (cpuHistory.value.length > MAX_SAMPLES) cpuHistory.value = cpuHistory.value.slice(-MAX_SAMPLES)
    if (memHistory.value.length > MAX_SAMPLES) memHistory.value = memHistory.value.slice(-MAX_SAMPLES)
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  load()
  loadHistory()
  pollTimer = setInterval(load, 5000)
  histTimer = setInterval(loadHistory, 60000)
})

onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
  if (histTimer) clearInterval(histTimer)
})

// 时间范围变化时拉取对应窗口的历史数据
watch([cpuRange, memRange], () => {
  loadHistory()
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>Dashboard</h2>
        <p>系统概览 · 每 5 秒自动刷新</p>
      </div>
      <span v-if="loading" class="loading-dot">刷新中...</span>
    </header>

    <div v-if="error" class="error">{{ error }}</div>

    <!-- 系统信息标签卡片 -->
    <section class="panel sysinfo">
      <h3>系统信息</h3>
      <div class="sysinfo-grid">
        <div class="si-row">
          <span class="si-label">主机名</span>
          <span class="si-value">{{ sysInfo.hostname }}</span>
        </div>
        <div class="si-row">
          <span class="si-label">固件版本</span>
          <span class="si-value">{{ sysInfo.firmware }}</span>
        </div>
        <div class="si-row">
          <span class="si-label">模式</span>
          <span class="si-value">{{ sysInfo.mode }}</span>
        </div>
        <div class="si-row">
          <span class="si-label">系统日期</span>
          <span class="si-value">{{ sysInfo.sysDate }}</span>
        </div>
        <div class="si-row">
          <span class="si-label">持续运行</span>
          <span class="si-value">{{ sysInfo.uptime }}</span>
        </div>
        <div class="si-row">
          <span class="si-label">WAN IP</span>
          <span class="si-value si-wan">{{ sysInfo.wanIp }}</span>
        </div>
      </div>
    </section>

    <!-- CPU & 内存图表 -->
    <div class="chart-grid">
      <section class="panel chart-panel">
        <div class="chart-head">
          <h3>CPU 使用率</h3>
          <div class="range-switch">
            <button
              v-for="opt in rangeOptions"
              :key="opt.key"
              class="range-btn"
              :class="{ active: cpuRange === opt.key }"
              @click="cpuRange = opt.key"
            >{{ opt.label }}</button>
          </div>
        </div>
        <div class="chart-body">
          <LineChart
            :data="cpuChartData"
            :height="140"
            color="#2563eb"
            :range-sec="rangeOptions.find(r => r.key === cpuRange)!.seconds"
          />
          <div class="chart-current">当前 <strong>{{ cpuPct.toFixed(1) }}%</strong></div>
        </div>
      </section>

      <section class="panel chart-panel">
        <div class="chart-head">
          <h3>内存使用率</h3>
          <div class="range-switch">
            <button
              v-for="opt in rangeOptions"
              :key="opt.key"
              class="range-btn"
              :class="{ active: memRange === opt.key }"
              @click="memRange = opt.key"
            >{{ opt.label }}</button>
          </div>
        </div>
        <div class="chart-body">
          <LineChart
            :data="memChartData"
            :height="140"
            color="#d97706"
            :range-sec="rangeOptions.find(r => r.key === memRange)!.seconds"
          />
          <div class="chart-current">当前 <strong>{{ memPct.toFixed(1) }}%</strong></div>
        </div>
      </section>
    </div>

    <!-- 服务健康 + 告警 -->
    <div class="main-grid">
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
  </section>
</template>

<style scoped>
.page {
  display: grid;
  gap: 14px;
}

.loading-dot {
  color: var(--muted);
  font-size: 12px;
}

.panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 14px 16px;
}

.panel h3 {
  font-size: 14px;
  font-weight: 600;
  margin-bottom: 10px;
  color: #374151;
}

.error {
  color: var(--danger);
}

/* 系统信息 */
.sysinfo-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 8px 24px;
}

.si-row {
  display: flex;
  justify-content: flex-start;
  align-items: baseline;
  gap: 6px;
  padding: 4px 0;
  border-bottom: 1px dashed var(--border);
}

.si-label {
  color: var(--muted);
  font-size: 13px;
}

.si-value {
  font-size: 13px;
  font-weight: 500;
  color: var(--text);
}

.si-wan {
  font-family: "JetBrains Mono", Consolas, monospace;
  color: var(--brand);
}

/* 图表区 */
.chart-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(420px, 1fr));
  gap: 14px;
}

.chart-panel .chart-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 6px;
}

.range-switch {
  display: flex;
  gap: 2px;
}

.range-btn {
  border: 1px solid var(--border);
  background: transparent;
  color: var(--muted);
  font-size: 11px;
  padding: 3px 8px;
  cursor: pointer;
  border-radius: 3px;
  transition: all .15s;
}

.range-btn:hover {
  color: var(--text);
}

.range-btn.active {
  background: var(--brand);
  border-color: var(--brand);
  color: #fff;
}

.chart-body {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.chart-current {
  text-align: right;
  font-size: 12px;
  color: var(--muted);
}

.chart-current strong {
  color: var(--text);
  font-size: 14px;
  margin-left: 4px;
}

/* 主网格 */
.main-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(360px, 1fr));
  gap: 14px;
}
</style>
