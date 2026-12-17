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

type FileDiff = {
  key: string
  changed: boolean
  current_exists: boolean
  current_sha?: string
  new_sha?: string
  current_preview?: string
  new_preview?: string
}
type PreviewResult = {
  schema?: number
  device?: string
  version?: string
  created_at?: string
  includes_secrets?: boolean
  changes?: FileDiff[]
  changed_count?: number
  total?: number
  skipped?: string[]
  reboot_required?: boolean
  restart_required?: boolean
}

const includeSecrets = ref(false)
const exporting = ref(false)
const importing = ref(false)
const previewing = ref(false)
const error = ref('')
const notice = ref('')
const file = ref<File | null>(null)
const result = ref<ImportResult | null>(null)
const preview = ref<PreviewResult | null>(null)
const expanded = ref<Record<string, boolean>>({})

function toggleExpand(key: string) {
  expanded.value = { ...expanded.value, [key]: !expanded.value[key] }
}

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
  preview.value = null
  expanded.value = {}
  error.value = ''
}

async function doPreview() {
  if (!file.value) return
  previewing.value = true
  error.value = ''
  notice.value = ''
  try {
    const res = await maintenanceApi.previewConfig(file.value)
    if (!res.ok) {
      error.value = res.error?.message ?? '预览失败'
      preview.value = null
      return
    }
    preview.value = res.data as PreviewResult
  } catch (err) {
    error.value = String(err)
    preview.value = null
  } finally {
    previewing.value = false
  }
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
      <p class="warn">恢复会覆盖当前功能配置。网络 / DHCP / 防火墙或 gfc.env 变更需要重启设备或服务后完全生效。建议先「预览差异」确认变更范围再恢复。</p>
      <div class="btn-row">
        <button class="ghost" :disabled="previewing || !file" @click="doPreview">{{ previewing ? '预览中...' : '预览差异' }}</button>
        <button :disabled="importing || !file" @click="restore">{{ importing ? '恢复中...' : '开始恢复' }}</button>
      </div>
    </div>

    <div v-if="preview" class="card diff">
      <h3>导入预览（不写盘）</h3>
      <ul class="meta">
        <li>备份来源：{{ preview.device || '—' }}（schema {{ preview.schema }}，版本 {{ preview.version || '—' }}）</li>
        <li>将变更 <b>{{ preview.changed_count ?? 0 }}</b> / {{ preview.total ?? 0 }} 个文件</li>
        <li v-if="preview.skipped && preview.skipped.length">已跳过：{{ preview.skipped.join('、') }}</li>
        <li v-if="preview.reboot_required" class="warn">含网络 / DHCP / 防火墙变更，恢复后建议重启设备。</li>
        <li v-if="preview.restart_required" class="warn">含 gfc.env 变更，恢复后需重启 gfc-api 服务。</li>
      </ul>
      <table class="diff-table">
        <thead>
          <tr><th>文件</th><th>状态</th><th>操作</th></tr>
        </thead>
        <tbody>
          <template v-for="d in preview.changes" :key="d.key">
            <tr :class="{ changed: d.changed }">
              <td class="key">{{ d.key }}</td>
              <td>
                <span :class="['badge', d.changed ? 'bad' : 'ok']">
                  {{ d.changed ? (d.current_exists ? '将变更' : '将新增') : '无变化' }}
                </span>
              </td>
              <td><button class="link" @click="toggleExpand(d.key)">{{ expanded[d.key] ? '收起' : '查看' }}</button></td>
            </tr>
            <tr v-if="expanded[d.key]" class="expand-row">
              <td colspan="3">
                <div class="diff-panes">
                  <div>
                    <p class="pane-title">当前{{ d.current_exists ? '' : '（不存在）' }}</p>
                    <pre>{{ d.current_preview || '（空）' }}</pre>
                  </div>
                  <div>
                    <p class="pane-title">导入后</p>
                    <pre>{{ d.new_preview || '（空）' }}</pre>
                  </div>
                </div>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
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
.btn-row { display: flex; gap: 8px; flex-wrap: wrap; }
button.ghost { background: transparent; color: var(--brand); border: 1px solid var(--brand); }
button.link { background: transparent; color: var(--brand); border: 0; padding: 2px 6px; font-size: 12px; justify-self: end; }
.diff .meta { margin: 0; padding-left: 18px; font-size: 12px; color: var(--muted); display: grid; gap: 3px; }
.diff-table { width: 100%; border-collapse: collapse; font-size: 12px; }
.diff-table th, .diff-table td { text-align: left; padding: 6px 8px; border-bottom: 1px solid var(--border); vertical-align: top; }
.diff-table th { color: var(--muted); font-weight: 500; }
.diff-table tr.changed .key { font-weight: 600; }
.diff-table .key { font-family: ui-monospace, monospace; word-break: break-all; }
.expand-row td { background: var(--panel); }
.diff-panes { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.pane-title { margin: 0 0 4px; font-size: 11px; color: var(--muted); }
.diff-panes pre { margin: 0; max-height: 240px; overflow: auto; white-space: pre-wrap; word-break: break-all; background: #0f172a; color: #e2e8f0; padding: 8px; border-radius: 6px; font-size: 11px; }
</style>
