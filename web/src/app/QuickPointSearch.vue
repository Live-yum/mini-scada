<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import AppModal from '../components/ui/AppModal.vue'
import { ApiError, request } from '../shared/api/client'

const props = defineProps<{ disabled?: boolean }>()
const limit = 12
type SearchPoint = { id: string; name: string; code: string }
type Result = { items: SearchPoint[]; total: number }
const open = ref(false)
const query = ref('')
const status = ref<'idle' | 'loading' | 'success' | 'error'>('idle')
const hint = ref('')
const result = ref<Result>()
const first = ref<HTMLElement | null>(null)
const results = ref<HTMLElement | null>(null)
let active: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined

function cancel() {
  const previous = active
  active = undefined
  previous?.abort()
  clearTimeout(timer)
  timer = undefined
}
function reset() {
  cancel()
  status.value = 'idle'
  hint.value = ''
  result.value = undefined
}
function close() {
  open.value = false
  query.value = ''
  reset()
}
function show() {
  if (!props.disabled) open.value = true
}
watch(query, reset, { flush: 'sync' })
watch(() => props.disabled, disabled => { if (disabled) close() })

function readResult(value: unknown): Result {
  const payload = value as Result | null | undefined
  if (!payload || !Array.isArray(payload.items) || payload.items.length > limit ||
      !Number.isSafeInteger(payload.total) || payload.total < payload.items.length) throw Error()
  const seen = new Set<string>()
  const items: SearchPoint[] = []
  for (const entry of payload.items) {
    if (!entry || typeof entry.id !== 'string' || !/^[a-f0-9]{32}$/.test(entry.id) || seen.has(entry.id) ||
        typeof entry.name !== 'string' || typeof entry.code !== 'string' || !entry.code.trim()) throw Error()
    seen.add(entry.id)
    items.push({ id: entry.id, name: entry.name, code: entry.code })
  }
  return { items, total: payload.total }
}
async function search() {
  const keyword = query.value.trim()
  if (!open.value || props.disabled || !keyword || status.value === 'loading') return
  reset()
  // The existing API caps UTF-8 bytes, not characters (e.g. 40 Chinese characters).
  if (new TextEncoder().encode(keyword).length > 120 || keyword.includes('\0')) {
    status.value = 'error'
    hint.value = '关键词过长或含无效字符，请控制在 120 字节以内。'
    return
  }
  const own = active = new AbortController()
  status.value = 'loading'
  timer = setTimeout(() => {
    if (active !== own) return
    cancel()
    status.value = 'error'
    hint.value = '搜索超时，请重试。'
  }, 8000)
  try {
    const params = new URLSearchParams({ page: '1', pageSize: String(limit), q: keyword })
    const data = readResult(await request<unknown>('/points?' + params, 'GET', undefined, own.signal))
    if (active !== own || own.signal.aborted) return
    result.value = data
    status.value = 'success'
  } catch (error) {
    if (active !== own || own.signal.aborted) return
    hint.value = error instanceof ApiError && (error.status === 401 || error.status === 403)
      ? '当前会话无法搜索测点，请核对登录状态。'
      : '无法搜索测点，请重试。'
    status.value = 'error'
  } finally {
    if (active === own) cancel()
  }
}

function quickKey(event: KeyboardEvent) {
  const target = event.target instanceof Element ? event.target : null
  if (props.disabled || open.value || event.defaultPrevented || event.repeat || event.isComposing ||
      !(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey || event.key.toLowerCase() !== 'k' ||
      target?.closest('input, textarea, select, [contenteditable]:not([contenteditable=false])') ||
      document.querySelector('dialog[open], [popover]:popover-open')) return
  event.preventDefault()
  show()
}

function firstResult(event: KeyboardEvent) {
  const link = results.value?.querySelector('a')
  if (!link) return
  event.preventDefault()
  link.focus()
}
function moveResult(event: KeyboardEvent) {
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
  const links = Array.from(results.value?.querySelectorAll('a') || [])
  const index = links.findIndex(link => link === event.target)
  if (index < 0) return
  event.preventDefault()
  if (event.key === 'ArrowUp' && index === 0) first.value?.focus()
  else links[index + (event.key === 'ArrowDown' ? 1 : -1)]?.focus()
}

onMounted(() => window.addEventListener('keydown', quickKey))
onBeforeUnmount(() => { window.removeEventListener('keydown', quickKey); cancel() })
</script>

<template>
  <button type="button" class="top-action quick-point-trigger" aria-label="全局搜索测点" title="全局搜索测点（Ctrl / ⌘ + K）"
    aria-haspopup="dialog" aria-keyshortcuts="Control+K Meta+K" :disabled="disabled" @click="show">
    <Search aria-hidden="true" /><span>全局搜索测点</span>
  </button>
  <AppModal v-if="open" label="全局搜索测点" size="medium" @dismiss="close">
    <section class="modal-card quick-point-card" @keydown.esc.prevent.stop="close">
      <header class="quick-point-heading">
        <h2>全局搜索测点</h2>
        <button type="button" class="text-button quick-point-close" @click="close">关闭</button>
      </header>
      <form class="quick-point-form" aria-label="搜索测点表单" @submit.prevent="search">
        <label for="quick-point-search">测点名称、编码或别名</label>
        <div>
          <input id="quick-point-search" ref="first" v-model="query" type="search" maxlength="120"
            placeholder="输入关键词" autocomplete="off" autofocus @keydown.down="firstResult">
          <button type="submit" class="primary" :disabled="!query.trim() || status === 'loading'">搜索</button>
        </div>
      </form>
      <p v-if="status === 'error'" role="alert" class="quick-point-error">{{hint}}</p>
      <p v-else-if="status === 'loading'" role="status">正在搜索测点…</p>
      <p v-else-if="status === 'success' && !result?.items.length" role="status">没有找到匹配的测点。请尝试其他关键词。</p>
      <template v-if="result?.items.length">
        <p role="status">显示 {{result.items.length}} 条，共 {{result.total}} 条。选择测点将在新标签页打开历史趋势，不会自动查询。</p>
        <ul ref="results" class="quick-point-results" @keydown="moveResult">
          <li v-for="point in result.items" :key="point.id">
            <router-link :to="{name:'history',query:{alarmPoint:point.id}}" target="_blank" rel="noopener" @click="close">
              <strong>{{point.name || point.code}}</strong><span v-if="point.name && point.code !== point.name">{{point.code}}</span>
            </router-link>
          </li>
        </ul>
      </template>
    </section>
  </AppModal>
</template>

<style scoped>
.quick-point-trigger{min-width:36px;min-height:36px;border-radius:var(--radius);white-space:nowrap}
.quick-point-trigger:focus-visible{outline:2px solid var(--ui-chrome);outline-offset:-2px}
.quick-point-card{width:min(600px,100%);min-width:0;display:grid;gap:12px;overflow:auto;color:var(--c-text)}
.quick-point-heading,.quick-point-form div{display:flex;align-items:center;gap:8px}
.quick-point-heading{justify-content:space-between}
.quick-point-heading h2,.quick-point-card p{margin:0}
.quick-point-close{min-height:36px;color:var(--c-primary)}
.quick-point-form{display:grid;gap:6px}
.quick-point-form input{min-width:0;flex:1 1 auto}
.quick-point-form :is(button,input){min-height:40px}
.quick-point-error{color:var(--c-bad)}
.quick-point-results{margin:0;padding:0;list-style:none;border:1px solid var(--c-line);border-radius:var(--radius);max-height:min(38vh,260px);overflow:auto}
.quick-point-results li+li{border-top:1px solid var(--c-line)}
.quick-point-results a{display:grid;gap:2px;padding:6px 10px;min-height:44px;color:var(--c-text);text-decoration:none;overflow-wrap:anywhere}
.quick-point-results a span{font-size:12px;color:var(--c-text-2)}
.quick-point-results a:hover,.quick-point-results a:focus-visible{background:var(--c-primary-soft)}
.quick-point-results a:focus-visible,.quick-point-card :is(input,button):focus-visible{outline:2px solid var(--c-primary);outline-offset:-2px}
@media(max-width:900px){.quick-point-trigger span{display:none}}
@media(max-width:520px){.quick-point-trigger{min-width:40px;min-height:40px}}
</style>
