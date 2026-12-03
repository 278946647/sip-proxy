<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { objectsApi } from '@/api/objects'
import type { AppEntry, AppKind } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import AppField from '@/components/common/AppField.vue'

const props = defineProps<{
  open: boolean
  model?: AppEntry | null
}>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const busy = ref(false)
const error = ref('')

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
    const m = props.model
    form.name = m?.name ?? ''
    form.desc = m?.desc ?? ''
    form.kind = m?.kind ?? 'proxy'
    form.category = m?.category ?? ''
    form.domains = (m?.domains ?? []).join('\n')
    form.subnets = (m?.subnets ?? []).join('\n')
  },
)

function lines(value: string): string[] {
  return value
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}

async function submit() {
  error.value = ''
  if (!form.name.trim()) {
    error.value = '名称必填'
    return
  }
  const domains = lines(form.domains)
  const subnets = lines(form.subnets)
  if (!domains.length && !subnets.length) {
    error.value = '域名与网段至少填写一项'
    return
  }
  busy.value = true
  const payload: Partial<AppEntry> = {
    name: form.name.trim(),
    desc: form.desc.trim(),
    kind: form.kind,
    category: form.category.trim(),
    domains,
    subnets,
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
    :width="520"
    @close="emit('close')"
  >
    <form class="app-form" @submit.prevent="submit">
      <AppField label="名称" required>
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

      <AppField label="域名（每行一个）">
        <textarea v-model="form.domains" rows="4" placeholder="netflix.com&#10;nflxvideo.net" />
      </AppField>

      <AppField label="网段（每行一个 CIDR）">
        <textarea v-model="form.subnets" rows="3" placeholder="203.0.113.0/24" />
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
