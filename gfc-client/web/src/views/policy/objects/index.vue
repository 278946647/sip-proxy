<script setup lang="ts">
import { onMounted, ref } from 'vue'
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

const addressOpen = ref(false)
const groupOpen = ref(false)
const appOpen = ref(false)
const editingAddress = ref<Address | null>(null)
const editingGroup = ref<AddressGroup | null>(null)
const editingApp = ref<AppEntry | null>(null)

// 删除确认弹窗
const deleteOpen = ref(false)
const deleteTitle = ref('')
const deleteMessage = ref('')
const deleteCallback = ref<(() => Promise<void>) | null>(null)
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

function confirmDelete(title: string, message: string, fn: () => Promise<void>) {
  deleteTitle.value = title
  deleteMessage.value = message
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
  confirmDelete(
    '删除地址对象',
    `确定删除「${a.name}」？引用它的分组会自动移除该成员。`,
    () => objectsApi.deleteAddress(a.id),
  )
}

async function removeGroup(g: AddressGroup) {
  confirmDelete(
    '删除地址分组',
    `确定删除「${g.name}」？`,
    () => objectsApi.deleteGroup(g.id),
  )
}

async function removeApp(a: AppEntry) {
  confirmDelete(
    '删除应用条目',
    `确定删除「${a.name}」？`,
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

    <!-- Addresses -->
    <div v-if="tab === 'addresses'" class="panel">
      <div class="panel-head">
        <span>地址对象</span>
        <button @click="openCreateAddress">新建地址</button>
      </div>
      <table v-if="addresses.length">
        <thead>
          <tr>
            <th>名称</th>
            <th>类型</th>
            <th>值</th>
            <th>动作</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in addresses" :key="a.id">
            <td>{{ a.name }}</td>
            <td>{{ a.kind }}</td>
            <td class="mono">{{ addressValue(a) }}</td>
            <td>{{ actionLabel(a.action) }}</td>
            <td class="row-actions">
              <button class="link" @click="openEditAddress(a)">编辑</button>
              <button class="link danger" @click="removeAddress(a)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">暂无地址对象</p>
    </div>

    <!-- Groups -->
    <div v-else-if="tab === 'groups'" class="panel">
      <div class="panel-head">
        <span>地址分组</span>
        <button @click="openCreateGroup">新建分组</button>
      </div>
      <table v-if="groups.length">
        <thead>
          <tr>
            <th>名称</th>
            <th>成员</th>
            <th>动作</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="g in groups" :key="g.id">
            <td>{{ g.name }}</td>
            <td>{{ g.member_ids.map(addressName).join(', ') || '—' }}</td>
            <td>{{ actionLabel(g.action) }}</td>
            <td class="row-actions">
              <button class="link" @click="openEditGroup(g)">编辑</button>
              <button class="link danger" @click="removeGroup(g)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">暂无地址分组</p>
    </div>

    <!-- Apps -->
    <div v-else class="panel">
      <div class="panel-head">
        <span>应用条目</span>
        <button @click="openCreateApp">新建应用</button>
      </div>
      <table v-if="apps.length">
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
          <tr v-for="a in apps" :key="a.id">
            <td>{{ a.name }}</td>
            <td>{{ actionLabel(a.kind) }}</td>
            <td>{{ a.category || '—' }}</td>
            <td>{{ a.domains.length }}</td>
            <td>{{ a.subnets.length }}</td>
            <td class="row-actions">
              <button class="link" @click="openEditApp(a)">编辑</button>
              <button class="link danger" @click="removeApp(a)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">暂无应用条目</p>
    </div>

    <AddressForm
      :open="addressOpen"
      :model="editingAddress"
      @close="addressOpen = false"
      @saved="saved"
    />
    <GroupForm
      :open="groupOpen"
      :model="editingGroup"
      :addresses="addresses"
      @close="groupOpen = false"
      @saved="saved"
    />
    <AppForm :open="appOpen" :model="editingApp" @close="appOpen = false" @saved="saved" />

    <!-- 删除确认弹窗 -->
    <AppModal :open="deleteOpen" :title="deleteTitle" :width="380" @close="deleteOpen = false">
      <p class="confirm-msg">{{ deleteMessage }}</p>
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

.page-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
}

h2,
p {
  margin: 0;
}

p {
  margin-top: 4px;
  color: var(--muted);
}

.actions {
  display: flex;
  gap: 8px;
}

.tabs {
  display: flex;
  gap: 6px;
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
  color: #334155;
  background: #f8fafc;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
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
  padding: 18px;
  text-align: center;
  color: var(--muted);
}

.error {
  color: var(--danger);
}

.confirm-msg {
  margin: 0 0 16px;
  font-size: 14px;
  line-height: 1.6;
  color: var(--text);
}
</style>
