<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { policyRoutingApi } from '@/api/policy-routing'
import { asArray, asRecord, textValue } from '@/utils/data'
import type {
  GroupKind,
  PRApplyResult,
  PRGroup,
  PRPolicy,
  PRProbeResult,
  PRSystemRules,
} from '@/api/types/policy-routing'

type TabKey = 'policies' | 'groups' | 'probe' | 'system' | 'domains'

const KIND_LABEL: Record<GroupKind, string> = {
  src_cidr: '源地址组',
  dst_cidr: '目的地址组',
  domain: '域名组',
  geoip: 'GeoIP 国家组',
}
const KIND_HINT: Record<GroupKind, string> = {
  src_cidr: '每行一个 IPv4 或 CIDR（如 192.168.10.0/24）',
  dst_cidr: '每行一个 IPv4 或 CIDR（如 8.8.8.8）',
  domain: '每行一个 FQDN；通配符仅最左一层，如 *.example.com',
  geoip: '每行一个国家码（ISO 两字母，如 jp / us）。apply 时自动展开为合并后的 CIDR 写入 nft；需在「数据源」页同步国家库。',
}

const tab = ref<TabKey>('policies')
const loading = ref(false)
const saving = ref(false)
const applying = ref(false)
const message = ref('')
const error = ref('')

const groups = ref<PRGroup[]>([])
const policies = ref<PRPolicy[]>([])
const system = ref<PRSystemRules | null>(null)

// ---- 组表单 ----
const showGroupForm = ref(false)
const groupMode = ref<'new' | 'edit'>('new')
const groupSelId = ref<string>('')
const groupForm = ref<PRGroup>(blankGroup())
function blankGroup(): PRGroup {
  return { id: '', name: '', kind: 'dst_cidr', members: [], description: '' }
}
const groupMembersText = computed({
  get: () => groupForm.value.members.join('\n'),
  set: (v: string) => {
    groupForm.value.members = v
      .split(/[\s,;，]+/)
      .map((s) => s.trim())
      .filter(Boolean)
  },
})

// ---- 策略表单 ----
const showPolicyForm = ref(false)
const policyMode = ref<'new' | 'edit'>('new')
const policySelId = ref<string>('')
const policyForm = ref<PRPolicy>(blankPolicy())
function blankPolicy(): PRPolicy {
  return {
    id: '',
    enabled: true,
    name: '',
    rank: 100,
    match_src_group_id: '',
    match_dst_group_id: '',
    match_domain_group_id: '',
    action: 'proxy',
    overrides_system: false,
    danger_ack: false,
    notes: '',
  }
}

const srcGroupOptions = computed(() => groups.value.filter((g) => g.kind === 'src_cidr'))
const dstGroupOptions = computed(() => groups.value.filter((g) => g.kind === 'dst_cidr' || g.kind === 'geoip'))
const domGroupOptions = computed(() => groups.value.filter((g) => g.kind === 'domain'))
function groupName(id: string): string {
  const g = groups.value.find((x) => x.id === id)
  return g ? g.name : '-'
}
// Policies that reference a group, computed client-side from the loaded
// policies list (the backend returns ref_count; names come from here).
function refsForGroup(g: PRGroup): { name: string; field: string }[] {
  const out: { name: string; field: string }[] = []
  for (const p of policies.value) {
    if (p.match_src_group_id === g.id) out.push({ name: p.name, field: '源' })
    else if (p.match_dst_group_id === g.id) out.push({ name: p.name, field: '目的' })
    else if (p.match_domain_group_id === g.id) out.push({ name: p.name, field: '域名' })
  }
  return out
}

// ---- 试算 ----
const probeMode = ref<'dst' | 'domain'>('dst')
const probeSrc = ref('')
const probeDst = ref('')
const probeDomain = ref('')
const probing = ref(false)
const probeResult = ref<PRProbeResult | null>(null)

// ---- 归一化 ----
function normGroup(r: Record<string, unknown>): PRGroup {
  const kindRaw = textValue(r.kind, 'dst_cidr') as GroupKind
  return {
    id: textValue(r.id, ''),
    name: textValue(r.name, ''),
    kind: ['src_cidr', 'dst_cidr', 'domain', 'geoip'].includes(kindRaw) ? kindRaw : 'dst_cidr',
    members: asArray(r.members).map((x) => textValue(x, '')).filter(Boolean),
    description: textValue(r.description, ''),
    ref_count: Number(r.ref_count) || 0,
    source: r.source === 'legacy_import' ? 'legacy_import' : r.source === 'manual' ? 'manual' : undefined,
    legacy_id: textValue(r.legacy_id, ''),
  }
}
function normPolicy(r: Record<string, unknown>): PRPolicy {
  const action = textValue(r.action, 'proxy') === 'direct' ? 'direct' : 'proxy'
  return {
    id: textValue(r.id, ''),
    enabled: r.enabled !== false,
    name: textValue(r.name, ''),
    rank: Number(r.rank) || 100,
    match_src_group_id: textValue(r.match_src_group_id, ''),
    match_dst_group_id: textValue(r.match_dst_group_id, ''),
    match_domain_group_id: textValue(r.match_domain_group_id, ''),
    action,
    overrides_system: Boolean(r.overrides_system),
    danger_ack: Boolean(r.danger_ack),
    notes: textValue(r.notes, ''),
    status: r.status ? textValue(r.status, '') : '',
    reason: r.reason ? textValue(r.reason, '') : '',
    danger_texts: asArray(r.danger_texts).map((x) => textValue(x, '')).filter(Boolean),
  }
}

function setResultFromApply(res: PRApplyResult) {
  groups.value = asArray(res.groups).map((x) => normGroup(asRecord(x)))
  policies.value = asArray(res.policies).map((x) => normPolicy(asRecord(x)))
}

async function loadAll() {
  loading.value = true
  error.value = ''
  message.value = ''
  try {
    const [gr, pl, sr] = await Promise.all([
      policyRoutingApi.groups(),
      policyRoutingApi.policies(),
      policyRoutingApi.systemRules(),
    ])
    if (gr.ok) groups.value = asArray(gr.data.groups).map((x) => normGroup(asRecord(x)))
    if (pl.ok) policies.value = asArray(pl.data.policies).map((x) => normPolicy(asRecord(x)))
    if (sr.ok) system.value = sr.data
    if (!gr.ok) error.value = gr.error?.message ?? '读取组失败'
    else if (!pl.ok) error.value = pl.error?.message ?? '读取策略失败'
    else if (!sr.ok) error.value = sr.error?.message ?? '读取系统规则失败'
  } catch (err) {
    error.value = String(err)
  } finally {
    loading.value = false
  }
}

// ---- 组保存/删除 ----
async function saveGroups(next: PRGroup[]) {
  saving.value = true
  error.value = ''
  message.value = ''
  try {
    const res = await policyRoutingApi.saveGroups(next)
    if (res.ok) {
      groups.value = asArray(res.data.groups).map((x) => normGroup(asRecord(x)))
      message.value = '组已保存（尚未应用到数据面，请到「策略」Tab 点应用）。'
    } else {
      error.value = res.error?.message ?? '保存组失败'
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}
function startNewGroup() {
  groupMode.value = 'new'
  groupForm.value = blankGroup()
  groupSelId.value = ''
  showGroupForm.value = true
}
function startEditGroup(id: string) {
  const g = groups.value.find((x) => x.id === id)
  if (!g) return
  if (g.source === 'legacy_import') {
    error.value = `「${g.name}」是从「对象管理」自动导入的只读组，请到「对象管理」页修改源对象，重启后自动同步。`
    return
  }
  groupMode.value = 'edit'
  groupForm.value = JSON.parse(JSON.stringify(g)) as PRGroup
  groupSelId.value = id
  showGroupForm.value = true
}
async function submitGroup() {
  if (!groupForm.value.name.trim()) {
    error.value = '请填写组名称'
    return
  }
  if (groupForm.value.members.length === 0) {
    error.value = '组成员不能为空'
    return
  }
  const next = groups.value.map((x) => ({ ...x }))
  const item: PRGroup = {
    ...groupForm.value,
    name: groupForm.value.name.trim(),
    description: groupForm.value.description?.trim() ?? '',
  }
  if (groupMode.value === 'edit' && groupSelId.value) {
    const i = next.findIndex((x) => x.id === groupSelId.value)
    if (i >= 0) next[i] = item
  } else {
    item.id = 'grp_' + Date.now().toString(36)
    next.push(item)
  }
  await saveGroups(next)
  if (!error.value) showGroupForm.value = false
}
async function deleteGroup(id: string) {
  const g = groups.value.find((x) => x.id === id)
  if (!g) return
  if (g.source === 'legacy_import') {
    error.value = `「${g.name}」是从「对象管理」自动导入的只读组，请到「对象管理」页修改或删除源对象，重启后自动同步。`
    return
  }
  const refs = refsForGroup(g)
  const hint = refs.length
    ? `\n该组仍被 ${refs.length} 条策略引用（${refs.map((r) => r.name).join('、')}），删除将被拒绝。`
    : ''
  if (!window.confirm(`确认删除组「${g.name}」？${hint}`)) return
  await saveGroups(groups.value.filter((x) => x.id !== id))
}

// ---- 策略保存/排序/删除 ----
async function savePolicies(next: PRPolicy[]) {
  saving.value = true
  error.value = ''
  message.value = ''
  try {
    const res = await policyRoutingApi.savePolicies(next)
    if (res.ok) {
      policies.value = asArray(res.data.policies).map((x) => normPolicy(asRecord(x)))
      message.value = '策略已保存（尚未应用到数据面，请点「应用到数据面」）。'
    } else {
      error.value = res.error?.message ?? '保存策略失败'
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    saving.value = false
  }
}
function startNewPolicy() {
  policyMode.value = 'new'
  policyForm.value = blankPolicy()
  policyForm.value.rank = (policies.value.reduce((m, p) => Math.max(m, p.rank), 0) || 0) + 10
  policySelId.value = ''
  showPolicyForm.value = true
}
function startEditPolicy(id: string) {
  const p = policies.value.find((x) => x.id === id)
  if (!p) return
  policyMode.value = 'edit'
  policyForm.value = JSON.parse(JSON.stringify(p)) as PRPolicy
  policySelId.value = id
  showPolicyForm.value = true
}
function onPickDstGroup() {
  if (policyForm.value.match_dst_group_id) policyForm.value.match_domain_group_id = ''
}
function onPickDomainGroup() {
  if (policyForm.value.match_domain_group_id) policyForm.value.match_dst_group_id = ''
}
async function submitPolicy() {
  if (!policyForm.value.name.trim()) {
    error.value = '请填写策略名称'
    return
  }
  if (!policyForm.value.match_dst_group_id && !policyForm.value.match_domain_group_id) {
    error.value = '请选择目的地址组或域名组（二选一）'
    return
  }
  if (policyForm.value.match_dst_group_id && policyForm.value.match_domain_group_id) {
    error.value = '目的地址组与域名组只能选其一'
    return
  }
  const dt = policyForm.value.danger_texts ?? []
  if (dt.length > 0 && !policyForm.value.danger_ack) {
    error.value = '该策略存在风险提示，请勾选「我已知晓风险」后再保存'
    return
  }
  const next = policies.value.map((x) => ({ ...x }))
  const item: PRPolicy = { ...policyForm.value, name: policyForm.value.name.trim() }
  if (policyMode.value === 'edit' && policySelId.value) {
    const i = next.findIndex((x) => x.id === policySelId.value)
    if (i >= 0) next[i] = item
  } else {
    item.id = 'pol_' + Date.now().toString(36)
    next.push(item)
  }
  await savePolicies(next)
  if (!error.value) showPolicyForm.value = false
}
async function deletePolicy(id: string) {
  const p = policies.value.find((x) => x.id === id)
  if (!p) return
  if (!window.confirm(`确认删除策略「${p.name}」？`)) return
  await savePolicies(policies.value.filter((x) => x.id !== id))
}
async function movePolicy(index: number, dir: -1 | 1) {
  const j = index + dir
  if (j < 0 || j >= policies.value.length) return
  const next = policies.value.map((x) => ({ ...x }))
  const tmp = next[index]
  next[index] = next[j]
  next[j] = tmp
  await savePolicies(next)
}
async function togglePolicyEnabled(p: PRPolicy) {
  const next = policies.value.map((x) => (x.id === p.id ? { ...x, enabled: !x.enabled } : x))
  await savePolicies(next)
}

// ---- 应用到数据面 ----
async function applyToDataplane() {
  applying.value = true
  error.value = ''
  message.value = ''
  try {
    const res = await policyRoutingApi.apply()
    if (res.ok) {
      setResultFromApply(res.data)
      const note = res.data.dataplane_note
      if (res.data.dataplane_applied) {
        message.value = note && note.trim() ? `已应用：${note}` : '策略已应用到数据面。'
      } else {
        error.value = note && note.trim() ? `应用失败：${note}` : '应用失败'
      }
      // 刷新系统规则视图（集合计数 / ip rule 快照）
      const sr = await policyRoutingApi.systemRules()
      if (sr.ok) system.value = sr.data
    } else {
      error.value = res.error?.message ?? '应用失败'
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    applying.value = false
  }
}

// ---- 试算 ----
async function runProbe() {
  probing.value = true
  error.value = ''
  probeResult.value = null
  try {
    const body = { probe_src: probeSrc.value.trim() || undefined } as Record<string, string>
    if (probeMode.value === 'dst') {
      body.probe_dst = probeDst.value.trim()
    } else {
      body.probe_domain = probeDomain.value.trim()
    }
    const res = await policyRoutingApi.probe(body)
    if (res.ok) {
      probeResult.value = res.data
    } else {
      error.value = res.error?.message ?? '试算失败'
    }
  } catch (err) {
    error.value = String(err)
  } finally {
    probing.value = false
  }
}

// ---- 展示辅助 ----
const systemSets = computed(() => {
  if (!system.value) return []
  return Object.entries(system.value.sets || {}).map(([name, v]) => ({
    name,
    count: Number(v.count) || 0,
    sample: asArray(v.sample).map((x) => textValue(x, '')),
    writable: textValue(v.writable, ''),
  }))
})
const domainGroups = computed(() => {
  if (!system.value) return []
  return Object.values(system.value.domain_map?.groups || {})
})

function layerLabel(layer: string): string {
  if (layer === 'safety_rail') return '安全护栏'
  if (layer === 'user_override') return '用户策略'
  if (layer === 'system_default') return '系统默认'
  return layer
}

function defaultActionLabel(v?: string): string {
  if (v === 'direct') return '默认直连（反向模式）'
  if (v === 'proxy') return '默认全部代理'
  return '跟随系统分流'
}

onMounted(loadAll)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>策略路由</h2>
        <p>分流决策在 nft 数据面完成：命中组 → 打 mark 0x2023 → <code>ip rule</code> → table 2022 → 隧道。先建组、再写策略，最后「应用到数据面」生效。</p>
      </div>
      <button class="ghost" :disabled="loading" @click="loadAll">{{ loading ? '刷新中...' : '刷新' }}</button>
    </header>

    <div v-if="message" class="notice ok">{{ message }}</div>
    <div v-if="error" class="notice err">{{ error }}</div>

    <nav class="tabs">
      <button :class="{ active: tab === 'policies' }" @click="tab = 'policies'">策略</button>
      <button :class="{ active: tab === 'groups' }" @click="tab = 'groups'">地址 / 域名组</button>
      <button :class="{ active: tab === 'probe' }" @click="tab = 'probe'">试算</button>
      <button :class="{ active: tab === 'system' }" @click="tab = 'system'">系统规则</button>
      <button :class="{ active: tab === 'domains' }" @click="tab = 'domains'">域名解析</button>
    </nav>

    <!-- ============ 策略 Tab ============ -->
    <section v-if="tab === 'policies'" class="card">
      <div class="toolbar">
        <div class="tb-left">
          <button class="primary" @click="startNewPolicy">＋ 新建策略</button>
          <button class="primary apply" :disabled="applying || saving" @click="applyToDataplane">
            {{ applying ? '应用中...' : '▶ 应用到数据面' }}
          </button>
        </div>
        <span class="mini-hint">列表顺序即匹配优先级（自上而下）。保存后需点「应用到数据面」才会写入 nft。</span>
      </div>
      <table>
        <thead>
          <tr>
            <th style="width:40px">#</th>
            <th>名称</th>
            <th>源组</th>
            <th>目的 / 域名组</th>
            <th>动作</th>
            <th>覆盖系统</th>
            <th>状态</th>
            <th>启用</th>
            <th style="width:110px">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(p, i) in policies" :key="p.id" :class="{ off: !p.enabled }">
            <td class="mono">{{ i + 1 }}</td>
            <td>
              <strong>{{ p.name }}</strong>
              <div v-if="p.notes" class="sub">{{ p.notes }}</div>
              <div v-if="p.danger_texts && p.danger_texts.length" class="warn">⚠ {{ p.danger_texts[0] }}</div>
            </td>
            <td>{{ p.match_src_group_id ? groupName(p.match_src_group_id) : 'any' }}</td>
            <td>
              <span v-if="p.match_dst_group_id" class="mono">{{ groupName(p.match_dst_group_id) }}</span>
              <span v-else-if="p.match_domain_group_id" class="mono">{{ groupName(p.match_domain_group_id) }}（域名）</span>
              <span v-else>any</span>
            </td>
            <td><span class="act" :class="p.action">{{ p.action === 'direct' ? '直连' : '走代理' }}</span></td>
            <td>{{ p.overrides_system ? '是' : '否' }}</td>
            <td>
              <span v-if="p.status === 'rejected'" class="act deny">未生效</span>
              <span v-else-if="p.status === 'covered'" class="act direct">被覆盖</span>
              <span v-else class="act accept">生效</span>
              <div v-if="p.reason" class="sub">{{ p.reason }}</div>
            </td>
            <td>
              <label class="switch"><input type="checkbox" :checked="p.enabled" :disabled="saving" @change="togglePolicyEnabled(p)" /><span>{{ p.enabled ? '开' : '关' }}</span></label>
            </td>
            <td class="row-act">
              <button class="link" @click="startEditPolicy(p.id)">编辑</button>
              <button class="link up" :disabled="i === 0" @click="movePolicy(i, -1)">↑</button>
              <button class="link down" :disabled="i === policies.length - 1" @click="movePolicy(i, 1)">↓</button>
              <button class="link danger" @click="deletePolicy(p.id)">删</button>
            </td>
          </tr>
          <tr v-if="!policies.length"><td colspan="9" class="empty">暂无策略，点击「新建策略」添加。</td></tr>
        </tbody>
      </table>
    </section>

    <!-- 策略表单 -->
    <section v-if="showPolicyForm" class="card form">
      <h3>{{ policyMode === 'edit' ? '编辑策略' : '新建策略' }}</h3>
      <div class="grid">
        <label>策略名称 <span class="req">*</span><input v-model="policyForm.name" :disabled="saving" /></label>
        <label>动作
          <select v-model="policyForm.action" :disabled="saving">
            <option value="proxy">走代理（打 mark → 隧道）</option>
            <option value="direct">直连（accept，不打标）</option>
          </select>
        </label>
        <label class="check"><input v-model="policyForm.enabled" type="checkbox" :disabled="saving" /> 启用</label>
        <label class="check">
          <input v-model="policyForm.overrides_system" type="checkbox" :disabled="saving" />
          可覆盖系统默认规则（用于反向模式：默认直连时此条走代理）
        </label>
        <label>源地址组（可选）
          <select v-model="policyForm.match_src_group_id" :disabled="saving">
            <option value="">any（不限制源）</option>
            <option v-for="g in srcGroupOptions" :key="g.id" :value="g.id">{{ g.name }}</option>
          </select>
        </label>
        <label>目的地址组（与域名组二选一）
          <select v-model="policyForm.match_dst_group_id" :disabled="saving" @change="onPickDstGroup">
            <option value="">不选</option>
            <option v-for="g in dstGroupOptions" :key="g.id" :value="g.id">{{ g.name }}</option>
          </select>
        </label>
        <label>域名组（与目的地址组二选一）
          <select v-model="policyForm.match_domain_group_id" :disabled="saving" @change="onPickDomainGroup">
            <option value="">不选</option>
            <option v-for="g in domGroupOptions" :key="g.id" :value="g.id">{{ g.name }}</option>
          </select>
        </label>
        <label class="full">备注<input v-model="policyForm.notes" placeholder="可选" :disabled="saving" /></label>
        <div v-if="policyForm.danger_texts && policyForm.danger_texts.length" class="full danger-box">
          <div class="danger-title">风险提示</div>
          <ul><li v-for="(t, i) in policyForm.danger_texts" :key="i">{{ t }}</li></ul>
          <label class="check"><input v-model="policyForm.danger_ack" type="checkbox" :disabled="saving" /> 我已知晓上述风险，确认保存</label>
        </div>
      </div>
      <div class="actions">
        <button class="primary" :disabled="saving" @click="submitPolicy">{{ saving ? '保存中...' : '保存' }}</button>
        <button class="ghost" :disabled="saving" @click="showPolicyForm = false">取消</button>
      </div>
    </section>

    <!-- ============ 组 Tab ============ -->
    <section v-if="tab === 'groups'" class="card">
      <div class="toolbar">
        <div class="tb-left"><button class="primary" @click="startNewGroup">＋ 新建组</button></div>
        <span class="mini-hint">地址组写入 nft 集合；域名组会经 unbound 解析后写入临时集合（带 TTL）。</span>
      </div>
      <table>
        <thead>
          <tr><th>名称</th><th>类型</th><th>成员数</th><th>被策略引用</th><th style="width:140px">操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="g in groups" :key="g.id" :class="{ 'row-imp': g.source === 'legacy_import' }">
            <td>
              <strong>{{ g.name }}</strong>
              <span v-if="g.source === 'legacy_import'" class="badge imp" title="从「对象管理」自动导入，在此只读；修改源对象后重启同步">自动导入</span>
              <div v-if="g.description" class="sub">{{ g.description }}</div>
            </td>
            <td><span class="kind" :class="g.kind">{{ KIND_LABEL[g.kind] }}</span></td>
            <td class="mono">{{ g.members.length }}</td>
            <td class="mono refs-cell">
              <span :title="refsForGroup(g).map((r) => r.name + '（' + r.field + '）').join('\n')">{{ g.ref_count ?? 0 }}</span>
              <div v-if="refsForGroup(g).length" class="refs">{{ refsForGroup(g).map((r) => r.name).join('、') }}</div>
            </td>
            <td class="row-act">
              <button class="link" :disabled="g.source === 'legacy_import'" @click="startEditGroup(g.id)">编辑</button>
              <button class="link danger" :disabled="g.source === 'legacy_import'" @click="deleteGroup(g.id)">删除</button>
            </td>
          </tr>
          <tr v-if="!groups.length"><td colspan="5" class="empty">暂无组，点击「新建组」添加。</td></tr>
        </tbody>
      </table>
    </section>

    <section v-if="showGroupForm" class="card form">
      <h3>{{ groupMode === 'edit' ? '编辑组' : '新建组' }}</h3>
      <div class="grid">
        <label>组名称 <span class="req">*</span><input v-model="groupForm.name" :disabled="saving" /></label>
        <label>类型
          <select v-model="groupForm.kind" :disabled="saving">
            <option value="dst_cidr">目的地址组（dst_cidr）</option>
            <option value="geoip">GeoIP 国家组（geoip，成员为国家码）</option>
            <option value="src_cidr">源地址组（src_cidr）</option>
            <option value="domain">域名组（domain）</option>
          </select>
        </label>
        <label class="full">描述<input v-model="groupForm.description" placeholder="可选" :disabled="saving" /></label>
        <label class="full">成员 <span class="req">*</span>
          <textarea v-model="groupMembersText" rows="6" :placeholder="KIND_HINT[groupForm.kind]" :disabled="saving" />
          <span class="mini-hint">空格 / 逗号 / 换行分隔，自动去重。非法行保存时后端会报错。</span>
        </label>
      </div>
      <div class="actions">
        <button class="primary" :disabled="saving" @click="submitGroup">{{ saving ? '保存中...' : '保存' }}</button>
        <button class="ghost" :disabled="saving" @click="showGroupForm = false">取消</button>
      </div>
    </section>

    <!-- ============ 试算 Tab ============ -->
    <section v-if="tab === 'probe'" class="card">
      <div class="toolbar"><div class="tb-left"><strong>流量试算</strong><span class="mini-hint">输入一条流量特征，返回命中链与最终动作，用于排错。</span></div></div>
      <div class="grid">
        <label>源 IP（可选）<input v-model="probeSrc" placeholder="如 192.168.68.10" /></label>
        <label>匹配方式
          <select v-model="probeMode">
            <option value="dst">按目的 IP</option>
            <option value="domain">按域名</option>
          </select>
        </label>
        <label v-if="probeMode === 'dst'">目的 IP<input v-model="probeDst" placeholder="如 8.8.8.8" /></label>
        <label v-else>域名<input v-model="probeDomain" placeholder="如 www.google.com（实际访问域名，勿填通配符）" /></label>
        <div class="full actions">
          <button class="primary" :disabled="probing" @click="runProbe">{{ probing ? '试算中...' : '开始试算' }}</button>
        </div>
      </div>
      <div v-if="probeResult" class="probe-out">
        <div class="probe-summary">
          <div>入口是否进入分流：<strong :class="probeResult.ingress_eligible ? 'ok' : 'err'">{{ probeResult.ingress_eligible ? '是' : '否' }}</strong>（{{ probeResult.ingress_reason }}）</div>
          <div>代理模式：{{ probeResult.proxy_mode }}</div>
          <div>最终动作：<span class="act" :class="probeResult.action === 'direct' ? 'direct' : 'proxy'">{{ probeResult.action === 'direct' ? '直连' : '走代理' }}</span></div>
          <div>命中：{{ layerLabel(probeResult.winner_layer) }} / {{ probeResult.winner_name || probeResult.winner_id }}</div>
          <div v-if="probeResult.reason">说明：{{ probeResult.reason }}</div>
          <div v-if="probeResult.dataplane_note">数据面：{{ probeResult.dataplane_note }}</div>
        </div>
        <table>
          <thead><tr><th>层级</th><th>规则</th><th>动作</th><th>是否命中</th><th>原因</th></tr></thead>
          <tbody>
            <tr v-for="(h, i) in probeResult.chain" :key="i">
              <td>{{ layerLabel(h.layer) }}</td>
              <td class="mono">{{ h.name || h.id || '-' }}</td>
              <td>{{ h.action || '-' }}</td>
              <td><span class="act" :class="h.matched ? 'accept' : 'deny'">{{ h.matched ? '命中' : '未命中' }}</span></td>
              <td class="sub">{{ h.reason }}</td>
            </tr>
          </tbody>
        </table>
        <div v-if="probeResult.resolved_ips && probeResult.resolved_ips.length" class="mono small">
          域名解析 IP（来源 {{ probeResult.resolve_source }}）：{{ probeResult.resolved_ips.join(', ') }}
        </div>
      </div>
    </section>

    <!-- ============ 系统规则 Tab ============ -->
    <section v-if="tab === 'system'" class="card">
      <div class="toolbar">
        <strong>系统规则与数据面状态</strong>
        <span v-if="system" class="mini-hint">数据面快照：{{ system.snapshot_source }}；overlay 应用：
          <span :class="system.dataplane_applied ? 'ok' : 'err'">{{ system.dataplane_applied ? '已应用' : '未应用' }}</span>
        </span>
      </div>
      <div v-if="system" class="sys-grid">
        <div>
          <h4>当前模式</h4>
          <ul class="kv">
            <li>代理模式：{{ system.proxy_mode }}</li>
            <li>路由模式：{{ system.routing_mode }}</li>
            <li>默认方向：{{ defaultActionLabel(system.default_action) }}</li>
            <li>mark 路径：<span class="mono">{{ system.mark_path }}</span></li>
          </ul>
          <div v-if="system.dataplane_note" class="sub">数据面备注：{{ system.dataplane_note }}</div>
        </div>
        <div>
          <h4>安全护栏健康</h4>
          <pre class="json">{{ JSON.stringify(system.safety_rail_health, null, 2) }}</pre>
        </div>
      </div>

      <h4 class="sec">nft 集合（系统）</h4>
      <table>
        <thead><tr><th>集合名</th><th>元素数</th><th>样例</th><th>可写</th></tr></thead>
        <tbody>
          <tr v-for="s in systemSets" :key="s.name">
            <td class="mono">{{ s.name }}</td>
            <td class="mono">{{ s.count }}</td>
            <td class="mono small">{{ s.sample.join(', ') }}</td>
            <td>{{ s.writable }}</td>
          </tr>
        </tbody>
      </table>

      <h4 class="sec">默认规则（系统，可被用户策略覆盖）</h4>
      <table>
        <thead><tr><th>规则</th><th>动作</th><th>层级</th><th>被覆盖</th></tr></thead>
        <tbody>
          <tr v-for="r in system?.default_rules" :key="r.id">
            <td>{{ r.name }}</td>
            <td>{{ r.action }}</td>
            <td>{{ layerLabel(r.layer) }}</td>
            <td>{{ r.covered_by_name ? ('被「' + r.covered_by_name + '」覆盖') : '-' }}</td>
          </tr>
        </tbody>
      </table>

      <div class="two-col">
        <div>
          <h4 class="sec"><code>ip rule</code> 快照</h4>
          <pre class="json">{{ system?.ip_rules || '(无)' }}</pre>
        </div>
        <div>
          <h4 class="sec"><code>table 2022</code> 快照</h4>
          <pre class="json">{{ system?.table_2022 || '(无)' }}</pre>
        </div>
      </div>
    </section>

    <!-- ============ 域名解析 Tab ============ -->
    <section v-if="tab === 'domains'" class="card">
      <div class="toolbar">
        <strong>域名解析映射</strong>
        <span v-if="system" class="mini-hint">解析器：{{ system.domain_map.resolver }}；嗅探：{{ system.domain_map.snoop || '未启用' }}；更新：{{ system.domain_map.updated_at }}</span>
      </div>
      <div v-if="!domainGroups.length" class="empty">暂无域名组数据。先在「地址/域名组」新建域名组并应用到数据面。</div>
      <div v-for="g in domainGroups" :key="g.group_id" class="dom-group">
        <h4>{{ g.group_name }} <span class="mono small">({{ g.usr_dom_set }})</span></h4>
        <table>
          <thead><tr><th>域名 / 学到的查询</th><th>解析 IP</th><th>来源</th><th>过期</th></tr></thead>
          <tbody>
            <tr v-for="(entry, dom) in g.domains" :key="dom">
              <td class="mono">{{ dom }}</td>
              <td class="mono">{{ entry.ips.length ? entry.ips.join(', ') : '-' }}</td>
              <td>{{ entry.source }}</td>
              <td class="sub">-</td>
            </tr>
            <tr v-for="l in g.learned || []" :key="'l-' + l.qname">
              <td class="mono">{{ l.qname }} <span class="sub">(匹配 {{ l.pattern }})</span></td>
              <td class="mono">{{ l.ips.join(', ') }}</td>
              <td>{{ l.source }}</td>
              <td class="sub">{{ l.expires_at }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: #64748b; font-size: 13px; }
.page-head code { background: #f1f5f9; padding: 1px 5px; border-radius: 4px; font-size: 12px; }
button { border: 0; border-radius: 6px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
button.primary { background: #0069d6; color: #fff; }
button.primary.apply { background: #0ea5e9; }
button.ghost { background: #fff; border: 1px solid #cbd5e1; color: #334155; }
button:disabled { opacity: .5; cursor: not-allowed; }
.tabs { display: flex; gap: 6px; flex-wrap: wrap; }
.tabs button { background: #fff; border: 1px solid #cbd5e1; color: #475569; }
.tabs button.active { background: #0069d6; border-color: #0069d6; color: #fff; }
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; overflow: auto; }
.toolbar { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding: 10px 12px; border-bottom: 1px solid #e2e8f0; background: #f8fafc; }
.tb-left { display: flex; gap: 8px; align-items: center; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 9px 12px; border-bottom: 1px solid #f1f5f9; text-align: left; font-size: 13px; vertical-align: top; }
th { color: #64748b; font-weight: 600; background: #f8fafc; white-space: nowrap; }
tbody tr.off { opacity: .55; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 11px; }
.sub { font-size: 11px; color: #94a3b8; margin-top: 2px; }
.warn { font-size: 11px; color: #b45309; margin-top: 2px; }
.mini-hint { font-size: 11px; color: #94a3b8; }
.act { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; }
.act.accept, .act.direct { background: #dcfce7; color: #15803d; }
.act.deny { background: #fee2e2; color: #b91c1c; }
.act.proxy { background: #dbeafe; color: #1d4ed8; }
.kind { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.kind.src_cidr { background: #fef3c7; color: #92400e; }
.kind.dst_cidr { background: #e0e7ff; color: #3730a3; }
.kind.domain { background: #fae8ff; color: #86198f; }
.kind.geoip { background: #dcfce7; color: #166534; }
.switch { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; color: #475569; cursor: pointer; }
.row-act { display: flex; gap: 6px; }
button.link { background: none; padding: 2px 6px; color: #0069d6; border: 0; font-size: 12px; }
button.link.danger { color: #b91c1c; }
button.link.up, button.link.down { color: #475569; }
.empty { text-align: center; color: #94a3b8; padding: 24px; }
.badge { display: inline-block; margin-left: 6px; padding: 1px 7px; border-radius: 9px; font-size: 11px; font-weight: 600; vertical-align: middle; }
.badge.imp { background: #fffbeb; color: #b45309; border: 1px solid #fde68a; }
.refs-cell .refs { font-size: 11px; color: #94a3b8; margin-top: 2px; max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
tr.row-imp td { background: #fffdf7; }
button:disabled { opacity: .45; cursor: not-allowed; }
.form h3 { margin: 0; padding: 10px 14px; border-bottom: 1px solid #e2e8f0; font-size: 14px; background: #f8fafc; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 14px; padding: 14px; }
.grid .full { grid-column: 1 / -1; }
label { display: grid; gap: 5px; color: #334155; font-size: 13px; }
label.check { display: flex; align-items: center; gap: 8px; }
input, select, textarea { border: 1px solid #cbd5e1; border-radius: 6px; padding: 7px 9px; font-size: 13px; background: #fff; }
textarea { resize: vertical; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.req { color: #dc2626; }
.actions { display: flex; gap: 10px; padding: 0 14px 14px; }
.danger-box { border: 1px solid #fecaca; background: #fef2f2; border-radius: 8px; padding: 10px 12px; }
.danger-title { font-weight: 600; color: #b91c1c; font-size: 13px; margin-bottom: 4px; }
.danger-box ul { margin: 0 0 8px; padding-left: 18px; font-size: 12px; color: #7f1d1d; }
.notice { padding: 8px 12px; border-radius: 6px; font-size: 13px; }
.notice.ok { background: #f0fdf4; border: 1px solid #bbf7d0; color: #15803d; }
.notice.err { background: #fef2f2; border: 1px solid #fecaca; color: #b91c1c; }
.probe-out { padding: 12px; display: grid; gap: 12px; }
.probe-summary { display: grid; gap: 4px; font-size: 13px; color: #334155; }
.probe-summary .ok { color: #15803d; }
.probe-summary .err { color: #b91c1c; }
.ok { color: #15803d; }
.err { color: #b91c1c; }
.sys-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; padding: 14px; }
.sys-grid h4, .sec { margin: 0 0 6px; font-size: 13px; color: #334155; }
.sec { padding: 10px 12px 4px; }
.kv { margin: 0; padding-left: 18px; font-size: 13px; color: #334155; }
.kv li { margin-bottom: 3px; }
.json { margin: 0; background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 6px; padding: 8px 10px; font-size: 12px; max-height: 220px; overflow: auto; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.two-col { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; padding: 0 12px 14px; }
.dom-group { padding: 12px; border-top: 1px solid #f1f5f9; }
.dom-group h4 { margin: 0 0 8px; font-size: 14px; }
</style>
