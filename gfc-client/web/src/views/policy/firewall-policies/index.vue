<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { networkApi } from '@/api/network'
import { policyRoutingApi } from '@/api/policy-routing'
import type { PRObject } from '@/api/types/policy-routing'
import { asArray, asRecord, textValue } from '@/utils/data'

interface FWPolicy {
  id: string
  enabled: boolean
  name: string
  rank: number
  src_zones: string[]
  dst_zones: string[]
  src_cidrs: string[]
  dst_cidrs: string[]
  // 引用对象目录中的网段/范围对象，保存时展开为 CIDR 内联到 nft 规则（B-3）
  src_objects: string[]
  dst_objects: string[]
  services: string[]
  action: 'accept' | 'deny'
  nat: 'none' | 'masquerade' | 'snat'
  snat_addr: string
  log: boolean
  comment: string
}

const loading = ref(false)
const saving = ref(false)
const message = ref('')
const error = ref('')
const policies = ref<FWPolicy[]>([])
const zones = ref<Array<Record<string, unknown>>>([])
const counters = ref<Record<string, Record<string, string>>>({})
const search = ref('')
const selectedId = ref<string | null>(null)

// 对象目录中可被防火墙内联的对象（仅网段/范围；域名/国家无法内联到 nft 过滤规则，故不列出）
const addressObjects = ref<PRObject[]>([])

const showForm = ref(false)
const formMode = ref<'new' | 'edit'>('new')
const form = ref<FWPolicy>(blank())

function blank(): FWPolicy {
  return {
    id: '', enabled: true, name: '', rank: 100,
    src_zones: [], dst_zones: [], src_cidrs: [], dst_cidrs: [],
    src_objects: [], dst_objects: [], services: [],
    action: 'accept', nat: 'none', snat_addr: '', log: false, comment: '',
  }
}

const rows = computed(() => {
  const kw = search.value.trim().toLowerCase()
  return policies.value.filter((p) => {
    if (!kw) return true
    return [p.name, p.comment, p.action, ...(p.src_cidrs || []), ...(p.dst_cidrs || [])].join(' ').toLowerCase().includes(kw)
  })
})

function zoneOptions(): string[] {
  return zones.value.map((z) => textValue(asRecord(z).name, '')).filter(Boolean)
}
function zoneDev(name: string): string {
  const z = zones.value.find((it) => textValue(asRecord(it).name) === name)
  return z ? textValue(asRecord(z).device, '') : ''
}
function objName(id: string): string {
  return addressObjects.value.find((o) => o.id === id)?.name ?? id
}
function addrCell(cidrs: string[], objs: string[]): string {
  const all = [...cidrs, ...objs.map(objName)]
  return all.length ? all.join(', ') : 'any'
}
async function loadObjects() {
  try {
    const res = await policyRoutingApi.objects()
    if (res.ok && res.data) {
      addressObjects.value = (res.data.objects || []).filter(
        (o) => o.type === 'subnet' || o.type === 'range',
      )
    }
  } catch {
    /* 非关键路径：对象列表加载失败不阻断防火墙页面 */
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await networkApi.firewallPolicies()
    if (res.ok) {
      const d = res.data
      policies.value = asArray(d.policies).map((it) => normalize(asRecord(it)))
      zones.value = asArray(d.zones).map(asRecord)
      counters.value = asRecord(d.counters) as Record<string, Record<string, string>>
    } else {
      error.value = res.error?.message ?? '读取失败'
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

function normalize(r: Record<string, unknown>): FWPolicy {
  return {
    id: textValue(r.id, ''),
    enabled: r.enabled !== false,
    name: textValue(r.name, ''),
    rank: Number(r.rank) || 100,
    src_zones: asArray(r.src_zones).map(String),
    dst_zones: asArray(r.dst_zones).map(String),
    src_cidrs: asArray(r.src_cidrs).map(String),
    dst_cidrs: asArray(r.dst_cidrs).map(String),
    src_objects: asArray(r.src_objects).map(String),
    dst_objects: asArray(r.dst_objects).map(String),
    services: asArray(r.services).map(String),
    action: (textValue(r.action, 'accept') === 'deny' ? 'deny' : 'accept'),
    nat: (['masquerade', 'snat'].includes(textValue(r.nat, 'none')) ? textValue(r.nat, 'none') : 'none') as FWPolicy['nat'],
    snat_addr: textValue(r.snat_addr, ''),
    log: Boolean(r.log),
    comment: textValue(r.comment, ''),
  }
}

async function persist(next: FWPolicy[]) {
  saving.value = true
  message.value = ''
  error.value = ''
  try {
    const res = await networkApi.updateFirewallPolicies({
      policies: next.map((p) => ({
        ...p,
        src_cidrs: p.src_cidrs.filter(Boolean),
        dst_cidrs: p.dst_cidrs.filter(Boolean),
        src_objects: p.src_objects.filter(Boolean),
        dst_objects: p.dst_objects.filter(Boolean),
        services: p.services.filter(Boolean),
      })),
    })
    if (res.data && (res.data as Record<string, unknown>).error) {
      error.value = String((res.data as Record<string, unknown>).error)
    } else if (!res.ok) {
      error.value = res.error?.message ?? '保存失败'
    } else {
      message.value = '策略已保存并应用到数据面。'
      await load()
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}

function pickRow(id: string) {
  selectedId.value = selectedId.value === id ? null : id
}

function startNew() {
  formMode.value = 'new'
  form.value = blank()
  form.value.rank = (policies.value.reduce((m, p) => Math.max(m, p.rank), 0) || 0) + 10
  showForm.value = true
}
function startEdit() {
  if (!selectedId.value) return
  const p = policies.value.find((x) => x.id === selectedId.value)
  if (!p) return
  formMode.value = 'edit'
  form.value = JSON.parse(JSON.stringify(p))
  showForm.value = true
}
function startClone() {
  if (!selectedId.value) return
  const p = policies.value.find((x) => x.id === selectedId.value)
  if (!p) return
  formMode.value = 'new'
  form.value = { ...JSON.parse(JSON.stringify(p)), id: '', name: p.name + ' 副本', rank: p.rank + 10 }
  showForm.value = true
}
async function removeSelected() {
  if (!selectedId.value) return
  const p = policies.value.find((x) => x.id === selectedId.value)
  if (!p) return
  if (!window.confirm(`确认删除策略「${p.name}」？`)) return
  const next = policies.value.filter((x) => x.id !== selectedId.value)
  selectedId.value = null
  await persist(next)
}
async function toggleEnabled(p: FWPolicy) {
  const next = policies.value.map((x) => (x.id === p.id ? { ...x, enabled: !x.enabled } : x))
  await persist(next)
}

async function submitForm() {
  if (!form.value.name.trim()) { error.value = '请填写策略名称'; return }
  const next = policies.value.map((x) => ({ ...x }))
  const item = { ...form.value, name: form.value.name.trim() }
  if (formMode.value === 'edit' && selectedId.value) {
    const i = next.findIndex((x) => x.id === selectedId.value)
    if (i >= 0) next[i] = item
  } else {
    if (!item.id) item.id = 'fw_' + Date.now().toString(36)
    next.push(item)
  }
  await persist(next)
  if (!error.value) showForm.value = false
}

function hits(id: string): string {
  const c = counters.value[id]
  return c ? c.packets : '0'
}

function csvToLines(v: string): string[] {
  return v.split(/[\n,，\s]+/).map((s) => s.trim()).filter(Boolean)
}
const srcText = computed({
  get: () => form.value.src_cidrs.join('\n'),
  set: (v: string) => { form.value.src_cidrs = csvToLines(v) },
})
const dstText = computed({
  get: () => form.value.dst_cidrs.join('\n'),
  set: (v: string) => { form.value.dst_cidrs = csvToLines(v) },
})
const svcText = computed({
  get: () => form.value.services.join(', '),
  set: (v: string) => { form.value.services = csvToLines(v) },
})

onMounted(() => {
  load()
  loadObjects()
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>防火墙策略</h2>
        <p>统一策略：源/目的 Zone 与地址、服务、允许/拒绝、NAT 由一条策略表达，编译为 nft 的 forward + postrouting 规则。</p>
      </div>
      <button class="ghost" :disabled="loading" @click="load">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>

    <div v-if="message" class="notice ok">{{ message }}</div>
    <div v-if="error" class="notice err">{{ error }}</div>

    <section class="card">
      <div class="toolbar">
        <div class="tb-left">
          <button class="primary" @click="startNew">＋ 新建</button>
          <button class="ghost" :disabled="!selectedId" @click="startEdit">编辑</button>
          <button class="ghost" :disabled="!selectedId" @click="startClone">克隆</button>
          <button class="ghost danger" :disabled="!selectedId" @click="removeSelected">删除</button>
        </div>
        <input v-model="search" class="search" placeholder="搜索 名称 / 地址 / 注释" />
      </div>
      <table>
        <thead>
          <tr>
            <th class="c-chk"></th>
            <th>名称</th>
            <th>源 Zone</th>
            <th>目的 Zone</th>
            <th>源地址</th>
            <th>目的地址</th>
            <th>服务</th>
            <th>动作</th>
            <th>NAT</th>
            <th>命中</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in rows" :key="p.id" :class="{ sel: selectedId === p.id, off: !p.enabled }" @click="pickRow(p.id)">
            <td class="c-chk" @click.stop><input type="checkbox" :checked="selectedId === p.id" @change="pickRow(p.id)" /></td>
            <td><strong>{{ p.name }}</strong><div v-if="p.comment" class="sub">{{ p.comment }}</div></td>
            <td>{{ p.src_zones.length ? p.src_zones.map(z => `${z}${zoneDev(z) ? '(' + zoneDev(z) + ')' : ''}`).join(', ') : 'any' }}</td>
            <td>{{ p.dst_zones.length ? p.dst_zones.join(', ') : 'any' }}</td>
            <td class="mono">{{ addrCell(p.src_cidrs, p.src_objects) }}</td>
            <td class="mono">{{ addrCell(p.dst_cidrs, p.dst_objects) }}</td>
            <td class="mono">{{ p.services.length ? p.services.join(', ') : 'any' }}</td>
            <td><span class="act" :class="p.action">{{ p.action === 'deny' ? '拒绝' : '允许' }}</span></td>
            <td>{{ p.nat === 'none' ? '-' : (p.nat === 'masquerade' ? 'SNAT(伪装)' : 'SNAT ' + p.snat_addr) }}</td>
            <td class="mono">{{ hits(p.id) }}</td>
            <td @click.stop>
              <label class="switch"><input type="checkbox" :checked="p.enabled" :disabled="saving" @change="toggleEnabled(p)" /><span>{{ p.enabled ? '启用' : '停用' }}</span></label>
            </td>
          </tr>
          <tr v-if="!rows.length"><td colspan="11" class="empty">暂无策略，点击「新建」添加。</td></tr>
        </tbody>
      </table>
    </section>

    <section v-if="showForm" class="card form">
      <h3>{{ formMode === 'edit' ? '编辑策略' : '新建策略' }}</h3>
      <div class="grid">
        <label>策略名称 <span class="req">*</span><input v-model="form.name" :disabled="saving" /></label>
        <label>动作
          <select v-model="form.action" :disabled="saving"><option value="accept">允许</option><option value="deny">拒绝</option></select>
        </label>
        <label>排序（小在前）<input v-model.number="form.rank" type="number" :disabled="saving" /></label>
        <label>NAT
          <select v-model="form.nat" :disabled="saving">
            <option value="none">不做 NAT</option>
            <option value="masquerade">SNAT 伪装（masquerade）</option>
            <option value="snat">SNAT 指定地址</option>
          </select>
        </label>
        <label v-if="form.nat === 'snat'">SNAT 地址<input v-model="form.snat_addr" placeholder="如 103.78.41.15" :disabled="saving" /></label>
        <label class="check"><input v-model="form.enabled" type="checkbox" :disabled="saving" /> 启用</label>
        <label class="check"><input v-model="form.log" type="checkbox" :disabled="saving" /> 记录日志</label>
        <label class="full">源 Zone
          <select v-model="form.src_zones" multiple :disabled="saving">
            <option v-for="z in zoneOptions()" :key="'s-' + z" :value="z">{{ z }}（{{ zoneDev(z) || '无设备' }}）</option>
          </select>
          <span class="mini-hint">留空 = any；可多选</span>
        </label>
        <label class="full">目的 Zone
          <select v-model="form.dst_zones" multiple :disabled="saving">
            <option v-for="z in zoneOptions()" :key="'d-' + z" :value="z">{{ z }}（{{ zoneDev(z) || '无设备' }}）</option>
          </select>
          <span class="mini-hint">留空 = any；可多选</span>
        </label>
        <label>源地址（CIDR，每行一个）<textarea v-model="srcText" rows="3" placeholder="192.168.68.0/24" :disabled="saving" /></label>
        <label>目的地址（CIDR，每行一个）<textarea v-model="dstText" rows="3" placeholder="10.10.0.0/16" :disabled="saving" /></label>
        <label class="full">源地址对象（引用对象目录中的网段/范围对象）
          <select v-model="form.src_objects" multiple :disabled="saving">
            <option v-for="o in addressObjects" :key="'so-' + o.id" :value="o.id">{{ o.name }}（{{ o.type === 'range' ? '范围' : '网段' }} {{ o.value }}）</option>
          </select>
          <span class="mini-hint">留空 = 不引用；可多选。选中对象保存时展开为 CIDR 内联到 nft 规则；之后在对象目录编辑该对象，防火墙会自动重应用。</span>
        </label>
        <label class="full">目的地址对象（引用对象目录中的网段/范围对象）
          <select v-model="form.dst_objects" multiple :disabled="saving">
            <option v-for="o in addressObjects" :key="'do-' + o.id" :value="o.id">{{ o.name }}（{{ o.type === 'range' ? '范围' : '网段' }} {{ o.value }}）</option>
          </select>
          <span class="mini-hint">域名 / 国家对象无法内联到 nft 过滤规则，故不在此列出。</span>
        </label>
        <label class="full">服务<input v-model="svcText" placeholder="any 或 tcp/80, udp/53, tcp/443" :disabled="saving" /></label>
        <label class="full">注释<input v-model="form.comment" :disabled="saving" /></label>
      </div>
      <div class="actions">
        <button class="primary" :disabled="saving" @click="submitForm">{{ saving ? '保存中...' : '保存并应用' }}</button>
        <button class="ghost" :disabled="saving" @click="showForm = false">取消</button>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: #64748b; font-size: 13px; }
button { border: 0; border-radius: 6px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
button.primary { background: #0069d6; color: #fff; }
button.ghost { background: #fff; border: 1px solid #cbd5e1; color: #334155; }
button.ghost.danger { color: #b91c1c; }
button:disabled { opacity: .5; cursor: not-allowed; }
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; overflow: auto; }
.toolbar { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding: 10px 12px; border-bottom: 1px solid #e2e8f0; background: #f8fafc; }
.tb-left { display: flex; gap: 8px; }
.search { border: 1px solid #cbd5e1; border-radius: 6px; padding: 6px 9px; font-size: 13px; min-width: 220px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 9px 12px; border-bottom: 1px solid #f1f5f9; text-align: left; font-size: 13px; vertical-align: top; }
th { color: #64748b; font-weight: 600; background: #f8fafc; white-space: nowrap; }
tbody tr { cursor: pointer; }
tbody tr.sel { background: #eff6ff; }
tbody tr.off { opacity: .55; }
.c-chk { width: 34px; text-align: center; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.sub { font-size: 11px; color: #94a3b8; margin-top: 2px; }
.act { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; }
.act.accept { background: #dcfce7; color: #15803d; }
.act.deny { background: #fee2e2; color: #b91c1c; }
.switch { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; color: #475569; cursor: pointer; white-space: nowrap; }
.empty { text-align: center; color: #94a3b8; padding: 24px; cursor: default; }
.form h3 { margin: 0; padding: 10px 14px; border-bottom: 1px solid #e2e8f0; font-size: 14px; background: #f8fafc; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 14px; padding: 14px; }
.grid .full { grid-column: 1 / -1; }
label { display: grid; gap: 5px; color: #334155; font-size: 13px; }
label.check { display: flex; align-items: center; gap: 8px; }
input, select, textarea { border: 1px solid #cbd5e1; border-radius: 6px; padding: 7px 9px; font-size: 13px; background: #fff; }
select[multiple] { min-height: 70px; }
textarea { resize: vertical; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.mini-hint { font-size: 11px; color: #94a3b8; }
.req { color: #dc2626; }
.actions { display: flex; gap: 10px; padding: 0 14px 14px; }
.notice { padding: 8px 12px; border-radius: 6px; font-size: 13px; }
.notice.ok { background: #f0fdf4; border: 1px solid #bbf7d0; color: #15803d; }
.notice.err { background: #fef2f2; border: 1px solid #fecaca; color: #b91c1c; }
</style>
