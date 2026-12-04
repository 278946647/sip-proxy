<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { vpnApi } from '@/api/vpn'
import { asArray, asRecord, textValue } from '@/utils/data'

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

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await vpnApi.services()
    if (!res.ok) throw new Error('请求失败')
    services.value = asArray(res.data.services).map((it) => {
      const r = asRecord(it)
      return {
        key: textValue(r.key),
        name: textValue(r.name),
        category: textValue(r.category),
        interface: textValue(r.interface),
        running: Boolean(r.running),
        present: Boolean(r.present),
        configured: Boolean(r.configured),
        detail: textValue(r.detail),
      }
    })
  } catch (e: any) {
    error.value = e?.message || String(e)
  } finally {
    loading.value = false
  }
}

const categoryLabel: Record<string, string> = {
  server: '服务端',
  client: '客户端',
  core: '核心',
}

function fieldsFor(category: string): { label: string; placeholder: string }[] {
  if (category === 'server') {
    return [
      { label: '监听端口', placeholder: '例如 51820' },
      { label: '地址段', placeholder: '例如 10.7.0.0/24' },
      { label: '密钥 / 证书', placeholder: '待开放' },
    ]
  }
  if (category === 'client') {
    return [
      { label: '服务端地址', placeholder: '例如 vpn.example.com' },
      { label: '端口', placeholder: '例如 1194' },
      { label: '证书 / 密钥', placeholder: '待开放' },
    ]
  }
  return [
    { label: '出站类型', placeholder: 'VLESS / REALITY' },
    { label: '节点地址', placeholder: '待开放' },
  ]
}

const runningCount = computed(() => services.value.filter((s) => s.running).length)

onMounted(load)
</script>

<template>
  <div class="vpn-page">
    <div class="page-head">
      <div>
        <h2>虚拟专网</h2>
        <p class="sub">盒子侧 VPN 服务运行态总览（骨架页：状态为实时只读，配置写入即将开放）</p>
      </div>
      <div class="head-actions">
        <span class="stat">{{ runningCount }}/{{ services.length }} 运行中</span>
        <button class="btn" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
      </div>
    </div>

    <div v-if="error" class="banner error">加载失败：{{ error }}</div>

    <div class="cards">
      <div v-for="s in services" :key="s.key" class="card" :class="{ running: s.running }">
        <div class="card-head">
          <div class="title">
            <span>{{ s.name }}</span>
            <span class="badge cat">{{ categoryLabel[s.category] || s.category }}</span>
          </div>
          <span class="badge" :class="s.running ? 'ok' : 'idle'">{{ s.running ? '运行中' : '未运行' }}</span>
        </div>
        <dl class="meta">
          <dt>接口</dt><dd>{{ s.interface || '-' }}</dd>
          <dt>状态</dt><dd>{{ s.detail || '-' }}</dd>
          <dt>配置</dt><dd>{{ s.configured ? '已发现配置文件' : '未配置' }}</dd>
        </dl>
        <div class="form-placeholder">
          <div class="form-title">配置（开发中）</div>
          <div class="fields">
            <label v-for="f in fieldsFor(s.category)" :key="f.label" class="field">
              <span>{{ f.label }}</span>
              <input type="text" :placeholder="f.placeholder" disabled />
            </label>
          </div>
          <button class="btn primary" disabled>保存配置</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.vpn-page { padding: 18px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; margin-bottom: 16px; }
.page-head h2 { margin: 0; font-size: 18px; }
.sub { margin: 4px 0 0; color: #64748b; font-size: 13px; }
.head-actions { display: flex; align-items: center; gap: 10px; }
.stat { font-size: 13px; color: #475569; }
.btn { border: 1px solid #cbd5e1; background: #fff; color: #334155; border-radius: 5px; padding: 6px 12px; font-size: 13px; cursor: pointer; }
.btn:disabled { opacity: .55; cursor: not-allowed; }
.btn.primary { background: #1d4ed8; border-color: #1d4ed8; color: #fff; }
.banner { padding: 8px 12px; border-radius: 5px; margin-bottom: 12px; font-size: 13px; }
.banner.error { background: #fef2f2; color: #b91c1c; border: 1px solid #fecaca; }
.cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 14px; }
.card { background: #fff; border: 1px solid #e2e8f0; border-radius: 8px; padding: 14px; box-shadow: 0 1px 2px rgba(15,23,42,.04); }
.card.running { border-left: 3px solid #16a34a; }
.card-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 10px; }
.card-head .title { font-weight: 600; font-size: 14px; color: #0f172a; display: flex; align-items: center; gap: 8px; }
.badge { font-size: 11px; padding: 2px 8px; border-radius: 999px; font-weight: 600; }
.badge.cat { background: #e0e7ff; color: #4338ca; }
.badge.ok { background: #dcfce7; color: #166534; }
.badge.idle { background: #f1f5f9; color: #64748b; }
.meta { display: grid; grid-template-columns: auto 1fr; gap: 4px 10px; margin: 0 0 12px; font-size: 12px; }
.meta dt { color: #64748b; }
.meta dd { margin: 0; color: #0f172a; word-break: break-all; }
.form-placeholder { border-top: 1px dashed #cbd5e1; padding-top: 10px; opacity: .85; }
.form-title { font-size: 12px; color: #475569; margin-bottom: 8px; }
.fields { display: flex; flex-direction: column; gap: 8px; margin-bottom: 10px; }
.field { display: flex; flex-direction: column; gap: 3px; font-size: 12px; color: #475569; }
.field input { padding: 5px 8px; border: 1px solid #cbd5e1; border-radius: 4px; font-size: 12px; background: #f8fafc; color: #94a3b8; }
</style>
