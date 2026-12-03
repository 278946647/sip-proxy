<script setup lang="ts">
defineProps<{
  label: string
  required?: boolean
  hint?: string
  error?: string
}>()
</script>

<template>
  <div class="app-field">
    <label>
      {{ label }}
      <span v-if="required" class="app-field-required">*</span>
    </label>
    <slot />
    <p v-if="error" class="app-field-error">{{ error }}</p>
    <p v-else-if="hint" class="app-field-hint">{{ hint }}</p>
  </div>
</template>

<style scoped>
.app-field {
  display: grid;
  gap: 4px;
}

label {
  font-size: 12px;
  color: var(--muted);
}

.app-field-required {
  color: var(--danger);
  margin-left: 2px;
}

.app-field-error {
  margin: 0;
  font-size: 12px;
  color: var(--danger);
}

.app-field-hint {
  margin: 0;
  font-size: 12px;
  color: var(--muted);
}
</style>
