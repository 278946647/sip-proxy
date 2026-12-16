<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

interface RouteRow {
  idx: number
  destination: string
  gateway: string
  iface: string
  metric: number
  comment: string
  source: 'platform' | 'manual'
  enabled: boolean
}

function srcOf(v: unknown): 'platform' | 'manual' {
  return textValue(v) === 'platform' ? 'platform' : 'manual'
}
function enabledOf(v: unknown): boolean {
  return v !== false && String(v ?? '').toLowerCase() !== 'false'
}

const loading = ref(false)
const saving = ref(false)
const message = ref('')
const error = ref('')
const routes = ref<Record<string, unknown>>({})
const uci = ref<Record<string, unknown>>({})
const live = ref<Record<string, unknown>>({})

const search = ref('')
const family = ref<'4' | '6'>('4')
const selected = ref<number | null>(null) // original index in routes.value.routes

// 表单：新增 / 编辑 / 克隆
const showForm = ref(false)
const formMode = ref<'new' | 'edit'>('new')
const form = ref({ destination: '', gateway: '', iface: '', metric: 100, comment: '', enabled: true })

const rows = computed<RouteRow[]>(() =>
  asArray(routes.value.routes).map((it, idx) => {
    const r = asRecord(it)
    return {
      idx,
      destination: textValue(r.destination) || textValue(r.target),
      gateway: textValue(r.gateway),
      iface: textValue(r.interface) || textValue(r.device),
      metric: Number(r.metric) || 0,
      comment: textValue(r.comment),
      source: srcOf(r.source),
      enabled: enabledOf(r.enabled),
    }
  }),
)

const filtered = computed<RouteRow[]>(() => {
  const kw = search.value.trim().toLowerCase()
  return rows.value.filter((r) => {
    const isV6 = r.destination.includes(':')
    if (family.value === '6' && !isV6) return false
    if (family.value === '4' && isV6) return false
    if (!kw) return true
    return (r.destination + r.gateway + r.iface + r.comment).toLowerCase().includes(kw)
  })
})

function snapshot(): Array<Record<string, unknown>> {
  return asArray(routes.value.routes).map((it) => {
    const r = asRecord(it)
    return {
      destination: textValue(r.destination) || textValue(r.target),
      gateway: textValue(r.gateway),
      interface: textValue(r.interface),
      device: textValue(r.device),
      kind: textValue(r.kind, ''),
      metric: Number(r.metric) || 100,
      comment: textValue(r.comment),
      source: srcOf(r.source),
      enabled: enabledOf(r.enabled),
    }
  })
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await networkApi.routes()
    if (res.ok) {
      routes.value = res.data
      selected.value = null
    }
  } catch (err) {
    // 后端 500 会带 error.message（如"device awg0 not found"），优先展示它而不是裸 AxiosError
    error.value = (err as any)?.response?.data?.error?.message || String(err)
  } finally {
    loading.value = false
  }
}

async function save(next: Array<Record<string, unknown>>) {
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    const res = await networkApi.updateRoutes({ routes: next })
    if (res.ok) {
      message.value = '静态路由已保存并应用。'
    } else {
      error.value = res.error?.message ?? '保存失败'
    }
  } catch (err) {
    // 保存会同步重启 network/dnsmasq/gfc-routing；即使超时或报错，配置也可能已经落盘。
    // 因此统一回读一次真实状态，避免页面停在旧列表造成"加了却没生效"的误判。
    const beMsg = (err as any)?.response?.data?.error?.message
    error.value = beMsg || String(err)
  } finally {
    await load()
    saving.value = false
  }
}

function startNew() {
  formMode.value = 'new'
  form.value = { destination: '', gateway: '', iface: '', metric: 100, comment: '', enabled: true }
  showForm.value = true
}

function startEdit() {
  if (selected.value === null) return
  const r = rows.value[selected.value]
  if (!r) return
  formMode.value = 'edit'
  form.value = { destination: r.destination, gateway: r.gateway, iface: r.iface, metric: r.metric, comment: r.comment, enabled: r.enabled }
  showForm.value = true
}

function startClone() {
  if (selected.value === null) return
  const r = rows.value[selected.value]
  if (!r) return
  formMode.value = 'new'
  form.value = { destination: r.destination, gateway: r.gateway, iface: r.iface, metric: r.metric, comment: (r.comment ? r.comment + ' ' : '') + '(克隆)', enabled: true }
  showForm.value = true
}

function cancelForm() {
  showForm.value = false
}

async function submitForm() {
  if (!form.value.destination.trim()) {
    error.value = '请填写目标网段'
    return
  }
  if (!form.value.gateway.trim() && !form.value.iface) {
    error.value = '请填写下一跳网关或选择出接口'
    return
  }
  const next = snapshot()
  const prevRow = formMode.value === 'edit' && selected.value !== null ? asRecord(asArray(routes.value.routes)[selected.value]) : null
  // 编辑时保留原有的下发方式：kind=dev 的路由一旦被误判回 UCI route，
  // netifd 不认裸设备接口，路由会静默消失。仅当接口未改动时才沿用。
  const prevIsDev = textValue(prevRow?.kind) === 'dev' && textValue(prevRow?.interface, '') === form.value.iface
  const isDev = !!form.value.iface && (prevIsDev || !uciIfaceNames.value.has(form.value.iface))
  const item: Record<string, unknown> = {
    destination: form.value.destination.trim(),
    gateway: form.value.gateway.trim(),
    interface: form.value.iface,
    device: isDev ? form.value.iface : '',
    kind: isDev ? 'dev' : '',
    metric: Number(form.value.metric) || 100,
    comment: form.value.comment.trim(),
    enabled: form.value.enabled,
  }
  if (formMode.value === 'edit' && selected.value !== null) {
    const prev = next[selected.value]
    item.source = prev && (prev as any).source === 'platform' ? 'platform' : 'manual'
    next[selected.value] = item
  } else {
    item.source = 'manual'
    next.push(item)
  }
  await save(next)
  if (!error.value) showForm.value = false
}

async function removeSelected() {
  if (selected.value === null) return
  const r = rows.value[selected.value]
  if (!r) return
  if (!window.confirm(`确认删除路由 ${r.destination || r.gateway} ？`)) return
  const next = snapshot()
  next.splice(selected.value, 1)
  selected.value = null
  await save(next)
}

function toggleRow(idx: number) {
  selected.value = selected.value === idx ? null : idx
}

const uciIfaceNames = computed(() => new Set(
  asArray(uci.value.interfaces)
    .map((it) => textValue(asRecord(it).name))
    .filter((n) => n && n !== 'loopback'),
))

const ifaceOptions = computed(() => {
  const opts: Array<{ value: string; label: string }> = []
  const seen = new Set<string>()
  for (const it of asArray(uci.value.interfaces)) {
    const r = asRecord(it)
    const name = textValue(r.name)
    if (!name || name === 'loopback') continue
    seen.add(name)
    const dev = textValue(r.device)
    opts.push({ value: name, label: dev ? `${name}（${dev}）` : name })
  }
  // 虚拟隧道设备（awg0 / gfctun 等）不是 UCI 逻辑接口，但与 UCI 设备同列可选，按裸设备路由下发。
  for (const it of asArray(live.value.interfaces)) {
    const r = asRecord(it)
    const name = textValue(r.name) || textValue(r.interface)
    if (!name || name === 'lo' || seen.has(name)) continue
    if (/^(ifb|veth|docker)/.test(name)) continue
    seen.add(name)
    opts.push({ value: name, label: `${name}（虚拟设备）` })
  }
  return opts
})

onMounted(async () => {
  const [routesRes, uciRes, liveRes] = await Promise.all([networkApi.routes(), networkApi.uci(), networkApi.interfaces()])
  if (routesRes.ok) routes.value = routesRes.data
  if (uciRes.ok) uci.value = uciRes.data
  if (liveRes.ok) live.value = liveRes.data
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>静态路由</h2>
        <p>维护静态路由。目标网段使用 CIDR；接口下拉同时列出真实设备（含 awg0/gfctun 等隧道），选择虚拟设备时按裸设备路由下发。启用/停用请选中该行后点「编辑」修改。</p>
      </div>
    </header>

    <div v-if="message" class="notice ok">{{ message }}</div>
    <div v-if="error" class="notice err">{{ error }}</div>

    <section class="card">
      <div class="toolbar">
        <div class="tb-left">
          <button class="primary" @click="startNew">＋ 新建</button>
          <button class="ghost" :disabled="selected === null || saving" @click="startEdit">编辑</button>
          <button class="ghost" :disabled="selected === null || saving" @click="startClone">克隆</button>
          <button class="ghost danger" :disabled="selected === null || saving" @click="removeSelected">删除</button>
          <span class="legend">
            <span class="dot platform"></span>平台下发
            <span class="dot manual"></span>本地编辑
          </span>
        </div>
        <div class="tb-right">
          <div class="seg">
            <button :class="{ on: family === '4' }" @click="family = '4'">IPv4</button>
            <button :class="{ on: family === '6' }" @click="family = '6'">IPv6</button>
          </div>
          <input v-model="search" class="search" placeholder="搜索 目标 / 网关 / 接口 / 注释" />
        </div>
      </div>

      <table>
        <thead>
          <tr>
            <th class="col-chk"></th>
            <th>目标地址</th>
            <th>网关 IP</th>
            <th>接口</th>
            <th class="col-metric">Metric</th>
            <th class="col-status">状态</th>
            <th>来源</th>
            <th>注释</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="r in filtered"
            :key="r.idx"
            :class="['src-' + r.source, { sel: selected === r.idx, off: !r.enabled }]"
            @click="toggleRow(r.idx)"
          >
            <td class="col-chk" @click.stop><input type="checkbox" :checked="selected === r.idx" @change="toggleRow(r.idx)" /></td>
            <td class="mono">{{ r.destination || '-' }}</td>
            <td class="mono">{{ r.gateway || '-' }}</td>
            <td>{{ r.iface || '默认(wan)' }}</td>
            <td class="col-metric">{{ r.metric }}</td>
            <td class="col-status">
              <span class="state-badge" :class="r.enabled ? 'on' : 'off'">{{ r.enabled ? '已启用' : '已停用' }}</span>
            </td>
            <td><span class="src-badge" :class="r.source">{{ r.source === 'platform' ? '平台下发' : '本地编辑' }}</span></td>
            <td class="comment">{{ r.comment || '-' }}</td>
          </tr>
          <tr v-if="!filtered.length"><td colspan="8" class="empty">{{ search || family === '6' ? '没有匹配的路由' : '暂无静态路由，点击「新建」添加。' }}</td></tr>
        </tbody>
      </table>
    </section>

    <section v-if="showForm" class="card form">
      <h3>{{ formMode === 'edit' ? '编辑静态路由' : '新建静态路由' }}</h3>
      <div class="grid">
        <label>目标网段 <span class="req">*</span>
          <input v-model="form.destination" placeholder="10.10.0.0/16" :disabled="saving" />
        </label>
        <label>网关 IP
          <input v-model="form.gateway" placeholder="可留空（指向设备的直连路由）" :disabled="saving" />
        </label>
        <label>接口
          <select v-model="form.iface" :disabled="saving">
            <option value="">默认（wan）</option>
            <option v-for="o in ifaceOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
        </label>
        <label>Metric
          <input v-model.number="form.metric" type="number" min="0" max="4294967295" :disabled="saving" />
        </label>
        <label class="switch-row">状态
          <label class="switch"><input v-model="form.enabled" type="checkbox" :disabled="saving" /><span>{{ form.enabled ? '启用' : '停用' }}</span></label>
        </label>
        <label class="full">注释
          <input v-model="form.comment" placeholder="可选，说明用途" :disabled="saving" />
        </label>
      </div>
      <div class="actions">
        <button class="primary" :disabled="saving" @click="submitForm">{{ saving ? '保存中...' : '保存' }}</button>
        <button class="ghost" :disabled="saving" @click="cancelForm">取消</button>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: #64748b; font-size: 13px; }
button { border: 0; border-radius: 6px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
button.primary { color: #fff; background: var(--brand, #2563eb); }
button.ghost { background: #f1f5f9; color: #334155; }
button.ghost.danger { color: var(--danger, #dc2626); }
button:disabled { opacity: .5; cursor: not-allowed; }
.card { background: var(--panel, #fff); border: 1px solid var(--border, #e2e8f0); border-radius: 8px; overflow: auto; }
.toolbar { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px; padding: 10px 12px; border-bottom: 1px solid var(--border, #e2e8f0); background: #f8fafc; }
.tb-left { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.tb-right { display: flex; align-items: center; gap: 10px; }
.legend { display: inline-flex; align-items: center; gap: 6px; margin-left: 8px; font-size: 12px; color: #64748b; }
.legend .dot { display: inline-block; width: 10px; height: 10px; border-radius: 2px; }
.legend .dot.platform { background: #2563eb; }
.legend .dot.manual { background: #16a34a; }
.seg { display: inline-flex; border: 1px solid var(--border, #cbd5e1); border-radius: 6px; overflow: hidden; }
.seg button { background: #fff; color: #475569; border-radius: 0; padding: 6px 12px; }
.seg button.on { background: var(--brand, #2563eb); color: #fff; }
.search { border: 1px solid var(--border, #cbd5e1); border-radius: 6px; padding: 6px 9px; font-size: 13px; min-width: 220px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 9px 12px; border-bottom: 1px solid var(--border, #e2e8f0); text-align: left; font-size: 13px; }
th { color: var(--muted, #64748b); font-weight: 600; background: #f8fafc; white-space: nowrap; }
tbody tr { cursor: pointer; }
tbody tr.sel { background: #eff6ff; }
tbody tr.off { opacity: .55; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.comment { color: #475569; max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.col-chk { width: 36px; text-align: center; }
.col-metric { width: 80px; text-align: center; }
.col-status { width: 92px; }
.state-badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; font-weight: 600; white-space: nowrap; }
.state-badge.on { background: #dcfce7; color: #15803d; }
.state-badge.off { background: #f1f5f9; color: #64748b; }
.empty { text-align: center; color: var(--muted, #64748b); padding: 24px; cursor: default; }
.switch { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: #475569; cursor: pointer; }
.switch input { cursor: pointer; }
.src-badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; font-weight: 600; white-space: nowrap; }
.src-badge.platform { background: #dbeafe; color: #1d4ed8; }
.src-badge.manual { background: #dcfce7; color: #15803d; }
tbody tr.src-platform { border-left: 3px solid #2563eb; }
tbody tr.src-manual { border-left: 3px solid #16a34a; }
.form h3 { margin: 0; padding: 10px 14px; border-bottom: 1px solid var(--border, #e2e8f0); font-size: 14px; background: #f8fafc; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 14px; padding: 14px; }
.grid .full { grid-column: 1 / -1; }
.switch-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
label { display: grid; gap: 5px; color: #334155; font-size: 13px; }
.req { color: var(--danger, #dc2626); }
input, select { border: 1px solid var(--border, #e2e8f0); border-radius: 6px; padding: 7px 9px; background: #fff; font-size: 13px; }
.actions { display: flex; gap: 10px; padding: 0 14px 14px; }
.notice { padding: 8px 12px; border-radius: 6px; font-size: 13px; }
.notice.ok { background: #f0fdf4; border: 1px solid #bbf7d0; color: #15803d; }
.notice.err { background: #fef2f2; border: 1px solid #fecaca; color: #dc2626; }
</style>
