<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { vpnApi, type VpnLocalKey } from '@/api/vpn'
import { policyRoutingApi } from '@/api/policy-routing'
import type { PRTunnel } from '@/api/types/policy-routing'
import { errorMessage } from '@/utils/errors'

interface VpnService {
  key: string
  name: string
  category: string
  interface: string
  running: boolean
  present: boolean
  configured: boolean
  detail: string
}

const loading = ref(false)
const error = ref('')
const services = ref<VpnService[]>([])
const tunnels = ref<PRTunnel[]>([])
const localKeys = ref<VpnLocalKey[]>([])

const TYPE_LABEL: Record<string, string> = {
  wireguard: 'WireGuard',
  amneziawg: 'AmneziaWG',
  system: '系统',
}

const categoryLabel: Record<string, string> = {
  server: '服务端',
  client: '客户端',
  core: '核心',
}

const runningCount = computed(() => services.value.filter((s) => s.running).length)
const upCount = computed(() => tunnels.value.filter((t) => t.status?.link_up).length)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [sv, tn, lk] = await Promise.all([
      vpnApi.services(),
      policyRoutingApi.tunnels(),
      vpnApi.localKeys(),
    ])
    if (sv.ok) {
      const raw = (sv.data.services ?? []) as Array<Record<string, unknown>>
      services.value = raw.map((r) => ({
        key: String(r.key ?? ''),
        name: String(r.name ?? ''),
        category: String(r.category ?? ''),
        interface: String(r.interface ?? ''),
        running: Boolean(r.running),
        present: Boolean(r.present),
        configured: Boolean(r.configured),
        detail: String(r.detail ?? ''),
      }))
    } else {
      error.value = sv.error?.message ?? '读取 VPN 服务失败'
    }
    if (tn.ok) tunnels.value = tn.data.tunnels ?? []
    if (lk.ok) localKeys.value = lk.data.keys ?? []
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

async function copyText(text: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    // 复制失败时保持静默，用户可手动选择
  }
}

onMounted(load)
</script>

<template>
  <section class="vpn-page">
    <header class="page-head">
      <div>
        <h2>VPN 服务</h2>
        <p>虚拟专网总览：服务运行态、所有隧道状态和本机公钥。隧道增删改请进入对应协议菜单。</p>
      </div>
      <div class="head-actions">
        <span class="stat">{{ runningCount }}/{{ services.length }} 服务运行中 · {{ upCount }}/{{ tunnels.length }} 隧道 UP</span>
        <button class="btn" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
      </div>
    </header>

    <p v-if="error" class="banner error">加载失败：{{ error }}</p>

    <section class="panel">
      <div class="panel-head">
        <h3>服务运行态</h3>
        <span class="muted">只读探测</span>
      </div>
      <table v-if="services.length">
        <thead>
          <tr>
            <th>服务</th>
            <th>类别</th>
            <th>接口</th>
            <th>状态</th>
            <th>配置</th>
            <th>详情</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="s in services" :key="s.key">
            <td>{{ s.name }}</td>
            <td>{{ categoryLabel[s.category] || s.category }}</td>
            <td class="mono">{{ s.interface || '—' }}</td>
            <td><span class="badge" :class="s.running ? 'ok' : 'idle'">{{ s.running ? '运行中' : '未运行' }}</span></td>
            <td>{{ s.configured ? '已配置' : '未配置' }}</td>
            <td class="small">{{ s.detail || '—' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">未发现 VPN 服务。</p>
    </section>

    <section class="panel">
      <div class="panel-head">
        <h3>隧道汇总</h3>
        <span class="muted">系统 + 用户出站</span>
      </div>
      <table v-if="tunnels.length">
        <thead>
          <tr>
            <th>名称</th>
            <th>类型</th>
            <th>接口</th>
            <th>mark / table / pref</th>
            <th>状态</th>
            <th>来源</th>
            <th>本端公钥</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="t in tunnels" :key="t.id">
            <td>{{ t.name }}</td>
            <td><span class="badge type">{{ TYPE_LABEL[t.type] || t.type }}</span></td>
            <td class="mono">{{ t.if_name }}</td>
            <td class="mono">{{ t.mark }} / {{ t.table }} / {{ t.pref }}</td>
            <td>
              <span class="dot" :class="t.status?.link_up ? 'up' : 'down'"></span>
              {{ t.status?.link_up ? 'UP' : 'DOWN' }}
            </td>
            <td>{{ t.source === 'system' ? '系统' : t.source === 'platform' ? '平台' : '用户' }}</td>
            <td class="mono small">
              <template v-if="t.public_key">
                {{ t.public_key.slice(0, 14) }}…
                <button class="link" @click="copyText(t.public_key)">复制</button>
              </template>
              <span v-else class="muted">不可读</span>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">还没有隧道。</p>
    </section>

    <section class="panel">
      <div class="panel-head">
        <h3>本机密钥</h3>
        <span class="muted">仅展示公钥，私钥不会回显</span>
      </div>
      <table v-if="localKeys.length">
        <thead>
          <tr>
            <th>角色</th>
            <th>名称</th>
            <th>接口</th>
            <th>公钥</th>
            <th>指纹</th>
            <th>被策略引用</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="k in localKeys" :key="k.role + '-' + k.interface">
            <td>{{ k.role === 'system' ? '系统出口' : '出站隧道' }}</td>
            <td>{{ k.tunnel_name }}</td>
            <td class="mono">{{ k.interface }}</td>
            <td class="mono small">
              <template v-if="k.public_key">
                {{ k.public_key }}
                <button class="link" @click="copyText(k.public_key)">复制</button>
              </template>
              <span v-else class="muted">不可读</span>
            </td>
            <td class="mono small">{{ k.fingerprint || '—' }}</td>
            <td>{{ k.ref_count }} 条</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">暂无可展示的本机密钥。</p>
    </section>
  </section>
</template>

<style scoped>
.vpn-page { display: grid; gap: 12px; padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; line-height: 1.6; }
.head-actions { display: flex; align-items: center; gap: 10px; }
.stat { font-size: 12px; color: var(--muted); }
.btn { border: 1px solid var(--border); background: var(--panel); color: var(--text); border-radius: 6px; padding: 7px 12px; cursor: pointer; }
.btn:disabled { opacity: .55; cursor: not-allowed; }
.banner.error { border: 1px solid color-mix(in srgb, var(--danger) 35%, transparent); background: color-mix(in srgb, var(--danger) 8%, transparent); color: var(--danger); border-radius: 6px; padding: 8px 12px; font-size: 13px; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 10px 12px; border-bottom: 1px solid var(--border); }
.panel-head h3 { margin: 0; font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px 12px; text-align: left; border-bottom: 1px solid var(--border); font-size: 12px; vertical-align: top; }
th { font-size: 11px; color: var(--muted); background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 11px; }
.muted { color: var(--muted); font-size: 11px; }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; }
.badge.ok { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.badge.idle { background: color-mix(in srgb, var(--text) 8%, transparent); color: var(--muted); }
.badge.type { background: var(--brand-soft); color: var(--brand); }
.dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 4px; }
.dot.up { background: var(--ok); }
.dot.down { background: var(--danger); }
.link { border: 0; background: transparent; color: var(--brand); cursor: pointer; padding: 0 2px; font-size: 11px; }
.empty { margin: 0; padding: 16px 12px; text-align: center; color: var(--muted); font-size: 13px; }
</style>
