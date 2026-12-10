<script setup lang="ts">
import CustomerBoard from '@/components/customer/CustomerBoard.vue'
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h2>客户看板</h2>
        <p>
          面向客户的常用应用分流、实时连接与活动接口流量。应用分流与「策略 → 策略路由」共用同一份配置；
          :80 刷码页展示同一看板，连接与流量只读，应用分流可编辑。
        </p>
      </div>
    </header>
    <CustomerBoard />
  </section>
</template>

<style scoped>
.page { display: grid; gap: 14px; min-width: 0; }
</style>
