<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { maintenanceApi } from '@/api/maintenance'
import { asArray, textValue } from '@/utils/data'

type ModeKey = 'gateway' | 'bypass' | 'transparent'

const MODES: Array<{ key: ModeKey; label: string; badge?: string; desc: string }> = [
  {
    key: 'gateway',
    label: '网关模式',
    badge: '默认',
    desc: '设备作为局域网默认网关，WAN 口拨号上网（DHCP / 静态 / PPPoE）。新开节点直接替换原网关时选此项。',
  },
  {
    key: 'bypass',
    label: '旁路模式',
    desc: '设备旁挂在现有网络，使用静态 WAN 地址，仅为指定客户源地址提供代理出口，不改变原网关。',
  },
  {
    key: 'transparent',
    label: '透明模式（桥接）',
    desc: '设备串接在 ISP 与 CPE 之间，L2 透明桥接（br-trans），无需互联 IP，不改变现有拓扑。',
  },
]

const loading = ref(false)
const saving = ref(false)
const message = ref('')
const error = ref('')
const settings = ref<Record<string, unknown>>({})
const selectedMode = ref<ModeKey>('gateway')
const pending = ref<Record<string, unknown> | null>(null)

const form = ref({
  wan_address: '',
  wan_netmask: '',
  wan_gateway: '',
  customer_hosts: '',
  isp_port: '',
  cpe_port: '',
  spare_ip: '',
  spare_prefix: '32',
  spare_gateway: '',
})

let poll: ReturnType<typeof setInterval> | null = null

const currentMode = computed<ModeKey>(() => {
  const m = textValue(settings.value.proxy_mode, 'gateway')
  return (MODES.find(x => x.key === m)?.key ?? 'gateway') as ModeKey
})
const currentModeLabel = computed(() => MODES.find(m => m.key === currentMode.value)?.label ?? currentMode.value)

// 可用于 isp/cpe 桥接的物理口：排除虚拟口与已绑定到 br-lan（LAN）的端口
const availableIfaces = computed<string[]>(() => {
  const raw = asArray(settings.value.interfaces).map(String)
  const skip = new Set(['br-lan', 'gfctun', 'gfc-ce', 'gfc-dns', 'br-trans', 'lo'])
  for (const n of asArray(settings.value.lan_bridge_ports)) skip.add(String(n))
  return raw.filter(n => !skip.has(n))
})

const lanIface = computed(() => textValue(settings.value.lan_iface, 'br-lan'))
const transparentState = computed(() => textValue(settings.value.transparent_state, 'idle'))
const learnedCE = computed(() => textValue(settings.value.learned_ce, '-'))

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await maintenanceApi.settings()
    if (res.ok) {
      settings.value = res.data
      const m = textValue(res.data.proxy_mode, 'gateway')
      if (MODES.find(x => x.key === m)) {
        selectedMode.value = m as ModeKey
      }
      form.value.customer_hosts = asArray(res.data.customer_hosts).join('\n')
      form.value.isp_port = textValue(res.data.isp_port)
      form.value.cpe_port = textValue(res.data.cpe_port)
      form.value.spare_ip = textValue(res.data.spare_ip)
      form.value.spare_prefix = textValue(res.data.spare_prefix, '32') || '32'
      form.value.spare_gateway = textValue(res.data.spare_gateway)
      pending.value = (res.data.proxy_mode_pending as Record<string, unknown>) || null
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

function buildPayload(): Record<string, unknown> {
  const body: Record<string, unknown> = {
    proxy_mode: selectedMode.value,
    confirm_timeout_sec: 120,
  }
  if (selectedMode.value === 'bypass') {
    body.wan = {
      mode: 'static',
      address: form.value.wan_address,
      netmask: form.value.wan_netmask,
      gateway: form.value.wan_gateway,
    }
    body.customer_hosts_text = form.value.customer_hosts
  } else if (selectedMode.value === 'transparent') {
    body.isp_port = form.value.isp_port
    body.cpe_port = form.value.cpe_port
    if (textValue(form.value.spare_ip)) {
      body.spare_ip = form.value.spare_ip
      body.spare_prefix = Number(form.value.spare_prefix) || 32
      body.spare_gateway = form.value.spare_gateway
    }
  }
  return body
}

async function apply() {
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    const res = await maintenanceApi.updateSettings(buildPayload())
    if (!res.ok) {
      error.value = res.error?.message ?? '应用失败'
      return
    }
    message.value = '模式切换已提交，请在下方倒计时内确认网络正常。'
    await load()
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

async function confirmMode() {
  message.value = ''
  try {
    const token = String(pending.value?.token || '')
    const res = await maintenanceApi.confirmProxyMode(token)
    message.value = res.ok ? '已确认，模式切换生效。' : (res.error?.message ?? '确认失败')
    await load()
  } catch (err) {
    error.value = String(err)
  }
}

async function rollbackMode() {
  message.value = ''
  try {
    const res = await maintenanceApi.rollbackProxyMode()
    message.value = res.ok ? '已回滚到上一模式。' : (res.error?.message ?? '回滚失败')
    await load()
  } catch (err) {
    error.value = String(err)
  }
}

function swapPorts() {
  const a = form.value.isp_port
  form.value.isp_port = form.value.cpe_port
  form.value.cpe_port = a
}

const canApply = computed(() => {
  if (saving.value) return false
  if (pending.value) return false
  return true
})

onMounted(() => {
  load()
  poll = setInterval(load, 4000)
})
onUnmounted(() => {
  if (poll) clearInterval(poll)
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>上线向导</h2>
        <p>选择设备部署模式并完成首次上线配置。模式切换需在超时前确认网络正常，否则自动回滚。</p>
      </div>
      <span class="current-badge">当前：{{ currentModeLabel }}</span>
    </header>

    <div v-if="error" class="error">{{ error }}</div>
    <div v-if="message" class="message">{{ message }}</div>

    <!-- 模式选择卡片 -->
    <div class="mode-grid">
      <button
        v-for="m in MODES"
        :key="m.key"
        type="button"
        class="mode-card"
        :class="{ selected: selectedMode === m.key, current: currentMode === m.key }"
        @click="selectedMode = m.key"
      >
        <div class="mode-card-head">
          <strong>{{ m.label }}</strong>
          <span v-if="m.badge" class="tag tag-default">{{ m.badge }}</span>
          <span v-if="currentMode === m.key" class="tag tag-current">当前</span>
        </div>
        <p class="mode-desc">{{ m.desc }}</p>
      </button>
    </div>

    <!-- 选中模式的配置表单 -->
    <section class="panel config-panel">
      <h3>{{ MODES.find(m => m.key === selectedMode)?.label }} · 配置</h3>

      <template v-if="selectedMode === 'gateway'">
        <p class="hint">
          网关模式下 WAN 口保持当前拨号配置（默认 DHCP）。管理 LAN 为 <code>{{ lanIface }}</code>。
          如需静态 IP 或 PPPoE，请前往「网络 → WAN 配置」设置后再回到此处应用。
        </p>
      </template>

      <template v-else-if="selectedMode === 'bypass'">
        <div class="form-grid">
          <label>旁路 WAN IP<input v-model="form.wan_address" placeholder="例如 10.20.30.2" /></label>
          <label>旁路 WAN 掩码<input v-model="form.wan_netmask" placeholder="例如 255.255.255.0" /></label>
          <label>旁路 WAN 网关<input v-model="form.wan_gateway" placeholder="例如 10.20.30.1" /></label>
        </div>
        <label class="full">客户源地址 customer_hosts
          <textarea v-model="form.customer_hosts" rows="3" placeholder="每行一个 IPv4 或 CIDR，例如 192.168.1.0/24" />
        </label>
        <p class="hint">仅这些源地址的流量会走设备代理；其余流量仍按原网络转发。</p>
      </template>

      <template v-else-if="selectedMode === 'transparent'">
        <p class="hint">
          isp 接上游、cpe 接客户，两端口编入 br-trans（无互联 IP），管理 LAN（{{ lanIface }}）永不进该桥。
          已绑定到 LAN 桥的端口不会出现在候选列表中。
        </p>
        <div class="form-grid">
          <label>上游口 isp_port
            <select v-model="form.isp_port">
              <option value="">（选择网卡）</option>
              <option v-for="n in availableIfaces" :key="'isp-'+n" :value="n">{{ n }}</option>
            </select>
          </label>
          <label>客户口 cpe_port
            <select v-model="form.cpe_port">
              <option value="">（选择网卡）</option>
              <option v-for="n in availableIfaces" :key="'cpe-'+n" :value="n">{{ n }}</option>
            </select>
          </label>
        </div>
        <button type="button" class="btn-secondary" @click="swapPorts">对调 isp / cpe</button>
        <div class="form-grid">
          <label>备用管理 IP<input v-model="form.spare_ip" placeholder="仅拔线或从未学到时出站，可空" /></label>
          <label>备用前缀长度<input v-model="form.spare_prefix" placeholder="32" /></label>
          <label>备用网关<input v-model="form.spare_gateway" placeholder="互联网关，可空" /></label>
        </div>
        <p class="hint">学习状态：{{ transparentState }}　已学到 CE：{{ learnedCE }}</p>
      </template>

      <div class="actions">
        <button type="button" class="btn-primary" :disabled="!canApply" @click="apply">
          {{ saving ? '提交中...' : `应用${MODES.find(m => m.key === selectedMode)?.label}` }}
        </button>
      </div>
    </section>

    <!-- 待确认 / 回滚 -->
    <section v-if="pending" class="panel pending-panel">
      <h3>模式切换待确认</h3>
      <p>
        已申请从 <strong>{{ pending.from_mode }}</strong> 切换到
        <strong>{{ pending.to_mode }}</strong>，剩余
        <strong class="countdown">{{ pending.seconds_left }}</strong> 秒未确认将自动回滚。
      </p>
      <div class="actions">
        <button type="button" class="btn-primary" @click="confirmMode">确认网络正常</button>
        <button type="button" class="btn-secondary" @click="rollbackMode">立即回滚</button>
      </div>
    </section>

    <!-- 当前部署配置概览 -->
    <section class="panel">
      <h3>当前部署配置</h3>
      <div class="kv-grid">
        <div class="kv"><span>代理模式</span><strong>{{ currentModeLabel }}</strong></div>
        <div class="kv"><span>管理 LAN</span><strong>{{ lanIface }}</strong></div>
        <div class="kv"><span>LAN 网段</span><strong>{{ textValue(settings.lan_cidr, '-') }}</strong></div>
        <div v-if="currentMode === 'transparent'" class="kv"><span>透明桥状态</span><strong>{{ transparentState }} / CE {{ learnedCE }}</strong></div>
        <div v-if="currentMode === 'transparent'" class="kv"><span>isp / cpe</span><strong>{{ textValue(settings.isp_port, '-') }} / {{ textValue(settings.cpe_port, '-') }}</strong></div>
        <div v-if="currentMode === 'bypass'" class="kv"><span>客户源地址数</span><strong>{{ asArray(settings.customer_hosts).length }}</strong></div>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
.current-badge {
  font-size: 12px; color: #fff; background: #059669; border-radius: 999px; padding: 3px 12px;
}
.error { color: var(--danger); }
.message { color: var(--ok); }

.panel {
  background: var(--panel); border: 1px solid var(--border); border-radius: 10px; padding: 14px 16px;
}
.panel h3 { font-size: 14px; font-weight: 600; margin-bottom: 10px; color: #374151; }

.mode-grid {
  display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 12px;
}
.mode-card {
  text-align: left; background: var(--panel); border: 1px solid var(--border); border-radius: 10px;
  padding: 14px; cursor: pointer; transition: all .15s; display: grid; gap: 8px;
}
.mode-card:hover { border-color: #93c5fd; }
.mode-card.selected { border-color: var(--brand); box-shadow: 0 0 0 2px rgba(37,99,235,.15); }
.mode-card.current { background: #f0fdf4; }
.mode-card-head { display: flex; align-items: center; gap: 8px; }
.mode-card-head strong { font-size: 15px; }
.mode-desc { font-size: 12px; color: var(--muted); line-height: 1.5; margin: 0; }
.tag { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.tag-default { background: #dbeafe; color: #1d4ed8; }
.tag-current { background: #bbf7d0; color: #166534; }

.config-panel { display: grid; gap: 10px; }
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px; }
label { display: grid; gap: 5px; font-size: 12px; color: var(--muted); }
label.full { grid-column: 1 / -1; }
input, select, textarea {
  border: 1px solid var(--border); border-radius: 8px; padding: 7px 9px; background: #fff; font-size: 13px;
}
textarea { resize: vertical; font-family: inherit; }
.hint { font-size: 12px; color: var(--muted); margin: 0; }
.actions { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
.btn-primary {
  border: 0; border-radius: 8px; padding: 8px 16px; color: #fff; background: var(--brand); cursor: pointer; font-size: 13px;
}
.btn-primary:disabled { opacity: .55; cursor: not-allowed; }
.btn-secondary {
  border: 1px solid var(--border); border-radius: 8px; padding: 7px 14px; background: #fff; cursor: pointer; font-size: 13px; color: var(--text);
}
.pending-panel { border-color: #f59e0b; background: #fffbeb; }
.countdown { color: #dc2626; font-size: 16px; }
.kv-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 8px 24px; }
.kv { display: flex; justify-content: space-between; border-bottom: 1px dashed var(--border); padding: 5px 0; font-size: 13px; }
.kv span { color: var(--muted); }
.kv strong { color: var(--text); font-weight: 600; }
code { background: #f1f5f9; padding: 1px 6px; border-radius: 4px; font-size: 12px; }
</style>
