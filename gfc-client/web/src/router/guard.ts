import type { Pinia } from 'pinia'
import type { RouteRecordRaw, Router } from 'vue-router'
import { getToken } from '@/utils/auth'
import { usePermissionStore } from '@/store/modules/permission'
import { useUserStore } from '@/store/modules/user'
import { notFoundRoute } from './routes/static'

const WHITE_LIST = ['/login', '/flash.html']

export function setupGuards(router: Router, pinia: Pinia) {
  router.beforeEach((to, _from, next) => {
    const token = getToken()

    if (!token && !WHITE_LIST.includes(to.path)) {
      next({ path: '/login', query: { redirect: to.fullPath } })
      return
    }

    if (to.path === '/login' && token) {
      next({ path: '/overview/dashboard' })
      return
    }

    const userStore = useUserStore(pinia)
    const permissionStore = usePermissionStore(pinia)

    if (token && !userStore.initialized) {
      userStore
        .bootstrap()
        .then(() => permissionStore.generateRoutes(userStore.permissions))
        .then(() => {
          permissionStore.dynamicRoutes.forEach((route) =>
            router.addRoute(route as RouteRecordRaw),
          )
          // catch-all 必须在动态路由之后注册，确保真实路由优先匹配
          if (!router.hasRoute('NotFound')) {
            router.addRoute(notFoundRoute as RouteRecordRaw)
          }
          // 传字符串路径（而非展开 to 对象），强制重新匹配刚注入的路由，
          // 避免首次登录时 to.matched 已指向 NotFound 而跳 404。
          next(to.fullPath)
        })
        .catch(() => next(to.fullPath))
      return
    }

    next()
  })
}
