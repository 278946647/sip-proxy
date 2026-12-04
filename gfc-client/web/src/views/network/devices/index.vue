<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const message = ref('')
const live = ref<Record<string, unknown>>({})
const uci = ref<Record<string, unknown>>({})
const editing = ref('')
const editPorts = ref<string[]>([])
const now = ref(Date.now())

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

function typeOf(name: string, fallback: string): string {
  const f = (fallback || '').toLowerCase()
  if (f === 'ether' || f === 'ethernet') return 'ether'
  if (f === 'bridge') return 'bridge'
  if (f && f !== '-') return f
  if (name.startsWith('br-')) return 'bridge'
  if (/^(eth|usb|lan|wan)\d/i.test(name)) return 'ether'
  if (/^(wg|awg)\d/i.test(name)) return 'wireguard'
  if (/^tun\d/i.test(name)) return 'tun'
  if (name.startsWith('dummy')) return 'dummy'
  return 'other'
}

const typeLabel: Record<string, string> = {
  ether: '以太网',
  bridge: '网桥',
  wireguard: 'WireGuard',
  tun: '隧道',
  dummy: '虚拟',
  other: '其他',
}

const nics = computed<NicRow[]>(() => asArray(live.value.interfaces).map((it) => {
  const r = asRecord(it)
  const name = textValue(r.name) || textValue(r.interface)
  return {
    name,
    type: typeOf(name, textValue(r.type)),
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

// 候选端口：实时网卡中的以太网口（排除网桥自身）
const portCandidates = computed(() => nics.value
  .filter((n) => n.type === 'ether')
  .map((n) => n.name))

const pending = computed(() => {
  const raw = uci.value.pending_iface
  if (!raw) return null
  const p = asRecord(raw)
  if (!p.token) return null
  return {
    token: textValue(p.token),
    name: textValue(p.name),
    summary: textValue(p.summary),
    expiresAt: textValue(p.expires_at),
  }
})

const hasPending = computed(() => pending.value !== null)

const pendingLeft = computed(() => {
  if (!pending.value) return 0
  const exp = new Date(pending.value.expiresAt).getTime()
  const left = Math.floor((exp - now.value) / 1000)
  return left > 0 ? left : 0
})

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

function startEdit(name: string, ports: string[]) {
  editing.value = name
  editPorts.value = [...ports]
  message.value = ''
  error.value = ''
}

function cancelEdit() {
  editing.value = ''
}

function togglePort(name: string) {
  if (editPorts.value.includes(name)) {
    editPorts.value = editPorts.value.filter((p) => p !== name)
  } else {
    editPorts.value = [...editPorts.value, name]
  }
}

async function submit() {
  if (!editing.value) return
  if (!editPorts.value.length) {
    error.value = '网桥至少需要保留一个端口'
    return
  }
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    const res = await networkApi.updateDevice({
      name: editing.value,
      ports: editPorts.value,
      confirm_timeout_sec: 90,
    })
    if (res.ok) {
      message.value = '网桥端口已应用，请在倒计时内确认连通性；超时将自动回滚。'
      editing.value = ''
      await load()
    } else {
      error.value = res.error?.message ?? '保存失败'
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

async function confirm() {
  if (!pending.value) return
  saving.value = true
  try {
    const res = await networkApi.confirmIface(pending.value.token)
    message.value = res.ok ? '网络变更已确认。' : (res.error?.message ?? '确认失败')
    await load()
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

async function rollback() {
  if (!pending.value) return
  saving.value = true
  try {
    const res = await networkApi.rollbackIface()
    message.value = res.ok ? '已回滚到变更前的配置。' : (res.error?.message ?? '回滚失败')
    await load()
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

let timer: number | undefined
let poll: number | undefined
onMounted(() => {
  load()
  timer = window.setInterval(() => { now.value = Date.now() }, 1000)
  poll = window.setInterval(() => { load() }, 5000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
  if (poll) clearInterval(poll)
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>网络设备</h2>
        <p>物理 / 虚拟网卡与网桥设备（br-lan 等）。网桥端口可直接编辑，修改后进入待确认状态，超时自动回滚。</p>
      </div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>

    <div v-if="hasPending" class="pending-banner">
      <span class="dot"></span>
      <div class="pending-text">
        <strong>待确认的网络变更：</strong>{{ pending?.summary }}
        <span class="countdown">剩余 {{ pendingLeft }}s</span>
      </div>
      <div class="pending-actions">
        <button class="primary" :disabled="saving" @click="confirm">确认连通正常</button>
        <button class="danger" :disabled="saving" @click="rollback">回滚</button>
      </div>
    </div>
    <div v-if="message" class="notice ok">{{ message }}</div>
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
            <td>{{ typeLabel[n.type] || n.type }}</td>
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
        <thead><tr><th>名称</th><th>类型</th><th>端口成员</th><th class="ops">操作</th></tr></thead>
        <tbody>
          <tr v-for="b in bridges" :key="b.name" :class="{ editing: editing === b.name }">
            <td class="mono">{{ b.name || '-' }}</td>
            <td>{{ typeLabel[b.type] || b.type || '-' }}</td>
            <td>
              <span v-for="p in b.ports" :key="p" class="chip">{{ p }}</span>
              <span v-if="!b.ports.length" class="muted">无端口</span>
            </td>
            <td class="ops">
              <button
                v-if="b.type === 'bridge'"
                class="link"
                :disabled="saving || hasPending"
                @click="startEdit(b.name, b.ports)"
              >编辑端口</button>
              <span v-else class="muted">-</span>
            </td>
          </tr>
          <tr v-if="!bridges.length"><td colspan="4" class="muted">无网桥设备</td></tr>
        </tbody>
      </table>
    </section>

    <section v-if="editing" class="card form">
      <h3>编辑网桥端口：{{ editing }}</h3>
      <p class="hint">勾选要加入网桥的物理端口。注意：把 WAN 上联口勾进网桥可能导致断网；保存后请在倒计时内确认，超时将自动回滚。</p>
      <div class="ports">
        <label v-for="p in portCandidates" :key="p" class="port-item">
          <input type="checkbox" :checked="editPorts.includes(p)" :disabled="saving" @change="togglePort(p)" />
          <span class="mono">{{ p }}</span>
        </label>
        <span v-if="!portCandidates.length" class="muted">暂无可选物理端口</span>
      </div>
      <div class="actions">
        <button class="primary" :disabled="saving || !editPorts.length" @click="submit">{{ saving ? '应用中...' : '保存并应用' }}</button>
        <button class="ghost" :disabled="saving" @click="cancelEdit">取消</button>
      </div>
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
button.primary { background: var(--brand); }
button.ghost { background: #f1f5f9; color: #334155; }
button.danger { background: var(--danger, #dc2626); }
button.link { background: transparent; color: var(--brand); padding: 2px 6px; }
.ops { text-align: right; white-space: nowrap; }
tr.editing { background: #eff6ff; }
.pending-banner { display: flex; align-items: center; gap: 12px; padding: 10px 14px; background: #fffbeb; border: 1px solid #fde68a; border-radius: 8px; }
.pending-banner .dot { width: 10px; height: 10px; border-radius: 50%; background: #f59e0b; animation: pulse 1.2s infinite; }
@keyframes pulse { 0%,100% { opacity: 1; } 50% { opacity: .35; } }
.pending-text { flex: 1; font-size: 13px; color: #78350f; }
.countdown { margin-left: 10px; font-weight: 700; color: #b45309; }
.pending-actions { display: flex; gap: 8px; }
.notice { padding: 8px 12px; border-radius: 6px; font-size: 13px; }
.notice.ok { background: #f0fdf4; border: 1px solid #bbf7d0; color: #15803d; }
.form h3 { margin: 0; padding: 10px 12px; background: #f8fafc; border-bottom: 1px solid var(--border); font-size: 14px; }
.hint { margin: 0; padding: 8px 14px; font-size: 12px; color: #b45309; background: #fffbeb; border-bottom: 1px solid #fde68a; }
.ports { display: flex; flex-wrap: wrap; gap: 14px; padding: 14px; }
.port-item { display: flex; align-items: center; gap: 6px; font-size: 13px; }
.actions { display: flex; gap: 10px; padding: 0 14px 14px; }
</style>
