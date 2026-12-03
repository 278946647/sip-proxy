<script setup lang="ts">
import { computed } from 'vue'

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
}>()

const DEFAULT_COLOR = '#2563eb'
const DEFAULT_HEIGHT = 120

const W = 480 // viewBox 宽度（保持比例自适应）
const H = computed(() => props.height ?? DEFAULT_HEIGHT)
const PAD_L = 36
const PAD_R = 8
const PAD_T = 6
const PAD_B = 20

const chartW = W - PAD_L - PAD_R
const chartH = computed(() => H.value - PAD_T - PAD_B)

const maxV = computed(() => {
  if (props.max != null) return props.max
  const pts = props.data
  if (!pts.length) return 100
  const m = Math.max(...pts.map(p => p.v), 1)
  return Math.ceil(m / 10) * 10 || 100
})

const minT = computed(() => (props.data.length ? props.data[0].t : 0))
const maxT = computed(() => (props.data.length ? props.data[props.data.length - 1].t : 1))

function xOf(t: number): number {
  if (maxT.value <= minT.value) return PAD_L
  return PAD_L + ((t - minT.value) / (maxT.value - minT.value)) * chartW
}

function yOf(v: number): number {
  const ratio = maxV.value > 0 ? v / maxV.value : 0
  return PAD_T + chartH.value * (1 - Math.min(1, ratio))
}

const pathD = computed(() => {
  const pts = props.data
  if (!pts.length) return ''
  return pts.map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.t).toFixed(1)} ${yOf(p.v).toFixed(1)}`).join(' ')
})

const areaD = computed(() => {
  if (!pathD.value) return ''
  const pts = props.data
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

// x 轴刻度（最多 5 个）
const xTicks = computed(() => {
  const pts = props.data
  if (pts.length < 2) return [] as number[]
  const count = Math.min(5, pts.length)
  const out: number[] = []
  for (let i = 0; i < count; i++) {
    out.push(minT.value + ((maxT.value - minT.value) * i) / (count - 1))
  }
  return out
})

function fmtTime(ts: number) {
  const d = new Date(ts * 1000)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  const ss = String(d.getSeconds()).padStart(2, '0')
  return `${hh}:${mm}:${ss}`
}

function fmtPct(v: number) {
  return `${Math.round(v)}${props.unit ?? '%'}`
}

const color = computed(() => props.color ?? DEFAULT_COLOR)
const fillId = 'lg-' + color.value.replace('#', '')
</script>

<template>
  <svg :viewBox="`0 0 ${W} ${H}`" :style="{ width: '100%', height: H + 'px' }" preserveAspectRatio="none">
    <defs>
      <linearGradient :id="fillId" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" :stop-color="color" stop-opacity="0.35" />
        <stop offset="100%" :stop-color="color" stop-opacity="0.02" />
      </linearGradient>
    </defs>

    <!-- y 网格线 -->
    <g v-for="(tick, i) in yTicks" :key="'yg-' + i">
      <line
        :x1="PAD_L"
        :x2="W - PAD_R"
        :y1="yOf(tick)"
        :y2="yOf(tick)"
        stroke="#e5e7eb"
        stroke-width="1"
        stroke-dasharray="3,3"
      />
      <text
        :x="PAD_L - 4"
        :y="yOf(tick) + 3"
        text-anchor="end"
        fill="#9ca3af"
        font-size="10"
      >{{ fmtPct(tick) }}</text>
    </g>

    <!-- x 刻度 -->
    <g v-for="(tick, i) in xTicks" :key="'xt-' + i">
      <text
        :x="xOf(tick)"
        :y="H - 4"
        text-anchor="middle"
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
      stroke-width="1.8"
      stroke-linejoin="round"
      stroke-linecap="round"
    />

    <!-- 空态 -->
    <text v-if="!data.length" :x="W / 2" :y="H / 2" text-anchor="middle" fill="#9ca3af" font-size="12">暂无数据</text>
  </svg>
</template>
