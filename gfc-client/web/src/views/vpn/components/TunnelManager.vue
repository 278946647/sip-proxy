<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { policyRoutingApi } from '@/api/policy-routing'
import type { PRTunnel, PRTunnelPeer, TunnelType } from '@/api/types/policy-routing'
import { errorMessage } from '@/utils/errors'
import { toastError, toastSuccess } from '@/utils/toast'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import AppField from '@/components/common/AppField.vue'

const TYPE_LABEL: Record<string, string> = {
  wireguard: 'WireGuard',
  amneziawg: 'AmneziaWG',
  system: '系统',
  gre: 'GRE（未支持）',
}

const props = defineProps<{
  protocol: 'wireguard' | 'amneziawg'
  title: string
  description: string
  showSystem?: boolean
}>()

const loading = ref(false)
const error = ref('')
const tunnels = ref<PRTunnel[]>([])
const busy = ref(false)
const formError = ref('')
const keyBusy = ref(false)
const generatedPublicKey = ref('')

const formOpen = ref(false)
const editing = ref<PRTunnel | null>(null)

const visibleTunnels = computed(() =>
  tunnels.value.filter(
    (t) => t.type === props.protocol || (props.showSystem && t.source === 'system'),
  ),
)

interface PeerForm {
  public_key: string
  endpoint_host: string
  endpoint_port: number
  allowed_ips: string
  persistent_keepalive: number
}

const form = reactive({
  name: '',
  type: 'wireguard' as TunnelType,
  if_name: '',
  description: '',
  enabled: true,
  addressesText: '',
  listen_port: 0,
  private_key: '',
  peers: [] as PeerForm[],
  awg: { jc: 3, jmin: 10, jmax: 50, s1: 0, s2: 0, h1: '', h2: '', h3: '', h4: '' },
})

const isEdit = computed(() => !!editing.value?.id)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await policyRoutingApi.tunnels()
    if (res.ok) tunnels.value = res.data.tunnels ?? []
    else error.value = res.error?.message ?? '读取隧道失败'
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

function blankPeer(): PeerForm {
  return { public_key: '', endpoint_host: '', endpoint_port: 0, allowed_ips: '0.0.0.0/0', persistent_keepalive: 25 }
}

function openCreate() {
  editing.value = null
  form.name = ''
  form.type = props.protocol
  form.if_name = ''
  form.description = ''
  form.enabled = true
  form.addressesText = '10.99.0.1/24'
  form.listen_port = 0
  form.private_key = ''
  form.peers = [blankPeer()]
  form.awg = { jc: 3, jmin: 10, jmax: 50, s1: 0, s2: 0, h1: '', h2: '', h3: '', h4: '' }
  generatedPublicKey.value = ''
  formError.value = ''
  formOpen.value = true
}

function openEdit(t: PRTunnel) {
  if (t.source === 'system') return
  editing.value = t
  form.name = t.name
  form.type = t.type
  form.if_name = t.if_name
  form.description = t.description ?? ''
  form.enabled = t.enabled
  form.addressesText = (t.addresses ?? []).join('\n')
  form.listen_port = t.listen_port ?? 0
  form.private_key = ''
  generatedPublicKey.value = t.public_key ?? ''
  form.peers = (t.peers ?? []).map((p) => ({
    public_key: p.public_key,
    endpoint_host: p.endpoint_host ?? '',
    endpoint_port: p.endpoint_port ?? 0,
    allowed_ips: (p.allowed_ips ?? []).join(' '),
    persistent_keepalive: p.persistent_keepalive ?? 0,
  }))
  if (!form.peers.length) form.peers = [blankPeer()]
  form.awg = {
    jc: t.awg?.jc ?? 3,
    jmin: t.awg?.jmin ?? 10,
    jmax: t.awg?.jmax ?? 50,
    s1: t.awg?.s1 ?? 0,
    s2: t.awg?.s2 ?? 0,
    h1: t.awg?.h1 ?? '',
    h2: t.awg?.h2 ?? '',
    h3: t.awg?.h3 ?? '',
    h4: t.awg?.h4 ?? '',
  }
  formError.value = ''
  formOpen.value = true
}

function addPeer() {
  form.peers.push(blankPeer())
}
function removePeer(i: number) {
  form.peers.splice(i, 1)
}

async function generateKey() {
  if (
    generatedPublicKey.value &&
    !window.confirm('重新生成会更换本隧道的密钥。需把新公钥同步给对端，否则当前隧道握手会中断。其他隧道不受影响。继续？')
  ) {
    return
  }
  keyBusy.value = true
  try {
    const res = await policyRoutingApi.generateTunnelKeypair()
    if (!res.ok) {
      toastError(res.error?.message ?? '生成密钥失败')
      return
    }
    form.private_key = res.data.private_key
    generatedPublicKey.value = res.data.public_key
    toastSuccess('已生成密钥对，请保存后同步公钥给对端')
  } catch (err) {
    toastError(errorMessage(err))
  } finally {
    keyBusy.value = false
  }
}

async function copyText(text: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    toastSuccess('已复制公钥')
  } catch {
    toastError('复制失败，请手动选择文本复制')
  }
}

function buildPayload(): Partial<PRTunnel> {
  const addresses = form.addressesText
    .split(/[\s,;，]+/)
    .map((s) => s.trim())
    .filter(Boolean)
  const peers: PRTunnelPeer[] = form.peers.map((p) => ({
    public_key: p.public_key.trim(),
    endpoint_host: p.endpoint_host.trim(),
    endpoint_port: p.endpoint_port || 0,
    allowed_ips: p.allowed_ips
      .split(/[\s,;，]+/)
      .map((s) => s.trim())
      .filter(Boolean),
    persistent_keepalive: p.persistent_keepalive || 0,
  }))
  const payload: Partial<PRTunnel> = {
    name: form.name.trim(),
    type: form.type,
    if_name: form.if_name.trim() || undefined,
    description: form.description.trim(),
    enabled: form.enabled,
    addresses,
    listen_port: form.listen_port || 0,
    peers,
  }
  if (form.private_key.trim()) payload.private_key = form.private_key.trim()
  if (form.type === 'amneziawg') {
    payload.awg = {
      jc: form.awg.jc || 0,
      jmin: form.awg.jmin || 0,
      jmax: form.awg.jmax || 0,
      s1: form.awg.s1 || 0,
      s2: form.awg.s2 || 0,
      h1: form.awg.h1.trim(),
      h2: form.awg.h2.trim(),
      h3: form.awg.h3.trim(),
      h4: form.awg.h4.trim(),
    }
  }
  return payload
}

async function submit() {
  formError.value = ''
  if (!form.name.trim()) {
    formError.value = '请填写隧道名称'
    return
  }
  if (!form.addressesText.trim()) {
    formError.value = '请至少填写一个接口地址'
    return
  }
  if (!form.peers.length || !form.peers[0].public_key.trim()) {
    formError.value = '请至少填写一个 Peer 公钥'
    return
  }
  busy.value = true
  try {
    const payload = buildPayload()
    const res = editing.value?.id
      ? await policyRoutingApi.updateTunnel(editing.value.id, payload)
      : await policyRoutingApi.createTunnel(payload)
    if (!res.ok) {
      formError.value = res.error?.message ?? '保存隧道失败'
      return
    }
    formOpen.value = false
    toastSuccess('隧道已保存')
    await load()
  } catch (err) {
    formError.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

async function applyOne(t: PRTunnel) {
  try {
    const res = await policyRoutingApi.applyTunnel(t.id)
    if (!res.ok) toastError(res.error?.message ?? '应用失败')
    else toastSuccess('已应用路由规则')
    await load()
  } catch (err) {
    toastError(errorMessage(err))
  }
}

async function remove(t: PRTunnel) {
  if (t.source === 'system') return
  const hint =
    t.source === 'platform'
      ? `确认清理平台隧道「${t.name}」？请先确认本地策略已不再引用该隧道。`
      : `确认删除隧道「${t.name}」？将清理其 UCI 接口、ip rule 与路由表。`
  if (!window.confirm(hint)) return
  try {
    const res = await policyRoutingApi.deleteTunnel(t.id)
    if (!res.ok) {
      const refs = (res.error?.references ?? []) as Array<{ policy_name?: string }>
      const names = refs.map((r) => r.policy_name).filter(Boolean).join('、')
      toastError(names ? `${res.error?.message}（${names}）` : (res.error?.message ?? '删除失败'))
      return
    }
    toastSuccess('已删除')
    await load()
  } catch (err) {
    toastError(errorMessage(err))
  }
}

function handshakeText(t: PRTunnel): string {
  const ts = t.status?.last_handshake ?? 0
  if (!ts) return '无握手'
  return new Date(ts * 1000).toLocaleString()
}

onMounted(load)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>{{ title }}</h2>
        <p>{{ description }}</p>
      </div>
      <div class="head-actions">
        <button class="ghost" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
        <button class="primary" @click="openCreate">＋ 新建隧道</button>
      </div>
    </header>

    <p v-if="error" class="error">{{ error }}</p>

    <section class="panel">
      <table v-if="visibleTunnels.length" class="stack">
        <thead>
          <tr>
            <th>名称</th>
            <th>类型</th>
            <th>接口</th>
            <th>本端公钥</th>
            <th>mark / table / pref</th>
            <th>状态</th>
            <th>来源</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="t in visibleTunnels" :key="t.id">
            <td data-label="名称">
              {{ t.name }}
              <span v-if="t.source === 'platform' && t.orphan" class="badge danger">orphan</span>
              <div v-if="t.description" class="sub">{{ t.description }}</div>
            </td>
            <td data-label="类型"><span class="kind" :class="t.type">{{ TYPE_LABEL[t.type] || t.type }}</span></td>
            <td data-label="接口" class="mono">{{ t.if_name }}</td>
            <td data-label="本端公钥" class="mono small">
              <template v-if="t.public_key">
                {{ t.public_key.slice(0, 12) }}…
                <button class="link" @click="copyText(t.public_key)">复制</button>
              </template>
              <span v-else class="muted">不可读</span>
            </td>
            <td data-label="mark / table / pref" class="mono">{{ t.mark }} / {{ t.table }} / {{ t.pref }}</td>
            <td data-label="状态">
              <span class="dot" :class="t.status?.link_up ? 'up' : 'down'"></span>
              {{ t.status?.link_up ? 'UP' : 'DOWN' }}
              <div class="sub">握手上限：{{ handshakeText(t) }}</div>
            </td>
            <td data-label="来源">
              <span v-if="t.source === 'system'" class="badge">系统</span>
              <span v-else-if="t.source === 'platform'" class="badge platform">平台</span>
              <span v-else class="badge user">用户</span>
            </td>
            <td data-label="操作" class="row-actions">
              <template v-if="t.source === 'system'">
                <span class="muted">只读</span>
              </template>
              <template v-else-if="t.source === 'platform'">
                <span v-if="!t.orphan" class="muted">平台托管（只读）</span>
                <button v-else class="link danger" @click="remove(t)">解除引用并清理</button>
              </template>
              <template v-else>
                <button class="link" @click="openEdit(t)">编辑</button>
                <button class="link" @click="applyOne(t)">应用</button>
                <button class="link danger" @click="remove(t)">删除</button>
              </template>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else class="empty">
        <p>当前协议还没有隧道。出站隧道会在保存时自动生成独立密钥。</p>
        <button class="cta" @click="openCreate">＋ 新建第一个 {{ TYPE_LABEL[protocol] }} 隧道</button>
      </div>
    </section>

    <AppModal :open="formOpen" :title="isEdit ? '编辑隧道' : '新建隧道'" :width="680" @close="formOpen = false">
      <form class="app-form" novalidate @submit.prevent="submit">
        <div class="grid2">
          <AppField label="名称" required>
            <input v-model="form.name" maxlength="64" placeholder="例如 日本出口" />
          </AppField>
          <AppField label="类型">
            <input :value="TYPE_LABEL[protocol]" disabled />
          </AppField>
          <AppField label="接口名（可选）">
            <input v-model="form.if_name" :disabled="isEdit" maxlength="15" placeholder="留空自动分配，如 gfcab12cd34" />
          </AppField>
          <AppField label="监听端口（可选）">
            <input v-model.number="form.listen_port" type="number" min="0" max="65535" placeholder="0 = 随机" />
          </AppField>
        </div>

        <AppField label="接口地址（每行一个 CIDR）" required>
          <textarea v-model="form.addressesText" rows="2" placeholder="10.99.0.1/24" />
        </AppField>

        <AppField label="本端私钥（可选）">
          <div class="key-row">
            <input v-model="form.private_key" type="password" autocomplete="new-password" placeholder="留空自动生成；编辑时留空保持原私钥" />
            <button type="button" class="mini" :disabled="keyBusy" @click="generateKey">
              {{ keyBusy ? '生成中…' : (generatedPublicKey ? '重新生成密钥' : '生成密钥对') }}
            </button>
            <button v-if="generatedPublicKey" type="button" class="mini" @click="copyText(generatedPublicKey)">复制公钥</button>
          </div>
          <div v-if="generatedPublicKey" class="key-hint mono">本端公钥：{{ generatedPublicKey }}</div>
          <div class="key-hint">
            每条出站隧道使用独立密钥；重新生成只影响当前隧道，但需同步更新对端，否则当前隧道握手中断。
          </div>
        </AppField>

        <div class="section-title">
          <span>Peers</span>
          <button type="button" class="mini" @click="addPeer">＋ 添加 Peer</button>
        </div>
        <div v-for="(p, i) in form.peers" :key="i" class="peer-card">
          <div class="peer-head">
            <strong>Peer #{{ i + 1 }}</strong>
            <button v-if="form.peers.length > 1" type="button" class="mini danger" @click="removePeer(i)">移除</button>
          </div>
          <AppField label="公钥" required>
            <input v-model="p.public_key" placeholder="对端 WireGuard/AmneziaWG 公钥" />
          </AppField>
          <div class="grid2">
            <AppField label="端点地址">
              <input v-model="p.endpoint_host" placeholder="vpn.example.com 或 1.2.3.4" />
            </AppField>
            <AppField label="端点端口">
              <input v-model.number="p.endpoint_port" type="number" min="0" max="65535" placeholder="51820" />
            </AppField>
          </div>
          <div class="grid2">
            <AppField label="AllowedIPs">
              <input v-model="p.allowed_ips" placeholder="0.0.0.0/0" />
            </AppField>
            <AppField label="Keepalive（秒）">
              <input v-model.number="p.persistent_keepalive" type="number" min="0" max="65535" placeholder="25" />
            </AppField>
          </div>
        </div>

        <template v-if="form.type === 'amneziawg'">
          <div class="section-title"><span>AmneziaWG 混淆参数（可选）</span></div>
          <div class="grid4">
            <AppField label="Jc"><input v-model.number="form.awg.jc" type="number" min="0" /></AppField>
            <AppField label="Jmin"><input v-model.number="form.awg.jmin" type="number" min="0" /></AppField>
            <AppField label="Jmax"><input v-model.number="form.awg.jmax" type="number" min="0" /></AppField>
            <AppField label="S1"><input v-model.number="form.awg.s1" type="number" min="0" /></AppField>
            <AppField label="S2"><input v-model.number="form.awg.s2" type="number" min="0" /></AppField>
            <AppField label="H1"><input v-model="form.awg.h1" /></AppField>
            <AppField label="H2"><input v-model="form.awg.h2" /></AppField>
            <AppField label="H3"><input v-model="form.awg.h3" /></AppField>
            <AppField label="H4"><input v-model="form.awg.h4" /></AppField>
          </div>
        </template>

        <AppField label="备注（可选）">
          <input v-model="form.description" />
        </AppField>

        <label class="check">
          <input v-model="form.enabled" type="checkbox" />
          启用（apply 时自动 ifup 并下发 ip rule / 路由）
        </label>

        <p v-if="formError" class="form-error">{{ formError }}</p>

        <div class="app-form-actions">
          <AppButton variant="ghost" :disabled="busy" @click="formOpen = false">取消</AppButton>
          <AppButton type="submit" :loading="busy">{{ busy ? '保存中…' : '保存' }}</AppButton>
        </div>
      </form>
    </AppModal>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; max-width: 760px; line-height: 1.6; }
.head-actions { display: flex; gap: 8px; align-items: center; }
.ghost, .primary { border-radius: 6px; padding: 7px 12px; cursor: pointer; border: 1px solid var(--border); }
.ghost { background: var(--panel); color: var(--text); }
.primary { background: var(--brand); border-color: var(--brand); color: #fff; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 9px 12px; text-align: left; border-bottom: 1px solid var(--border); vertical-align: top; }
th { font-size: 11px; color: var(--muted); background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.sub { font-size: 11px; color: var(--muted); margin-top: 2px; }
.kind { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--brand-soft); color: var(--brand); }
.kind.system { background: color-mix(in srgb, var(--warn) 14%, transparent); color: var(--warn); }
.badge { font-size: 10px; padding: 2px 8px; border-radius: 999px; background: color-mix(in srgb, var(--warn) 12%, transparent); color: var(--warn); }
.badge.user { background: var(--brand-soft); color: var(--brand); }
.badge.platform { background: color-mix(in srgb, #7c5cff 14%, transparent); color: #7c5cff; }
.badge.danger { background: color-mix(in srgb, var(--danger) 14%, transparent); color: var(--danger); margin-left: 6px; }
.dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 4px; }
.dot.up { background: var(--ok); }
.dot.down { background: var(--danger); }
.row-actions { display: flex; gap: 10px; flex-wrap: wrap; }
.link { border: 0; background: transparent; color: var(--brand); cursor: pointer; padding: 0; }
.link.danger { color: var(--danger); }
.muted { color: var(--muted); font-size: 12px; }
.empty { padding: 24px 18px; text-align: center; color: var(--muted); display: grid; gap: 10px; justify-items: center; }
.empty p { margin: 0; max-width: 520px; line-height: 1.6; }
.cta { border: 1px dashed var(--brand); background: transparent; color: var(--brand); border-radius: 6px; padding: 7px 14px; cursor: pointer; }
.error { color: var(--danger); }
.grid2 { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.grid4 { display: grid; grid-template-columns: repeat(3, 1fr); gap: 10px; }
.section-title { display: flex; justify-content: space-between; align-items: center; font-weight: 600; font-size: 13px; margin: 6px 0; }
.mini { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 4px 10px; font-size: 12px; cursor: pointer; }
.mini.danger { color: var(--danger); }
.peer-card { border: 1px solid var(--border); border-radius: 8px; padding: 10px; margin-bottom: 10px; display: grid; gap: 8px; }
.peer-head { display: flex; justify-content: space-between; align-items: center; }
.check { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text); }
.check input { width: auto; }
.form-error { color: var(--danger); font-size: 13px; }
.key-row { display: flex; gap: 8px; align-items: center; }
.key-row input { flex: 1; }
.key-hint { font-size: 11px; color: var(--muted); margin-top: 4px; word-break: break-all; }
.small { font-size: 11px; }

@media (max-width: 768px) {
  .grid2, .grid4 { grid-template-columns: 1fr; }
  table.stack thead { display: none; }
  table.stack, table.stack tbody, table.stack tr, table.stack td { display: block; width: 100%; }
  table.stack tr { border-bottom: 1px solid var(--border); }
  table.stack td { border: 0; display: flex; justify-content: space-between; gap: 12px; }
  table.stack td::before { content: attr(data-label); color: var(--muted); font-size: 12px; }
}
</style>
