<script setup lang="ts">
// 连接状态事件：复用既有 GET /logs（只读、固定词表脱敏、按 id 游标分页）。
import { onMounted, onUnmounted, ref } from 'vue'
import { request, type Connection, type Page } from '../../shared/api/client'
import { formatInZone, zoneLabel } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import {connectionStateLabel,connectionReasonLabel} from '../../shared/presentation/connectionStateLabels'

interface ConnectionEvent { id: string; connectionId: string; timeMs: number; state: string; reason: string }
interface ConnectionEventPage { items: ConnectionEvent[]; nextBefore: string | null }

const items = ref<ConnectionEvent[]>([])
const next = ref<string | null>(null)
const current = ref<string | null>(null)
const previous = ref<(string | null)[]>([])
const busy = ref(false)
const loaded = ref(false)
const error = ref('')
const stateFilter = ref('')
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
function pagePath(cursor: string | null) {
  const params = new URLSearchParams({ limit: '20' })
  if (stateFilter.value) params.set('state', stateFilter.value)
  if (cursor !== null) params.set('before', cursor)
  return `/logs?${params.toString()}`
}

async function load(cursor: string | null): Promise<boolean> {
  if (busy.value) return false
  busy.value = true
  const controller = new AbortController()
  pending = controller
  const timeout = setTimeout(() => controller.abort(), 10000)
  try {
    const data = await request<ConnectionEventPage>(pagePath(cursor), 'GET', undefined, controller.signal)
    if (!active) return false
    if (!data || !Array.isArray(data.items) || data.items.length > 20 || (data.nextBefore !== null && typeof data.nextBefore !== 'string')) throw Error('连接事件响应无效')
    items.value = data.items
    next.value = data.nextBefore
    current.value = cursor
    loaded.value = true
    error.value = ''
    return true
  } catch (e) {
    if (active) error.value = controller.signal.aborted ? '读取连接事件超时' : e instanceof Error ? e.message : '读取连接事件失败'
    return false
  } finally {
    clearTimeout(timeout)
    if (pending === controller) pending = undefined
    if (active) busy.value = false
  }
}
async function older() { const cursor = next.value, prior = current.value; if (cursor !== null && await load(cursor)) previous.value.push(prior) }
async function newer() { const cursor = previous.value[previous.value.length - 1]; if (previous.value.length && await load(cursor ?? null)) previous.value.pop() }
async function applyFilter() { previous.value = []; await load(null) }
async function refresh() { previous.value = []; await load(null) }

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

onMounted(() => { void load(null); void loadNames() })
onUnmounted(() => { active = false; pending?.abort() })
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <div>
        <h2>连接状态事件</h2>
        <p class="sub">来自既有 GET /logs 接口：只记录固定词表的状态与原因，不含原始报文或凭据；最多保留最近 10,000 条，按 id 游标分页。</p>
      </div>
      <div class="panel-tools">
        <select v-model="stateFilter" aria-label="按连接状态筛选" @change="applyFilter">
          <option value="">全部状态</option>
          <option v-for="value in stateOptions" :key="value" :value="value">{{ connectionStateLabel(value) }}</option>
        </select>
        <button class="outline" :disabled="busy" @click="refresh">{{ busy ? '读取中…' : '刷新事件' }}</button>
      </div>
    </div>
    <p v-if="error" class="alert error" role="alert">{{ error }}<template v-if="loaded">；下方仍为上次成功读取的事件。</template></p>
    <p v-if="namesNote" class="sub">{{ namesNote }}</p>
    <div class="table-wrap">
      <table>
        <thead><tr><th>时间（{{ zoneLabel(configuredTimeZone) }}）</th><th>连接</th><th>状态</th><th>原因</th></tr></thead>
        <tbody>
          <tr v-for="item in items" :key="item.id">
            <td>{{ formatTime(item.timeMs) }}</td>
            <td>{{ connectionLabel(item.connectionId) }}</td>
            <td><span :class="stateTag(item.state)">{{ connectionStateLabel(item.state) }}</span></td>
            <td>{{ connectionReasonLabel(item.reason) }}</td>
          </tr>
          <tr v-if="!items.length"><td colspan="4" class="empty">{{ busy ? '正在读取…' : error && !loaded ? '读取失败' : '暂无连接状态事件' }}</td></tr>
        </tbody>
      </table>
    </div>
    <div class="pager">
      <span>共 {{ items.length }} 条本页记录</span>
      <button class="outline" :disabled="busy || !previous.length" @click="newer">较新事件</button>
      <button class="outline" :disabled="busy || next === null" @click="older">较早事件</button>
    </div>
  </section>
</template>
