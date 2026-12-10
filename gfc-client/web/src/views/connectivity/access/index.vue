<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { connectivityApi } from '@/api/connectivity'
import { asRecord, textValue } from '@/utils/data'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const clearing = ref(false)
const message = ref('')
const error = ref('')
const activation = ref<Record<string, unknown>>({})

const payload = computed(() => asRecord(activation.value.payload))
const externalActivateHref = computed(() => `http://${window.location.hostname}/gfc/activate.html`)

const controlPlane = computed(() =>
  textValue(
    payload.value.server ||
      payload.value.controlPlaneUrl ||
      payload.value.control_plane_url ||
      payload.value.control,
  ),
)
const registered = computed(() => {
  if (payload.value.lineId || payload.value.line_id || payload.value.nodeId) {
    return `已注册（线路 ${textValue(payload.value.lineId || payload.value.line_id)}）`
  }
  const v = payload.value.registered ?? payload.value.registration_status ?? payload.value.status
  if (typeof v === 'boolean') return v ? '已注册' : '未注册'
  return textValue(v, '—')
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await connectivityApi.activation()
    if (res.ok) activation.value = res.data
    else error.value = res.error?.message ?? '读取激活状态失败'
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

async function clearActivation() {
  if (!confirm('确认清除当前激活信息？清除后设备将断开控制平台，需重新接入。')) return
  clearing.value = true
  message.value = ''
  try {
    const res = await connectivityApi.clearActivation()
    message.value = res.ok ? '激活信息已清除' : (res.error?.message ?? '清除失败')
    await load()
  } catch (err) {
    message.value = errorMessage(err)
  } finally {
    clearing.value = false
  }
}

onMounted(load)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>设备接入</h2>
        <p>线路码、控制平台注册状态与清除激活。新设备刷码请使用系统外部激活页，无需登录管理后台。</p>
      </div>
      <button class="btn" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
    </header>

    <p v-if="error" class="banner error">{{ error }}</p>
    <p v-if="message" class="banner ok">{{ message }}</p>

    <section class="panel">
      <div class="panel-head"><h3>接入状态</h3></div>
      <table>
        <tbody>
          <tr><th>线路码</th><td><span class="badge" :class="activation.code_present ? 'ok' : 'idle'">{{ activation.code_present ? '已写入' : '未写入' }}</span></td></tr>
          <tr><th>控制平台</th><td class="mono">{{ controlPlane || '—' }}</td></tr>
          <tr><th>注册状态</th><td>{{ registered }}</td></tr>
          <tr><th>线路名称</th><td>{{ textValue(payload.nodeName || payload.node_name) }}</td></tr>
          <tr><th>控制面版本</th><td class="mono">{{ textValue(payload.v || payload.version || payload.bundle_version) }}</td></tr>
          <tr><th>设备标识</th><td class="mono">{{ textValue(payload.tid || payload.device_id || payload.deviceId) }}</td></tr>
        </tbody>
      </table>
      <div class="actions">
        <a class="primary" :href="externalActivateHref" target="_blank" rel="noreferrer">打开外部激活页</a>
        <button class="danger" :disabled="clearing" @click="clearActivation">{{ clearing ? '清除中…' : '清除激活' }}</button>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head"><h3>注册与激活说明</h3></div>
      <ul class="notes">
        <li>线路码由控制平台生成，写入后设备才能拉取节点、出站和策略。</li>
        <li>清除激活只移除本机接入信息，不会删除平台侧记录。</li>
        <li>平台下发内容以平台为准，本地不手工创建节点或线路。</li>
      </ul>
    </section>

    <details class="panel raw">
      <summary>诊断：原始激活响应</summary>
      <pre class="pre">{{ JSON.stringify(activation, null, 2) }}</pre>
    </details>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; max-width: 760px; line-height: 1.6; }
.btn { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.banner { border-radius: 6px; padding: 8px 12px; font-size: 13px; }
.banner.error { color: var(--danger); border: 1px solid color-mix(in srgb, var(--danger) 35%, transparent); background: color-mix(in srgb, var(--danger) 8%, transparent); }
.banner.ok { color: var(--ok); border: 1px solid color-mix(in srgb, var(--ok) 35%, transparent); background: color-mix(in srgb, var(--ok) 8%, transparent); }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head { padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; }
th { color: var(--muted); width: 180px; font-weight: 500; background: color-mix(in srgb, var(--panel) 90%, var(--text) 10%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.badge.ok { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.badge.idle { background: color-mix(in srgb, var(--text) 8%, transparent); color: var(--muted); }
.actions { display: flex; gap: 10px; padding: 12px; flex-wrap: wrap; }
.primary { background: var(--brand); color: #fff; border-radius: 6px; padding: 8px 12px; text-decoration: none; font-size: 13px; }
.danger { border: 0; border-radius: 6px; padding: 8px 12px; color: #fff; background: var(--danger); cursor: pointer; }
.danger:disabled { opacity: .55; cursor: not-allowed; }
.notes { margin: 0; padding: 10px 12px 12px 30px; font-size: 13px; line-height: 1.9; }
.raw summary { cursor: pointer; padding: 10px 12px; font-size: 13px; }
.pre { margin: 0; padding: 10px 12px; font-size: 11px; max-height: 320px; overflow: auto; white-space: pre-wrap; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
</style>
