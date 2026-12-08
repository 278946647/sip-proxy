<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { removeToken } from '@/utils/auth'
import { get } from '@/api/http'
import { toastSuccess, toastError } from '@/utils/toast'
import { toggleTheme } from '@/utils/theme'

const props = defineProps<{ title: string }>()
const emit = defineEmits<{ (e: 'toggle-mobile-nav'): void }>()
const route = useRoute()
const router = useRouter()

const flashHref = computed(() => `http://${window.location.hostname}/gfc/activate.html`)

// ---- 面包屑 ----
const breadcrumbs = computed(() => {
  const matched = route.matched.filter(r => r.meta?.title)
  return matched.map(r => ({
    title: r.meta.title as string,
    path: r.path,
    isLast: r === matched[matched.length - 1],
  }))
})

// ---- 设备连接状态 ----
const online = ref<boolean | null>(null)
let healthTimer: ReturnType<typeof setInterval> | null = null

async function checkHealth() {
  try {
    const res = await get<{ ok: boolean }>('/health')
    online.value = res.ok !== false
  } catch {
    online.value = false
  }
}

// ---- 用户菜单 ----
const userMenuOpen = ref(false)
const isDark = ref(document.documentElement.dataset.theme === 'dark')

function onToggleTheme() {
  const next = toggleTheme()
  isDark.value = next === 'dark'
}
function toggleUserMenu() {
  userMenuOpen.value = !userMenuOpen.value
}
function closeUserMenu() {
  userMenuOpen.value = false
}

function logout() {
  removeToken()
  router.push('/login')
  toastSuccess('已退出登录')
}

function changePassword() {
  closeUserMenu()
  router.push('/maintenance/settings?tab=password')
}

// 点击外部关闭下拉
function onClickOutside(e: MouseEvent) {
  const target = e.target as HTMLElement
  if (!target.closest('.user-menu-wrap')) {
    closeUserMenu()
  }
}

onMounted(() => {
  checkHealth()
  healthTimer = setInterval(checkHealth, 10000)
  document.addEventListener('click', onClickOutside)
})

onBeforeUnmount(() => {
  if (healthTimer) clearInterval(healthTimer)
  document.removeEventListener('click', onClickOutside)
})
</script>

<template>
  <header class="header">
    <div class="left">
      <button class="nav-toggle" @click="emit('toggle-mobile-nav')" aria-label="打开菜单">☰</button>
      <!-- 面包屑 -->
      <nav class="breadcrumb" v-if="breadcrumbs.length > 1">
        <template v-for="(item, i) in breadcrumbs" :key="item.path">
          <span v-if="i > 0" class="sep">/</span>
          <router-link
            v-if="!item.isLast"
            :to="item.path"
            class="crumb-link"
          >{{ item.title }}</router-link>
          <span v-else class="crumb-current">{{ item.title }}</span>
        </template>
      </nav>
      <span v-else class="title">{{ props.title }}</span>
    </div>

    <div class="right">
      <!-- 设备连接状态 -->
      <div class="status-indicator" :class="{ online: online === true, offline: online === false }">
        <span class="dot"></span>
        <span class="status-text">{{ online === null ? '检测中' : online ? '在线' : '离线' }}</span>
      </div>

      <a :href="flashHref" target="_blank" rel="noreferrer" class="ext-link">外部激活页</a>

      <button
        class="theme-toggle"
        :aria-label="isDark ? '切换到浅色模式' : '切换到深色模式'"
        :title="isDark ? '切换到浅色模式' : '切换到深色模式'"
        @click="onToggleTheme"
      >
        {{ isDark ? '☀' : '☾' }}
      </button>

      <!-- 用户下拉菜单 -->
      <div class="user-menu-wrap">
        <button class="user-btn" @click="toggleUserMenu">
          <span class="user-avatar">A</span>
          <span class="user-name">Admin</span>
          <span class="arrow" :class="{ open: userMenuOpen }">▾</span>
        </button>
        <div v-if="userMenuOpen" class="user-dropdown">
          <button class="dropdown-item" @click="changePassword">修改密码</button>
          <div class="dropdown-divider"></div>
          <button class="dropdown-item danger" @click="logout">退出登录</button>
        </div>
      </div>
    </div>
  </header>
</template>

<style scoped>
.header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 0 16px;
  height: 52px;
  background: var(--panel);
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
}

.left {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.title {
  font-size: 16px;
  font-weight: 600;
}

/* 面包屑 */
.breadcrumb {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
}

.sep {
  color: var(--muted);
  margin: 0 2px;
}

.crumb-link {
  color: var(--muted);
  text-decoration: none;
}

.crumb-link:hover {
  color: var(--brand);
}

.crumb-current {
  color: var(--text);
  font-weight: 500;
}

.right {
  display: flex;
  align-items: center;
  gap: 16px;
}

/* 连接状态 */
.status-indicator {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--muted);
}

.status-indicator .dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #9ca3af;
}

.status-indicator.online .dot {
  background: var(--ok);
  box-shadow: 0 0 4px var(--ok);
}

.status-indicator.offline .dot {
  background: var(--danger);
}

.status-indicator.online {
  color: var(--ok);
}

.status-indicator.offline {
  color: var(--danger);
}

.ext-link {
  font-size: 13px;
  color: var(--muted);
  text-decoration: none;
}

.ext-link:hover {
  color: var(--brand);
}

/* 用户菜单 */
.user-menu-wrap {
  position: relative;
}

.user-btn {
  display: flex;
  align-items: center;
  gap: 8px;
  border: 1px solid var(--border);
  background: var(--panel);
  color: var(--text);
  border-radius: 6px;
  padding: 5px 10px;
  cursor: pointer;
  font-size: 13px;
}

.theme-toggle {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border: 1px solid var(--border);
  background: var(--panel);
  color: var(--text);
  border-radius: 6px;
  cursor: pointer;
  font-size: 15px;
  line-height: 1;
}

.theme-toggle:hover {
  border-color: var(--brand);
  color: var(--brand);
}

.user-btn:hover {
  border-color: var(--brand);
}

.user-avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border-radius: 50%;
  background: var(--brand);
  color: #fff;
  font-size: 12px;
  font-weight: 600;
}

.user-name {
  font-weight: 500;
}

.arrow {
  font-size: 10px;
  transition: transform 0.2s;
}

.arrow.open {
  transform: rotate(180deg);
}

.user-dropdown {
  position: absolute;
  top: calc(100% + 6px);
  right: 0;
  min-width: 140px;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 8px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.12);
  padding: 4px;
  z-index: 60;
  animation: dropdown-in 0.12s ease-out;
}

.dropdown-item {
  display: block;
  width: 100%;
  text-align: left;
  border: 0;
  background: transparent;
  padding: 8px 12px;
  border-radius: 4px;
  cursor: pointer;
  font-size: 13px;
  color: var(--text);
}

.dropdown-item:hover {
  background: var(--bg);
}

.dropdown-item.danger {
  color: var(--danger);
}

.dropdown-item.danger:hover {
  background: color-mix(in srgb, var(--danger) 10%, transparent);
}

.dropdown-divider {
  height: 1px;
  background: var(--border);
  margin: 4px 8px;
}

@keyframes dropdown-in {
  from {
    opacity: 0;
    transform: translateY(-4px);
  }
}

.nav-toggle {
  display: none;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border: 1px solid var(--border);
  background: var(--panel);
  border-radius: 6px;
  cursor: pointer;
  font-size: 16px;
  line-height: 1;
  color: var(--text);
}

@media (max-width: 1023px) {
  .nav-toggle {
    display: inline-flex;
  }
}
</style>
