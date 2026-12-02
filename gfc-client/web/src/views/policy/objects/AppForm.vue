<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { objectsApi } from '@/api/objects'
import type { AppEntry, AppKind } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'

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
  <div v-if="open" class="overlay" @click.self="emit('close')">
    <form class="card" @submit.prevent="submit">
      <h3>{{ model?.id ? '编辑应用条目' : '新建应用条目' }}</h3>

      <label>名称</label>
      <input v-model="form.name" maxlength="64" placeholder="例如 Netflix" />

      <label>动作</label>
      <select v-model="form.kind">
        <option value="proxy">走代理</option>
        <option value="direct">直连</option>
      </select>

      <label>分类（可选）</label>
      <input v-model="form.category" placeholder="video / social / gaming" />

      <label>域名（每行一个）</label>
      <textarea v-model="form.domains" rows="4" placeholder="netflix.com&#10;nflxvideo.net" />

      <label>网段（每行一个 CIDR）</label>
      <textarea v-model="form.subnets" rows="3" placeholder="203.0.113.0/24" />

      <label>备注（可选）</label>
      <input v-model="form.desc" />

      <p v-if="error" class="error">{{ error }}</p>

      <div class="actions">
        <button type="button" class="ghost" :disabled="busy" @click="emit('close')">取消</button>
        <button type="submit" :disabled="busy">{{ busy ? '保存中...' : '保存' }}</button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.overlay {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.45);
  display: grid;
  place-items: center;
  z-index: 50;
  padding: 20px;
}

.card {
  width: min(520px, 100%);
  max-height: 90vh;
  overflow: auto;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 16px;
  display: grid;
  gap: 8px;
}

h3 {
  margin: 0 0 4px;
  font-size: 16px;
}

label {
  font-size: 12px;
  color: var(--muted);
}

input,
select,
textarea {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 7px 9px;
  background: #fff;
  font-family: inherit;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 6px;
}

button {
  border: 0;
  border-radius: 6px;
  padding: 8px 12px;
  color: #fff;
  background: var(--brand);
  cursor: pointer;
}

button.ghost {
  color: var(--brand);
  background: var(--brand-soft, #e8efff);
}

button:disabled {
  opacity: 0.6;
  cursor: default;
}

.error {
  margin: 0;
  color: var(--danger);
}
</style>
