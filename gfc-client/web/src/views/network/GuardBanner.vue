<script setup lang="ts">
defineProps<{
  summary: string
  secondsLeft: number
  busy: boolean
}>()
const emit = defineEmits<{ confirm: []; rollback: [] }>()
</script>

<template>
  <div class="pending-banner">
    <span class="dot"></span>
    <div class="pending-text">
      <strong>待确认的网络变更：</strong>{{ summary }}
      <span class="countdown">剩余 {{ secondsLeft }}s</span>
    </div>
    <div class="pending-actions">
      <button class="primary" :disabled="busy" @click="emit('confirm')">确认连通正常</button>
      <button class="danger" :disabled="busy" @click="emit('rollback')">回滚</button>
    </div>
  </div>
</template>

<style scoped>
.pending-banner {
  display: flex; align-items: center; gap: 12px; flex-wrap: wrap;
  background: #fffbeb; border: 1px solid #fde68a; border-radius: 8px; padding: 10px 14px;
}
.dot { width: 8px; height: 8px; border-radius: 50%; background: #f59e0b; flex: none; }
.pending-text { flex: 1; min-width: 220px; font-size: 13px; color: #92400e; }
.countdown { margin-left: 8px; font-weight: 600; }
.pending-actions { display: flex; gap: 8px; }
.primary { background: #0069d6; color: #fff; border: none; border-radius: 6px; padding: 6px 12px; cursor: pointer; }
.danger { background: #fff; color: #b91c1c; border: 1px solid #fca5a5; border-radius: 6px; padding: 6px 12px; cursor: pointer; }
button:disabled { opacity: .6; cursor: not-allowed; }
</style>
