<script setup lang="ts">
import { computed, ref } from 'vue'
import { maintenanceApi } from '@/api/maintenance'

type ReloadItem = { ok?: boolean; message?: string }
type ImportResult = {
  applied?: number
  skipped?: string[]
  includes_secrets?: boolean
  reboot_required?: boolean
  restart_required?: boolean
  reload?: Record<string, ReloadItem>
  auto_backup?: string
  auto_backup_error?: string
}

const includeSecrets = ref(false)
const exporting = ref(false)
const importing = ref(false)
const error = ref('')
const notice = ref('')
const file = ref<File | null>(null)
const result = ref<ImportResult | null>(null)

const fileLabel = computed(() => {
  if (!file.value) return '未选择文件'
  const kb = file.value.size / 1024
  const size = kb >= 1024 ? `${(kb / 1024).toFixed(1)} MB` : `${kb.toFixed(1)} KB`
  return `${file.value.name}（${size}）`
})

function stamp() {
  const d = new Date()
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}${p(d.getSeconds())}`
}

async function download() {
  exporting.value = true
  error.value = ''
  notice.value = ''
  try {
    const blob = await maintenanceApi.exportConfig(includeSecrets.value)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `gfc-config-${stamp()}.gfcbackup`
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(url)
    notice.value = includeSecrets.value
      ? '已导出（含敏感项），请妥善保管文件。'
      : '已导出（不含敏感项）。'
  } catch (err) {
    error.value = String(err)
  } finally {
    exporting.value = false
  }
}

function pickFile(e: Event) {
  const input = e.target as HTMLInputElement
  file.value = input.files && input.files.length > 0 ? input.files[0] : null
  result.value = null
  error.value = ''
}

async function restore() {
  if (!file.value) return
  if (!window.confirm('恢复会覆盖当前设备的功能配置，导入前会自动备份当前配置。确定继续吗？')) return
  importing.value = true
  error.value = ''
  notice.value = ''
  result.value = null
  try {
    const res = await maintenanceApi.importConfig(file.value)
    if (!res.ok) {
      error.value = res.error?.message ?? '恢复失败'
      return
    }
    result.value = res.data as ImportResult
    notice.value = '配置已恢复。'
  } catch (err) {
    error.value = String(err)
  } finally {
    importing.value = false
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>备份与恢复</h2>
        <p>导出/导入单个 .gfcbackup 文件，包含分流策略、对象、隧道、网络等配置。导入前自动备份当前配置，并按路径白名单校验。</p>
      </div>
    </header>

    <div class="card">
      <h3>导出配置</h3>
      <label class="row"><input v-model="includeSecrets" type="checkbox" /> 包含敏感信息（JWT 密钥、管理密码、激活码、反连 SSH 密钥）</label>
      <p class="hint">默认不含敏感项，适合日常迁移或归档。勾选后会导出可恢复登录与激活身份的文件，请加密保存。</p>
      <button :disabled="exporting" @click="download">{{ exporting ? '导出中...' : '导出并下载' }}</button>
    </div>

    <div class="card">
      <h3>恢复配置</h3>
      <label class="file-pick">
        <span>选择备份文件</span>
        <input type="file" accept=".gfcbackup,application/json" @change="pickFile" />
      </label>
      <p class="hint">{{ fileLabel }}</p>
      <p class="warn">恢复会覆盖当前功能配置。网络 / DHCP / 防火墙或 gfc.env 变更需要重启设备或服务后完全生效。</p>
      <button :disabled="importing || !file" @click="restore">{{ importing ? '恢复中...' : '开始恢复' }}</button>
    </div>

    <p v-if="notice" class="notice">{{ notice }}</p>
    <p v-if="error" class="error">{{ error }}</p>

    <div v-if="result" class="card result">
      <h3>恢复结果</h3>
      <ul>
        <li>已写入：{{ result.applied ?? 0 }} 个文件</li>
        <li>敏感项：{{ result.includes_secrets ? '包含' : '不包含' }}</li>
        <li v-if="result.auto_backup">导入前自动备份：{{ result.auto_backup }}</li>
        <li v-if="result.auto_backup_error" class="error">自动备份失败：{{ result.auto_backup_error }}</li>
        <li v-if="result.reboot_required" class="warn">网络 / DHCP / 防火墙配置已变更，建议重启设备。</li>
        <li v-if="result.restart_required" class="warn">gfc.env 已变更，需重启 gfc-api 服务。</li>
        <li v-if="result.skipped && result.skipped.length">
          已跳过：{{ result.skipped.join('、') }}
        </li>
      </ul>
      <div v-if="result.reload" class="reload">
        <span v-for="(v, k) in result.reload" :key="k" :class="['badge', v.ok ? 'ok' : 'bad']">
          {{ k }}：{{ v.ok ? '已重载' : (v.message || '失败') }}
        </span>
      </div>
    </div>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; font-size: 12px; color: var(--muted); }
.card { border: 1px solid var(--border); border-radius: 10px; background: var(--panel); padding: 14px; display: grid; gap: 10px; }
.card h3 { margin: 0; font-size: 14px; }
.row { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.file-pick { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.hint { margin: 0; font-size: 12px; color: var(--muted); }
.warn { margin: 0; font-size: 12px; color: #b45309; }
.notice { margin: 0; font-size: 12px; color: #047857; }
.error { margin: 0; font-size: 12px; color: var(--danger); }
button { border: 0; border-radius: 8px; padding: 8px 12px; color: #fff; background: var(--brand); cursor: pointer; justify-self: start; }
button:disabled { opacity: .6; cursor: default; }
.result ul { margin: 0; padding-left: 18px; font-size: 13px; display: grid; gap: 4px; }
.reload { display: flex; gap: 6px; flex-wrap: wrap; }
.badge { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 11px; }
.badge.ok { background: #dcfce7; color: #15803d; }
.badge.bad { background: #fee2e2; color: #b91c1c; }
</style>
