<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

const loading = ref(false)
const error = ref('')
const uci = ref<Record<string, unknown>>({})
const live = ref<Record<string, unknown>>({})

interface IfaceRow {
  name: string
  proto: string
  device: string
  ipaddr: string
  netmask: string
  gateway: string
  metric: string
  up: boolean
  state: string
  addrs: string[]
}

const liveMap = computed(() => {
  const m = new Map<string, { up: boolean; state: string; addrs: string[] }>()
  for (const it of asArray(live.value.interfaces)) {
    const r = asRecord(it)
    const name = textValue(r.name) || textValue(r.interface)
    m.set(name, {
      up: Boolean(r.up),
      state: textValue(r.state),
      addrs: asArray(r.addresses).map(String).filter(Boolean),
    })
  }
  return m
})

const rows = computed<IfaceRow[]>(() => asArray(uci.value.interfaces).map((it) => {
  const r = asRecord(it)
  const device = textValue(r.device) || textValue(r.ifname)
  const lv = liveMap.value.get(device) || liveMap.value.get(textValue(r.name)) || { up: false, state: '', addrs: [] as string[] }
  return {
    name: textValue(r.name),
    proto: textValue(r.proto),
    device,
    ipaddr: textValue(r.ipaddr),
    netmask: textValue(r.netmask),
    gateway: textValue(r.gateway),
    metric: textValue(r.metric),
    up: lv.up,
    state: lv.state,
    addrs: lv.addrs,
  }
}))

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [uciRes, liveRes] = await Promise.all([networkApi.uci(), networkApi.interfaces()])
    if (uciRes.ok) uci.value = uciRes.data
    if (liveRes.ok) live.value = liveRes.data
  } catch (err) {
    error.value = String(err)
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
        <h2>网络接口</h2>
        <p>OpenWrt UCI 中定义的三层接口（L3）。当前为只读展示，保存并应用（static/dhcp/pppoe 编辑）将在下一阶段上线。</p>
      </div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>
    <div v-if="error" class="error">{{ error }}</div>

    <section class="card">
      <table>
        <thead>
          <tr><th>接口</th><th>协议</th><th>绑定设备</th><th>状态</th><th>IP 地址</th><th>掩码</th><th>网关</th><th>metric</th></tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.name">
            <td class="mono">{{ row.name }}</td>
            <td><span class="proto" :class="row.proto">{{ row.proto || '-' }}</span></td>
            <td class="mono">{{ row.device || '-' }}</td>
            <td><span class="state-dot" :class="row.up ? 'up' : 'down'"></span>{{ row.state || '-' }}</td>
            <td class="mono small">
              <div v-for="a in row.addrs" :key="a">{{ a }}</div>
              <span v-if="row.ipaddr && !row.addrs.length">{{ row.ipaddr }}</span>
              <span v-if="!row.addrs.length && !row.ipaddr" class="muted">-</span>
            </td>
            <td class="mono small">{{ row.netmask || '-' }}</td>
            <td class="mono small">{{ row.gateway || '-' }}</td>
            <td>{{ row.metric || '-' }}</td>
          </tr>
          <tr v-if="!rows.length"><td colspan="8" class="muted">暂无接口数据</td></tr>
        </tbody>
      </table>
    </section>

    <p class="tip">提示：协议 static/dhcp/pppoe 的编辑、保存并应用，将在「网络接口」写能力上线后提供（带断网自动回滚守护）。</p>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
button { border: 0; border-radius: 8px; padding: 8px 12px; color: #fff; background: var(--brand); cursor: pointer; }
.card { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: auto; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 10px; border-bottom: 1px solid var(--border); text-align: left; font-size: 13px; }
th { color: var(--muted); font-weight: 600; background: #fafbfc; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.muted { color: var(--muted); }
.error { color: var(--danger); }
.tip { font-size: 12px; color: var(--muted); margin: 0; }
.state-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; vertical-align: middle; }
.state-dot.up { background: #16a34a; }
.state-dot.down { background: #9ca3af; }
.proto { font-size: 11px; padding: 2px 8px; border-radius: 5px; background: #e5e7eb; color: #334155; }
.proto.dhcp { background: #dbeafe; color: #1d4ed8; }
.proto.static { background: #dcfce7; color: #15803d; }
.proto.pppoe { background: #fef3c7; color: #b45309; }
.proto.dhcpv6 { background: #ede9fe; color: #6d28d9; }
</style>
