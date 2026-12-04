<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

const loading = ref(false)
const error = ref('')
const live = ref<Record<string, unknown>>({})
const uci = ref<Record<string, unknown>>({})

interface NicRow {
  name: string
  type: string
  up: boolean
  state: string
  mac: string
  mtu: number | string
  addrs: string[]
  role: string
}

const wanDevice = computed(() => {
  const wan = asArray(uci.value.interfaces).find((it) => textValue(asRecord(it).name) === 'wan')
  return wan ? textValue(asRecord(wan).device) : ''
})
const lanDevice = computed(() => {
  const lan = asArray(uci.value.interfaces).find((it) => textValue(asRecord(it).name) === 'lan')
  return lan ? textValue(asRecord(lan).device) : ''
})

const bridgePorts = computed(() => {
  const m = new Map<string, string[]>()
  for (const d of asArray(uci.value.devices)) {
    const r = asRecord(d)
    const name = textValue(r.name)
    const portsRaw = r.ports
    let ports: string[] = []
    if (Array.isArray(portsRaw)) ports = portsRaw.map(String)
    else if (textValue(portsRaw)) ports = [textValue(portsRaw)]
    if (name) m.set(name, ports)
  }
  return m
})

function roleOf(name: string): string {
  if (name === wanDevice.value) return 'WAN'
  if (name === lanDevice.value) return 'LAN'
  for (const [, ports] of bridgePorts.value) {
    if (ports.includes(name)) return 'LAN 成员'
  }
  return '-'
}

const nics = computed<NicRow[]>(() => asArray(live.value.interfaces).map((it) => {
  const r = asRecord(it)
  const name = textValue(r.name) || textValue(r.interface)
  return {
    name,
    type: textValue(r.type),
    up: Boolean(r.up),
    state: textValue(r.state),
    mac: textValue(r.mac) || textValue(r.hwaddr),
    mtu: textValue(r.mtu) || '-',
    addrs: asArray(r.addresses).map(String).filter(Boolean),
    role: roleOf(name),
  }
}))

const bridges = computed(() => asArray(uci.value.devices).map((it) => {
  const r = asRecord(it)
  const name = textValue(r.name)
  const portsRaw = r.ports
  let ports: string[] = []
  if (Array.isArray(portsRaw)) ports = portsRaw.map(String)
  else if (textValue(portsRaw)) ports = [textValue(portsRaw)]
  return { name, type: textValue(r.type), ports }
}))

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [liveRes, uciRes] = await Promise.all([networkApi.interfaces(), networkApi.uci()])
    if (liveRes.ok) live.value = liveRes.data
    if (uciRes.ok) uci.value = uciRes.data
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
        <h2>网络设备</h2>
        <p>物理 / 虚拟网卡与网桥设备（br-lan 等）。网桥端口编辑复用现有桥接配置；当前为只读总览。</p>
      </div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>
    <div v-if="error" class="error">{{ error }}</div>

    <section class="card">
      <h3>网卡列表</h3>
      <table>
        <thead>
          <tr><th>名称</th><th>类型</th><th>状态</th><th>MAC</th><th>MTU</th><th>地址</th><th>角色</th></tr>
        </thead>
        <tbody>
          <tr v-for="n in nics" :key="n.name">
            <td class="mono">{{ n.name }}</td>
            <td>{{ n.type }}</td>
            <td><span class="state-dot" :class="n.up ? 'up' : 'down'"></span>{{ n.state }}</td>
            <td class="mono small">{{ n.mac || '-' }}</td>
            <td>{{ n.mtu }}</td>
            <td class="mono small">
              <div v-for="a in n.addrs" :key="a">{{ a }}</div>
              <span v-if="!n.addrs.length" class="muted">-</span>
            </td>
            <td>
              <span v-if="n.role === 'WAN'" class="badge wan">WAN</span>
              <span v-else-if="n.role === 'LAN'" class="badge lan">LAN</span>
              <span v-else-if="n.role === 'LAN 成员'" class="badge lan-sub">LAN 成员</span>
              <span v-else class="badge">-</span>
            </td>
          </tr>
          <tr v-if="!nics.length"><td colspan="7" class="muted">暂无设备数据</td></tr>
        </tbody>
      </table>
    </section>

    <section class="card">
      <h3>网桥设备</h3>
      <table>
        <thead><tr><th>名称</th><th>类型</th><th>端口成员</th></tr></thead>
        <tbody>
          <tr v-for="b in bridges" :key="b.name">
            <td class="mono">{{ b.name || '-' }}</td>
            <td>{{ b.type || '-' }}</td>
            <td>
              <span v-for="p in b.ports" :key="p" class="chip">{{ p }}</span>
              <span v-if="!b.ports.length" class="muted">无端口</span>
            </td>
          </tr>
          <tr v-if="!bridges.length"><td colspan="3" class="muted">无网桥设备</td></tr>
        </tbody>
      </table>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
button { border: 0; border-radius: 8px; padding: 8px 12px; color: #fff; background: var(--brand); cursor: pointer; }
.card { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: auto; }
.card h3 { margin: 0; padding: 10px 12px; background: #f8fafc; border-bottom: 1px solid var(--border); font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 10px; border-bottom: 1px solid var(--border); text-align: left; font-size: 13px; }
th { color: var(--muted); font-weight: 600; background: #fafbfc; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.muted { color: var(--muted); }
.error { color: var(--danger); }
.state-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; vertical-align: middle; }
.state-dot.up { background: #16a34a; }
.state-dot.down { background: #9ca3af; }
.badge { display: inline-flex; border-radius: 999px; padding: 2px 8px; background: #e5e7eb; color: #334155; font-size: 12px; }
.badge.wan { background: #dbeafe; color: #1d4ed8; }
.badge.lan { background: #dcfce7; color: #15803d; }
.badge.lan-sub { background: #ecfccb; color: #4d7c0f; }
.chip { display: inline-block; background: #f1f5f9; border-radius: 5px; padding: 2px 8px; margin-right: 6px; font-size: 12px; font-family: ui-monospace, monospace; }
</style>
