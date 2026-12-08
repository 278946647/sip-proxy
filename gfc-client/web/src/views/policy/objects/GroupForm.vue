<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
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
  existing?: AddressGroup[]
}>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const busy = ref(false)
const error = ref('')
const memberSearch = ref('')
const fieldErrors = reactive<Record<string, string>>({})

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
    memberSearch.value = ''
    Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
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

function removeMember(id: string) {
  const idx = form.members.indexOf(id)
  if (idx >= 0) form.members.splice(idx, 1)
}

const selectedAddresses = computed(() =>
  form.members.map((id) => props.addresses.find((a) => a.id === id)).filter((a): a is Address => !!a),
)

const filteredAddresses = computed(() => {
  const kw = memberSearch.value.trim().toLowerCase()
  return props.addresses
    .filter((a) => {
      if (!kw) return true
      return [a.name, a.kind, a.desc ?? ''].join(' ').toLowerCase().includes(kw)
    })
    .slice()
    .sort((a, b) => {
      const sa = form.members.includes(a.id) ? 0 : 1
      const sb = form.members.includes(b.id) ? 0 : 1
      if (sa !== sb) return sa - sb
      return a.name.localeCompare(b.name, 'zh-Hans-CN')
    })
})

function selectAllVisible() {
  for (const a of filteredAddresses.value) {
    if (!form.members.includes(a.id)) form.members.push(a.id)
  }
}

function invertVisible() {
  for (const a of filteredAddresses.value) {
    const idx = form.members.indexOf(a.id)
    if (idx >= 0) form.members.splice(idx, 1)
    else form.members.push(a.id)
  }
}

function clearAll() {
  form.members = []
}

function validate(): boolean {
  Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
  const name = form.name.trim()
  if (!name) fieldErrors.name = '名称必填'
  else {
    const dup = (props.existing ?? []).find(
      (g) => g.name.toLowerCase() === name.toLowerCase() && g.id !== props.model?.id,
    )
    if (dup) fieldErrors.name = `分组名称「${name}」已存在`
  }
  return Object.keys(fieldErrors).length === 0
}

async function submit() {
  error.value = ''
  if (!validate()) return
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
    :width="560"
    @close="emit('close')"
  >
    <form class="app-form" novalidate @submit.prevent="submit">
      <AppField label="名称" required :error="fieldErrors.name">
        <input v-model="form.name" maxlength="64" placeholder="例如 国内直连" />
      </AppField>

      <AppField label="匹配动作">
        <select v-model="form.action">
          <option value="proxy">走代理</option>
          <option value="direct">直连</option>
        </select>
      </AppField>

      <!-- 已选成员 chip（C10） -->
      <AppField :label="`已选成员（${form.members.length} 个）`">
        <div v-if="selectedAddresses.length" class="selected-chips">
          <span v-for="a in selectedAddresses" :key="a.id" class="chip">
            {{ a.name }}
            <button type="button" class="chip-x" :aria-label="`移除 ${a.name}`" @click="removeMember(a.id)">×</button>
          </span>
        </div>
        <p v-else class="hint">尚未选择成员，可在下方勾选。</p>
      </AppField>

      <AppField label="成员">
        <div class="member-toolbar">
          <input v-model="memberSearch" class="member-search" type="search" placeholder="搜索地址对象…" />
          <button type="button" class="mini" @click="selectAllVisible">全选</button>
          <button type="button" class="mini" @click="invertVisible">反选</button>
          <button type="button" class="mini danger" @click="clearAll">清空</button>
        </div>
        <div class="members">
          <label v-for="addr in filteredAddresses" :key="addr.id" class="member">
            <input
              type="checkbox"
              :checked="form.members.includes(addr.id)"
              @change="toggleMember(addr.id)"
            />
            <span>{{ addr.name }}</span>
            <small>{{ addr.kind }}</small>
          </label>
          <p v-if="!addresses.length" class="empty">还没有地址对象，请先在「地址对象」页创建。</p>
          <p v-else-if="!filteredAddresses.length" class="empty">没有匹配「{{ memberSearch }}」的地址对象。</p>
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
.selected-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  padding: 3px 8px;
  border-radius: 999px;
  background: var(--brand-soft);
  color: var(--brand);
}

.chip-x {
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  font-size: 14px;
  line-height: 1;
  padding: 0;
}

.hint {
  margin: 0;
  font-size: 12px;
  color: var(--muted);
}

.member-toolbar {
  display: flex;
  gap: 6px;
  margin-bottom: 6px;
  flex-wrap: wrap;
}

.member-search {
  flex: 1 1 160px;
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 6px 8px;
  background: var(--panel);
  color: var(--text);
}

.mini {
  border: 1px solid var(--border);
  background: var(--panel);
  color: var(--text);
  border-radius: 6px;
  padding: 5px 10px;
  font-size: 12px;
  cursor: pointer;
}

.mini.danger {
  color: var(--danger);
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
  border-radius: 4px;
}

.member:hover {
  background: color-mix(in srgb, var(--panel) 92%, var(--brand) 8%);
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
