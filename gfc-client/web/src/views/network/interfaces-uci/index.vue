<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const message = ref('')
const uci = ref<Record<string, unknown>>({})
const live = ref<Record<string, unknown>>({})
const editing = ref<string>('')
const now = ref(Date.now())

const form = ref({
  proto: '',
  device: '',
  ipaddr: '',
  netmask: '',
  gateway: '',
  metric: null as number | null,
  mtu: null as number | null,
  dns: '',
  pppoeUsername: '',
  pppoePassword: '',
})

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

const rawIfaces = computed(() => asArray(uci.value.interfaces).map(asRecord))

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

const rows = computed<IfaceRow[]>(() => rawIfaces.value.map((r) => {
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

const pending = computed(() => {
  // 注意：不能用 textValue 判空——它对 undefined 返回占位符 "-"（真值），会导致无待确认时横幅常显。
  const raw = uci.value.pending_iface
  if (!raw) return null
  const p = asRecord(raw)
  if (!p.token) return null
  return {
    token: textValue(p.token),
    name: textValue(p.name),
    summary: textValue(p.summary),
    expiresAt: textValue(p.expires_at),
    secondsLeft: Number(p.seconds_left) || 0,
  }
})

const pendingLeft = computed(() => {
  if (!pending.value) return 0
  const exp = new Date(pending.value.expiresAt).getTime()
  const left = Math.floor((exp - now.value) / 1000)
  return left > 0 ? left : 0
})

const hasPending = computed(() => pending.value !== null)

let loadSeq = 0
async function load() {
  const seq = ++loadSeq
  loading.value = true
  try {
    const [uciRes, liveRes] = await Promise.all([networkApi.uci(), networkApi.interfaces()])
    // 丢弃过期响应：避免轮询与保存后的加载乱序覆盖（旧数据无 pending 会冲掉横幅）。
    if (seq !== loadSeq) return
    if (uciRes.ok) uci.value = uciRes.data
    if (liveRes.ok) live.value = liveRes.data
  } catch (err) {
    if (seq === loadSeq) error.value = String(err)
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function dnsText(v: unknown): string {
  if (Array.isArray(v)) return v.map(String).filter(Boolean).join(', ')
  const s = textValue(v)
  return s === '-' ? '' : s
}

function dnsList(s: string): string[] {
  return s.split(/[,，\s]+/).map((x) => x.trim()).filter(Boolean)
}

function startEdit(name: string) {
  const raw = rawIfaces.value.find((r) => textValue(r.name) === name)
  if (!raw) return
  editing.value = name
  form.value = {
    proto: textValue(raw.proto),
    device: textValue(raw.device) || textValue(raw.ifname),
    ipaddr: textValue(raw.ipaddr),
    netmask: textValue(raw.netmask),
    gateway: textValue(raw.gateway),
    metric: raw.metric == null ? null : Number(raw.metric),
    mtu: raw.mtu == null ? null : Number(raw.mtu),
    dns: dnsText(raw.dns),
    pppoeUsername: textValue(raw.pppoe_username) === '-' ? '' : textValue(raw.pppoe_username),
    pppoePassword: '',
  }
  message.value = ''
  error.value = ''
}

function cancelEdit() {
  editing.value = ''
}

async function submit() {
  if (!editing.value) return
  const payload: Record<string, unknown> = {
    name: editing.value,
    proto: form.value.proto,
    device: form.value.device,
    ipaddr: form.value.ipaddr,
    netmask: form.value.netmask,
    gateway: form.value.gateway,
    dns: dnsList(form.value.dns),
    confirm_timeout_sec: 90,
  }
  if (form.value.metric != null) payload.metric = form.value.metric
  if (form.value.mtu != null) payload.mtu = form.value.mtu
  if (form.value.proto === 'pppoe' || form.value.pppoeUsername) {
    payload.pppoe_username = form.value.pppoeUsername
    // 留空表示保持原密码不变
    if (form.value.pppoePassword) payload.pppoe_password = form.value.pppoePassword
  }
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    const res = await networkApi.updateIface(payload)
    if (res.ok) {
      message.value = '接口配置已应用，请在倒计时内确认连通性；超时将自动回滚。'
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
    message.value = res.ok ? '接口变更已确认。' : (res.error?.message ?? '确认失败')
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
        <h2>网络接口</h2>
        <p>OpenWrt UCI 三层接口（L3）。修改后进入待确认状态：请确认设备仍可访问，否则超时自动回滚。</p>
      </div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>

    <div v-if="hasPending" class="pending-banner">
      <span class="dot"></span>
      <div class="pending-text">
        <strong>待确认的接口变更：</strong>{{ pending?.summary }}
        <span class="countdown">剩余 {{ pendingLeft }}s</span>
      </div>
      <div class="pending-actions">
        <button class="primary" :disabled="saving" @click="confirm">确认连通正常</button>
        <button class="danger" :disabled="saving" @click="rollback">回滚</button>
      </div>
    </div>
    <div v-if="message" class="notice ok">{{ message }}</div>
    <div v-if="error" class="notice err">{{ error }}</div>

    <section class="card">
      <table>
        <thead>
          <tr><th>接口</th><th>协议</th><th>绑定设备</th><th>状态</th><th>IP 地址</th><th>掩码</th><th>网关</th><th>metric</th><th class="ops">操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.name" :class="{ editing: editing === row.name }">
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
            <td class="ops">
              <button v-if="row.name !== 'loopback'" class="link" :disabled="saving || hasPending" @click="startEdit(row.name)">编辑</button>
              <span v-else class="muted">-</span>
            </td>
          </tr>
          <tr v-if="!rows.length"><td colspan="9" class="muted">暂无接口数据</td></tr>
        </tbody>
      </table>
    </section>

    <section v-if="editing" class="card form">
      <h3>编辑接口：{{ editing }}</h3>
      <p class="hint">保存后会立即写入 UCI 并重载接口。请在倒计时内确认设备仍可访问，超时将自动回滚。</p>
      <div class="grid">
        <label>协议
          <select v-model="form.proto" :disabled="saving">
            <option value="">保持不变</option>
            <option value="dhcp">dhcp</option>
            <option value="static">static</option>
            <option value="pppoe">pppoe</option>
            <option value="dhcpv6">dhcpv6</option>
            <option value="none">none</option>
          </select>
        </label>
        <label>绑定设备
          <input v-model="form.device" placeholder="如 eth0 / br-lan" :disabled="saving" />
        </label>
        <label>IP 地址
          <input v-model="form.ipaddr" placeholder="static 时必填" :disabled="saving" />
        </label>
        <label>掩码
          <input v-model="form.netmask" placeholder="255.255.255.0" :disabled="saving" />
        </label>
        <label>网关
          <input v-model="form.gateway" placeholder="可选" :disabled="saving" />
        </label>
        <label>Metric
          <input v-model.number="form.metric" type="number" min="0" :disabled="saving" />
        </label>
        <label>MTU
          <input v-model.number="form.mtu" type="number" min="576" max="9000" :disabled="saving" />
        </label>
        <label>DNS 服务器
          <input v-model="form.dns" placeholder="多个用逗号分隔，如 223.5.5.5, 1.1.1.1" :disabled="saving" />
        </label>
        <template v-if="form.proto === 'pppoe'">
          <label>PPPoE 用户名
            <input v-model="form.pppoeUsername" autocomplete="off" :disabled="saving" />
          </label>
          <label>PPPoE 密码
            <input v-model="form.pppoePassword" type="password" autocomplete="new-password" placeholder="留空表示不修改" :disabled="saving" />
          </label>
        </template>
      </div>
      <div class="actions">
        <button class="primary" :disabled="saving" @click="submit">{{ saving ? '应用中...' : '保存并应用' }}</button>
        <button class="ghost" :disabled="saving" @click="cancelEdit">取消</button>
      </div>
    </section>

    <p class="tip">注意：修改 WAN 接口可能导致远程连接中断。若无法确认，倒计时结束后会自动恢复到变更前的配置。</p>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
button { border: 0; border-radius: 6px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
button.primary { color: #fff; background: var(--brand, #2563eb); }
button.ghost { background: #f1f5f9; color: #334155; }
button.danger { color: #fff; background: var(--danger, #dc2626); }
button.link { background: transparent; color: var(--brand, #2563eb); padding: 2px 6px; }
button:disabled { opacity: .5; cursor: not-allowed; }
.card { background: var(--panel, #fff); border: 1px solid var(--border, #e2e8f0); border-radius: 8px; overflow: auto; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 10px; border-bottom: 1px solid var(--border, #e2e8f0); text-align: left; font-size: 13px; }
th { color: var(--muted, #64748b); font-weight: 600; background: #fafbfc; }
tr.editing { background: #eff6ff; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.muted { color: var(--muted, #64748b); }
.ops { text-align: right; white-space: nowrap; }
.state-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; vertical-align: middle; }
.state-dot.up { background: #16a34a; }
.state-dot.down { background: #9ca3af; }
.proto { font-size: 11px; padding: 2px 8px; border-radius: 5px; background: #e5e7eb; color: #334155; }
.proto.dhcp { background: #dbeafe; color: #1d4ed8; }
.proto.static { background: #dcfce7; color: #15803d; }
.proto.pppoe { background: #fef3c7; color: #b45309; }
.proto.dhcpv6 { background: #ede9fe; color: #6d28d9; }

.pending-banner { display: flex; align-items: center; gap: 12px; padding: 10px 14px; background: #fffbeb; border: 1px solid #fde68a; border-radius: 8px; }
.pending-banner .dot { width: 10px; height: 10px; border-radius: 50%; background: #f59e0b; animation: pulse 1.2s infinite; }
@keyframes pulse { 0%,100% { opacity: 1; } 50% { opacity: .35; } }
.pending-text { flex: 1; font-size: 13px; color: #78350f; }
.countdown { margin-left: 10px; font-weight: 700; color: #b45309; }
.pending-actions { display: flex; gap: 8px; }

.form h3 { margin: 0; padding: 10px 14px; border-bottom: 1px solid var(--border, #e2e8f0); font-size: 14px; background: #f8fafc; }
.hint { margin: 0; padding: 8px 14px; font-size: 12px; color: #b45309; background: #fffbeb; border-bottom: 1px solid #fde68a; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 14px; padding: 14px; }
label { display: grid; gap: 5px; color: #334155; font-size: 13px; }
input, select { border: 1px solid var(--border, #e2e8f0); border-radius: 6px; padding: 7px 9px; background: #fff; font-size: 13px; }
.actions { display: flex; gap: 10px; padding: 0 14px 14px; }
.notice { padding: 8px 12px; border-radius: 6px; font-size: 13px; }
.notice.ok { background: #f0fdf4; border: 1px solid #bbf7d0; color: #15803d; }
.notice.err { background: #fef2f2; border: 1px solid #fecaca; color: #dc2626; }
.tip { font-size: 12px; color: var(--muted, #64748b); margin: 0; }
</style>
