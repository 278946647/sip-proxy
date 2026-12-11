<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { connectivityApi } from '@/api/connectivity'
import { API_BASE } from '@/api/http'
import { setToken } from '@/utils/auth'
import type {
  CustomerAppSplit,
  CustomerAppSplitItem,
  CustomerConnections,
  CustomerConnRow,
  CustomerTraffic,
} from '@/api/connectivity'

const props = defineProps<{ flash?: boolean }>()

type TabKey = 'split' | 'conn' | 'traffic'
const tab = ref<TabKey>('split')

const split = ref<CustomerAppSplit | null>(null)
const loadingSplit = ref(false)
const saving = ref(false)
const adding = ref(false)
const conns = ref<CustomerConnections | null>(null)
const traffic = ref<CustomerTraffic | null>(null)
const hours = ref(6)
const message = ref('')
const messageOk = ref(true)

const pickedAppIds = ref<string[]>([])
const drafts = ref<Record<string, string>>({})
const authOpen = ref(false)
const authPassword = ref('')
const authError = ref('')
let authResolver: ((ok: boolean) => void) | null = null

let ticker: number | undefined
let tickCount = 0

const enabledTunnels = computed(() => (split.value?.tunnels ?? []).filter((t) => t.enabled))
const availableApps = computed(() => split.value?.available_apps ?? [])
const hiddenBuiltins = computed(() => split.value?.hidden_builtins ?? [])

// 当前国际出口名称：优先使用控制平台下发的 exit_name，缺省回退到隧道类型。
const exitDisplay = computed(() => {
  const name = (split.value?.egress.exit_name ?? '').trim()
  if (name) return name
  const actual = split.value?.egress.actual
  if (actual === 'awg') return 'AWG 出口'
  if (actual === 'vless') return 'VLESS 出口'
  return '直连'
})

function setMessage(text: string, ok = true) {
  message.value = text
  messageOk.value = ok
  window.setTimeout(() => {
    if (message.value === text) message.value = ''
  }, 4000)
}

function errText(err: unknown): string {
  const e = err as { response?: { data?: { error?: { message?: string } } }; message?: string }
  return e?.response?.data?.error?.message || e?.message || String(err)
}

function serverValue(item: CustomerAppSplitItem): string {
  if (item.action === 'tunnel') return `tunnel:${item.tunnel_id ?? ''}`
  if (item.action === 'direct' || item.action === 'proxy') return item.action
  return ''
}

function syncDrafts() {
  const next: Record<string, string> = {}
  for (const item of split.value?.items ?? []) next[item.id] = serverValue(item)
  drafts.value = next
}

const dirtyItems = computed(() =>
  (split.value?.items ?? []).filter((item) => (drafts.value[item.id] ?? '') !== serverValue(item)),
)
const dirtyCount = computed(() => dirtyItems.value.length)

// 默认动作：规则 / 全局 / 直连（与「策略 → 策略路由」的默认动作同一份配置）。
const mode = computed(() => split.value?.default_action ?? 'system')
const modeSaving = ref(false)
const modeLabels: Record<string, string> = { system: '规则', proxy: '全局', direct: '直连' }

async function setMode(next: 'system' | 'proxy' | 'direct') {
  if (props.flash || next === mode.value) return
  const tips: Record<string, string> = {
    system: '切换为「规则」：未命中分流策略的流量按系统规则处理（国内直连、国际走代理）。',
    proxy: '切换为「全局」：所有未命中分流策略的流量都会走代理，可能影响所有设备。',
    direct: '切换为「直连」：未命中分流策略的流量全部直连（反向模式）。',
  }
  if (!window.confirm(`${tips[next]}\n\n确认切换？`)) return
  modeSaving.value = true
  try {
    const res = await withAuth(() =>
      connectivityApi.saveCustomerAppSplit({ op: 'set-default', action: next }),
    )
    if (!res) return
    if (!res.ok) throw new Error(res.error?.message ?? '切换失败')
    setMessage(`已切换为「${modeLabels[next]}」`)
    await loadSplit()
  } catch (err) {
    setMessage(errText(err), false)
  } finally {
    modeSaving.value = false
  }
}

function tunnelName(id?: string): string {
  if (!id) return ''
  return (split.value?.tunnels ?? []).find((t) => t.id === id)?.name ?? id
}

function draftTag(item: CustomerAppSplitItem): string {
  const value = drafts.value[item.id] ?? ''
  if (!value) return '跟随系统默认'
  if (value === 'direct') return 'WAN 直连'
  if (value === 'proxy') return `默认线路 · ${exitDisplay.value}`
  if (value.startsWith('tunnel:')) return `指定 · ${tunnelName(value.slice('tunnel:'.length))}`
  return ''
}

function draftClass(item: CustomerAppSplitItem): string {
  const value = drafts.value[item.id] ?? ''
  if (value === 'direct') return 'direct'
  if (value === 'proxy') return 'proxy'
  if (value.startsWith('tunnel:')) return 'tunnel'
  return ''
}

async function loadSplit(silent = false) {
  loadingSplit.value = true
  const hadDirty = dirtyCount.value > 0
  try {
    const res = await connectivityApi.customerAppSplit()
    if (res.ok) {
      split.value = res.data
      if (!silent || !hadDirty) syncDrafts()
    } else if (!silent) {
      setMessage(res.error?.message ?? '加载失败', false)
    }
  } catch (err) {
    if (!silent) setMessage(errText(err), false)
  } finally {
    loadingSplit.value = false
  }
}

type WriteRes = Awaited<ReturnType<typeof connectivityApi.saveCustomerAppSplit>>

// 写操作统一走这里：遇到 auth_required 时弹出管理员密码框，登录后自动重试一次。
async function withAuth(fn: () => Promise<WriteRes>): Promise<WriteRes | null> {
  const first = await fn()
  if (first.ok || first.error?.code !== 'auth_required') return first
  const ok = await promptAuth()
  if (!ok) return null
  return fn()
}

function promptAuth(): Promise<boolean> {
  authPassword.value = ''
  authError.value = ''
  authOpen.value = true
  return new Promise((resolve) => {
    authResolver = resolve
  })
}

function cancelAuth() {
  authOpen.value = false
  authResolver?.(false)
  authResolver = null
}

async function submitAuth() {
  const password = authPassword.value.trim()
  if (!password) {
    authError.value = '请输入管理员密码'
    return
  }
  try {
    const resp = await fetch(`${API_BASE}/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password }),
    })
    const body = await resp.json().catch(() => ({}))
    if (!resp.ok || !body?.ok) {
      authError.value = body?.error?.message || '密码错误'
      return
    }
    setToken(body.data.token)
    authOpen.value = false
    authResolver?.(true)
    authResolver = null
    setMessage('鉴权成功')
  } catch {
    authError.value = '登录失败，请重试'
  }
}

function resetDrafts() {
  syncDrafts()
  setMessage('已撤销未保存的修改')
}

async function saveChanges() {
  const items = dirtyItems.value.map((item) => {
    const value = drafts.value[item.id] ?? ''
    if (!value) return { app_id: item.id, action: '' }
    if (value.startsWith('tunnel:')) {
      return { app_id: item.id, action: 'tunnel', tunnel_id: value.slice('tunnel:'.length) }
    }
    return { app_id: item.id, action: value }
  })
  if (!items.length) return
  saving.value = true
  try {
    const res = await withAuth(() => connectivityApi.saveCustomerAppSplit({ op: 'save', items }))
    if (!res) return
    if (!res.ok) throw new Error(res.error?.message ?? '保存失败')
    setMessage(`已保存 ${items.length} 项分流`)
    await loadSplit()
  } catch (err) {
    setMessage(errText(err), false)
  } finally {
    saving.value = false
  }
}

async function addPicked() {
  if (!pickedAppIds.value.length) return
  adding.value = true
  try {
    const res = await withAuth(() =>
      connectivityApi.saveCustomerAppSplit({ op: 'add', app_ids: pickedAppIds.value }),
    )
    if (!res) return
    if (!res.ok) throw new Error(res.error?.message ?? '添加失败')
    pickedAppIds.value = []
    setMessage('已加入看板')
    await loadSplit()
  } catch (err) {
    setMessage(errText(err), false)
  } finally {
    adding.value = false
  }
}

async function restoreBuiltins() {
  saving.value = true
  try {
    const res = await withAuth(() => connectivityApi.saveCustomerAppSplit({ op: 'restore_builtin' }))
    if (!res) return
    if (!res.ok) throw new Error(res.error?.message ?? '恢复失败')
    setMessage('已恢复内置分类')
    await loadSplit()
  } catch (err) {
    setMessage(errText(err), false)
  } finally {
    saving.value = false
  }
}

async function removeApp(item: CustomerAppSplitItem) {
  const label = item.builtin ? `移除内置分类「${item.name}」` : `从看板移除「${item.name}」`
  if (!window.confirm(`${label}？其分流策略会一并删除。`)) return
  saving.value = true
  try {
    const res = await withAuth(() =>
      connectivityApi.saveCustomerAppSplit({ op: 'delete', app_id: item.id }),
    )
    if (!res) return
    if (!res.ok) throw new Error(res.error?.message ?? '删除失败')
    setMessage('已移除')
    await loadSplit()
  } catch (err) {
    setMessage(errText(err), false)
  } finally {
    saving.value = false
  }
}

async function loadConns() {
  try {
    const res = await connectivityApi.customerConnections()
    if (res.ok) conns.value = res.data
  } catch {
    // 静默：轮询失败不打断界面
  }
}

async function loadTraffic() {
  try {
    const res = await connectivityApi.customerTraffic(hours.value)
    if (res.ok) {
      traffic.value = res.data
      requestAnimationFrame(drawChart)
    }
  } catch {
    // 静默
  }
}

function fmtBps(v: number) {
  if (!v || v < 1) return '—'
  if (v < 1000) return `${Math.round(v)} bit/s`
  if (v < 1000 * 1000) return `${(v / 1000).toFixed(1)} Kibit/s`
  return `${(v / 1000 / 1000).toFixed(2)} Mbit/s`
}

function fmtBytes(n: number) {
  if (!n) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`
  return `${(n / 1024 ** 3).toFixed(2)} GB`
}

function fmtDuration(sec: number) {
  if (!sec) return '—'
  if (sec < 60) return `${sec}s`
  if (sec < 3600) return `${Math.floor(sec / 60)}m${sec % 60}s`
  return `${Math.floor(sec / 3600)}h${Math.floor((sec % 3600) / 60)}m`
}

// ---- 流量曲线（与「网络 → 接口流量」同一绘制逻辑） ----
const canvasRef = ref<HTMLCanvasElement | null>(null)
const hoverIdx = ref<number | null>(null)
const hoverPx = ref(0)
let ro: ResizeObserver | null = null

const PAD = { top: 22, right: 18, bottom: 40, left: 78 }
const CHART_H = 260

function pad2(n: number) {
  return n < 10 ? `0${n}` : String(n)
}

function timeLabel(ts: string) {
  const d = new Date(ts)
  if (isNaN(d.getTime())) return ''
  const base = `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  return hours.value <= 1 ? base.slice(6) : base
}

function niceMax(v: number) {
  if (v <= 0) return 1000
  const exp = 10 ** Math.floor(Math.log10(v))
  const f = v / exp
  const nice = f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10
  return nice * exp
}

function drawChart() {
  const canvas = canvasRef.value
  if (!canvas) return
  const parent = canvas.parentElement
  const cs = parent ? window.getComputedStyle(parent) : null
  const padX = cs ? parseFloat(cs.paddingLeft) + parseFloat(cs.paddingRight) : 0
  const contentW = Math.max((parent?.clientWidth ?? 0) - padX, 0)
  const w = contentW > 0 ? Math.max(contentW, 320) : 900
  const h = CHART_H
  const dpr = window.devicePixelRatio || 1
  canvas.width = Math.floor(w * dpr)
  canvas.height = Math.floor(h * dpr)
  canvas.style.width = `${w}px`
  canvas.style.height = `${h}px`
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, w, h)
  ctx.fillStyle = '#fff'
  ctx.fillRect(0, 0, w, h)

  const innerW = w - PAD.left - PAD.right
  const innerH = h - PAD.top - PAD.bottom
  const baseY = PAD.top + innerH
  const data = traffic.value?.samples ?? []
  if (!data.length) return

  const max = niceMax(Math.max(...data.map((s) => Math.max(s.rate_in_bps, s.rate_out_bps)), 1))
  const gridLines = 4
  ctx.strokeStyle = '#e8e8e8'
  ctx.fillStyle = '#666'
  ctx.font = '11px sans-serif'
  for (let g = 0; g <= gridLines; g++) {
    const y = PAD.top + (innerH / gridLines) * g
    ctx.beginPath()
    ctx.moveTo(PAD.left, y)
    ctx.lineTo(w - PAD.right, y)
    ctx.stroke()
    ctx.textAlign = 'left'
    ctx.fillText(fmtBps(max * (1 - g / gridLines)), 6, y + 4)
  }

  const xAt = (i: number) => PAD.left + (data.length === 1 ? innerW / 2 : (i / (data.length - 1)) * innerW)
  const yAt = (v: number) => PAD.top + innerH - (v / max) * innerH

  const tickCount = 5
  ctx.strokeStyle = '#f0f0f0'
  for (let t = 0; t < tickCount; t++) {
    const idx = data.length === 1 ? 0 : Math.round((t / (tickCount - 1)) * (data.length - 1))
    const x = xAt(idx)
    ctx.beginPath()
    ctx.moveTo(x, PAD.top)
    ctx.lineTo(x, baseY)
    ctx.stroke()
    ctx.fillStyle = '#666'
    ctx.textAlign = t === 0 ? 'left' : t === tickCount - 1 ? 'right' : 'center'
    ctx.fillText(timeLabel(data[idx].ts), x, baseY + 16)
  }

  const fillArea = (color: string, key: 'rate_in_bps' | 'rate_out_bps') => {
    ctx.beginPath()
    ctx.moveTo(xAt(0), baseY)
    data.forEach((s, i) => ctx.lineTo(xAt(i), yAt(s[key])))
    ctx.lineTo(xAt(data.length - 1), baseY)
    ctx.closePath()
    ctx.fillStyle = color
    ctx.fill()
  }
  const strokeLine = (color: string, key: 'rate_in_bps' | 'rate_out_bps') => {
    ctx.beginPath()
    data.forEach((s, i) => {
      const x = xAt(i)
      const y = yAt(s[key])
      if (i === 0) ctx.moveTo(x, y)
      else ctx.lineTo(x, y)
    })
    ctx.strokeStyle = color
    ctx.lineWidth = 1.5
    ctx.stroke()
  }
  fillArea('rgba(0, 84, 166, 0.22)', 'rate_in_bps')
  strokeLine('#0054a6', 'rate_in_bps')
  fillArea('rgba(0, 177, 33, 0.30)', 'rate_out_bps')
  strokeLine('#00b121', 'rate_out_bps')

  if (hoverIdx.value !== null && hoverIdx.value < data.length) {
    const i = hoverIdx.value
    const x = xAt(i)
    ctx.strokeStyle = '#94a3b8'
    ctx.setLineDash([4, 3])
    ctx.beginPath()
    ctx.moveTo(x, PAD.top)
    ctx.lineTo(x, baseY)
    ctx.stroke()
    ctx.setLineDash([])
    const keys: Array<'rate_in_bps' | 'rate_out_bps'> = ['rate_in_bps', 'rate_out_bps']
    const colors = ['#0054a6', '#00b121']
    keys.forEach((key, ki) => {
      ctx.beginPath()
      ctx.arc(x, yAt(data[i][key]), 4, 0, Math.PI * 2)
      ctx.fillStyle = colors[ki]
      ctx.fill()
      ctx.strokeStyle = '#fff'
      ctx.lineWidth = 1.5
      ctx.stroke()
    })
  }
}

function onCanvasMove(e: MouseEvent) {
  const canvas = canvasRef.value
  const data = traffic.value?.samples ?? []
  if (!canvas || !data.length) return
  const rect = canvas.getBoundingClientRect()
  const x = e.clientX - rect.left
  const innerW = rect.width - PAD.left - PAD.right
  const rel = (x - PAD.left) / innerW
  if (rel < 0 || rel > 1) {
    hoverIdx.value = null
    requestAnimationFrame(drawChart)
    return
  }
  hoverIdx.value = Math.max(0, Math.min(data.length - 1, Math.round(rel * (data.length - 1))))
  hoverPx.value = x
  requestAnimationFrame(drawChart)
}

function onCanvasLeave() {
  hoverIdx.value = null
  requestAnimationFrame(drawChart)
}

const tooltipStyle = computed(() => {
  const canvas = canvasRef.value
  const maxLeft = (canvas?.parentElement?.clientWidth ?? 900) - 190
  const left = Math.min(Math.max(hoverPx.value + 12, 6), maxLeft)
  return { left: `${left}px`, top: '12px' }
})

function sampleAt(i: number | null) {
  const data = traffic.value?.samples ?? []
  return i === null ? null : data[i] ?? null
}

const hoverSample = computed(() => sampleAt(hoverIdx.value))

async function switchTab(next: TabKey) {
  tab.value = next
  if (next === 'conn') await loadConns()
  if (next === 'traffic') await loadTraffic()
  if (next === 'split' && !split.value) await loadSplit()
}

async function loadHours(h: number) {
  hours.value = h
  hoverIdx.value = null
  await loadTraffic()
}

onMounted(async () => {
  await loadSplit()
  window.addEventListener('resize', drawChart)
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => {
      if (tab.value === 'traffic') drawChart()
    })
    const parent = canvasRef.value?.parentElement
    if (parent) ro.observe(parent)
  }
  ticker = window.setInterval(() => {
    tickCount += 1
    if (tab.value === 'conn') void loadConns()
    if (tab.value === 'traffic' && tickCount % 10 === 0) void loadTraffic()
    if (tab.value === 'split' && tickCount % 30 === 0) void loadSplit(true)
  }, 2000)
})

onUnmounted(() => {
  if (ticker) window.clearInterval(ticker)
  window.removeEventListener('resize', drawChart)
  if (ro) ro.disconnect()
})
</script>

<template>
  <section class="cb">
    <header class="cb-head">
      <div class="cb-tabs">
        <button :class="{ active: tab === 'split' }" @click="switchTab('split')">应用分流</button>
        <button :class="{ active: tab === 'conn' }" @click="switchTab('conn')">
          连接
          <span v-if="conns?.summary.active" class="count">{{ conns.summary.active }}</span>
        </button>
        <button :class="{ active: tab === 'traffic' }" @click="switchTab('traffic')">流量</button>
      </div>
      <div class="cb-actions">
        <div v-if="tab === 'split'" class="mode-switch" :class="{ readonly: props.flash }">
          <button :class="{ active: mode === 'system' }" :disabled="props.flash || modeSaving" @click="setMode('system')">规则</button>
          <button :class="{ active: mode === 'proxy' }" :disabled="props.flash || modeSaving" @click="setMode('proxy')">全局</button>
          <button :class="{ active: mode === 'direct' }" :disabled="props.flash || modeSaving" @click="setMode('direct')">直连</button>
        </div>
        <span v-if="message" class="msg" :class="{ bad: !messageOk }">{{ message }}</span>
        <button v-if="tab === 'split'" class="ghost" :disabled="loadingSplit" @click="loadSplit()">
          {{ loadingSplit ? '刷新中…' : '刷新' }}
        </button>
      </div>
    </header>

    <!-- 应用分流 -->
    <div v-if="tab === 'split'" class="cb-body">
      <p v-if="!props.flash" class="lead">
        常用应用一键指定出口。与「策略 → 策略路由」共用同一份策略配置，修改后点击「保存」生效。
        <span v-if="split" class="muted small">当前出口：{{ exitDisplay }}（{{ split.egress.actual_iface || '—' }}）</span>
      </p>

      <div class="split-list">
        <div v-for="item in split?.items || []" :key="item.id" class="split-row">
          <div class="split-name">
            <strong>{{ item.name }}</strong>
            <span v-if="!props.flash" class="kind">{{ item.builtin ? '内置' : '自定义' }}</span>
            <span v-if="!props.flash" class="muted small">{{ item.domain_count }} 域名 · {{ item.subnet_count }} 网段</span>
          </div>
          <div class="split-egress">
            <select v-model="drafts[item.id]">
              <option value="">跟随系统默认</option>
              <option value="direct">直连（WAN）</option>
              <option value="proxy">默认线路（{{ exitDisplay }}）</option>
              <option v-for="t in enabledTunnels" :key="t.id" :value="`tunnel:${t.id}`">
                指定节点：{{ t.name }}
              </option>
            </select>
            <span class="tag" :class="draftClass(item)">{{ draftTag(item) }}</span>
            <button v-if="!props.flash" class="link danger" :disabled="saving" @click="removeApp(item)">移除</button>
          </div>
        </div>
        <p v-if="split && !split.items.length" class="muted">暂无分类。</p>
      </div>

      <div class="save-bar" :class="{ dirty: dirtyCount > 0 }">
        <div class="save-actions">
          <button class="ghost" :disabled="saving || !dirtyCount" @click="resetDrafts">撤销</button>
          <button class="primary" :disabled="saving || !dirtyCount" @click="saveChanges">
            {{ saving ? '保存中…' : dirtyCount ? `保存（${dirtyCount}）` : '保存' }}
          </button>
        </div>
      </div>

      <div v-if="!props.flash" class="custom-add">
        <div class="custom-head">
          <h4>从应用库添加</h4>
          <span class="muted small">
            应用在「策略 → 对象管理 → 应用库」维护；这里选择后展示给客户，客户只操作出口。
          </span>
        </div>
        <div v-if="availableApps.length" class="app-picker">
          <label v-for="app in availableApps" :key="app.id" class="pick">
            <input v-model="pickedAppIds" type="checkbox" :value="app.id" />
            <span class="pick-name">{{ app.name }}</span>
            <span class="muted small">{{ app.domain_count }} 域名 · {{ app.subnet_count }} 网段</span>
          </label>
        </div>
        <p v-else class="muted small">应用库中没有可添加的应用，请先在后台创建。</p>
        <div class="custom-actions">
          <button class="primary" :disabled="adding || !pickedAppIds.length" @click="addPicked">
            {{ adding ? '添加中…' : '添加到看板' }}
          </button>
          <button v-if="hiddenBuiltins.length" class="ghost" :disabled="saving" @click="restoreBuiltins">
            恢复内置分类（{{ hiddenBuiltins.length }}）
          </button>
          <span class="muted small">内置分类也可以移除，移除后可在此恢复。</span>
        </div>
      </div>
    </div>

    <!-- 连接 -->
    <div v-else-if="tab === 'conn'" class="cb-body">
      <div class="stat-row">
        <div class="stat"><span>总上行</span><strong>{{ fmtBps(conns?.summary.up_bps || 0) }}</strong></div>
        <div class="stat"><span>总下行</span><strong>{{ fmtBps(conns?.summary.down_bps || 0) }}</strong></div>
        <div class="stat"><span>活动连接</span><strong>{{ conns?.summary.active || 0 }}</strong></div>
        <div v-if="!props.flash" class="stat"><span>数据来源</span><strong>{{ conns?.clash_ok ? 'sing-box + conntrack' : 'conntrack' }}</strong></div>
      </div>

      <p v-for="w in conns?.warnings || []" :key="w" class="warn">{{ w }}</p>

      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>线路</th><th>应用 / 主机</th><th>源 → 目的</th><th>协议</th>
              <th class="num">上行</th><th class="num">下行</th><th class="num">时长</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in conns?.rows || []" :key="row.id">
              <td><span class="tag" :class="row.line">{{ row.line }}</span><span class="muted small mono">{{ row.iface }}</span></td>
              <td class="host" :title="row.host">{{ row.host || '—' }}</td>
              <td class="mono small flow">{{ row.source }} → {{ row.destination }}</td>
              <td>{{ row.network }}</td>
              <td class="num">{{ row.rates_known ? fmtBps(row.up_bps) : '—' }}</td>
              <td class="num">{{ row.rates_known ? fmtBps(row.down_bps) : '—' }}</td>
              <td class="num">{{ fmtDuration(row.duration_s) }}</td>
            </tr>
            <tr v-if="!(conns?.rows || []).length">
              <td colspan="7" class="empty">暂无活动连接（仅显示 vless 与 awg0 出口）</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="muted small">
        vless 连接来自 sing-box 控制器，逐连接速率按两次采样差值计算；awg0 走内核 WireGuard，
        连接来自 conntrack（按 ct mark 过滤），无字节计数时速率显示为 —。
      </p>
    </div>

    <!-- 流量 -->
    <div v-else class="cb-body">
      <div class="traffic-head">
        <div>
          <h3>活动接口流量</h3>
          <p class="muted small">
            当前出口：<strong>{{ traffic?.egress.label || '—' }}</strong>
            <span class="tag">{{ traffic?.egress.iface || '—' }}</span>
          </p>
        </div>
        <div class="ranges">
          <button
            v-for="h in [1, 6, 12, 24, 48]"
            :key="h"
            :class="{ active: hours === h }"
            @click="loadHours(h)"
          >{{ h }}h</button>
        </div>
      </div>

      <div class="stat-row">
        <div class="stat"><span>本月入站</span><strong>{{ fmtBytes(traffic?.month.bytes_in || 0) }}</strong></div>
        <div class="stat"><span>本月出站</span><strong>{{ fmtBytes(traffic?.month.bytes_out || 0) }}</strong></div>
        <div class="stat"><span>当前入站</span><strong>{{ fmtBps(traffic?.summary.current_in_bps || 0) }}</strong></div>
        <div class="stat"><span>当前出站</span><strong>{{ fmtBps(traffic?.summary.current_out_bps || 0) }}</strong></div>
      </div>

      <div class="panel chart-wrap">
        <canvas ref="canvasRef" @mousemove="onCanvasMove" @mouseleave="onCanvasLeave" />
        <div v-if="hoverIdx !== null && hoverSample" class="chart-tooltip" :style="tooltipStyle">
          <div class="tt-time">{{ timeLabel(hoverSample.ts) }}</div>
          <div class="tt-row in">入站 <b>{{ fmtBps(hoverSample.rate_in_bps) }}</b></div>
          <div class="tt-row out">出站 <b>{{ fmtBps(hoverSample.rate_out_bps) }}</b></div>
        </div>
        <div class="legend">
          <span class="in">入站</span>
          <span class="out">出站</span>
          <span class="muted small">
            {{ traffic?.samples.length ? `最近 ${hours} 小时 · ${traffic?.samples.length} 个采样点` : '暂无数据' }}
          </span>
        </div>
      </div>
      <p v-if="!props.flash" class="muted small">只展示当前活动出口对应的接口；切换 awg/vless 出站后自动跟随。</p>
    </div>

    <div v-if="authOpen" class="auth-mask">
      <div class="auth-box">
        <h4>需要管理员密码</h4>
        <p class="muted small">修改分流属于敏感操作，请输入管理端密码后重试。</p>
        <input v-model="authPassword" type="password" placeholder="管理员密码" @keyup.enter="submitAuth" />
        <p v-if="authError" class="auth-err">{{ authError }}</p>
        <div class="save-actions">
          <button class="ghost" @click="cancelAuth">取消</button>
          <button class="primary" @click="submitAuth">确认</button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.cb { display: grid; gap: 12px; min-width: 0; }
.cb-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.cb-tabs { display: flex; gap: 0; border-bottom: 1px solid #e0e0e0; }
.cb-tabs button {
  border: 1px solid #e0e0e0; border-bottom: none; background: #f8f8f8; padding: 8px 16px;
  cursor: pointer; margin-right: -1px; font-size: 14px; color: #475569;
}
.cb-tabs button.active { background: #fff; color: #0069d6; font-weight: 600; border-bottom: 1px solid #fff; margin-bottom: -1px; }
.cb-tabs .count { background: #0069d6; color: #fff; border-radius: 9px; padding: 0 6px; font-size: 11px; margin-left: 4px; }
.cb-actions { display: flex; align-items: center; justify-content: flex-end; gap: 8px; flex-wrap: wrap; }
.cb-actions .ghost { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 6px 12px; cursor: pointer; }
.cb-actions .msg { font-size: 12px; color: #0f766e; }
.cb-actions .msg.bad { color: #b91c1c; }
.mode-switch { display: inline-flex; border: 1px solid #cbd5e1; border-radius: 8px; overflow: hidden; }
.mode-switch button { border: 0; background: #fff; padding: 6px 12px; font-size: 12px; color: #475569; cursor: pointer; }
.mode-switch button + button { border-left: 1px solid #e2e8f0; }
.mode-switch button.active { background: #0069d6; color: #fff; }
.mode-switch button:disabled { opacity: 0.6; cursor: default; }
.mode-switch.readonly button { pointer-events: none; }
.mode-switch.readonly button.active { opacity: 1; }
.cb-body { display: grid; gap: 12px; min-width: 0; }
.lead { margin: 0; color: #475569; font-size: 13px; display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }

.split-list { border: 1px solid #e2e8f0; border-radius: 10px; background: #fff; overflow: hidden; }
.split-row { display: grid; grid-template-columns: minmax(180px, 1.1fr) minmax(260px, 1.4fr); gap: 12px; align-items: center; padding: 12px 14px; border-top: 1px solid #eef2f7; }
.split-row:first-child { border-top: none; }
.split-name { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; min-width: 0; }
.split-name strong { font-size: 14px; }
.kind { font-size: 11px; color: #64748b; background: #f1f5f9; border-radius: 4px; padding: 1px 6px; }
.split-egress { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.split-egress select { flex: 1 1 200px; min-width: 180px; border: 1px solid #cbd5e1; border-radius: 8px; padding: 7px 8px; background: #fff; font-size: 13px; }
.tag { font-size: 12px; border-radius: 4px; padding: 2px 8px; background: #f1f5f9; color: #334155; white-space: nowrap; }
.tag.direct { background: #ecfdf5; color: #047857; }
.tag.proxy { background: #eff6ff; color: #1d4ed8; }
.tag.tunnel { background: #fef3c7; color: #92400e; }
.tag.awg { background: #fef3c7; color: #92400e; }
.tag.vless { background: #eef2ff; color: #4338ca; }
.link { border: none; background: none; color: #0069d6; cursor: pointer; font-size: 12px; padding: 0; }
.link.danger { color: #b91c1c; }

.custom-add { border: 1px dashed #cbd5e1; border-radius: 10px; padding: 14px; display: grid; gap: 10px; background: #fbfdff; }
.custom-add h4 { margin: 0; font-size: 14px; }
.custom-head { display: flex; align-items: baseline; gap: 10px; flex-wrap: wrap; }
.app-picker {
  display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 8px;
  max-height: 220px; overflow-y: auto;
}
.pick {
  display: flex; align-items: center; gap: 8px; border: 1px solid #e2e8f0; border-radius: 8px;
  padding: 7px 10px; background: #fff; cursor: pointer; min-width: 0;
}
.pick input { margin: 0; }
.pick-name { font-size: 13px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.custom-actions .ghost { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }

.save-bar {
  position: sticky; bottom: 8px; z-index: 5;
  display: flex; align-items: center; justify-content: flex-end; gap: 10px;
}
.save-actions { display: flex; gap: 8px; align-items: center; }
.save-actions .ghost { border: 1px solid #cbd5e1; background: #fff; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.save-actions .primary { border: 0; color: #fff; background: #0069d6; border-radius: 8px; padding: 8px 16px; cursor: pointer; font-size: 13px; }
.save-actions button:disabled { opacity: 0.5; cursor: default; }

.auth-mask {
  position: fixed; inset: 0; background: rgba(15, 23, 42, 0.45); z-index: 50;
  display: flex; align-items: center; justify-content: center; padding: 16px;
}
.auth-box {
  width: min(380px, 100%); background: #fff; border-radius: 12px; padding: 18px;
  display: grid; gap: 10px; box-shadow: 0 20px 50px rgba(0, 0, 0, 0.25);
}
.auth-box h4 { margin: 0; font-size: 15px; }
.auth-box input { border: 1px solid #cbd5e1; border-radius: 8px; padding: 9px 10px; font-size: 14px; }
.auth-err { margin: 0; color: #b91c1c; font-size: 12px; }
.auth-box .save-actions { justify-content: flex-end; }
.custom-grid { display: grid; grid-template-columns: minmax(180px, 1fr) 1.2fr 1.2fr; gap: 10px; }
.custom-grid input, .custom-grid textarea { border: 1px solid #cbd5e1; border-radius: 8px; padding: 8px; font-size: 13px; font-family: inherit; }
.custom-grid textarea { font-family: ui-monospace, monospace; resize: vertical; }
.custom-actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.primary { border: 0; color: #fff; background: #0069d6; border-radius: 8px; padding: 8px 14px; cursor: pointer; }
.primary:disabled { opacity: 0.6; cursor: default; }

.stat-row { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 10px; }
.stat { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; padding: 10px 12px; }
.stat span { display: block; color: #64748b; font-size: 12px; }
.stat strong { font-size: 16px; }
.warn { margin: 0; color: #92400e; background: #fffbeb; border: 1px solid #fde68a; border-radius: 8px; padding: 8px 10px; font-size: 12px; }
.table-wrap { overflow-x: auto; border: 1px solid #e2e8f0; border-radius: 10px; background: #fff; }
table { width: 100%; border-collapse: collapse; font-size: 13px; }
th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #eef2f7; white-space: nowrap; }
th { color: #64748b; font-weight: 600; background: #f8fafc; font-size: 12px; }
td.num, th.num { text-align: right; }
td.host { max-width: 240px; overflow: hidden; text-overflow: ellipsis; }
td.flow { color: #475569; }
td.empty { text-align: center; color: #94a3b8; padding: 24px; }
.mono { font-family: ui-monospace, monospace; }

.traffic-head { display: flex; align-items: flex-end; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.traffic-head h3 { margin: 0 0 4px; font-size: 15px; }
.traffic-head p { margin: 0; }
.ranges { display: flex; gap: 6px; flex-wrap: wrap; }
.ranges button { border: 1px solid #cbd5e1; background: #fff; border-radius: 7px; padding: 5px 10px; cursor: pointer; font-size: 12px; }
.ranges button.active { border-color: #0069d6; color: #0069d6; font-weight: 600; }
.panel { background: #fff; border: 1px solid #e2e8f0; border-radius: 10px; padding: 12px; min-width: 0; overflow: hidden; }
.chart-wrap { position: relative; }
canvas { width: 100%; max-width: 100%; height: 260px; display: block; }
.legend { display: flex; gap: 16px; margin-top: 8px; font-size: 12px; align-items: center; }
.legend .in { color: #0054a6; }
.legend .out { color: #00b121; }
.legend .muted { margin-left: auto; }
.chart-tooltip {
  position: absolute; background: rgba(17, 24, 39, 0.92); color: #fff; border-radius: 6px;
  padding: 8px 10px; font-size: 12px; line-height: 1.6; pointer-events: none; z-index: 10;
  min-width: 140px; box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2);
}
.tt-time { color: #cbd5e1; margin-bottom: 4px; font-size: 11px; }
.tt-row { display: flex; justify-content: space-between; gap: 12px; }
.tt-row.in { color: #93c5fd; }
.tt-row.out { color: #86efac; }
.muted { color: #94a3b8; }
.small { font-size: 12px; }

@media (max-width: 860px) {
  .split-row { grid-template-columns: 1fr; }
  .custom-grid { grid-template-columns: 1fr; }
}
</style>
