<script setup lang="ts">
import ProtocolScaffold from '../components/ProtocolScaffold.vue'
</script>

<template>
  <ProtocolScaffold
    title="OpenVPN"
    description="OpenVPN 服务端/客户端预留页面。当前只展示盒子上的 OpenVPN 运行态，证书、配置和隧道维护将在后续版本开放。"
    stage="readonly"
    :service-keys="['openvpn-server', 'openvpn-client']"
    :features="[
      'OpenVPN 服务端与客户端隧道列表',
      'CA / 证书 / 密钥管理',
      '服务端配置下发与客户端配置导出',
      '策略路由引用与状态监控',
    ]"
  />
</template>
