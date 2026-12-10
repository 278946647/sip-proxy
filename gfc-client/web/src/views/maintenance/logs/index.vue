<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { maintenanceApi } from '@/api/maintenance'

type Entry = {
  time?: string
  level?: string
  service?: string
  message?: string
  raw?: string
}
type Mode = 'compact' | 'events' | 'raw'

const loading = ref(false)
const error = ref('')
const service = ref('')
const level = ref('')
const keyword = ref('')
const lines = ref(200)
const mode = ref<Mode>('compact')
const autoRefresh = ref(false)
const entries = ref<Entry[]>([])
const total = ref(0)
const source = ref('')

const services = [
  { value: '', label: '全部服务' },
  { value: 'gfc-agent', label: 'gfc-agent' },
  { value: 'gfc-api', label: 'gfc-api' },
  { value: 'awg', label: 'AWG / WireGuard' },
  { value: 'sing-box', label: 'sing-box' },
  { value: 'unbound', label: 'unbound / mosdns' },
  { value: 'dnsmasq', label: 'dnsmasq' },
  { value: 'firewall', label: '防火墙 / nft' },
  { value: 'system', label: '系统 (kernel/procd)' },
]

const levels = [
  { value: '', label: '全部级别' },
  { value: 'debug', label: 'Debug 及以上' },
  { value: 'info', label: 'Info 及以上' },
  { value: 'notice', label: 'Notice 及以上' },
  { value: 'warn', label: 'Warning 及以上' },
  { value: 'error', label: 'Error 及以上' },
]

const modes: Array<{ key: Mode; label: string; hint: string }> = [
  { key: 'compact', label: '精简', hint: '隐藏心跳等重复噪音' },
  { key: 'events', label: '关键事件', hint: '只看错误、断线、握手、升级等' },
  { key: 'raw', label: '原始', hint: '不做任何过滤' },
]

const rows = computed(() => entries.value.slice().reverse())

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await maintenanceApi.logs({
      service: service.value,
      level: level.value,
      q: keyword.value.trim(),
      lines: lines.value,
      compact: mode.value === 'compact',
      events: mode.value === 'events',
    })
    if (!res.ok) {
      error.value = res.error?.message ?? '读取日志失败'
      entries.value = []
      return
    }
    const data = res.data as { entries?: Entry[]; total?: number; source?: string }
    entries.value = Array.isArray(data.entries) ? data.entries : []
    total.value = Number(data.total ?? entries.value.length)
    source.value = String(data.source ?? '')
  } catch (err) {
    error.value = String(err)
    entries.value = []
  } finally {
    loading.value = false
  }
}

function levelClass(value?: string) {
  const l = (value || 'info').toLowerCase()
  if (['error', 'crit', 'alert', 'emerg'].includes(l)) return 'lv-error'
  if (l === 'warn' || l === 'warning') return 'lv-warn'
  if (l === 'notice') return 'lv-notice'
  if (l === 'debug') return 'lv-debug'
  return 'lv-info'
}

async function copyAll() {
  const text = entries.value.map((e) => e.raw || '').join('\n')
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    // 忽略剪贴板权限失败
  }
}

let timer: ReturnType<typeof setInterval> | null = null
function toggleAuto(value: boolean) {
  autoRefresh.value = value
  if (timer) {
    clearInterval(timer)
    timer = null
  }
  if (value) timer = setInterval(() => void load(), 10000)
}

function onAutoChange(e: Event) {
  toggleAuto((e.target as HTMLInputElement).checked)
}

onMounted(() => void load())
onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>日志中心</h2>
        <p>支持服务、级别、关键字筛选，默认使用精简模式隐藏心跳类重复日志。</p>
      </div>
      <div class="head-actions">
        <label class="auto"><input type="checkbox" :checked="autoRefresh" @change="onAutoChange" /> 10 秒自动刷新</label>
        <button class="ghost" :disabled="!entries.length" @click="copyAll">复制</button>
        <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
      </div>
    </header>

    <div class="toolbar">
      <label>服务
        <select v-model="service" @change="load">
          <option v-for="item in services" :key="item.value" :value="item.value">{{ item.label }}</option>
        </select>
      </label>
      <label>级别
        <select v-model="level" @change="load">
          <option v-for="item in levels" :key="item.value" :value="item.value">{{ item.label }}</option>
        </select>
      </label>
      <label>条数
        <select v-model.number="lines" @change="load">
          <option :value="100">100</option>
          <option :value="200">200</option>
          <option :value="500">500</option>
          <option :value="1000">1000</option>
        </select>
      </label>
      <input
        v-model="keyword"
        class="search"
        type="search"
        placeholder="关键字，如 awg / timeout / 10.66"
        @keyup.enter="load"
      />
      <button class="ghost" @click="load">搜索</button>
    </div>

    <div class="mode-bar">
      <button
        v-for="item in modes"
        :key="item.key"
        class="mode-btn"
        :class="{ active: mode === item.key }"
        :title="item.hint"
        @click="mode = item.key; load()"
      >{{ item.label }}</button>
      <span class="muted small">共 {{ total }} 条 <template v-if="source">· {{ source }}</template></span>
    </div>

    <p v-if="error" class="error">{{ error }}</p>

    <div class="log-wrap">
      <table v-if="rows.length" class="log-table">
        <thead>
          <tr>
            <th class="col-time">时间</th>
            <th class="col-level">级别</th>
            <th class="col-service">服务</th>
            <th>内容</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, idx) in rows" :key="idx">
            <td class="col-time">{{ row.time || '-' }}</td>
            <td class="col-level"><span class="badge" :class="levelClass(row.level)">{{ row.level || 'info' }}</span></td>
            <td class="col-service">{{ row.service || '-' }}</td>
            <td class="msg">{{ row.message || row.raw }}</td>
          </tr>
        </tbody>
      </table>
      <div v-else class="empty">{{ loading ? '加载中...' : '没有匹配的日志' }}</div>
    </div>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; font-size: 12px; color: var(--muted); }
.head-actions { display: flex; align-items: center; gap: 8px; }
.auto { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--muted); }
button { border: 0; border-radius: 8px; padding: 8px 12px; color: #fff; background: var(--brand); cursor: pointer; }
button:disabled { opacity: .6; cursor: default; }
button.ghost { background: var(--panel); color: #374151; border: 1px solid var(--border); }
.toolbar { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.toolbar label { display: flex; align-items: center; gap: 8px; color: var(--muted); font-size: 12px; }
select, .search { border: 1px solid var(--border); border-radius: 8px; padding: 6px 8px; background: var(--panel); font-size: 13px; }
.search { min-width: 240px; }
.mode-bar { display: flex; align-items: center; gap: 6px; }
.mode-btn { background: var(--panel); color: #475569; border: 1px solid var(--border); padding: 5px 10px; font-size: 12px; }
.mode-btn.active { background: #2563eb; border-color: #2563eb; color: #fff; }
.log-wrap { border: 1px solid var(--border); border-radius: 10px; background: var(--panel); max-height: 62vh; overflow: auto; }
.log-table { width: 100%; border-collapse: collapse; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; }
.log-table th { position: sticky; top: 0; background: #f8fafc; text-align: left; padding: 8px 10px; border-bottom: 1px solid var(--border); color: #475569; font-weight: 600; }
.log-table td { padding: 6px 10px; border-bottom: 1px solid #f1f5f9; vertical-align: top; }
.col-time { white-space: nowrap; color: #64748b; width: 190px; }
.col-level { width: 70px; }
.col-service { width: 130px; color: #334155; }
.msg { color: #0f172a; word-break: break-all; }
.badge { display: inline-block; padding: 1px 6px; border-radius: 999px; font-size: 11px; line-height: 16px; }
.lv-error { background: #fee2e2; color: #b91c1c; }
.lv-warn { background: #fef3c7; color: #b45309; }
.lv-notice { background: #dbeafe; color: #1d4ed8; }
.lv-info { background: #e2e8f0; color: #475569; }
.lv-debug { background: #f1f5f9; color: #94a3b8; }
.empty { padding: 28px; text-align: center; color: var(--muted); font-size: 13px; }
.muted { color: var(--muted); }
.small { font-size: 12px; }
.error { color: var(--danger); font-size: 12px; }
</style>
