<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'
import { useNetworkGuard } from '../useNetworkGuard'
import GuardBanner from '../GuardBanner.vue'

const router = useRouter()
const loading = ref(false)
const live = ref<Record<string, unknown>>({})
const { uci, pending, hasPending, pendingLeft, guardBusy, message, error, loadUci, confirm, rollback } = useNetworkGuard()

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
  for (const d of devices.value) m.set(d.name, d.ports)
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
  ether: '以太网', bridge: '网桥', wireguard: 'WireGuard', tun: '隧道', dummy: '虚拟', other: '其他',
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

function portsOf(v: unknown): string[] {
  if (Array.isArray(v)) return v.map(String).filter(Boolean)
  const s = textValue(v, '')
  return s ? s.split(/\s+/).filter(Boolean) : []
}

// UCI 设备段：可下沉编辑的配置对象
const devices = computed(() => asArray(uci.value.devices).map((it) => {
  const r = asRecord(it)
  return {
    name: textValue(r.name),
    section: textValue(r.section),
    type: textValue(r.type),
    ports: portsOf(r.ports),
    mtu: textValue(r.mtu),
    macaddr: textValue(r.macaddr),
  }
}))

// 被接口引用的设备不允许删除
const usedDevices = computed(() => {
  const s = new Set<string>()
  for (const it of asArray(uci.value.interfaces)) {
    const r = asRecord(it)
    const d = textValue(r.device, '') || textValue(r.ifname, '')
    if (d) s.add(d)
  }
  return s
})

const deleting = ref('')
async function removeDevice(d: { name: string }) {
  if (!d.name || usedDevices.value.has(d.name)) return
  if (!window.confirm(`确认删除设备配置「${d.name}」？将同时移除 UCI 段与内核设备。`)) return
  deleting.value = d.name
  message.value = ''
  error.value = ''
  try {
    const res = await networkApi.deleteDevice(d.name)
    message.value = res.ok ? `设备 ${d.name} 已删除。` : (res.error?.message ?? '删除失败')
    if (res.ok) await load()
  } catch (err) {
    error.value = String(err)
  } finally {
    deleting.value = ''
  }
}

let loadSeq = 0
async function load() {
  const seq = ++loadSeq
  loading.value = true
  try {
    const [liveRes] = await Promise.all([networkApi.interfaces(), loadUci()])
    if (seq !== loadSeq) return
    if (liveRes.ok) live.value = liveRes.data
  } catch (err) {
    if (seq === loadSeq) error.value = String(err)
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

let poll: number | undefined
onMounted(() => {
  void load()
  poll = window.setInterval(() => { void load() }, 5000)
})
onUnmounted(() => { if (poll) window.clearInterval(poll) })
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>网络设备</h2>
        <p>物理 / 虚拟网卡与 UCI 设备配置。点击「配置」进入独立参数设置页；变更需确认连通性，超时自动回滚。</p>
      </div>
      <div class="head-actions">
        <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
        <button class="primary" :disabled="hasPending" @click="router.push('/network/devices/create')">添加设备配置</button>
      </div>
    </header>

    <GuardBanner
      v-if="hasPending"
      :summary="pending?.summary ?? ''"
      :seconds-left="pendingLeft"
      :busy="guardBusy"
      @confirm="confirm"
      @rollback="rollback"
    />
    <div v-if="message" class="notice ok">{{ message }}</div>
    <div v-if="error" class="notice err">{{ error }}</div>

    <section class="card">
      <h3>设备配置（UCI）</h3>
      <table>
        <thead><tr><th>设备名</th><th>类型</th><th>网桥端口</th><th>MTU</th><th>MAC</th><th class="ops">操作</th></tr></thead>
        <tbody>
          <tr v-for="d in devices" :key="d.section || d.name">
            <td class="mono">{{ d.name || '-' }}</td>
            <td>{{ typeLabel[d.type] || d.type || '-' }}</td>
            <td>
              <span v-for="p in d.ports" :key="p" class="chip">{{ p }}</span>
              <span v-if="!d.ports.length" class="muted">-</span>
            </td>
            <td>{{ d.mtu || '-' }}</td>
            <td class="mono small">{{ d.macaddr || '-' }}</td>
            <td class="ops">
              <button class="link" :disabled="guardBusy || hasPending" @click="router.push(`/network/devices/${encodeURIComponent(d.name)}`)">配置</button>
              <button
                v-if="d.name && !usedDevices.has(d.name)"
                class="link danger"
                :disabled="guardBusy || hasPending || deleting === d.name"
                @click="removeDevice(d)"
              >{{ deleting === d.name ? '删除中...' : '删除' }}</button>
              <span v-else-if="usedDevices.has(d.name)" class="muted small" title="仍被接口引用，无法删除">使用中</span>
            </td>
          </tr>
          <tr v-if="!devices.length"><td colspan="6" class="muted">无设备配置段</td></tr>
        </tbody>
      </table>
    </section>

    <section class="card">
      <h3>网卡列表（实时）</h3>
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
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; grid-template-columns: minmax(0, 1fr); }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: #64748b; font-size: 13px; }
.head-actions { display: flex; gap: 8px; }
.head-actions button { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 6px 12px; cursor: pointer; }
.head-actions .primary { background: #0069d6; border-color: #0069d6; color: #fff; }
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 8px; padding: 14px; min-width: 0; }
.card h3 { margin: 0 0 10px; font-size: 15px; }
table { width: 100%; border-collapse: collapse; font-size: 13px; }
th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #f1f5f9; }
th { color: #475569; font-weight: 600; background: #f8fafc; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.muted { color: #94a3b8; }
.chip { display: inline-block; background: #f1f5f9; border-radius: 4px; padding: 2px 8px; margin-right: 6px; font-family: ui-monospace, monospace; font-size: 12px; }
.link { background: none; border: none; color: #0069d6; cursor: pointer; padding: 0; font-size: 13px; }
.link:disabled { color: #94a3b8; cursor: not-allowed; }
.link.danger { color: #b91c1c; margin-left: 10px; }
.ops { white-space: nowrap; }
.state-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; background: #cbd5e1; }
.state-dot.up { background: #22c55e; } .state-dot.down { background: #ef4444; }
.badge { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 12px; background: #e2e8f0; color: #334155; }
.badge.wan { background: #fff7ed; color: #c2410c; }
.badge.lan { background: #eff6ff; color: #1d4ed8; }
.badge.lan-sub { background: #f0fdf4; color: #15803d; }
.notice { border-radius: 8px; padding: 10px 12px; font-size: 13px; }
.notice.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.notice.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
</style>
