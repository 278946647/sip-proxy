<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { usePermissionStore } from '@/store/modules/permission'
import Sidebar from './components/Sidebar.vue'
import HeaderBar from './components/HeaderBar.vue'
import FooterStatus from './components/FooterStatus.vue'
import BackToTop from './components/BackToTop.vue'

const route = useRoute()
const permissionStore = usePermissionStore()

const title = computed(() => (route.meta.title as string) || 'GFC Client')
const mobileNavOpen = ref(false)
// 右侧内容区滚动容器：回到顶部 / 切页回顶都只作用于它
const contentRef = ref<HTMLElement | null>(null)

watch(() => route.fullPath, () => {
  // 路由变化时自动收起移动端抽屉
  mobileNavOpen.value = false
  // 切换菜单时内容区回到顶部，不保留上一页滚动深度
  if (contentRef.value) contentRef.value.scrollTop = 0
})
</script>

<template>
  <div class="layout-shell">
    <Sidebar :menus="permissionStore.menus" :mobile-open="mobileNavOpen" @close="mobileNavOpen = false" />
    <div v-if="mobileNavOpen" class="nav-backdrop" @click="mobileNavOpen = false"></div>
    <div class="layout-main">
      <HeaderBar :title="title" @toggle-mobile-nav="mobileNavOpen = !mobileNavOpen" />
      <main class="layout-content" ref="contentRef">
        <router-view />
      </main>
      <FooterStatus />
    </div>
    <BackToTop :target="contentRef" />
  </div>
</template>

<style scoped>
/* 三段式固定布局：外壳固定一屏，body 不再滚动 */
.layout-shell {
  display: flex;
  height: 100vh;
  overflow: hidden;
}

.layout-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  flex: 1;
}

/* 只有内容区滚动；顶栏 / 底栏 flex-shrink:0 固定 */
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
