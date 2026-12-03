<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import DataTable from '@/components/common/DataTable.vue'
import StatCard from '@/components/common/StatCard.vue'
import { overviewApi } from '@/api/overview'
import { asArray, asRecord, textValue } from '@/utils/data'

const loading = ref(false)
const error = ref('')
const alerts = ref<Record<string, unknown>>({})
const health = ref<Record<string, unknown>>({})
let timer: ReturnType<typeof setInterval> | null = null

onMounted(() => { load(); timer = setInterval(load, 5000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer) })

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [a, h] = await Promise.all([overviewApi.alerts(), overviewApi.health()])
    if (a.ok) alerts.value = a.data
    if (h.ok) health.value = h.data
  } catch (err) { error.value = String(err) }
  finally { loading.value = false }
}

const alertList = computed(() => asArray(alerts.value.alerts).map(asRecord))
const count = computed(() => Number(alerts.value.count ?? alertList.value.length))

const criticalCount = computed(() => alertList.value.filter(a => a.severity === 'critical').length)
const warningCount = computed(() => alertList.value.filter(a => a.severity === 'warning').length)
const infoCount = computed(() => alertList.value.filter(a => a.severity === 'info').length)

// 构造告警表格行
const alertRows = computed(() => alertList.value.map(a => ({
  severity: textValue(a.severity).toUpperCase(),
  source: textValue(a.source),
  title: textValue(a.title),
  message: textValue(a.message),
})))

// 健康服务中的异常
const serviceIssues = computed(() => {
  const out: Array<{ service: string; active: string; issue: string }> = []
  for (const [name, raw] of Object.entries(health.value)) {
    const r = asRecord(raw)
    const active = textValue(r.active)
    if (active && active !== 'active') {
      out.push({ service: name, active, issue: `procd active=${active}` })
    }
  }
  return out
})

function severityClass(sev: string) {
  const s = sev.toLowerCase()
  if (s.includes('crit')) return 'sev-crit'
  if (s.includes('warn')) return 'sev-warn'
  if (s.includes('info')) return 'sev-info'
  return ''
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>告警中心</h2>
        <p>实时监控服务异常与系统告警</p>
      </div>
      <div class="summary-badges">
        <span class="badge badge-crit" v-if="criticalCount">严重 {{ criticalCount }}</span>
        <span class="badge badge-warn" v-if="warningCount">警告 {{ warningCount }}</span>
        <span class="badge badge-info" v-if="infoCount">信息 {{ infoCount }}</span>
      </div>
    </header>

    <div v-if="error" class="error">{{ error }}</div>

    <!-- 告警概览 -->
    <div class="cards">
      <StatCard label="当前告警总数" :value="String(count)" :tone="count > 0 ? 'warn' : 'ok'" />
      <StatCard label="严重 (Critical)" :value="String(criticalCount)" :tone="criticalCount > 0 ? 'danger' : 'ok'" />
      <StatCard label="警告 (Warning)" :value="String(warningCount)" :tone="warningCount > 0 ? 'warn' : 'ok'" />
      <StatCard label="信息 (Info)" :value="String(infoCount)" />
    </div>

    <!-- 告警列表 -->
    <section class="panel">
      <h3>告警详情</h3>
      <DataTable :columns="[
        { key: 'severity', title: '级别' },
        { key: 'source', title: '来源' },
        { key: 'title', title: '标题' },
        { key: 'message', title: '说明' },
      ]" :rows="alertRows" empty-text="🎉 当前没有告警，一切正常" />
    </section>

    <!-- 服务异常 -->
    <section v-if="serviceIssues.length" class="panel">
      <h3>检测到异常的服务（{{ serviceIssues.length }}）</h3>
      <div class="issue-list">
        <div v-for="issue in serviceIssues" :key="issue.service" class="issue-card">
          <div class="issue-head">
            <span class="issue-service">{{ issue.service }}</span>
            <span class="issue-state">{{ issue.active }}</span>
          </div>
          <div class="issue-desc">{{ issue.issue }}</div>
        </div>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
.page-head { display: flex; justify-content: space-between; align-items: center; }
h2 { margin: 0; }
.summary-badges { display: flex; gap: 8px; }
.error { color: var(--danger); }

.badge {
  padding: 3px 10px;
  border-radius: 10px;
  font-size: 12px;
  font-weight: 600;
}
.badge-crit { background: #fee2e2; color: #dc2626; }
.badge-warn { background: #fef3c7; color: #d97706; }
.badge-info { background: #dbeafe; color: #2563eb; }

.cards {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 10px;
}

.panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 14px 16px;
}
.panel h3 { margin: 0 0 10px; font-size: 14px; font-weight: 600; color: #374151; }

.issue-list { display: grid; gap: 8px; }
.issue-card {
  border: 1px solid #fee2e2;
  background: #fef2f2;
  border-radius: 8px;
  padding: 10px 12px;
}
.issue-head { display: flex; justify-content: space-between; margin-bottom: 4px; }
.issue-service { font-weight: 600; color: #dc2626; }
.issue-state { color: #b91c1c; font-size: 12px; }
.issue-desc { color: #374151; font-size: 13px; }
</style>
