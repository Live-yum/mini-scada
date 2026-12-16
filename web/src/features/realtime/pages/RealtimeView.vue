<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, shallowRef } from 'vue'
import { request, type Connection, type DeviceLabel, type Page, type Point, type Sample } from '../../../shared/api/client'
import { ArrowLeft, ArrowRight, Clock, Close, Download, FolderOpened, FullScreen, Grid, RefreshRight, Search, Timer, TrendCharts, VideoPause, VideoPlay } from '@element-plus/icons-vue'
import { ElConfigProvider } from 'element-plus/es/components/config-provider/index'
import { ElEmpty } from 'element-plus/es/components/empty/index'
import 'element-plus/es/components/empty/style/css'
import { ElPagination } from 'element-plus/es/components/pagination/index'
import { ElInputNumber } from 'element-plus/es/components/input-number/index'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import 'element-plus/es/components/pagination/style/css'
import 'element-plus/es/components/input-number/style/css'
import QualityBadge from '../../../components/ui/QualityBadge.vue'
import { markRealtimeUnavailable, normalizeRealtimeSamples } from '../../../shared/realtime/realtimeQuality'
import { formatInputInZone, formatTimeInZone, parseLocalInputToUTC } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'

const MonitorTrend = defineAsyncComponent(() => import('../components/MonitorTrend.vue'))
const trendPoint = shallowRef<Point | null>(null)
const trend = ref<InstanceType<typeof MonitorTrend> | null>(null)
const live = ref(true), asTable = ref(false), treeOpen = ref(typeof window === 'undefined' || !window.matchMedia?.('(max-width: 900px)').matches), maximized = ref(false)
const hours = ref(1), minutes = ref(0)
const duration = computed(() => hours.value === 24 ? 1440 : (hours.value || 0) * 60 + (minutes.value || 0))
const historyRange = ref({start: 0, end: 0})
const rangeError = ref('')
const chartPercent = ref(52.3)
const pointType = ref('')
const pointView = ref<'table' | 'cards'>('table')
const types: Record<string, string> = { bool: '布尔值', int32: '整数', int64: '长整数', float32: '单精度', float64: '双精度', text: '文本' }
const devices = ref<DeviceLabel[]>([])
const device = ref<string | null>(null) // null = 全部；空串为服务端精确匹配“未设置标签”。
const deviceSearch = ref('')
const deviceTerm = ref('')
const deviceLoading = ref(false)
const deviceError = ref('')
const devicePage = ref(1), deviceTotal = ref(0)
const devicePageSize = 50
const devicePages = computed(() => Math.max(1, Math.ceil(deviceTotal.value / devicePageSize)))
let deviceController: AbortController | undefined

const points = ref<Point[]>([])
const connections = ref<Connection[]>([])
const samples = shallowRef<Record<string, Sample>>({})
const total = ref(0)
const page = ref(1)
const pageSize = ref(10)
const searchInput = ref('')
const appliedSearch = ref('')
const searchBusy = ref(false)
const listLoading = ref(false)
const listFailed = ref(false)
const error = ref('')
const paused = ref(false)
const frozenAt = ref('')
const streamState = ref<'idle' | 'connecting' | 'live' | 'polling' | 'offline'>('connecting')
const lastUpdate = ref('')

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))
const connectionNames = computed(() => {
  const map: Record<string, string> = {}
  for (const c of connections.value) map[c.id] = c.name
  return map
})

function connName(id: string) { return connectionNames.value[id] || '未知连接' }
function currentValue(point: Point) {
  const value = samples.value[point.id]?.value
  return value == null ? '—' : String(value) + (point.unit ? ' ' + point.unit : '')
}

// 接收/最后有效时间是 UTC 瞬间；按系统配置时区显示。
function formatTime(t?: string) {
  if (!t) return '—'
  const zone = configuredTimeZone.value
  return formatInputInZone(t, zone).slice(0,10) + ' ' + formatTimeInZone(t, zone)
}
function msg(e: unknown) { error.value = e instanceof Error ? e.message : '请求失败' }

let disposed = false
const refreshSequence = ref(0)
let refreshController: AbortController | undefined
let pollPending = false
let pollController: AbortController | undefined
let sampleEpoch = 0

function stopStream() {
  streamGeneration++
  pollController?.abort()
  if (reconnect) clearTimeout(reconnect)
  if (watchdog) clearInterval(watchdog)
  reconnect = undefined
  watchdog = undefined
  const old = socket
  socket = undefined
  if (old) try { old.close() } catch { /* 已关闭 */ }
}
function markOffline() { samples.value = markRealtimeUnavailable(samples.value); sampleEpoch++ }
let reconnect: ReturnType<typeof setTimeout> | undefined
let watchdog: ReturnType<typeof setInterval> | undefined
let socket: WebSocket | undefined
let streamGeneration = 0
let streamSeq = 0

function retireStream(generation: number, ws: WebSocket, reason?: unknown) {
  if (generation !== streamGeneration || socket !== ws) return
  stopStream()
  markOffline()
  streamState.value = 'polling'
  if (reason) msg(reason)
  if (!disposed) {
    void refreshValues()
    reconnect = setTimeout(startStream, 3000)
  }
}
function startStream() {
  stopStream()
  markOffline()
  if (disposed) return
  if (!points.value.length) { streamState.value = listFailed.value ? 'offline' : 'idle'; return }
  streamState.value = 'connecting'
  const generation = streamGeneration
  const ids = points.value.map(x => x.id)
  const started = Date.now()
  let ws: WebSocket
  try { ws = new WebSocket((location.protocol === 'https:' ? 'wss' : 'ws') + '://' + location.host + '/api/v1/value-stream') } catch (e) { msg(e); reconnect = setTimeout(startStream, 3000); return }
  socket = ws
  streamSeq = 0
  let snapshot = false, streamID = '', opened = 0, lastPing = 0, pingID = '', pingDeadline = 0, pingSequence = 0
  ws.onopen = () => {
    if (generation !== streamGeneration) return
    opened = Date.now()
    try { ws.send(JSON.stringify({ op: 'subscribe', pointIds: ids, requestId: 'console' })) } catch (e) { retireStream(generation, ws, e) }
  }
  ws.onmessage = (event) => {
    if (generation !== streamGeneration) return
    try {
      const now = Date.now()
      if ((opened && !snapshot && now - opened > 10000) || (pingDeadline && now > pingDeadline)) throw Error('实时数据连接超时')
      const data = JSON.parse(event.data) as { op: string; seq?: number; samples?: unknown; requestId?: string; streamId?: string; removed?: unknown }
      if (data.op === 'pong') { if (pingID && data.requestId === pingID) { pingID = ''; pingDeadline = 0 } return }
      if (data.op === 'error') throw Error('实时订阅失败')
      if (data.op !== 'snapshot' && data.op !== 'delta') return
      if (!Number.isSafeInteger(data.seq) || !data.seq || data.seq < 1 || typeof data.streamId !== 'string' || !data.streamId || (data.op === 'snapshot' && (snapshot || data.requestId !== 'console')) || (data.op === 'delta' && (!snapshot || data.streamId !== streamID || data.seq !== streamSeq + 1))) throw Error('实时数据顺序无效')
      const incoming = normalizeRealtimeSamples(data.samples, ids, data.op === 'snapshot')
      if (!paused.value) {
        samples.value = data.op === 'snapshot' ? incoming : { ...samples.value, ...incoming }
        lastUpdate.value = formatTimeInZone(now, configuredTimeZone.value)
      }
      sampleEpoch++
      streamSeq = data.seq
      streamID = data.streamId
      snapshot = true
      streamState.value = 'live'
      if (data.op === 'delta' && Array.isArray(data.removed) && data.removed.length) {
        const next = { ...samples.value }
        for (const id of data.removed) if (typeof id === 'string' && ids.includes(id)) delete next[id]
        samples.value = next
      }
    } catch (e) { retireStream(generation, ws, e) }
  }
  ws.onerror = () => retireStream(generation, ws, Error('实时连接失败'))
  ws.onclose = () => retireStream(generation, ws)
  watchdog = setInterval(() => {
    if (generation !== streamGeneration) return
    const now = Date.now()
    if ((!opened && now - started > 10000) || (opened && !snapshot && now - opened > 10000) || (pingDeadline && now > pingDeadline)) { retireStream(generation, ws, Error('实时数据连接超时')); return }
    if (ws.readyState === WebSocket.OPEN && !pingID && now - lastPing >= 10000) {
      pingID = 'ping-' + generation + '-' + (++pingSequence)
      pingDeadline = now + 8000
      lastPing = now
      try { ws.send(JSON.stringify({ op: 'ping', requestId: pingID })) } catch (e) { retireStream(generation, ws, e) }
    }
  }, 3000)
}
async function refreshValues() {
  if (disposed || pollPending) return
  const ids = points.value.map(p => p.id)
  if (!ids.length) { samples.value = {}; sampleEpoch++; return }
  pollPending = true
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 8000)
  pollController = controller
  const generation = streamGeneration
  const epoch = sampleEpoch
  try {
    const data = await request<{ items: Sample[] }>('/values/latest', 'POST', { pointIds: ids }, controller.signal)
    if (disposed || generation !== streamGeneration || epoch !== sampleEpoch) return
    if (!paused.value) {
      samples.value = normalizeRealtimeSamples(data.items, ids)
      lastUpdate.value = formatTimeInZone(Date.now(), configuredTimeZone.value)
    }
    sampleEpoch++
    if (streamState.value !== 'live') streamState.value = 'polling'
  } catch (e) {
    if (!disposed && generation === streamGeneration && epoch === sampleEpoch) {
      markOffline()
      if (streamState.value !== 'live') streamState.value = 'offline'
      msg(e)
    }
  } finally {
    clearTimeout(timeout)
    if (pollController === controller) pollController = undefined
    pollPending = false
  }
}
async function refresh() {
  if (disposed) return
  const ticket = ++refreshSequence.value
  refreshController?.abort()
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 10000)
  refreshController = controller
  listLoading.value = true
  listFailed.value = false
  streamState.value = 'connecting'
  lastUpdate.value = ''
  stopStream()
  markOffline()
  points.value = []
  samples.value = {}
  paused.value = false
  trendPoint.value = null
  error.value = ''
  try {
    const params = new URLSearchParams({ page: String(page.value), pageSize: String(pageSize.value) })
    if (pointType.value) params.set('type', pointType.value)
    if (appliedSearch.value) params.set('q', appliedSearch.value)
    if (device.value !== null) params.set('deviceLabel', device.value)
    const result = await request<Page<Point>>('/points?' + params.toString(), 'GET', undefined, controller.signal)
    if (disposed || ticket !== refreshSequence.value) return
    total.value = result.total
    if (page.value > totalPages.value) { page.value = totalPages.value; await refresh(); return }
    points.value = result.items
    if (!connections.value.length) {
      try {
        const pageData = await request<{ items: Connection[] }>('/connections?page=1&pageSize=200')
        if (!disposed && ticket === refreshSequence.value) connections.value = pageData.items
      } catch { /* 连接名称非关键，失败时显示未知连接 */ }
    }
    await refreshValues()
    if (!disposed && ticket === refreshSequence.value) startStream()
  } catch (e) {
    if (!disposed && ticket === refreshSequence.value) { listFailed.value = true; msg(controller.signal.aborted ? Error('刷新超时或已取消') : e); startStream() }
  } finally {
    clearTimeout(timeout)
    if (refreshController === controller) refreshController = undefined
    if (!disposed && ticket === refreshSequence.value) listLoading.value = false
  }
}
async function loadDevices(next = devicePage.value) {
  if (disposed) return
  deviceController?.abort()
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 10_000)
  deviceController = controller
  deviceLoading.value = true
  deviceError.value = ''
  const params = new URLSearchParams({page: String(next), pageSize: String(devicePageSize)})
  if (deviceTerm.value) params.set('q',deviceTerm.value)
  try {
    const result = await request<Page<DeviceLabel>>('/points/device-labels?' + params, 'GET', undefined, controller.signal)
    if (disposed || deviceController !== controller) return
    if (controller.signal.aborted) throw Error('设备列表读取超时')
    devices.value = result.items
    deviceTotal.value = result.total
    devicePage.value = next
  } catch (e) {
    if (!disposed && deviceController === controller) {
      devices.value = []
      deviceTotal.value = 0
      devicePage.value = 1
      deviceError.value = controller.signal.aborted ? '设备列表读取超时' : e instanceof Error ? e.message : '设备列表读取失败'
    }
  } finally {
    clearTimeout(timeout)
    if (deviceController === controller) { deviceController = undefined; deviceLoading.value = false }
  }
}
function searchDevices() {
  const value = deviceSearch.value.trim()
  if (new TextEncoder().encode(value).length > 120) { deviceError.value = '设备名称搜索不能超过 120 字节'; return }
  deviceTerm.value = value
  void loadDevices(1)
}
function selectDevice(label: string | null) {
  if (device.value === label) return
  device.value = label
  page.value = 1
  void refresh()
}
function toggleTrend(point: Point) { trendPoint.value = trendPoint.value?.id === point.id ? null : point }
const selectedDevice = computed({get: () => device.value, set: selectDevice})
function setDuration(next: number) {
  if (live.value) { hours.value = Math.floor(next / 60); minutes.value = next % 60; return }
  const end = Math.floor(Date.now() / 60_000) * 60_000
  historyRange.value = {start: end - next * 60_000, end}
  rangeError.value = ''
}
function selectMode(realtime: boolean) {
  if (live.value === realtime) return
  if (paused.value) togglePause()
  if (!realtime && !historyRange.value.end) {
    const end = Math.floor(Date.now()/60000)*60000
    historyRange.value = {start:end-(duration.value || 60)*60000,end}
  }
  rangeError.value = ''
  live.value = realtime
}
function editRange(side: 'start' | 'end', event: Event) {
  const input = event.target as HTMLInputElement
  try {
    const next = {...historyRange.value, [side]: parseLocalInputToUTC(input.value, configuredTimeZone.value)}
    if (next.end <= next.start) throw Error('结束时间必须晚于开始时间')
    historyRange.value = next
    rangeError.value = ''
  } catch (e) {
    rangeError.value = e instanceof Error ? e.message : '时间范围无效'
    input.value = formatInputInZone(historyRange.value[side], configuredTimeZone.value)
  }
}
function shiftRange(direction: number) {
  const {start, end} = historyRange.value
  const offset = (end - start) * direction
  historyRange.value = {start: start + offset, end: end + offset}
  rangeError.value = ''
}
function resizeChart(event: PointerEvent) {
  const bar = event.currentTarget as HTMLElement
  if (event.type === 'pointerdown') { bar.setPointerCapture(event.pointerId); return }
  if (!bar.hasPointerCapture(event.pointerId)) return
  const parent = bar.parentElement!.getBoundingClientRect()
  chartPercent.value = Math.max(30, Math.min(70, Math.round(100 * (event.clientY - parent.top) / parent.height)))
}
function setType(event: Event) {
  pointType.value = (event.target as HTMLSelectElement).value
  page.value = 1
  void refresh()
}
async function applySearch() {
  if (searchBusy.value) return
  const value = searchInput.value.trim()
  if (new TextEncoder().encode(value).length > 120) { error.value = '搜索条件不能超过 120 字节'; return }
  searchBusy.value = true
  try { appliedSearch.value = value; page.value = 1; await refresh() } finally { searchBusy.value = false }
}
async function changePage(next: number, size = pageSize.value) {
  if (size !== pageSize.value) next = 1
  if (next === page.value && size === pageSize.value) return
  page.value = next
  pageSize.value = size
  await refresh()
}
function togglePause() {
  paused.value = !paused.value
  frozenAt.value = paused.value ? formatTimeInZone(Date.now(), configuredTimeZone.value) : ''
  if (!paused.value) { startStream(); void refreshValues() }
}
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void loadDevices()
  void refresh()
  timer = setInterval(() => { if (socket?.readyState !== WebSocket.OPEN) void refreshValues() }, 3000)
})
onUnmounted(() => {
  disposed = true
  refreshSequence.value++
  refreshController?.abort()
  deviceController?.abort()
  stopStream()
  if (timer) clearInterval(timer)
})
</script>

<template>
  <div class="page page-fixed iot-page monitor-page">
    <div class="page-head visually-hidden"><h1>实时数据</h1></div>
    <div class="split iot-split monitor-workspace">
      <aside :hidden="!treeOpen||maximized" class="pane-tree device-pane" id="device-groups" aria-label="设备分组">
        <div class="pane-head"><strong>设备分组</strong><button type="button" class="iot-icon" :disabled="deviceLoading" aria-label="刷新设备分组" title="刷新设备分组" @click="loadDevices()"><RefreshRight/></button></div>
        <form class="iot-search device-search" @submit.prevent="searchDevices">
          <input v-model="deviceSearch" maxlength="120" aria-label="搜索设备名称" placeholder="搜索分组名称" @input="!deviceSearch && searchDevices()">
          <button type="submit" class="iot-icon" :disabled="deviceLoading" aria-label="搜索" title="搜索"><Search/></button>
        </form>
        <div class="device-list">
          <button type="button" class="device-item" :aria-pressed="device === null" @click="selectDevice(null)">全部</button>
          <button type="button" class="device-item" :aria-pressed="device === ''" @click="selectDevice('')">未设置标签</button>
          <button v-if="device && !devices.some(item => item.label === device)" type="button" class="device-item" aria-pressed="true">{{ device }}</button>
          <button v-for="item in devices" :key="item.label" type="button" class="device-item" :aria-pressed="device === item.label" @click="selectDevice(item.label)">
            <span>{{ item.label }}</span><small>{{ item.count }}</small>
          </button>
          <p v-if="deviceError" class="device-note" role="alert">{{ deviceError }}</p>
          <p v-else-if="deviceLoading" class="device-note" role="status">读取设备分组…</p>
          <p v-else-if="!devices.length" class="device-note">没有匹配的设备标签</p>
        </div>
        <div v-if="devicePages > 1" class="device-pager" aria-label="设备分页">
          <button type="button" class="outline" aria-label="设备上一页" :disabled="deviceLoading || devicePage <= 1" @click="loadDevices(devicePage - 1)">‹</button>
          <span>{{ devicePage }} / {{ devicePages }}</span>
          <button type="button" class="outline" aria-label="设备下一页" :disabled="deviceLoading || devicePage >= devicePages" @click="loadDevices(devicePage + 1)">›</button>
        </div>
      </aside>
      <button v-if="!maximized" type="button" class="iot-fold monitor-device-toggle" :aria-expanded="treeOpen" aria-controls="device-groups" :aria-label="treeOpen ? '收起设备分组' : '展开设备分组'" @click="treeOpen = !treeOpen">
        <span class="monitor-device-toggle-label">{{ treeOpen ? '收起设备分组' : '展开设备分组' }}</span>
      </button>
      <div class="pane-main monitor-main" :class="{ maximized }" @keydown.esc="maximized = false">
      <div v-if="error" class="alert error" role="alert">{{ error }}<button class="text-button" @click="error = ''">关闭</button></div>
      <section class="panel flush monitor-chart" aria-label="趋势区域" :style="{flexBasis: chartPercent + '%'}">
        <div class="monitor-table-head">
          <strong class="monitor-title">{{ trendPoint ? [trendPoint.code,trendPoint.name,trendPoint.unit].filter(Boolean).join(' · ') : '测点列表' }}</strong>
          <button v-if="paused" type="button" class="primary" @click="togglePause">{{ frozenAt }} 冻结 · 恢复实时</button>
          <div class="page-head-actions">
            <span class="sub monitor-update" title="页面显示更新时刻，不是设备源时间">上次更新 {{ lastUpdate || '—' }}</span>
            <span class="workbench-status" :data-tone="paused ? 'unavailable' : streamState === 'live' ? 'normal' : streamState === 'polling' ? 'warning' : streamState === 'connecting' ? 'info' : 'unavailable'" role="status">
              {{ streamState === 'live' ? '推送中' : streamState === 'polling' ? '轮询回退' : streamState === 'connecting' ? '连接中' : streamState === 'idle' ? '暂无订阅' : '离线' }}{{ paused ? ' · 已暂停' : '' }}
            </span>
            <button class="iot-icon" :title="maximized ? '退出全屏' : '全屏'" :aria-label="maximized ? '退出全屏' : '全屏'" @click="maximized = !maximized"><Close v-if="maximized"/><FullScreen v-else/></button>
          </div>
        </div>
        <div class="monitor-controls">
          <div class="iot-segment" role="group" aria-label="数据来源">
            <button title="实时" aria-label="实时" :aria-pressed="live" @click="selectMode(true)"><Timer/></button>
            <button title="历史" aria-label="历史" :aria-pressed="!live" @click="selectMode(false)"><Clock/></button>
          </div>
          <template v-if="live">
            <ElInputNumber v-model="hours" controls-position="right" aria-label="小时" :min="0" :max="24" :precision="0" :value-on-clear="0" @change="hours === 24 && (minutes = 0)"><template #prefix>时</template></ElInputNumber>
            <ElInputNumber v-model="minutes" controls-position="right" aria-label="分钟" :min="0" :max="hours === 24 ? 0 : 59" :precision="0" :value-on-clear="0"><template #prefix>分</template></ElInputNumber>
            <button class="iot-icon" :title="paused ? '恢复刷新' : '暂停显示'" :aria-label="paused ? '恢复刷新' : '暂停显示'" :disabled="listLoading" @click="togglePause"><VideoPlay v-if="paused"/><VideoPause v-else/></button>
          </template>
          <template v-else>
            <div class="monitor-dates" :title="configuredTimeZone">
              <input type="datetime-local" aria-label="开始时间" :value="formatInputInZone(historyRange.start,configuredTimeZone)" @change="editRange('start',$event)"> –
              <input type="datetime-local" aria-label="结束时间" :value="formatInputInZone(historyRange.end,configuredTimeZone)" @change="editRange('end',$event)">
            </div>
            <div class="iot-segment"><button title="上一时段" aria-label="上一时段" @click="shiftRange(-1)"><ArrowLeft/></button><button title="下一时段" aria-label="下一时段" @click="shiftRange(1)"><ArrowRight/></button></div>
          </template>
          <button class="iot-icon" title="刷新" :disabled="listLoading || paused || (!live && !trendPoint)" @click="live ? refreshValues() : trend?.load()"><RefreshRight/><span class="visually-hidden">刷新趋势</span></button>
          <button class="iot-icon" title="导出当前趋势样本" aria-label="导出当前趋势样本" :disabled="!trend?.canExport" @click="trend?.exportSamples()"><Download/></button>
          <div class="iot-segment chart-switch" role="group" aria-label="趋势视图">
            <button title="表格" aria-label="表格" :aria-pressed="asTable" @click="asTable = true"><Grid/></button>
            <button title="图表" aria-label="图表" :aria-pressed="!asTable" @click="asTable = false"><TrendCharts/></button>
          </div>
        </div>
        <p v-if="rangeError" class="alert warning" role="alert">{{rangeError}}，已恢复之前的范围。<button class="text-button" @click="rangeError=''">关闭</button></p>
        <p v-if="live && !duration" class="alert warning" role="alert">时间范围至少为 1 分钟。</p>
        <MonitorTrend v-else-if="trendPoint" ref="trend" :key="trendPoint.id" :point="trendPoint" :minutes="duration" :range="historyRange" :live="live" :sample="samples[trendPoint.id]" :as-table="asTable" @range="setDuration" @close="trendPoint = null" />
        <div v-else class="monitor-chart-empty"><ElEmpty :description="'选择下方测点的趋势图查看' + (live ? '实时' : '历史') + '数据。'" /></div>
      </section>
      <div class="monitor-splitter" role="separator" tabindex="0" aria-label="调整趋势区域高度" aria-orientation="horizontal" aria-valuemin="30" aria-valuemax="70" :aria-valuenow="chartPercent"
        @pointerdown="resizeChart" @pointermove="resizeChart" @dblclick="chartPercent = 52.3" @keydown.enter="chartPercent = 52.3"
        @keydown.up.prevent="chartPercent = Math.max(30, chartPercent-5)" @keydown.down.prevent="chartPercent = Math.min(70,chartPercent+5)"></div>
      <section class="panel flush monitor-table">
      <div class="filters">
        <label v-if="!treeOpen || maximized" class="device-select"><select aria-label="选择设备" v-model="selectedDevice">
          <option :value="null">全部设备</option><option value="">未设置标签</option>
          <option v-if="device && !devices.some(item => item.label === device)" :value="device">{{device}}</option>
          <option v-for="item in devices" :key="item.label" :value="item.label">{{item.label}}</option>
        </select><FolderOpened aria-hidden="true"/></label>
        <select aria-label="测点类型" :value="pointType" @change="setType"><option value="">测点类型　请选择</option><option v-for="(label, type) in types" :key="type" :value="type">{{label}} · {{type}}</option></select>
        <form class="iot-search" @submit.prevent="applySearch">
          <input v-model="searchInput" maxlength="120" :disabled="searchBusy" aria-label="搜索测点代码、名称或别名" placeholder="搜索测点名称/ID">
          <button type="submit" class="iot-icon" title="搜索测点" aria-label="搜索测点" :disabled="searchBusy"><Search/></button>
        </form>
        <button class="iot-icon refresh-list" title="刷新测点列表" :disabled="listLoading" @click="refresh"><RefreshRight/><span class="visually-hidden">刷新</span></button>
        <div class="iot-segment point-view" role="group" aria-label="测点列表视图">
          <button type="button" :aria-pressed="pointView === 'table'" @click="pointView = 'table'">表格</button>
          <button type="button" :aria-pressed="pointView === 'cards'" @click="pointView = 'cards'">卡片</button>
        </div>
      </div>
      <div v-if="pointView === 'table'" class="table-wrap">
        <table>
          <thead><tr><th>设备</th><th>可选测点</th><th>测点类型</th><th>样本接收时间</th><th>实时值</th><th>质量</th><th>最后有效时间</th><th>来源连接</th><th scope="col">操作</th></tr></thead>
          <tbody>
            <tr v-for="p in points"  :key="p.id" @click="trendPoint = p" :class="{'trend-selected': trendPoint?.id === p.id}">
              <td :title="p.deviceLabel">{{ p.deviceLabel || '—' }}</td>
              <td :title="p.name + ' · ' + p.code">{{ p.code }} <span v-if="p.name !== p.code" class="sub">{{p.name}}</span></td>
              <td>{{ types[p.type] || p.type }}</td>
              <td>{{ formatTime(samples[p.id]?.receivedTime) }}</td>
              <td>{{ currentValue(p) }}</td>
              <td><QualityBadge :quality="samples[p.id]?.quality" :simulated="samples[p.id]?.source === 'simulator'"/></td>
              <td>{{ formatTime(samples[p.id]?.lastGoodTime) }}</td>
              <td>{{ connName(p.connectionId) }}</td>
              <td><button type="button" class="iot-icon" title="趋势图" :aria-pressed="trendPoint?.id === p.id" :aria-label="p.code + ' 趋势'" @click.stop="toggleTrend(p)"><TrendCharts/></button></td>
            </tr>
            <tr v-if="!points.length"><td colspan="9" class="empty">{{ listLoading ? '正在读取…' : listFailed ? '读取失败' : '暂无测点' }}</td></tr>
          </tbody>
        </table>
      </div>
      <div v-else class="monitor-card-view" :aria-busy="listLoading">
        <p class="sub">仅显示当前页的 {{points.length}} 个测点。</p>
        <ul v-if="points.length" class="monitor-point-cards" aria-label="当前页测点卡片">
          <li v-for="p in points" :key="p.id" :class="{'trend-selected':trendPoint?.id === p.id}">
            <div class="monitor-point-title">
              <strong>{{p.code}}</strong><span v-if="p.name && p.name !== p.code">{{p.name}}</span>
            </div>
            <dl>
              <div><dt>当前值</dt><dd class="mono">{{currentValue(p)}}</dd></div>
              <div><dt>质量</dt><dd><QualityBadge :quality="samples[p.id]?.quality" :simulated="samples[p.id]?.source === 'simulator'"/></dd></div>
              <div><dt>设备</dt><dd>{{p.deviceLabel || '—'}}</dd></div>
              <div><dt>测点类型</dt><dd>{{types[p.type] || p.type}}</dd></div>
              <div><dt>样本接收时间</dt><dd class="mono">{{formatTime(samples[p.id]?.receivedTime)}}</dd></div>
              <div><dt>最后有效时间</dt><dd class="mono">{{formatTime(samples[p.id]?.lastGoodTime)}}</dd></div>
              <div><dt>来源连接</dt><dd>{{connName(p.connectionId)}}</dd></div>
            </dl>
            <button type="button" class="outline" :aria-pressed="trendPoint?.id === p.id" :aria-label="p.code + ' 趋势'" @click="toggleTrend(p)">趋势图</button>
          </li>
        </ul>
        <p v-else class="empty">{{listLoading ? '正在读取…' : listFailed ? '读取失败' : '暂无测点'}}</p>
      </div>
      <nav class="monitor-pager" aria-label="测点分页">
        <ElConfigProvider :locale="zhCn"><ElPagination :current-page="page" :page-size="pageSize" :page-sizes="[10,20,50,100]" :total="total" :disabled="listLoading" background layout="total, sizes, prev, pager, next, jumper" @update:current-page="changePage" @update:page-size="changePage(1,$event)" /></ElConfigProvider>
      </nav>
      </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.monitor-workspace > .device-pane[hidden] { display: none !important; }
.monitor-device-toggle-label { display: none; }
.device-search { margin: 8px; }
.device-pager { display: flex; align-items: center; padding: 6px; justify-content: space-between; border-top: 1px solid var(--c-line); }
.device-list { flex: 1; overflow: auto; }
.device-item { width: 100%; text-align: left; min-height: 32px; display: flex; align-items: center; justify-content: space-between; gap: 5px; border: 0; background: transparent; padding: 4px 12px 4px 26px; overflow-wrap: anywhere; }
.device-item[aria-pressed=true], .trend-selected { background: var(--c-primary-soft); color: var(--c-primary-active); }
.device-item:hover { background: var(--c-panel-2); }
.device-item small,.device-note { color: var(--c-muted); font-size: 12px; }
.device-note { padding: 6px 10px; overflow-wrap: anywhere; }
.monitor-workspace > .monitor-main { gap: 0; overflow: auto; }
.monitor-main.maximized { position: fixed; inset: 0; z-index: 30; background: var(--c-bg); }
.monitor-title { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; min-width:0; }
.monitor-table tbody tr:has(button) { cursor:pointer; }
@media (max-height:800px) and (min-width:960px) {
  .monitor-main .monitor-controls {padding:4px 8px;gap:5px}
  .monitor-main .monitor-table .filters {padding:5px 0}
  .monitor-main .monitor-table {min-height:240px}
}
.monitor-table-head { height: 41px; padding-left: 8px; }
.monitor-chart { flex: 0 1 auto; min-height: 220px; display: flex; flex-direction: column; overflow: auto; }
.monitor-controls { display: flex; align-items: center; gap: 10px; padding: 10px 14px; flex-wrap: wrap; }
.monitor-controls .el-input-number { width: 120px; }
.monitor-controls .el-input-number :deep(.el-input__wrapper) { border-radius: 2px; }
.monitor-controls .el-input-number :deep(.el-input__inner) { height: 30px; }
.monitor-controls .iot-icon, .refresh-list { width: 30px; height: 32px; background: var(--c-panel-2); }
.monitor-controls .iot-icon + .iot-icon { margin-left: 2px; }
.monitor-controls .iot-segment button { width: 36px; padding: 0; }
.monitor-controls .iot-segment svg { width: 16px; }
.chart-switch { margin-left: auto; }
.monitor-chart-empty { flex: 1; display: grid; place-items: center; color: var(--c-muted); padding: 12px; text-align: center; }
.monitor-dates { display: flex; flex-wrap: wrap; align-items: center; gap: 4px; color: var(--c-text-2); }
.monitor-dates input { max-width: 100%; padding: 3px; }
.monitor-splitter { display: grid; place-items: center; height: 6px; flex: none; cursor: ns-resize; touch-action: none; }
.monitor-splitter::after { content: ''; width: 32px; height: 6px; background: radial-gradient(var(--c-line-strong) 1px,transparent 1px) 0 0/4px 4px; }
.monitor-splitter:hover { background: var(--c-line); }
.monitor-table { flex: 1; min-height: 205px; display: flex; flex-direction: column; padding: 0 10px; }
.monitor-table .filters { flex: none; gap: 10px; padding: 10px 0; border: 0; }
.filters :is(.iot-search,select,.device-select) { width: 200px; max-width: 100%; height: 32px; color: var(--c-text-2); }
.filters .device-select { width: 240px; position: relative; }
.filters .device-select select { width: 100%; appearance: none; padding-right: 32px; }
.device-select svg { width: 14px; position: absolute; right: 14px; top: 9px; pointer-events: none; }
.monitor-table .table-wrap { flex: 1; border-color: var(--c-line-light); min-height: 88px; container-type: inline-size; }
.monitor-table :is(td,th) { min-width: 120px; white-space: nowrap; }
.monitor-table :is(td,th):is(:first-child,:nth-child(2)):not(.empty) { min-width: 200px; max-width: 200px; overflow: hidden; text-overflow: ellipsis; }
.monitor-table :is(td,th):is(:nth-child(4),:nth-child(7)) { min-width: 180px; }
.monitor-table td:nth-child(5) { text-align: right; }
@container (max-width: 1030px) {
  .monitor-table :is(td,th):is(:first-child,:nth-child(2)):not(.empty) { min-width: 145px; max-width: 145px; }
  .monitor-table :is(td,th):nth-child(3) { min-width: 88px; }
}
@container (max-width: 830px) {
  .monitor-table :is(td,th):is(:first-child,:nth-child(2)):not(.empty) { min-width: 112px; max-width: 112px; }
  .monitor-table :is(td,th):nth-child(5) { min-width: 96px; }
}
.monitor-table :is(th,td):last-child:not(.empty) { position: sticky; right: 0; min-width: 80px; text-align: center; background: var(--c-panel); box-shadow: -5px 0 8px -6px #0003; padding-block: 2px; }
.monitor-table th:last-child { z-index: 2; }
.monitor-table .empty { position: sticky; left: 0; }

.point-view { flex:none; }
.point-view button { min-height:32px; padding-inline:9px; }
.monitor-card-view { min-height:0; min-width:0; flex:1; overflow:auto; padding:8px 10px; }
.monitor-card-view > p { margin:0 0 8px; }
.monitor-point-cards { margin:0; padding:0; display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,260px),1fr)); gap:8px; list-style:none; }
.monitor-point-cards > li { min-width:0; padding:10px; border:1px solid var(--c-line); border-radius:var(--radius); background:var(--c-panel); }
.monitor-point-cards > li.trend-selected { border-color:var(--c-primary); background:var(--c-primary-soft); }
.monitor-point-title { display:flex; flex-wrap:wrap; gap:4px 8px; overflow-wrap:anywhere; }
.monitor-point-title span, .monitor-point-cards dt { color:var(--c-text-2); }
.monitor-point-cards dl { margin:8px 0; display:grid; gap:3px; font-size:13px; }
.monitor-point-cards dl div { display:grid; grid-template-columns:7em minmax(0,1fr); gap:6px; }
.monitor-point-cards dd { margin:0; overflow-wrap:anywhere; font-variant-numeric:tabular-nums; }
.monitor-point-cards .outline { min-height:36px; }
@media(max-width:900px) { .monitor-card-view { max-height:55vh; } }
.monitor-pager { display: flex; flex: none; padding: 8px 0 18px; overflow-x: auto; }
.monitor-pager :deep(.el-pagination) { margin-left: auto; flex: none; }
@media (max-width: 900px) {
  .device-pane { min-height: 190px; }
  .monitor-workspace > .monitor-device-toggle {
    display: inline-flex;
    align-self: flex-start;
    width: auto;
    min-height: 36px;
    padding: 4px 10px;
    border: 1px solid var(--c-line-strong);
    border-radius: var(--radius);
    color: var(--c-text);
    background: var(--c-panel);
  }
  .monitor-device-toggle::before, .monitor-device-toggle::after { display: none; }
  .monitor-device-toggle-label { display: inline; }
  .monitor-chart { min-height: 380px; }
  .monitor-table { min-height: 420px; }
  .monitor-table .table-wrap { max-height: 55vh; }
  .monitor-update, .monitor-splitter { display: none; }
  .monitor-controls { padding: 8px; gap: 6px; }
  .monitor-controls .el-input-number { width: 102px; }
  .monitor-workspace > .monitor-main { gap: 8px; }
}
</style>
