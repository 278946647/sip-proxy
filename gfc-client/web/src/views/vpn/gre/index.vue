<script setup lang="ts">
import ProtocolScaffold from '../components/ProtocolScaffold.vue'
</script>

<template>
  <ProtocolScaffold
    title="GRE"
    description="GRE 隧道预留页面。页面、菜单和交互位置已保留，后端有能力接入后可在此增删改隧道。"
    stage="planned"
    :features="[
      '点对点 GRE 隧道创建与删除',
      '本地/远端地址与 keepalive 配置',
      '隧道状态与流量统计',
      '策略路由引用与路由自动下发',
    ]"
  />
</template>
