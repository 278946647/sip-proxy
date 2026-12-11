import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router, { setupRouterGuards } from './router'
import { vAuth } from '@/directives/auth'
import { initTheme } from '@/utils/theme'
import './styles/index.css'

initTheme()

// 盒子 flash 模式在 :80 直接返回 /flash.html；hash 路由下补上 #/flash.html，
// 否则会被当成根路由跳转到仪表盘。
if (typeof window !== 'undefined' && /\/flash\.html$/.test(window.location.pathname) && !window.location.hash) {
  window.location.hash = '#/flash.html'
}

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
app.use(router)
app.directive('auth', vAuth)
setupRouterGuards(router, pinia)

app.mount('#app')
