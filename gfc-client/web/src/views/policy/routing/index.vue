<script setup lang="ts">
import { onMounted, ref } from 'vue'
import JsonBlock from '@/components/common/JsonBlock.vue'
import { policyApi } from '@/api/policy'
import { policyRoutingApi } from '@/api/policy-routing'
import type { DefaultAction } from '@/api/types/policy-routing'
import { textValue } from '@/utils/data'

const loading = ref(false)
const saving = ref(false)
const message = ref('')
const error = ref('')
const payload = ref<Record<string, unknown>>({})
const mode = ref('split')

// ---- 默认方向（反向模式） ----
const defaultAction = ref<DefaultAction>('system')
const defSaving = ref(false)
const defMessage = ref('')
const defError = ref('')
const DEFAULT_LABEL: Record<DefaultAction, string> = {
  system: '跟随系统分流',
  direct: '默认直连（反向模式）',
  proxy: '默认全部代理',
}

function normDefaultAction(v: unknown): DefaultAction {
  const s = textValue(v, 'system')
  return s === 'direct' || s === 'proxy' ? s : 'system'
}

async function loadDefault() {
  defError.value = ''
  try {
    const res = await policyRoutingApi.settings()
    if (res.ok) defaultAction.value = normDefaultAction(res.data.default_action)
    else defError.value = res.error?.message ?? '读取默认方向失败'
  } catch (err) {
    defError.value = String(err)
  }
}

async function saveDefault() {
  if (
    defaultAction.value === 'direct' &&
    !window.confirm('切换为默认直连后，未命中策略路由的流量将直连，可能改变现有全部上网行为。确认继续？')
  ) {
    return
  }
  defSaving.value = true
  defMessage.value = ''
  defError.value = ''
  try {
    const sres = await policyRoutingApi.saveSettings(defaultAction.value)
    if (!sres.ok) {
      defError.value = sres.error?.message ?? '保存默认方向失败'
      return
    }
    const ares = await policyRoutingApi.apply()
    if (!ares.ok) {
      defError.value = `设置已保存，但应用失败：${ares.error?.message ?? '未知错误'}`
      return
    }
    if (!ares.data.dataplane_applied) {
      defError.value = `设置已保存，但数据面未生效：${ares.data.dataplane_note}`
      return
    }
    defMessage.value = `默认方向已保存并应用（${DEFAULT_LABEL[defaultAction.value]}）：${ares.data.dataplane_note}`
  } catch (err) {
    defError.value = String(err)
  } finally {
    defSaving.value = false
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await policyApi.routing()
    if (res.ok) {
      payload.value = res.data
      mode.value = textValue(res.data.mode || res.data.routing_mode, 'split')
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

async function save() {
  saving.value = true
  message.value = ''
  try {
    const res = await policyApi.updateRouting(mode.value)
    if (!res.ok) {
      message.value = res.error?.message ?? '切换失败'
      return
    }
    if (res.data?.apply === false) {
      message.value = String(res.data?.message ?? '切换失败')
      return
    }
    if (res.data?.synced === false) {
      message.value = `本地已应用，但同步控制平面失败：${res.data?.sync_error ?? '未知错误'}`
      await load()
      return
    }
    message.value = `代理模式已切换为 ${mode.value}`
    await load()
  } catch (err) {
    message.value = String(err)
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  void load()
  void loadDefault()
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div><h2>代理模式</h2><p>切换分流 / 全局等流量代理策略并触发本地重载。</p></div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>
    <div class="card">
      <label>代理模式
        <select v-model="mode">
          <option value="split">split 分流模式</option>
          <option value="global">global 全局模式</option>
        </select>
      </label>
      <button :disabled="saving" @click="save">{{ saving ? '保存中...' : '保存并应用' }}</button>
      <p v-if="message" class="message">{{ message }}</p>
      <p v-if="error" class="error">{{ error }}</p>
    </div>
    <div class="card">
      <strong>默认方向（反向模式）</strong>
      <p class="hint">决定「通过安全轨且未命中策略路由」的流量如何走。默认 system 保持现有 split/global 分流。</p>
      <label>默认方向
        <select v-model="defaultAction">
          <option value="system">跟随系统分流（当前行为）</option>
          <option value="direct">默认直连（反向模式）</option>
          <option value="proxy">默认全部代理</option>
        </select>
      </label>
      <p class="hint">
        direct：仅命中 proxy 策略的流量走代理；proxy：未命中策略的流量全部打标进代理。
      </p>
      <p v-if="defaultAction === 'direct'" class="warn">注意：反向模式会改变未命中策略流量的默认走向，请确认业务影响。</p>
      <button :disabled="defSaving" @click="saveDefault">{{ defSaving ? '保存中...' : '保存并应用默认方向' }}</button>
      <p v-if="defMessage" class="message">{{ defMessage }}</p>
      <p v-if="defError" class="error">{{ defError }}</p>
    </div>
    <JsonBlock title="路由原始响应 /routing" :data="payload" />
  </section>
</template>

<style scoped>
.page{display:grid;gap:14px}.card{display:grid;gap:10px;background:var(--panel);border:1px solid var(--border);border-radius:10px;padding:12px;max-width:520px}label{display:grid;gap:6px;color:var(--muted)}select{border:1px solid var(--border);border-radius:8px;padding:7px;background:#fff}button{border:0;border-radius:8px;padding:8px 12px;color:#fff;background:var(--brand);cursor:pointer}.message{color:var(--ok)}.error{color:var(--danger)}.hint{color:var(--muted);font-size:13px;margin:0}.warn{color:var(--danger);font-size:13px;margin:0}
</style>
