<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'
import { useNetworkGuard } from '../useNetworkGuard'
import GuardBanner from '../GuardBanner.vue'

const route = useRoute()
const router = useRouter()
const isCreate = computed(() => route.name === 'NetworkDeviceCreate')
const deviceName = computed(() => (isCreate.value ? '' : String(route.params.name || '')))

const saving = ref(false)
const live = ref<Record<string, unknown>>({})
const loaded = ref(false)
const { uci, pending, hasPending, pendingLeft, guardBusy, message, error, loadUci, confirm, rollback } = useNetworkGuard()

const form = ref({
  name: '',
  deviceType: 'bridge',
  ports: [] as string[],
  mtu: '',
  macaddr: '',
  txqueuelen: '',
  ipv6: '',
})

function portsOf(v: unknown): string[] {
  if (Array.isArray(v)) return v.map(String).filter(Boolean)
  const s = textValue(v, '')
  return s ? s.split(/\s+/).filter(Boolean) : []
}

const current = computed(() => asArray(uci.value.devices).map(asRecord)
  .find((r) => textValue(r.name) === deviceName.value))

const isBridge = computed(() => (isCreate.value ? form.value.deviceType === 'bridge' : textValue(current.value?.type) === 'bridge'))

// 候选端口：实时网卡中的以太网口（排除网桥自身）
const portCandidates = computed(() => {
  const list = asArray(live.value.interfaces).map((it) => {
    const r = asRecord(it)
    const name = textValue(r.name) || textValue(r.interface)
    const t = (textValue(r.type) || '').toLowerCase()
    const isEther = t === 'ether' || t === 'ethernet' || /^(eth|usb|lan|wan)\d/i.test(name)
    return { name, isEther }
  }).filter((x) => x.name && x.isEther).map((x) => x.name)
  for (const p of form.value.ports) if (!list.includes(p)) list.push(p)
  return list
})

function fillForm() {
  if (isCreate.value) {
    loaded.value = true
    return
  }
  const raw = current.value
  if (!raw) return
  form.value = {
    name: textValue(raw.name),
    deviceType: textValue(raw.type) || 'bridge',
    ports: portsOf(raw.ports),
    mtu: textValue(raw.mtu, ''),
    macaddr: textValue(raw.macaddr, ''),
    txqueuelen: textValue(raw.txqueuelen, ''),
    ipv6: textValue(raw.ipv6, ''),
  }
  loaded.value = true
}

async function load() {
  const [, liveRes] = await Promise.all([loadUci(), networkApi.interfaces()])
  if (liveRes.ok) live.value = liveRes.data
  if (!loaded.value) fillForm()
}

function togglePort(name: string) {
  form.value.ports = form.value.ports.includes(name)
    ? form.value.ports.filter((p) => p !== name)
    : [...form.value.ports, name]
}

async function submit() {
  if (isBridge.value && !form.value.ports.length) {
    error.value = '网桥至少需要保留一个端口'
    return
  }
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    const payload: Record<string, unknown> = {
      name: isCreate.value ? form.value.name.trim() : deviceName.value,
      mtu: form.value.mtu,
      macaddr: form.value.macaddr,
      txqueuelen: form.value.txqueuelen,
      ipv6: form.value.ipv6,
      confirm_timeout_sec: 90,
    }
    if (isCreate.value) {
      payload.create = true
      payload.device_type = form.value.deviceType
    }
    if (isBridge.value) payload.ports = form.value.ports
    const res = await networkApi.updateDevice(payload)
    if (!res.ok) {
      error.value = res.error?.message ?? '保存失败'
      return
    }
    message.value = '设备配置已应用，请在倒计时内确认连通性；超时将自动回滚。'
    if (isCreate.value) {
      await router.replace(`/network/devices/${encodeURIComponent(String(payload.name))}`)
    }
    await load()
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

onMounted(() => { void load() })
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>{{ isCreate ? '添加设备配置' : `设备参数设置：${deviceName}` }}</h2>
        <p>设备类型 / 网桥端口 / MTU / MAC / TX 队列 / IPv6。保存后需确认连通性，超时自动回滚。</p>
      </div>
      <button @click="router.push('/network/devices')">返回设备列表</button>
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

    <section class="card form">
      <h3>常规设备配置</h3>
      <div class="grid">
        <label>设备类型
          <select v-model="form.deviceType" :disabled="saving || !isCreate">
            <option value="bridge">网桥设备 (bridge)</option>
          </select>
        </label>
        <label>设备名
          <input v-model="form.name" placeholder="如 br-guest" :disabled="saving || !isCreate" />
        </label>
        <label>MTU
          <input v-model="form.mtu" type="number" min="576" max="9000" placeholder="留空为默认 1500" :disabled="saving" />
        </label>
        <label>MAC 地址
          <input v-model="form.macaddr" placeholder="留空为设备默认 MAC" :disabled="saving" />
        </label>
        <label>TX 队列长度
          <input v-model="form.txqueuelen" type="number" min="0" placeholder="留空为默认 1000" :disabled="saving" />
        </label>
        <label>IPv6
          <select v-model="form.ipv6" :disabled="saving">
            <option value="">默认</option>
            <option value="1">启用</option>
            <option value="0">禁用</option>
          </select>
        </label>
      </div>

      <template v-if="isBridge">
        <h3 class="sub">网桥端口</h3>
        <p class="hint">勾选要加入网桥的物理端口。注意：把 WAN 上联口勾进网桥可能导致断网。</p>
        <div class="ports">
          <label v-for="p in portCandidates" :key="p" class="port-item">
            <input type="checkbox" :checked="form.ports.includes(p)" :disabled="saving" @change="togglePort(p)" />
            <span class="mono">{{ p }}</span>
          </label>
          <span v-if="!portCandidates.length" class="muted">暂无可选物理端口</span>
        </div>
      </template>

      <div class="actions">
        <button class="primary" :disabled="saving || hasPending" @click="submit">{{ saving ? '应用中...' : '保存并应用' }}</button>
        <button class="ghost" :disabled="saving" @click="router.push('/network/devices')">取消</button>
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
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 8px; padding: 16px; }
.card h3 { margin: 0 0 12px; font-size: 15px; }
.card h3.sub { margin-top: 18px; }
.grid { display: grid; gap: 12px; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); }
label { display: grid; gap: 6px; font-size: 13px; color: #334155; }
input, select { border: 1px solid #cbd5e1; border-radius: 6px; padding: 7px 10px; font-size: 13px; }
.hint { color: #b45309; font-size: 12px; margin: 0 0 10px; }
.ports { display: flex; flex-wrap: wrap; gap: 10px; }
.port-item { display: flex; align-items: center; gap: 6px; border: 1px solid #e2e8f0; border-radius: 6px; padding: 6px 10px; cursor: pointer; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.muted { color: #94a3b8; font-size: 13px; }
.actions { display: flex; gap: 10px; margin-top: 16px; }
.primary { background: #0069d6; color: #fff; border: none; border-radius: 6px; padding: 8px 16px; cursor: pointer; }
.ghost { background: #fff; border: 1px solid #cbd5e1; border-radius: 6px; padding: 8px 16px; cursor: pointer; }
button:disabled { opacity: .6; cursor: not-allowed; }
.notice { border-radius: 8px; padding: 10px 12px; font-size: 13px; }
.notice.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.notice.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
</style>
