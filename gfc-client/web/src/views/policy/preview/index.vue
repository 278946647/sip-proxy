<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import JsonBlock from '@/components/common/JsonBlock.vue'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import { objectsApi } from '@/api/objects'
import type { PolicyEffective, RenderRule } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'
import { ruleSignature } from '@/utils/validate'

const SNAPSHOT_KEY = 'gfc.preview.lastApplied'

const loading = ref(false)
const applying = ref(false)
const error = ref('')
const message = ref('')
const elapsed = ref<number | null>(null)
const rulesJson = ref<unknown>([])
const effective = ref<PolicyEffective | null>(null)

// 应用确认与分步反馈（D16）
const confirmOpen = ref(false)
const applyStep = ref<'' | 'render' | 'reload' | 'done'>('')
let stepTimer: number | undefined

// 折叠状态（D13）
const collapsed = reactive<Record<'proxy' | 'direct', boolean>>({ proxy: false, direct: false })

// 上次应用快照（D15）
const lastSnapshot = ref<string[]>([])

const rules = computed<RenderRule[]>(() => effective.value?.rules ?? [])

function loadSnapshot() {
  try {
    const raw = localStorage.getItem(SNAPSHOT_KEY)
    lastSnapshot.value = raw ? (JSON.parse(raw) as string[]) : []
  } catch {
    lastSnapshot.value = []
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [audit, eff] = await Promise.all([objectsApi.auditPolicy(), objectsApi.effectivePolicy()])
    let parsed: unknown = []
    try {
      parsed = JSON.parse(audit.data?.rules_json || '[]')
    } catch {
      parsed = audit.data?.rules_json || ''
    }
    rulesJson.value = parsed
    effective.value = eff.data ?? null
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

// —— D14：冲突检测（同一域名/网段/GeoIP 同时出现在 proxy 与 direct）——
function collectConflicts(key: 'domain_suffix' | 'ip_cidr' | 'geoip'): Set<string> {
  const seen = new Map<string, Set<string>>()
  for (const r of rules.value) {
    const action = (r.Action || 'proxy').toLowerCase()
    for (const item of r[key] ?? []) {
      const k = item.toLowerCase()
      if (!seen.has(k)) seen.set(k, new Set())
      seen.get(k)!.add(action)
    }
  }
  const out = new Set<string>()
  for (const [k, actions] of seen) {
    if (actions.size > 1) out.add(k)
  }
  return out
}

const conflictDomains = computed(() => collectConflicts('domain_suffix'))
const conflictCidrs = computed(() => collectConflicts('ip_cidr'))
const conflictGeos = computed(() => collectConflicts('geoip'))
const conflictCount = computed(
  () => conflictDomains.value.size + conflictCidrs.value.size + conflictGeos.value.size,
)

function ruleHasConflict(rule: RenderRule): boolean {
  const hit = (list: string[] | undefined, set: Set<string>) =>
    (list ?? []).some((x) => set.has(x.toLowerCase()))
  return (
    hit(rule.domain_suffix, conflictDomains.value) ||
    hit(rule.ip_cidr, conflictCidrs.value) ||
    hit(rule.geoip, conflictGeos.value)
  )
}

// —— D13：按动作分组 ——
const grouped = computed(() => {
  const proxy = rules.value.filter((r) => (r.Action || 'proxy').toLowerCase() !== 'direct')
  const direct = rules.value.filter((r) => (r.Action || 'proxy').toLowerCase() === 'direct')
  return [
    { key: 'proxy' as const, label: '走代理', rows: proxy },
    { key: 'direct' as const, label: '直连', rows: direct },
  ]
})

function toggleGroup(key: 'proxy' | 'direct') {
  collapsed[key] = !collapsed[key]
}

// —— D15：与上次应用快照对比 ——
const currentSignatures = computed(() => rules.value.map(ruleSignature))
const diffAdded = computed(() => {
  const prev = new Set(lastSnapshot.value)
  return currentSignatures.value.filter((s, i) => !prev.has(s) && currentSignatures.value.indexOf(s) === i)
})
const diffRemoved = computed(() => {
  const cur = new Set(currentSignatures.value)
  return lastSnapshot.value.filter((s) => !cur.has(s))
})
const hasSnapshot = computed(() => lastSnapshot.value.length > 0)

function describeSignature(sig: string): string {
  const [action, domains, cidrs, geos] = sig.split('|')
  const parts: string[] = []
  parts.push(action === 'direct' ? '直连' : '走代理')
  if (domains) parts.push(`域名 ${domains.split(',').length} 条`)
  if (cidrs) parts.push(`网段 ${cidrs.split(',').length} 条`)
  if (geos) parts.push(`GeoIP ${geos}`)
  return parts.join(' · ')
}

// —— D16：应用过程 ——
function askApply() {
  confirmOpen.value = true
}

async function apply() {
  confirmOpen.value = false
  applying.value = true
  error.value = ''
  message.value = ''
  elapsed.value = null
  applyStep.value = 'render'
  stepTimer = window.setTimeout(() => {
    if (applying.value) applyStep.value = 'reload'
  }, 700)

  const start = performance.now()
  try {
    const res = await objectsApi.applyPolicy()
    elapsed.value = Math.round(performance.now() - start)
    if (res.ok) {
      message.value = res.data?.message || '已应用'
      lastSnapshot.value = [...currentSignatures.value]
      try {
        localStorage.setItem(SNAPSHOT_KEY, JSON.stringify(lastSnapshot.value))
      } catch {
        /* localStorage 不可用时忽略 */
      }
      applyStep.value = 'done'
      await load()
    } else {
      error.value = res.error?.message || '应用失败'
      applyStep.value = ''
    }
  } catch (err) {
    elapsed.value = Math.round(performance.now() - start)
    error.value = errorMessage(err, '应用失败')
    applyStep.value = ''
  } finally {
    applying.value = false
    if (stepTimer) window.clearTimeout(stepTimer)
  }
}

function stepLabel(): string {
  if (applyStep.value === 'render') return '正在渲染配置…'
  if (applyStep.value === 'reload') return '正在重启数据面服务…'
  if (applyStep.value === 'done') return '已应用'
  return applying.value ? '应用中…' : '应用到设备'
}

function ruleAction(rule: RenderRule): string {
  return (rule.Action || 'proxy').toLowerCase() === 'direct' ? '直连' : '走代理'
}

function joinList(list?: string[]): string {
  return list && list.length ? list.join(', ') : '—'
}

onMounted(() => {
  loadSnapshot()
  load()
})

onBeforeUnmount(() => {
  if (stepTimer) window.clearTimeout(stepTimer)
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>策略预览与应用</h2>
        <p>先查看对象展开后的路由规则，确认无误后应用到设备。</p>
      </div>
      <div class="actions">
        <button class="ghost" :disabled="loading" @click="load">刷新预览</button>
        <button :disabled="applying || loading" @click="askApply">
          {{ stepLabel() }}
        </button>
      </div>
    </header>

    <p v-if="message" class="message">
      {{ message }}<span v-if="elapsed !== null">（耗时 {{ elapsed }} ms）</span>
    </p>
    <p v-if="error" class="error">{{ error }}</p>

    <div class="stats">
      <div class="stat"><span>地址对象</span><strong>{{ effective?.address_count ?? 0 }}</strong></div>
      <div class="stat"><span>地址分组</span><strong>{{ effective?.group_count ?? 0 }}</strong></div>
      <div class="stat"><span>应用条目</span><strong>{{ effective?.app_count ?? 0 }}</strong></div>
      <div class="stat"><span>生成规则</span><strong>{{ rules.length }}</strong></div>
    </div>

    <!-- D14 冲突提示 -->
    <div v-if="conflictCount" class="conflict-banner">
      <strong>检测到 {{ conflictCount }} 条冲突项</strong>
      <span>同一域名 / 网段 / GeoIP 同时出现在「走代理」与「直连」规则中，实际命中取决于规则顺序，建议调整。</span>
      <div class="conflict-tags">
        <span v-for="d in [...conflictDomains]" :key="'d-' + d" class="tag">域名 {{ d }}</span>
        <span v-for="c in [...conflictCidrs]" :key="'c-' + c" class="tag">网段 {{ c }}</span>
        <span v-for="g in [...conflictGeos]" :key="'g-' + g" class="tag">GeoIP {{ g }}</span>
      </div>
    </div>

    <!-- D15 变更摘要 -->
    <div class="diff-panel">
      <div class="diff-head">
        <strong>变更摘要</strong>
        <span class="muted">
          {{ hasSnapshot ? `对比上次应用快照：新增 ${diffAdded.length} 条，移除 ${diffRemoved.length} 条` : '尚无上次应用快照，首次应用后即可对比后续变更' }}
        </span>
      </div>
      <ul v-if="diffAdded.length || diffRemoved.length" class="diff-list">
        <li v-for="(s, i) in diffAdded" :key="'add-' + i" class="add">＋ {{ describeSignature(s) }}</li>
        <li v-for="(s, i) in diffRemoved" :key="'rm-' + i" class="remove">－ {{ describeSignature(s) }}</li>
      </ul>
    </div>

    <!-- D13 分组折叠 -->
    <div v-for="group in grouped" :key="group.key" class="panel">
      <button class="panel-head" type="button" @click="toggleGroup(group.key)">
        <span>
          <span class="caret" :class="{ open: !collapsed[group.key] }">▸</span>
          {{ group.label }}
          <em>{{ group.rows.length }} 条</em>
        </span>
        <span class="act" :class="group.key">{{ group.label }}</span>
      </button>
      <table v-if="!collapsed[group.key] && group.rows.length" class="stack">
        <thead>
          <tr>
            <th>动作</th>
            <th>域名后缀</th>
            <th>IP 网段</th>
            <th>GeoIP</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(rule, index) in group.rows" :key="index" :class="{ conflict: ruleHasConflict(rule) }">
            <td data-label="动作">
              <span class="act" :class="group.key">{{ ruleAction(rule) }}</span>
              <span v-if="ruleHasConflict(rule)" class="conflict-flag">冲突</span>
            </td>
            <td data-label="域名后缀" class="mono">{{ joinList(rule.domain_suffix) }}</td>
            <td data-label="IP 网段" class="mono">{{ joinList(rule.ip_cidr) }}</td>
            <td data-label="GeoIP">{{ joinList(rule.geoip) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else-if="!collapsed[group.key]" class="empty">该分组暂无规则</p>
    </div>

    <p v-if="!rules.length && !loading" class="empty-tip">还没有可渲染的对象规则，请先在「策略对象」中创建地址/分组/应用。</p>

    <JsonBlock title="dry-run 规则 JSON（/policy/audit）" :data="rulesJson" />

    <!-- 应用确认 -->
    <AppModal :open="confirmOpen" title="确认应用" :width="420" @close="confirmOpen = false">
      <p class="confirm-msg">应用将重新渲染 sing-box 配置并重启数据平面服务，期间网络可能短暂中断。继续？</p>
      <div class="app-form-actions">
        <AppButton variant="ghost" @click="confirmOpen = false">取消</AppButton>
        <AppButton variant="danger" @click="apply">确认应用</AppButton>
      </div>
    </AppModal>
  </section>
</template>

<style scoped>
.page {
  display: grid;
  gap: 12px;
}

.actions {
  display: flex;
  gap: 8px;
}

button {
  border: 0;
  border-radius: 6px;
  padding: 8px 12px;
  color: #fff;
  background: var(--brand);
  cursor: pointer;
}

button.ghost {
  color: var(--brand);
  background: var(--brand-soft);
}

button:disabled {
  opacity: 0.6;
  cursor: default;
}

.stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: 10px;
}

.stat {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 12px;
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.stat span {
  color: var(--muted);
  font-size: 13px;
}

.conflict-banner {
  display: grid;
  gap: 6px;
  border: 1px solid color-mix(in srgb, var(--warn) 40%, transparent);
  background: color-mix(in srgb, var(--warn) 8%, transparent);
  border-radius: 8px;
  padding: 10px 12px;
  font-size: 13px;
  color: var(--text);
}

.conflict-banner strong {
  color: var(--warn);
}

.conflict-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.tag {
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--warn) 16%, transparent);
  color: var(--warn);
}

.diff-panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 12px;
  display: grid;
  gap: 6px;
}

.diff-head {
  display: flex;
  gap: 10px;
  align-items: baseline;
  flex-wrap: wrap;
  font-size: 13px;
}

.diff-list {
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: 12px;
  display: grid;
  gap: 2px;
  max-height: 160px;
  overflow: auto;
}

.diff-list li.add {
  color: var(--ok);
}

.diff-list li.remove {
  color: var(--danger);
}

.panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 8px;
  overflow: hidden;
}

.panel-head {
  width: 100%;
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 12px;
  border: 0;
  border-bottom: 1px solid var(--border);
  background: transparent;
  color: var(--text);
  font-weight: 600;
  cursor: pointer;
  text-align: left;
}

.panel-head em {
  font-style: normal;
  font-weight: 400;
  color: var(--muted);
  font-size: 12px;
}

.caret {
  display: inline-block;
  transition: transform 0.15s ease;
  color: var(--muted);
}

.caret.open {
  transform: rotate(90deg);
}

table {
  width: 100%;
  border-collapse: collapse;
}

th,
td {
  padding: 9px 12px;
  text-align: left;
  border-bottom: 1px solid var(--border);
  vertical-align: top;
}

th {
  font-size: 12px;
  color: var(--muted);
  background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%);
}

tr.conflict {
  background: color-mix(in srgb, var(--warn) 8%, transparent);
}

.conflict-flag {
  margin-left: 6px;
  font-size: 11px;
  color: var(--warn);
}

.act {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
}

.act.proxy {
  background: var(--brand-soft);
  color: var(--brand);
}

.act.direct {
  background: color-mix(in srgb, var(--ok) 14%, transparent);
  color: var(--ok);
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  word-break: break-all;
}

.empty,
.empty-tip {
  padding: 18px;
  text-align: center;
  color: var(--muted);
}

.muted {
  color: var(--muted);
  font-size: 12px;
}

.message {
  color: var(--ok);
}

.error {
  color: var(--danger);
}

.confirm-msg {
  margin: 0 0 16px;
  font-size: 14px;
  line-height: 1.6;
  color: var(--text);
}

@media (max-width: 768px) {
  table.stack thead {
    display: none;
  }

  table.stack,
  table.stack tbody,
  table.stack tr,
  table.stack td {
    display: block;
    width: 100%;
  }

  table.stack tr {
    border-bottom: 1px solid var(--border);
    padding: 6px 0;
  }

  table.stack td {
    border: 0;
    display: flex;
    justify-content: space-between;
    gap: 12px;
    padding: 5px 12px;
  }

  table.stack td::before {
    content: attr(data-label);
    color: var(--muted);
    font-size: 12px;
    flex: 0 0 auto;
  }
}
</style>
