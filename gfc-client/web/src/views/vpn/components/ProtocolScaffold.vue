<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { vpnApi } from '@/api/vpn'
import { errorMessage } from '@/utils/errors'

interface VpnService {
  key: string
  name: string
  category: string
  interface: string
  running: boolean
  present: boolean
  configured: boolean
  detail: string
}

const props = defineProps<{
  title: string
  description: string
  stage: 'readonly' | 'planned'
  features: string[]
  serviceKeys?: string[]
}>()

const loading = ref(false)
const error = ref('')
const services = ref<VpnService[]>([])

const stageLabel = computed(() => (props.stage === 'readonly' ? '只读接入' : '规划中'))

const categoryLabel: Record<string, string> = {
  server: '服务端',
  client: '客户端',
  core: '核心',
}

async function load() {
  if (!props.serviceKeys?.length) return
  loading.value = true
  error.value = ''
  try {
    const res = await vpnApi.services()
    if (!res.ok) {
      error.value = res.error?.message ?? '读取服务状态失败'
      return
    }
    const raw = (res.data.services ?? []) as Array<Record<string, unknown>>
    services.value = raw
      .filter((r) => props.serviceKeys?.includes(String(r.key ?? '')))
      .map((r) => ({
        key: String(r.key ?? ''),
        name: String(r.name ?? ''),
        category: String(r.category ?? ''),
        interface: String(r.interface ?? ''),
        running: Boolean(r.running),
        present: Boolean(r.present),
        configured: Boolean(r.configured),
        detail: String(r.detail ?? ''),
      }))
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>{{ title }}</h2>
        <p>{{ description }}</p>
      </div>
      <div class="head-actions">
        <span class="stage" :class="stage">{{ stageLabel }}</span>
        <button class="primary" disabled title="后端能力接入后开放">＋ 新建隧道（待开放）</button>
      </div>
    </header>

    <p v-if="error" class="error">{{ error }}</p>

    <section v-if="stage === 'planned'" class="panel">
      <div class="panel-head">
        <h3>隧道列表</h3>
        <span class="muted">接口与页面已预留</span>
      </div>
      <table>
        <thead>
          <tr>
            <th>名称</th>
            <th>接口</th>
            <th>状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td colspan="4" class="empty">暂无隧道，后端能力接入后可在此新建和维护。</td>
          </tr>
        </tbody>
      </table>
    </section>

    <section v-if="serviceKeys?.length" class="panel">
      <div class="panel-head">
        <h3>服务运行态</h3>
        <span class="muted">只读探测</span>
      </div>
      <table v-if="services.length">
        <thead>
          <tr>
            <th>服务</th>
            <th>类别</th>
            <th>接口</th>
            <th>状态</th>
            <th>配置</th>
            <th>详情</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="s in services" :key="s.key">
            <td>{{ s.name }}</td>
            <td>{{ categoryLabel[s.category] || s.category }}</td>
            <td class="mono">{{ s.interface || '—' }}</td>
            <td><span class="badge" :class="s.running ? 'ok' : 'idle'">{{ s.running ? '运行中' : '未运行' }}</span></td>
            <td>{{ s.configured ? '已配置' : '未配置' }}</td>
            <td class="small">{{ s.detail || '—' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">{{ loading ? '读取中…' : '未发现对应服务。' }}</p>
    </section>

    <section class="panel">
      <div class="panel-head">
        <h3>后续规划能力</h3>
        <span class="muted">{{ features.length }} 项</span>
      </div>
      <ul class="features">
        <li v-for="f in features" :key="f">{{ f }}</li>
      </ul>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; max-width: 760px; line-height: 1.6; }
.head-actions { display: flex; align-items: center; gap: 10px; }
.stage { font-size: 11px; padding: 3px 9px; border-radius: 999px; background: color-mix(in srgb, var(--warn) 14%, transparent); color: var(--warn); }
.stage.readonly { background: var(--brand-soft); color: var(--brand); }
.primary { border: 1px solid var(--brand); background: var(--brand); color: #fff; border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.primary:disabled { opacity: .5; cursor: not-allowed; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; vertical-align: top; }
th { font-size: 11px; color: var(--muted); background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 11px; }
.muted { color: var(--muted); font-size: 11px; }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.badge.ok { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.badge.idle { background: color-mix(in srgb, var(--text) 8%, transparent); color: var(--muted); }
.empty { text-align: center; color: var(--muted); padding: 16px 12px; font-size: 13px; }
.features { margin: 0; padding: 10px 12px 10px 30px; color: var(--text); font-size: 13px; line-height: 1.9; }
.error { color: var(--danger); font-size: 13px; }
</style>
