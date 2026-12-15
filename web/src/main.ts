import { createApp } from 'vue'
import { createPinia } from 'pinia'
import './app/styles/style.css'
import './app/styles/appearance.css'
import { installAppearance } from './shared/presentation/appearance'
import App from './app/App.vue'
import Runtime from './features/runtime/Runtime.vue'

const disposeAppearance = installAppearance()
if (import.meta.hot) import.meta.hot.dispose(disposeAppearance)

// 运行态 /view/:slug 必须完全不加载管理端路由：createWebHashHistory 在模块加载时
// 会规范化 location.hash，把 #token=... 改写成 #/token=...，导致令牌解析失败。
if (/^\/view\/[a-z0-9][a-z0-9-]{0,79}$/.test(location.pathname)) {
  // 运行态入口在认证完成前不读取管理员 /settings（只读令牌没有该权限）。
  // 时区由令牌兑换响应或运行态响应头提供，读取失败时运行时页明确提示。
  createApp(Runtime).mount('#app')
} else {
  void (async () => {
    const { default: router } = await import('./app/router')
    createApp(App).use(createPinia()).use(router).mount('#app')
  })()
}
