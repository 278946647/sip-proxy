<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { asArray, asRecord, textValue } from '@/utils/data'

interface RouteRow {
  destination: string
  gateway: string
  iface: string
  metric: number
  comment: string
  source: 'platform' | 'manual'
}

function srcOf(v: unknown): 'platform' | 'manual' {
  return textValue(v) === 'platform' ? 'platform' : 'manual'
}

const loading = ref(false)
const saving = ref(false)
const message = ref('')
const error = ref('')
const routes = ref<Record<string, unknown>>({})
const uci = ref<Record<string, unknown>>({})
const editing = ref(-1)
const form = ref({ destination: '', gateway: '', iface: '', metric: 100, comment: '' })

const rows = computed<RouteRow[]>(() =>
  asArray(routes.value.routes).map((it) => {
    const r = asRecord(it)
    return {
      destination: textValue(r.destination) || textValue(r.target),
      gateway: textValue(r.gateway),
      iface: textValue(r.interface),
      metric: Number(r.metric) || 0,
      comment: textValue(r.comment),
      source: srcOf(r.source),
    }
  }),
)

function snapshot(): Array<Record<string, unknown>> {
  return asArray(routes.value.routes).map((it) => {
    const r = asRecord(it)
    return {
      destination: textValue(r.destination) || textValue(r.target),
      gateway: textValue(r.gateway),
      interface: textValue(r.interface),
      metric: Number(r.metric) || 100,
      comment: textValue(r.comment),
      source: srcOf(r.source),
    }
  })
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await networkApi.routes()
    if (res.ok) routes.value = res.data
  } catch (err) {
    error.value = String(err)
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
    message.value = res.ok ? '静态路由已保存并应用。' : res.error?.message ?? '保存失败'
    if (res.ok) await load()
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

function startNew() {
  editing.value = -1
  form.value = { destination: '', gateway: '', iface: '', metric: 100, comment: '' }
}

function startEdit(i: number) {
  editing.value = i
  form.value = { ...rows.value[i] }
}

function cancel() {
  startNew()
}

async function submit() {
  if (!form.value.destination.trim() || !form.value.gateway.trim()) {
    error.value = '请填写目标网段和下一跳'
    return
  }
  const next = snapshot()
  const item: Record<string, unknown> = {
    destination: form.value.destination.trim(),
    gateway: form.value.gateway.trim(),
    interface: form.value.iface,
    metric: Number(form.value.metric) || 100,
    comment: form.value.comment.trim(),
  }
  if (editing.value >= 0) {
    // 编辑时保留原来源（平台下发的不因本地编辑而变成 manual）
    const prev = next[editing.value]
    item.source = prev && (prev as any).source === 'platform' ? 'platform' : 'manual'
    next[editing.value] = item
  } else {
    item.source = 'manual'
    next.push(item)
  }
  await save(next)
  if (!error.value) startNew()
}

async function remove(i: number) {
  const next = snapshot()
  next.splice(i, 1)
  await save(next)
  if (editing.value === i) startNew()
}

const ifaceOptions = computed(() =>
  asArray(uci.value.interfaces)
    .map((it) => asRecord(it))
    .filter((r) => textValue(r.name) && textValue(r.name) !== 'loopback')
    .map((r) => {
      const name = textValue(r.name)
      const dev = textValue(r.device)
      return { value: name, label: dev ? `${name}（${dev}）` : name }
    }),
)

onMounted(async () => {
  const [routesRes, uciRes] = await Promise.all([networkApi.routes(), networkApi.uci()])
  if (routesRes.ok) routes.value = routesRes.data
  if (uciRes.ok) uci.value = uciRes.data
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>静态路由</h2>
        <p>维护设备侧静态路由，保存即写入 UCI 并应用。目标网段使用 CIDR（如 10.10.0.0/16）。</p>
        <p class="legend">
          <span class="dot platform"></span>平台下发
          <span class="dot manual"></span>本地编辑
          <span class="legend-note">（平台下发的路由由控制端同步，本地编辑不会改变其来源）</span>
        </p>
      </div>
      <button class="primary" @click="startNew">+ 新增</button>
    </header>

    <div v-if="message" class="notice ok">{{ message }}</div>
    <div v-if="error" class="notice err">{{ error }}</div>

    <section class="card">
      <table>
        <thead>
          <tr><th>目标网段</th><th>下一跳</th><th>出接口</th><th>Metric</th><th>来源</th><th>注释</th><th class="ops">操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="(r, i) in rows" :key="i" :class="['src-' + r.source, { editing: editing === i }]">
            <td class="mono">{{ r.destination || '-' }}</td>
            <td class="mono">{{ r.gateway || '-' }}</td>
            <td>{{ r.iface || '默认' }}</td>
            <td>{{ r.metric }}</td>
            <td><span class="src-badge" :class="r.source">{{ r.source === 'platform' ? '平台下发' : '本地编辑' }}</span></td>
            <td class="comment">{{ r.comment || '-' }}</td>
            <td class="ops">
              <button class="link" :disabled="saving" @click="startEdit(i)">编辑</button>
              <button class="link danger" :disabled="saving" @click="remove(i)">删除</button>
            </td>
          </tr>
          <tr v-if="!rows.length"><td colspan="7" class="empty">暂无静态路由，点击右上角「新增」添加。</td></tr>
        </tbody>
      </table>
    </section>

    <section class="card form">
      <h3>{{ editing >= 0 ? '编辑静态路由' : '新增静态路由' }}</h3>
      <div class="grid">
        <label>目标网段 <span class="req">*</span>
          <input v-model="form.destination" placeholder="10.10.0.0/16" :disabled="saving" />
        </label>
        <label>下一跳 <span class="req">*</span>
          <input v-model="form.gateway" placeholder="192.168.68.254" :disabled="saving" />
        </label>
        <label>出接口
          <select v-model="form.iface" :disabled="saving">
            <option value="">默认（wan）</option>
            <option v-for="o in ifaceOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
        </label>
        <label>Metric
          <input v-model.number="form.metric" type="number" min="0" max="4294967295" :disabled="saving" />
        </label>
        <label class="full">注释
          <input v-model="form.comment" placeholder="可选，说明用途" :disabled="saving" />
        </label>
      </div>
      <div class="actions">
        <button class="primary" :disabled="saving" @click="submit">{{ saving ? '保存中...' : '保存' }}</button>
        <button class="ghost" :disabled="saving" @click="cancel">取消</button>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
button { border: 0; border-radius: 6px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
button.primary { color: #fff; background: var(--brand, #2563eb); }
button.ghost { background: #f1f5f9; color: #334155; }
button.link { background: transparent; color: var(--brand, #2563eb); padding: 2px 6px; }
button.link.danger { color: var(--danger, #dc2626); }
button:disabled { opacity: .5; cursor: not-allowed; }
.card { background: var(--panel, #fff); border: 1px solid var(--border, #e2e8f0); border-radius: 8px; overflow: auto; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 9px 12px; border-bottom: 1px solid var(--border, #e2e8f0); text-align: left; font-size: 13px; }
th { color: var(--muted, #64748b); font-weight: 600; background: #f8fafc; }
tr.editing { background: #eff6ff; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.comment { color: #475569; max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ops { text-align: right; white-space: nowrap; }
.empty { text-align: center; color: var(--muted, #64748b); padding: 24px; }
.form h3 { margin: 0; padding: 10px 14px; border-bottom: 1px solid var(--border, #e2e8f0); font-size: 14px; background: #f8fafc; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 14px; padding: 14px; }
.grid .full { grid-column: 1 / -1; }
label { display: grid; gap: 5px; color: #334155; font-size: 13px; }
.req { color: var(--danger, #dc2626); }
input, select { border: 1px solid var(--border, #e2e8f0); border-radius: 6px; padding: 7px 9px; background: #fff; font-size: 13px; }
.actions { display: flex; gap: 10px; padding: 0 14px 14px; }
.notice { padding: 8px 12px; border-radius: 6px; font-size: 13px; }
.notice.ok { background: #f0fdf4; border: 1px solid #bbf7d0; color: #15803d; }
.notice.err { background: #fef2f2; border: 1px solid #fecaca; color: #dc2626; }
.legend { display: flex; align-items: center; gap: 8px; margin: 6px 0 0; font-size: 12px; color: #64748b; }
.legend .dot { display: inline-block; width: 10px; height: 10px; border-radius: 2px; }
.legend .dot.platform { background: #2563eb; }
.legend .dot.manual { background: #16a34a; }
.legend-note { color: #94a3b8; margin-left: 6px; }
.src-badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; font-weight: 600; white-space: nowrap; }
.src-badge.platform { background: #dbeafe; color: #1d4ed8; }
.src-badge.manual { background: #dcfce7; color: #15803d; }
tbody tr.src-platform { border-left: 3px solid #2563eb; }
tbody tr.src-manual { border-left: 3px solid #16a34a; }
</style>
