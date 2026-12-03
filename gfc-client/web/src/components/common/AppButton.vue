<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(
  defineProps<{
    variant?: 'primary' | 'ghost' | 'danger'
    type?: 'button' | 'submit' | 'reset'
    loading?: boolean
    disabled?: boolean
    block?: boolean
  }>(),
  { variant: 'primary', type: 'button', loading: false, disabled: false, block: false },
)

const isDisabled = computed(() => props.disabled || props.loading)
const classes = computed(() => [
  'app-btn',
  `app-btn-${props.variant}`,
  { 'app-btn-block': props.block },
])
</script>

<template>
  <button :type="type" :class="classes" :disabled="isDisabled">
    <span v-if="loading" class="app-btn-spinner" aria-hidden="true"></span>
    <slot />
  </button>
</template>

<style scoped>
.app-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  border: 0;
  border-radius: 6px;
  padding: 8px 14px;
  font-size: 13px;
  line-height: 1.2;
  cursor: pointer;
  transition: filter 0.15s, opacity 0.15s;
}

.app-btn:disabled {
  opacity: 0.6;
  cursor: default;
}

.app-btn:not(:disabled):hover {
  filter: brightness(0.95);
}

.app-btn-primary {
  color: #fff;
  background: var(--brand);
}

.app-btn-ghost {
  color: var(--brand);
  background: var(--brand-soft, #e8efff);
}

.app-btn-danger {
  color: #fff;
  background: var(--danger);
}

.app-btn-block {
  width: 100%;
}

.app-btn-spinner {
  width: 12px;
  height: 12px;
  border: 2px solid currentColor;
  border-right-color: transparent;
  border-radius: 50%;
  animation: app-btn-spin 0.7s linear infinite;
}

@keyframes app-btn-spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
