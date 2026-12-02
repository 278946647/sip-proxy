<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { objectsApi } from '@/api/objects'
import type { Address, AddressGroup, RuleAction } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'

const props = defineProps<{
  open: boolean
  model?: AddressGroup | null
  addresses: Address[]
}>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const busy = ref(false)
const error = ref('')

const form = reactive({
  name: '',
  desc: '',
  action: 'proxy' as RuleAction,
  members: [] as string[],
})

watch(
  () => props.open,
  (open) => {
    if (!open) return
    error.value = ''
    const m = props.model
    form.name = m?.name ?? ''
    form.desc = m?.desc ?? ''
    form.action = (m?.action as RuleAction) || 'proxy'
    form.members = [...(m?.member_ids ?? [])]
  },
)

function toggleMember(id: string) {
  const idx = form.members.indexOf(id)
  if (idx >= 0) form.members.splice(idx, 1)
  else form.members.push(id)
}

async function submit() {
  error.value = ''
  if (!form.name.trim()) {
    error.value = '名称必填'
    return
  }
  busy.value = true
  const payload: Partial<AddressGroup> = {
    name: form.name.trim(),
    desc: form.desc.trim(),
    action: form.action,
    member_ids: [...form.members],
  }
  try {
    if (props.model?.id) {
      await objectsApi.updateGroup(props.model.id, payload)
    } else {
      await objectsApi.createGroup(payload)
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
      <h3>{{ model?.id ? '编辑地址分组' : '新建地址分组' }}</h3>

      <label>名称</label>
      <input v-model="form.name" maxlength="64" placeholder="例如 国内直连" />

      <label>匹配动作</label>
      <select v-model="form.action">
        <option value="proxy">走代理</option>
        <option value="direct">直连</option>
      </select>

      <label>成员（{{ form.members.length }} 个）</label>
      <div class="members">
        <label v-for="addr in addresses" :key="addr.id" class="member">
          <input
            type="checkbox"
            :checked="form.members.includes(addr.id)"
            @change="toggleMember(addr.id)"
          />
          <span>{{ addr.name }}</span>
          <small>{{ addr.kind }}</small>
        </label>
        <p v-if="!addresses.length" class="empty">还没有地址对象，请先在「地址对象」页创建。</p>
      </div>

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
  width: min(500px, 100%);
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
select {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 7px 9px;
  background: #fff;
}

.members {
  max-height: 220px;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 6px;
  display: grid;
  gap: 2px;
}

.member {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  color: var(--text);
  padding: 4px 6px;
}

.member small {
  color: var(--muted);
  margin-left: auto;
}

.empty {
  margin: 4px;
  color: var(--muted);
  font-size: 13px;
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
