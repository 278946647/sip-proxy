<script setup lang="ts">
import { ref, watch, onBeforeUnmount, type PropType } from 'vue'

const props = defineProps({
  // 滚动容器（右侧内容区），只监听它，不影响侧栏 / 顶栏
  target: { type: Object as PropType<HTMLElement | null>, default: null },
  threshold: { type: Number, default: 240 },
})

const visible = ref(false)
let el: HTMLElement | null = null

function onScroll() {
  visible.value = !!el && el.scrollTop > props.threshold
}

function attach(node: HTMLElement | null) {
  if (el) el.removeEventListener('scroll', onScroll)
  el = node
  if (el) {
    el.addEventListener('scroll', onScroll, { passive: true })
    onScroll()
  }
}

watch(() => props.target, (node) => attach(node), { immediate: true })

onBeforeUnmount(() => { if (el) el.removeEventListener('scroll', onScroll) })

function backToTop() {
  el?.scrollTo({ top: 0, behavior: 'smooth' })
}
</script>

<template>
  <button
    v-show="visible"
    class="back-to-top"
    title="回到顶部"
    aria-label="回到顶部"
    @click="backToTop"
  >
    <svg class="rocket" viewBox="0 0 24 24" fill="none" stroke="currentColor"
      stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09z" />
      <path d="m12 15-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2z" />
      <path d="M9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0" />
      <path d="M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5" />
    </svg>
    <span class="tip">回到顶部</span>
  </button>
</template>

<style scoped>
.back-to-top {
  position: fixed;
  right: 24px;
  bottom: 64px;
  z-index: 45;
  display: inline-flex;
  align-items: center;
  gap: 0;
  height: 44px;
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: 22px;
  background: var(--brand);
  color: #fff;
  cursor: pointer;
  box-shadow: 0 6px 18px rgba(37, 99, 235, 0.35);
  overflow: hidden;
  transition: gap 0.18s ease, box-shadow 0.18s ease, transform 0.18s ease;
  animation: backtotop-in 0.18s ease-out;
}

.back-to-top:hover {
  gap: 8px;
  transform: translateY(-2px);
  box-shadow: 0 10px 24px rgba(37, 99, 235, 0.45);
}

.rocket {
  width: 22px;
  height: 22px;
  flex-shrink: 0;
}

/* 悬停时展开的文字提示 */
.tip {
  max-width: 0;
  opacity: 0;
  white-space: nowrap;
  font-size: 13px;
  transition: max-width 0.2s ease, opacity 0.2s ease;
}

.back-to-top:hover .tip {
  max-width: 80px;
  opacity: 1;
}

@keyframes backtotop-in {
  from {
    opacity: 0;
    transform: translateY(8px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .back-to-top {
    animation: none;
    transition: none;
  }
}
</style>
