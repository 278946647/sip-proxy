<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { policyRoutingApi } from '@/api/policy-routing'
import type { GroupKind, ObjectType, PRObject, PRGroup } from '@/api/types/policy-routing'
import { countryLabel, countryOptions } from '@/utils/countries'
import { errorMessage } from '@/utils/errors'
import { isCIDR, isFQDN, isIPv4 } from '@/utils/validate'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'
import AppField from '@/components/common/AppField.vue'

const props = defineProps<{
  open: boolean
  model?: PRGroup | null
  objects: PRObject[]
  existing?: PRGroup[]
}>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void; (e: 'refresh'): void }>()

const KIND_LABEL: Record<GroupKind, string> = {
  src_cidr: '源地址组',
  dst_cidr: '目的地址组',
  domain: '域名组',
  geoip: 'GeoIP 国家组（旧版）',
}

const busy = ref(false)
const error = ref('')
const objectSearch = ref('')
const memberSearch = ref('')
const fieldErrors = reactive<Record<string, string>>({})

const form = reactive({
  name: '',
  kind: 'dst_cidr' as GroupKind,
  description: '',
  memberIds: [] as string[],
  inlineMembers: [] as string[],
})

// Objects created from inside this form (quick create / inline conversion) are
// kept locally until the parent list refreshes.
const createdObjects = ref<PRObject[]>([])
const allObjects = computed(() => {
  const byId = new Map<string, PRObject>()
  for (const o of props.objects) byId.set(o.id, o)
  for (const o of createdObjects.value) byId.set(o.id, o)
  return [...byId.values()]
})

// Quick create
const quickType = ref<ObjectType>('subnet')
const quickName = ref('')
const quickValue = ref('')
const quickCountry = ref('')
const quickBusy = ref(false)

watch(
  () => props.open,
  (open) => {
    if (!open) return
    error.value = ''
    objectSearch.value = ''
    memberSearch.value = ''
    createdObjects.value = []
    Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
    const m = props.model
    form.name = m?.name ?? ''
    form.kind = (m?.kind as GroupKind) || 'dst_cidr'
    form.description = m?.description ?? ''
    form.memberIds = [...(m?.member_ids ?? [])]
    form.inlineMembers = [...(m?.members ?? [])]
    resetQuick()
  },
)

function resetQuick() {
  quickType.value = defaultQuickType(form.kind)
  quickName.value = ''
  quickValue.value = ''
  quickCountry.value = ''
}

function defaultQuickType(kind: GroupKind): ObjectType {
  if (kind === 'domain') return 'fqdn'
  if (kind === 'geoip') return 'country'
  return 'subnet'
}

const quickTypes = computed<ObjectType[]>(() => {
  switch (form.kind) {
    case 'src_cidr':
      return ['subnet', 'range']
    case 'dst_cidr':
      return ['subnet', 'range', 'country']
    case 'domain':
      return ['fqdn']
    case 'geoip':
      return ['country']
    default:
      return ['subnet']
  }
})

function typeAllowedForKind(kind: GroupKind, type: ObjectType): boolean {
  if (kind === 'src_cidr') return type === 'subnet' || type === 'range'
  if (kind === 'dst_cidr') return type === 'subnet' || type === 'range' || type === 'country'
  if (kind === 'domain') return type === 'fqdn'
  if (kind === 'geoip') return type === 'country'
  return false
}

function objectValueText(o: PRObject): string {
  if (o.type === 'country') return countryLabel(o.value)
  return o.value
}

const compatibleObjects = computed(() =>
  allObjects.value.filter((o) => typeAllowedForKind(form.kind, o.type)),
)

const filteredObjects = computed(() => {
  const kw = objectSearch.value.trim().toLowerCase()
  return compatibleObjects.value
    .filter((o) => {
      if (!kw) return true
      return [o.name, o.type, o.value].join(' ').toLowerCase().includes(kw)
    })
    .slice()
    .sort((a, b) => {
      const sa = form.memberIds.includes(a.id) ? 0 : 1
      const sb = form.memberIds.includes(b.id) ? 0 : 1
      if (sa !== sb) return sa - sb
      return a.name.localeCompare(b.name, 'zh-Hans-CN')
    })
})

const selectedObjects = computed(() =>
  form.memberIds.map((id) => allObjects.value.find((o) => o.id === id)).filter((o): o is PRObject => !!o),
)

function toggleMember(id: string) {
  const idx = form.memberIds.indexOf(id)
  if (idx >= 0) form.memberIds.splice(idx, 1)
  else form.memberIds.push(id)
}

function selectAllVisible() {
  for (const o of filteredObjects.value) {
    if (!form.memberIds.includes(o.id)) form.memberIds.push(o.id)
  }
}

function clearMembers() {
  form.memberIds = []
}

function validate(): boolean {
  Object.keys(fieldErrors).forEach((k) => delete fieldErrors[k])
  const name = form.name.trim()
  if (!name) fieldErrors.name = '名称必填'
  else {
    const dup = (props.existing ?? []).find(
      (g) => g.name.toLowerCase() === name.toLowerCase() && g.id !== props.model?.id,
    )
    if (dup) fieldErrors.name = `组名称「${name}」已存在`
  }
  if (form.memberIds.length === 0 && form.inlineMembers.length === 0) {
    fieldErrors.members = '至少选择一个对象（或保留旧版内联成员）'
  }
  return Object.keys(fieldErrors).length === 0
}

async function quickCreate() {
  error.value = ''
  const type = quickType.value
  let value = quickValue.value.trim()
  if (type === 'country') value = quickCountry.value.trim()
  const name = quickName.value.trim() || value
  if (!value) {
    error.value = '请填写新对象的值'
    return
  }
  if (type === 'subnet' && !isCIDR(value)) {
    error.value = '网段格式无效，示例 10.0.0.0/24'
    return
  }
  if (type === 'range' && !/^\d+\.\d+\.\d+\.\d+-\d+\.\d+\.\d+\.\d+$/.test(value)) {
    error.value = 'IP 范围格式应为 起始-结束'
    return
  }
  if (type === 'fqdn' && !isFQDN(value)) {
    error.value = '域名格式无效'
    return
  }
  quickBusy.value = true
  try {
    const res = await policyRoutingApi.createObject({ name, type, value })
    if (!res.ok) {
      error.value = res.error?.message ?? '创建对象失败'
      return
    }
    const obj = res.data.object
    createdObjects.value.push(obj)
    form.memberIds.push(obj.id)
    quickName.value = ''
    quickValue.value = ''
    quickCountry.value = ''
    emit('refresh')
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    quickBusy.value = false
  }
}

// Convert a legacy inline member into an Object and reference it by ID.
async function convertInline(value: string) {
  error.value = ''
  let type: ObjectType = 'subnet'
  let v = value.trim()
  if (form.kind === 'domain') type = 'fqdn'
  else if (form.kind === 'geoip') type = 'country'
  else if (!v.includes('/')) v += '/32'
  const name = `${form.name.trim() || '对象'} ${v}`.slice(0, 64)
  try {
    const res = await policyRoutingApi.createObject({ name, type, value: v })
    if (!res.ok) {
      error.value = res.error?.message ?? '转换失败'
      return
    }
    createdObjects.value.push(res.data.object)
    if (!form.memberIds.includes(res.data.object.id)) form.memberIds.push(res.data.object.id)
    form.inlineMembers = form.inlineMembers.filter((m) => m !== value)
    emit('refresh')
  } catch (err) {
    error.value = errorMessage(err)
  }
}

async function submit() {
  error.value = ''
  if (!validate()) return
  busy.value = true
  const payload: Partial<PRGroup> = {
    name: form.name.trim(),
    kind: form.kind,
    description: form.description.trim(),
    member_ids: [...form.memberIds],
    members: [...form.inlineMembers],
  }
  try {
    const next = (props.existing ?? []).map((g) => ({ ...g }))
    const item: PRGroup = {
      id: props.model?.id ?? '',
      name: payload.name!,
      kind: form.kind,
      description: payload.description,
      member_ids: payload.member_ids,
      members: payload.members!,
      source: props.model?.source,
    }
    if (props.model?.id) {
      const i = next.findIndex((g) => g.id === props.model?.id)
      if (i >= 0) next[i] = item
      else next.push(item)
    } else {
      item.id = 'grp_' + Date.now().toString(36)
      next.push(item)
    }
    const res = await policyRoutingApi.saveGroups(next)
    if (!res.ok) {
      error.value = res.error?.message ?? '保存组失败'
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
    :title="model?.id ? '编辑组' : '新建组'"
    :width="620"
    @close="emit('close')"
  >
    <form class="app-form" novalidate @submit.prevent="submit">
      <AppField label="名称" required :error="fieldErrors.name">
        <input v-model="form.name" maxlength="64" placeholder="例如 日本 IP / 国内直连" />
      </AppField>

      <AppField label="类型">
        <select v-model="form.kind" @change="resetQuick">
          <option value="dst_cidr">目的地址组（dst_cidr）</option>
          <option value="src_cidr">源地址组（src_cidr）</option>
          <option value="domain">域名组（domain）</option>
          <option v-if="form.kind === 'geoip'" value="geoip">GeoIP 国家组（旧版 geoip）</option>
        </select>
      </AppField>

      <AppField :label="`已选对象（${form.memberIds.length} 个）`" :error="fieldErrors.members">
        <div v-if="selectedObjects.length" class="selected-chips">
          <span v-for="o in selectedObjects" :key="o.id" class="chip">
            {{ o.name }}
            <button type="button" class="chip-x" :aria-label="`移除 ${o.name}`" @click="toggleMember(o.id)">×</button>
          </span>
        </div>
        <p v-else class="hint">尚未选择对象，可在下方勾选或快速新建。</p>
      </AppField>

      <AppField label="从对象库选择">
        <div class="member-toolbar">
          <input v-model="objectSearch" class="member-search" type="search" placeholder="搜索对象名 / 值…" />
          <button type="button" class="mini" @click="selectAllVisible">全选</button>
          <button type="button" class="mini danger" @click="clearMembers">清空</button>
        </div>
        <div class="members">
          <label v-for="o in filteredObjects" :key="o.id" class="member">
            <input
              type="checkbox"
              :checked="form.memberIds.includes(o.id)"
              @change="toggleMember(o.id)"
            />
            <span>{{ o.name }}</span>
            <small class="mono">{{ objectValueText(o) }}</small>
          </label>
          <p v-if="!compatibleObjects.length" class="empty">
            对象库中还没有与「{{ KIND_LABEL[form.kind] }}」兼容的对象，可在下方快速新建。
          </p>
          <p v-else-if="!filteredObjects.length" class="empty">没有匹配「{{ objectSearch }}」的对象。</p>
        </div>
      </AppField>

      <AppField label="快速新建对象">
        <div class="quick-row">
          <select v-model="quickType" class="quick-type">
            <option v-for="t in quickTypes" :key="t" :value="t">{{ t }}</option>
          </select>
          <input v-model="quickName" placeholder="名称（可留空，默认用值）" />
          <input
            v-if="quickType !== 'country'"
            v-model="quickValue"
            class="quick-value"
            :placeholder="quickType === 'fqdn' ? 'example.com' : '10.0.0.0/24 或 10.0.0.1-10.0.0.9'"
          />
          <select v-else v-model="quickCountry" class="quick-value">
            <option value="">选择国家/地区</option>
            <option v-for="c in countryOptions()" :key="c.code" :value="c.code">
              {{ c.flag }} {{ c.name }} ({{ c.code.toUpperCase() }})
            </option>
          </select>
          <button type="button" class="mini" :disabled="quickBusy" @click="quickCreate">
            {{ quickBusy ? '创建中…' : '创建并加入' }}
          </button>
        </div>
      </AppField>

      <AppField v-if="form.inlineMembers.length" label="旧版内联成员（只读）">
        <div class="inline-list">
          <span v-for="m in form.inlineMembers" :key="m" class="inline-chip">
            <span class="mono">{{ m }}</span>
            <button type="button" class="chip-x" title="转为对象并引用" @click="convertInline(m)">转为对象</button>
          </span>
        </div>
        <p class="hint">这些值来自旧版组数据，仍会参与数据面；可逐个转为对象以便统一管理。</p>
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
.selected-chips,
.inline-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.chip,
.inline-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  padding: 3px 8px;
  border-radius: 999px;
  background: var(--brand-soft);
  color: var(--brand);
}

.inline-chip {
  background: color-mix(in srgb, var(--panel) 86%, var(--text) 14%);
  color: var(--text);
}

.inline-chip .chip-x {
  font-size: 11px;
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
  max-height: 200px;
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

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}

.empty {
  margin: 4px;
  color: var(--muted);
  font-size: 13px;
}

.quick-row {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}

.quick-row input,
.quick-row select {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 6px 8px;
  background: var(--panel);
  color: var(--text);
  font-size: 12px;
}

.quick-row input {
  flex: 1 1 140px;
}

.quick-type {
  flex: 0 0 90px;
}

.quick-value {
  flex: 1 1 160px;
}
</style>
