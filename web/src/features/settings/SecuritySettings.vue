<script setup lang="ts">
// 管理员安全：只调用既有 POST /auth/password 与 GET /auth/me；成功后服务端删除所有会话。
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { request, setCsrf } from '../../shared/api/client'

const form = reactive({ oldPassword: '', newPassword: '', confirm: '' })
const busy = ref(false)
const error = ref('')
const notice = ref('')
const changed = ref(false)
const username = ref('')
const meError = ref('')
let active = true

// 服务端按字节校验新密码长度（12–256 字节），客户端使用同一规则提前提示。
const newPasswordBytes = computed(() => new TextEncoder().encode(form.newPassword).length)

function validate(): string {
  if (!form.oldPassword) return '请输入原密码'
  if (newPasswordBytes.value < 12 || newPasswordBytes.value > 256) return '新密码长度应为 12 至 256 字节'
  if (form.newPassword !== form.confirm) return '两次输入的新密码不一致'
  return ''
}

async function submit(): Promise<void> {
  if (busy.value || changed.value) return
  const invalid = validate()
  if (invalid) { error.value = invalid; notice.value = ''; return }
  error.value = ''
  notice.value = ''
  busy.value = true
  try {
    await request<Record<string, never>>('/auth/password', 'POST', { oldPassword: form.oldPassword, newPassword: form.newPassword })
    if (!active) return
    changed.value = true
    setCsrf('')
    form.oldPassword = ''
    form.newPassword = ''
    form.confirm = ''
    notice.value = '密码已修改；服务端已使所有会话失效并清除登录 Cookie。请重新登录后继续操作。'
  } catch (e) {
    if (active) error.value = e instanceof Error ? e.message : '修改密码失败'
  } finally {
    if (active) busy.value = false
  }
}

function reLogin() {
  // 会话已失效；整页重新加载会回到 App.vue 的登录界面，避免继续使用失效会话。
  window.location.reload()
}

onMounted(async () => {
  try {
    const data = await request<{ username?: string }>('/auth/me', 'GET')
    if (active) username.value = data?.username || ''
  } catch {
    if (active) meError.value = '读取当前账号失败（不影响修改密码）'
  }
})
onUnmounted(() => { active = false })
</script>

<template>
  <div class="settings-section">
    <div class="settings-grid">
      <section class="panel">
        <div class="panel-head"><div><h2>修改管理员密码</h2><p class="sub">修改后，所有管理员会话都需重新登录。</p></div></div>
        <p v-if="meError" class="alert warning">{{ meError }}</p>
        <p v-if="error" class="alert error" role="alert">{{ error }}</p>
        <p v-if="notice" class="visually-hidden">{{ notice }}</p>
        <form v-if="!changed" class="form-grid" @submit.prevent="submit">
          <label>当前账号<input :value="username || '（未读取）'" disabled autocomplete="username"></label>
          <label>原密码<input v-model="form.oldPassword" type="password" required maxlength="256" autocomplete="current-password"></label>
          <label>新密码<input v-model="form.newPassword" type="password" required maxlength="256" autocomplete="new-password"></label>
          <label>确认新密码<input v-model="form.confirm" type="password" required maxlength="256" autocomplete="new-password"></label>
          <p class="sub span-2">密码长度为 12–256 个 UTF-8 字节。</p>
          <div class="quick">
            <button class="primary" :disabled="busy">{{ busy ? '提交中…' : '修改密码' }}</button>
            <span class="sub">当前新密码 {{ newPasswordBytes }} 字节</span>
          </div>
        </form>
        <div v-else class="quick">
          <button class="primary" @click="reLogin">重新登录</button>
          <span class="sub">会话已失效，点击按钮重新加载登录界面；不要继续使用当前页面。</span>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>账号与会话</h2></div></div>
        <dl class="kv settings-kv">
          <dt>当前账号</dt><dd>{{ username || '—' }}（单管理员）</dd>
          <dt>会话有效期</dt><dd>12 小时</dd>
          <dt>登录与改密限流</dt><dd>5 次/分钟（按 IP；登录另按账号计数），超出返回 429</dd>
        </dl>
      </section>
    </div>
  </div>
</template>

<style scoped>
.settings-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(400px, 1fr)); gap: 12px; align-items: start; }
.settings-kv { margin-top: 10px; }
</style>
