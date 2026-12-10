<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { connectivityApi, type ConnectivityOverview } from '@/api/connectivity'
import { textValue } from '@/utils/data'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const error = ref('')
const data = ref<ConnectivityOverview | null>(null)

const agent = computed(() => data.value?.agent ?? {})
const agentStatus = computed(() => textValue(agent.value.agent_state || agent.value.status || agent.value.state))
const cpReachable = computed(() => {
  const v = agent.value.cp_reachable
  return typeof v === 'boolean' ? (v ? '可达' : '不可达') : '—'
})
const singboxState = computed(() => (data.value?.singbox?.ok ? '运行中' : '不可用'))
const liveMode = computed(() =>
  textValue(agent.value.proxy_mode || data.value?.singbox?.mode || data.value?.singbox?.live_mode),
)
const protocolRows = computed(() =>
  Object.entries(data.value?.nodes.by_protocol ?? {})
    .map(([protocol, count]) => ({ protocol, count }))
    .sort((a, b) => a.protocol.localeCompare(b.protocol)),
)
const registeredLabel = computed(() => {
  const a = data.value?.activation
  if (!a) return '—'
  if (!a.registered) return '未注册'
  return a.line_name ? `已注册 · ${a.line_name}` : `已注册 · 线路 ${a.line_id}`
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await connectivityApi.overview()
    if (res.ok) data.value = res.data
    else error.value = res.error?.message ?? '读取线路总览失败'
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
        <h2>线路总览</h2>
        <p>平台接入、Agent、节点与当前出站的只读健康总览。节点和线路由控制平台下发，本地不提供增删改。</p>
      </div>
      <div class="head-actions">
        <span v-if="data" class="muted">更新于 {{ data.generated_at }}</span>
        <button class="btn" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
      </div>
    </header>

    <p v-if="error" class="banner error">{{ error }}</p>

    <section v-if="data" class="panel">
      <div class="panel-head"><h3>关键状态</h3></div>
      <table>
        <tbody>
          <tr><th>线路码</th><td><span class="badge" :class="data.activation.code_present ? 'ok' : 'idle'">{{ data.activation.code_present ? '已写入' : '未写入' }}</span></td></tr>
          <tr><th>注册状态</th><td>{{ registeredLabel }}</td></tr>
          <tr><th>控制平台</th><td class="mono">{{ data.activation.control_plane || '—' }}</td></tr>
          <tr><th>控制平台可达</th><td>{{ cpReachable }}</td></tr>
          <tr><th>Agent</th><td>{{ agentStatus || '未知' }}</td></tr>
          <tr><th>配置版本</th><td class="mono">{{ textValue(agent.applied_version || agent.version) || '—' }}</td></tr>
          <tr><th>sing-box</th><td>{{ singboxState }}<span v-if="liveMode" class="muted"> · {{ liveMode }}</span></td></tr>
          <tr><th>节点</th><td>{{ data.nodes.total }} 个，启用 {{ data.nodes.enabled }} 个</td></tr>
        </tbody>
      </table>
    </section>

    <section v-if="data" class="panel">
      <div class="panel-head">
        <h3>节点协议分布</h3>
        <span class="muted">只读</span>
      </div>
      <table v-if="protocolRows.length">
        <thead><tr><th>协议</th><th>节点数</th></tr></thead>
        <tbody>
          <tr v-for="r in protocolRows" :key="r.protocol">
            <td><span class="badge type">{{ r.protocol }}</span></td>
            <td>{{ r.count }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">平台尚未下发节点。</p>
    </section>

    <section class="panel">
      <div class="panel-head"><h3>快捷入口</h3></div>
      <div class="links">
        <RouterLink to="/connectivity/access">设备接入</RouterLink>
        <RouterLink to="/connectivity/nodes">节点与出站</RouterLink>
        <RouterLink to="/connectivity/lines">多线路与故障切换</RouterLink>
        <RouterLink to="/connectivity/agent">Agent 与同步</RouterLink>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; max-width: 760px; line-height: 1.6; }
.head-actions { display: flex; align-items: center; gap: 10px; }
.muted { color: var(--muted); font-size: 11px; }
.btn { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.btn:disabled { opacity: .55; cursor: not-allowed; }
.banner.error { color: var(--danger); font-size: 13px; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head { display: flex; justify-content: space-between; align-items: center; padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; }
th { color: var(--muted); width: 180px; font-weight: 500; background: color-mix(in srgb, var(--panel) 90%, var(--text) 10%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.badge.ok { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.badge.idle { background: color-mix(in srgb, var(--text) 8%, transparent); color: var(--muted); }
.badge.type { background: var(--brand-soft); color: var(--brand); }
.links { display: flex; flex-wrap: wrap; gap: 10px; padding: 12px; }
.links a { color: var(--brand); text-decoration: none; font-size: 13px; }
.empty { margin: 0; padding: 16px; text-align: center; color: var(--muted); font-size: 13px; }
</style>
