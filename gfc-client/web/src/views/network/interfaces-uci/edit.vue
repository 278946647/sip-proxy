<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'
import { useNetworkGuard } from '../useNetworkGuard'
import GuardBanner from '../GuardBanner.vue'

const route = useRoute()
const router = useRouter()
const isCreate = computed(() => route.name === 'NetworkIfaceCreate')
const ifaceName = computed(() => (isCreate.value ? '' : String(route.params.name || '')))
// 仅 LAN 角色接口提供 DHCP 服务配置（dnsmasq 的 dhcp.<iface> 段）
const showDhcpTab = computed(() => !isCreate.value && form.value.role === 'lan')

const saving = ref(false)
const live = ref<Record<string, unknown>>({})
const loaded = ref(false)
const activeTab = ref<'general' | 'dhcp'>('general')
const { uci, pending, hasPending, pendingLeft, guardBusy, message, error, loadUci, confirm, rollback } = useNetworkGuard()

const form = ref({
  name: '',
  role: 'lan',
  ports: '',
  proto: 'dhcp',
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

const rawIfaces = computed(() => asArray(uci.value.interfaces).map(asRecord))
const current = computed(() => rawIfaces.value.find((r) => textValue(r.name) === ifaceName.value))

// 绑定设备候选：UCI 设备段（br-lan 等）+ 实时物理/虚拟网卡，去重后下拉选择
const deviceOptions = computed(() => {
  const opts = new Set<string>()
  for (const d of asArray(uci.value.devices)) {
    const n = textValue(asRecord(d).name)
    if (n) opts.add(n)
  }
  for (const it of asArray(live.value.interfaces)) {
    const n = textValue(asRecord(it).name) || textValue(asRecord(it).interface)
    if (n && n !== 'lo') opts.add(n)
  }
  if (form.value.device) opts.add(form.value.device)
  return [...opts].sort()
})

function dnsText(v: unknown): string {
  if (Array.isArray(v)) return v.map(String).filter(Boolean).join(', ')
  const s = textValue(v)
  return s === '-' ? '' : s
}

function fillForm() {
  if (isCreate.value) {
    loaded.value = true
    return
  }
  const raw = current.value
  if (!raw) return
  form.value = {
    name: textValue(raw.name),
    role: ifaceName.value.startsWith('lan') ? 'lan' : 'other',
    ports: '',
    proto: textValue(raw.proto) || 'dhcp',
    device: textValue(raw.device, '') || textValue(raw.ifname, ''),
    ipaddr: textValue(raw.ipaddr, ''),
    netmask: textValue(raw.netmask, ''),
    gateway: textValue(raw.gateway, ''),
    metric: raw.metric == null ? null : Number(raw.metric),
    mtu: raw.mtu == null ? null : Number(raw.mtu),
    dns: dnsText(raw.dns),
    pppoeUsername: textValue(raw.pppoe_username) === '-' ? '' : textValue(raw.pppoe_username),
    pppoePassword: '',
  }
  loaded.value = true
}

// —— LAN 的 DHCP 服务器（合并原 网络→DHCP 服务 页，直接写 dhcp.lan 段）——
const dhcpLoading = ref(false)
const dhcpSaving = ref(false)
const dhcpMsg = ref('')
const dhcpErr = ref('')
const dhcpForm = ref({
  enabled: true,
  gateway: '',
  start: '',
  end: '',
  leaseTime: '12h',
  dns: '',
  domain: '',
})

async function loadDhcp() {
  if (!showDhcpTab.value) return
  dhcpLoading.value = true
  dhcpErr.value = ''
  try {
    const res = await networkApi.ifaceDhcp(ifaceName.value)
    if (res.ok) {
      const d = res.data
      dhcpForm.value = {
        enabled: d.enabled !== false,
        gateway: textValue(d.gateway, ''),
        start: textValue(d.start, ''),
        end: textValue(d.end, ''),
        leaseTime: textValue(d.leaseTime, '12h'),
        dns: textValue(d.dns, ''),
        domain: textValue(d.domain, ''),
      }
    } else {
      dhcpErr.value = res.error?.message ?? '读取 DHCP 配置失败'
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
    const res = await networkApi.updateIfaceDhcp({
      name: ifaceName.value,
      enabled: dhcpForm.value.enabled,
      gateway: dhcpForm.value.gateway,
      start: dhcpForm.value.start,
      end: dhcpForm.value.end,
      leaseTime: dhcpForm.value.leaseTime,
      dns: dhcpForm.value.dns,
      domain: dhcpForm.value.domain,
    })
    dhcpMsg.value = res.ok ? 'DHCP 配置已写入并重载 dnsmasq。' : (res.error?.message ?? '保存失败')
    if (res.ok) await loadDhcp()
  } catch (err) {
    dhcpErr.value = String(err)
  } finally {
    dhcpSaving.value = false
  }
}

function switchTab(t: 'general' | 'dhcp') {
  activeTab.value = t
  if (t === 'dhcp') void loadDhcp()
}

async function load() {
  const [, liveRes] = await Promise.all([loadUci(), networkApi.interfaces()])
  if (liveRes.ok) live.value = liveRes.data
  if (!loaded.value) fillForm()
}

async function submit() {
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    const payload: Record<string, unknown> = {
      name: isCreate.value ? form.value.name.trim() : ifaceName.value,
      proto: form.value.proto,
      device: form.value.device,
      ipaddr: form.value.ipaddr,
      netmask: form.value.netmask,
      gateway: form.value.gateway,
      dns: form.value.dns.split(/[,，\s]+/).map((x) => x.trim()).filter(Boolean),
      confirm_timeout_sec: 90,
    }
    if (isCreate.value) payload.create = true
    payload.role = form.value.role
    if (form.value.role === 'lan' && form.value.ports.trim()) {
      payload.ports = form.value.ports.split(/[,，\s]+/).map((x) => x.trim()).filter(Boolean)
    }
    if (form.value.metric != null) payload.metric = form.value.metric
    if (form.value.mtu != null) payload.mtu = form.value.mtu
    if (form.value.proto === 'pppoe' || form.value.pppoeUsername) {
      payload.pppoe_username = form.value.pppoeUsername
      // 留空表示保持原密码不变
      if (form.value.pppoePassword) payload.pppoe_password = form.value.pppoePassword
    }
    const res = await networkApi.updateIface(payload)
    if (!res.ok) {
      error.value = res.error?.message ?? '保存失败'
      return
    }
    message.value = '接口配置已应用，请在倒计时内确认连通性；超时将自动回滚。'
    if (isCreate.value) {
      await router.replace(`/network/interfaces-uci/${encodeURIComponent(String(payload.name))}`)
    }
    await load()
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  await load()
  if (!isCreate.value) {
    const res = await networkApi.zones()
    if (res.ok) {
      const z = asArray(res.data.zones).map(asRecord).find((x) => textValue(x.name) === ifaceName.value)
      if (z) {
        form.value.role = textValue(z.role, form.value.role)
        form.value.ports = asArray(z.ports).map(String).join(', ')
        if (textValue(z.role) === 'lan') form.value.role = 'lan'
      }
    }
  }
  if (showDhcpTab.value && String(route.query.tab || '') === 'dhcp') switchTab('dhcp')
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>{{ isCreate ? '添加新接口' : `接口配置：${ifaceName}` }}</h2>
        <p>保存后立即写入 UCI 并重载接口。请在倒计时内确认设备仍可访问，超时自动回滚。</p>
      </div>
      <button @click="router.push('/network/interfaces-uci')">返回接口列表</button>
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

    <nav v-if="showDhcpTab" class="tabs">
      <button :class="{ on: activeTab === 'general' }" @click="switchTab('general')">常规设置</button>
      <button :class="{ on: activeTab === 'dhcp' }" @click="switchTab('dhcp')">DHCP 服务器</button>
    </nav>

    <section v-if="activeTab === 'general'" class="card form">
      <h3>基本设置</h3>
      <div class="grid">
        <label v-if="isCreate">接口名称
          <input v-model="form.name" placeholder="字母 / 数字 / 下划线，如 vpn0" :disabled="saving" />
        </label>
        <label>角色
          <select v-model="form.role" :disabled="saving">
            <option value="lan">LAN（内网，独立网桥/网段）</option>
            <option value="wan">WAN（外网）</option>
            <option value="other">其他</option>
          </select>
        </label>
        <label v-if="form.role === 'lan'">网桥成员口（可选）
          <input v-model="form.ports" placeholder="如 eth2, eth3（逗号分隔）" :disabled="saving" />
        </label>
        <label>协议
          <select v-model="form.proto" :disabled="saving">
            <option value="dhcp">DHCP 客户端</option>
            <option value="static">静态地址</option>
            <option value="pppoe">PPPoE</option>
            <option value="dhcpv6">DHCPv6 客户端</option>
            <option value="none">无协议</option>
          </select>
        </label>
        <label>绑定设备
          <select v-model="form.device" :disabled="saving">
            <option value="">不指定</option>
            <option v-for="d in deviceOptions" :key="d" :value="d">{{ d }}</option>
          </select>
        </label>
        <label v-if="form.proto === 'static'">IP 地址
          <input v-model="form.ipaddr" placeholder="如 192.168.10.1" :disabled="saving" />
        </label>
        <label v-if="form.proto === 'static'">掩码
          <input v-model="form.netmask" placeholder="255.255.255.0" :disabled="saving" />
        </label>
        <label v-if="form.proto === 'static'">网关
          <input v-model="form.gateway" placeholder="可选" :disabled="saving" />
        </label>
        <label>Metric
          <input v-model.number="form.metric" type="number" min="0" :disabled="saving" />
        </label>
        <label>MTU
          <input v-model.number="form.mtu" type="number" min="576" max="9000" :disabled="saving" />
        </label>
        <label class="wide">DNS 服务器
          <input v-model="form.dns" placeholder="多个用逗号分隔，如 223.5.5.5, 1.1.1.1" :disabled="saving" />
        </label>
        <template v-if="form.proto === 'pppoe'">
          <label>PPPoE 账号
            <input v-model="form.pppoeUsername" :disabled="saving" />
          </label>
          <label>PPPoE 密码
            <input v-model="form.pppoePassword" type="password" placeholder="留空表示不修改" :disabled="saving" />
          </label>
        </template>
      </div>
      <p v-if="form.role === 'lan'" class="hint">
        角色为 LAN 且绑定设备留空时，将自动创建独立网桥 <code>br-&lt;接口名&gt;</code> 并分配到新网段；
        每个 LAN 必须是独立网桥，不能与其他 LAN 共用同一网桥（否则无法按接口区分策略与 DHCP）。
      </p>
      <div class="actions">
        <button class="primary" :disabled="saving || hasPending" @click="submit">{{ saving ? '应用中...' : '保存并应用' }}</button>
        <button class="ghost" :disabled="saving" @click="router.push('/network/interfaces-uci')">取消</button>
      </div>
    </section>

    <section v-else class="card form">
      <h3>DHCP 服务器（{{ ifaceName }}）</h3>
      <p class="hint">为本接口下的客户端自动分配地址。关闭后仅保留静态租约；保存立即写入 UCI 并重载 dnsmasq（不重启网络）。</p>
      <div v-if="dhcpMsg" class="notice ok">{{ dhcpMsg }}</div>
      <div v-if="dhcpErr" class="notice err">{{ dhcpErr }}</div>

      <label class="switch-row">
        <span>启用 DHCP 服务器</span>
        <span class="switch">
          <input v-model="dhcpForm.enabled" type="checkbox" :disabled="dhcpSaving || dhcpLoading" />
          <span>{{ dhcpForm.enabled ? '已启用' : '已停用' }}</span>
        </span>
      </label>

      <div v-if="dhcpForm.enabled" class="grid">
        <label>网关地址
          <input v-model="dhcpForm.gateway" placeholder="如 192.168.68.1" :disabled="dhcpSaving" />
        </label>
        <label>地址池起始
          <input v-model="dhcpForm.start" placeholder="如 192.168.68.100" :disabled="dhcpSaving" />
        </label>
        <label>地址池结束
          <input v-model="dhcpForm.end" placeholder="如 192.168.68.249" :disabled="dhcpSaving" />
        </label>
        <label>DNS 服务器
          <input v-model="dhcpForm.dns" placeholder="如 192.168.68.1" :disabled="dhcpSaving" />
        </label>
        <label>租约时间
          <input v-model="dhcpForm.leaseTime" placeholder="12h" :disabled="dhcpSaving" />
        </label>
        <label>本地域
          <input v-model="dhcpForm.domain" placeholder="可选，如 lan" :disabled="dhcpSaving" />
        </label>
      </div>

      <div class="actions">
        <button class="primary" :disabled="dhcpSaving || dhcpLoading" @click="saveDhcp">{{ dhcpSaving ? '保存中...' : '保存 DHCP 配置' }}</button>
        <button class="ghost" :disabled="dhcpSaving || dhcpLoading" @click="loadDhcp">{{ dhcpLoading ? '读取中...' : '重新读取' }}</button>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; grid-template-columns: minmax(0, 1fr); }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: #64748b; font-size: 13px; }
.page-head button { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 6px 12px; cursor: pointer; }
.tabs { display: flex; gap: 6px; border-bottom: 1px solid #e2e8f0; }
.tabs button { border: none; background: transparent; padding: 9px 14px; cursor: pointer; color: #64748b; font-size: 13px; border-bottom: 2px solid transparent; }
.tabs button.on { color: #0069d6; border-bottom-color: #0069d6; font-weight: 600; }
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 8px; padding: 16px; }
.card h3 { margin: 0 0 12px; font-size: 15px; }
.grid { display: grid; gap: 12px; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); }
.grid .wide { grid-column: 1 / -1; }
label { display: grid; gap: 6px; font-size: 13px; color: #334155; }
input, select { border: 1px solid #cbd5e1; border-radius: 6px; padding: 7px 10px; font-size: 13px; }
.actions { display: flex; gap: 10px; margin-top: 16px; }
.primary { background: #0069d6; color: #fff; border: none; border-radius: 6px; padding: 8px 16px; cursor: pointer; }
.ghost { background: #fff; border: 1px solid #cbd5e1; border-radius: 6px; padding: 8px 16px; cursor: pointer; }
button:disabled { opacity: .6; cursor: not-allowed; }
.notice { border-radius: 8px; padding: 10px 12px; font-size: 13px; }
.notice.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.notice.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
.hint { margin: 0 0 14px; font-size: 12px; color: #64748b; }
.switch-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 12px; background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; margin-bottom: 14px; }
.switch-row > span:first-child { font-weight: 600; color: #334155; }
.switch { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: #475569; }
</style>
