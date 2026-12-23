<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import JsonBlock from '@/components/common/JsonBlock.vue'
import { maintenanceApi } from '@/api/maintenance'
import { textValue } from '@/utils/data'

const loading = ref(false)
const networkSaving = ref(false)
const dnsSaving = ref(false)
const logSaving = ref(false)
const networkMessage = ref('')
const dnsMessage = ref('')
const logMessage = ref('')
const error = ref('')
const settings = ref<Record<string, unknown>>({})
const form = ref({
  proxy_mode: 'gateway',
  dns_domestic: '',
  dns_domestic_secondary: '',
  dns_intl: '',
  dns_intl_secondary: '',
	isp_port: '',
  cpe_port: '',
  spare_ip: '',
  spare_prefix: '32',
  spare_gateway: '',
  dns_hijack: true,
  dns_hijack_exclude: '',
  wan_address: '',
  wan_netmask: '',
  wan_gateway: '',
  customer_hosts: '',
})
const initialMode = ref('gateway')
const pending = ref<Record<string, unknown> | null>(null)
let poll: ReturnType<typeof setInterval> | null = null

// dirty：用户有未保存编辑时为 true。5s 轮询只刷新状态展示（pending/透明学习态等），
// 不覆盖表单，避免“刚取消勾选又被轮询打回”。保存或点“刷新”后清除。
const dirty = ref(false)
let suppressWatch = false
watch(form, () => { if (!suppressWatch) dirty.value = true }, { deep: true, flush: 'sync' })

type TzOption = { zone: string; timezone: string; label: string }
const timeInfo = ref<Record<string, unknown>>({})
const tzName = ref('UTC')
const timeSaving = ref(false)
const timeMessage = ref('')

const tzOptions = computed<TzOption[]>(() => {
  const list = Array.isArray(timeInfo.value.options) ? (timeInfo.value.options as TzOption[]) : []
  const current = String(timeInfo.value.zonename ?? '')
  if (current && !list.some((o) => o.zone === current)) {
    return [{ zone: current, timezone: String(timeInfo.value.timezone ?? ''), label: current }, ...list]
  }
  return list
})

async function loadTime() {
  try {
    const res = await maintenanceApi.systemTime()
    if (!res.ok) return
    timeInfo.value = res.data
    tzName.value = String(res.data.zonename ?? 'UTC')
  } catch {
    // 时间信息读取失败不影响其余设置
  }
}

async function saveTimezone() {
  timeSaving.value = true
  timeMessage.value = ''
  try {
    const res = await maintenanceApi.updateSystemTime({ zonename: tzName.value })
    if (!res.ok) {
      timeMessage.value = res.error?.message ?? '时区保存失败'
      return
    }
    timeInfo.value = { ...timeInfo.value, ...(res.data as Record<string, unknown>) }
    timeMessage.value = `时区已切换为 ${tzName.value}，新日志将使用本地时间`
    await loadTime()
  } catch (err) {
    timeMessage.value = String(err)
  } finally {
    timeSaving.value = false
  }
}

async function syncBrowserTime() {
  if (!window.confirm('将设备时间校准为当前浏览器时间，确定吗？')) return
  timeSaving.value = true
  timeMessage.value = ''
  try {
    const res = await maintenanceApi.updateSystemTime({ epoch: Math.floor(Date.now() / 1000) })
    if (!res.ok) {
      timeMessage.value = res.error?.message ?? '时间校准失败'
      return
    }
    timeInfo.value = { ...timeInfo.value, ...(res.data as Record<string, unknown>) }
    timeMessage.value = '设备时间已校准'
    await loadTime()
  } catch (err) {
    timeMessage.value = String(err)
  } finally {
    timeSaving.value = false
  }
}

const interfaces = computed(() => {
  const raw = settings.value.interfaces
  const skip = new Set(['br-lan', 'gfctun', 'gfc-ce', 'gfc-dns', 'br-trans', 'lo'])
  const slaves = settings.value.lan_bridge_ports
  if (Array.isArray(slaves)) {
    for (const n of slaves) skip.add(String(n))
  }
  return Array.isArray(raw) ? raw.map(String).filter((n) => !skip.has(n)) : []
})

// force=true：丢弃未保存编辑，强制用后端值覆盖表单（“刷新”按钮 / 保存成功后）。
async function load(force = false) {
  loading.value = true
  error.value = ''
  try {
    const res = await maintenanceApi.settings()
    if (res.ok) {
      settings.value = res.data
      pending.value = (res.data.proxy_mode_pending as Record<string, unknown>) || null
      if (!dirty.value || force) {
        suppressWatch = true
        form.value.proxy_mode = textValue(res.data.proxy_mode, 'gateway')
        initialMode.value = form.value.proxy_mode
        form.value.dns_domestic = textValue(res.data.dns_domestic, '')
        form.value.dns_domestic_secondary = textValue(res.data.dns_domestic_secondary, '')
        form.value.dns_intl = textValue(res.data.dns_intl, '')
        form.value.dns_intl_secondary = textValue(res.data.dns_intl_secondary, '')
        form.value.isp_port = textValue(res.data.isp_port, '')
        form.value.cpe_port = textValue(res.data.cpe_port, '')
        form.value.spare_ip = textValue(res.data.spare_ip, '')
        form.value.spare_prefix = textValue(res.data.spare_prefix, '32') || '32'
        form.value.spare_gateway = textValue(res.data.spare_gateway, '')
        form.value.dns_hijack = res.data.dns_hijack !== false
        const ex = res.data.dns_hijack_exclude
        form.value.dns_hijack_exclude = Array.isArray(ex) ? ex.join('\n') : textValue(ex, '')
        form.value.customer_hosts = Array.isArray(res.data.customer_hosts) ? (res.data.customer_hosts as string[]).join('\n') : ''
        suppressWatch = false
        dirty.value = false
      }
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

function describeResult(res: { ok: boolean; data?: Record<string, unknown>; error?: { message?: string } }, opts: { modeChanged: boolean }) {
  const routingApply = res.data?.routing_apply as { ok?: boolean; message?: string } | undefined
  if (routingApply && routingApply.ok === false) return routingApply.message ?? '代理模式应用失败'
  if (res.data?.synced === false) return `本地已保存，但同步控制平面失败：${res.data?.sync_error ?? '未知错误'}`
  if (res.data?.dns_reload && (res.data.dns_reload as { ok?: boolean }).ok === false) {
    return (res.data.dns_reload as { message?: string }).message ?? 'DNS 已保存，但重载失败'
  }
  if (res.data?.dataplane && (res.data.dataplane as { ok?: boolean }).ok === false) {
    return (res.data.dataplane as { message?: string }).message ?? '设置已保存，但数据面应用失败'
  }
  if (opts.modeChanged) return '设置已提交（模式切换请在超时前确认）'
  return '设置已保存'
}

// 保存部署形态与网络配置：仅当 proxy_mode 真正变化时进入确认/回滚流程。
// 不携带 DNS 字段，避免保存网络时误触发 DNS 重载。
async function saveNetwork() {
  networkSaving.value = true
  networkMessage.value = ''
  const modeChanged = form.value.proxy_mode !== initialMode.value
  try {
    const body: Record<string, unknown> = {}
    if (modeChanged) {
      body.proxy_mode = form.value.proxy_mode
      body.confirm_timeout_sec = 120
    }
    if (form.value.proxy_mode === 'bypass') {
      body.wan = {
        mode: 'static',
        address: form.value.wan_address,
        netmask: form.value.wan_netmask,
        gateway: form.value.wan_gateway,
      }
      body.customer_hosts_text = form.value.customer_hosts
    }
    if (form.value.proxy_mode === 'transparent') {
      body.isp_port = form.value.isp_port
      body.cpe_port = form.value.cpe_port
      body.spare_ip = form.value.spare_ip
      body.spare_prefix = Number(form.value.spare_prefix) || 32
      body.spare_gateway = form.value.spare_gateway
    }
    const res = await maintenanceApi.updateSettings(body)
    if (!res.ok) {
      networkMessage.value = res.error?.message ?? '保存失败'
      return
    }
    networkMessage.value = describeResult(res, { modeChanged })
    await load(true)
  } catch (err) {
    networkMessage.value = String(err)
  } finally {
    networkSaving.value = false
  }
}

// 保存 DNS 配置：只携带 DNS 字段，后端对 dns_hijack/exclude 变更单独写 dns-hijack.json
// 并重载 gfc-routing（三模式共用，关后 unbound 不停），不触碰部署形态与网络。
async function saveDNS() {
  dnsSaving.value = true
  dnsMessage.value = ''
  try {
    const body: Record<string, unknown> = {
      dns_hijack: form.value.dns_hijack,
      dns_hijack_exclude_text: form.value.dns_hijack_exclude,
      dns_domestic: form.value.dns_domestic,
      dns_domestic_secondary: form.value.dns_domestic_secondary,
      dns_intl: form.value.dns_intl,
      dns_intl_secondary: form.value.dns_intl_secondary,
    }
    const res = await maintenanceApi.updateSettings(body)
    if (!res.ok) {
      dnsMessage.value = res.error?.message ?? '保存失败'
      return
    }
    dnsMessage.value = describeResult(res, { modeChanged: false })
    await load(true)
  } catch (err) {
    dnsMessage.value = String(err)
  } finally {
    dnsSaving.value = false
  }
}

async function confirmMode() {
  networkMessage.value = ''
  try {
    const token = String(pending.value?.token || '')
    const res = await maintenanceApi.confirmProxyMode(token)
    networkMessage.value = res.ok ? '已确认' : (res.error?.message ?? '确认失败')
    await load(true)
  } catch (err) {
    networkMessage.value = String(err)
  }
}

async function rollbackMode() {
  networkMessage.value = ''
  try {
    const res = await maintenanceApi.rollbackProxyMode()
    networkMessage.value = res.ok ? '已回滚' : (res.error?.message ?? '回滚失败')
    await load(true)
  } catch (err) {
    networkMessage.value = String(err)
  }
}

function swapPorts() {
  const a = form.value.isp_port
  form.value.isp_port = form.value.cpe_port
  form.value.cpe_port = a
}

async function setLogLevel(level: string) {
  logSaving.value = true
  logMessage.value = ''
  try {
    const res = await maintenanceApi.updateSingboxLogging(level)
    logMessage.value = res.ok ? `sing-box 日志级别已切换为 ${level}` : (res.error?.message ?? '切换失败')
  } finally {
    logSaving.value = false
  }
}

onMounted(() => {
  load(true)
  loadTime()
  poll = setInterval(load, 5000)
})
onUnmounted(() => {
  if (poll) clearInterval(poll)
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div><h2>系统设置</h2><p>部署形态 / 网络、DNS、日志、设备时间分卡片独立保存，互不触发重载。模式切换仅设备 Web 可写，须确认，超时回滚；默认动作请在「策略 → 策略路由」页设置。</p></div>
      <button :disabled="loading" @click="load(true)">刷新</button>
    </header>

    <div class="card">
      <h3>部署形态与网络</h3>
      <label>部署形态
        <select v-model="form.proxy_mode">
          <option value="gateway">gateway 网关模式</option>
          <option value="bypass">bypass 旁路模式</option>
          <option value="transparent">transparent 透明模式</option>
        </select>
      </label>
      <p v-if="form.proxy_mode === 'gateway'" class="hint">网关 WAN 默认 DHCP。从旁路切回会清除手填的静态地址；透明切回会重新拉起 DHCP。PPPoE/静态仅在保持网关模式时通过「网络 → WAN」页设置。</p>
      <template v-if="form.proxy_mode === 'bypass'">
        <label>旁路 WAN IP<input v-model="form.wan_address" placeholder="例如 10.20.30.2" /></label>
        <label>旁路 WAN 掩码<input v-model="form.wan_netmask" placeholder="例如 255.255.255.0" /></label>
        <label>旁路 WAN 网关<input v-model="form.wan_gateway" placeholder="例如 10.20.30.1" /></label>
        <label>customer_hosts<textarea v-model="form.customer_hosts" rows="3" placeholder="每行一个 IPv4 或 CIDR" /></label>
      </template>
      <template v-if="form.proxy_mode === 'transparent'">
        <p class="hint">isp 接上游、cpe 接客户，编入 br-trans（无互联 IP）。管理 LAN 永不进该桥。已学到客户后不答 CE ARP。备用 IP 仅拔线或从未学到时使用。</p>
        <label>上游口 isp_port
          <select v-model="form.isp_port">
            <option value="">（选择网卡）</option>
            <option v-for="n in interfaces" :key="'isp-'+n" :value="n">{{ n }}</option>
          </select>
        </label>
        <label>客户口 cpe_port
          <select v-model="form.cpe_port">
            <option value="">（选择网卡）</option>
            <option v-for="n in interfaces" :key="'cpe-'+n" :value="n">{{ n }}</option>
          </select>
        </label>
        <button type="button" @click="swapPorts">对调 isp/cpe</button>
        <label>备用管理 IP<input v-model="form.spare_ip" placeholder="仅拔线/从未学到时出站；可空" /></label>
        <label>备用前缀长度<input v-model="form.spare_prefix" placeholder="32" /></label>
        <label>备用网关<input v-model="form.spare_gateway" placeholder="互联网关，可空" /></label>
        <p class="hint">学习 {{ textValue(settings.transparent_state, 'idle') }}　CE {{ textValue(settings.learned_ce, '-') }}　hitch {{ textValue(settings.hitch_mode, '-') }} {{ textValue(settings.hitch_ip, '-') }}　GFC DNS {{ textValue(settings.dns_vip, '172.31.253.53') }}</p>
      </template>
      <div v-if="pending" class="pending">
        已申请切换到 {{ pending.to_mode }}，剩余 {{ pending.seconds_left }} 秒未确认将回滚。
        <button type="button" @click="confirmMode">确认网络正常</button>
        <button type="button" @click="rollbackMode">立即回滚</button>
      </div>
      <div class="actions">
        <button :disabled="networkSaving" @click="saveNetwork">{{ networkSaving ? '保存中...' : '保存网络' }}</button>
        <span v-if="dirty" class="hint">有未保存的修改</span>
      </div>
      <p v-if="networkMessage" class="message">{{ networkMessage }}</p>
    </div>

    <div class="card">
      <h3>DNS 劫持与解析</h3>
      <label class="row"><input type="checkbox" v-model="form.dns_hijack" /> DNS 劫持（三种模式共用；关后 unbound 不停）</label>
      <p class="hint">关 = 停止抢客户发往非 GFC DNS 的 53：网关移除 LAN 重定向；透明移除电缆 53 窃取（仍保留 GFC DNS VIP 自愿入口）；旁路停止 WAN 客户侧窃取，但保留管理 LAN 小网关的本地解析。改完点下方“保存 DNS”生效。</p>
      <label>不劫持目的<textarea v-model="form.dns_hijack_exclude" rows="2" placeholder="内网权威 DNS IPv4，每行一个" /></label>
      <div class="action-switch">
        <span class="switch-label">默认动作</span>
        <span class="hint">已迁移至「策略 → 策略路由」页统一设置</span>
      </div>
      <label>国内 DNS 主<input v-model="form.dns_domestic" placeholder="例如 223.5.5.5" /></label>
      <label>国内 DNS 备<input v-model="form.dns_domestic_secondary" placeholder="例如 119.29.29.29" /></label>
      <label>国际 DNS 主<input v-model="form.dns_intl" placeholder="例如 1.1.1.1" /></label>
      <label>国际 DNS 备<input v-model="form.dns_intl_secondary" placeholder="可空，例如 9.9.9.9" /></label>
      <p class="hint">国际解析协议（DoH/明文）与回退开关在「网络 → DNS 服务 → 上游与分流」页配置；两处共用同一份设置。</p>
      <div class="actions">
        <button :disabled="dnsSaving" @click="saveDNS">{{ dnsSaving ? '保存中...' : '保存 DNS' }}</button>
      </div>
      <p v-if="dnsMessage" class="message">{{ dnsMessage }}</p>
    </div>

    <div class="card">
      <h3>sing-box 日志</h3>
      <p class="hint">切换日志级别立即生效，不影响网络与 DNS；历史日志保留原级别输出。</p>
      <div class="actions">
        <button :disabled="logSaving" @click="setLogLevel('error')">日志 error</button>
        <button :disabled="logSaving" @click="setLogLevel('info')">日志 info</button>
        <button :disabled="logSaving" @click="setLogLevel('debug')">日志 debug</button>
      </div>
      <p v-if="logMessage" class="message">{{ logMessage }}</p>
    </div>

    <div class="card">
      <h3>设备时间</h3>
      <p class="hint">
        当前：{{ textValue(timeInfo.local, '-') }}（UTC {{ textValue(timeInfo.utc, '-') }}）<span v-if="timeInfo.ntp_enabled">，NTP 已启用</span>
      </p>
      <label>时区
        <select v-model="tzName">
          <option v-for="o in tzOptions" :key="o.zone" :value="o.zone">{{ o.label }}</option>
        </select>
      </label>
      <p class="hint">切换后立即生效，新日志与系统时间按所选时区显示；历史日志保留原时间。NTP 已启用时，手动校准可能随同步再次调整。</p>
      <div class="actions">
        <button :disabled="timeSaving" @click="saveTimezone">保存时区</button>
        <button class="ghost" :disabled="timeSaving" @click="syncBrowserTime">用浏览器时间校准</button>
      </div>
      <p v-if="timeMessage" class="message">{{ timeMessage }}</p>
    </div>

    <p v-if="error" class="error">{{ error }}</p>
    <JsonBlock title="设置原始响应 /settings" :data="settings" />
  </section>
</template>

<style scoped>
.page{display:grid;gap:14px}.card{display:grid;gap:10px;background:var(--panel);border:1px solid var(--border);border-radius:10px;padding:12px;max-width:680px}.card h3{margin:0;font-size:14px}label{display:grid;gap:6px;color:var(--muted)}input,select,textarea{border:1px solid var(--border);border-radius:8px;padding:7px;background:#fff}.row{display:flex;align-items:center;gap:8px}.actions{display:flex;flex-wrap:wrap;gap:8px;align-items:center}button{border:0;border-radius:8px;padding:8px 12px;color:#fff;background:var(--brand);cursor:pointer}button.ghost{background:#fff;color:#475569;border:1px solid var(--border)}.message{color:var(--ok)}.error{color:var(--danger)}.hint{color:var(--muted);font-size:12px}.pending{border:1px solid var(--border);border-radius:8px;padding:8px;display:grid;gap:8px}.action-switch{display:flex;align-items:center;gap:10px}.switch-label{color:var(--muted)}
</style>
