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
const deleting = ref('')
const { uci, pending, hasPending, pendingLeft, guardBusy, message, error, loadUci, confirm, rollback } = useNetworkGuard()

const rawIfaces = computed(() => asArray(uci.value.interfaces).map(asRecord))

const liveMap = computed(() => {
  const m = new Map<string, Record<string, unknown>>()
  for (const it of asArray(live.value.interfaces)) {
    const r = asRecord(it)
    m.set(textValue(r.name) || textValue(r.interface), r)
  }
  return m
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
  addrs: string[]
  mac: string
  mtu: string
}

const rows = computed<IfaceRow[]>(() => rawIfaces.value.map((r) => {
  const device = textValue(r.device) || textValue(r.ifname)
  const lv = liveMap.value.get(device) || liveMap.value.get(textValue(r.name)) || {}
  return {
    name: textValue(r.name),
    proto: textValue(r.proto),
    device,
    ipaddr: textValue(r.ipaddr),
    netmask: textValue(r.netmask),
    gateway: textValue(r.gateway),
    metric: textValue(r.metric),
    up: Boolean(lv.up),
    addrs: asArray(lv.addresses).map(String).filter(Boolean),
    mac: textValue(lv.mac) || textValue(lv.hwaddr),
    mtu: textValue(lv.mtu),
  }
}))

const protoLabel: Record<string, string> = {
  dhcp: 'DHCP 客户端', static: '静态地址', pppoe: 'PPPoE', dhcpv6: 'DHCPv6 客户端', none: '无协议',
}

// —— LAN 行内联的 DHCP 服务（合并原 网络→DHCP 服务 页）——
const dhcpOpen = ref(false)
const dhcpLoading = ref(false)
const dhcpSaving = ref(false)
const dhcpMsg = ref('')
const dhcpErr = ref('')
const dhcpForm = ref({
  enabled: true,
  gateway: '192.168.68.1',
  start: '192.168.68.100',
  end: '192.168.68.199',
  leaseTime: '12h',
  dns: '192.168.68.1',
  domain: 'lan',
})

async function loadDhcp() {
  dhcpLoading.value = true
  dhcpErr.value = ''
  try {
    const res = await networkApi.dhcp()
    if (res.ok) {
      const d = res.data
      dhcpForm.value.enabled = Boolean(d.enabled ?? dhcpForm.value.enabled)
      dhcpForm.value.gateway = textValue(d.gateway, dhcpForm.value.gateway)
      dhcpForm.value.start = textValue(d.start, dhcpForm.value.start)
      dhcpForm.value.end = textValue(d.end, dhcpForm.value.end)
      dhcpForm.value.leaseTime = textValue(d.leaseTime || d.lease_time, dhcpForm.value.leaseTime)
      dhcpForm.value.dns = textValue(d.dns, dhcpForm.value.dns)
      dhcpForm.value.domain = textValue(d.domain, dhcpForm.value.domain)
    }
  } catch (err) {
    dhcpErr.value = String(err)
  } finally {
    dhcpLoading.value = false
  }
}

async function saveDhcp() {
  dhcpSaving.value = true
  dhcpMsg.value = ''
  dhcpErr.value = ''
  try {
    const res = await networkApi.updateDhcp({ ...dhcpForm.value, lease_time: dhcpForm.value.leaseTime })
    dhcpMsg.value = res.ok ? 'DHCP 配置已保存并应用。' : (res.error?.message ?? '保存失败')
    if (res.ok) await loadDhcp()
  } catch (err) {
    dhcpErr.value = String(err)
  } finally {
    dhcpSaving.value = false
  }
}

function toggleDhcpOpen() {
  dhcpOpen.value = !dhcpOpen.value
  if (dhcpOpen.value) void loadDhcp()
}

let loadSeq = 0
async function load() {
  const seq = ++loadSeq
  loading.value = true
  try {
    const [, liveRes] = await Promise.all([loadUci(), networkApi.interfaces()])
    if (seq !== loadSeq) return
    if (liveRes.ok) live.value = liveRes.data
  } catch (err) {
    if (seq === loadSeq) error.value = String(err)
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function openEdit(name: string) {
  router.push(`/network/interfaces-uci/${encodeURIComponent(name)}`)
}

async function removeIface(name: string) {
  if (!window.confirm(`确认删除接口 ${name}？删除后需确认连通性，超时自动回滚。`)) return
  deleting.value = name
  error.value = ''
  try {
    const res = await networkApi.deleteIface(name)
    if (res.ok) {
      message.value = '接口已删除，请在倒计时内确认；超时将自动恢复。'
      await load()
    } else {
      error.value = res.error?.message ?? '删除失败'
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    deleting.value = ''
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
        <h2>网络接口</h2>
        <p>OpenWrt UCI 三层接口（L3）。点击「编辑」进入独立配置页；所有变更需确认连通性，超时自动回滚。LAN 接口可在此直接配置 DHCP 服务。</p>
      </div>
      <div class="head-actions">
        <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
        <button class="primary" :disabled="hasPending" @click="router.push('/network/interfaces-uci/create')">添加新接口</button>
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
      <table>
        <thead>
          <tr>
            <th>接口</th>
            <th>协议</th>
            <th>绑定设备</th>
            <th>IPv4 地址</th>
            <th>网关</th>
            <th>运行地址</th>
            <th>状态</th>
            <th>MAC / MTU</th>
            <th class="ops">操作</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="r in rows" :key="r.name">
            <tr>
              <td class="mono name">
                <strong>{{ r.name }}</strong>
                <button v-if="r.name === 'lan'" class="chev" :class="{ open: dhcpOpen }" @click="toggleDhcpOpen" :title="dhcpOpen ? '收起 DHCP' : '展开 DHCP 服务'">▾</button>
              </td>
              <td><span class="proto">{{ protoLabel[r.proto] || r.proto || '-' }}</span></td>
              <td class="mono">{{ r.device || '-' }}</td>
              <td class="mono">{{ r.ipaddr || '-' }}<span v-if="r.netmask"> / {{ r.netmask }}</span></td>
              <td class="mono">{{ r.gateway || '-' }}</td>
              <td class="mono addrs">
                <div v-for="a in r.addrs" :key="a">{{ a }}</div>
                <span v-if="!r.addrs.length">-</span>
              </td>
              <td><span class="state" :class="r.up ? 'up' : 'down'"><i></i>{{ r.up ? '已连接' : '未连接' }}</span></td>
              <td class="mono small">{{ r.mac || '-' }}<br />MTU {{ r.mtu || '-' }}</td>
              <td class="ops">
                <button v-if="r.name !== 'loopback'" class="link" :disabled="guardBusy || hasPending" @click="openEdit(r.name)">编辑</button>
                <button
                  v-if="r.name !== 'loopback' && r.name !== 'lan'"
                  class="link danger"
                  :disabled="guardBusy || hasPending || deleting === r.name"
                  @click="removeIface(r.name)"
                >{{ deleting === r.name ? '删除中...' : '删除' }}</button>
                <span v-if="r.name === 'loopback'" class="muted">系统</span>
              </td>
            </tr>
            <tr v-if="r.name === 'lan' && dhcpOpen" class="dhcp-row">
              <td colspan="9">
                <div class="dhcp-panel">
                  <div class="dhcp-head">
                    <strong>DHCP 服务（LAN）</strong>
                    <label class="switch">
                      <input v-model="dhcpForm.enabled" type="checkbox" :disabled="dhcpSaving" />
                      <span>{{ dhcpForm.enabled ? '已启用' : '已停用' }}</span>
                    </label>
                    <span class="muted">开启后为本接口下发地址池、网关、DNS 与租约；保存即写入 UCI 并应用。</span>
                  </div>
                  <div v-if="dhcpMsg" class="mini ok">{{ dhcpMsg }}</div>
                  <div v-if="dhcpErr" class="mini err">{{ dhcpErr }}</div>
                  <div class="form-grid" v-if="dhcpForm.enabled">
                    <label>网关地址<input v-model="dhcpForm.gateway" :disabled="dhcpSaving" /></label>
                    <label>地址池起始<input v-model="dhcpForm.start" :disabled="dhcpSaving" /></label>
                    <label>地址池结束<input v-model="dhcpForm.end" :disabled="dhcpSaving" /></label>
                    <label>DNS 服务器<input v-model="dhcpForm.dns" :disabled="dhcpSaving" /></label>
                    <label>租约时间<input v-model="dhcpForm.leaseTime" placeholder="12h" :disabled="dhcpSaving" /></label>
                    <label>本地域<input v-model="dhcpForm.domain" placeholder="lan" :disabled="dhcpSaving" /></label>
                  </div>
                  <div class="actions">
                    <button class="primary" :disabled="dhcpSaving" @click="saveDhcp">{{ dhcpSaving ? '保存中...' : '保存 DHCP 配置' }}</button>
                    <button class="ghost" :disabled="dhcpLoading" @click="loadDhcp">{{ dhcpLoading ? '刷新中...' : '重新读取' }}</button>
                  </div>
                </div>
              </td>
            </tr>
          </template>
          <tr v-if="!rows.length"><td colspan="9" class="empty">暂无接口数据</td></tr>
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
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; overflow: auto; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 10px 12px; border-bottom: 1px solid #f1f5f9; text-align: left; font-size: 13px; vertical-align: top; }
th { color: #64748b; font-weight: 600; background: #f8fafc; white-space: nowrap; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; color: #475569; }
.name { white-space: nowrap; }
.name strong { font-size: 14px; }
.chev { background: none; border: none; color: #94a3b8; cursor: pointer; font-size: 12px; margin-left: 4px; transition: transform .15s; }
.chev.open { transform: rotate(180deg); }
.proto { font-size: 12px; color: #475569; background: #f1f5f9; padding: 2px 8px; border-radius: 999px; white-space: nowrap; }
.addrs { max-width: 200px; }
.state { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; white-space: nowrap; }
.state i { width: 8px; height: 8px; border-radius: 50%; background: #cbd5e1; }
.state.up { color: #15803d; } .state.up i { background: #22c55e; }
.state.down { color: #b91c1c; } .state.down i { background: #ef4444; }
.ops { text-align: right; white-space: nowrap; }
.empty { text-align: center; color: #94a3b8; padding: 24px; }
.link { background: none; border: none; color: #0069d6; cursor: pointer; padding: 0 4px; font-size: 13px; }
.link.danger { color: #b91c1c; }
.link:disabled { color: #94a3b8; cursor: not-allowed; }
.muted { color: #94a3b8; font-size: 12px; }
.notice { border-radius: 8px; padding: 10px 12px; font-size: 13px; }
.notice.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.notice.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }

/* DHCP 内联面板 */
.dhcp-row td { background: #f8fafc; padding: 0; }
.dhcp-panel { padding: 14px 16px; display: grid; gap: 10px; }
.dhcp-head { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; }
.dhcp-head strong { font-size: 14px; color: #334155; }
.switch { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: #475569; cursor: pointer; }
.switch input { cursor: pointer; }
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px; }
.form-grid label { display: grid; gap: 5px; font-size: 12px; color: #475569; }
.form-grid input { border: 1px solid #cbd5e1; border-radius: 6px; padding: 7px 9px; font-size: 13px; }
.actions { display: flex; gap: 10px; }
.actions .primary { background: #0069d6; color: #fff; border: none; border-radius: 6px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.actions .ghost { background: #fff; border: 1px solid #cbd5e1; border-radius: 6px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.actions button:disabled { opacity: .55; cursor: not-allowed; }
.mini { padding: 6px 10px; border-radius: 6px; font-size: 12px; }
.mini.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.mini.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
</style>
