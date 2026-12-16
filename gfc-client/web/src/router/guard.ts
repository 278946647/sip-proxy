import type { Pinia } from 'pinia'
import type { RouteRecordRaw, Router } from 'vue-router'
import { getToken } from '@/utils/auth'
import { usePermissionStore } from '@/store/modules/permission'
import { useUserStore } from '@/store/modules/user'
import { notFoundRoute } from './routes/static'

const WHITE_LIST = ['/login', '/flash.html']

// 盒子 :80 的 flash 监听把 index.html 直接返回给 /flash.html。hash 路由在
// 页面加载时若没有 hash（或残留了上一次的 #/login），会先解析成 "/" →
// /overview/dashboard，再被守卫踢到登录页。必须在任何鉴权判断之前把它
// 强行拉回 /flash.html，否则客户看板/刷码页永远看不到。
function isFlashEntry(): boolean {
  return typeof window !== 'undefined' && /\/flash\.html$/.test(window.location.pathname)
}

export function setupGuards(router: Router, pinia: Pinia) {
  router.beforeEach((to, _from, next) => {
    if (isFlashEntry() && to.path !== '/flash.html') {
      next({ path: '/flash.html', replace: true })
      return
    }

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
