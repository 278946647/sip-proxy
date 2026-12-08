<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AddressForm from './AddressForm.vue'
import GroupForm from './GroupForm.vue'
import AppForm from './AppForm.vue'
import { objectsApi } from '@/api/objects'
import type { Address, AddressGroup, AppEntry } from '@/api/types/objects'
import { errorMessage } from '@/utils/errors'
import { toastSuccess, toastError } from '@/utils/toast'
import AppModal from '@/components/common/AppModal.vue'
import AppButton from '@/components/common/AppButton.vue'

const router = useRouter()

type Tab = 'addresses' | 'groups' | 'apps'
const tab = ref<Tab>('addresses')

const loading = ref(false)
const error = ref('')

const addresses = ref<Address[]>([])
const groups = ref<AddressGroup[]>([])
const apps = ref<AppEntry[]>([])

// 列表增强（C8）：搜索 / 类型筛选 / 排序
const search = ref('')
const kindFilter = ref<string>('all')
const sortBy = ref<'name' | 'recent'>('name')

const addressOpen = ref(false)
const groupOpen = ref(false)
const appOpen = ref(false)
const editingAddress = ref<Address | null>(null)
const editingGroup = ref<AddressGroup | null>(null)
const editingApp = ref<AppEntry | null>(null)

// 引用查询弹窗（C10：查看某地址被哪些分组引用）
const refsOpen = ref(false)
const refsTitle = ref('')
const refsItems = ref<string[]>([])

// 删除确认弹窗（C12：展示影响面）
const deleteOpen = ref(false)
const deleteTitle = ref('')
const deleteMessage = ref('')
const deleteImpact = ref('')
const deleteCallback = ref<(() => Promise<unknown>) | null>(null)
const deleteBusy = ref(false)

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const [a, g, ap] = await Promise.all([
      objectsApi.listAddresses(),
      objectsApi.listGroups(),
      objectsApi.listApps(),
    ])
    addresses.value = a.data ?? []
    groups.value = g.data ?? []
    apps.value = ap.data ?? []
  } catch (err) {
    error.value = errorMessage(err)
  } finally {
    loading.value = false
  }
}

function addressValue(a: Address): string {
  switch (a.kind) {
    case 'subnet':
      return a.cidr ?? ''
    case 'range':
      return `${a.start_ip ?? ''} - ${a.end_ip ?? ''}`
    case 'fqdn':
      return a.domain ?? ''
    case 'geoip':
      return a.country_code ?? ''
    default:
      return ''
  }
}

function addressName(id: string): string {
  return addresses.value.find((a) => a.id === id)?.name ?? id
}

function actionLabel(action?: string): string {
  return action === 'direct' ? '直连' : '走代理'
}

function addressRefGroups(id: string): AddressGroup[] {
  return groups.value.filter((g) => g.member_ids.includes(id))
}

// —— 过滤与排序 ——
function matchKeyword(haystack: string): boolean {
  const kw = search.value.trim().toLowerCase()
  if (!kw) return true
  return haystack.toLowerCase().includes(kw)
}

function byNameOrRecent<T extends { name: string; updated_at?: string; created_at?: string }>(
  a: T,
  b: T,
): number {
  if (sortBy.value === 'recent') {
    const ta = Date.parse(a.updated_at || a.created_at || '') || 0
    const tb = Date.parse(b.updated_at || b.created_at || '') || 0
    return tb - ta
  }
  return a.name.localeCompare(b.name, 'zh-Hans-CN')
}

const visibleAddresses = computed(() =>
  addresses.value
    .filter((a) => kindFilter.value === 'all' || a.kind === kindFilter.value)
    .filter((a) => matchKeyword([a.name, a.desc ?? '', addressValue(a)].join(' ')))
    .slice()
    .sort(byNameOrRecent),
)
const visibleGroups = computed(() =>
  groups.value
    .filter((g) => matchKeyword([g.name, g.desc ?? ''].join(' ')))
    .slice()
    .sort(byNameOrRecent),
)
const visibleApps = computed(() =>
  apps.value
    .filter((a) => matchKeyword([a.name, a.desc ?? '', a.category ?? '', ...a.domains, ...a.subnets].join(' ')))
    .slice()
    .sort(byNameOrRecent),
)

const totalCount = computed(() => addresses.value.length + groups.value.length + apps.value.length)
const visibleCount = computed(() => {
  if (tab.value === 'addresses') return visibleAddresses.value.length
  if (tab.value === 'groups') return visibleGroups.value.length
  return visibleApps.value.length
})

function clearFilters() {
  search.value = ''
  kindFilter.value = 'all'
}

function openCreateAddress() {
  editingAddress.value = null
  addressOpen.value = true
}

function openEditAddress(a: Address) {
  editingAddress.value = a
  addressOpen.value = true
}

function openCreateGroup() {
  editingGroup.value = null
  groupOpen.value = true
}

function openEditGroup(g: AddressGroup) {
  editingGroup.value = g
  groupOpen.value = true
}

function openCreateApp() {
  editingApp.value = null
  appOpen.value = true
}

function openEditApp(a: AppEntry) {
  editingApp.value = a
  appOpen.value = true
}

function showRefs(a: Address) {
  const refs = addressRefGroups(a.id)
  refsTitle.value = `「${a.name}」被以下分组引用`
  refsItems.value = refs.length ? refs.map((g) => g.name) : ['（未被任何分组引用）']
  refsOpen.value = true
}

function confirmDelete(
  title: string,
  message: string,
  impact: string,
  fn: () => Promise<unknown>,
) {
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
    toastSuccess('已删除')
    await loadAll()
  } catch (err) {
    toastError(errorMessage(err))
  } finally {
    deleteBusy.value = false
  }
}

async function removeAddress(a: Address) {
  const refs = addressRefGroups(a.id).length
  confirmDelete(
    '删除地址对象',
    `确定删除「${a.name}」？`,
    refs > 0 ? `影响面：${refs} 个分组引用该地址，删除后会自动从其成员中移除。` : '影响面：当前无分组引用该地址。',
    () => objectsApi.deleteAddress(a.id),
  )
}

async function removeGroup(g: AddressGroup) {
  confirmDelete(
    '删除地址分组',
    `确定删除「${g.name}」？`,
    `影响面：该分组包含 ${g.member_ids.length} 个地址成员，删除分组不会删除地址对象本身。`,
    () => objectsApi.deleteGroup(g.id),
  )
}

async function removeApp(a: AppEntry) {
  confirmDelete(
    '删除应用条目',
    `确定删除「${a.name}」？`,
    `影响面：将移除其 ${a.domains.length} 条域名与 ${a.subnets.length} 条网段规则。`,
    () => objectsApi.deleteApp(a.id),
  )
}

async function saved() {
  toastSuccess('已保存')
  await loadAll()
}

onMounted(loadAll)
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>策略对象</h2>
        <p>本地维护地址对象、地址分组与应用条目，应用后会合并进 sing-box 路由规则。</p>
      </div>
      <div class="actions">
        <button class="ghost" :disabled="loading" @click="loadAll">刷新</button>
        <button class="ghost" @click="router.push('/policy/preview')">前往策略预览</button>
      </div>
    </header>

    <p v-if="error" class="error">{{ error }}</p>

    <nav class="tabs">
      <button :class="{ active: tab === 'addresses' }" @click="tab = 'addresses'">
        地址对象 ({{ addresses.length }})
      </button>
      <button :class="{ active: tab === 'groups' }" @click="tab = 'groups'">
        地址分组 ({{ groups.length }})
      </button>
      <button :class="{ active: tab === 'apps' }" @click="tab = 'apps'">
        应用条目 ({{ apps.length }})
      </button>
    </nav>

    <!-- 工具栏：搜索 / 筛选 / 排序 -->
    <div class="toolbar">
      <input v-model="search" class="search" type="search" placeholder="搜索名称、备注或值…" />
      <select v-if="tab === 'addresses'" v-model="kindFilter" class="filter">
        <option value="all">全部类型</option>
        <option value="subnet">网段</option>
        <option value="range">IP 范围</option>
        <option value="fqdn">域名</option>
        <option value="geoip">GeoIP</option>
      </select>
      <select v-model="sortBy" class="filter">
        <option value="name">按名称排序</option>
        <option value="recent">按最近更新</option>
      </select>
      <span class="count">
        显示 {{ visibleCount }} / {{ tab === 'addresses' ? addresses.length : tab === 'groups' ? groups.length : apps.length }}
      </span>
      <button v-if="search || kindFilter !== 'all'" class="link reset" @click="clearFilters">
        清除筛选
      </button>
    </div>

    <!-- Addresses -->
    <div v-if="tab === 'addresses'" class="panel">
      <div class="panel-head">
        <span>地址对象</span>
        <button @click="openCreateAddress">新建地址</button>
      </div>
      <table v-if="visibleAddresses.length" class="stack">
        <thead>
          <tr>
            <th>名称</th>
            <th>类型</th>
            <th>值</th>
            <th>动作</th>
            <th>引用</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in visibleAddresses" :key="a.id">
            <td data-label="名称">
              {{ a.name }}
              <div v-if="a.desc" class="sub">{{ a.desc }}</div>
            </td>
            <td data-label="类型"><span class="kind" :class="a.kind">{{ a.kind }}</span></td>
            <td data-label="值" class="mono">{{ addressValue(a) }}</td>
            <td data-label="动作">
              <span class="act" :class="a.action === 'direct' ? 'direct' : 'proxy'">{{ actionLabel(a.action) }}</span>
            </td>
            <td data-label="引用">
              <button class="link" @click="showRefs(a)">{{ addressRefGroups(a.id).length }} 个分组</button>
            </td>
            <td data-label="操作" class="row-actions">
              <button class="link" @click="openEditAddress(a)">编辑</button>
              <button class="link danger" @click="removeAddress(a)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else-if="addresses.length" class="empty">
        <p>没有匹配「{{ search }}」的地址对象。</p>
        <button class="link" @click="clearFilters">清除筛选</button>
      </div>
      <div v-else class="empty">
        <p>还没有地址对象。地址对象可以是网段、IP 范围、域名或 GeoIP，供分组与策略引用。</p>
        <button class="cta" @click="openCreateAddress">＋ 新建第一个地址对象</button>
      </div>
    </div>

    <!-- Groups -->
    <div v-else-if="tab === 'groups'" class="panel">
      <div class="panel-head">
        <span>地址分组</span>
        <button @click="openCreateGroup">新建分组</button>
      </div>
      <table v-if="visibleGroups.length" class="stack">
        <thead>
          <tr>
            <th>名称</th>
            <th>成员</th>
            <th>动作</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="g in visibleGroups" :key="g.id">
            <td data-label="名称">
              {{ g.name }}
              <div v-if="g.desc" class="sub">{{ g.desc }}</div>
            </td>
            <td data-label="成员">
              <div class="chips">
                <span v-for="id in g.member_ids.slice(0, 4)" :key="id" class="chip">{{ addressName(id) }}</span>
                <span v-if="g.member_ids.length > 4" class="chip more">+{{ g.member_ids.length - 4 }}</span>
                <span v-if="!g.member_ids.length" class="muted">—</span>
              </div>
            </td>
            <td data-label="动作">
              <span class="act" :class="g.action === 'direct' ? 'direct' : 'proxy'">{{ actionLabel(g.action) }}</span>
            </td>
            <td data-label="操作" class="row-actions">
              <button class="link" @click="openEditGroup(g)">编辑</button>
              <button class="link danger" @click="removeGroup(g)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else-if="groups.length" class="empty">
        <p>没有匹配「{{ search }}」的地址分组。</p>
        <button class="link" @click="clearFilters">清除筛选</button>
      </div>
      <div v-else class="empty">
        <p>还没有地址分组。把多个地址对象组合成一个分组，便于在策略中统一引用。</p>
        <button class="cta" @click="openCreateGroup">＋ 新建第一个分组</button>
      </div>
    </div>

    <!-- Apps -->
    <div v-else class="panel">
      <div class="panel-head">
        <span>应用条目</span>
        <button @click="openCreateApp">新建应用</button>
      </div>
      <table v-if="visibleApps.length" class="stack">
        <thead>
          <tr>
            <th>名称</th>
            <th>动作</th>
            <th>分类</th>
            <th>域名</th>
            <th>网段</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in visibleApps" :key="a.id">
            <td data-label="名称">
              {{ a.name }}
              <div v-if="a.desc" class="sub">{{ a.desc }}</div>
            </td>
            <td data-label="动作">
              <span class="act" :class="a.kind === 'direct' ? 'direct' : 'proxy'">{{ actionLabel(a.kind) }}</span>
            </td>
            <td data-label="分类">{{ a.category || '—' }}</td>
            <td data-label="域名" class="mono">{{ a.domains.length }} 条</td>
            <td data-label="网段" class="mono">{{ a.subnets.length }} 条</td>
            <td data-label="操作" class="row-actions">
              <button class="link" @click="openEditApp(a)">编辑</button>
              <button class="link danger" @click="removeApp(a)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else-if="apps.length" class="empty">
        <p>没有匹配「{{ search }}」的应用条目。</p>
        <button class="link" @click="clearFilters">清除筛选</button>
      </div>
      <div v-else class="empty">
        <p>还没有应用条目。应用条目可包含一组域名与网段，用于按应用分流。</p>
        <button class="cta" @click="openCreateApp">＋ 新建第一个应用</button>
      </div>
    </div>

    <AddressForm
      :open="addressOpen"
      :model="editingAddress"
      :existing="addresses"
      @close="addressOpen = false"
      @saved="saved"
    />
    <GroupForm
      :open="groupOpen"
      :model="editingGroup"
      :addresses="addresses"
      :existing="groups"
      @close="groupOpen = false"
      @saved="saved"
    />
    <AppForm
      :open="appOpen"
      :model="editingApp"
      :existing="apps"
      @close="appOpen = false"
      @saved="saved"
    />

    <!-- 引用查询 -->
    <AppModal :open="refsOpen" :title="refsTitle" :width="420" @close="refsOpen = false">
      <ul class="refs">
        <li v-for="(name, i) in refsItems" :key="i">{{ name }}</li>
      </ul>
      <div class="app-form-actions">
        <AppButton variant="ghost" @click="refsOpen = false">关闭</AppButton>
      </div>
    </AppModal>

    <!-- 删除确认弹窗 -->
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
.page {
  display: grid;
  gap: 12px;
}

.actions {
  display: flex;
  gap: 8px;
}

.tabs {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}

.tabs button {
  border: 1px solid var(--border);
  background: var(--panel);
  color: var(--text);
  border-radius: 6px;
  padding: 7px 12px;
  cursor: pointer;
}

.tabs button.active {
  background: var(--brand);
  border-color: var(--brand);
  color: #fff;
}

.toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.search,
.filter {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 7px 9px;
  background: var(--panel);
  color: var(--text);
}

.search {
  flex: 1 1 240px;
  min-width: 180px;
}

.count {
  color: var(--muted);
  font-size: 12px;
}

.reset {
  font-size: 12px;
}

.panel {
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 8px;
  overflow: hidden;
}

.panel-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 12px;
  border-bottom: 1px solid var(--border);
  font-weight: 600;
}

.panel-head button {
  border: 0;
  border-radius: 6px;
  padding: 7px 12px;
  color: #fff;
  background: var(--brand);
  cursor: pointer;
}

table {
  width: 100%;
  border-collapse: collapse;
}

th,
td {
  padding: 9px 12px;
  text-align: left;
  border-bottom: 1px solid var(--border);
}

th {
  font-size: 12px;
  color: var(--muted);
  background: color-mix(in srgb, var(--panel) 88%, var(--text) 12%);
}

tbody tr:hover {
  background: color-mix(in srgb, var(--panel) 94%, var(--brand) 6%);
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}

.sub {
  font-size: 11px;
  color: var(--muted);
  margin-top: 2px;
}

.kind {
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--brand-soft);
  color: var(--brand);
}

.act {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
}

.act.proxy {
  background: var(--brand-soft);
  color: var(--brand);
}

.act.direct {
  background: color-mix(in srgb, var(--ok) 14%, transparent);
  color: var(--ok);
}

.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.chip {
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--panel) 86%, var(--text) 14%);
  color: var(--text);
}

.chip.more {
  background: var(--brand-soft);
  color: var(--brand);
}

.muted {
  color: var(--muted);
}

.row-actions {
  display: flex;
  gap: 10px;
}

.link {
  border: 0;
  background: transparent;
  color: var(--brand);
  cursor: pointer;
  padding: 0;
}

.link.danger {
  color: var(--danger);
}

.empty {
  padding: 22px 18px;
  text-align: center;
  color: var(--muted);
  display: grid;
  gap: 8px;
  justify-items: center;
}

.empty p {
  margin: 0;
  max-width: 460px;
  line-height: 1.6;
}

.cta {
  border: 1px dashed var(--brand);
  background: transparent;
  color: var(--brand);
  border-radius: 6px;
  padding: 7px 14px;
  cursor: pointer;
}

.error {
  color: var(--danger);
}

.confirm-msg {
  margin: 0 0 8px;
  font-size: 14px;
  line-height: 1.6;
  color: var(--text);
}

.impact {
  margin: 0 0 16px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--warn);
  background: color-mix(in srgb, var(--warn) 10%, transparent);
  border-radius: 6px;
  padding: 8px 10px;
}

.refs {
  margin: 0 0 16px;
  padding-left: 18px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--text);
}

/* 移动端：表格降级为卡片（E19） */
@media (max-width: 768px) {
  table.stack thead {
    display: none;
  }

  table.stack,
  table.stack tbody,
  table.stack tr,
  table.stack td {
    display: block;
    width: 100%;
  }

  table.stack tr {
    border-bottom: 1px solid var(--border);
    padding: 6px 0;
  }

  table.stack td {
    border: 0;
    display: flex;
    justify-content: space-between;
    gap: 12px;
    padding: 5px 12px;
  }

  table.stack td::before {
    content: attr(data-label);
    color: var(--muted);
    font-size: 12px;
    flex: 0 0 auto;
  }

  table.stack td.row-actions {
    justify-content: flex-end;
  }
}
</style>
