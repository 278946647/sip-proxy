<script setup lang="ts">
import TunnelManager from '../components/TunnelManager.vue'
</script>

<template>
  <TunnelManager
    protocol="amneziawg"
    title="AmneziaWG 隧道"
    description="创建和维护 AmneziaWG 出站隧道，支持混淆参数。系统默认代理出口 awg0 在此只读展示。"
    show-system
  />
</template>
