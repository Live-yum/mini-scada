<script setup lang="ts">
// 连接状态事件：复用既有 GET /logs（只读、固定词表脱敏、按 id 游标分页）。
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { request, type Connection, type Page } from '../../shared/api/client'
import { formatInZone, zoneLabel } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import {connectionStateLabel,connectionReasonLabel} from '../../shared/presentation/connectionStateLabels'

interface ConnectionEvent { id: string; connectionId: string; timeMs: number; state: string; reason: string }
interface ConnectionEventPage { items: ConnectionEvent[]; nextBefore: string | null }

type EventQuery = { filter: string; cursor: string | null; history: (string | null)[] }
type EventResult = { query: EventQuery; page: ConnectionEventPage }
const stateFilter = ref('')
const result = ref<EventResult | null>(null)
const busy = ref(false)
const failure = ref<{ message: string; query: EventQuery } | null>(null)
const visible = computed(() => result.value?.query.filter === stateFilter.value ? result.value : null)
const items = computed(() => visible.value?.page.items ?? [])
const filterLabel = computed(() => stateFilter.value ? connectionStateLabel(stateFilter.value) : '全部状态')
const names = ref<Record<string, string>>({})
const namesNote = ref('')
let active = true
let pending: AbortController | undefined

const stateOptions = ['disabled', 'disconnected', 'connecting', 'connected', 'reconnecting', 'error']

function stateTag(state: string) {
  if (state === 'connected') return 'tag good'
  if (state === 'error') return 'tag bad'
  if (state === 'disabled' || state === 'disconnected') return 'tag'
  return 'tag warn'
}
function connectionLabel(id: string) {
  return names.value[id] ?? `${id.slice(0, 8)}…`
}
// 事件时间是 UTC 瞬间；按系统配置时区显示。
function formatTime(value: number) { return formatInZone(value, configuredTimeZone.value) }
function pagePath(query: EventQuery) {
  const params = new URLSearchParams({ limit: '20' })
  if (query.filter) params.set('state', query.filter)
  if (query.cursor !== null) params.set('before', query.cursor)
  return `/logs?${params.toString()}`
}

async function load(query: EventQuery) {
  pending?.abort()
  const controller = pending = new AbortController()
  busy.value = true
  failure.value = null
  const current = () => active && pending === controller && stateFilter.value === query.filter
  const timeout = setTimeout(() => controller.abort(), 10000)
  try {
    const data = await request<ConnectionEventPage>(pagePath(query), 'GET', undefined, controller.signal)
    if (!current() || controller.signal.aborted) return
    if (!data || !Array.isArray(data.items) || data.items.length > 20 || (data.nextBefore !== null && typeof data.nextBefore !== 'string')) throw Error('连接事件响应无效')
    result.value = { query, page: data }
  } catch (e) {
    if (current()) failure.value = { query, message: controller.signal.aborted ? '读取连接事件超时' : e instanceof Error ? e.message : '读取连接事件失败' }
  } finally {
    clearTimeout(timeout)
    if (pending === controller) {
      pending = undefined
      busy.value = false
    }
  }
}

function older() {
  const shown = visible.value
  if (busy.value || failure.value || !shown || shown.page.nextBefore === null) return
  void load({filter: shown.query.filter, cursor: shown.page.nextBefore, history: [...shown.query.history, shown.query.cursor]})
}
function newer() {
  const shown = visible.value
  if (busy.value || failure.value || !shown?.query.history.length) return
  const history = shown.query.history.slice()
  void load({filter: shown.query.filter, cursor: history.pop() ?? null, history})
}
function refresh() { void load({filter: stateFilter.value, cursor: null, history: []}) }
function retry() { if (!busy.value && failure.value) void load(failure.value.query) }

async function loadNames() {
  try {
    const data = await request<Page<Connection>>('/connections?page=1&pageSize=200', 'GET')
    if (!active || !data || !Array.isArray(data.items)) return
    const map: Record<string, string> = {}
    for (const item of data.items) if (item && typeof item.id === 'string') map[item.id] = item.name
    names.value = map
    namesNote.value = typeof data.total === 'number' && data.total > data.items.length
      ? `仅映射前 ${data.items.length} 个连接，其余显示连接 ID 前缀`
      : ''
  } catch {
    if (active) namesNote.value = '连接名称读取失败，事件表中显示连接 ID 前缀'
  }
}

onMounted(() => { refresh(); void loadNames() })
onUnmounted(() => { active = false; pending?.abort() })
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <div>
        <h2>连接状态事件</h2>

      </div>
      <div class="panel-tools">
        <select v-model="stateFilter" aria-label="按连接状态筛选" @change="refresh">
          <option value="">全部状态</option>
          <option v-for="value in stateOptions" :key="value" :value="value">{{ connectionStateLabel(value) }}</option>
        </select>
        <button class="outline" :disabled="busy" @click="refresh">{{ busy ? '读取中…' : '刷新事件' }}</button>
      </div>
    </div>
    <div v-if="failure" class="alert error" role="alert">
      读取「{{ filterLabel }}」第 {{ failure.query.history.length + 1 }} 页失败：{{ failure.message }}
      <template v-if="visible">；下方仍为上次成功读取的第 {{ visible.query.history.length + 1 }} 页。</template>
      <button class="text-button" type="button" @click="retry">重试连接事件</button>
    </div>
    <p v-else-if="busy" class="sub" role="status">正在读取「{{ filterLabel }}」<template v-if="visible">，当前仍显示第 {{ visible.query.history.length + 1 }} 页</template>…</p>
    <p v-if="namesNote" class="sub">{{ namesNote }}</p>
    <div class="table-wrap">
      <table aria-label="连接状态事件记录" :aria-busy="busy">
        <thead><tr><th>时间（{{ zoneLabel(configuredTimeZone) }}）</th><th>连接</th><th>状态</th><th>原因</th></tr></thead>
        <tbody>
          <tr v-for="item in items" :key="item.id">
            <td>{{ formatTime(item.timeMs) }}</td>
            <td>{{ connectionLabel(item.connectionId) }}</td>
            <td><span :class="stateTag(item.state)">{{ connectionStateLabel(item.state) }}</span></td>
            <td>{{ connectionReasonLabel(item.reason) }}</td>
          </tr>
          <tr v-if="!items.length"><td colspan="4" class="empty">{{ busy ? '正在读取…' : failure && !visible ? '读取失败' : '暂无连接状态事件' }}</td></tr>
        </tbody>
      </table>
    </div>
    <div class="pager">
      <span v-if="visible">{{ filterLabel }} · 第 {{ visible.query.history.length + 1 }} 页 · 共 {{ items.length }} 条本页记录</span>
      <button class="outline" :disabled="busy || !!failure || !visible?.query.history.length" @click="newer">较新事件</button>
      <button class="outline" :disabled="busy || !!failure || !visible || visible.page.nextBefore === null" @click="older">较早事件</button>
    </div>
  </section>
</template>
