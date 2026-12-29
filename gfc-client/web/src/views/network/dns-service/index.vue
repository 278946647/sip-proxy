<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import JsonBlock from '@/components/common/JsonBlock.vue'
import { dnsApi } from '@/api/dns'
import { policyApi } from '@/api/policy'
import { maintenanceApi } from '@/api/maintenance'
import { asArray, asRecord, textValue } from '@/utils/data'

type Tab = 'overview' | 'upstream' | 'block' | 'static' | 'domestic' | 'lists'
type Kind = 'block' | 'static' | 'domestic-forward'

const KINDS: Array<{ key: Kind; tab: Tab; label: string; placeholder: string; hint: string }> = [
  { key: 'block', tab: 'block', label: '域名阻断', placeholder: '# 每行一个域名（命中返回 NXDOMAIN）\nad.example.com', hint: '命中的域名 unbound 直接返回 NXDOMAIN，用于广告/恶意域名过滤。' },
  { key: 'static', tab: 'static', label: '静态解析', placeholder: '# 每行：域名 IPv4\nmyhost.lan 192.168.68.10', hint: '自定义 hosts 映射，优先级高于上游解析结果。' },
  { key: 'domestic-forward', tab: 'domestic', label: '指定域名走国内', placeholder: '# 每行：域名 [上游...]\nspeedtest.net\nbank.com 223.5.5.5', hint: '这些域名强制走国内上游解析；不填上游则使用默认国内 DNS。' },
]

const tab = ref<Tab>('overview')
const tabs: Array<{ key: Tab; label: string }> = [
  { key: 'overview', label: '总览' },
  { key: 'upstream', label: '上游与分流' },
  { key: 'block', label: '域名阻断' },
  { key: 'static', label: '静态解析' },
  { key: 'domestic', label: '指定走国内' },
  { key: 'lists', label: '列表与工具' },
]

// —— 总览数据 ——
const overviewLoading = ref(false)
const status = ref<Record<string, unknown>>({})
const lists = ref<Record<string, unknown>>({})
const dnsStats = ref<Record<string, unknown>>({})
const settings = ref<Record<string, unknown>>({})

const checkOk = computed(() => {
  const c = asRecord(status.value.check)
  return c.ok !== false && !c.error
})
const listSummary = computed(() => {
  const ls = asRecord(lists.value.lists || lists.value)
  return Object.keys(ls).map((name) => {
    const r = asRecord(ls[name])
    return { name, count: textValue(r.count || r.lines, '0') }
  })
})

async function loadOverview() {
  overviewLoading.value = true
  try {
    const [s, l, d, st, ds] = await Promise.all([dnsApi.status(), policyApi.dnsLists(), maintenanceApi.dnsStats(), maintenanceApi.settings(), dnsApi.datasets()])
    if (s.ok) status.value = s.data
    if (l.ok) lists.value = l.data
    if (d.ok) dnsStats.value = d.data
    if (st.ok) settings.value = st.data
    if (ds.ok) datasets.value = asArray(ds.data.datasets) as Record<string, unknown>[]
  } finally {
    overviewLoading.value = false
  }
}

// —— 解析测试 ——
const lookupQ = ref('')
const lookupRes = ref<Record<string, unknown> | null>(null)
const lookupLoading = ref(false)
async function doLookup() {
  if (!lookupQ.value.trim()) return
  lookupLoading.value = true
  lookupRes.value = null
  try {
    const res = await dnsApi.lookup(lookupQ.value.trim())
    lookupRes.value = res.ok ? res.data : { error: res.error?.message }
  } finally {
    lookupLoading.value = false
  }
}

// —— 上游与分流 ——
const upstream = reactive({
  domestic: '223.5.5.5',
  domesticSecondary: '119.29.29.29',
  international: '1.1.1.1',
  internationalSecondary: '',
  mode: 'doh' as 'doh' | 'plain',
  fallback: true,
  doh: '',
  ecs: true,
})
const upstreamSaving = ref(false)
const upstreamMsg = ref('')
async function loadUpstream() {
  const res = await maintenanceApi.settings()
  if (res.ok) {
    upstream.domestic = textValue(res.data.dns_domestic, upstream.domestic)
    upstream.domesticSecondary = textValue(res.data.dns_domestic_secondary, upstream.domesticSecondary)
    upstream.international = textValue(res.data.dns_intl || res.data.dns_international, upstream.international)
    upstream.internationalSecondary = textValue(res.data.dns_intl_secondary, upstream.internationalSecondary)
    upstream.mode = res.data.dns_intl_mode === 'plain' ? 'plain' : 'doh'
    upstream.fallback = res.data.dns_intl_fallback !== false
    upstream.doh = textValue(res.data.dns_doh, '')
    upstream.ecs = Boolean(res.data.dns_ecs ?? upstream.ecs)
  }
}
async function saveUpstream() {
  upstreamSaving.value = true
  upstreamMsg.value = ''
  try {
    const res = await maintenanceApi.updateSettings({
      dns_domestic: upstream.domestic,
      dns_domestic_secondary: upstream.domesticSecondary,
      dns_intl: upstream.international,
      dns_intl_secondary: upstream.internationalSecondary,
      dns_intl_mode: upstream.mode,
      dns_intl_fallback: upstream.fallback,
      dns_doh: upstream.doh,
      dns_ecs: upstream.ecs,
    })
    if (!res.ok) {
      upstreamMsg.value = res.error?.message ?? '保存失败'
      return
    }
    const reload = res.data?.dns_reload as { ok?: boolean; message?: string } | undefined
    upstreamMsg.value =
      reload && reload.ok === false
        ? (reload.message ?? 'DNS 已保存，但 unbound 重载失败')
        : '上游设置已保存并重载 DNS；国际 DNS 已同步到平台线路。'
    await loadUpstream()
  } finally {
    upstreamSaving.value = false
  }
}

// —— snippet 编辑器（block / static / domestic-forward 共用）——
interface SnipState {
  content: string
  generated: string
  audit: Record<string, unknown> | null
  force: boolean
  dirty: boolean
  saving: boolean
  msg: string
  showGen: boolean
}
const snip = reactive<Record<Kind, SnipState>>({
  block: freshSnip(),
  static: freshSnip(),
  'domestic-forward': freshSnip(),
})
function freshSnip(): SnipState {
  return { content: '', generated: '', audit: null, force: false, dirty: false, saving: false, msg: '', showGen: false }
}
function lineCount(content: string): number {
  return content.split('\n').map((l) => l.trim()).filter((l) => l && !l.startsWith('#')).length
}
const kindForTab = (t: Tab): Kind | null => (KINDS.find((k) => k.tab === t)?.key ?? null)

async function loadSnippet(kind: Kind) {
  const res = await dnsApi.getSnippet(kind)
  if (res.ok) {
    snip[kind].content = textValue(res.data.content, '')
    snip[kind].generated = textValue(res.data.generated, '')
    snip[kind].dirty = false
    snip[kind].msg = ''
  }
}
async function auditKind(kind: Kind) {
  const res = await dnsApi.auditSnippet(kind, snip[kind].content)
  snip[kind].audit = res.ok ? res.data : { error: res.error?.message }
}
async function saveKind(kind: Kind) {
  snip[kind].saving = true
  snip[kind].msg = ''
  try {
    const res = await dnsApi.putSnippet(kind, snip[kind].content, snip[kind].force)
    if (res.ok) {
      snip[kind].generated = textValue(res.data.generated, '')
      snip[kind].audit = asRecord(res.data.audit)
      snip[kind].dirty = false
      snip[kind].force = false
      snip[kind].msg = `已保存并重载 DNS${res.data.message ? '：' + textValue(res.data.message) : ''}`
    } else {
      // 校验失败：回显 check/audit 供定位
      snip[kind].audit = asRecord(res.data?.audit) || snip[kind].audit
      snip[kind].msg = res.error?.message ?? '保存失败（可能存在冲突，勾选「强制覆盖」后重试）'
    }
  } finally {
    snip[kind].saving = false
  }
}

// 进入某 snippet tab 时懒加载
const loadedTabs = new Set<Tab>()
function switchTab(t: Tab) {
  tab.value = t
  if (t === 'overview') void loadOverview()
  if (t === 'upstream' && !loadedTabs.has('upstream')) { loadedTabs.add('upstream'); void loadUpstream() }
  const kind = kindForTab(t)
  if (kind && !snip[kind].dirty && !loadedTabs.has(t)) {
    loadedTabs.add(t)
    void loadSnippet(kind)
  }
}

// —— 列表与工具 ——
const listName = ref('block')
const listAction = ref<'append' | 'delete'>('append')
const listDomains = ref('')
const listImportReplace = ref(false)
const listExport = ref('')
const listMsg = ref('')
const listSaving = ref(false)
const listNames = computed(() => listSummary.value.map((x) => x.name))

async function loadLists() {
  const res = await policyApi.dnsLists()
  if (res.ok) {
    lists.value = res.data
    if (!listNames.value.includes(listName.value) && listNames.value[0]) listName.value = listNames.value[0]
  }
}
function domainLines() {
  return listDomains.value.split('\n').map((s) => s.trim()).filter(Boolean)
}
async function updateList() {
  const lines = domainLines()
  if (!lines.length) { listMsg.value = '请输入至少一个域名'; return }
  listSaving.value = true; listMsg.value = ''
  try {
    const res = await policyApi.updateDnsList(listName.value, { action: listAction.value, domains: lines })
    listMsg.value = res.ok ? `${listAction.value === 'append' ? '追加' : '删除'} ${lines.length} 条完成` : (res.error?.message ?? '操作失败')
    listDomains.value = ''
    await loadLists()
  } finally { listSaving.value = false }
}
async function importList() {
  listSaving.value = true; listMsg.value = ''
  try {
    const res = await policyApi.importDnsList(listName.value, { content: listDomains.value, replace: listImportReplace.value })
    listMsg.value = res.ok ? '导入完成' : (res.error?.message ?? '导入失败')
    await loadLists()
  } finally { listSaving.value = false }
}
async function exportList() {
  listSaving.value = true
  try {
    const res = await policyApi.exportDnsList(listName.value)
    listExport.value = res.ok ? textValue(res.data.content) : (res.error?.message ?? '')
  } finally { listSaving.value = false }
}

// CN 列表工具
const cnMsg = ref('')
const cnBusy = ref('')
const backups = computed(() => asArray(status.value.backups).map(String))
async function cnOp(op: 'sync' | 'backup' | 'update', backupName = '') {
  cnBusy.value = op; cnMsg.value = ''
  try {
    let res
    if (op === 'sync') res = await dnsApi.cnSync()
    else if (op === 'backup') res = await dnsApi.cnBackup()
    else res = await dnsApi.easyUpdate()
    cnMsg.value = res.ok ? '完成：' + textValue(res.data.message ?? (backupName || '已执行')) : (res.error?.message ?? '操作失败')
    await loadOverview()
  } finally { cnBusy.value = '' }
}
async function cnRestore(name: string) {
  if (!name) return
  cnBusy.value = 'restore'; cnMsg.value = ''
  try {
    const res = await dnsApi.cnRestore(name)
    cnMsg.value = res.ok ? `已恢复 ${name}` : (res.error?.message ?? '恢复失败')
    await loadOverview()
  } finally { cnBusy.value = '' }
}

// ADR-0008 规则数据（在线更新）：cn_ip → nft TO_CN / no_steal_dst，cn_domain → unbound
const datasets = ref<Record<string, unknown>[]>([])
const dsBusy = ref('')
const dsMsg = ref('')
async function dsUpdate(kind: string, confirmFlag = false) {
  dsBusy.value = 'update-' + kind
  dsMsg.value = ''
  try {
    const res = await dnsApi.updateDataset(kind, confirmFlag)
    if (res.ok) {
      dsMsg.value = textValue(res.data.message, '已更新')
      await loadOverview()
      return
    }
    const msg = res.error?.message ?? '更新失败'
    if (!confirmFlag && msg.includes('confirm=true')) {
      if (window.confirm(`${msg}\n\n继续更新？`)) {
        await dsUpdate(kind, true)
      } else {
        dsMsg.value = '已取消'
      }
      return
    }
    dsMsg.value = msg
  } finally { dsBusy.value = '' }
}
async function dsRollback(kind: string) {
  if (!window.confirm('回滚会用备份覆盖当前数据并重放数据面，确认继续？')) return
  dsBusy.value = 'rollback-' + kind
  dsMsg.value = ''
  try {
    const res = await dnsApi.rollbackDataset(kind)
    dsMsg.value = res.ok ? textValue(res.data.message, '已回滚') : (res.error?.message ?? '回滚失败')
    await loadOverview()
  } finally { dsBusy.value = '' }
}

// 全局冲突检索：逐 kind audit 汇总
const globalAudit = ref<Record<string, unknown> | null>(null)
const globalAuditBusy = ref(false)
async function runGlobalAudit() {
  globalAuditBusy.value = true
  globalAudit.value = {}
  try {
    for (const k of KINDS) {
      if (!snip[k.key].content) await loadSnippet(k.key)
      const res = await dnsApi.auditSnippet(k.key, snip[k.key].content)
      ;(globalAudit.value as any)[k.label] = res.ok ? res.data : { error: res.error?.message }
    }
  } finally { globalAuditBusy.value = false }
}

onMounted(() => { void loadOverview() })
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>DNS 服务</h2>
        <p>系统 DNS 由 unbound 接管：CN 域名走国内上游，其余走国际上游。在此统一配置上游、分流、阻断、静态解析与域名列表。</p>
      </div>
      <button :disabled="overviewLoading" @click="loadOverview">{{ overviewLoading ? '刷新中...' : '刷新' }}</button>
    </header>

    <nav class="tabs">
      <button v-for="t in tabs" :key="t.key" :class="{ on: tab === t.key }" @click="switchTab(t.key)">{{ t.label }}</button>
    </nav>

    <!-- 总览 -->
    <div v-if="tab === 'overview'" class="grid">
      <div class="card">
        <h3>运行状态</h3>
        <div class="kv"><span>配置校验</span><strong :class="checkOk ? 'ok' : 'bad'">{{ checkOk ? '正常' : '异常' }}</strong></div>
        <div class="kv"><span>国内上游</span><strong class="mono">{{ textValue(settings.dns_domestic, '-') }}</strong></div>
        <div class="kv"><span>国际上游</span><strong class="mono">{{ textValue(settings.dns_intl || settings.dns_international, '-') }}</strong></div>
        <div class="kv"><span>DNS 探测</span><strong>{{ textValue(dnsStats.ok, '-') }}</strong></div>
      </div>
      <div class="card">
        <h3>规则条数</h3>
        <div class="kv"><span>域名阻断</span><strong>{{ lineCount(snip.block.content) || (status.block_bytes ? '—' : '0') }}</strong></div>
        <div class="kv"><span>静态解析</span><strong>{{ lineCount(snip.static.content) }}</strong></div>
        <div class="kv"><span>指定走国内</span><strong>{{ lineCount(snip['domestic-forward'].content) }}</strong></div>
        <div class="kv"><span>CN 列表大小</span><strong class="mono">{{ textValue(status.cn_bytes, '-') }}</strong></div>
      </div>
      <div class="card">
        <h3>域名列表</h3>
        <div v-for="l in listSummary" :key="l.name" class="kv"><span>{{ l.name }}</span><strong>{{ l.count }}</strong></div>
      </div>
      <div class="card wide">
        <h3>解析测试</h3>
        <div class="row">
          <input v-model="lookupQ" placeholder="输入域名，如 baidu.com" @keyup.enter="doLookup" />
          <button class="primary" :disabled="lookupLoading || !lookupQ.trim()" @click="doLookup">{{ lookupLoading ? '解析中...' : '测试解析' }}</button>
        </div>
        <p class="hint">用于验证该域名命中国内还是国际上游、解析结果是否符合预期。</p>
        <JsonBlock v-if="lookupRes" title="解析结果" :data="lookupRes" />
      </div>
    </div>

    <!-- 上游与分流 -->
    <div v-if="tab === 'upstream'" class="card">
      <h3>上游解析器</h3>
      <div class="form-grid">
        <label>国内 DNS 主<input v-model="upstream.domestic" placeholder="223.5.5.5" /></label>
        <label>国内 DNS 备<input v-model="upstream.domesticSecondary" placeholder="119.29.29.29" /></label>
        <label>国际 DNS 主<input v-model="upstream.international" placeholder="1.1.1.1" /></label>
        <label>国际 DNS 备<input v-model="upstream.internationalSecondary" placeholder="可选，如 9.9.9.9" /></label>
        <label>国际解析协议
          <select v-model="upstream.mode">
            <option value="doh">DoH（443，推荐）</option>
            <option value="plain">明文 53（当地 DNS）</option>
          </select>
        </label>
        <label class="switch"><input v-model="upstream.fallback" type="checkbox" /> 允许回退到节点 WAN 解析</label>
        <label>DoH URL<input v-model="upstream.doh" placeholder="https://dns.google/dns-query" /></label>
        <label class="switch"><input v-model="upstream.ecs" type="checkbox" /> 启用 ECS</label>
      </div>
      <p class="hint">
        分流规则：命中 CN 域名列表的查询走国内上游，其余默认走国际上游。国内 DNS 明文 53 仅在本机生效；
        国际 DNS 会同步到平台线路，节点按「SOCKS 出口 → WAN 主 → WAN 备 → 本地解析」探测切换。
      </p>
      <div v-if="upstreamMsg" class="mini ok">{{ upstreamMsg }}</div>
      <div class="actions"><button class="primary" :disabled="upstreamSaving" @click="saveUpstream">{{ upstreamSaving ? '保存中...' : '保存并重载 DNS' }}</button></div>
    </div>

    <!-- snippet 编辑器：block / static / domestic-forward -->
    <template v-for="k in KINDS" :key="k.key">
      <div v-if="tab === k.tab" class="card">
        <h3>{{ k.label }} <span class="cnt">{{ lineCount(snip[k.key].content) }} 条</span></h3>
        <p class="hint">{{ k.hint }}</p>
        <textarea v-model="snip[k.key].content" rows="14" :placeholder="k.placeholder" spellcheck="false" @input="snip[k.key].dirty = true" />
        <div class="row">
          <button class="primary" :disabled="snip[k.key].saving" @click="auditKind(k.key)">冲突检测</button>
          <button class="primary" :disabled="snip[k.key].saving" @click="saveKind(k.key)">{{ snip[k.key].saving ? '保存中...' : '保存并重载' }}</button>
          <label class="switch"><input v-model="snip[k.key].force" type="checkbox" /> 强制覆盖（忽略冲突）</label>
          <button class="ghost" @click="snip[k.key].showGen = !snip[k.key].showGen">{{ snip[k.key].showGen ? '收起' : '查看' }}生成配置</button>
        </div>
        <div v-if="snip[k.key].msg" class="mini" :class="snip[k.key].msg.includes('失败') ? 'err' : 'ok'">{{ snip[k.key].msg }}</div>
        <JsonBlock v-if="snip[k.key].audit" title="冲突检测 / 校验结果" :data="snip[k.key].audit" />
        <pre v-if="snip[k.key].showGen" class="gen">{{ snip[k.key].generated || '(暂无生成内容)' }}</pre>
      </div>
    </template>

    <!-- 列表与工具 -->
    <div v-if="tab === 'lists'" class="grid">
      <div class="card">
        <h3>域名列表管理</h3>
        <div class="row">
          <label>列表
            <select v-model="listName"><option v-for="n in listNames" :key="n" :value="n">{{ n }}</option></select>
          </label>
          <label>动作
            <select v-model="listAction"><option value="append">追加</option><option value="delete">删除</option></select>
          </label>
          <button class="ghost" :disabled="listSaving" @click="loadLists">刷新</button>
        </div>
        <textarea v-model="listDomains" rows="6" placeholder="每行一个域名" />
        <label class="switch"><input v-model="listImportReplace" type="checkbox" /> 导入时替换整个列表</label>
        <div class="actions">
          <button class="primary" :disabled="listSaving" @click="updateList">按行追加/删除</button>
          <button class="ghost" :disabled="listSaving" @click="importList">导入内容</button>
          <button class="ghost" :disabled="listSaving" @click="exportList">导出列表</button>
        </div>
        <div v-if="listMsg" class="mini ok">{{ listMsg }}</div>
        <pre v-if="listExport" class="gen">{{ listExport }}</pre>
      </div>

      <div class="card">
        <h3>CN 域名列表</h3>
        <p class="hint">「从内置同步」把镜像内置数据重新落盘到生效位置；「重新渲染并重载」只重写配置并 reload（不下载数据）。在线拉取最新数据请用下方「规则数据」。</p>
        <div class="actions">
          <button class="primary" :disabled="cnBusy !== ''" @click="cnOp('sync')">{{ cnBusy === 'sync' ? '同步中...' : '从内置同步' }}</button>
          <button class="ghost" :disabled="cnBusy !== ''" @click="cnOp('backup')">备份当前</button>
          <button class="ghost" :disabled="cnBusy !== ''" @click="cnOp('update')">{{ cnBusy === 'update' ? '重载中...' : '重新渲染并重载' }}</button>
        </div>
        <div v-if="cnMsg" class="mini ok">{{ cnMsg }}</div>
        <div v-if="backups.length" class="kv-list">
          <span class="muted">备份：</span>
          <button v-for="b in backups" :key="b" class="link" @click="cnRestore(b)">{{ b }}</button>
        </div>
      </div>

      <div class="card wide">
        <h3>规则数据（在线更新）</h3>
        <p class="hint">国内 IP 库驱动 nft <code>TO_CN</code> 与透明模式 <code>no_steal_dst</code>；国内域名库驱动 unbound forward-zone。更新会重新灌集合（透明模式下重建 netdev 表）并重载 DNS，完成后自动备份上一版。</p>
        <div v-for="ds in datasets" :key="String(ds.kind)" class="kv-list">
          <div class="kv">
            <span>{{ textValue(ds.title, String(ds.kind)) }}</span>
            <strong>{{ textValue(ds.entries, '0') }} 条 · {{ ds.layer === 'override' ? '在线更新' : ds.layer === 'bundled' ? '镜像内置' : '缺失' }}</strong>
          </div>
          <div class="kv"><span>更新时间</span><strong class="mono">{{ textValue(ds.updated_at, '-') }}</strong></div>
          <div class="kv"><span>来源</span><strong class="mono">{{ textValue(ds.source, '-') }}</strong></div>
          <div class="kv"><span>sha256</span><strong class="mono">{{ textValue(ds.sha8, '-') }}</strong></div>
          <div v-if="ds.last_error" class="hint">上次失败：{{ textValue(ds.last_error) }}</div>
          <div class="actions">
            <button class="primary" :disabled="dsBusy !== ''" @click="dsUpdate(String(ds.kind))">{{ dsBusy === 'update-' + String(ds.kind) ? '更新中...' : '立即更新' }}</button>
            <button class="ghost" :disabled="dsBusy !== ''" @click="dsRollback(String(ds.kind))">{{ dsBusy === 'rollback-' + String(ds.kind) ? '回滚中...' : '回滚上一版' }}</button>
          </div>
        </div>
        <div v-if="dsMsg" class="mini ok">{{ dsMsg }}</div>
      </div>

      <div class="card wide">
        <h3>全局冲突检索</h3>
        <p class="hint">一键对阻断 / 静态 / 指定走国内 三类规则做冲突检测（例如同一域名既被阻断又被静态解析）。</p>
        <div class="actions"><button class="primary" :disabled="globalAuditBusy" @click="runGlobalAudit">{{ globalAuditBusy ? '检索中...' : '开始检索' }}</button></div>
        <JsonBlock v-if="globalAudit" title="冲突检索结果" :data="globalAudit" />
      </div>
    </div>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: #64748b; font-size: 13px; }
.page-head button { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 6px 12px; cursor: pointer; }
.tabs { display: flex; gap: 6px; flex-wrap: wrap; border-bottom: 1px solid #e2e8f0; }
.tabs button { border: none; background: transparent; padding: 9px 14px; cursor: pointer; color: #64748b; font-size: 13px; border-bottom: 2px solid transparent; }
.tabs button.on { color: #0069d6; border-bottom-color: #0069d6; font-weight: 600; }
.grid { display: grid; gap: 14px; grid-template-columns: repeat(auto-fit, minmax(260px, 1fr)); }
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; padding: 14px 16px; display: grid; gap: 10px; align-content: start; }
.card.wide { grid-column: 1 / -1; }
.card h3 { margin: 0; font-size: 14px; color: #334155; display: flex; align-items: center; gap: 8px; }
.cnt { font-size: 12px; color: #64748b; background: #f1f5f9; padding: 1px 8px; border-radius: 999px; font-weight: 500; }
.kv { display: flex; justify-content: space-between; gap: 10px; font-size: 13px; border-bottom: 1px dashed #e2e8f0; padding: 5px 0; }
.kv span { color: #64748b; }
.kv-list { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; font-size: 12px; }
.ok { color: #15803d; } .bad { color: #dc2626; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.muted { color: #94a3b8; }
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px; }
label { display: grid; gap: 5px; font-size: 12px; color: #475569; }
.switch { display: inline-flex; align-items: center; gap: 6px; cursor: pointer; }
.row { display: flex; flex-wrap: wrap; gap: 10px; align-items: flex-end; }
.row > label { flex: 1; min-width: 120px; }
input, select, textarea { border: 1px solid #cbd5e1; border-radius: 8px; padding: 7px 9px; font-size: 13px; background: #fff; }
textarea { width: 100%; resize: vertical; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.actions { display: flex; gap: 10px; flex-wrap: wrap; }
button.primary { background: #0069d6; color: #fff; border: none; border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
button.ghost { background: #fff; border: 1px solid #cbd5e1; border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; color: #334155; }
button.link { background: none; border: none; color: #0069d6; cursor: pointer; padding: 2px 6px; font-size: 12px; }
button:disabled { opacity: .55; cursor: not-allowed; }
.hint { margin: 0; font-size: 12px; color: #64748b; }
.gen { margin: 0; white-space: pre-wrap; max-height: 280px; overflow: auto; background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 8px; padding: 10px; font-size: 12px; }
.mini { padding: 6px 10px; border-radius: 6px; font-size: 12px; }
.mini.ok { background: #f0fdf4; color: #15803d; border: 1px solid #bbf7d0; }
.mini.err { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
</style>
