<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { objectsApi } from '@/api/objects'
import type { AppEntry, AppKind } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'
import { dedupe, isCIDR, isFQDN, splitTokens } from '@/utils/validate'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import AppField from '@/components/common/AppField.vue'

const props = defineProps<{
  open: boolean
  model?: AppEntry | null
  existing?: AppEntry[]
}>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const busy = ref(false)
const error = ref('')
const fieldErrors = reactive<Record<string, string>>({})

const form = reactive({
  name: '',
  desc: '',
  kind: 'proxy' as AppKind,
  category: '',
  domains: '',
  subnets: '',
})

watch(
  () => props.open,
  (open) => {
    if (!open) return
    error.value = ''
    Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
    const m = props.model
    form.name = m?.name ?? ''
    form.desc = m?.desc ?? ''
    form.kind = m?.kind ?? 'proxy'
    form.category = m?.category ?? ''
    form.domains = (m?.domains ?? []).join('\n')
    form.subnets = (m?.subnets ?? []).join('\n')
  },
)

// 批量粘贴解析（C11）：切分 → 去重 → 区分合法/非法
const rawDomains = computed(() => splitTokens(form.domains))
const rawSubnets = computed(() => splitTokens(form.subnets))
const validDomains = computed(() => dedupe(rawDomains.value.filter((t) => isFQDN(t))))
const validSubnets = computed(() => dedupe(rawSubnets.value.filter((t) => isCIDR(t))))
const invalidDomains = computed(() => dedupe(rawDomains.value.filter((t) => !isFQDN(t))))
const invalidSubnets = computed(() => dedupe(rawSubnets.value.filter((t) => !isCIDR(t))))
const dupDomains = computed(() => rawDomains.value.length - dedupe(rawDomains.value).length)
const dupSubnets = computed(() => rawSubnets.value.length - dedupe(rawSubnets.value).length)

function validate(): boolean {
  Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
  const name = form.name.trim()
  if (!name) fieldErrors.name = '名称必填'
  else {
    const dup = (props.existing ?? []).find(
      (a) => a.name.toLowerCase() === name.toLowerCase() && a.id !== props.model?.id,
    )
    if (dup) fieldErrors.name = `名称「${name}」已存在`
  }
  if (!validDomains.value.length && !validSubnets.value.length) {
    fieldErrors.domains = '域名与网段至少填写一项有效值'
  }
  if (invalidDomains.value.length) {
    fieldErrors.domains = `存在 ${invalidDomains.value.length} 条非法域名，请先修正或删除`
  }
  if (invalidSubnets.value.length) {
    fieldErrors.subnets = `存在 ${invalidSubnets.value.length} 条非法网段，请先修正或删除`
  }
  return Object.keys(fieldErrors).length === 0
}

async function submit() {
  error.value = ''
  if (!validate()) return
  busy.value = true
  const payload: Partial<AppEntry> = {
    name: form.name.trim(),
    desc: form.desc.trim(),
    kind: form.kind,
    category: form.category.trim(),
    domains: validDomains.value,
    subnets: validSubnets.value,
  }
  try {
    if (props.model?.id) {
      await objectsApi.updateApp(props.model.id, payload)
    } else {
      await objectsApi.createApp(payload)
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
    :title="model?.id ? '编辑应用条目' : '新建应用条目'"
    :width="560"
    @close="emit('close')"
  >
    <form class="app-form" novalidate @submit.prevent="submit">
      <AppField label="名称" required :error="fieldErrors.name">
        <input v-model="form.name" maxlength="64" placeholder="例如 Netflix" />
      </AppField>

      <AppField label="动作">
        <select v-model="form.kind">
          <option value="proxy">走代理</option>
          <option value="direct">直连</option>
        </select>
      </AppField>

      <AppField label="分类（可选）">
        <input v-model="form.category" placeholder="video / social / gaming" />
      </AppField>

      <AppField
        label="域名（支持批量粘贴：换行 / 逗号 / 空格分隔）"
        :error="fieldErrors.domains"
        :hint="`有效 ${validDomains.length} 条${dupDomains ? `，已去重 ${dupDomains} 条` : ''}`"
      >
        <textarea v-model="form.domains" rows="4" placeholder="netflix.com&#10;nflxvideo.net" />
        <div v-if="invalidDomains.length" class="invalid-block">
          <span class="invalid-title">非法域名（不影响保存，但会被忽略前请先修正）：</span>
          <div class="chips">
            <span v-for="d in invalidDomains" :key="d" class="chip invalid">{{ d }}</span>
          </div>
        </div>
      </AppField>

      <AppField
        label="网段（每行一个 CIDR，支持批量粘贴）"
        :error="fieldErrors.subnets"
        :hint="`有效 ${validSubnets.length} 条${dupSubnets ? `，已去重 ${dupSubnets} 条` : ''}`"
      >
        <textarea v-model="form.subnets" rows="3" placeholder="203.0.113.0/24" />
        <div v-if="invalidSubnets.length" class="invalid-block">
          <span class="invalid-title">非法网段：</span>
          <div class="chips">
            <span v-for="s in invalidSubnets" :key="s" class="chip invalid">{{ s }}</span>
          </div>
        </div>
      </AppField>

      <AppField label="备注（可选）">
        <input v-model="form.desc" />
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
.invalid-block {
  margin-top: 6px;
  border: 1px solid color-mix(in srgb, var(--danger) 40%, transparent);
  background: color-mix(in srgb, var(--danger) 8%, transparent);
  border-radius: 6px;
  padding: 6px 8px;
}

.invalid-title {
  font-size: 12px;
  color: var(--danger);
}

.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-top: 4px;
}

.chip {
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 999px;
}

.chip.invalid {
  background: color-mix(in srgb, var(--danger) 16%, transparent);
  color: var(--danger);
  text-decoration: line-through;
}
</style>
