<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { maintenanceApi } from '@/api/maintenance'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'
import { useNetworkGuard } from '../useNetworkGuard'
import GuardBanner from '../GuardBanner.vue'

type ModeKey = 'gateway' | 'bypass' | 'transparent'

const MODES: Array<{ key: ModeKey; label: string; desc: string }> = [
  { key: 'gateway', label: '网关模式', desc: '设备作为局域网默认网关，WAN 口拨号上网（DHCP / 静态 / PPPoE），LAN 侧下发地址。' },
  { key: 'transparent', label: '透明网桥模式', desc: '设备串接在上联与客户之间，L2 透明桥接（br-trans），无需互联 IP，不改变现有拓扑。' },
  { key: 'bypass', label: '旁路分析模式', desc: '设备旁挂在现有网络，使用静态 WAN 地址，仅为指定客户源地址提供代理出口。' },
]

const loading = ref(false)
const saving = ref(false)
const settings = ref<Record<string, unknown>>({})
const live = ref<Record<string, unknown>>({})
const pending = ref<Record<string, unknown> | null>(null)
const { uci, pending: netPending, hasPending, pendingLeft, guardBusy, message, error, loadUci, confirm, rollback } = useNetworkGuard()

// 向导弹窗状态：step 1 选模式 → 2 配参数 → 3 完成
const showWizard = ref(false)
const step = ref(1)
const selectedMode = ref<ModeKey>('gateway')

const form = ref({
  // 网关
  wan_mode: 'dhcp',
  wan_address: '',
  wan_netmask: '255.255.255.0',
  wan_gateway: '',
  pppoe_username: '',
  pppoe_password: '',
  lan_ipaddr: '192.168.68.1',
  lan_netmask: '255.255.255.0',
  // 透明 / 旁路共用物理口
  isp_port: '',
  cpe_port: '',
  // 旁路
  bypass_address: '',
  bypass_netmask: '255.255.255.0',
  bypass_gateway: '',
  customer_hosts: '',
  // 透明备用管理
  spare_ip: '',
  spare_prefix: '32',
  spare_gateway: '',
})

const currentMode = computed<ModeKey>(() => {
  const m = textValue(settings.value.proxy_mode, 'gateway')
  return (MODES.find(x => x.key === m)?.key ?? 'gateway') as ModeKey
})
const currentModeInfo = computed(() => MODES.find(m => m.key === currentMode.value))

const uciIfaces = computed(() => asArray(uci.value.interfaces).map(asRecord))
const wanUci = computed(() => uciIfaces.value.find(r => textValue(r.name) === 'wan'))
const lanUci = computed(() => uciIfaces.value.find(r => textValue(r.name) === 'lan'))
const lanIface = computed(() => textValue(settings.value.lan_iface, 'br-lan'))

// 已加入 LAN 桥的端口：透明/旁路不能再拿去做 isp/cpe（后端 ValidatePorts 会拒绝）
const lanBridgePorts = computed(() => new Set(asArray(settings.value.lan_bridge_ports).map(n => String(n))))

// 所有物理以太网卡及其当前归属。全部列出来，让用户看清为什么某个口不能选。
type PortInfo = { name: string; owner: string; selectable: boolean }
const portOwners = computed<PortInfo[]>(() => {
  const wanDev = textValue(wanUci.value?.device, '')
  const reserved = new Set(['br-lan', 'gfctun', 'gfc-ce', 'gfc-dns', 'br-trans', 'lo'])
  return asArray(live.value.interfaces).map(asRecord)
    .map((r) => {
      const name = textValue(r.name) || textValue(r.interface)
      const t = (textValue(r.type) || '').toLowerCase()
      const isEther = t === 'ether' || t === 'ethernet' || /^(eth|usb)\d/i.test(name)
      let owner = '空闲'
      if (lanBridgePorts.value.has(name)) owner = `已加入 LAN 桥 ${lanIface.value}`
      else if (name && name === wanDev) owner = '当前 WAN 设备'
      return { name, owner, selectable: Boolean(name) && isEther && !reserved.has(name) && !lanBridgePorts.value.has(name) }
    })
    .filter(p => p.name && (p.selectable || p.owner !== '空闲' || /^(eth|usb)\d/i.test(p.name)))
    .sort((a, b) => a.name.localeCompare(b.name))
})

// 兼容旧引用：可选物理口列表
const physicalIfaces = computed<string[]>(() => portOwners.value.filter(p => p.selectable).map(p => p.name))

let loadSeq = 0
async function load() {
  const seq = ++loadSeq
  loading.value = true
  try {
    const [res, liveRes] = await Promise.all([maintenanceApi.settings(), networkApi.interfaces(), loadUci()])
    if (seq !== loadSeq) return
    if (liveRes.ok) live.value = liveRes.data
    if (res.ok) {
      settings.value = res.data
      pending.value = (res.data.proxy_mode_pending as Record<string, unknown>) || null
      // 预填当前值，仅在未打开向导时覆盖，避免打断输入
      if (!showWizard.value) prefill(res.data)
    }
  } catch (err) {
    if (seq === loadSeq) error.value = String(err)
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function prefill(data: Record<string, unknown>) {
  form.value.wan_mode = textValue(wanUci.value?.proto, 'dhcp') || 'dhcp'
  form.value.wan_address = textValue(wanUci.value?.ipaddr, '')
  form.value.wan_netmask = textValue(wanUci.value?.netmask, '255.255.255.0') || '255.255.255.0'
  form.value.wan_gateway = textValue(wanUci.value?.gateway, '')
  form.value.lan_ipaddr = textValue(lanUci.value?.ipaddr, '192.168.68.1') || '192.168.68.1'
  form.value.lan_netmask = textValue(lanUci.value?.netmask, '255.255.255.0') || '255.255.255.0'
  form.value.isp_port = textValue(data.isp_port, '')
  form.value.cpe_port = textValue(data.cpe_port, '')
  form.value.customer_hosts = asArray(data.customer_hosts).join('\n')
  form.value.spare_ip = textValue(data.spare_ip, '')
  form.value.spare_prefix = textValue(data.spare_prefix, '32') || '32'
  form.value.spare_gateway = textValue(data.spare_gateway, '')
}

function openWizard() {
  selectedMode.value = currentMode.value
  step.value = 1
  error.value = ''
  message.value = ''
  showWizard.value = true
  prefill(settings.value)
}

function closeWizard() {
  showWizard.value = false
}

function nextStep() {
  if (step.value === 2 && !validateForm()) return
  if (step.value < 3) step.value++
}
function prevStep() {
  if (step.value > 1) step.value--
}

function validateForm(): boolean {
  error.value = ''
  if (selectedMode.value === 'gateway') {
    if (form.value.wan_mode === 'static' && (!form.value.wan_address || !form.value.wan_netmask)) {
      error.value = '静态 WAN 需要填写 IP 与掩码'
      return false
    }
    if (!form.value.lan_ipaddr) {
      error.value = '请填写 LAN IP 地址'
      return false
    }
  } else if (selectedMode.value === 'transparent') {
    if (!form.value.isp_port || !form.value.cpe_port) {
      error.value = '透明模式需要选择接外（上联）与接内（客户）物理网卡'
      return false
    }
    if (form.value.isp_port === form.value.cpe_port) {
      error.value = '接内与接外不能是同一块网卡'
      return false
    }
  } else if (selectedMode.value === 'bypass') {
    if (!form.value.bypass_address || !form.value.bypass_netmask || !form.value.bypass_gateway) {
      error.value = '旁路模式需要填写 WAN IP、掩码与网关'
      return false
    }
    if (!form.value.customer_hosts.trim()) {
      error.value = '旁路模式需要填写客户源地址'
      return false
    }
  }
  return true
}

const summaryLines = computed<string[]>(() => {
  const out = [`模式：${MODES.find(m => m.key === selectedMode.value)?.label}`]
  if (selectedMode.value === 'gateway') {
    out.push(`WAN：${form.value.wan_mode === 'static' ? `静态 ${form.value.wan_address}/${form.value.wan_netmask} 网关 ${form.value.wan_gateway || '-'}` : form.value.wan_mode === 'pppoe' ? `PPPoE ${form.value.pppoe_username}` : 'DHCP（默认）'}`)
    out.push(`LAN：${form.value.lan_ipaddr}/${form.value.lan_netmask}（设备 ${lanIface.value}）`)
  } else if (selectedMode.value === 'transparent') {
    out.push(`接外（上联）网卡：${form.value.isp_port}`)
    out.push(`接内（客户）网卡：${form.value.cpe_port}`)
    if (form.value.spare_ip) out.push(`备用管理 IP：${form.value.spare_ip}/${form.value.spare_prefix}`)
  } else {
    out.push(`WAN 静态：${form.value.bypass_address}/${form.value.bypass_netmask} 网关 ${form.value.bypass_gateway}`)
    out.push(`客户源地址：${form.value.customer_hosts.split('\n').filter(x => x.trim()).length} 条`)
  }
  return out
})

async function apply() {
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    if (selectedMode.value === 'gateway' && currentMode.value === 'gateway') {
      // 已是网关模式：WAN+LAN 在同一守护事务内写入并确认。
      const res = await networkApi.applyGateway({
        wan: {
          mode: form.value.wan_mode,
          address: form.value.wan_address,
          netmask: form.value.wan_netmask,
          gateway: form.value.wan_gateway,
          pppoe_username: form.value.pppoe_username,
          pppoe_password: form.value.pppoe_password,
        },
        lan: { ipaddr: form.value.lan_ipaddr, netmask: form.value.lan_netmask },
        confirm_timeout_sec: 120,
      })
      if (!res.ok) {
        error.value = res.error?.message ?? '应用失败'
        return
      }
      message.value = '网关参数已应用，请在倒计时内确认；超时自动回滚。其它页面会在轮询后同步显示新参数。'
    } else {
      const body: Record<string, unknown> = { proxy_mode: selectedMode.value, confirm_timeout_sec: 120 }
      if (selectedMode.value === 'bypass') {
        body.wan = { mode: 'static', address: form.value.bypass_address, netmask: form.value.bypass_netmask, gateway: form.value.bypass_gateway }
        body.customer_hosts_text = form.value.customer_hosts
      } else if (selectedMode.value === 'transparent') {
        body.isp_port = form.value.isp_port
        body.cpe_port = form.value.cpe_port
        if (form.value.spare_ip) {
          body.spare_ip = form.value.spare_ip
          body.spare_prefix = Number(form.value.spare_prefix) || 32
          body.spare_gateway = form.value.spare_gateway
        }
      }
      const res = await maintenanceApi.updateSettings(body)
      if (!res.ok) {
        error.value = res.error?.message ?? '应用失败'
        return
      }
      message.value = selectedMode.value === 'gateway'
        ? '模式切换已提交。确认后 WAN 恢复 DHCP；如需静态/PPPoE 或修改 LAN，请再次打开向导设置。'
        : '模式切换已提交，请在倒计时内确认网络正常；超时自动回滚。'
    }
    closeWizard()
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
    const res = await maintenanceApi.confirmProxyMode(String(pending.value?.token || ''))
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

let poll: ReturnType<typeof setInterval> | null = null
onMounted(() => {
  void load()
  poll = setInterval(() => { if (!showWizard.value) void load() }, 5000)
})
onUnmounted(() => { if (poll) clearInterval(poll) })
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div class="head-left">
        <button class="primary" @click="openWizard">模式切换向导</button>
      </div>
      <div class="head-title">
        <h2>设备模式</h2>
        <p>当前设备工作模式与基础信息。点击左上「模式切换向导」按步骤切换模式。</p>
      </div>
      <button :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>

    <GuardBanner
      v-if="hasPending"
      :summary="netPending?.summary ?? ''"
      :seconds-left="pendingLeft"
      :busy="guardBusy"
      @confirm="confirm"
      @rollback="rollback"
    />
    <section v-if="pending" class="panel pending-panel">
      <h3>模式切换待确认</h3>
      <p>
        已申请从 <strong>{{ pending.from_mode }}</strong> 切换到 <strong>{{ pending.to_mode }}</strong>，
        剩余 <strong class="countdown">{{ pending.seconds_left }}</strong> 秒未确认将自动回滚。
      </p>
      <div class="actions">
        <button type="button" class="primary" @click="confirmMode">确认网络正常</button>
        <button type="button" class="ghost" @click="rollbackMode">立即回滚</button>
      </div>
    </section>

    <div v-if="message" class="notice ok">{{ message }}</div>
    <div v-if="error && !showWizard" class="notice err">{{ error }}</div>

    <!-- 只显示当前模式 -->
    <section class="panel current-panel">
      <div class="current-head">
        <h3>{{ currentModeInfo?.label }}</h3>
        <span class="tag-current">当前模式</span>
      </div>
      <p class="mode-desc">{{ currentModeInfo?.desc }}</p>
    </section>

    <!-- 当前模式基础信息框 -->
    <section class="panel">
      <h3>基础信息</h3>
      <div class="kv-grid">
        <template v-if="currentMode === 'gateway'">
          <div class="kv"><span>WAN 协议</span><strong>{{ textValue(wanUci?.proto, 'dhcp') }}</strong></div>
          <div class="kv"><span>WAN 设备</span><strong>{{ textValue(wanUci?.device, 'eth0') }}</strong></div>
          <div class="kv"><span>WAN 地址</span><strong>{{ textValue(wanUci?.ipaddr, '自动获取') }}</strong></div>
          <div class="kv"><span>管理 LAN</span><strong>{{ lanIface }}</strong></div>
          <div class="kv"><span>LAN 地址</span><strong>{{ textValue(lanUci?.ipaddr, '192.168.68.1') }} / {{ textValue(lanUci?.netmask, '255.255.255.0') }}</strong></div>
          <div class="kv"><span>LAN 网段</span><strong>{{ textValue(settings.lan_cidr, '-') }}</strong></div>
        </template>
        <template v-else-if="currentMode === 'transparent'">
          <div class="kv"><span>接外（上联）</span><strong>{{ textValue(settings.isp_port, '-') }}</strong></div>
          <div class="kv"><span>接内（客户）</span><strong>{{ textValue(settings.cpe_port, '-') }}</strong></div>
          <div class="kv"><span>桥接状态</span><strong>{{ textValue(settings.transparent_state, 'idle') }}</strong></div>
          <div class="kv"><span>管理 LAN</span><strong>{{ lanIface }}（不参与透明桥）</strong></div>
          <div class="kv"><span>备用管理 IP</span><strong>{{ textValue(settings.spare_ip, '-') }}</strong></div>
        </template>
        <template v-else>
          <div class="kv"><span>旁路 WAN</span><strong>{{ textValue(wanUci?.ipaddr, '-') }} / {{ textValue(wanUci?.netmask, '-') }}</strong></div>
          <div class="kv"><span>旁路网关</span><strong>{{ textValue(wanUci?.gateway, '-') }}</strong></div>
          <div class="kv"><span>客户源地址数</span><strong>{{ asArray(settings.customer_hosts).length }}</strong></div>
          <div class="kv"><span>管理 LAN</span><strong>{{ lanIface }}</strong></div>
        </template>
      </div>
    </section>

    <!-- 三步模式切换向导 -->
    <div v-if="showWizard" class="modal-mask" @click.self="closeWizard">
      <div class="modal">
        <header class="modal-head">
          <h3>模式切换向导</h3>
          <button class="close" @click="closeWizard">×</button>
        </header>
        <ol class="steps">
          <li :class="{ active: step === 1, done: step > 1 }">1 选择网络模式</li>
          <li :class="{ active: step === 2, done: step > 2 }">2 网络配置</li>
          <li :class="{ active: step === 3 }">3 完成</li>
        </ol>

        <div v-if="error" class="notice err">{{ error }}</div>

        <!-- 第一步：模式卡片 -->
        <div v-if="step === 1" class="mode-grid">
          <button
            v-for="m in MODES"
            :key="m.key"
            type="button"
            class="mode-card"
            :class="{ selected: selectedMode === m.key }"
            @click="selectedMode = m.key"
          >
            <div class="mode-card-head">
              <strong>{{ m.label }}</strong>
              <span v-if="currentMode === m.key" class="tag-current">当前</span>
            </div>
            <p class="mode-desc">{{ m.desc }}</p>
          </button>
        </div>

        <!-- 第二步：按模式配置参数 -->
        <div v-else-if="step === 2" class="config-step">
          <template v-if="selectedMode === 'gateway'">
            <div class="form-grid">
              <label>WAN IP 模式
                <select v-model="form.wan_mode">
                  <option value="dhcp">DHCP（默认）</option>
                  <option value="static">静态 IP</option>
                  <option value="pppoe">PPPoE 拨号</option>
                </select>
              </label>
              <template v-if="form.wan_mode === 'static'">
                <label>WAN IP<input v-model="form.wan_address" placeholder="如 10.0.0.2" /></label>
                <label>WAN 掩码<input v-model="form.wan_netmask" placeholder="255.255.255.0" /></label>
                <label>WAN 网关<input v-model="form.wan_gateway" placeholder="如 10.0.0.1" /></label>
              </template>
              <template v-if="form.wan_mode === 'pppoe'">
                <label>PPPoE 账号<input v-model="form.pppoe_username" /></label>
                <label>PPPoE 密码<input v-model="form.pppoe_password" type="password" placeholder="留空保持不变" /></label>
              </template>
              <label>LAN IP<input v-model="form.lan_ipaddr" placeholder="默认 192.168.68.1" /></label>
              <label>LAN 掩码<input v-model="form.lan_netmask" placeholder="默认 255.255.255.0（/24）" /></label>
            </div>
            <p class="hint" v-if="currentMode !== 'gateway'">当前不是网关模式：本次保存先完成模式切换（WAN 恢复 DHCP），确认后可再次打开向导设置静态 / PPPoE 与 LAN。</p>
          </template>

          <template v-else-if="selectedMode === 'transparent'">
            <div class="port-inv">
              <span class="inv-title">检测到的物理口：</span>
              <span v-for="p in portOwners" :key="'inv-'+p.name" class="inv-chip" :class="{ off: !p.selectable }">{{ p.name }} · {{ p.owner }}</span>
            </div>
            <div class="form-grid">
              <label>接外（上联）物理网卡
                <select v-model="form.isp_port">
                  <option value="">（选择物理网卡）</option>
                  <option v-for="p in portOwners" :key="'isp-' + p.name" :value="p.name" :disabled="!p.selectable">{{ p.name }} — {{ p.owner }}</option>
                </select>
              </label>
              <label>接内（客户）物理网卡
                <select v-model="form.cpe_port">
                  <option value="">（选择物理网卡）</option>
                  <option v-for="p in portOwners" :key="'cpe-' + p.name" :value="p.name" :disabled="!p.selectable">{{ p.name }} — {{ p.owner }}</option>
                </select>
              </label>
            </div>
            <p class="hint">列出全部物理以太网卡；灰色项已被占用（如已加入 LAN 桥 {{ lanIface }}），不能编入透明桥 br-trans，后端会拒绝。如需使用请先到「网络设备」把该端口移出 {{ lanIface }}。管理 LAN 永不进桥。</p>
            <div class="form-grid">
              <label>备用管理 IP（可空）<input v-model="form.spare_ip" /></label>
              <label>前缀长度<input v-model="form.spare_prefix" /></label>
              <label>备用网关（可空）<input v-model="form.spare_gateway" /></label>
            </div>
          </template>

          <template v-else>
            <div class="form-grid">
              <label>接外（上联）物理网卡
                <select v-model="form.isp_port">
                  <option value="">（选择物理网卡，可选）</option>
                  <option v-for="n in physicalIfaces" :key="'b-isp-' + n" :value="n">{{ n }}</option>
                </select>
              </label>
              <label>接内（客户）物理网卡
                <select v-model="form.cpe_port">
                  <option value="">（选择物理网卡，可选）</option>
                  <option v-for="n in physicalIfaces" :key="'b-cpe-' + n" :value="n">{{ n }}</option>
                </select>
              </label>
              <label>旁路 WAN IP<input v-model="form.bypass_address" placeholder="例如 10.20.30.2" /></label>
              <label>掩码<input v-model="form.bypass_netmask" placeholder="255.255.255.0" /></label>
              <label>网关<input v-model="form.bypass_gateway" placeholder="例如 10.20.30.1" /></label>
            </div>
            <label class="full">客户源地址 customer_hosts
              <textarea v-model="form.customer_hosts" rows="3" placeholder="每行一个 IPv4 或 CIDR，例如 192.168.1.0/24" />
            </label>
          </template>
        </div>

        <!-- 第三步：确认摘要 -->
        <div v-else class="finish-step">
          <p>请确认以下配置，点击「完成并保存」后立即下发，需在倒计时内确认连通性，否则自动回滚。</p>
          <ul>
            <li v-for="(line, i) in summaryLines" :key="i">{{ line }}</li>
          </ul>
        </div>

        <footer class="modal-foot">
          <button class="ghost" :disabled="saving" @click="closeWizard">取消</button>
          <button v-if="step > 1" class="ghost" :disabled="saving" @click="prevStep">上一步</button>
          <button v-if="step < 3" class="primary" @click="nextStep">下一步</button>
          <button v-else class="primary" :disabled="saving" @click="apply">{{ saving ? '保存中...' : '完成并保存' }}</button>
        </footer>
      </div>
    </div>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; grid-template-columns: minmax(0, 1fr); }
.page-head { display: flex; align-items: flex-start; gap: 14px; flex-wrap: wrap; }
.head-title { flex: 1; min-width: 240px; }
.head-title h2 { margin: 0 0 4px; font-size: 18px; }
.head-title p { margin: 0; color: #64748b; font-size: 13px; }
.page-head > button { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 6px 12px; cursor: pointer; }
.panel { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; padding: 14px 16px; }
.panel h3 { font-size: 14px; font-weight: 600; margin: 0 0 10px; color: #374151; }
.current-panel .current-head { display: flex; align-items: center; gap: 10px; }
.current-panel .current-head h3 { margin: 0; font-size: 16px; }
.mode-desc { font-size: 12px; color: #64748b; line-height: 1.5; margin: 6px 0 0; }
.tag-current { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: #bbf7d0; color: #166534; }
.kv-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 8px 24px; }
.kv { display: flex; justify-content: space-between; border-bottom: 1px dashed #e2e8f0; padding: 5px 0; font-size: 13px; }
.kv span { color: #64748b; }
.pending-panel { border-color: #f59e0b; background: #fffbeb; }
.countdown { color: #dc2626; font-size: 16px; }
.notice { border-radius: 8px; padding: 10px 12px; font-size: 13px; }
.notice.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.notice.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
.actions { display: flex; gap: 10px; }
.primary { background: #0069d6; color: #fff; border: none; border-radius: 8px; padding: 8px 16px; cursor: pointer; font-size: 13px; }
.ghost { background: #fff; border: 1px solid #cbd5e1; border-radius: 8px; padding: 8px 16px; cursor: pointer; font-size: 13px; }
button:disabled { opacity: .55; cursor: not-allowed; }

.modal-mask { position: fixed; inset: 0; background: rgba(15, 23, 42, .45); display: flex; align-items: center; justify-content: center; z-index: 60; padding: 20px; }
.modal { background: #fff; border-radius: 12px; width: min(760px, 100%); max-height: 90vh; overflow: auto; padding: 18px 20px; display: grid; gap: 14px; }
.modal-head { display: flex; justify-content: space-between; align-items: center; }
.modal-head h3 { margin: 0; font-size: 16px; }
.close { background: none; border: none; font-size: 22px; line-height: 1; cursor: pointer; color: #64748b; }
.steps { display: flex; gap: 18px; list-style: none; margin: 0; padding: 0 0 10px; border-bottom: 1px solid #e2e8f0; font-size: 13px; color: #94a3b8; }
.steps li.active { color: #0069d6; font-weight: 600; }
.steps li.done { color: #15803d; }
.mode-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 12px; }
.mode-card { text-align: left; background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; padding: 14px; cursor: pointer; transition: all .15s; }
.mode-card:hover { border-color: #93c5fd; }
.mode-card.selected { border-color: #0069d6; box-shadow: 0 0 0 2px rgba(0, 105, 214, .15); }
.mode-card-head { display: flex; align-items: center; gap: 8px; }
.mode-card-head strong { font-size: 15px; }
.config-step { display: grid; gap: 12px; }
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px; }
label { display: grid; gap: 5px; font-size: 12px; color: #64748b; }
label.full { grid-column: 1 / -1; }
input, select, textarea { border: 1px solid #cbd5e1; border-radius: 8px; padding: 7px 9px; background: #fff; font-size: 13px; }
textarea { resize: vertical; font-family: inherit; }
.hint { font-size: 12px; color: #b45309; margin: 0; }
.port-inv { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; padding: 8px 10px; background: #f8fafc; border: 1px dashed #cbd5e1; border-radius: 8px; }
.inv-title { font-size: 12px; color: #475569; font-weight: 600; }
.inv-chip { font-size: 12px; padding: 2px 8px; border-radius: 999px; background: #dbeafe; color: #1e40af; }
.inv-chip.off { background: #f1f5f9; color: #94a3b8; }
.finish-step ul { margin: 8px 0 0; padding-left: 20px; font-size: 13px; line-height: 1.9; }
.finish-step p { margin: 0; font-size: 13px; color: #475569; }
.modal-foot { display: flex; justify-content: flex-end; gap: 10px; border-top: 1px solid #e2e8f0; padding-top: 12px; }
</style>
