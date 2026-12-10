<script setup lang="ts">
import { ref } from 'vue'
import ConfigPanel from '@/components/business/ConfigPanel.vue'
import JsonBlock from '@/components/common/JsonBlock.vue'
import { maintenanceApi } from '@/api/maintenance'
import { textValue } from '@/utils/data'

const running = ref('')
const host = ref('www.google.com')
const pingHost = ref('1.1.1.1')
const result = ref<Record<string, unknown>>({})
const message = ref('')

const dpLoading = ref('')
const dpMessage = ref('')
const dpResult = ref<Record<string, unknown>>({})

async function dataplane(action: 'reload' | 'rollback') {
  if (action === 'rollback' && !window.confirm('确认回滚到上一次成功应用的数据面配置？')) return
  dpLoading.value = action
  dpMessage.value = ''
  try {
    const api = action === 'reload' ? maintenanceApi.dataplaneReload : maintenanceApi.dataplaneRollback
    const res = await api()
    dpResult.value = res.data || {}
    dpMessage.value = res.ok
      ? `${action === 'reload' ? '数据面重载' : '数据面回滚'}完成`
      : (res.error?.message ?? '操作失败')
  } catch (err) {
    dpMessage.value = String(err)
  } finally {
    dpLoading.value = ''
  }
}

async function run(type: 'dns' | 'ping' | 'tun') {
  running.value = type
  message.value = ''
  try {
    const payload = type === 'dns' ? { host: host.value } : type === 'ping' ? { host: pingHost.value } : {}
    const res = await maintenanceApi.diagnostic(type, payload)
    result.value = res.data || {}
    message.value = res.ok ? `${type} 诊断完成` : (res.error?.message ?? `${type} 诊断失败`)
  } catch (err) {
    message.value = String(err)
  } finally {
    running.value = ''
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div><h2>诊断工具</h2><p>执行 DNS 解析、Ping 和 TUN 状态检查。</p></div>
    </header>
    <div v-if="message" class="notice">{{ message }}</div>
    <div class="grid">
      <ConfigPanel title="DNS 探测">
        <label>域名 <input v-model="host" /></label>
        <button :disabled="!!running" @click="run('dns')">开始 DNS 探测</button>
      </ConfigPanel>
      <ConfigPanel title="连通性测试">
        <label>目标地址 <input v-model="pingHost" /></label>
        <button :disabled="!!running" @click="run('ping')">开始 Ping</button>
      </ConfigPanel>
      <ConfigPanel title="TUN 检查">
        <p>检查 `gfctun` 接口状态。</p>
        <button :disabled="!!running" @click="run('tun')">检查 TUN</button>
      </ConfigPanel>
      <ConfigPanel title="数据面高级操作">
        <p>重新渲染并应用当前 unbound / sing-box / nftables 配置；回滚用于应急恢复上一次成功版本。</p>
        <div class="dp-actions">
          <button :disabled="!!dpLoading" @click="dataplane('reload')">重载数据面</button>
          <button class="danger" :disabled="!!dpLoading" @click="dataplane('rollback')">回滚上次配置</button>
        </div>
        <p v-if="dpMessage" class="dp-message">{{ dpMessage }}</p>
      </ConfigPanel>
    </div>
    <section v-if="Object.keys(result).length" class="result">
      <h3>最近结果</h3>
      <p v-if="result.ok !== undefined">结果：{{ result.ok ? '成功' : '失败' }}</p>
      <p v-if="result.host">目标：{{ textValue(result.host) }}</p>
      <pre v-if="result.output">{{ textValue(result.output) }}</pre>
      <p v-if="result.error" class="error">{{ textValue(result.error) }}</p>
    </section>
    <JsonBlock title="诊断调试数据" :data="result" />
    <JsonBlock v-if="Object.keys(dpResult).length" title="数据面操作结果" :data="dpResult" />
  </section>
</template>

<style scoped>
.page{display:grid;gap:12px}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:12px}label{display:grid;gap:5px;color:#334155;font-size:13px}input{border:1px solid var(--border);border-radius:4px;padding:7px;background:#fff}button{margin-top:10px;border:0;border-radius:4px;padding:7px 12px;color:#fff;background:#2563eb;cursor:pointer}.notice{padding:8px 10px;border:1px solid #bbf7d0;background:#f0fdf4;color:#15803d;border-radius:4px}.result{display:grid;gap:8px;background:#fff;border:1px solid var(--border);border-radius:4px;padding:12px}pre{margin:0;white-space:pre-wrap;max-height:260px;overflow:auto;background:#0f172a;color:#dbeafe;padding:10px;border-radius:4px}.error{color:var(--danger)}.dp-actions{display:flex;flex-wrap:wrap;gap:8px}.dp-actions .danger{background:var(--danger)}.dp-message{margin-top:8px;color:var(--ok)}
</style>
