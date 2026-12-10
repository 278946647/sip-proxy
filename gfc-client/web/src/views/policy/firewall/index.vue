<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { policyRoutingApi } from '@/api/policy-routing'
import type { PRDataplane } from '@/api/types/policy-routing'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const error = ref('')
const view = ref<PRDataplane | null>(null)
const keyword = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await policyRoutingApi.dataplane()
    if (res.ok) view.value = res.data
    else error.value = res.error?.message ?? '读取 nft 数据面失败'
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

const kw = computed(() => keyword.value.trim().toLowerCase())

function hit(...parts: (string | undefined)[]): boolean {
  if (!kw.value) return true
  return parts.filter(Boolean).join(' ').toLowerCase().includes(kw.value)
}

const tables = computed(() =>
  (view.value?.tables ?? []).map((t) => ({
    ...t,
    chains: t.chains.map((c) => ({
      ...c,
      rules: c.rules.filter((r) => hit(r.expr, r.comment, r.policy_name, r.policy_id, c.name)),
    })),
    sets: t.sets.filter((s) => hit(s.name, s.type, s.flags)),
  })),
)

const ipRules = computed(() =>
  (view.value?.ip_rules ?? []).filter((r) => hit(r.raw, r.fwmark, r.lookup)),
)
const routes = computed(() =>
  (view.value?.routes ?? []).map((r) => ({ ...r, lines: r.lines.filter((l) => hit(l)) })).filter((r) => r.lines.length),
)

function kindLabel(kind: string): string {
  if (kind === 'user') return '用户策略'
  if (kind === 'firewall') return '防火墙'
  return '系统'
}

onMounted(load)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>nftables 查看器</h2>
        <p>只读查看设备当前生效的 nft 表 / 链 / 规则 / 集合，以及 ip rule 与策略路由表。修改请到「策略路由」「防火墙策略」页。</p>
      </div>
      <div class="head-actions">
        <span class="readonly">只读</span>
        <input v-model="keyword" class="search" type="search" placeholder="筛选规则 / 集合 / 路由…" />
        <button :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
      </div>
    </header>

    <p v-if="error" class="error">{{ error }}</p>
    <p v-if="view && !view.available" class="empty">
      nft 表不可读：{{ view.error || '设备上没有 inet gfc 表' }}
    </p>

    <template v-if="view && view.available">
      <section v-for="t in tables" :key="t.name" class="panel">
        <div class="panel-head">
          <h3>表 <span class="mono">inet {{ t.name }}</span></h3>
          <span class="muted">{{ t.chains.length }} 链 · {{ t.sets.length }} 集合</span>
        </div>

        <div v-for="c in t.chains" :key="c.name" class="chain">
          <div class="chain-head">
            <strong class="mono">chain {{ c.name }}</strong>
            <span v-if="c.type" class="tag">type {{ c.type }}</span>
            <span v-if="c.hook" class="tag">hook {{ c.hook }}</span>
            <span v-if="c.priority" class="tag">priority {{ c.priority }}</span>
            <span v-if="c.policy" class="tag">policy {{ c.policy }}</span>
            <span class="muted">{{ c.rules.length }} 条</span>
          </div>
          <table v-if="c.rules.length">
            <thead>
              <tr>
                <th style="width:64px">handle</th>
                <th style="width:90px">来源</th>
                <th style="width:200px">策略</th>
                <th>规则表达式</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in c.rules" :key="r.handle">
                <td class="mono">{{ r.handle }}</td>
                <td><span class="kind" :class="r.kind">{{ kindLabel(r.kind) }}</span></td>
                <td class="small">{{ r.policy_name || r.policy_id || '—' }}</td>
                <td class="mono small">{{ r.expr }}</td>
              </tr>
            </tbody>
          </table>
          <p v-else class="empty small">无匹配规则。</p>
        </div>

        <table v-if="t.sets.length" class="sets">
          <thead><tr><th>集合</th><th>类型</th><th>flags</th><th>元素数</th></tr></thead>
          <tbody>
            <tr v-for="s in t.sets" :key="s.name">
              <td class="mono">{{ s.name }}</td>
              <td class="small">{{ s.type || '—' }}</td>
              <td class="small">{{ s.flags || '—' }}</td>
              <td class="mono">{{ s.count }}</td>
            </tr>
          </tbody>
        </table>
      </section>

      <section class="panel">
        <div class="panel-head"><h3>ip rule</h3><span class="muted">{{ ipRules.length }} 条</span></div>
        <table v-if="ipRules.length">
          <thead><tr><th style="width:90px">优先级</th><th>fwmark</th><th>lookup</th><th>原始行</th></tr></thead>
          <tbody>
            <tr v-for="r in ipRules" :key="r.priority + '-' + r.raw">
              <td class="mono">{{ r.priority }}</td>
              <td class="mono">{{ r.fwmark || '—' }}</td>
              <td class="mono">{{ r.lookup || '—' }}</td>
              <td class="mono small">{{ r.raw }}</td>
            </tr>
          </tbody>
        </table>
        <p v-else class="empty small">无匹配 ip rule。</p>
      </section>

      <section class="panel">
        <div class="panel-head"><h3>路由表</h3><span class="muted">{{ routes.length }} 个</span></div>
        <div v-for="r in routes" :key="r.table" class="chain">
          <div class="chain-head"><strong class="mono">table {{ r.table }}</strong><span class="muted">{{ r.lines.length }} 条</span></div>
          <pre class="pre">{{ r.lines.join('\n') }}</pre>
        </div>
        <p v-if="!routes.length" class="empty small">无匹配路由。</p>
      </section>
    </template>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; }
.head-actions { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
.readonly { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--brand-soft); color: var(--brand); }
.search { border: 1px solid var(--border); border-radius: 6px; padding: 7px 9px; background: var(--panel); color: var(--text); min-width: 220px; }
button { border: 0; border-radius: 6px; padding: 7px 12px; color: #fff; background: var(--brand); cursor: pointer; }
button:disabled { opacity: 0.5; cursor: not-allowed; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
.chain { border-top: 1px solid var(--border); }
.chain-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; padding: 8px 12px; background: color-mix(in srgb, var(--panel) 90%, var(--text) 10%); }
.tag { font-size: 11px; color: var(--muted); }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 7px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; vertical-align: top; }
th { font-size: 11px; color: var(--muted); background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 11px; }
.muted { color: var(--muted); font-size: 12px; }
.kind { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--brand-soft); color: var(--brand); }
.kind.system { background: color-mix(in srgb, var(--warn) 14%, transparent); color: var(--warn); }
.kind.firewall { background: color-mix(in srgb, #9333ea 14%, transparent); color: #7e22ce; }
.sets { border-top: 1px solid var(--border); }
.pre { margin: 0; padding: 8px 12px; font-size: 12px; white-space: pre-wrap; max-height: 240px; overflow: auto; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.empty { margin: 0; padding: 14px 12px; color: var(--muted); font-size: 13px; text-align: center; }
.error { color: var(--danger); }
</style>
