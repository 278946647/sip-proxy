<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import DataTable from '@/components/common/DataTable.vue'
import StatCard from '@/components/common/StatCard.vue'
import { overviewApi } from '@/api/overview'
import { asRecord, asArray, textValue } from '@/utils/data'

const loading = ref(false)
const error = ref('')
const status = ref<Record<string, unknown>>({})
const health = ref<Record<string, unknown>>({})
let timer: ReturnType<typeof setInterval> | null = null

onMounted(() => { load(); timer = setInterval(load, 5000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer) })

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [s, h] = await Promise.all([overviewApi.status(), overviewApi.health()])
    if (s.ok) status.value = s.data
    if (h.ok) health.value = h.data
  } catch (err) { error.value = String(err) }
  finally { loading.value = false }
}

const device = computed(() => asRecord(status.value.device))
const system = computed(() => asRecord(status.value.system))
const network = computed(() => asRecord(status.value.network))
const tun = computed(() => asRecord(status.value.tun))
const dns = computed(() => asRecord(status.value.dns))

const ifaceRows = computed(() => {
  const ifaces = asArray(network.value.interfaces)
  return ifaces.map(iface => {
    // 兼容：后端旧版返回字符串数组（仅名称），新版返回对象数组
    if (typeof iface === 'string') {
      return { name: iface, mac: '-', state: '-', ipv4: '-' }
    }
    const r = asRecord(iface)
    const addrs = asArray(r.addresses || r.addrs).map(a => textValue(a)).join(', ')
    return {
      name: textValue(r.name || r.interface || r.ifname, '-'),
      mac: textValue(r.mac || r.hwaddr || r.hardware_addr, '-'),
      state: textValue(r.state || r.operstate || r.status, '-'),
      ipv4: addrs || '-',
    }
  })
})

const serviceRows = computed(() => Object.entries(health.value).map(([name, v]) => {
  const r = asRecord(v)
  return {
    name,
    active: textValue(r.active),
    sub: textValue(r.sub),
    error: textValue(r.error),
  }
}))
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>设备状态</h2>
        <p>主机、系统、接口、服务的实时运行详情</p>
      </div>
      <span v-if="loading" class="hint">刷新中...</span>
    </header>

    <div v-if="error" class="error">{{ error }}</div>

    <!-- 关键指标 -->
    <div class="cards">
      <StatCard label="激活状态" :value="textValue(status.state)" :tone="status.state === 'active' ? 'ok' : 'warn'" />
      <StatCard label="CPU 负载" :value="`${Number(system.cpu_percent ?? 0).toFixed(1)}%`" />
      <StatCard label="内存占用" :value="`${Number(asRecord(system.memory).used_percent ?? 0).toFixed(1)}%`" />
      <StatCard label="磁盘占用" :value="`${Number(asRecord(system.disk).used_percent ?? 0).toFixed(1)}%`" />
      <StatCard label="TUN 状态" :value="tun.up ? 'UP' : 'DOWN'" :tone="tun.up ? 'ok' : 'danger'" />
      <StatCard label="DNS 探测" :value="dns.ok ? 'OK' : 'FAIL'" :tone="dns.ok ? 'ok' : 'danger'" />
    </div>

    <!-- 主机信息 -->
    <section class="panel">
      <h3>主机信息</h3>
      <div class="kv-grid">
        <div class="kv"><span>主机名</span><b>{{ textValue(device.name || device.hostname, '-') }}</b></div>
        <div class="kv"><span>设备 ID</span><b>{{ textValue(device.device_id || device.id, '-') }}</b></div>
        <div class="kv"><span>固件版本</span><b>{{ textValue(device.version || device.firmware, '-') }}</b></div>
        <div class="kv"><span>运行时长</span><b>{{ formatUptime(Number(system.uptime_sec ?? 0)) }}</b></div>
        <div class="kv"><span>Goroutines</span><b>{{ textValue(system.go_routines, '-') }}</b></div>
        <div class="kv"><span>代理模式</span><b>{{ textValue(network.mode || network.proxy_mode, '-') }}</b></div>
      </div>
    </section>

    <!-- 接口列表 -->
    <section class="panel">
      <h3>网络接口</h3>
      <DataTable :columns="[
        { key: 'name', title: '接口' },
        { key: 'mac', title: 'MAC' },
        { key: 'state', title: '状态' },
        { key: 'ipv4', title: 'IP 地址' },
      ]" :rows="ifaceRows" empty-text="暂无接口信息" />
    </section>

    <!-- TUN & DNS 详情 -->
    <div class="two-col">
      <section class="panel">
        <h3>TUN 隧道</h3>
        <div class="kv-grid">
          <div class="kv"><span>接口名</span><b>{{ textValue(tun.name, '-') }}</b></div>
          <div class="kv"><span>MTU</span><b>{{ textValue(tun.mtu, '-') }}</b></div>
          <div class="kv"><span>状态</span><b :class="tun.up ? 'ok' : 'danger'">{{ tun.up ? 'UP' : 'DOWN' }}</b></div>
          <div class="kv"><span>地址</span><b class="mono">{{ asArray(tun.addrs).map(a => textValue(a)).join(', ') || '-' }}</b></div>
        </div>
      </section>

      <section class="panel">
        <h3>Unbound DNS</h3>
        <div class="kv-grid">
          <div class="kv"><span>地址</span><b class="mono">{{ textValue(dns.addr, '-') }}</b></div>
          <div class="kv"><span>探测</span><b :class="dns.ok ? 'ok' : 'danger'">{{ dns.ok ? '可达' : '不可达' }}</b></div>
          <div v-if="dns.error" class="kv full"><span>错误</span><b class="danger">{{ textValue(dns.error, '-') }}</b></div>
        </div>
      </section>
    </div>

    <!-- 服务列表 -->
    <section class="panel">
      <h3>全部服务</h3>
      <DataTable :columns="[
        { key: 'name', title: '服务' },
        { key: 'active', title: 'Active' },
        { key: 'sub', title: '子状态' },
        { key: 'error', title: '错误' },
      ]" :rows="serviceRows" empty-text="暂无服务信息" />
    </section>
  </section>
</template>

<script lang="ts">
function formatUptime(sec: number): string {
  if (!sec) return '-'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const p: string[] = []
  if (d) p.push(`${d}d`)
  if (h) p.push(`${h}h`)
  p.push(`${m}m`)
  return p.join(' ')
}
export default { name: 'OverviewDevice', methods: { formatUptime } }
</script>

<style scoped>
.page { display: grid; gap: 14px; }
h2 { margin: 0; }
.hint { color: var(--muted); font-size: 12px; }
.error { color: var(--danger); }

.cards {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 10px;
}

.panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 14px 16px;
}
.panel h3 { margin: 0 0 10px; font-size: 14px; font-weight: 600; color: #374151; }

.kv-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 6px 24px;
}
.kv { display: flex; justify-content: space-between; padding: 4px 0; border-bottom: 1px dashed var(--border); font-size: 13px; }
.kv span { color: var(--muted); }
.kv b { font-weight: 500; max-width: 60%; text-align: right; word-break: break-all; }
.kv.full { grid-column: 1 / -1; }
.mono { font-family: "JetBrains Mono", Consolas, monospace; }
.ok { color: var(--ok); }
.danger { color: var(--danger); }

.two-col {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(360px, 1fr));
  gap: 14px;
}
</style>
