<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title?: string
    width?: number
    closeOnMask?: boolean
  }>(),
  { width: 460, closeOnMask: true },
)

const emit = defineEmits<{ (e: 'close'): void }>()

function requestClose() {
  emit('close')
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') requestClose()
}

function bind() {
  document.addEventListener('keydown', onKeydown)
  document.body.style.overflow = 'hidden'
}

function unbind() {
  document.removeEventListener('keydown', onKeydown)
  document.body.style.overflow = ''
}

watch(
  () => props.open,
  (open) => (open ? bind() : unbind()),
  { immediate: true },
)

onBeforeUnmount(unbind)
</script>

<template>
  <div v-if="open" class="app-modal-mask" @click.self="closeOnMask && requestClose()">
    <div
      class="app-modal-card"
      role="dialog"
      aria-modal="true"
      :style="{ width: `min(${width}px, 100%)` }"
    >
      <header class="app-modal-head">
        <h3>{{ title }}</h3>
        <button type="button" class="app-modal-close" aria-label="关闭" @click="requestClose">×</button>
      </header>
      <div class="app-modal-body">
        <slot />
      </div>
    </div>
  </div>
</template>

<style scoped>
.app-modal-mask {
  position: fixed;
  inset: 0;
  z-index: 50;
  display: grid;
  place-items: center;
  padding: 20px;
  background: rgba(15, 23, 42, 0.45);
  animation: app-modal-fade 0.12s ease-out;
}

.app-modal-card {
  max-height: 90vh;
  display: flex;
  flex-direction: column;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  box-shadow: 0 18px 48px rgba(15, 23, 42, 0.18);
  animation: app-modal-pop 0.14s ease-out;
}

.app-modal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 16px 10px;
  border-bottom: 1px solid var(--border);
}

.app-modal-head h3 {
  margin: 0;
  font-size: 15px;
}

.app-modal-close {
  border: 0;
  background: transparent;
  color: var(--muted);
  font-size: 20px;
  line-height: 1;
  cursor: pointer;
  padding: 0 2px;
}

.app-modal-close:hover {
  color: var(--text);
}

.app-modal-body {
  padding: 14px 16px 16px;
  overflow: auto;
}

@keyframes app-modal-fade {
  from {
    opacity: 0;
  }
}

@keyframes app-modal-pop {
  from {
    opacity: 0;
    transform: translateY(6px) scale(0.985);
  }
}
</style>
