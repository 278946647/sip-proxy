<script setup lang="ts">
import TunnelManager from '../components/TunnelManager.vue'
</script>

<template>
  <TunnelManager
    protocol="wireguard"
    title="WireGuard 隧道"
    description="创建和维护 WireGuard 出站隧道。每条隧道自动分配独立 fwmark / table / ip rule，并可在策略路由中作为「指定隧道」动作引用。"
  />
</template>
