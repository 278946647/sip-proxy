<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { connectivityApi, type NodeLatencyResult } from '@/api/connectivity'
import LossChartModal from '@/components/business/LossChartModal.vue'
import { asArray, asRecord, textValue } from '@/utils/data'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const error = ref('')
const payload = ref<Record<string, unknown>>({})
const keyword = ref('')
const protocol = ref('all')
const enabledFilter = ref('all')
const testing = ref(false)
const testingID = ref('')
const testResults = ref<Record<string, NodeLatencyResult>>({})
const modalOpen = ref(false)
const modalNode = ref<{ id: string; name: string; address: string } | null>(null)

const nodes = computed(() => asArray(payload.value.nodes).map(asRecord))

// 客户端端点派生，与后端 nodeEndpoints 保持一致：awg0 常驻 + vless（节点下发端口）。
// 仅承认检测协议 awg / vless；HY2 等保留协议见 nodeReserved，不参与检测。
function nodeEndpoints(n: Record<string, unknown>): { protocol: string; label: string }[] {
  const eps: { protocol: string; label: string }[] = [{ protocol: 'awg', label: 'awg0' }]
  const p = nodePort(n)
  if (p) eps.push({ protocol: 'vless', label: `vless:${p}` })
  return eps
}
function nodeReserved(n: Record<string, unknown>): string {
  // HY2 仅保留未启用，灰显提示，不参与检测。
  const hy2 = textValue(n.hy2Port)
  return hy2 ? `hy2:${hy2}` : ''
}
function nodeHasProtocol(n: Record<string, unknown>, p: string): boolean {
  return nodeEndpoints(n).some((e) => e.protocol === p)
}

function nodeAddress(n: Record<string, unknown>): string {
  return textValue(n.address || n.server || n.host || n.ip)
}
function nodePort(n: Record<string, unknown>): string {
  return textValue(n.port || n.listen_port)
}

const protocols = computed(() => {
  const set = new Set<string>()
  for (const n of nodes.value) for (const e of nodeEndpoints(n)) set.add(e.protocol)
  return [...set].sort()
})

const visibleNodes = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return nodes.value.filter((n) => {
    if (protocol.value !== 'all' && !nodeHasProtocol(n, protocol.value)) return false
    if (enabledFilter.value === 'on' && n.enabled === false) return false
    if (enabledFilter.value === 'off' && n.enabled !== false) return false
    if (!kw) return true
    const labels = nodeEndpoints(n).map((e) => e.label).join(' ')
    return [n.name, n.id, nodeAddress(n), nodePort(n), labels]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
      .includes(kw)
  })
})

const enabledCount = computed(() => nodes.value.filter((n) => n.enabled !== false).length)

function latency(n: Record<string, unknown>): string {
  const ms = Number(n.latency_ms ?? 0)
  return ms > 0 ? `${ms} ms` : '—'
}
function resultFor(n: Record<string, unknown>): NodeLatencyResult | undefined {
  return testResults.value[textValue(n.id)]
}
function resultText(r?: NodeLatencyResult): string {
  if (!r) return ''
  return r.ok ? `${r.latency_ms} ms · ${Number(r.loss_rate || 0).toFixed(1)}% 丢包` : '不可达'
}

function openLoss(n: Record<string, unknown>) {
  const id = textValue(n.id || n.name || nodeAddress(n))
  modalNode.value = { id, name: textValue(n.name || n.id || id), address: nodeAddress(n) }
  modalOpen.value = true
}

async function testNodes(id?: string) {
  testing.value = true
  if (id) testingID.value = id
  try {
    const res = await connectivityApi.testNodes(id ? [id] : [])
    if (!res.ok) {
      error.value = res.error?.message ?? '延迟测试失败'
      return
    }
    for (const r of res.data.results) {
      testResults.value[r.id] = r
    }
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    testing.value = false
    testingID.value = ''
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await connectivityApi.nodes()
    if (res.ok) payload.value = res.data
    else error.value = res.error?.message ?? '读取节点失败'
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>节点与出站</h2>
        <p>控制平台下发的节点与出站统一列表。本地只读，不提供手工新建或修改，避免与平台同步产生漂移。</p>
      </div>
      <button class="btn" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
    </header>

    <p v-if="error" class="banner error">{{ error }}</p>

    <div class="toolbar">
      <input v-model="keyword" type="search" placeholder="筛选名称 / 地址 / ID…" />
      <select v-model="protocol">
        <option value="all">全部协议</option>
        <option v-for="p in protocols" :key="p" :value="p">{{ p }}</option>
      </select>
      <select v-model="enabledFilter">
        <option value="all">全部状态</option>
        <option value="on">仅启用</option>
        <option value="off">仅禁用</option>
      </select>
      <span class="count">显示 {{ visibleNodes.length }} / {{ nodes.length }}，启用 {{ enabledCount }}</span>
      <span class="count">ICMP 多包探测丢包率与延迟，检测协议 awg / vless</span>
      <button class="btn" :disabled="testing || !nodes.length" @click="testNodes()">
        {{ testing && !testingID ? '测试中…' : '测试全部延迟' }}
      </button>
    </div>

    <section class="panel">
      <table v-if="visibleNodes.length">
        <thead>
          <tr>
            <th>名称</th>
            <th>协议</th>
            <th>地址</th>
            <th>端口</th>
            <th>延迟</th>
            <th>实测延迟</th>
            <th>启用</th>
            <th>来源</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="n in visibleNodes" :key="textValue(n.id || n.name)">
            <td>
              {{ textValue(n.name || n.id) }}
              <div class="sub mono">{{ textValue(n.id) }}</div>
            </td>
            <td>
              <span v-for="e in nodeEndpoints(n)" :key="e.protocol" class="badge type">{{ e.label }}</span>
              <span v-if="nodeReserved(n)" class="badge reserved" :title="'保留未启用，不参与检测'">{{ nodeReserved(n) }} 保留</span>
            </td>
            <td class="mono">{{ nodeAddress(n) }}</td>
            <td class="mono">{{ nodePort(n) || '—' }}</td>
            <td>{{ latency(n) }}</td>
            <td>
              <template v-if="resultFor(n)">
                <span v-if="resultFor(n)?.ok" class="ok-text">{{ resultText(resultFor(n)) }}</span>
                <span v-else class="err-text" :title="resultFor(n)?.error">不可达</span>
              </template>
              <span v-else class="muted">—</span>
            </td>
            <td><span class="badge" :class="n.enabled !== false ? 'ok' : 'idle'">{{ n.enabled !== false ? '启用' : '禁用' }}</span></td>
            <td>{{ textValue(n.source, '平台下发') }}</td>
            <td class="actions">
              <button class="link" :disabled="testing" @click="testNodes(textValue(n.id))">
                {{ testingID === textValue(n.id) ? '测试中…' : '测试' }}
              </button>
              <button class="link" @click="openLoss(n)">丢包观测</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">{{ nodes.length ? '没有匹配的节点。' : '平台尚未下发节点。' }}</p>
    </section>

    <details class="panel raw">
      <summary>诊断：节点原始响应 /nodes</summary>
      <pre class="pre">{{ JSON.stringify(payload, null, 2) }}</pre>
    </details>

    <LossChartModal
      v-if="modalNode"
      :open="modalOpen"
      :node-id="modalNode.id"
      :node-name="modalNode.name"
      :node-address="modalNode.address"
      @close="modalOpen = false"
    />
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; max-width: 760px; line-height: 1.6; }
.btn { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.toolbar { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.toolbar input, .toolbar select { border: 1px solid var(--border); border-radius: 6px; padding: 7px 9px; background: var(--panel); color: var(--text); }
.toolbar input { min-width: 240px; }
.count { font-size: 12px; color: var(--muted); }
.ok-text { color: var(--ok); }
.err-text { color: var(--danger); cursor: help; }
.link { border: 0; background: transparent; color: var(--brand); cursor: pointer; padding: 0; font-size: 11px; }
.link:disabled { opacity: .5; cursor: not-allowed; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; vertical-align: top; }
th { font-size: 11px; color: var(--muted); background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.sub { font-size: 10px; color: var(--muted); }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.badge.ok { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.badge.idle { background: color-mix(in srgb, var(--text) 8%, transparent); color: var(--muted); }
.badge.type { background: var(--brand-soft); color: var(--brand); }
.badge.reserved { background: color-mix(in srgb, var(--text) 8%, transparent); color: var(--muted); margin-left: 4px; }
.badge + .badge { margin-left: 4px; }
.actions { display: flex; gap: 10px; flex-wrap: wrap; }
.empty { margin: 0; padding: 16px; text-align: center; color: var(--muted); font-size: 13px; }
.banner.error { color: var(--danger); font-size: 13px; }
.raw summary { cursor: pointer; padding: 10px 12px; font-size: 13px; }
.pre { margin: 0; padding: 10px 12px; font-size: 11px; max-height: 320px; overflow: auto; white-space: pre-wrap; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
</style>
