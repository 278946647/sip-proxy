<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import type { MenuItem } from '@/router/types'

const props = defineProps<{ menus: MenuItem[]; mobileOpen?: boolean }>()
const emit = defineEmits<{ (e: 'close'): void }>()
const route = useRoute()
const collapsed = ref(false)
// 手风琴：同一时间只展开一个组（key = group path, value = true/false）
const openGroups = ref<Record<string, boolean>>({})

function isGroupActive(group: MenuItem) {
  return route.path === group.path || route.path.startsWith(`${group.path}/`)
}

function toggleGroup(path: string) {
  const willOpen = !openGroups.value[path]
  // 手风琴：只保留当前点击的组，其他一律关闭
  openGroups.value = willOpen ? { [path]: true } : {}
}

function isOpen(group: MenuItem) {
  // 手风琴只认 openGroups；路由变化时 watch 负责初始化 / 联动
  return openGroups.value[group.path] === true
}

// 路由变化 → 自动展开 active 组，关闭所有其他组
watch(
  () => route.path,
  () => {
    const activeGroup = props.menus.find(g => isGroupActive(g))
    // 不管之前是什么状态，路由一变 → 只有 active 组展开（手风琴）
    openGroups.value = activeGroup ? { [activeGroup.path]: true } : {}
  },
  { immediate: true },
)
</script>

<template>
  <aside class="sidebar" :class="{ collapsed, 'nav-open': mobileOpen }">
    <div class="brand">
      <span v-if="!collapsed">GFC Client</span>
      <span v-else>GFC</span>
      <button class="collapse-btn" @click="collapsed = !collapsed">{{ collapsed ? '>' : '<' }}</button>
    </div>
    <nav class="nav-tree">
      <div v-for="group in menus" :key="group.path" class="nav-group">
        <button
          class="nav-link nav-parent"
          :class="{ active: isGroupActive(group) }"
          @click="group.children?.length ? toggleGroup(group.path) : undefined"
        >
          <span class="nav-text">{{ group.title }}</span>
          <span v-if="group.children?.length && !collapsed" class="chevron">{{ isOpen(group) ? '▾' : '▸' }}</span>
        </button>
        <template v-if="group.children?.length && isOpen(group) && !collapsed">
          <router-link
            v-for="item in group.children"
            :key="`${group.path}-${item.path}`"
            class="nav-link nav-child"
            :to="`${group.path}/${item.path}`"
            @click="emit('close')"
          >
            {{ item.title }}
          </router-link>
        </template>
      </div>
    </nav>
  </aside>
</template>

<style scoped>
.sidebar {
  width: 232px;
  height: 100vh;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: #17202b;
  color: #d7dee8;
  border-right: 1px solid #0f172a;
  overflow: hidden;
  transition: width .16s ease;
}

.sidebar.collapsed {
  width: 64px;
}

.brand {
  min-height: 52px;
  flex-shrink: 0;
  padding: 12px 10px 12px 14px;
  font-size: 15px;
  font-weight: 700;
  border-bottom: 1px solid #263241;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.collapse-btn {
  border: 1px solid #334155;
  background: #0f172a;
  color: #cbd5e1;
  border-radius: 4px;
  width: 24px;
  height: 24px;
  cursor: pointer;
}

.nav-tree {
  padding: 6px;
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}

.nav-group {
  margin-bottom: 4px;
}

.nav-link {
  width: 100%;
  display: flex;
  align-items: center;
  border-radius: 3px;
  border: 0;
  text-align: left;
  color: inherit;
  background: transparent;
  cursor: pointer;
}

.nav-parent {
  font-weight: 600;
  padding: 9px 10px;
  color: #f1f5f9;
  justify-content: space-between;
}

.nav-child {
  margin-top: 2px;
  margin-left: 8px;
  font-size: 13px;
  color: #cbd5e1;
  padding: 7px 8px 7px 14px;
}

.nav-parent:hover,
.nav-child:hover {
  background: #223042;
}

.nav-parent.active {
  background: #1d4ed8;
}

.router-link-active {
  background: #1d4ed8;
  color: #fff;
}

.collapsed .nav-parent {
  justify-content: center;
  min-height: 38px;
}

.collapsed .nav-text {
  max-width: 44px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
}

/* 窄屏：侧边栏变为抽屉式覆盖层 */
@media (max-width: 1023px) {
  .sidebar,
  .sidebar.collapsed {
    position: fixed;
    top: 0;
    left: 0;
    bottom: 0;
    width: 232px;
    z-index: 50;
    transform: translateX(-100%);
    transition: transform .2s ease;
    box-shadow: 2px 0 12px rgba(0, 0, 0, .35);
  }
  .sidebar.nav-open,
  .sidebar.collapsed.nav-open {
    transform: translateX(0);
  }
  .collapse-btn {
    display: none;
  }
}
</style>
