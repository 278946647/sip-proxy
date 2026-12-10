﻿<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { policyRoutingApi } from '@/api/policy-routing'
import type { GeoIPCountry } from '@/api/types/policy-routing'

const loading = ref(false)
const syncing = ref('')
const message = ref('')
const error = ref('')
const countries = ref<GeoIPCountry[]>([])
const geoipDir = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await policyRoutingApi.geoipList()
    countries.value = res.data?.countries ?? []
    geoipDir.value = res.data?.dir ?? ''
  } catch (err) {
    error.value = String(err)
  }
  loading.value = false
}

async function syncCountries(list: string[]) {
  syncing.value = list.length === 1 ? list[0] : 'all'
  message.value = ''
  error.value = ''
  try {
    const res = await policyRoutingApi.geoipSync(list)
    const payload = res.data
    countries.value = payload?.countries ?? countries.value
    const updated = payload?.updated ?? []
    const errs = payload?.errors ?? []
    const parts: string[] = []
    parts.push(updated.length ? `已更新：${updated.join(', ')}` : '无变化')
    if (errs.length) parts.push(`失败：${errs.join('; ')}`)
    message.value = parts.join('；')
    if (errs.length) error.value = errs.join('; ')
  } catch (err) {
    error.value = String(err)
  } finally {
    syncing.value = ''
  }
}

function syncOne(cc: string) {
  return syncCountries([cc])
}

// 同步所有被 geoip 组引用的国家（后端按组解析）
function syncAll() {
  return syncCountries([])
}

onMounted(load)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>GeoIP 国家库</h2>
        <p>国家对象在策略路由 apply 时按国家物化为 CIDR 写入 nft 集合。数据面已切换为 nft-only，sing-box 不再承载 geosite/geoip 分流。</p>
      </div>
      <div class="actions">
        <button :disabled="loading" @click="load">刷新</button>
      </div>
    </header>

    <p v-if="message" class="message">{{ message }}</p>
    <p v-if="error" class="error">{{ error }}</p>

    <div class="country-wrap">
      <div class="country-head">
        <span class="mini-hint">缓存目录：{{ geoipDir || '-' }}</span>
        <button class="primary" :disabled="syncing !== ''" @click="syncAll">
          {{ syncing === 'all' ? '同步中...' : '同步全部（按 geoip 组）' }}
        </button>
      </div>
      <table class="tbl">
        <thead>
          <tr><th>国家码</th><th>CIDR 条数（合并后）</th><th>大小</th><th>更新时间</th><th>状态</th><th style="width:110px">操作</th></tr>
        </thead>
        <tbody>
          <tr v-for="c in countries" :key="c.country">
            <td class="mono">{{ c.country }}</td>
            <td class="mono">{{ c.count }}</td>
            <td class="mono">{{ Math.round(c.bytes / 1024) }} KB</td>
            <td class="mono">{{ c.updated_at ? c.updated_at.replace('T', ' ').slice(0, 19) : '-' }}</td>
            <td>
              <span class="badge" :class="c.cached ? 'ok' : 'warn'">{{ c.cached ? '已缓存' : '缺失' }}</span>
            </td>
            <td>
              <button class="link" :disabled="syncing !== ''" @click="syncOne(c.country)">
                {{ syncing === c.country ? '同步中...' : '同步' }}
              </button>
            </td>
          </tr>
          <tr v-if="countries.length === 0">
            <td colspan="6" class="empty">暂无缓存。在「对象管理」新建国家对象并加入目的地址组后，点「同步全部」或 apply 时自动按需下载。</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; font-size: 12px; color: #64748b; max-width: 640px; }
.actions { display: flex; gap: 8px; }
button { border: 0; border-radius: 8px; padding: 8px 12px; color: #1e293b; background: #e2e8f0; cursor: pointer; font-size: 13px; }
button.primary { color: #fff; background: #2563eb; }
button:disabled { opacity: .55; cursor: not-allowed; }
.tabs { display: flex; gap: 4px; border-bottom: 1px solid #e2e8f0; }
.tabs button { background: none; border-radius: 6px 6px 0 0; padding: 8px 14px; color: #475569; }
.tabs button.active { color: #2563eb; border-bottom: 2px solid #2563eb; background: #f8fafc; }
.message { color: #15803d; }
.error { color: #b91c1c; }
.country-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.mini-hint { font-size: 12px; color: #94a3b8; }
.tbl { width: 100%; border-collapse: collapse; font-size: 13px; }
.tbl th, .tbl td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #eef2f7; }
.tbl th { color: #64748b; font-weight: 600; font-size: 12px; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.badge { font-size: 11px; padding: 1px 8px; border-radius: 9px; }
.badge.ok { background: #dcfce7; color: #166534; }
.badge.warn { background: #fef3c7; color: #92400e; }
.link { background: none; color: #2563eb; padding: 2px 4px; }
.empty { text-align: center; color: #94a3b8; padding: 20px; }
</style>
