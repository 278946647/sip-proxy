<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'

const props = defineProps<{
  /** 采样点数组：每个点 { t: Unix秒, v: 值 } */
  data: Array<{ t: number; v: number }>
  /** 纵轴最大值，不传则自动按数据缩放 */
  max?: number
  /** 线条颜色 */
  color?: string
  /** 高度 px */
  height?: number
  /** 是否填充渐变区域 */
  fill?: boolean
  /** y 轴标签 */
  unit?: string
  /** 固定时间窗口（秒）：横轴为 [最后一点时间 - rangeSec, 最后一点时间] */
  rangeSec?: number
}>()

const DEFAULT_COLOR = '#2563eb'
const DEFAULT_HEIGHT = 120

// 容器宽度实测，避免 viewBox 拉伸导致线条糊、锯齿
const wrapEl = ref<HTMLElement | null>(null)
const width = ref(480)
let ro: ResizeObserver | null = null

onMounted(() => {
  const el = wrapEl.value
  if (!el) return
  width.value = Math.max(200, Math.floor(el.clientWidth || 480))
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(entries => {
      const w = entries[0]?.contentRect.width ?? 0
      if (w > 0) width.value = Math.max(200, Math.floor(w))
    })
    ro.observe(el)
  }
})

onBeforeUnmount(() => {
  ro?.disconnect()
  ro = null
})

const H = computed(() => props.height ?? DEFAULT_HEIGHT)
const PAD_L = 36
const PAD_R = 10
const PAD_T = 8
const PAD_B = 22

const chartW = computed(() => Math.max(10, width.value - PAD_L - PAD_R))
const chartH = computed(() => Math.max(10, H.value - PAD_T - PAD_B))

const maxV = computed(() => {
  if (props.max != null) return props.max
  const pts = props.data
  if (!pts.length) return 100
  const m = Math.max(...pts.map(p => p.v), 1)
  return Math.ceil(m / 10) * 10 || 100
})

// 时间域：优先使用固定窗口（end = 最后一个采样点时间），否则回退数据范围
const endT = computed(() =>
  props.data.length ? props.data[props.data.length - 1].t : Math.floor(Date.now() / 1000),
)
const windowSec = computed(() => (props.rangeSec && props.rangeSec > 0 ? props.rangeSec : 0))
const startT = computed(() =>
  windowSec.value > 0
    ? endT.value - windowSec.value
    : props.data.length
      ? props.data[0].t
      : endT.value - 60,
)
const spanT = computed(() => Math.max(1, endT.value - startT.value))

function xOf(t: number): number {
  return PAD_L + ((t - startT.value) / spanT.value) * chartW.value
}

function yOf(v: number): number {
  const ratio = maxV.value > 0 ? v / maxV.value : 0
  return PAD_T + chartH.value * (1 - Math.min(1, Math.max(0, ratio)))
}

// 只绘制落在当前窗口内的点
const visiblePoints = computed(() =>
  props.data.filter(p => p.t >= startT.value && p.t <= endT.value),
)

// 平滑折线（二次贝塞尔穿过相邻中点），线条更细腻
const pathD = computed(() => {
  const pts = visiblePoints.value
  if (!pts.length) return ''
  if (pts.length === 1) {
    const x = xOf(pts[0].t)
    const y = yOf(pts[0].v)
    return `M${x.toFixed(1)} ${y.toFixed(1)} L${(x + 0.1).toFixed(1)} ${y.toFixed(1)}`
  }
  let d = `M${xOf(pts[0].t).toFixed(1)} ${yOf(pts[0].v).toFixed(1)}`
  for (let i = 1; i < pts.length; i++) {
    const prev = pts[i - 1]
    const cur = pts[i]
    const px = xOf(prev.t)
    const py = yOf(prev.v)
    const cx = xOf(cur.t)
    const cy = yOf(cur.v)
    const mx = (px + cx) / 2
    const my = (py + cy) / 2
    d += ` Q${px.toFixed(1)} ${py.toFixed(1)} ${mx.toFixed(1)} ${my.toFixed(1)}`
  }
  const last = pts[pts.length - 1]
  d += ` L${xOf(last.t).toFixed(1)} ${yOf(last.v).toFixed(1)}`
  return d
})

const areaD = computed(() => {
  if (!pathD.value) return ''
  const pts = visiblePoints.value
  if (!pts.length) return ''
  const lastX = xOf(pts[pts.length - 1].t).toFixed(1)
  const firstX = xOf(pts[0].t).toFixed(1)
  const bottomY = (PAD_T + chartH.value).toFixed(1)
  return `${pathD.value} L${lastX} ${bottomY} L${firstX} ${bottomY} Z`
})

// y 轴刻度（0 / 25 / 50 / 75 / 100）
const yTicks = computed(() => {
  const steps = 4
  const arr: number[] = []
  for (let i = 0; i <= steps; i++) arr.push((maxV.value / steps) * i)
  return arr
})

const TICK_COUNT = 5

// x 轴刻度：固定窗口时始终铺满整个跨度，不随数据量变化
const xTicks = computed(() => {
  if (windowSec.value > 0) {
    const out: number[] = []
    for (let i = 0; i < TICK_COUNT; i++) {
      out.push(startT.value + (spanT.value * i) / (TICK_COUNT - 1))
    }
    return out
  }
  const pts = props.data
  if (pts.length < 2) return [] as number[]
  const count = Math.min(TICK_COUNT, pts.length)
  const out: number[] = []
  for (let i = 0; i < count; i++) {
    out.push(startT.value + (spanT.value * i) / (count - 1))
  }
  return out
})

// 只有 1 分钟这种短跨度才显示秒
const withSeconds = computed(() => windowSec.value > 0 && windowSec.value <= 60)

function fmtTime(ts: number) {
  const d = new Date(ts * 1000)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  if (withSeconds.value) {
    const ss = String(d.getSeconds()).padStart(2, '0')
    return `${hh}:${mm}:${ss}`
  }
  return `${hh}:${mm}`
}

function anchorOf(i: number) {
  if (i === 0) return 'start'
  if (i === xTicks.value.length - 1) return 'end'
  return 'middle'
}

function xTextOf(tick: number, i: number) {
  if (i === 0) return PAD_L
  if (i === xTicks.value.length - 1) return width.value - PAD_R
  return xOf(tick)
}

function fmtPct(v: number) {
  return `${Math.round(v)}${props.unit ?? '%'}`
}

const color = computed(() => props.color ?? DEFAULT_COLOR)
const fillId = 'lg-' + color.value.replace('#', '')
</script>

<template>
  <div ref="wrapEl" class="linechart-wrap">
    <svg
      :viewBox="`0 0 ${width} ${H}`"
      :style="{ width: '100%', height: H + 'px' }"
      preserveAspectRatio="none"
    >
      <defs>
        <linearGradient :id="fillId" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" :stop-color="color" stop-opacity="0.32" />
          <stop offset="100%" :stop-color="color" stop-opacity="0.02" />
        </linearGradient>
      </defs>

      <!-- y 网格线 -->
      <g v-for="(tick, i) in yTicks" :key="'yg-' + i">
        <line
          :x1="PAD_L"
          :x2="width - PAD_R"
          :y1="yOf(tick)"
          :y2="yOf(tick)"
          stroke="#e5e7eb"
          stroke-width="1"
          stroke-dasharray="3,3"
        />
        <text
          :x="PAD_L - 6"
          :y="yOf(tick) + 3"
          text-anchor="end"
          fill="#9ca3af"
          font-size="10"
        >{{ fmtPct(tick) }}</text>
      </g>

      <!-- x 刻度 -->
      <g v-for="(tick, i) in xTicks" :key="'xt-' + i">
        <text
          :x="xTextOf(tick, i)"
          :y="H - 5"
          :text-anchor="anchorOf(i)"
          fill="#9ca3af"
          font-size="10"
        >{{ fmtTime(tick) }}</text>
      </g>

      <!-- 填充区域 -->
      <path v-if="fill !== false && areaD" :d="areaD" :fill="`url(#${fillId})`" />

      <!-- 折线 -->
      <path
        v-if="pathD"
        :d="pathD"
        fill="none"
        :stroke="color"
        stroke-width="1.6"
        stroke-linejoin="round"
        stroke-linecap="round"
      />

      <!-- 空态 -->
      <text v-if="!data.length" :x="width / 2" :y="PAD_T + chartH / 2" text-anchor="middle" fill="#9ca3af" font-size="12">暂无数据</text>
    </svg>
  </div>
</template>

<style scoped>
.linechart-wrap {
  width: 100%;
}
</style>
