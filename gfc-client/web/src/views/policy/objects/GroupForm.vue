<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { objectsApi } from '@/api/objects'
import type { Address, AddressGroup, RuleAction } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import AppField from '@/components/common/AppField.vue'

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
  <AppModal
    :open="open"
    :title="model?.id ? '编辑地址分组' : '新建地址分组'"
    :width="500"
    @close="emit('close')"
  >
    <form class="app-form" @submit.prevent="submit">
      <AppField label="名称" required>
        <input v-model="form.name" maxlength="64" placeholder="例如 国内直连" />
      </AppField>

      <AppField label="匹配动作">
        <select v-model="form.action">
          <option value="proxy">走代理</option>
          <option value="direct">直连</option>
        </select>
      </AppField>

      <AppField :label="`成员（${form.members.length} 个）`">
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

.member input {
  width: auto;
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
</style>
