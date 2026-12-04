<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { usePermissionStore } from '@/store/modules/permission'
import Sidebar from './components/Sidebar.vue'
import HeaderBar from './components/HeaderBar.vue'
import FooterStatus from './components/FooterStatus.vue'

const route = useRoute()
const permissionStore = usePermissionStore()

const title = computed(() => (route.meta.title as string) || 'GFC Client')
const mobileNavOpen = ref(false)
// 路由变化时自动收起移动端抽屉
watch(() => route.fullPath, () => { mobileNavOpen.value = false })
</script>

<template>
  <div class="layout-shell">
    <Sidebar :menus="permissionStore.menus" :mobile-open="mobileNavOpen" @close="mobileNavOpen = false" />
    <div v-if="mobileNavOpen" class="nav-backdrop" @click="mobileNavOpen = false"></div>
    <div class="layout-main">
      <HeaderBar :title="title" @toggle-mobile-nav="mobileNavOpen = !mobileNavOpen" />
      <main class="layout-content">
        <router-view />
      </main>
      <FooterStatus />
    </div>
  </div>
</template>

<style scoped>
.layout-shell {
  display: flex;
  min-height: 100%;
}

.layout-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
}

.layout-content {
  padding: 16px;
  overflow: auto;
  min-height: 0;
  flex: 1;
}

.nav-backdrop {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.45);
  z-index: 40;
}
</style>
