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

interface IfaceCard {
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
  mac: string
  mtu: string
}

const cards = computed<IfaceCard[]>(() => rawIfaces.value.map((r) => {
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
    state: textValue(lv.state),
    addrs: asArray(lv.addresses).map(String).filter(Boolean),
    mac: textValue(lv.mac) || textValue(lv.hwaddr),
    mtu: textValue(lv.mtu),
  }
}))

const protoLabel: Record<string, string> = {
  dhcp: 'DHCP 客户端', static: '静态地址', pppoe: 'PPPoE', dhcpv6: 'DHCPv6 客户端', none: '无协议',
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
        <p>OpenWrt UCI 三层接口（L3）。点击「编辑」进入独立配置页；所有变更需确认连通性，超时自动回滚。</p>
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

    <div class="cards">
      <article v-for="c in cards" :key="c.name" class="iface-card">
        <header class="iface-head">
          <div>
            <h3 class="mono">{{ c.name }}</h3>
            <span class="proto">{{ protoLabel[c.proto] || c.proto || '-' }}</span>
          </div>
          <span class="state" :class="c.up ? 'up' : 'down'">
            <i></i>{{ c.up ? '已连接' : '未连接' }}
          </span>
        </header>

        <dl class="kv">
          <div><dt>绑定设备</dt><dd class="mono">{{ c.device || '-' }}</dd></div>
          <div><dt>IPv4</dt><dd class="mono">{{ c.ipaddr || '-' }}<span v-if="c.netmask"> / {{ c.netmask }}</span></dd></div>
          <div><dt>网关</dt><dd class="mono">{{ c.gateway || '-' }}</dd></div>
          <div><dt>运行地址</dt>
            <dd class="mono">
              <div v-for="a in c.addrs" :key="a">{{ a }}</div>
              <span v-if="!c.addrs.length">-</span>
            </dd>
          </div>
          <div><dt>MAC</dt><dd class="mono small">{{ c.mac || '-' }}</dd></div>
          <div><dt>MTU / Metric</dt><dd>{{ c.mtu || '-' }} / {{ c.metric || '-' }}</dd></div>
        </dl>

        <footer class="ops">
          <button v-if="c.name !== 'loopback'" class="link" :disabled="guardBusy || hasPending" @click="openEdit(c.name)">编辑</button>
          <button
            v-if="c.name !== 'loopback' && c.name !== 'lan'"
            class="link danger"
            :disabled="guardBusy || hasPending || deleting === c.name"
            @click="removeIface(c.name)"
          >{{ deleting === c.name ? '删除中...' : '删除' }}</button>
          <span v-if="c.name === 'loopback'" class="muted">系统接口不可编辑</span>
        </footer>
      </article>
      <div v-if="!cards.length" class="muted">暂无接口数据</div>
    </div>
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
.cards { display: grid; gap: 14px; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); }
.iface-card { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; padding: 14px; display: grid; gap: 12px; }
.iface-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 8px; }
.iface-head h3 { margin: 0 0 4px; font-size: 16px; }
.proto { font-size: 12px; color: #475569; background: #f1f5f9; padding: 2px 8px; border-radius: 999px; }
.state { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; }
.state i { width: 8px; height: 8px; border-radius: 50%; background: #cbd5e1; }
.state.up { color: #15803d; } .state.up i { background: #22c55e; }
.state.down { color: #b91c1c; } .state.down i { background: #ef4444; }
.kv { margin: 0; display: grid; gap: 6px; }
.kv > div { display: flex; gap: 10px; font-size: 13px; }
.kv dt { width: 78px; flex: none; color: #64748b; }
.kv dd { margin: 0; word-break: break-all; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.ops { display: flex; gap: 12px; border-top: 1px solid #f1f5f9; padding-top: 10px; }
.link { background: none; border: none; color: #0069d6; cursor: pointer; padding: 0; font-size: 13px; }
.link.danger { color: #b91c1c; }
.link:disabled { color: #94a3b8; cursor: not-allowed; }
.muted { color: #94a3b8; font-size: 13px; }
.notice { border-radius: 8px; padding: 10px 12px; font-size: 13px; }
.notice.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.notice.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
</style>
