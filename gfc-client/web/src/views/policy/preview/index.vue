<script setup lang="ts">
import { onMounted, ref } from 'vue'
import JsonBlock from '@/components/common/JsonBlock.vue'
import { objectsApi } from '@/api/objects'
import type { PolicyEffective, RenderRule } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const applying = ref(false)
const error = ref('')
const message = ref('')
const elapsed = ref<number | null>(null)
const rulesJson = ref<unknown>([])
const effective = ref<PolicyEffective | null>(null)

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

async function apply() {
  if (!window.confirm('应用将重新渲染 sing-box 配置并重启数据平面服务，期间网络可能短暂中断。继续？')) return
  applying.value = true
  error.value = ''
  message.value = ''
  elapsed.value = null
  const start = performance.now()
  try {
    const res = await objectsApi.applyPolicy()
    elapsed.value = Math.round(performance.now() - start)
    if (res.ok) {
      message.value = res.data?.message || '已应用'
      await load()
    } else {
      error.value = res.error?.message || '应用失败'
    }
  } catch (err) {
    elapsed.value = Math.round(performance.now() - start)
    error.value = errorMessage(err, '应用失败')
  } finally {
    applying.value = false
  }
}

function ruleAction(rule: RenderRule): string {
  return rule.Action === 'direct' ? '直连' : '走代理'
}

function joinList(list?: string[]): string {
  return list && list.length ? list.join(', ') : '—'
}

onMounted(load)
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
        <button :disabled="applying || loading" @click="apply">
          {{ applying ? '应用中...' : '应用到设备' }}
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
      <div class="stat"><span>生成规则</span><strong>{{ effective?.rules?.length ?? 0 }}</strong></div>
    </div>

    <div class="panel">
      <div class="panel-head">展开后的路由规则</div>
      <table v-if="effective?.rules?.length">
        <thead>
          <tr>
            <th>动作</th>
            <th>域名后缀</th>
            <th>IP 网段</th>
            <th>GeoIP</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(rule, index) in effective.rules" :key="index">
            <td>{{ ruleAction(rule) }}</td>
            <td class="mono">{{ joinList(rule.domain_suffix) }}</td>
            <td class="mono">{{ joinList(rule.ip_cidr) }}</td>
            <td>{{ joinList(rule.geoip) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">还没有可渲染的对象规则</p>
    </div>

    <JsonBlock title="dry-run 规则 JSON（/policy/audit）" :data="rulesJson" />
  </section>
</template>

<style scoped>
.page {
  display: grid;
  gap: 12px;
}

.page-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
}

h2,
p {
  margin: 0;
}

p {
  margin-top: 4px;
  color: var(--muted);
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
  background: var(--brand-soft, #e8efff);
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

.panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 8px;
  overflow: hidden;
}

.panel-head {
  padding: 10px 12px;
  border-bottom: 1px solid var(--border);
  font-weight: 600;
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
  color: #334155;
  background: #f8fafc;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  word-break: break-all;
}

.empty {
  padding: 18px;
  text-align: center;
  color: var(--muted);
}

.message {
  color: var(--ok);
}

.error {
  color: var(--danger);
}
</style>
