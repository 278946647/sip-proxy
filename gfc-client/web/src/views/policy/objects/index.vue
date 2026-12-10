<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import ObjectForm from './ObjectForm.vue'
import GroupForm from './GroupForm.vue'
import AppForm from './AppForm.vue'
import { policyRoutingApi } from '@/api/policy-routing'
import type { GroupKind, ObjectType, PRApp, PRObject, PRGroup } from '@/api/types/policy-routing'
import { countryLabel } from '@/utils/countries'
import { errorMessage } from '@/utils/errors'
import { toastError, toastSuccess } from '@/utils/toast'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'

type Tab = 'objects' | 'groups' | 'apps'

const tab = ref<Tab>('objects')
const loading = ref(false)
const error = ref('')
const message = ref('')

const objects = ref<PRObject[]>([])
const groups = ref<PRGroup[]>([])
const apps = ref<PRApp[]>([])

const search = ref('')
const kindFilter = ref<string>('all')

const objectOpen = ref(false)
const groupOpen = ref(false)
const appOpen = ref(false)
const editingObject = ref<PRObject | null>(null)
const editingGroup = ref<PRGroup | null>(null)
const editingApp = ref<PRApp | null>(null)

const TYPE_LABEL: Record<ObjectType, string> = {
  subnet: '网段',
  range: 'IP 范围',
  fqdn: '域名',
  country: '国家/地区',
}
const KIND_LABEL: Record<GroupKind, string> = {
  src_cidr: '源地址组',
  dst_cidr: '目的地址组',
  domain: '域名组',
  geoip: 'GeoIP 国家组（旧版）',
}

// Deletion confirmation (shows blocking references returned by the backend).
const deleteOpen = ref(false)
const deleteTitle = ref('')
const deleteMessage = ref('')
const deleteImpact = ref('')
const deleteCallback = ref<(() => Promise<void>) | null>(null)
const deleteBusy = ref(false)

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const [o, g, a] = await Promise.all([
      policyRoutingApi.objects(),
      policyRoutingApi.groups(),
      policyRoutingApi.apps(),
    ])
    if (!o.ok) error.value = o.error?.message ?? '读取对象失败'
    else objects.value = o.data.objects ?? []
    if (!g.ok) error.value = g.error?.message ?? '读取组失败'
    else groups.value = g.data.groups ?? []
    if (!a.ok) error.value = a.error?.message ?? '读取应用库失败'
    else apps.value = a.data.apps ?? []
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

function objectValueText(o: PRObject): string {
  if (o.type === 'country') return countryLabel(o.value)
  return o.value
}

function objectName(id: string): string {
  return objects.value.find((o) => o.id === id)?.name ?? id
}

function memberChips(g: PRGroup): { id: string; label: string }[] {
  return (g.member_ids ?? []).map((id) => ({ id, label: objectName(id) }))
}

// —— filter / sort ——
function matchKeyword(haystack: string): boolean {
  const kw = search.value.trim().toLowerCase()
  if (!kw) return true
  return haystack.toLowerCase().includes(kw)
}

const visibleObjects = computed(() =>
  objects.value
    .filter((o) => kindFilter.value === 'all' || o.type === kindFilter.value)
    .filter((o) => matchKeyword([o.name, o.description ?? '', objectValueText(o)].join(' ')))
    .slice()
    .sort((a, b) => a.name.localeCompare(b.name, 'zh-Hans-CN')),
)

const visibleGroups = computed(() =>
  groups.value
    .filter((g) => matchKeyword([g.name, g.description ?? '', ...(g.members ?? [])].join(' ')))
    .slice()
    .sort((a, b) => a.name.localeCompare(b.name, 'zh-Hans-CN')),
)

const visibleApps = computed(() =>
  apps.value
    .filter((a) =>
      matchKeyword(
        [a.name, a.category ?? '', a.description ?? '', ...(a.domains ?? []), ...(a.subnets ?? [])].join(' '),
      ),
    )
    .slice()
    .sort((a, b) => a.name.localeCompare(b.name, 'zh-Hans-CN')),
)

const visibleCount = computed(() => {
  if (tab.value === 'objects') return visibleObjects.value.length
  if (tab.value === 'groups') return visibleGroups.value.length
  return visibleApps.value.length
})

function clearFilters() {
  search.value = ''
  kindFilter.value = 'all'
}

function openCreateObject() {
  editingObject.value = null
  objectOpen.value = true
}
function openEditObject(o: PRObject) {
  editingObject.value = o
  objectOpen.value = true
}
function openCreateGroup() {
  editingGroup.value = null
  groupOpen.value = true
}
function openEditGroup(g: PRGroup) {
  editingGroup.value = g
  groupOpen.value = true
}
function openCreateApp() {
  editingApp.value = null
  appOpen.value = true
}
function openEditApp(a: PRApp) {
  editingApp.value = a
  appOpen.value = true
}

function confirmDelete(title: string, message: string, impact: string, fn: () => Promise<void>) {
  deleteTitle.value = title
  deleteMessage.value = message
  deleteImpact.value = impact
  deleteCallback.value = fn
  deleteOpen.value = true
}

async function doDelete() {
  if (!deleteCallback.value) return
  deleteBusy.value = true
  try {
    await deleteCallback.value()
    deleteOpen.value = false
    await loadAll()
  } catch (err) {
    // Callbacks that already surfaced a specific toast re-throw a sentinel.
    if (!(err instanceof Error) || err.message !== '__handled__') {
      toastError(errorMessage(err))
    }
  } finally {
    deleteBusy.value = false
  }
}

function refsText(refs?: Array<{ policy_name?: string; group_name?: string }>): string {
  if (!refs || !refs.length) return ''
  return refs.map((r) => r.policy_name || r.group_name || '').filter(Boolean).join('、')
}

async function removeObject(o: PRObject) {
  const refs = o.ref_count ?? 0
  confirmDelete(
    '删除对象',
    `确定删除「${o.name}」？`,
    refs > 0 ? `影响面：仍被 ${refs} 个组引用，删除将被拒绝。` : '影响面：当前无组引用该对象。',
    async () => {
      const res = await policyRoutingApi.deleteObject(o.id)
      if (!res.ok) {
        const names = refsText(res.error?.references)
        toastError(names ? `${res.error?.message}（${names}）` : (res.error?.message ?? '删除失败'))
        throw new Error('__handled__')
      }
      toastSuccess('已删除')
    },
  )
}

async function saveGroups(next: PRGroup[]) {
  const res = await policyRoutingApi.saveGroups(next)
  if (!res.ok) {
    const names = refsText(res.error?.references)
    toastError(names ? `${res.error?.message}（${names}）` : (res.error?.message ?? '保存组失败'))
    throw new Error('__handled__')
  }
  groups.value = res.data.groups ?? []
  message.value = '组已保存（数据面需在「策略路由」页应用）。'
}

async function removeGroup(g: PRGroup) {
  confirmDelete(
    '删除组',
    `确定删除「${g.name}」？`,
    `影响面：该组包含 ${g.member_ids?.length ?? 0} 个对象${g.members?.length ? `、${g.members.length} 个旧版内联值` : ''}；若被策略引用，删除会被拒绝。`,
    async () => {
      await saveGroups(groups.value.filter((x) => x.id !== g.id))
      toastSuccess('已删除')
    },
  )
}

async function saved() {
  toastSuccess('已保存')
  await loadAll()
}

async function removeApp(a: PRApp) {
  if (a.source === 'builtin') {
    toastError('内置应用不可删除；如需调整请新建自定义应用')
    return
  }
  const refs = a.ref_count ?? 0
  confirmDelete(
    '删除应用',
    `确定删除应用「${a.name}」？`,
    refs > 0 ? `影响面：仍被 ${refs} 条策略引用，删除将被拒绝。` : '影响面：当前无策略引用该应用。',
    async () => {
      const res = await policyRoutingApi.deleteApp(a.id)
      if (!res.ok) {
        const names = refsText(res.error?.references)
        toastError(names ? `${res.error?.message}（${names}）` : (res.error?.message ?? '删除失败'))
        throw new Error('__handled__')
      }
      toastSuccess('已删除')
    },
  )
}

onMounted(loadAll)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>对象管理</h2>
        <p>统一对象库：对象 → 组 → 策略。对象在此维护，组与策略在「策略路由」引用。</p>
      </div>
      <button class="ghost" :disabled="loading" @click="loadAll">{{ loading ? '刷新中…' : '刷新' }}</button>
    </header>

    <p v-if="error" class="error">{{ error }}</p>
    <p v-if="message" class="ok">{{ message }}</p>

    <nav class="tabs">
      <button :class="{ active: tab === 'objects' }" @click="tab = 'objects'">
        对象 ({{ objects.length }})
      </button>
      <button :class="{ active: tab === 'groups' }" @click="tab = 'groups'">
        组 ({{ groups.length }})
      </button>
      <button :class="{ active: tab === 'apps' }" @click="tab = 'apps'">
        应用 ({{ apps.length }})
      </button>
    </nav>

    <div class="toolbar">
      <input v-model="search" class="search" type="search" placeholder="搜索名称、备注或值…" />
      <select v-if="tab === 'objects'" v-model="kindFilter" class="filter">
        <option value="all">全部类型</option>
        <option value="subnet">网段</option>
        <option value="range">IP 范围</option>
        <option value="fqdn">域名</option>
        <option value="country">国家/地区</option>
      </select>
      <span class="count">显示 {{ visibleCount }}</span>
      <button v-if="search || kindFilter !== 'all'" class="link" @click="clearFilters">清除筛选</button>
    </div>

    <!-- Objects -->
    <div v-if="tab === 'objects'" class="panel">
      <div class="panel-head">
        <span>对象</span>
        <button @click="openCreateObject">＋ 新建对象</button>
      </div>
      <table v-if="visibleObjects.length" class="stack">
        <thead>
          <tr>
            <th>名称</th>
            <th>类型</th>
            <th>值</th>
            <th>被组引用</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="o in visibleObjects" :key="o.id">
            <td data-label="名称">
              {{ o.name }}
              <div v-if="o.description" class="sub">{{ o.description }}</div>
              <span v-if="o.source === 'legacy_import'" class="badge">旧版导入</span>
            </td>
            <td data-label="类型"><span class="kind" :class="o.type">{{ TYPE_LABEL[o.type] || o.type }}</span></td>
            <td data-label="值" class="mono">{{ objectValueText(o) }}</td>
            <td data-label="被组引用">{{ o.ref_count ?? 0 }} 个组</td>
            <td data-label="操作" class="row-actions">
              <button class="link" @click="openEditObject(o)">编辑</button>
              <button class="link danger" @click="removeObject(o)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else class="empty">
        <p v-if="objects.length">没有匹配的对象。</p>
        <template v-else>
          <p>还没有对象。对象可以是网段、IP 范围、域名或国家/地区，供组和策略引用。</p>
          <button class="cta" @click="openCreateObject">＋ 新建第一个对象</button>
        </template>
      </div>
    </div>

    <!-- Groups -->
    <div v-else-if="tab === 'groups'" class="panel">
      <div class="panel-head">
        <span>组</span>
        <button @click="openCreateGroup">＋ 新建组</button>
      </div>
      <table v-if="visibleGroups.length" class="stack">
        <thead>
          <tr>
            <th>名称</th>
            <th>类型</th>
            <th>成员</th>
            <th>被策略引用</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="g in visibleGroups" :key="g.id">
            <td data-label="名称">
              {{ g.name }}
              <div v-if="g.description" class="sub">{{ g.description }}</div>
              <span v-if="g.source === 'legacy_import'" class="badge">自动导入</span>
            </td>
            <td data-label="类型"><span class="kind" :class="g.kind">{{ KIND_LABEL[g.kind] || g.kind }}</span></td>
            <td data-label="成员">
              <div class="chips">
                <span v-for="c in memberChips(g).slice(0, 4)" :key="c.id" class="chip">{{ c.label }}</span>
                <span v-if="memberChips(g).length > 4" class="chip more">+{{ memberChips(g).length - 4 }}</span>
                <span v-if="g.members?.length" class="chip inline" title="旧版内联原始值">
                  内联 {{ g.members.length }}
                </span>
                <span v-if="!memberChips(g).length && !g.members?.length" class="muted">—</span>
              </div>
            </td>
            <td data-label="被策略引用">{{ g.ref_count ?? 0 }}</td>
            <td data-label="操作" class="row-actions">
              <button class="link" @click="openEditGroup(g)">编辑</button>
              <button class="link danger" @click="removeGroup(g)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else class="empty">
        <p v-if="groups.length">没有匹配的组。</p>
        <template v-else>
          <p>还没有组。把多个对象组合成组，便于在策略路由中统一引用。</p>
          <button class="cta" @click="openCreateGroup">＋ 新建第一个组</button>
        </template>
      </div>
    </div>

    <!-- Apps -->
    <div v-else class="panel">
      <div class="panel-head">
        <span>应用库</span>
        <button @click="openCreateApp">＋ 新建应用</button>
      </div>
      <table v-if="visibleApps.length" class="stack">
        <thead>
          <tr>
            <th>名称</th>
            <th>分类</th>
            <th>域名</th>
            <th>网段</th>
            <th>被策略引用</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in visibleApps" :key="a.id">
            <td data-label="名称">
              {{ a.name }}
              <div v-if="a.description" class="sub">{{ a.description }}</div>
              <span v-if="a.source === 'legacy_import'" class="badge">旧版导入</span>
              <span v-else-if="a.source === 'builtin'" class="badge builtin">内置</span>
              <span v-else-if="a.source === 'platform'" class="badge platform">平台</span>
            </td>
            <td data-label="分类">{{ a.category || '—' }}</td>
            <td data-label="域名" class="mono small">
              {{ (a.domains ?? []).length }} 条
              <div v-if="a.domains?.length" class="sub">{{ a.domains.slice(0, 3).join(', ') }}{{ a.domains.length > 3 ? '…' : '' }}</div>
            </td>
            <td data-label="网段" class="mono small">
              {{ (a.subnets ?? []).length }} 条
              <div v-if="a.subnets?.length" class="sub">{{ a.subnets.slice(0, 3).join(', ') }}{{ a.subnets.length > 3 ? '…' : '' }}</div>
            </td>
            <td data-label="被策略引用">{{ a.ref_count ?? 0 }} 条</td>
            <td data-label="操作" class="row-actions">
              <button class="link" @click="openEditApp(a)">编辑</button>
              <button
                class="link danger"
                :disabled="a.source === 'builtin'"
                :title="a.source === 'builtin' ? '内置应用不可删除' : ''"
                @click="removeApp(a)"
              >删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else class="empty">
        <p v-if="apps.length">没有匹配的应用。</p>
        <template v-else>
          <p>应用库把一组域名和网段打包成一个可被策略引用的对象，例如 Netflix、TikTok。</p>
          <button class="cta" @click="openCreateApp">＋ 新建第一个应用</button>
        </template>
      </div>
    </div>

    <ObjectForm
      :open="objectOpen"
      :model="editingObject"
      :existing="objects"
      @close="objectOpen = false"
      @saved="saved"
    />
    <GroupForm
      :open="groupOpen"
      :model="editingGroup"
      :objects="objects"
      :existing="groups"
      @close="groupOpen = false"
      @saved="saved"
      @refresh="loadAll"
    />
    <AppForm
      :open="appOpen"
      :model="editingApp"
      :existing="apps"
      @close="appOpen = false"
      @saved="saved"
    />

    <AppModal :open="deleteOpen" :title="deleteTitle" :width="420" @close="deleteOpen = false">
      <p class="confirm-msg">{{ deleteMessage }}</p>
      <p v-if="deleteImpact" class="impact">{{ deleteImpact }}</p>
      <div class="app-form-actions">
        <AppButton variant="ghost" :disabled="deleteBusy" @click="deleteOpen = false">取消</AppButton>
        <AppButton variant="danger" :loading="deleteBusy" @click="doDelete">
          {{ deleteBusy ? '删除中…' : '确认删除' }}
        </AppButton>
      </div>
    </AppModal>
  </section>
</template>

<style scoped>
.page { display: grid; gap: 12px; }
.page-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; flex-wrap: wrap; }
.page-head h2 { margin: 0 0 4px; font-size: 18px; }
.page-head p { margin: 0; color: var(--muted); font-size: 13px; }
.tabs { display: flex; gap: 6px; flex-wrap: wrap; }
.tabs button {
  border: 1px solid var(--border); background: var(--panel); color: var(--text);
  border-radius: 6px; padding: 7px 12px; cursor: pointer;
}
.tabs button.active { background: var(--brand); border-color: var(--brand); color: #fff; }
.toolbar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.search, .filter {
  border: 1px solid var(--border); border-radius: 6px; padding: 7px 9px;
  background: var(--panel); color: var(--text);
}
.search { flex: 1 1 240px; min-width: 180px; }
.count { color: var(--muted); font-size: 12px; }
.panel { background: var(--panel); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.panel-head {
  display: flex; justify-content: space-between; align-items: center;
  padding: 10px 12px; border-bottom: 1px solid var(--border); font-weight: 600;
}
.panel-head button {
  border: 0; border-radius: 6px; padding: 7px 12px; color: #fff; background: var(--brand); cursor: pointer;
}
table { width: 100%; border-collapse: collapse; }
th, td { padding: 9px 12px; text-align: left; border-bottom: 1px solid var(--border); }
th { font-size: 12px; color: var(--muted); background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%); }
tbody tr:hover { background: color-mix(in srgb, var(--panel) 94%, var(--brand) 6%); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.small { font-size: 11px; }
.sub { font-size: 11px; color: var(--muted); margin-top: 2px; }
.kind { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--brand-soft); color: var(--brand); }
.kind.country, .kind.geoip { background: color-mix(in srgb, var(--ok) 14%, transparent); color: var(--ok); }
.kind.domain { background: color-mix(in srgb, #a855f7 14%, transparent); color: #7e22ce; }
.badge {
  display: inline-block; margin-top: 3px; padding: 1px 7px; border-radius: 9px;
  font-size: 10px; background: color-mix(in srgb, var(--warn) 12%, transparent); color: var(--warn);
}
.badge.builtin { background: color-mix(in srgb, var(--brand) 12%, transparent); color: var(--brand); }
.badge.platform { background: color-mix(in srgb, #0ea5e9 12%, transparent); color: #0284c7; }
.chips { display: flex; flex-wrap: wrap; gap: 4px; }
.chip {
  font-size: 11px; padding: 2px 8px; border-radius: 999px;
  background: color-mix(in srgb, var(--panel) 86%, var(--text) 14%); color: var(--text);
}
.chip.more { background: var(--brand-soft); color: var(--brand); }
.chip.inline { background: color-mix(in srgb, var(--warn) 12%, transparent); color: var(--warn); }
.muted { color: var(--muted); }
.row-actions { display: flex; gap: 10px; }
.link { border: 0; background: transparent; color: var(--brand); cursor: pointer; padding: 0; }
.link.danger { color: var(--danger); }
.empty { padding: 22px 18px; text-align: center; color: var(--muted); display: grid; gap: 8px; justify-items: center; }
.empty p { margin: 0; max-width: 460px; line-height: 1.6; }
.cta { border: 1px dashed var(--brand); background: transparent; color: var(--brand); border-radius: 6px; padding: 7px 14px; cursor: pointer; }
.error { color: var(--danger); }
.ok { color: var(--ok); }
.confirm-msg { margin: 0 0 8px; font-size: 14px; line-height: 1.6; color: var(--text); }
.impact {
  margin: 0 0 16px; font-size: 12px; line-height: 1.6; color: var(--warn);
  background: color-mix(in srgb, var(--warn) 10%, transparent); border-radius: 6px; padding: 8px 10px;
}

@media (max-width: 768px) {
  table.stack thead { display: none; }
  table.stack, table.stack tbody, table.stack tr, table.stack td { display: block; width: 100%; }
  table.stack tr { border-bottom: 1px solid var(--border); padding: 6px 0; }
  table.stack td { border: 0; display: flex; justify-content: space-between; gap: 12px; padding: 5px 12px; }
  table.stack td::before { content: attr(data-label); color: var(--muted); font-size: 12px; flex: 0 0 auto; }
  table.stack td.row-actions { justify-content: flex-end; }
}
</style>
