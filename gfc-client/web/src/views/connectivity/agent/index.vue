<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { connectivityApi } from '@/api/connectivity'
import { asRecord, textValue } from '@/utils/data'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const error = ref('')
const agent = ref<Record<string, unknown>>({})

const tunnel = computed(() => asRecord(agent.value.tunnel || agent.value.tunnel_status || {}))
const device = computed(() => asRecord(agent.value.device))
const reverseSSH = computed(() => asRecord(agent.value.reverse_ssh))
const lastSync = computed(() =>
  textValue(agent.value.last_sync || agent.value.lastSync || agent.value.synced_at || agent.value.updated_at),
)
const bundleVersion = computed(() =>
  textValue(agent.value.applied_version || agent.value.bundle_version || agent.value.version || agent.value.config_version),
)
const cpReachable = computed(() => {
  const v = agent.value.cp_reachable
  return typeof v === 'boolean' ? (v ? '可达' : '不可达') : '—'
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await connectivityApi.agent()
    if (res.ok) agent.value = res.data
    else error.value = res.error?.message ?? '读取 Agent 状态失败'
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
        <h2>Agent 与同步</h2>
        <p>Agent 心跳、反向 SSH、Tunnel 状态和配置同步信息。该页只读，同步动作由控制平台触发。</p>
      </div>
      <button class="btn" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
    </header>

    <p v-if="error" class="banner error">{{ error }}</p>

    <section class="panel">
      <div class="panel-head"><h3>Agent</h3></div>
      <table>
        <tbody>
          <tr><th>状态</th><td>{{ textValue(agent.agent_state || agent.status || agent.state, '未知') }}</td></tr>
          <tr><th>设备名称</th><td class="mono">{{ textValue(device.DeviceName || device.TID || agent.device) }}</td></tr>
          <tr><th>设备键</th><td class="mono">{{ textValue(device.DeviceKey) }}</td></tr>
          <tr><th>控制平台</th><td class="mono">{{ textValue(agent.control_plane) }}</td></tr>
          <tr><th>控制平台可达</th><td>{{ cpReachable }}</td></tr>
          <tr><th>配置版本</th><td class="mono">{{ bundleVersion || '—' }}</td></tr>
          <tr><th>配置包</th><td>{{ textValue(agent.bundle) }}</td></tr>
          <tr><th>备份代数</th><td>{{ textValue(agent.backup_generations) }}</td></tr>
          <tr><th>轮询间隔</th><td>{{ textValue(agent.poll_seconds) }} 秒</td></tr>
          <tr><th>代理模式</th><td>{{ textValue(agent.proxy_mode) }}</td></tr>
          <tr><th>Agent 版本</th><td class="mono">{{ textValue(agent.version) }}</td></tr>
          <tr><th>最后同步</th><td class="mono">{{ lastSync || '—' }}</td></tr>
        </tbody>
      </table>
    </section>

    <section class="panel">
      <div class="panel-head"><h3>反向 SSH</h3></div>
      <table>
        <tbody>
          <tr><th>状态</th><td>{{ textValue(reverseSSH.active) }}</td></tr>
          <tr><th>主机</th><td class="mono">{{ textValue(reverseSSH.host) }}</td></tr>
          <tr><th>端口</th><td class="mono">{{ textValue(agent.reverse_ssh_port) }}</td></tr>
        </tbody>
      </table>
    </section>

    <section class="panel">
      <div class="panel-head"><h3>Tunnel 状态</h3></div>
      <table v-if="Object.keys(tunnel).length">
        <tbody>
          <tr v-for="(v, k) in tunnel" :key="k">
            <th>{{ k }}</th>
            <td class="mono">{{ typeof v === 'object' ? JSON.stringify(v) : String(v) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">Agent 响应中暂无 Tunnel 状态字段。</p>
    </section>

    <details class="panel raw">
      <summary>诊断：Agent 原始响应 /agent</summary>
      <pre class="pre">{{ JSON.stringify(agent, null, 2) }}</pre>
    </details>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; max-width: 760px; line-height: 1.6; }
.btn { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head { padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; word-break: break-all; }
th { color: var(--muted); width: 180px; font-weight: 500; background: color-mix(in srgb, var(--panel) 90%, var(--text) 10%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.empty { margin: 0; padding: 16px; text-align: center; color: var(--muted); font-size: 13px; }
.banner.error { color: var(--danger); font-size: 13px; }
.raw summary { cursor: pointer; padding: 10px 12px; font-size: 13px; }
.pre { margin: 0; padding: 10px 12px; font-size: 11px; max-height: 320px; overflow: auto; white-space: pre-wrap; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
</style>
