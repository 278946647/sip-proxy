<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { policyRoutingApi } from '@/api/policy-routing'
import type { PRPolicyOverview } from '@/api/types/policy-routing'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const error = ref('')
const overview = ref<PRPolicyOverview | null>(null)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await policyRoutingApi.overview()
    if (res.ok) overview.value = res.data
    else error.value = res.error?.message ?? '读取策略总览失败'
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

const system = computed(() => overview.value?.system)
const dns = computed(() => overview.value?.dns)
const userPolicies = computed(() => overview.value?.user_policy ?? [])
const firewall = computed(() => overview.value?.firewall ?? [])
const safety = computed(() => overview.value?.safety ?? [])
const systemRules = computed(() => overview.value?.system_rules ?? [])
const dataplane = computed(() => overview.value?.dataplane)

function defaultActionLabel(v?: string): string {
  if (v === 'direct') return '直连'
  if (v === 'proxy') return '全局'
  return '规则'
}

function actionLabel(v?: string): string {
  if (v === 'direct' || v === 'accept') return '直连 / 放行'
  if (v === 'proxy') return '走代理'
  if (v === 'deny') return '拒绝'
  return v || '-'
}

function fwMatch(row: { src_zones?: string[]; dst_zones?: string[]; src_cidrs?: string[]; dst_cidrs?: string[]; services?: string[] }): string {
  const parts: string[] = []
  if (row.src_zones?.length) parts.push(`源区 ${row.src_zones.join(',')}`)
  if (row.src_cidrs?.length) parts.push(`源 ${row.src_cidrs.slice(0, 3).join(',')}${row.src_cidrs.length > 3 ? '…' : ''}`)
  if (row.dst_zones?.length) parts.push(`目的区 ${row.dst_zones.join(',')}`)
  if (row.dst_cidrs?.length) parts.push(`目的 ${row.dst_cidrs.slice(0, 3).join(',')}${row.dst_cidrs.length > 3 ? '…' : ''}`)
  if (row.services?.length) parts.push(`服务 ${row.services.join(',')}`)
  return parts.length ? parts.join('；') : 'any'
}

function matchText(p: { src_group?: string; dst_group?: string; domain_group?: string; app?: string }): string {
  const parts: string[] = []
  parts.push(p.src_group ? `源 ${p.src_group}` : '源 any')
  if (p.dst_group) parts.push(`目的 ${p.dst_group}`)
  else if (p.domain_group) parts.push(`域名 ${p.domain_group}`)
  else if (p.app) parts.push(`应用 ${p.app}`)
  else parts.push('目的 any')
  return parts.join('；')
}

function ruleKindLabel(kind?: string): string {
  if (kind === 'user') return '用户策略'
  if (kind === 'firewall') return '防火墙'
  return '系统'
}

function layerLabel(layer?: string): string {
  if (layer === 'safety_rail') return '安全轨'
  if (layer === 'user_override') return '用户策略'
  if (layer === 'system_default') return '系统默认'
  return layer || '-'
}

onMounted(load)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>策略总览</h2>
        <p>按生效顺序统一展示：安全轨 → 用户策略 → 防火墙策略 → 系统默认 / DNS 分流。只读视图，不触发任何下发。</p>
      </div>
      <div class="head-actions">
        <span class="readonly">只读</span>
        <button class="ghost" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
      </div>
    </header>

    <p v-if="error" class="error">{{ error }}</p>

    <section v-if="system" class="status-bar">
      <div class="status-item">
        <span class="label">默认动作</span>
        <strong>{{ defaultActionLabel(system.default_action) }}</strong>
      </div>
      <div class="status-item">
        <span class="label">数据面</span>
        <strong :class="system.dataplane_applied ? 'ok' : 'err'">
          {{ system.dataplane_applied ? '已应用' : '未应用' }}
        </strong>
      </div>
      <div class="status-item">
        <span class="label">代理 / 分流模式</span>
        <strong>{{ system.proxy_mode }} / {{ system.routing_mode }}</strong>
      </div>
      <div class="status-item">
        <span class="label">DNS 分流</span>
        <strong>国内 {{ dns?.domestic ?? 0 }} · 上游 {{ dns?.international ?? 0 }} · 拦截 {{ dns?.block ?? 0 }}</strong>
      </div>
      <div class="status-item">
        <span class="label">生成时间</span>
        <strong class="mono">{{ overview?.meta.generated_at }}</strong>
      </div>
    </section>

    <!-- 安全轨 -->
    <section class="panel safety">
      <div class="panel-head">
        <h3>安全轨（系统强制，不可覆盖）</h3>
        <span class="badge">{{ safety.length }} 条</span>
      </div>
      <table v-if="safety.length">
        <thead><tr><th>规则</th><th>动作</th><th>说明</th></tr></thead>
        <tbody>
          <tr v-for="r in safety" :key="r.id">
            <td>{{ r.name }}</td>
            <td><span class="act direct">{{ actionLabel(r.action) }}</span></td>
            <td class="sub">系统内置，优先于全部用户策略</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">无安全轨规则。</p>
    </section>

    <!-- 用户策略 -->
    <section class="panel user">
      <div class="panel-head">
        <h3>用户策略路由</h3>
        <span class="badge">{{ userPolicies.length }} 条</span>
      </div>
      <table v-if="userPolicies.length">
        <thead>
          <tr>
            <th style="width:44px">#</th>
            <th>名称</th>
            <th>匹配</th>
            <th>动作</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(p, i) in userPolicies" :key="p.id" :class="{ off: !p.enabled }">
            <td class="mono">{{ i + 1 }}</td>
            <td>
              {{ p.name }}
              <div v-if="p.reason" class="sub">{{ p.reason }}</div>
            </td>
            <td class="mono">{{ matchText(p) }}</td>
            <td><span class="act" :class="p.action">{{ actionLabel(p.action) }}</span></td>
            <td>
              <span v-if="!p.enabled" class="act off">已禁用</span>
              <span v-else-if="p.status === 'shadowed'" class="act warn">可能被遮蔽</span>
              <span v-else class="act accept">生效</span>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">暂无用户策略。到「策略路由」新建策略。</p>
    </section>

    <!-- 防火墙策略 -->
    <section class="panel firewall">
      <div class="panel-head">
        <h3>防火墙策略</h3>
        <span class="badge">{{ firewall.length }} 条</span>
      </div>
      <table v-if="firewall.length">
        <thead>
          <tr>
            <th style="width:44px">#</th>
            <th>名称</th>
            <th>匹配</th>
            <th>动作</th>
            <th>NAT</th>
            <th>启用</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(p, i) in firewall" :key="p.id" :class="{ off: !p.enabled }">
            <td class="mono">{{ i + 1 }}</td>
            <td>
              {{ p.name }}
              <div v-if="p.comment" class="sub">{{ p.comment }}</div>
            </td>
            <td class="mono small">{{ fwMatch(p) }}</td>
            <td><span class="act" :class="p.action">{{ actionLabel(p.action) }}</span></td>
            <td>{{ p.nat || 'none' }}</td>
            <td>{{ p.enabled ? '是' : '否' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">暂无防火墙策略。</p>
    </section>

    <!-- 系统默认规则 -->
    <section class="panel system">
      <div class="panel-head">
        <h3>系统默认规则（按优先级）</h3>
        <span class="badge">{{ systemRules.length }} 条</span>
      </div>
      <table v-if="systemRules.length">
        <thead>
          <tr>
            <th style="width:44px">#</th>
            <th>规则</th>
            <th>动作</th>
            <th>层级</th>
            <th>被用户策略覆盖</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(r, i) in systemRules" :key="r.id">
            <td class="mono">{{ i + 1 }}</td>
            <td>{{ r.name }}</td>
            <td><span class="act" :class="r.action">{{ actionLabel(r.action) }}</span></td>
            <td>{{ layerLabel(r.layer) }}</td>
            <td class="small">{{ r.covered_by_name ? `被「${r.covered_by_name}」覆盖` : '—' }}</td>
          </tr>
        </tbody>
      </table>
      <div v-if="system" class="sys-grid">
        <ul class="kv">
          <li>默认动作：{{ defaultActionLabel(system.default_action) }}</li>
          <li>代理模式：{{ system.proxy_mode }}</li>
          <li>分流模式：{{ system.routing_mode }}</li>
          <li>mark 路径：<span class="mono">{{ system.mark_path }}</span></li>
        </ul>
        <div>
          <div class="sub">数据面备注</div>
          <p class="note">{{ system.dataplane_note || '—' }}</p>
        </div>
      </div>
    </section>

    <!-- 数据面明细 -->
    <section v-if="dataplane" class="panel detail">
      <div class="panel-head">
        <h3>数据面明细（nft 规则 / ip rule / 路由表）</h3>
        <span class="badge">{{ dataplane.generated_at }}</span>
      </div>
      <p v-if="!dataplane.available" class="empty">
        nft 表不可读：{{ dataplane.error || '设备上无 inet gfc 表' }}
      </p>

      <details v-for="t in dataplane.tables" :key="t.name" class="fold" open>
        <summary>
          nft 表 <span class="mono">inet {{ t.name }}</span>
          <span class="badge">{{ t.chains.length }} 链 · {{ t.sets.length }} 集合</span>
        </summary>
        <div v-for="c in t.chains" :key="c.name" class="chain">
          <div class="chain-head">
            <strong class="mono">chain {{ c.name }}</strong>
            <span v-if="c.type" class="small">type {{ c.type }}</span>
            <span v-if="c.hook" class="small">hook {{ c.hook }}</span>
            <span v-if="c.priority" class="small">priority <span class="mono">{{ c.priority }}</span></span>
            <span v-if="c.policy" class="small">policy {{ c.policy }}</span>
            <span class="badge">{{ c.rules.length }} 条</span>
          </div>
          <table v-if="c.rules.length">
            <thead>
              <tr>
                <th style="width:64px">handle</th>
                <th style="width:84px">来源</th>
                <th style="width:180px">策略</th>
                <th>规则表达式</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="r in c.rules" :key="r.handle">
                <td class="mono">{{ r.handle }}</td>
                <td><span class="act" :class="r.kind">{{ ruleKindLabel(r.kind) }}</span></td>
                <td class="small">{{ r.policy_name || r.policy_id || '—' }}</td>
                <td class="mono small">{{ r.expr }}</td>
              </tr>
            </tbody>
          </table>
          <p v-else class="empty small">该链无规则。</p>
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
      </details>

      <details class="fold" open>
        <summary>ip rule <span class="badge">{{ dataplane.ip_rules.length }} 条</span></summary>
        <table v-if="dataplane.ip_rules.length">
          <thead><tr><th style="width:80px">优先级</th><th>fwmark</th><th>lookup</th><th>原始行</th></tr></thead>
          <tbody>
            <tr v-for="r in dataplane.ip_rules" :key="r.priority + '-' + r.raw">
              <td class="mono">{{ r.priority }}</td>
              <td class="mono">{{ r.fwmark || '—' }}</td>
              <td class="mono">{{ r.lookup || '—' }}</td>
              <td class="mono small">{{ r.raw }}</td>
            </tr>
          </tbody>
        </table>
        <p v-else class="empty small">无 ip rule。</p>
      </details>

      <details class="fold" open>
        <summary>路由表 <span class="badge">{{ dataplane.routes.length }} 个</span></summary>
        <div v-for="r in dataplane.routes" :key="r.table" class="chain">
          <div class="chain-head"><strong class="mono">table {{ r.table }}</strong><span class="badge">{{ r.lines.length }} 条</span></div>
          <pre class="json">{{ r.lines.join('\n') }}</pre>
        </div>
        <p v-if="!dataplane.routes.length" class="empty small">无策略路由表。</p>
      </details>
    </section>

    <!-- DNS 分流 -->
    <section class="panel dns">
      <div class="panel-head"><h3>DNS 分流</h3><span class="muted small">读取 unbound 实际配置</span></div>
      <div class="dns-grid">
        <div><span>国内域名</span><strong>{{ dns?.domestic ?? 0 }}</strong></div>
        <div><span>默认上游</span><strong>{{ dns?.international ?? 0 }}</strong></div>
        <div><span>拦截域名</span><strong>{{ dns?.block ?? 0 }}</strong></div>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; }
.head-actions { display: flex; align-items: center; gap: 8px; }
.readonly { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--brand-soft); color: var(--brand); }
.ghost { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 6px 12px; cursor: pointer; }

.status-bar {
  display: grid; grid-template-columns: repeat(auto-fit, minmax(190px, 1fr)); gap: 10px;
  background: var(--panel); border: 1px solid var(--border); border-radius: 8px; padding: 12px;
}
.status-item { display: grid; gap: 3px; }
.status-item .label { font-size: 11px; color: var(--muted); }
.status-item strong { font-size: 13px; }
.ok { color: var(--ok); }
.err { color: var(--danger); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }

.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; border-left: 4px solid var(--border); }
.panel.safety { border-left-color: #94a3b8; }
.panel.user { border-left-color: #2563eb; }
.panel.firewall { border-left-color: #9333ea; }
.panel.system { border-left-color: #d97706; }
.panel.dns { border-left-color: #16a34a; }
.panel-head { display: flex; justify-content: space-between; align-items: center; padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
.badge { font-size: 11px; color: var(--muted); }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 13px; vertical-align: top; }
th { font-size: 11px; color: var(--muted); background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
tbody tr.off { opacity: 0.55; }
.small { font-size: 11px; }
.sub { font-size: 11px; color: var(--muted); margin-top: 2px; }
.act { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; }
.act.accept, .act.direct { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.act.proxy { background: var(--brand-soft); color: var(--brand); }
.act.deny, .act.off { background: color-mix(in srgb, var(--danger) 12%, transparent); color: var(--danger); }
.act.warn { background: color-mix(in srgb, var(--warn) 14%, transparent); color: var(--warn); }
.empty { margin: 0; padding: 20px 12px; text-align: center; color: var(--muted); font-size: 13px; }
.sys-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; padding: 12px; }
.kv { margin: 0; padding-left: 18px; font-size: 13px; line-height: 1.9; }
.note { margin: 4px 0 0; font-size: 12px; color: var(--text); line-height: 1.6; }
.dns-grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; padding: 12px; }
.dns-grid div { display: grid; gap: 4px; padding: 10px; border-radius: 6px; background: color-mix(in srgb, var(--ok) 8%, transparent); }
.dns-grid span { font-size: 11px; color: var(--muted); }
.dns-grid strong { font-size: 18px; color: var(--ok); }
.error { color: var(--danger); }

.panel.detail { border-left-color: #0ea5e9; }
.fold { border-top: 1px solid var(--border); padding: 8px 12px 12px; }
.fold > summary {
  cursor: pointer; font-size: 13px; font-weight: 600; padding: 4px 0;
  display: flex; align-items: center; gap: 8px;
}
.chain { margin: 8px 0 12px; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; }
.chain-head {
  display: flex; gap: 10px; align-items: center; flex-wrap: wrap;
  padding: 6px 10px; background: color-mix(in srgb, var(--panel) 90%, var(--text) 10%);
}
.chain table { border-top: 1px solid var(--border); }
.sets { margin-top: 8px; }
.json {
  margin: 0; padding: 8px 10px; font-size: 12px; max-height: 220px; overflow: auto;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace; white-space: pre-wrap;
}
.act.user { background: var(--brand-soft); color: var(--brand); }
.act.system { background: color-mix(in srgb, var(--warn) 14%, transparent); color: var(--warn); }
.act.firewall { background: color-mix(in srgb, #9333ea 14%, transparent); color: #7e22ce; }
.act.tunnel { background: color-mix(in srgb, #a855f7 14%, transparent); color: #7e22ce; }

@media (max-width: 768px) {
  .sys-grid, .dns-grid { grid-template-columns: 1fr; }
}
</style>
