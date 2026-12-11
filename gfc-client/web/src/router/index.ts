import { createRouter, createWebHashHistory, type RouteRecordRaw, type Router } from 'vue-router'
import type { Pinia } from 'pinia'
import { staticRoutes } from './routes/static'
import { setupGuards } from './guard'

const router = createRouter({
  // hash 路由：无论挂在盒子根路径还是平台 /remote/{id}/web/ 前缀下都不需要服务端改写。
  history: createWebHashHistory(),
  routes: staticRoutes as unknown as RouteRecordRaw[],
})

export function setupRouterGuards(instance: Router, pinia: Pinia) {
  setupGuards(instance, pinia)
}

export default router
