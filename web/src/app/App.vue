<script setup lang="ts">
import { nextTick, computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { ArrowDown, Expand, Fold, Monitor, Platform, Setting, SwitchButton } from '@element-plus/icons-vue'
import { useRoute } from 'vue-router'
import { confirmDiscardScene } from '../features/screens/draftGuard'
import { request, setCsrf } from '../shared/api/client'
import { loadConfiguredTimeZone } from '../shared/time/timeZone'
import { resolveNav } from './navigation'
import PrimaryNavLinks from './PrimaryNavLinks.vue'
import QuickPointSearch from './QuickPointSearch.vue'
import AppModal from '../components/ui/AppModal.vue'
import AppearancePicker from '../components/AppearancePicker.vue'
import LoginArtwork from '../components/LoginArtwork.vue'
import WorkbenchFeedback from '../components/ui/WorkbenchFeedback.vue'

const route = useRoute()
const initialized = ref(true), authenticated = ref(false), user = ref(''), loading = ref(true), busy = ref(false), error = ref('')
const authTransition = ref(false)
const bootError = ref('')
const browserOnline = ref(window.navigator.onLine)
const browserReconnected = ref(false)
let browserNetworkNotice: number|undefined
function updateBrowserNetwork() {
  window.clearTimeout(browserNetworkNotice)
  const restored = !browserOnline.value && window.navigator.onLine
  browserOnline.value = window.navigator.onLine
  browserReconnected.value = restored
  if (restored) browserNetworkNotice = window.setTimeout(() => { browserReconnected.value = false }, 5000)
}
let bootInFlight = false
const login = reactive({ username: '', password: '', confirm: '' })
const loginIssue = ref<'password'|'confirmation'|''>('')
const setupPassword = ref<HTMLInputElement|null>(null)
const confirmPassword = ref<HTMLInputElement|null>(null)
function clearLoginError() { error.value = ''; loginIssue.value = '' }
function recheckInitialization() {
  if (busy.value || initialized.value) return
  clearLoginError()
  login.password = ''
  login.confirm = ''
  void boot()
}
const current = computed(() => resolveNav(route.path))
const fullscreen = computed(() => route.meta.fullscreen === true)
const showDetailCrumb = computed(() => !!current.value.detail)
const contextItems = computed(() => current.value.section.items.filter(item => !item.hidden))
// 组态管理虽只有一个范围内入口，参考界面仍保留可视化二级栏。
const showContextNav = computed(() => contextItems.value.length > 1 || current.value.section.key === 'scada')
const contextGroups = computed(() => Array.from(new Set(contextItems.value.map(item => item.group || ''))))
const expandedGroup = ref('')
const contextHidden = ref(false)
const contextNav = ref<HTMLElement | null>(null)
// 深链或收起后重新展开时，只滚动二级导航，保持工作区位置和输入焦点。
watch([contextNav, () => current.value.item.key, contextHidden], () => {
  const nav = contextNav.value
  if (!nav || contextHidden.value || nav.scrollWidth <= nav.clientWidth) return
  const active = nav.querySelector('.nav-secondary-item.active')
  if (!active) return
  const bounds = nav.getBoundingClientRect()
  const item = active.getBoundingClientRect()
  if (item.right > bounds.right) nav.scrollLeft += item.right - bounds.right
  else if (item.left < bounds.left) nav.scrollLeft -= bounds.left - item.left
}, { flush: 'post' })
watch(() => route.path, () => {
  expandedGroup.value = current.value.item.group || ''
  contextHidden.value = false
}, { immediate: true })
const compactMedia = window.matchMedia('(max-width: 1440px)')
const compactViewport = ref(compactMedia.matches)
const narrowMenuMedia = window.matchMedia('(max-width: 640px)')
const narrowMenu = ref(narrowMenuMedia.matches), mobileMenuOpen = ref(false)
const primaryNavToggle = ref<HTMLButtonElement|null>(null), mobileNavClose = ref<HTMLButtonElement|null>(null)
const primaryNavChoice = ref<boolean | null>(null)
const primaryNavCollapsed = computed(() => narrowMenu.value || (primaryNavChoice.value ?? compactViewport.value))
const primaryNavExpanded = computed(() => narrowMenu.value ? mobileMenuOpen.value : !primaryNavCollapsed.value)
function updateCompactViewport(event: MediaQueryListEvent) { compactViewport.value = event.matches }
function closeMobileMenu() {
  if (!mobileMenuOpen.value) return
  mobileMenuOpen.value = false
  // Choosing a route can update the shell in the same render. Restore focus
  // after that render, once the native dialog is no longer in the top layer.
  void nextTick(() => {
    if (narrowMenu.value && !mobileMenuOpen.value) primaryNavToggle.value?.focus({ preventScroll: true })
  })
}
function updateNarrowMenu(event: MediaQueryListEvent) {
  narrowMenu.value = event.matches
  if (!event.matches) closeMobileMenu()
}
function togglePrimaryNav() {
  if (narrowMenu.value) {
    mobileMenuOpen.value = true
    void nextTick(() => {
      if (mobileMenuOpen.value) mobileNavClose.value?.focus({ preventScroll: true })
    })
  } else primaryNavChoice.value = !primaryNavCollapsed.value
}
watch(() => route.path, closeMobileMenu)
function closeAccountMenu() { document.getElementById('account-menu')?.hidePopover?.() }

function msg(e: unknown) { error.value = e instanceof Error ? e.message : '请求失败' }
async function boot() {
  if (bootInFlight) return
  bootInFlight = true
  bootError.value = ''
  loading.value = true
  try {
    const me = await request<{ initialized: boolean; authenticated: boolean; username?: string }>('/auth/me')
    initialized.value = me.initialized
    if (me.authenticated) {
      const session = await request<{ csrfToken: string }>('/auth/csrf')
      if (typeof session.csrfToken !== 'string' || !session.csrfToken) throw Error('会话校验信息无效')
      setCsrf(session.csrfToken)
      // Don't expose a writable editor until its existing session is ready.
      void loadConfiguredTimeZone()
    } else setCsrf('')
    user.value = me.username || ''
    authenticated.value = me.authenticated
  } catch (e) {
    setCsrf('')
    authenticated.value = false
    user.value = ''
    bootError.value = e instanceof Error ? e.message : '请求失败'
  } finally { loading.value = false; bootInFlight = false }
}
async function authenticate() {
  if (busy.value) return
  clearLoginError()
  if (!initialized.value && login.password !== login.confirm) {
    loginIssue.value = 'confirmation'
    // The dedicated live hint is already associated with this field.
    confirmPassword.value?.focus()
    return
  }
  const passwordBytes = new TextEncoder().encode(login.password).length
  if (!initialized.value && (passwordBytes < 12 || passwordBytes > 256)) {
    loginIssue.value = 'password'
    error.value = '初始化密码需为 12 至 256 字节'
    setupPassword.value?.focus()
    return
  }
  busy.value = true
  let setupCompleted = false
  try {
    const data = { username: login.username, password: login.password }
    if (!initialized.value) {
      await request('/auth/setup', 'POST', data)
      setupCompleted = true
      initialized.value = true
      login.confirm = ''
    }
    const session = await request<{ csrfToken: string; username: string }>('/auth/login', 'POST', data)
    if (typeof session.csrfToken !== 'string' || !session.csrfToken) throw Error('会话校验信息无效')
    setCsrf(session.csrfToken)
    void loadConfiguredTimeZone()
    user.value = session.username
    authenticated.value = true
    login.password = ''
    login.confirm = ''
  } catch (e) {
    msg(e)
    if (setupCompleted) error.value = '管理员已创建，尚未登录：' + error.value
  } finally { busy.value = false }
}
function skipToMain() { const main = document.getElementById('main-content'); if (main) { main.focus({ preventScroll: false }); main.scrollIntoView({ block: 'start' }) } }
async function logout() {
  if (authTransition.value || !confirmDiscardScene()) return
  authTransition.value = true
  error.value = ''
  try {
    await request('/auth/logout', 'POST', {})
    setCsrf('')
    authenticated.value = false
    user.value = ''
  } catch (e) { msg(e) } finally { authTransition.value = false }
}
onMounted(() => {
  compactMedia.addEventListener('change', updateCompactViewport)
  window.addEventListener('online', updateBrowserNetwork)
  window.addEventListener('offline', updateBrowserNetwork)
  narrowMenuMedia.addEventListener('change', updateNarrowMenu)
  void boot()
})
onUnmounted(() => {
  compactMedia.removeEventListener('change', updateCompactViewport)
  window.removeEventListener('online', updateBrowserNetwork)
  window.removeEventListener('offline', updateBrowserNetwork)
  window.clearTimeout(browserNetworkNotice)
  narrowMenuMedia.removeEventListener('change', updateNarrowMenu)
})
</script>

<template>
  <div v-if="loading" class="boot-screen boot-workbench">
    <WorkbenchFeedback state="loading" title="正在连接服务…" detail="正在核对工作台会话。" />
  </div>
  <div v-else-if="bootError" class="boot-screen boot-workbench">
    <WorkbenchFeedback state="error" heading="h1" label="会话恢复失败" title="无法进入工作台" :detail="bootError" action="重试连接" @action="boot" />
  </div>
  <div v-else-if="!authenticated" class="auth-shell">
    <AppearancePicker position="login" />
    <div class="auth-art">
      <h1>Mini SCADA</h1>
      <div class="auth-art-image"><LoginArtwork /></div>
    </div>
    <div class="auth-side">
      <div class="auth-card auth-access-card">
        <p class="auth-context">Mini SCADA · 管理工作台</p>
        <h2>{{ initialized ? '账号登录' : '初始化管理员' }}</h2>
        <p v-if="!initialized" class="hint" id="setup-password-hint">仅允许在本机初始化，密码需为 12 至 256 字节。</p>
        <p v-else class="auth-purpose">登录后进入监测与组态工作台。</p>
        <div v-if="error" id="auth-error" class="alert error" role="alert">{{ error }}</div>
        <button v-if="!initialized && error && !loginIssue" class="text-button auth-recheck" type="button" :disabled="busy" @click="recheckInitialization">重新读取初始化状态</button>
        <form :aria-busy="busy||undefined" @submit.prevent="authenticate" @input="clearLoginError">
          <label><span>用户名</span><input v-model.trim="login.username" autofocus :readonly="busy" placeholder="用户名" required maxlength="64" autocomplete="username"></label>
          <label><span>密码</span><input ref="setupPassword" v-model="login.password" :readonly="busy" placeholder="密码" required maxlength="256" type="password" :autocomplete="initialized ? 'current-password' : 'new-password'"
            :aria-invalid="loginIssue==='password'||undefined" :aria-describedby="!initialized ? (loginIssue==='password' ? 'setup-password-hint auth-error' : 'setup-password-hint') : undefined"></label>
          <label v-if="!initialized"><span>确认密码</span><input ref="confirmPassword" v-model="login.confirm" :readonly="busy" :aria-invalid="!!login.confirm && login.confirm!==login.password" aria-describedby="confirm-hint" placeholder="确认密码" required maxlength="256" type="password" autocomplete="new-password"></label>
          <small v-if="!initialized" id="confirm-hint" role="status">{{login.confirm && login.confirm!==login.password ? '两次密码不一致' : '请再次输入管理员密码'}}</small>
          <button type="submit" class="primary wide" :disabled="busy || !login.username || !login.password || (!initialized && !login.confirm)">{{ busy ? '处理中…' : initialized ? '登录' : '创建管理员' }}</button>
        </form>
      </div>
    </div>
  </div>
  <div v-else-if="fullscreen" class="shell-blank">
    <router-view />
  </div>
  <div v-else class="app-shell">
    <a class="skip-link" href="#main-content" @click.prevent="skipToMain">跳到主内容</a>
    <header class="app-top">
      <span class="app-logo" aria-hidden="true">M</span>
      <span class="app-top-divider" aria-hidden="true"></span>
      <strong class="app-name">Mini SCADA</strong>
      <nav class="app-top-workspace" aria-label="工作区">
        <router-link to="/settings/status" :class="{ active: current.section.key === 'system' }"><Platform aria-hidden="true" />平台管理</router-link>
        <router-link to="/overview" :class="{ active: current.section.key !== 'system' }"><Monitor aria-hidden="true" />工作台</router-link>
      </nav>
      <div class="app-top-right">
        <QuickPointSearch :disabled="authTransition" />
        <AppearancePicker position="top" />
        <span class="env-chip" title="只读监控，不支持现场控制">只读监控</span>
        <router-link to="/realtime" class="top-action" title="数据监测" aria-label="数据监测"><Monitor aria-hidden="true" /></router-link>
        <router-link to="/settings/general" class="top-action" title="基础设置" aria-label="基础设置"><Setting aria-hidden="true" /></router-link>
        <button type="button" class="top-action app-user" popovertarget="account-menu">{{ user || '管理员' }}<ArrowDown aria-hidden="true" /></button>
        <div id="account-menu" popover="auto">
          <router-link to="/settings/security" @click="closeAccountMenu"><Setting aria-hidden="true" />管理员安全</router-link>
          <button type="button" :disabled="authTransition" @click="logout"><SwitchButton aria-hidden="true" />{{ authTransition ? '退出中…' : '退出登录' }}</button>
        </div>
      </div>
    </header>
    <div class="app-body" :class="{ 'has-context-nav': showContextNav && !contextHidden, 'nav-collapsed': primaryNavCollapsed }">
      <aside class="nav-primary" aria-label="一级导航">
        <div class="nav-primary-heading">
          <h2 v-if="!primaryNavCollapsed">工作台</h2>
          <button ref="primaryNavToggle" class="nav-toggle" type="button" :title="primaryNavExpanded ? '收起菜单' : '展开菜单'" :aria-label="primaryNavExpanded ? '收起菜单' : '展开菜单'" :aria-controls="narrowMenu ? (mobileMenuOpen ? 'mobile-primary-drawer' : undefined) : 'rail-primary-nav'" :aria-haspopup="narrowMenu ? 'dialog' : undefined" :aria-expanded="primaryNavExpanded" @click="togglePrimaryNav">
            <Monitor v-if="primaryNavCollapsed" aria-hidden="true" /><Fold v-else aria-hidden="true" />
          </button>
        </div>
        <PrimaryNavLinks id="rail-primary-nav" :path="route.path" :active-section="current.section.key" />
      </aside>
      <aside v-if="showContextNav" v-show="!contextHidden" ref="contextNav" id="context-nav" class="nav-secondary" aria-label="二级导航">
        <h2 class="nav-secondary-title">{{ current.section.label }}</h2>
        <nav :aria-label="current.section.label+'二级导航'">
          <template v-for="(group, index) in contextGroups" :key="group">
            <button v-if="group" class="nav-group" type="button" :aria-controls="'context-group-'+index" :aria-expanded="expandedGroup === group" @click="expandedGroup = expandedGroup === group ? '' : group">
              {{ group }}<ArrowDown aria-hidden="true" />
            </button>
            <div :id="'context-group-'+index" class="nav-children" :class="{ grouped: group, folded: group && expandedGroup !== group }">
              <router-link v-for="item in contextItems.filter(entry => (entry.group || '') === group)" :key="item.key" :to="item.route" class="nav-secondary-item" :class="{ active: current.item.key === item.key }" :aria-current="current.item.key === item.key ? 'page' : undefined">
                {{ item.label }}
              </router-link>
            </div>
          </template>
        </nav>
      </aside>
      <div class="app-workspace">
        <p v-if="!browserOnline || browserReconnected" class="workbench-status browser-network" :data-tone="browserOnline?'info':'unavailable'" role="status">
          {{browserOnline ? '浏览器网络已恢复；实时数据请以页面状态为准。' : '浏览器网络已断开；当前看到的数据可能不是最新值。'}}
        </p>
        <div v-if="error" class="alert error app-banner" role="alert">{{ error }}<button class="text-button" @click="error = ''">关闭</button></div>
        <nav class="app-crumb" aria-label="面包屑">
          <button v-if="showContextNav" type="button" class="nav-toggle" aria-controls="context-nav" :aria-expanded="!contextHidden" :aria-label="contextHidden ? '展开二级导航' : '收起二级导航'" @click="contextHidden = !contextHidden">
            <Expand v-if="contextHidden" aria-hidden="true" /><Fold v-else aria-hidden="true" />
          </button>
          <template v-if="current.item.group || current.section.key !== 'scada'">
            <span>{{ current.item.group || current.section.label }}</span>
            <span class="crumb-sep">/</span>
          </template>
          <router-link v-if="showDetailCrumb" class="app-crumb-link" :to="current.item.route">{{ current.item.label }}</router-link>
          <strong v-else aria-current="page">{{ current.item.label }}</strong>
          <template v-if="showDetailCrumb">
            <span class="crumb-sep">/</span>
            <em aria-current="page">{{ current.detail }}</em>
          </template>
        </nav>
        <main id="main-content" class="app-main" tabindex="-1" :inert="authTransition">
          <router-view />
        </main>
      </div>
    </div>
    <AppModal v-if="mobileMenuOpen" id="mobile-primary-drawer" label="一级导航菜单" class="primary-menu-overlay" @dismiss="closeMobileMenu">
      <div class="primary-menu-drawer">
        <header class="primary-menu-heading">
          <h2>工作台</h2>
          <button ref="mobileNavClose" type="button" class="nav-toggle" autofocus aria-label="关闭菜单" @click="closeMobileMenu"><Fold aria-hidden="true" /></button>
        </header>
        <PrimaryNavLinks id="mobile-primary-nav" :path="route.path" :active-section="current.section.key" @choose="closeMobileMenu" />
      </div>
    </AppModal>
  </div>
</template>

<style scoped>
.boot-retry { padding:24px;max-width:32rem;text-align:center; }
.primary-menu-overlay[open]{justify-items:start;align-items:stretch;padding:0}
.primary-menu-drawer{width:min(270px,calc(100vw - 24px));height:100%;overflow:auto;background:var(--c-nav);border-inline-end:1px solid var(--c-line);color:var(--ui-chrome);box-shadow:var(--shadow)}
.primary-menu-heading{height:var(--topbar-h);display:flex;justify-content:space-between;align-items:center;padding:0 16px;border-bottom:1px solid var(--ui-chrome-line)}
.primary-menu-heading h2{margin:0;color:var(--ui-chrome);font-size:16px}
.primary-menu-drawer :deep(.nav-primary-item){min-height:44px}
.primary-menu-drawer :deep(.nav-primary-item:focus-visible),.primary-menu-heading .nav-toggle:focus-visible{outline:2px solid var(--ui-chrome);outline-offset:-3px}
.boot-workbench{min-block-size:100dvh;block-size:auto;padding:16px}
.boot-workbench :deep(.workbench-feedback){inline-size:min(100%,26rem)}
.auth-access-card{transform:none;color:var(--c-text)}
.auth-access-card h2{margin:0 0 6px;line-height:1.35}
.auth-access-card .auth-context{margin:0 0 8px;color:var(--c-text-2);font-size:12px;font-weight:600}
.auth-access-card :is(.hint,.auth-purpose){margin:0 0 16px;color:var(--c-text-2);font-size:13px}
.auth-access-card form{gap:13px}
.auth-recheck{min-height:32px;margin:0 0 10px;text-align:start}
.auth-access-card label{display:grid;gap:5px;font-weight:600;min-inline-size:0}
.auth-access-card small{margin-block-start:-7px;color:var(--c-text-2)}
.auth-access-card input{color:var(--c-text)}
.auth-access-card input[aria-invalid="true"]{border-color:var(--status-invalid-ink)}
.browser-network{display:block;white-space:normal;margin:0 0 8px;padding:6px 10px;overflow-wrap:anywhere}
</style>
