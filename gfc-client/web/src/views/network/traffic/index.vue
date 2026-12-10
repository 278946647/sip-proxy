<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { networkApi } from '@/api/network'

type Sample = {
  ts: string
  bytes_in: number
  bytes_out: number
  rate_in_bps: number
  rate_out_bps: number
}

const timeRanges = [
  { label: '1 小时', hours: 1 },
  { label: '6 小时', hours: 6 },
  { label: '12 小时', hours: 12 },
  { label: '24 小时', hours: 24 },
  { label: '48 小时', hours: 48 },
]

const hours = ref(1)
const iface = ref('')
const ifaces = ref<string[]>([])
const samples = ref<Sample[]>([])
const summary = ref<Record<string, number>>({})
const loading = ref(false)
const error = ref('')
const canvasRef = ref<HTMLCanvasElement | null>(null)
let timer: number | undefined
let ro: ResizeObserver | null = null

// 悬停状态
const hoverIdx = ref<number | null>(null)
const hoverPx = ref(0)

function formatBps(v: number) {
  if (v < 1000) return `${Math.round(v)} bit/s`
  if (v < 1000 * 1000) return `${(v / 1000).toFixed(2)} Kibit/s`
  return `${(v / 1000 / 1000).toFixed(2)} Mbit/s`
}

function formatBytes(n: number) {
  if (n < 1024) return `${n} B`
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`
  return `${(n / 1024 ** 3).toFixed(2)} GB`
}

function pad2(n: number) { return n < 10 ? `0${n}` : String(n) }

// 时间刻度：≤1 小时显示 HH:MM，>1 小时显示 MM-DD HH:MM
function formatTimeLabel(ts: string, h: number) {
  const d = new Date(ts)
  if (isNaN(d.getTime())) return ''
  if (h <= 1) return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function niceMax(v: number) {
  if (v <= 0) return 1000
  const exp = 10 ** Math.floor(Math.log10(v))
  const f = v / exp
  const nice = f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10
  return nice * exp
}

const PAD = { top: 22, right: 18, bottom: 40, left: 78 }
const CHART_H = 280

function drawChart() {
  const canvas = canvasRef.value
  if (!canvas) return
  const parent = canvas.parentElement
  // clientWidth 含 padding，而 canvas 是父容器内容盒的子元素；直接用会每轮多出 2*padding，
  // 再配合 ResizeObserver 会形成“越量越宽”的正反馈，导致宽度无限拉宽。
  // 这里取内容盒宽度，并以上一次已稳定的布局宽度为上限兜底。
  const cw = parent?.clientWidth ?? 0
  const cs = parent ? window.getComputedStyle(parent) : null
  const padX = cs ? (parseFloat(cs.paddingLeft) + parseFloat(cs.paddingRight)) : 0
  const contentW = Math.max(cw - padX, 0)
  const w = contentW > 0 ? Math.max(contentW, 320) : 900
  const h = CHART_H
  const dpr = window.devicePixelRatio || 1
  canvas.width = Math.floor(w * dpr)
  canvas.height = Math.floor(h * dpr)
  canvas.style.width = `${w}px`
  canvas.style.height = `${h}px`
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, w, h)
  ctx.fillStyle = '#fff'
  ctx.fillRect(0, 0, w, h)

  const innerW = w - PAD.left - PAD.right
  const innerH = h - PAD.top - PAD.bottom
  const baseY = PAD.top + innerH
  const data = samples.value
  if (!data.length) return

  let max = niceMax(Math.max(...data.map((s) => Math.max(s.rate_in_bps, s.rate_out_bps)), 1))
  const gridLines = 4
  ctx.strokeStyle = '#e8e8e8'
  ctx.fillStyle = '#666'
  ctx.font = '11px sans-serif'
  for (let g = 0; g <= gridLines; g++) {
    const y = PAD.top + (innerH / gridLines) * g
    const val = max * (1 - g / gridLines)
    ctx.beginPath()
    ctx.moveTo(PAD.left, y)
    ctx.lineTo(w - PAD.right, y)
    ctx.stroke()
    ctx.textAlign = 'left'
    ctx.fillText(formatBps(val), 6, y + 4)
  }

  // x 轴时间刻度（5 个：首、1/4、1/2、3/4、尾）
  const tickCount = 5
  ctx.strokeStyle = '#f0f0f0'
  for (let t = 0; t < tickCount; t++) {
    const idx = data.length === 1 ? 0 : Math.round((t / (tickCount - 1)) * (data.length - 1))
    const x = xAt(idx)
    ctx.beginPath()
    ctx.moveTo(x, PAD.top)
    ctx.lineTo(x, baseY)
    ctx.stroke()
    ctx.fillStyle = '#666'
    ctx.textAlign = t === 0 ? 'left' : t === tickCount - 1 ? 'right' : 'center'
    ctx.fillText(formatTimeLabel(data[idx].ts, hours.value), x, baseY + 16)
  }

  function xAt(i: number) {
    return PAD.left + (data.length === 1 ? innerW / 2 : (i / (data.length - 1)) * innerW)
  }
  function yAt(v: number) {
    return PAD.top + innerH - (v / max) * innerH
  }

  // 与系统监控一致：二次贝塞尔穿过相邻中点，曲线更平顺。
  const tracePath = (key: 'rate_in_bps' | 'rate_out_bps') => {
    ctx.beginPath()
    ctx.moveTo(xAt(0), yAt(data[0][key]))
    for (let i = 1; i < data.length; i++) {
      const px = xAt(i - 1)
      const py = yAt(data[i - 1][key])
      const cx = xAt(i)
      const cy = yAt(data[i][key])
      ctx.quadraticCurveTo(px, py, (px + cx) / 2, (py + cy) / 2)
    }
    const last = data.length - 1
    ctx.lineTo(xAt(last), yAt(data[last][key]))
  }
  const fillArea = (color: string, key: 'rate_in_bps' | 'rate_out_bps') => {
    tracePath(key)
    ctx.lineTo(xAt(data.length - 1), baseY)
    ctx.lineTo(xAt(0), baseY)
    ctx.closePath()
    ctx.fillStyle = color
    ctx.fill()
  }
  const strokeLine = (color: string, key: 'rate_in_bps' | 'rate_out_bps') => {
    tracePath(key)
    ctx.strokeStyle = color
    ctx.lineWidth = 1.5
    ctx.stroke()
  }
  fillArea('rgba(0, 84, 166, 0.22)', 'rate_in_bps')
  strokeLine('#0054a6', 'rate_in_bps')
  fillArea('rgba(0, 177, 33, 0.30)', 'rate_out_bps')
  strokeLine('#00b121', 'rate_out_bps')

  // 悬停十字线 + 数据点
  if (hoverIdx.value !== null && hoverIdx.value < data.length) {
    const i = hoverIdx.value
    const x = xAt(i)
    ctx.strokeStyle = '#94a3b8'
    ctx.setLineDash([4, 3])
    ctx.beginPath()
    ctx.moveTo(x, PAD.top)
    ctx.lineTo(x, baseY)
    ctx.stroke()
    ctx.setLineDash([])
    const keys: Array<'rate_in_bps' | 'rate_out_bps'> = ['rate_in_bps', 'rate_out_bps']
    const colors = ['#0054a6', '#00b121']
    keys.forEach((key, ki) => {
      ctx.beginPath()
      ctx.arc(x, yAt(data[i][key]), 4, 0, Math.PI * 2)
      ctx.fillStyle = colors[ki]
      ctx.fill()
      ctx.strokeStyle = '#fff'
      ctx.lineWidth = 1.5
      ctx.stroke()
    })
  }
}

// 鼠标移动 → 定位最近数据点
function onCanvasMove(e: MouseEvent) {
  const canvas = canvasRef.value
  if (!canvas || !samples.value.length) return
  const rect = canvas.getBoundingClientRect()
  const x = e.clientX - rect.left
  const innerW = rect.width - PAD.left - PAD.right
  const rel = (x - PAD.left) / innerW
  if (rel < 0 || rel > 1) {
    hoverIdx.value = null
    requestAnimationFrame(drawChart)
    return
  }
  const idx = Math.round(rel * (samples.value.length - 1))
  hoverIdx.value = Math.max(0, Math.min(samples.value.length - 1, idx))
  hoverPx.value = x
  requestAnimationFrame(drawChart)
}
function onCanvasLeave() {
  hoverIdx.value = null
  requestAnimationFrame(drawChart)
}

// tooltip 定位（防止超出右边界）
const tooltipStyle = computed(() => {
  const canvas = canvasRef.value
  const maxLeft = (canvas?.parentElement?.clientWidth ?? 900) - 190
  const left = Math.min(Math.max(hoverPx.value + 12, 6), maxLeft)
  return { left: `${left}px`, top: '12px' }
})

async function loadInterfaces() {
  const res = await networkApi.trafficInterfaces()
  if (!res.ok) return
  const data = res.data as Record<string, unknown>
  const list = (data.interfaces as string[]) || []
  if (list.length) {
    ifaces.value = list
    if (!list.includes(iface.value)) iface.value = String(data.default || list[0])
  }
}

async function load() {
  loading.value = true
  error.value = ''
  hoverIdx.value = null
  try {
    await loadInterfaces()
    const res = await networkApi.trafficHistory(hours.value, iface.value)
    if (!res.ok) throw new Error('加载失败')
    const data = res.data as Record<string, unknown>
    samples.value = (data.samples as Sample[]) || []
    summary.value = (data.summary as Record<string, number>) || {}
    requestAnimationFrame(drawChart)
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void load()
  timer = window.setInterval(() => void load(), 60000)
  window.addEventListener('resize', drawChart)
  if (canvasRef.value?.parentElement && typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => drawChart())
    ro.observe(canvasRef.value.parentElement)
  }
})
onUnmounted(() => {
  if (timer) window.clearInterval(timer)
  window.removeEventListener('resize', drawChart)
  if (ro) ro.disconnect()
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>接口流量</h2>
        <p>默认 1 小时，点击时段标签加载对应区间流量图，鼠标悬停查看实时数值。</p>
      </div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>

    <div class="tabs">
      <button
        v-for="name in ifaces"
        :key="name"
        :class="{ active: iface === name }"
        @click="iface = name; load()"
      >
        {{ name }}
      </button>
    </div>

    <div class="tabs range">
      <button
        v-for="item in timeRanges"
        :key="item.hours"
        :class="{ active: hours === item.hours }"
        @click="hours = item.hours; load()"
      >
        {{ item.label }}
      </button>
    </div>

    <div v-if="error" class="error">{{ error }}</div>

    <div class="summary">
      <div>总入站 {{ formatBytes(summary.total_in || 0) }}</div>
      <div>总出站 {{ formatBytes(summary.total_out || 0) }}</div>
      <div>峰值入站 {{ formatBps(summary.peak_in_bps || 0) }}</div>
      <div>峰值出站 {{ formatBps(summary.peak_out_bps || 0) }}</div>
    </div>

    <div class="panel chart-wrap">
      <canvas
        ref="canvasRef"
        @mousemove="onCanvasMove"
        @mouseleave="onCanvasLeave"
      />
      <!-- 悬停 tooltip -->
      <div v-if="hoverIdx !== null && samples[hoverIdx]" class="chart-tooltip" :style="tooltipStyle">
        <div class="tt-time">{{ formatTimeLabel(samples[hoverIdx].ts, hours) }}</div>
        <div class="tt-row in">入站 <b>{{ formatBps(samples[hoverIdx].rate_in_bps) }}</b></div>
        <div class="tt-row out">出站 <b>{{ formatBps(samples[hoverIdx].rate_out_bps) }}</b></div>
      </div>
      <div class="legend">
        <span class="in">入站</span>
        <span class="out">出站</span>
        <span class="hint">{{ samples.length ? `最近 ${hours} 小时 · ${samples.length} 个采样点` : '暂无数据' }}</span>
      </div>
    </div>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; grid-template-columns: minmax(0, 1fr); }
.tabs { display: flex; gap: 0; flex-wrap: wrap; border-bottom: 1px solid #e0e0e0; }
.tabs button {
  border: 1px solid #e0e0e0; border-bottom: none; background: #f8f8f8; padding: 8px 14px; cursor: pointer; margin-right: -1px;
}
.tabs button.active { background: #fff; color: #0069d6; font-weight: 600; border-bottom: 1px solid #fff; margin-bottom: -1px; }
.tabs.range { border-bottom: none; margin-top: 4px; }
.summary { color: #475569; font-size: 13px; display: flex; gap: 18px; flex-wrap: wrap; }
.panel { background: #fff; border: 1px solid #e2e8f0; border-radius: 8px; padding: 12px; min-width: 0; overflow: hidden; }
.chart-wrap { position: relative; }
canvas { width: 100%; max-width: 100%; height: 280px; display: block; border: 1px solid #e0e0e0; border-radius: 2px; }
.legend { display: flex; gap: 16px; margin-top: 8px; font-size: 13px; }
.legend .in { color: #0054a6; }
.legend .out { color: #00b121; }
.legend .hint { color: #94a3b8; margin-left: auto; }
.error { color: #b91c1c; font-size: 13px; }
.page-head button { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 6px 12px; cursor: pointer; }

.chart-tooltip {
  position: absolute;
  background: rgba(17, 24, 39, 0.92);
  color: #fff;
  border-radius: 6px;
  padding: 8px 10px;
  font-size: 12px;
  line-height: 1.6;
  pointer-events: none;
  z-index: 10;
  min-width: 140px;
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2);
}
.tt-time { color: #cbd5e1; margin-bottom: 4px; font-size: 11px; }
.tt-row { display: flex; justify-content: space-between; gap: 12px; }
.tt-row b { font-weight: 600; }
.tt-row.in { color: #93c5fd; }
.tt-row.out { color: #86efac; }
</style>
