<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import JsonBlock from '@/components/common/JsonBlock.vue'
import StatCard from '@/components/common/StatCard.vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'
import { bridgeMembers, networkLan, networkWan } from '../shared'

const loading = ref(false)
const error = ref('')
const summary = ref<Record<string, unknown>>({})
const interfaces = ref<Record<string, unknown>>({})
const bridge = ref<Record<string, unknown>>({})
const routing = ref<Record<string, unknown>>({})

const names = computed(() => asArray(interfaces.value.interfaces).map((it) => {
  const r = asRecord(it)
  return textValue(r.name) || textValue(r.interface) || textValue(r.ifname)
}))

const ifaceRows = computed(() => asArray(interfaces.value.interfaces).map((it) => {
  const r = asRecord(it)
  const name = textValue(r.name) || textValue(r.interface) || textValue(r.ifname)
  const addrs = asArray(r.addresses).map(String).filter(Boolean)
  return {
    name,
    type: textValue(r.type),
    state: textValue(r.state),
    up: Boolean(r.up),
    mac: textValue(r.mac) || textValue(r.hwaddr),
    addresses: addrs,
  }
}))

const defaults = computed(() => asRecord(routing.value.defaults))
const defaultRows = computed(() => Object.entries(defaults.value).map(([fam, val]) => {
  const r = asRecord(val)
  return {
    family: fam,
    gateway: textValue(r.gateway),
    dev: textValue(r.dev),
    metric: r.metric,
    src: textValue(r.src),
  }
}))
const groups = computed(() => asRecord(routing.value.groups))
const totalRoutes = computed(() => Number(routing.value.total) || 0)

const GROUP_DEFS = [
  { key: 'static', label: '静态路由', color: 'blue' },
  { key: 'connected', label: '直联路由', color: 'green' },
  { key: 'dhcp', label: 'DHCP 路由', color: 'cyan' },
  { key: 'vpn', label: 'VPN / 隧道', color: 'purple' },
  { key: 'other', label: '其他', color: 'gray' },
]
const groupList = computed(() => GROUP_DEFS.map((d) => ({
  ...d,
  entries: asArray(groups.value[d.key]).map((it) => {
    const r = asRecord(it)
    return {
      dst: textValue(r.dst),
      type: textValue(r.type),
      gateway: textValue(r.gateway),
      dev: textValue(r.dev),
      metric: r.metric,
      protocol: textValue(r.protocol),
      family: textValue(r.family),
      src: textValue(r.src),
    }
  }),
})))

function familyTag(f: string) {
  return f === 'ipv6' ? 'v6' : 'v4'
}

async function load(silent = false) {
  if (!silent) loading.value = true
  error.value = ''
  try {
    const [summaryRes, interfacesRes, bridgeRes, routingRes] = await Promise.all([
      networkApi.summary(),
      networkApi.interfaces(),
      networkApi.bridge(),
      networkApi.routingTable(),
    ])
    if (summaryRes.ok) summary.value = summaryRes.data
    if (interfacesRes.ok) interfaces.value = interfacesRes.data
    if (bridgeRes.ok) bridge.value = bridgeRes.data
    if (routingRes.ok) routing.value = routingRes.data
  } catch (err) {
    error.value = String(err)
  } finally {
    if (!silent) loading.value = false
  }
}

// 模式 / IP 在向导或接口页变更后，本页静默轮询同步显示
let poll: number | undefined
onMounted(() => {
  void load()
  poll = window.setInterval(() => { void load(true) }, 10000)
})
onUnmounted(() => { if (poll) window.clearInterval(poll) })
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>网络总览</h2>
        <p>展示当前 WAN/LAN、接口、桥接与内核路由表（实时 `ip route`）。</p>
      </div>
      <button :disabled="loading" @click="load()">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>
    <div v-if="error" class="error">{{ error }}</div>
    <div class="cards">
      <StatCard label="WAN 接口" :value="networkWan(summary)" />
      <StatCard label="LAN 接口" :value="networkLan(summary)" />
      <StatCard label="桥名称" :value="textValue(bridge.bridgeName || bridge.bridge_name || bridge.name)" />
      <StatCard label="LAN 地址" :value="textValue(bridge.lanAddress || bridge.lan_address)" />
      <StatCard label="DHCP" :value="textValue(bridge.dhcpEnabled ?? bridge.dhcp_enabled)" />
      <StatCard label="接口数量" :value="String(names.length)" />
      <StatCard label="路由条目" :value="String(totalRoutes)" />
    </div>

    <div class="layout-grid">
      <section class="card">
        <h3>接口列表</h3>
        <table class="iface-table">
          <thead>
            <tr><th>接口</th><th>类型</th><th>状态</th><th>MAC</th><th>IP 地址</th><th>角色</th></tr>
          </thead>
          <tbody>
            <tr v-for="row in ifaceRows" :key="row.name">
              <td class="mono">{{ row.name }}</td>
              <td>{{ row.type }}</td>
              <td><span class="state-dot" :class="row.up ? 'up' : 'down'"></span>{{ row.state }}</td>
              <td class="mono small">{{ row.mac || '-' }}</td>
              <td class="mono small">
                <div v-for="a in row.addresses" :key="a">{{ a }}</div>
                <span v-if="!row.addresses.length" class="muted">-</span>
              </td>
              <td>
                <span v-if="row.name === networkWan(summary)" class="badge wan">WAN</span>
                <span v-else-if="bridgeMembers(bridge).includes(row.name)" class="badge lan">LAN</span>
                <span v-else class="badge">未分配</span>
              </td>
            </tr>
            <tr v-if="!ifaceRows.length"><td colspan="6" class="muted">暂无接口数据</td></tr>
          </tbody>
        </table>
      </section>
      <section class="card">
        <h3>桥接成员</h3>
        <div class="chips">
          <span v-for="item in bridgeMembers(bridge)" :key="item">{{ item }}</span>
          <em v-if="!bridgeMembers(bridge).length">暂无成员</em>
        </div>
      </section>
    </div>

    <!-- 默认路由 -->
    <section class="card">
      <h3>默认路由</h3>
      <div class="default-grid">
        <div v-for="r in defaultRows" :key="r.family" class="default-row">
          <span class="fam" :class="r.family">{{ familyTag(r.family) }}</span>
          <span class="mono">{{ r.gateway ? 'via ' + r.gateway : '无下一跳' }}</span>
          <span class="mono">dev {{ r.dev }}</span>
          <span class="muted">metric {{ r.metric }}</span>
          <span class="muted">src {{ r.src || '-' }}</span>
        </div>
        <em v-if="!defaultRows.length" class="muted">无默认路由</em>
      </div>
    </section>

    <!-- 分组路由表 -->
    <section class="card">
      <h3>路由表（按来源分组）</h3>
      <div class="route-groups">
        <div v-for="g in groupList" :key="g.key" class="route-group" :class="'g-' + g.color">
          <div class="rg-head"><strong>{{ g.label }}</strong><span class="count">{{ g.entries.length }}</span></div>
          <table v-if="g.entries.length" class="route-table">
            <thead><tr><th>目标</th><th>下一跳</th><th>设备</th><th>metric</th><th>协议</th><th>族</th></tr></thead>
            <tbody>
              <tr v-for="(e, i) in g.entries" :key="g.key + '-' + i">
                <td class="mono">
                  {{ e.dst }}<span v-if="e.type" class="type-tag">{{ e.type }}</span>
                </td>
                <td class="mono">{{ e.gateway || '-' }}</td>
                <td class="mono">{{ e.dev }}</td>
                <td>{{ e.metric }}</td>
                <td>{{ e.protocol }}</td>
                <td><span class="fam" :class="e.family">{{ familyTag(e.family) }}</span></td>
              </tr>
            </tbody>
          </table>
          <em v-else class="muted empty">无</em>
        </div>
      </div>
    </section>

    <div class="grid">
      <JsonBlock title="网络状态 /network" :data="summary" />
      <JsonBlock title="桥接配置 /network/bridge" :data="bridge" />
    </div>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
button { border: 0; border-radius: 8px; padding: 8px 12px; color: #fff; background: var(--brand); cursor: pointer; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); gap: 12px; }
.cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 10px; }
.layout-grid { display: grid; grid-template-columns: minmax(360px, 1.4fr) minmax(220px, .6fr); gap: 12px; }
.card { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: auto; }
.card h3 { margin: 0; padding: 10px 12px; background: #f8fafc; border-bottom: 1px solid var(--border); font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 7px 10px; border-bottom: 1px solid var(--border); text-align: left; font-size: 13px; }
th { color: var(--muted); font-weight: 600; background: #fafbfc; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 12px; }
.muted { color: var(--muted); }
.state-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; vertical-align: middle; }
.state-dot.up { background: #16a34a; }
.state-dot.down { background: #9ca3af; }
.badge, .chips span { display: inline-flex; border-radius: 999px; padding: 2px 8px; background: #e5e7eb; color: #334155; font-size: 12px; }
.badge.wan { background: #dbeafe; color: #1d4ed8; }
.badge.lan { background: #dcfce7; color: #15803d; }
.chips { padding: 12px; display: flex; flex-wrap: wrap; gap: 8px; }
em { color: var(--muted); }
.error { color: var(--danger); }

.default-grid { display: grid; gap: 8px; padding: 12px; }
.default-row { display: flex; flex-wrap: wrap; gap: 14px; align-items: center; font-size: 13px; }
.fam { font-size: 11px; font-weight: 700; padding: 2px 7px; border-radius: 5px; color: #fff; background: #475569; }
.fam.ipv6 { background: #7c3aed; }

.route-groups { display: grid; grid-template-columns: repeat(auto-fit, minmax(320px, 1fr)); gap: 12px; padding: 12px; }
.route-group { border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.rg-head { display: flex; justify-content: space-between; align-items: center; padding: 8px 12px; font-size: 13px; background: #f8fafc; border-bottom: 1px solid var(--border); }
.rg-head .count { font-size: 11px; color: var(--muted); background: #e5e7eb; border-radius: 999px; padding: 1px 8px; }
.route-group.g-blue { border-left: 3px solid #2563eb; }
.route-group.g-green { border-left: 3px solid #16a34a; }
.route-group.g-cyan { border-left: 3px solid #0891b2; }
.route-group.g-purple { border-left: 3px solid #7c3aed; }
.route-group.g-gray { border-left: 3px solid #9ca3af; }
.route-table { font-size: 12px; }
.route-table th, .route-table td { padding: 5px 8px; }
.type-tag { margin-left: 6px; font-size: 10px; background: #fee2e2; color: #b91c1c; padding: 1px 5px; border-radius: 4px; }
.empty { display: block; padding: 10px 12px; font-size: 12px; }
@media (max-width: 860px) { .layout-grid { grid-template-columns: 1fr; } }
</style>
