<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import AppModal from '@/components/common/AppModal.vue'
import LineChart from '@/components/common/LineChart.vue'
import {
  connectivityApi,
  type CollectorStatus,
  type HistorySample,
} from '@/api/connectivity'
import { errorMessage } from '@/utils/errors'

const props = defineProps<{
  open: boolean
  nodeId: string
  nodeName: string
  nodeAddress: string
}>()
const emit = defineEmits<{ (e: 'close'): void }>()

const ranges = [
  { label: '30 分钟', key: '30m', sec: 1800 },
  { label: '1 小时', key: '1h', sec: 3600 },
  { label: '6 小时', key: '6h', sec: 21600 },
  { label: '12 小时', key: '12h', sec: 43200 },
  { label: '24 小时', key: '24h', sec: 86400 },
]
const rangeKey = ref('30m')
const rangeSec = computed(() => ranges.find((r) => r.key === rangeKey.value)?.sec ?? 1800)
const zoom = ref<{ from: number; to: number } | null>(null)
const spanSec = computed(() => (zoom.value ? zoom.value.to - zoom.value.from : rangeSec.value))
const zoomLabel = computed(() => {
  if (!zoom.value) return ''
  const f = new Date(zoom.value.from * 1000).toLocaleTimeString()
  const t = new Date(zoom.value.to * 1000).toLocaleTimeString()
  return `${f} ~ ${t}`
})

const samples = ref<HistorySample[]>([])
const collector = ref<CollectorStatus | null>(null)
const loading = ref(false)
const toggling = ref(false)
const lastUpdated = ref('')
const error = ref('')
let timer: number | null = null

const toPoints = (list: HistorySample[], pick: (s: HistorySample) => number) =>
  list
    .map((s) => ({ t: Math.floor(new Date(s.at).getTime() / 1000), v: pick(s) }))
    .filter((p) => Number.isFinite(p.t) && p.t > 0)

const lossData = computed(() => toPoints(samples.value, (s) => Number(s.loss_rate ?? 0)))
const latData = computed(() => toPoints(samples.value, (s) => Number(s.latency_ms ?? 0)))
const latest = computed(() => samples.value[samples.value.length - 1])
const latestLoss = computed(() => Number(latest.value?.loss_rate ?? 0).toFixed(1))

const nodeEnabled = computed(
  () => collector.value?.nodes.find((n) => n.id === props.nodeId)?.enabled ?? false,
)
const running = computed(() => !!collector.value?.running && nodeEnabled.value)
const paused = computed(() => !!collector.value?.paused)
const modeLabel = computed(() => {
  if (!collector.value) return ''
  if (collector.value.mode === 'exec') return '回退模式（30s ping）'
  if (collector.value.paused) return '已全局暂停'
  if (!nodeEnabled.value) return '本节点未采集'
  return '采集中 · 1 秒 / 5 包'
})

async function fetchCollector() {
  try {
    const res = await connectivityApi.collector()
    if (res.ok) collector.value = res.data
  } catch (err) {
    error.value = errorMessage(err)
  }
}

async function fetchHistory() {
  loading.value = true
  error.value = ''
  try {
    const res = zoom.value
      ? await connectivityApi.history(props.nodeId, { from: zoom.value.from, to: zoom.value.to })
      : await connectivityApi.history(props.nodeId, { range: rangeKey.value })
    if (!res.ok) {
      error.value = res.error?.message ?? '读取采集数据失败'
      samples.value = []
      return
    }
    samples.value = res.data.samples ?? []
    lastUpdated.value = new Date().toLocaleTimeString()
  } catch (err) {
    error.value = errorMessage(err)
    samples.value = []
  } finally {
    loading.value = false
  }
}

async function refresh() {
  await Promise.all([fetchCollector(), fetchHistory()])
}

async function toggleNode() {
  if (!collector.value) return
  toggling.value = true
  try {
    const res = await connectivityApi.setCollector({
      node_id: props.nodeId,
      enabled: !nodeEnabled.value,
    })
    if (!res.ok) {
      error.value = res.error?.message ?? '切换采集失败'
      return
    }
    collector.value = res.data
    await fetchHistory()
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    toggling.value = false
  }
}

async function onSelect(r: { from: number; to: number }) {
  zoom.value = { from: r.from, to: r.to }
  await fetchHistory()
}
async function resetZoom() {
  zoom.value = null
  await fetchHistory()
}
function selectRange(key: string) {
  zoom.value = null
  if (rangeKey.value === key) fetchHistory()
  else rangeKey.value = key
}

function startPolling() {
  stopPolling()
  timer = window.setInterval(refresh, 10000)
}
function stopPolling() {
  if (timer != null) {
    clearInterval(timer)
    timer = null
  }
}

watch(
  () => props.open,
  (open) => {
    if (open) {
      zoom.value = null
      refresh()
      startPolling()
    } else {
      stopPolling()
    }
  },
)
watch(
  () => props.nodeId,
  () => {
    zoom.value = null
    if (props.open) refresh()
  },
)
watch(rangeKey, () => {
  if (props.open) fetchHistory()
})

onBeforeUnmount(stopPolling)
</script>

<template>
  <AppModal :open="open" :title="`丢包观测 · ${nodeName}`" :width="780" @close="emit('close')">
    <div class="loss-modal">
      <div class="loss-meta">
        <span class="mono">{{ nodeAddress }}</span>
        <span class="muted">节点 ID {{ nodeId }}</span>
        <span v-if="lastUpdated" class="muted">更新于 {{ lastUpdated }}</span>
      </div>

      <div class="collector-bar">
        <span class="dot" :class="{ on: running, paused, off: !running && !paused }" />
        <span class="muted">{{ modeLabel }}</span>
        <span v-if="collector" class="muted">
          已启用 {{ collector.enabled_count }} / {{ collector.max_nodes }} 节点
        </span>
        <button class="btn primary" :disabled="toggling || !collector" @click="toggleNode">
          {{ toggling ? '切换中…' : nodeEnabled ? '停止采集' : '开始采集' }}
        </button>
      </div>

      <div class="loss-tools">
        <div class="seg">
          <button
            v-for="r in ranges"
            :key="r.key"
            :class="{ active: !zoom && rangeKey === r.key }"
            @click="selectRange(r.key)"
          >
            {{ r.label }}
          </button>
        </div>
        <button class="btn" :disabled="loading" @click="refresh">{{ loading ? '刷新中…' : '刷新' }}</button>
      </div>

      <div v-if="zoom" class="zoom-bar">
        <span class="muted">已放大：<span class="mono">{{ zoomLabel }}</span> · {{ spanSec }}s（1 秒原始）</span>
        <button class="btn" @click="resetZoom">重置</button>
      </div>

      <p v-if="paused" class="banner warn">采集已全局暂停，切换“开始采集”仅恢复本节点开关；如需恢复采集请在后端解除暂停。</p>
      <p v-if="!nodeEnabled && !paused" class="banner warn">本节点当前未采集，图表显示的是历史数据。点击“开始采集”后每秒新增一个样本。</p>
      <p v-if="error" class="banner error">{{ error }}</p>

      <div v-if="latest" class="loss-stats">
        <div><span class="muted">最新丢包</span><strong>{{ latestLoss }}%</strong></div>
        <div><span class="muted">最新延迟</span><strong>{{ latest.latency_ms }} ms</strong></div>
        <div><span class="muted">样本数</span><strong>{{ samples.length }}</strong></div>
      </div>

      <div class="chart-block">
        <div class="chart-title">丢包率（%）</div>
        <LineChart
          :data="lossData"
          :max="100"
          :height="160"
          :range-sec="spanSec"
          unit="%"
          color="#ef4444"
          interactive
          @select="onSelect"
        />
      </div>
      <div class="chart-block">
        <div class="chart-title">往返延迟（ms）</div>
        <LineChart
          :data="latData"
          :height="160"
          :range-sec="spanSec"
          unit="ms"
          color="#3b82f6"
          interactive
          @select="onSelect"
        />
      </div>

      <p class="muted small">
        启用后按每节点 1 秒 5 个 ICMP 包持续采集；原始 1 秒点保留最近 12 小时（重启丢失），1 分钟聚合保留 24 小时。
        悬停可查看具体时间点的数值；在图上按住拖拽可框选放大任意一段（≤12h 显示 1 秒原始细节），点“重置”恢复。
      </p>
    </div>
  </AppModal>
</template>

<style scoped>
.loss-modal { display: grid; gap: 12px; }
.loss-meta { display: flex; gap: 14px; flex-wrap: wrap; align-items: center; font-size: 12px; }
.collector-bar { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: 12px; background: color-mix(in srgb, var(--panel) 80%, var(--text) 20%); border: 1px solid var(--border); border-radius: 8px; padding: 8px 12px; }
.collector-bar .btn.primary { margin-left: auto; }
.dot { width: 8px; height: 8px; border-radius: 50%; background: var(--muted); }
.dot.on { background: var(--ok); box-shadow: 0 0 0 3px color-mix(in srgb, var(--ok) 24%, transparent); }
.dot.paused { background: #f59e0b; }
.loss-tools { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; }
.zoom-bar { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; font-size: 12px; background: color-mix(in srgb, var(--brand) 8%, transparent); border: 1px solid color-mix(in srgb, var(--brand) 30%, var(--border)); border-radius: 8px; padding: 6px 12px; }
.seg { display: inline-flex; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; }
.seg button { border: 0; background: var(--panel); color: var(--muted); padding: 6px 10px; cursor: pointer; font-size: 12px; }
.seg button.active { background: var(--brand); color: #fff; }
.btn { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
.btn.primary { border-color: var(--brand); color: var(--brand); }
.btn:disabled { opacity: .5; cursor: not-allowed; }
.banner.error { color: var(--danger); font-size: 12px; margin: 0; }
.banner.warn { color: #b45309; font-size: 12px; margin: 0; }
.loss-stats { display: flex; gap: 28px; flex-wrap: wrap; background: color-mix(in srgb, var(--panel) 80%, var(--text) 20%); border: 1px solid var(--border); border-radius: 8px; padding: 10px 14px; }
.loss-stats div { display: flex; flex-direction: column; gap: 2px; }
.loss-stats strong { font-size: 16px; }
.chart-block { display: grid; gap: 4px; }
.chart-title { font-size: 12px; color: var(--muted); }
.muted { color: var(--muted); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 11px; line-height: 1.6; }
</style>
