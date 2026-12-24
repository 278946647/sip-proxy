<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { connectivityApi } from '@/api/connectivity'
import { asRecord, textValue } from '@/utils/data'
import { errorMessage } from '@/utils/errors'
import AppModal from '@/components/common/AppModal.vue'

const loading = ref(false)
const clearing = ref(false)
const notifying = ref(false)
const message = ref('')
const error = ref('')
const activation = ref<Record<string, unknown>>({})

// 清除激活：单模态内勾「已知晓」再确认，防止误操作
const clearModalOpen = ref(false)
const clearAcknowledged = ref(false)

let pollTimer: ReturnType<typeof setInterval> | null = null

const payload = computed(() => asRecord(activation.value.payload))
const codePresent = computed(() => Boolean(activation.value.code_present))
const registered = computed(() => Boolean(activation.value.registered))
const externalActivateHref = computed(() => `http://${window.location.hostname}/gfc/activate.html`)

// 换码通知仅在「已清除本地码 且 设备已被平台重新认领（有 token）」后启用
const notifyRebindEnabled = computed(() => !codePresent.value && registered.value)
const notifyRebindTitle = computed(() => {
  if (codePresent.value) return '请先执行清除激活'
  if (!registered.value) return '等待设备重新认领…'
  return '通知平台释放原线路后刷码换绑'
})

const controlPlane = computed(() =>
  textValue(
    payload.value.server ||
      payload.value.controlPlaneUrl ||
      payload.value.control_plane_url ||
      payload.value.control,
  ),
)
const registeredLabel = computed(() => {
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
    if (res.ok) {
      activation.value = res.data
      // 清除后（无码）自动轮询，直到设备被重新认领或刷入新码
      if (codePresent.value) stopPolling()
      else startPolling()
    } else {
      error.value = res.error?.message ?? '读取激活状态失败'
    }
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

function startPolling() {
  if (pollTimer) return
  pollTimer = setInterval(() => {
    void load()
  }, 5000)
}
function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function openClearModal() {
  clearAcknowledged.value = false
  clearModalOpen.value = true
}
function closeClearModal() {
  clearModalOpen.value = false
  clearAcknowledged.value = false
}
async function confirmClear() {
  if (!clearAcknowledged.value) return
  clearModalOpen.value = false
  clearing.value = true
  message.value = ''
  try {
    const res = await connectivityApi.clearActivation()
    if (res.ok) {
      message.value = '激活信息已清除，设备正在重新认领；认领后点击「换码通知」释放原线路'
    } else {
      message.value = res.error?.message ?? '清除失败'
    }
    await load()
  } catch (err) {
    message.value = errorMessage(err)
  } finally {
    clearing.value = false
    clearAcknowledged.value = false
  }
}

async function notifyRebind() {
  if (!notifyRebindEnabled.value) return
  if (!confirm('确认通知控制平台释放当前线路绑定？释放后即可刷入新线路码完成换绑。')) return
  notifying.value = true
  message.value = ''
  try {
    const res = await connectivityApi.notifyRebind()
    if (res.ok) {
      message.value = '已通知平台释放原线路，即将跳转刷码页…'
      stopPolling()
      setTimeout(() => {
        window.location.href = externalActivateHref.value
      }, 700)
    } else {
      message.value = res.error?.message ?? '通知失败'
    }
  } catch (err) {
    message.value = errorMessage(err)
  } finally {
    notifying.value = false
  }
}

onMounted(load)
onBeforeUnmount(stopPolling)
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
          <tr><th>线路码</th><td><span class="badge" :class="codePresent ? 'ok' : 'idle'">{{ codePresent ? '已写入' : '未写入' }}</span></td></tr>
          <tr><th>控制平台</th><td class="mono">{{ controlPlane || '—' }}</td></tr>
          <tr><th>注册状态</th><td>{{ registeredLabel }}</td></tr>
          <tr><th>线路名称</th><td>{{ textValue(payload.nodeName || payload.node_name) }}</td></tr>
          <tr><th>控制面版本</th><td class="mono">{{ textValue(payload.v || payload.version || payload.bundle_version) }}</td></tr>
          <tr><th>设备标识</th><td class="mono">{{ textValue(payload.tid || payload.device_id || payload.deviceId) }}</td></tr>
        </tbody>
      </table>
      <div class="actions">
        <a class="primary" :href="externalActivateHref" target="_blank" rel="noreferrer">打开外部激活页</a>
        <button class="danger" :disabled="clearing" @click="openClearModal">{{ clearing ? '清除中…' : '清除激活' }}</button>
        <button class="warn" :disabled="!notifyRebindEnabled || notifying" :title="notifyRebindTitle" @click="notifyRebind">
          {{ notifying ? '通知中…' : '换码通知' }}
        </button>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head"><h3>注册与激活说明</h3></div>
      <ul class="notes">
        <li>线路码由控制平台生成，写入后设备才能拉取节点、出站和策略。</li>
        <li>清除激活只移除本机接入信息，不会删除平台侧记录。</li>
        <li>更换线路：先「清除激活」→「换码通知」释放原线路，再刷入新线路码。</li>
        <li>平台下发内容以平台为准，本地不手工创建节点或线路。</li>
      </ul>
      <details class="steps">
        <summary>查看详细操作步骤</summary>
        <ol>
          <li><b>首次接入：</b>点「打开外部激活页」粘贴线路码，设备自动拉取配置上线。</li>
          <li><b>更换线路（同平台 / 跨平台）：</b>① 点「清除激活」（需勾选确认）清掉本机原线路码；② 设备被平台重新认领后，点「换码通知」释放平台侧原线路绑定；③ 自动跳转刷码页，粘贴新线路码完成换绑。</li>
          <li><b>说明：</b>「清除激活」只清本机；「换码通知」才通知平台释放线路绑定。若设备已被管理员吊销，换码通知会被拒绝，需联系管理员分配线路。</li>
        </ol>
      </details>
    </section>

    <details class="panel raw">
      <summary>诊断：原始激活响应</summary>
      <pre class="pre">{{ JSON.stringify(activation, null, 2) }}</pre>
    </details>

    <AppModal :open="clearModalOpen" title="清除激活确认" @close="closeClearModal">
      <p class="modal-warn">
        清除激活将移除本机线路码与注册状态，数据面会停止转发。清除后设备仍受控制平台托管，
        需点击「换码通知」释放原线路后，才能刷入新线路码完成换绑。
      </p>
      <label class="modal-check">
        <input type="checkbox" v-model="clearAcknowledged" />
        我已知晓清除后果，确认继续
      </label>
      <div class="modal-actions">
        <button class="btn" @click="closeClearModal">取消</button>
        <button class="danger" :disabled="!clearAcknowledged || clearing" @click="confirmClear">
          {{ clearing ? '清除中…' : '确认清除' }}
        </button>
      </div>
    </AppModal>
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
.actions { display: flex; gap: 10px; padding: 12px; flex-wrap: wrap; align-items: center; }
.primary { background: var(--brand); color: #fff; border-radius: 6px; padding: 8px 12px; text-decoration: none; font-size: 13px; }
.danger { border: 0; border-radius: 6px; padding: 8px 12px; color: #fff; background: var(--danger); cursor: pointer; }
.danger:disabled { opacity: .55; cursor: not-allowed; }
.warn { border: 0; border-radius: 6px; padding: 8px 12px; color: #fff; background: #d97706; cursor: pointer; }
.warn:disabled { opacity: .45; cursor: not-allowed; }
.notes { margin: 0; padding: 10px 12px 8px 30px; font-size: 13px; line-height: 1.9; }
.steps { border-top: 1px solid var(--border); }
.steps summary { cursor: pointer; padding: 8px 12px; font-size: 12px; color: var(--muted); }
.steps ol { margin: 0; padding: 4px 12px 12px 30px; font-size: 12px; line-height: 1.9; color: var(--muted); }
.steps ol b { color: var(--text); }
.raw summary { cursor: pointer; padding: 10px 12px; font-size: 13px; }
.pre { margin: 0; padding: 10px 12px; font-size: 11px; max-height: 320px; overflow: auto; white-space: pre-wrap; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.modal-warn { margin: 0 0 12px; font-size: 13px; line-height: 1.7; color: var(--text); }
.modal-check { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; user-select: none; }
.modal-check input { width: 15px; height: 15px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 16px; }
</style>
