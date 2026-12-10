<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { policyRoutingApi } from '@/api/policy-routing'
import type { ObjectType, PRObject } from '@/api/types/policy-routing'
import { countryLabel, countryOptions } from '@/utils/countries'
import { errorMessage } from '@/utils/errors'
import { isCIDR, isFQDN, isIPv4, ipToInt } from '@/utils/validate'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import AppField from '@/components/common/AppField.vue'

const props = defineProps<{
  open: boolean
  model?: PRObject | null
  existing?: PRObject[]
}>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const busy = ref(false)
const error = ref('')
const fieldErrors = reactive<Record<string, string>>({})
const countrySearch = ref('')

const form = reactive({
  name: '',
  type: 'subnet' as ObjectType,
  description: '',
  cidr: '',
  startIp: '',
  endIp: '',
  domain: '',
  country: '',
})

const countries = countryOptions()
const filteredCountries = computed(() => {
  const kw = countrySearch.value.trim().toLowerCase()
  if (!kw) return countries
  return countries.filter(
    (c) => c.code.includes(kw) || c.name.toLowerCase().includes(kw) || c.code.toUpperCase().includes(kw),
  )
})

watch(
  () => props.open,
  (open) => {
    if (!open) return
    error.value = ''
    countrySearch.value = ''
    Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
    const m = props.model
    form.name = m?.name ?? ''
    form.type = (m?.type as ObjectType) || 'subnet'
    form.description = m?.description ?? ''
    form.cidr = ''
    form.startIp = ''
    form.endIp = ''
    form.domain = ''
    form.country = ''
    const v = m?.value ?? ''
    switch (m?.type) {
      case 'subnet':
        form.cidr = v
        break
      case 'range': {
        const [s, e] = v.split('-')
        form.startIp = s ?? ''
        form.endIp = e ?? ''
        break
      }
      case 'fqdn':
        form.domain = v
        break
      case 'country':
        form.country = v.toLowerCase()
        break
    }
  },
)

function value(): string {
  switch (form.type) {
    case 'subnet':
      return form.cidr.trim()
    case 'range':
      return `${form.startIp.trim()}-${form.endIp.trim()}`
    case 'fqdn':
      return form.domain.trim()
    case 'country':
      return form.country.trim().toLowerCase()
    default:
      return ''
  }
}

function validate(): boolean {
  Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
  const name = form.name.trim()
  if (!name) fieldErrors.name = '名称必填'
  else {
    const dup = (props.existing ?? []).find(
      (o) => o.name.toLowerCase() === name.toLowerCase() && o.id !== props.model?.id,
    )
    if (dup) fieldErrors.name = `名称「${name}」已存在`
  }
  switch (form.type) {
    case 'subnet':
      if (!form.cidr.trim()) fieldErrors.value = '请填写 CIDR'
      else if (!isCIDR(form.cidr)) fieldErrors.value = '格式无效，示例 114.114.114.0/24'
      break
    case 'range': {
      const s = form.startIp.trim()
      const e = form.endIp.trim()
      if (!isIPv4(s)) fieldErrors.value = '起始 IP 无效'
      else if (!isIPv4(e)) fieldErrors.value = '结束 IP 无效'
      else if (ipToInt(s) > ipToInt(e)) fieldErrors.value = '结束 IP 不能小于起始 IP'
      break
    }
    case 'fqdn':
      if (!form.domain.trim()) fieldErrors.value = '请填写域名'
      else if (!isFQDN(form.domain)) fieldErrors.value = '域名无效，仅允许字母数字与连字符（可含最左一层 *）'
      break
    case 'country':
      if (!form.country.trim()) fieldErrors.value = '请选择国家/地区'
      break
  }
  return Object.keys(fieldErrors).length === 0
}

async function submit() {
  error.value = ''
  if (!validate()) return
  busy.value = true
  const payload: Partial<PRObject> = {
    name: form.name.trim(),
    type: form.type,
    value: value(),
    description: form.description.trim(),
  }
  try {
    const res = props.model?.id
      ? await policyRoutingApi.updateObject(props.model.id, payload)
      : await policyRoutingApi.createObject(payload)
    if (!res.ok) {
      error.value = res.error?.message ?? '保存失败'
      return
    }
    emit('saved')
    emit('close')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AppModal
    :open="open"
    :title="model?.id ? '编辑对象' : '新建对象'"
    :width="560"
    @close="emit('close')"
  >
    <form class="app-form" novalidate @submit.prevent="submit">
      <AppField label="名称" required :error="fieldErrors.name">
        <input v-model="form.name" maxlength="64" placeholder="例如 办公网段 / 日本 IP" />
      </AppField>

      <AppField label="类型">
        <select v-model="form.type">
          <option value="subnet">网段 (CIDR)</option>
          <option value="range">IP 范围</option>
          <option value="fqdn">域名 (FQDN)</option>
          <option value="country">国家/地区 (GeoIP)</option>
        </select>
      </AppField>

      <AppField v-if="form.type === 'subnet'" label="CIDR" :error="fieldErrors.value">
        <input v-model="form.cidr" placeholder="114.114.114.0/24" />
      </AppField>
      <template v-else-if="form.type === 'range'">
        <AppField label="起始 IP / 结束 IP" :error="fieldErrors.value">
          <div class="range-row">
            <input v-model="form.startIp" placeholder="10.0.0.1" />
            <span>—</span>
            <input v-model="form.endIp" placeholder="10.0.0.254" />
          </div>
        </AppField>
      </template>
      <AppField v-else-if="form.type === 'fqdn'" label="域名" :error="fieldErrors.value">
        <input v-model="form.domain" placeholder="example.com 或 *.example.com" />
      </AppField>
      <AppField v-else label="国家/地区" :error="fieldErrors.value">
        <div v-if="form.country" class="picked-country">
          {{ countryLabel(form.country) }}
          <button type="button" class="chip-x" aria-label="清除" @click="form.country = ''">×</button>
        </div>
        <input v-model="countrySearch" type="search" placeholder="搜索国家名或代码，如 日本 / JP" />
        <div class="country-list">
          <button
            v-for="c in filteredCountries"
            :key="c.code"
            type="button"
            class="country-item"
            :class="{ active: form.country === c.code }"
            @click="form.country = c.code"
          >
            <span>{{ c.flag }} {{ c.name }}</span>
            <small>{{ c.code.toUpperCase() }}</small>
          </button>
        </div>
      </AppField>

      <AppField label="备注（可选）">
        <input v-model="form.description" />
      </AppField>

      <p v-if="error" class="form-error">{{ error }}</p>

      <div class="app-form-actions">
        <AppButton variant="ghost" :disabled="busy" @click="emit('close')">取消</AppButton>
        <AppButton type="submit" :loading="busy">{{ busy ? '保存中…' : '保存' }}</AppButton>
      </div>
    </form>
  </AppModal>
</template>

<style scoped>
.range-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.range-row input {
  flex: 1;
}

.picked-country {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  padding: 4px 10px;
  border-radius: 999px;
  background: var(--brand-soft);
  color: var(--brand);
  margin-bottom: 6px;
}

.chip-x {
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  font-size: 15px;
  line-height: 1;
  padding: 0;
}

.country-list {
  max-height: 200px;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: 6px;
  margin-top: 6px;
  padding: 4px;
  display: grid;
  gap: 2px;
}

.country-item {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  border: 0;
  background: transparent;
  color: var(--text);
  padding: 5px 8px;
  border-radius: 4px;
  font-size: 13px;
  cursor: pointer;
  text-align: left;
}

.country-item:hover,
.country-item.active {
  background: var(--brand-soft);
  color: var(--brand);
}

.country-item small {
  color: var(--muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
</style>
