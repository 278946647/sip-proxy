<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  connectivityApi,
  type ConnectivityHealthNode,
  type ConnectivityHealthSnapshot,
  type EgressStatus,
} from '@/api/connectivity'
import AppModal from '@/components/common/AppModal.vue'
import { asArray, asRecord, textValue } from '@/utils/data'
import { errorMessage } from '@/utils/errors'

const loading = ref(false)
const checking = ref(false)
const error = ref('')
const payload = ref<Record<string, unknown>>({})
const health = ref<ConnectivityHealthSnapshot | null>(null)
const egress = ref<EgressStatus | null>(null)
const switching = ref(false)
const switchError = ref('')
const confirmTarget = ref<'' | 'awg' | 'vless'>('')

const nodes = computed(() => asArray(payload.value.nodes).map(asRecord))

const healthByID = computed(() => {
  const map = new Map<string, ConnectivityHealthNode>()
  for (const n of health.value?.nodes ?? []) map.set(n.id, n)
  return map
})

// 检测协议端点：awg0（系统默认出口）常驻 + vless（节点下发端口）。HY2 仅保留，不参与检测。
function nodeEndpoints(n: Record<string, unknown>): { protocol: string; label: string }[] {
  const eps: { protocol: string; label: string }[] = [{ protocol: 'awg', label: 'awg0' }]
  const port = textValue(n.port || n.listen_port)
  if (port) eps.push({ protocol: 'vless', label: `vless:${port}` })
  return eps
}
function healthFor(n: Record<string, unknown>): ConnectivityHealthNode | undefined {
  return healthByID.value.get(textValue(n.id))
}

const groupRows = computed(() => {
  const map = new Map<
    string,
    { protocol: string; total: number; healthy: number; latency: number[]; loss: number[]; success: number; checks: number }
  >()
  for (const n of nodes.value) {
    const h = healthFor(n)
    for (const ep of nodeEndpoints(n)) {
      const row = map.get(ep.protocol) ?? {
        protocol: ep.protocol, total: 0, healthy: 0, latency: [], loss: [], success: 0, checks: 0,
      }
      row.total++
      if (h) {
        row.success += h.success
        row.checks += h.total
        if (h.latest?.ok) {
          row.healthy++
          if (h.latest.latency_ms > 0) row.latency.push(h.latest.latency_ms)
          row.loss.push(Number(h.latest.loss_rate ?? 0))
        }
      }
      map.set(ep.protocol, row)
    }
  }
  return [...map.values()]
    .map((r) => ({
      protocol: r.protocol,
      total: r.total,
      healthy: r.healthy,
      avg: r.latency.length ? Math.round(r.latency.reduce((a, b) => a + b, 0) / r.latency.length) : 0,
      loss: r.loss.length ? +(r.loss.reduce((a, b) => a + b, 0) / r.loss.length).toFixed(1) : -1,
      rate: r.checks ? Math.round((r.success / r.checks) * 100) : -1,
    }))
    .sort((a, b) => a.protocol.localeCompare(b.protocol))
})

const healthRows = computed(() =>
  nodes.value.map((n) => {
    const h = healthFor(n)
    return {
      id: textValue(n.id),
      name: textValue(n.name || n.id),
      endpoints: nodeEndpoints(n),
      address: textValue(n.address || n.server || n.host || n.ip),
      latest: h?.latest,
      rate: h && h.total ? Math.round((h.success / h.total) * 100) : -1,
    }
  }),
)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [nd, hl, eg] = await Promise.allSettled([
      connectivityApi.nodes(),
      connectivityApi.health(),
      connectivityApi.egress(),
    ])
    if (nd.status === 'fulfilled' && nd.value.ok) payload.value = nd.value.data
    else if (nd.status === 'fulfilled') error.value = nd.value.error?.message ?? '读取节点失败'
    if (hl.status === 'fulfilled' && hl.value.ok) health.value = hl.value.data
    if (eg.status === 'fulfilled' && eg.value.ok) egress.value = eg.value.data
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

function egressLabel(v?: string): string {
  if (v === 'vless') return 'vless · sing-box'
  if (v === 'awg') return 'awg0 · AWG 隧道'
  return '未知'
}

function handshakeText(sec?: number): string {
  if (sec == null || sec < 0) return '—'
  if (sec < 60) return `${sec} 秒前`
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`
  return `${Math.floor(sec / 3600)} 小时前`
}

function askSwitch(target: 'awg' | 'vless') {
  switchError.value = ''
  confirmTarget.value = target
}

async function doSwitch() {
  const target = confirmTarget.value
  if (!target) return
  switching.value = true
  switchError.value = ''
  try {
    const res = await connectivityApi.switchEgress(target)
    if (!res.ok) {
      switchError.value = res.error?.message ?? '切换失败'
      return
    }
    egress.value = res.data.status
    confirmTarget.value = ''
  } catch (err) {
    const msg = errorMessage(err)
    const isTimeout = /timeout/i.test(msg)
    switchError.value = isTimeout
      ? '切换请求仍在后台执行（切换到未就绪隧道会触发数据面重载，耗时较长）。请稍后点「刷新」或查看当前状态，实际切换很可能已生效。'
      : msg
    if (isTimeout) {
      // 后端大概率已在执行/完成，延迟刷新一次状态以反映真实结果，避免假象失败。
      setTimeout(() => { void load() }, 3000)
    }
  } finally {
    switching.value = false
  }
}

async function runCheck() {
  checking.value = true
  error.value = ''
  try {
    const res = await connectivityApi.healthCheck()
    if (res.ok) health.value = res.data
    else error.value = res.error?.message ?? '健康检查失败'
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    checking.value = false
  }
}

function fmtTime(v?: string): string {
  if (!v) return '—'
  const d = new Date(v)
  return Number.isNaN(d.getTime()) ? v : d.toLocaleString()
}

onMounted(async () => {
  await load()
  if (!health.value?.last_check) await runCheck()
})
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>多线路与故障切换</h2>
        <p>
          线路分组、节点健康历史与丢包观测。探测只读，不修改平台节点或线路配置。
          主备出站切换（awg0 ↔ vless）位于路由层，规划中，暂未启用。
        </p>
      </div>
      <div class="head-actions">
        <span v-if="health?.last_check" class="muted">最近检查 {{ fmtTime(health.last_check) }}</span>
        <button class="btn" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
        <button class="primary" :disabled="checking || !nodes.length" @click="runCheck">
          {{ checking ? '检查中…' : '立即健康检查' }}
        </button>
      </div>
    </header>

    <p v-if="error" class="banner error">{{ error }}</p>

    <section v-if="egress" class="panel">
      <div class="panel-head">
        <h3>国际出站（主备）</h3>
        <span class="muted">table {{ egress.table }} · 纯手动切换</span>
      </div>
      <div class="egress-body">
        <div class="egress-grid">
          <div class="eg">
            <span class="muted">当前实际</span>
            <strong :class="egress.actual === 'vless' ? 'tag-vless' : 'tag-awg'">{{ egressLabel(egress.actual) }}</strong>
            <span class="mono small">{{ egress.actual_iface || '—' }}</span>
          </div>
          <div class="eg">
            <span class="muted">期望出站</span>
            <strong>{{ egressLabel(egress.desired) }}</strong>
            <span v-if="egress.drift" class="badge warn">配置漂移</span>
            <span v-else class="badge ok">一致</span>
          </div>
          <div class="eg">
            <span class="muted">awg 隧道</span>
            <strong>握手 {{ handshakeText(egress.awg_handshake_age_s) }}</strong>
            <span class="badge" :class="egress.awg_up ? 'ok' : 'down'">{{ egress.awg_up ? 'UP' : 'DOWN' }}</span>
          </div>
          <div class="eg">
            <span class="muted">vless 链路</span>
            <strong>{{ egress.tun_up && egress.singbox_ok ? '就绪' : '未就绪' }}</strong>
            <span class="badge" :class="egress.tun_up && egress.singbox_ok ? 'ok' : 'down'">{{ egress.tun_iface }}</span>
          </div>
        </div>

        <div class="egress-actions">
          <button class="btn" :disabled="switching || egress.actual === 'awg'" @click="askSwitch('awg')">
            切换到 awg0
          </button>
          <button class="primary" :disabled="switching || egress.actual === 'vless'" @click="askSwitch('vless')">
            切换到 vless
          </button>
        </div>

        <p class="muted small">
          切换仅替换 table {{ egress.table }} 的默认路由设备，不改 nft 打标与国内分流；切换瞬间在途国际连接会短暂中断。
        </p>
        <p v-if="switchError" class="banner error">{{ switchError }}</p>

        <details v-if="egress.events.length" class="egress-events">
          <summary>最近切换事件（{{ egress.events.length }}）</summary>
          <table>
            <thead><tr><th>时间</th><th>变化</th><th>结果</th><th>说明</th></tr></thead>
            <tbody>
              <tr v-for="(e, i) in egress.events.slice().reverse()" :key="e.at + '-' + i">
                <td class="mono">{{ fmtTime(e.at) }}</td>
                <td class="mono">{{ e.from || '—' }} → {{ e.to }}</td>
                <td><span class="badge" :class="e.ok ? 'ok' : 'down'">{{ e.ok ? '成功' : '失败' }}</span></td>
                <td class="muted">{{ e.detail || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </details>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head"><h3>线路分组（按检测协议派生）</h3><span class="muted">只读</span></div>
      <table v-if="groupRows.length">
        <thead><tr><th>协议</th><th>节点数</th><th>健康</th><th>平均延迟</th><th>平均丢包</th><th>成功率</th></tr></thead>
        <tbody>
          <tr v-for="g in groupRows" :key="g.protocol">
            <td><span class="badge type">{{ g.protocol }}</span></td>
            <td>{{ g.total }}</td>
            <td><span :class="g.healthy ? 'ok-text' : 'muted'">{{ g.healthy }}</span></td>
            <td>{{ g.avg ? g.avg + ' ms' : '—' }}</td>
            <td>{{ g.loss < 0 ? '—' : g.loss + '%' }}</td>
            <td>{{ g.rate < 0 ? '—' : g.rate + '%' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">平台尚未下发节点。</p>
    </section>

    <section class="panel">
      <div class="panel-head"><h3>节点健康</h3><span class="muted">ICMP 多包探测，检测协议 awg / vless</span></div>
      <table v-if="healthRows.length">
        <thead><tr><th>节点</th><th>端点</th><th>地址</th><th>最新状态</th><th>延迟</th><th>丢包</th><th>成功率</th></tr></thead>
        <tbody>
          <tr v-for="r in healthRows" :key="r.id">
            <td>{{ r.name }}</td>
            <td><span v-for="e in r.endpoints" :key="e.protocol" class="badge type">{{ e.label }}</span></td>
            <td class="mono">{{ r.address }}</td>
            <td>
              <template v-if="r.latest">
                <span class="badge" :class="r.latest.ok ? 'ok' : 'down'">{{ r.latest.ok ? '正常' : '不可达' }}</span>
              </template>
              <span v-else class="muted">未检查</span>
            </td>
            <td>{{ r.latest?.ok ? r.latest.latency_ms + ' ms' : '—' }}</td>
            <td>{{ r.latest?.ok ? Number(r.latest.loss_rate ?? 0).toFixed(1) + '%' : '—' }}</td>
            <td>{{ r.rate < 0 ? '—' : r.rate + '%' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">平台尚未下发节点。</p>
    </section>

    <details class="panel raw">
      <summary>诊断：节点原始响应 /nodes</summary>
      <pre class="pre">{{ JSON.stringify(payload, null, 2) }}</pre>
    </details>

    <AppModal :open="!!confirmTarget" title="确认切换国际出站" :width="440" @close="confirmTarget = ''">
      <div class="confirm-body">
        <p>即将把国际出站切换到 <strong>{{ egressLabel(confirmTarget) }}</strong>。</p>
        <ul class="muted small">
          <li>仅修改 table {{ egress?.table }} 的默认路由设备</li>
          <li>国内流量走 main 表，不受影响</li>
          <li>在途国际 TCP 连接会短暂中断并自动重连</li>
          <li>校验失败会在本次操作内自动回滚</li>
        </ul>
        <p v-if="switchError" class="banner error">{{ switchError }}</p>
        <div class="modal-actions">
          <button class="btn" :disabled="switching" @click="confirmTarget = ''">取消</button>
          <button class="primary" :disabled="switching" @click="doSwitch">
            {{ switching ? '切换中…' : '确认切换' }}
          </button>
        </div>
      </div>
    </AppModal>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; max-width: 760px; line-height: 1.6; }
.head-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.btn { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.btn:disabled, .primary:disabled { opacity: .55; cursor: not-allowed; }
.primary { border: 1px solid var(--brand); background: var(--brand); color: #fff; border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head { display: flex; justify-content: space-between; align-items: center; padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; }
th { color: var(--muted); font-weight: 500; background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.muted { color: var(--muted); font-size: 11px; }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.badge + .badge { margin-left: 4px; }
.badge.ok { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.badge.down { background: color-mix(in srgb, var(--danger) 14%, transparent); color: var(--danger); }
.badge.type { background: var(--brand-soft); color: var(--brand); }
.ok-text { color: var(--ok); }
.empty { margin: 0; padding: 16px; text-align: center; color: var(--muted); font-size: 13px; }
.banner.error { color: var(--danger); font-size: 13px; }
.raw summary { cursor: pointer; padding: 10px 12px; font-size: 13px; }
.pre { margin: 0; padding: 10px 12px; font-size: 11px; max-height: 320px; overflow: auto; white-space: pre-wrap; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.egress-body { padding: 12px; display: grid; gap: 12px; }
.egress-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); gap: 10px; }
.eg { display: flex; flex-direction: column; gap: 3px; padding: 10px 12px; border: 1px solid var(--border); border-radius: 8px; background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
.eg strong { font-size: 13px; }
.eg .badge { align-self: flex-start; }
.tag-awg { color: var(--brand); }
.tag-vless { color: var(--ok); }
.badge.warn { background: color-mix(in srgb, #f59e0b 18%, transparent); color: #b45309; }
.small { font-size: 11px; line-height: 1.6; }
.egress-actions { display: flex; gap: 8px; flex-wrap: wrap; }
.egress-events summary { cursor: pointer; font-size: 12px; color: var(--muted); }
.egress-events table { margin-top: 8px; }
.confirm-body { display: grid; gap: 10px; }
.confirm-body p { margin: 0; }
.confirm-body ul { margin: 0; padding-left: 18px; display: grid; gap: 4px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; }
</style>
