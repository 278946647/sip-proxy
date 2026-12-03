<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import StatCard from '@/components/common/StatCard.vue'
import { overviewApi } from '@/api/overview'
import { asRecord, textValue } from '@/utils/data'

const loading = ref(false)
const error = ref('')
const status = ref<Record<string, unknown>>({})
const health = ref<Record<string, unknown>>({})
let timer: ReturnType<typeof setInterval> | null = null

onMounted(() => { load(); timer = setInterval(load, 5000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer) })

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [s, h] = await Promise.all([overviewApi.status(), overviewApi.health()])
    if (s.ok) status.value = s.data
    if (h.ok) health.value = h.data
  } catch (err) { error.value = String(err) }
  finally { loading.value = false }
}

const system = computed(() => asRecord(status.value.system))
const memObj = computed(() => asRecord(system.value.memory))
const cpuPct = computed(() => Number(system.value.cpu_percent ?? 0))
const memPct = computed(() => Number(memObj.value.used_percent ?? 0))
const diskPct = computed(() => Number(asRecord(system.value.disk).used_percent ?? 0))
const tun = computed(() => asRecord(status.value.tun))
const dns = computed(() => asRecord(status.value.dns))

// 服务健康度
const serviceItems = computed(() => {
  const items: Array<{ name: string; healthy: boolean; active: string; sub: string }> = []
  for (const [name, raw] of Object.entries(health.value)) {
    const r = asRecord(raw)
    const active = textValue(r.active)
    const healthy = active === 'active' || !active
    items.push({ name, healthy, active, sub: textValue(r.sub) })
  }
  return items
})

// 综合健康评分（0-100）
const healthScore = computed(() => {
  let score = 100
  let checks = 0

  // CPU
  checks++
  if (cpuPct > 90) score -= 25
  else if (cpuPct > 75) score -= 10
  else if (cpuPct > 50) score -= 5

  // 内存
  checks++
  if (memPct > 90) score -= 25
  else if (memPct > 75) score -= 10
  else if (memPct > 50) score -= 5

  // 磁盘
  checks++
  if (diskPct > 90) score -= 20
  else if (diskPct > 75) score -= 8

  // TUN
  checks++
  if (!tun.value.up) score -= 20

  // DNS
  checks++
  if (!dns.value.ok) score -= 15

  // 服务
  for (const s of serviceItems.value) {
    checks++
    if (!s.healthy) score -= 15
  }

  return Math.max(0, Math.min(100, Math.round(score)))
})

const scoreColor = computed(() => {
  if (healthScore.value >= 80) return '#16a34a'
  if (healthScore.value >= 50) return '#d97706'
  return '#dc2626'
})

const scoreLabel = computed(() => {
  if (healthScore.value >= 80) return '优秀'
  if (healthScore.value >= 50) return '一般'
  return '需关注'
})

// 检查项列表
const checkItems = computed(() => {
  const tuUp = !!tun.value.up
  const dnOk = !!dns.value.ok
  return [
    { label: 'CPU 负载', pct: cpuPct.value, ok: cpuPct.value < 80 },
    { label: '内存占用', pct: memPct.value, ok: memPct.value < 85 },
    { label: '磁盘占用', pct: diskPct.value, ok: diskPct.value < 90 },
    { label: 'TUN 隧道', pct: tuUp ? 0 : 100, ok: tuUp, text: tuUp ? 'UP' : 'DOWN' },
    { label: 'DNS 探测', pct: dnOk ? 0 : 100, ok: dnOk, text: dnOk ? '可达' : '不可达' },
  ]
})

function progressClass(ok: boolean) {
  return ok ? 'prog-ok' : 'prog-err'
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>健康度</h2>
        <p>系统综合健康评分与各项检查结果</p>
      </div>
      <span v-if="loading" class="hint">刷新中...</span>
    </header>

    <div v-if="error" class="error">{{ error }}</div>

    <!-- 综合评分 -->
    <section class="score-panel">
      <div class="score-ring">
        <svg viewBox="0 0 120 120">
          <circle cx="60" cy="60" r="52" fill="none" stroke="#e5e7eb" stroke-width="10" />
          <circle
            cx="60" cy="60" r="52" fill="none"
            :stroke="scoreColor" stroke-width="10"
            stroke-linecap="round"
            :stroke-dasharray="2 * Math.PI * 52"
            :stroke-dashoffset="2 * Math.PI * 52 * (1 - healthScore / 100)"
            transform="rotate(-90 60 60)"
          />
        </svg>
        <div class="score-text">
          <strong>{{ healthScore }}</strong>
          <span>/ 100</span>
        </div>
      </div>
      <div class="score-info">
        <h3 :style="{ color: scoreColor }">{{ scoreLabel }}</h3>
        <p>综合了 CPU、内存、磁盘、网络隧道、DNS 探测以及全部服务状态的健康评分。</p>
      </div>
    </section>

    <!-- 资源指标 -->
    <section class="panel">
      <h3>资源检查</h3>
      <div class="check-list">
        <div v-for="item in checkItems" :key="item.label" class="check-row">
          <div class="check-head">
            <span class="check-label">{{ item.label }}</span>
            <span class="check-state" :class="item.ok ? 'ok' : 'err'">
              {{ item.text ?? `${item.pct.toFixed(1)}%` }}
            </span>
          </div>
          <div class="progress-bar">
            <div class="progress-fill" :class="progressClass(item.ok)" :style="{ width: item.pct + '%' }"></div>
          </div>
        </div>
      </div>
    </section>

    <!-- 服务健康 -->
    <section class="panel">
      <h3>服务健康</h3>
      <div class="service-grid">
        <div
          v-for="svc in serviceItems"
          :key="svc.name"
          class="service-chip"
          :class="{ ok: svc.healthy, err: !svc.healthy }"
        >
          <span class="svc-dot" :class="svc.healthy ? 'dot-ok' : 'dot-err'"></span>
          <span class="svc-name">{{ svc.name }}</span>
          <span class="svc-state">{{ svc.active || '-' }}</span>
        </div>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
.page-head { display: flex; justify-content: space-between; align-items: center; }
h2 { margin: 0; }
.hint { color: var(--muted); font-size: 12px; }
.error { color: var(--danger); }

.score-panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 20px;
  display: flex;
  gap: 24px;
  align-items: center;
}

.score-ring {
  position: relative;
  width: 120px;
  height: 120px;
  flex-shrink: 0;
}
.score-ring svg { width: 100%; height: 100%; }
.score-text {
  position: absolute;
  top: 0; left: 0; right: 0; bottom: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
}
.score-text strong { font-size: 28px; font-weight: 700; }
.score-text span { font-size: 12px; color: var(--muted); }

.score-info h3 { margin: 0 0 4px; font-size: 16px; }
.score-info p { margin: 0; color: var(--muted); font-size: 13px; line-height: 1.6; }

.panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 14px 16px;
}
.panel h3 { margin: 0 0 12px; font-size: 14px; font-weight: 600; color: #374151; }

.check-list { display: grid; gap: 10px; }
.check-row { display: grid; gap: 4px; }
.check-head { display: flex; justify-content: space-between; font-size: 13px; }
.check-label { color: var(--text); }
.check-state.ok { color: var(--ok); font-weight: 600; }
.check-state.err { color: var(--danger); font-weight: 600; }

.progress-bar {
  height: 6px;
  background: #e5e7eb;
  border-radius: 3px;
  overflow: hidden;
}
.progress-fill { height: 100%; border-radius: 3px; transition: width .3s; }
.prog-ok { background: var(--ok); }
.prog-err { background: var(--danger); }

.service-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 8px;
}
.service-chip {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  border-radius: 6px;
  font-size: 13px;
  border: 1px solid var(--border);
}
.service-chip.ok { background: #f0fdf4; border-color: #bbf7d0; }
.service-chip.err { background: #fef2f2; border-color: #fecaca; }

.svc-dot { width: 8px; height: 8px; border-radius: 50%; flex-shrink: 0; }
.dot-ok { background: var(--ok); }
.dot-err { background: var(--danger); }

.svc-name { flex: 1; font-weight: 500; }
.svc-state { color: var(--muted); font-family: "JetBrains Mono", Consolas, monospace; font-size: 12px; }
</style>
