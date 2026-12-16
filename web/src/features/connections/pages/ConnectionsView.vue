<script setup lang="ts">
import {connectionStateLabel,connectionReasonLabel} from '../../../shared/presentation/connectionStateLabels'
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Close, Plus, RefreshRight, Search } from '@element-plus/icons-vue'
import { ElEmpty } from 'element-plus/es/components/empty/index'
import 'element-plus/es/components/empty/style/css'
import { request, type Connection, type Page, type Point, type Sample } from '../../../shared/api/client'
import RecordEditor from '../../points/components/RecordEditor.vue'
import ConnectionTemplateImport from '../ConnectionTemplateImport.vue'
import { formatInZone } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'
import SimulatedPoints from '../components/SimulatedPoints.vue'
import OpcuaBrowser from '../components/OpcuaBrowser.vue'
import AppModal from '../../../components/ui/AppModal.vue'
import {
  CONNECTIONS_PAGE_SIZE, POINTS_PAGE_SIZE, DEFAULT_POLL_INTERVAL_MS, DEFAULT_VALUE_TIMEOUT_MS,
  connectionsQuery, connectionPointsQuery, validateSearchTerm, parseRoutePage, pageInfo,
  createRequestGate, isAbortError, ownedSamples, markSamplesStale, samePointIds, routeParam,
} from '../connectionsView'

import {channelQuery,channelTab,channelReturnLink,readChannelGroups,writeChannelGroups,type ChannelReturn,type ChannelTab} from '../connectionWorkspace'

const props = defineProps<{ id?: string; pollIntervalMs?: number; valueTimeoutMs?: number; statusIntervalMs?: number }>()
const route = useRoute()
const router = useRouter()

type Conn = Connection & { groupName?: string; lastTransition?: { timeMs: number; state: string; reason: string } | null }
type ConnStatus = { id?: string; enabled?: boolean; state?: string; pointCount?: number; lastTransition?: { timeMs: number; state: string; reason: string } | null }
type Tab = Exclude<ChannelTab, 'browse'>
const detailTabs: readonly { id: Tab; label: string }[] = [
  { id: 'basic', label: '基本信息' }, { id: 'points', label: '点位' }, { id: 'realtime', label: '实时数据' },
  { id: 'logs', label: '实时日志' }, { id: 'status', label: '状态记录' },
]

// ---- 连接树（服务端搜索 + 分页） ----
const connections = ref<Conn[]>([])
const connectionsTotal = ref(0)
const loading = ref(true)
const connectionsError = ref('')
const error = ref('')
const tested = ref('')
const simOpen=ref(false)
const busy = ref(false)
const treePage = ref(parseRoutePage(route.query.treePage))
const treeQuery = ref(routeParam(route.query.treeQ))
const treeSearchInput = ref(treeQuery.value)
const treeSearchApplied = ref(treeQuery.value)
const treeGate = createRequestGate()
let treeSearchTimer: ReturnType<typeof setTimeout> | undefined

const treeInfo = computed(() => pageInfo(connectionsTotal.value, treePage.value, CONNECTIONS_PAGE_SIZE))
const grouped = computed(() => {
  const groups = new Map<string, Conn[]>()
  for (const c of connections.value) {
    const key = c.groupName?.trim() || '默认分组'
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key)!.push(c)
  }
  return [...groups.entries()].map(([name, items]) => ({ name, items }))
})

// ---- 当前选中连接：路由 ID 是唯一选择源 ----
const selectedId = computed(() => routeParam(route.params.id))
const detached = ref<Conn | null>(null)
const status = ref<ConnStatus | null>(null)
const statusLoading = ref(false)
const selected = computed<Conn | null>(() => {
  const conn = connections.value.find(c => c.id === selectedId.value) || detached.value
  if (!conn) return null
  return status.value ? { ...conn, enabled: status.value.enabled ?? conn.enabled, state: status.value.state ?? conn.state } : conn
})

// ---- 详情状态（点位/样本/日志/实时） ----
const tab = ref<Tab>('basic')
const tabFocus = ref<Tab>('basic')
const statusError = ref('')
const pointsError = ref('')
const detailPoints = ref<Point[]>([])
const pointsTotal = ref(0)
const pointsPage = ref(parseRoutePage(route.query.pointsPage))
const pointsPageSize = POINTS_PAGE_SIZE
const pointsSearchInput = ref(routeParam(route.query.pointsQ))
const pointsSearchApplied = ref(routeParam(route.query.pointsQ))
const pointsLoading = ref(false)
const pointsFailed = ref(false)
const knownPointPage = computed(() => !pointsLoading.value && !pointsFailed.value)
const visiblePoints = computed(() => knownPointPage.value ? detailPoints.value : [])
const detailLoading = computed(() => statusLoading.value || pointsLoading.value)
const pointsInfo = computed(() => pageInfo(pointsTotal.value, pointsPage.value, pointsPageSize))
const detailSamples = ref<Record<string, Sample & { connectionState?: string }>>({})
const samplesLoaded = ref(false)
const hasAnySample = computed(() => Object.keys(detailSamples.value).length > 0)
const live = reactive({ state: 'idle' as 'idle' | 'loading' | 'ok' | 'failed', lastSuccessMs: 0, lastAttemptMs: 0, failures: 0, error: '' })
const valuesInFlight = ref(false)
const inactiveStates = new Set(['disabled', 'disconnected', 'connecting', 'reconnecting', 'error'])
const channelOffline = computed(() => {
  const connection = selected.value
  return !!connection && (!connection.enabled || inactiveStates.has(connection.state || ''))
})
const logs = ref<Array<{ id: string; timeMs: number; state: string; reason: string }>>([])
const logsNext = ref<string | null>(null)
const logsLoading = ref(false)
const logsError = ref('')
const logsLoaded = ref(false)
const logsRetryMore = ref(false)
const eventTab = (value: Tab) => value === 'logs' || value === 'status'
const browsing = ref(false)
const browseEntry = ref<HTMLButtonElement | null>(null)
const editing = ref('')
const createOpen = ref(false)
const importDialog = ref<HTMLDialogElement | null>(null)
const importEntry = ref<HTMLButtonElement | null>(null)
const importActivity = ref<'idle' | 'preview' | 'commit'>('idle')
function closeImportDialog() {
  if (importActivity.value !== 'commit') importDialog.value?.close()
}
function restoreImportFocus() {
  if (!importDialog.value?.open) importEntry.value?.focus({ preventScroll: true })
}
const treeOpen = ref(true), showList = ref(false)
let savedChannel:ChannelReturn|undefined
function availableSessionStorage():Storage|undefined{
  try{return typeof window!=='undefined'?window.sessionStorage:undefined}catch{return undefined}
}
const foldedGroups=ref(readChannelGroups(availableSessionStorage()))
function storeGroup(name:string,event:Event){
  const open=(event.currentTarget as HTMLDetailsElement).open
  if(foldedGroups.value.has(name)===!open)return
  const next=new Set(foldedGroups.value)
  if(open)next.delete(name)
  else next.add(name)
  foldedGroups.value=next
  writeChannelGroups(availableSessionStorage(),next)
}
const channelContext=computed<ChannelReturn>(()=>({id:selectedId.value,tab:tab.value,treeQ:treeQuery.value,
  treePage:treePage.value,pointsQ:pointsSearchApplied.value,pointsPage:pointsPage.value}))
const deviceLink=computed(()=>({path:'/devices',query:channelQuery(channelContext.value)}))
const pointImportLink=computed(()=>({path:'/points/import',query:channelQuery(channelContext.value)}))
function pointMaintenance(id:string){
  return {path:'/points',query:{...channelQuery(channelContext.value),editPoint:id}}
}
const removingId = ref('')

const statusGate = createRequestGate()
const pointsGate = createRequestGate()
const valuesGate = createRequestGate()
const logsGate = createRequestGate()

const quality: Record<string, string> = { good: '正常', bad: '无效', uncertain: '不确定', stale: '过期', unknown: '未知' }
const protocolLabels: Record<string, string> = { simulator: '仿真', modbus_tcp: 'Modbus TCP', modbus_rtu: 'Modbus RTU', opcua: 'OPC UA', mqtt: 'MQTT', http: 'HTTP JSON' }

function protocolText(protocol: string) { return protocolLabels[protocol] || protocol }
function stateText(c: Conn) { return c.enabled ? connectionStateLabel(c.state) : '未运行' }
function stateTag(c: Conn) { return !c.enabled ? 'tag' : c.state === 'connected' ? 'tag good' : c.state === 'error' ? 'tag bad' : 'tag warn' }
// 接收/最后有效/状态变化时间均为 UTC 瞬间；按系统配置时区显示。
function formatTime(stamp?: number | string) { return stamp ? formatInZone(stamp, configuredTimeZone.value) : '—' }
function msg(e: unknown) { error.value = e instanceof Error ? e.message : '请求失败' }

const pollIntervalMs = computed(() => Number(props.pollIntervalMs) > 0 ? Number(props.pollIntervalMs) : DEFAULT_POLL_INTERVAL_MS)
const valueTimeoutMs = computed(() => Number(props.valueTimeoutMs) > 0 ? Number(props.valueTimeoutMs) : DEFAULT_VALUE_TIMEOUT_MS)

function routeQueryValue(key: string) { return routeParam((route.query as Record<string, unknown>)[key]) }

function buildQuery(extra: Record<string, string> = {}) {
  const query: Record<string, string> = {}
  for (const [key, value] of Object.entries(route.query)) {
    const text = routeParam(value)
    if (text) query[key] = text
  }
  for (const [key, value] of Object.entries(extra)) {
    if (value) query[key] = value
    else delete query[key]
  }
  return query
}

// ---- 连接树加载 ----
async function loadConnections() {
  const ticket = treeGate.begin()
  loading.value = true
  connectionsError.value = ''
  try {
    const result = await request<Page<Conn>>(connectionsQuery({ q: treeQuery.value, page: treePage.value, pageSize: CONNECTIONS_PAGE_SIZE }), 'GET', undefined, ticket.signal)
    if (!ticket.current()) return
    const info = pageInfo(result.total, result.page || treePage.value, result.pageSize || CONNECTIONS_PAGE_SIZE)
    if (treePage.value > info.pageCount) {
      treePage.value = info.pageCount
      syncTreeQuery()
      void loadConnections()
      return
    }
    connections.value = result.items
    connectionsTotal.value = result.total
    if (result.page && result.page !== treePage.value) { treePage.value = result.page; syncTreeQuery() }
  } catch (e) {
    if (ticket.current() && !isAbortError(e)) connectionsError.value = e instanceof Error ? e.message : '读取连接失败'
  } finally {
    if (ticket.current()) loading.value = false
  }
}
function syncTreeQuery() {
  void router.replace({ path: route.path, query: buildQuery({ treePage: treePage.value > 1 ? String(treePage.value) : '', treeQ: treeQuery.value }) })
}
function onTreeSearchInput(event: Event) {
  const target = event.target as HTMLInputElement
  treeSearchInput.value = target.value
  if (treeSearchTimer) clearTimeout(treeSearchTimer)
  treeSearchTimer = setTimeout(() => {
    const checked = validateSearchTerm(treeSearchInput.value)
    if (!checked.ok) { error.value = checked.error; return }
    error.value = ''
    treeQuery.value = checked.term
    treeSearchApplied.value = checked.term
    treePage.value = 1
    syncTreeQuery()
    void loadConnections()
  }, 250)
}
function changeTreePage(delta: number) {
  const info = treeInfo.value
  const next = Math.min(info.pageCount, Math.max(1, info.page + delta))
  if (next === treePage.value) return
  treePage.value = next
  syncTreeQuery()
  void loadConnections()
}

// ---- 选中连接：路由变化时先清空旧详情，再按选中 ID 加载 ----
function resetSamples() {
  detailSamples.value = {}
  samplesLoaded.value = false
  live.state = 'idle'
  live.lastSuccessMs = 0
  live.lastAttemptMs = 0
  live.failures = 0
  live.error = ''
}
function clearDetail() {
  stopPolling()
  stopStatusPolling()
  statusGate.cancel()
  pointsGate.cancel()
  valuesGate.cancel()
  logsGate.cancel()
  status.value = null
  detached.value = null
  statusError.value = ''
  pointsError.value = ''
  statusLoading.value = false
  detailPoints.value = []
  pointsTotal.value = 0
  pointsLoading.value = false
  pointsFailed.value = false
  logs.value = []
  logsNext.value = null
  logsLoading.value = false
  logsError.value = ''
  logsLoaded.value = false
  logsRetryMore.value = false
  resetSamples()
  pointsPage.value = parseRoutePage(route.query.pointsPage)
  pointsSearchInput.value = routeQueryValue('pointsQ')
  pointsSearchApplied.value = pointsSearchInput.value
}
function openSelection() {
  clearDetail()
  if (!selectedId.value) return
  const requestedTab=channelTab(route.query.channelTab)
  tab.value=tabFocus.value=requestedTab==='browse'?'basic':requestedTab
  statusLoading.value = true
  void loadStatus()
  void loadPoints()
  startStatusPolling()
  if (eventTab(tab.value)) void loadLogs()
}
function simCreated(){
  simOpen.value=false
  pointsSearchInput.value=pointsSearchApplied.value=''
  pointsPage.value=1
  void router.replace({ path: route.path, query: buildQuery({ channelTab: 'points', pointsQ: '', pointsPage: '' }) })
  refreshDetail()
  void loadConnections()
}
function refreshDetail() {
  if (!selectedId.value) return
  statusLoading.value = true
  void loadStatus()
  void loadPoints()
}
async function loadStatus() {
  const id = selectedId.value
  if (!id) return
  const ticket = statusGate.begin()
  statusLoading.value = true
  try {
    const inList = connections.value.some(c => c.id === id)
    const [conn, st] = await Promise.all([
      inList ? Promise.resolve(null) : request<Conn>('/connections/' + encodeURIComponent(id), 'GET', undefined, ticket.signal),
      request<ConnStatus>('/connections/' + encodeURIComponent(id) + '/status', 'GET', undefined, ticket.signal),
    ])
    if (!ticket.current() || selectedId.value !== id) return
    if (st?.id && st.id !== id) { statusError.value = '连接状态响应归属不一致，已丢弃'; return }
    if (conn) {
      if (conn.id !== id) { statusError.value = '连接信息响应归属不一致，已丢弃'; return }
      detached.value = conn
    }
    status.value = st
    statusError.value = ''
  } catch (e) {
    if (!ticket.current() || selectedId.value !== id || isAbortError(e)) return
    statusError.value = e instanceof Error ? e.message : '读取连接状态失败'
  } finally {
    if (ticket.current()) statusLoading.value = false
  }
}
async function loadPoints() {
  const id = selectedId.value
  if (!id) return
  const ticket = pointsGate.begin()
  pointsLoading.value = true
  pointsFailed.value = false
  pointsError.value = ''
  stopPolling()
  resetSamples()
  try {
    const result = await request<Page<Point>>(connectionPointsQuery(id, { q: pointsSearchApplied.value, page: pointsPage.value, pageSize: pointsPageSize }), 'GET', undefined, ticket.signal)
    if (!ticket.current() || selectedId.value !== id) return
    const foreign = result.items.filter(p => p && p.connectionId && p.connectionId !== id)
    if (foreign.length) {
      detailPoints.value = []
      pointsTotal.value = 0
      pointsFailed.value = true
      pointsError.value = '点位响应归属不一致，已丢弃'
      return
    }
    const info = pageInfo(result.total, result.page || pointsPage.value, result.pageSize || pointsPageSize)
    if (pointsPage.value > info.pageCount) {
      pointsPage.value = info.pageCount
      syncPointsQuery()
      void loadPoints()
      return
    }
    detailPoints.value = result.items
    pointsTotal.value = result.total
    if (result.page && result.page !== pointsPage.value) { pointsPage.value = result.page; syncPointsQuery() }
    if (tab.value === 'realtime') startPolling()
  } catch (e) {
    if (!ticket.current() || selectedId.value !== id || isAbortError(e)) return
    pointsFailed.value = true
    detailPoints.value = []
    pointsTotal.value = 0
    pointsError.value = e instanceof Error ? e.message : '读取连接点位失败'
  } finally {
    if (ticket.current()) pointsLoading.value = false
  }
}
function syncPointsQuery() {
  void router.replace({ path: route.path, query: buildQuery({ pointsPage: pointsPage.value > 1 ? String(pointsPage.value) : '', pointsQ: pointsSearchApplied.value }) })
}
function changePointsPage(delta: number) {
  const info = pointsInfo.value
  const next = Math.min(info.pageCount, Math.max(1, info.page + delta))
  if (next === pointsPage.value) return
  pointsPage.value = next
  syncPointsQuery()
  void loadPoints()
}
function onPointsSearchInput(event: Event) {
  pointsSearchInput.value = (event.target as HTMLInputElement).value
}
function applyPointsSearch() {
  const checked = validateSearchTerm(pointsSearchInput.value)
  if (!checked.ok) { pointsError.value = checked.error; return }
  pointsError.value = ''
  pointsSearchApplied.value = checked.term
  pointsPage.value = 1
  syncPointsQuery()
  void loadPoints()
}

// ---- 实时值：失败/超时立即降级为过期，恢复后重新拉取并校验归属 ----
async function loadValues() {
  if (tab.value !== 'realtime' || valuesInFlight.value) return
  const id = selectedId.value
  const ids = detailPoints.value.map(p => p.id)
  if (!id || !ids.length) return
  valuesInFlight.value = true
  const ticket = valuesGate.begin()
  live.lastAttemptMs = Date.now()
  if (!samplesLoaded.value) live.state = 'loading'
  const controller = new AbortController()
  let timedOut = false
  const relay = () => controller.abort()
  ticket.signal.addEventListener('abort', relay, { once: true })
  const timer = setTimeout(() => { timedOut = true; controller.abort() }, valueTimeoutMs.value)
  try {
    const result = await request<{ items: Array<Sample & { connectionState?: string }> }>('/values/latest', 'POST', { pointIds: ids }, controller.signal)
    if (!ticket.current() || selectedId.value !== id) return
    if (!samePointIds(ids, detailPoints.value.map(p => p.id))) return
    const { samples } = ownedSamples(result.items, ids)
    // An unavailable point can return an unknown/null placeholder instead of
    // an old value. Keep an already seen reading, but never label it current.
    const retained: typeof detailSamples.value = {}
    for (const pointId of ids) {
      const next = samples[pointId]
      const previous = detailSamples.value[pointId]
      if (previous?.value != null && (!next || (next.value == null && (channelOffline.value || next.quality === 'unknown' || inactiveStates.has(next.connectionState || ''))))) {
        retained[pointId] = previous
      }
    }
    detailSamples.value = { ...samples, ...markSamplesStale(retained) }
    samplesLoaded.value = true
    live.state = 'ok'
    live.lastSuccessMs = Date.now()
    live.failures = 0
    live.error = ''
  } catch (e) {
    if (!ticket.current() || selectedId.value !== id) return
    if (isAbortError(e) && !timedOut) return
    live.state = 'failed'
    live.failures += 1
    live.error = timedOut ? '请求超时' : (e instanceof Error ? e.message : '请求失败')
    detailSamples.value = markSamplesStale(detailSamples.value)
  } finally {
    if (ticket.current()) valuesInFlight.value = false
    clearTimeout(timer)
    ticket.signal.removeEventListener('abort', relay)
  }
}
const liveStatusText = computed(() => {
  const seconds = Math.max(1, Math.round(pollIntervalMs.value / 1000))
  if (live.state === 'failed') {
    return '实时读取失败：' + live.error + '。本页样本已标记为过期（不再显示为正常），每 ' + seconds + ' 秒重试（连续失败 ' + live.failures + ' 次）；最后成功更新：' + (live.lastSuccessMs ? formatTime(live.lastSuccessMs) : '尚未成功')
  }
  if (live.state === 'loading') return '正在读取实时数据…'
  return ''
})
function refreshLive() {
  if (!statusLoading.value) void loadStatus()
  void loadValues()
}
let poll: ReturnType<typeof setInterval> | undefined
function startPolling() {
  stopPolling()
  if (tab.value !== 'realtime' || !selectedId.value || !detailPoints.value.length) return
  void loadValues()
  poll = setInterval(() => { if (tab.value === 'realtime') void loadValues() }, pollIntervalMs.value)
}
function stopPolling() {
  if (poll !== undefined) clearInterval(poll)
  poll = undefined
  valuesGate.cancel()
  valuesInFlight.value = false
}
let statusPoll: ReturnType<typeof setInterval> | undefined
function stopStatusPolling() {
  if (statusPoll !== undefined) clearInterval(statusPoll)
  statusPoll = undefined
}
function startStatusPolling() {
  stopStatusPolling()
  if (tab.value !== 'status' && tab.value !== 'realtime') return
  statusPoll = setInterval(() => { if (!statusLoading.value) void loadStatus() }, props.statusIntervalMs || 15000)
}
function switchTab(next: Tab) {
  if (channelTab(route.query.channelTab) === next) return
  void router.replace({ path: route.path, query: buildQuery({ channelTab: next === 'basic' ? '' : next }) })
}
function activateTab(next: Tab) {
  if (tab.value === next) return
  tab.value = tabFocus.value = next
  if (eventTab(next)) void loadLogs()
  else {
    logsGate.cancel()
    logsLoading.value = false
  }
  if (next === 'realtime' && !pointsLoading.value) startPolling()
  else stopPolling()
  if (next === 'status' || next === 'realtime') {
    if (!statusLoading.value) void loadStatus()
  }
  startStatusPolling()
}
function onTabKey(event: KeyboardEvent) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
  const index = detailTabs.findIndex(item => item.id === tabFocus.value)
  const last = detailTabs.length - 1
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? last :
    event.key === 'ArrowLeft' ? (index + last) % detailTabs.length :
    event.key === 'ArrowRight' ? (index + 1) % detailTabs.length : -1
  if (next < 0) return
  const list = event.currentTarget as HTMLElement
  const control = list.querySelector<HTMLButtonElement>(`#channel-tab-${detailTabs[next].id}`)
  if (!control) return
  event.preventDefault()
  control.focus()
}
function onTabFocusOut(event: FocusEvent) {
  if (!(event.relatedTarget instanceof Node) || !(event.currentTarget as HTMLElement).contains(event.relatedTarget)) tabFocus.value = tab.value
}

// ---- 实时日志 ----
async function loadLogs(more = false) {
  const id = selectedId.value
  if (!id || !eventTab(tab.value) || (more && (!logsNext.value || logsLoading.value))) return
  const ticket = logsGate.begin()
  logsLoading.value = true
  logsError.value = ''
  logsRetryMore.value = more
  try {
    const suffix = more && logsNext.value ? '&before=' + encodeURIComponent(logsNext.value) : ''
    const result = await request<{ items: Array<{ id: string; timeMs: number; state: string; reason: string }>; next?: string | null }>('/connections/' + encodeURIComponent(id) + '/logs?limit=50' + suffix, 'GET', undefined, ticket.signal)
    if (!ticket.current() || selectedId.value !== id) return
    logs.value = more ? [...logs.value, ...result.items] : result.items
    logsNext.value = result.next || null
    logsLoaded.value = true
  } catch (e) {
    if (ticket.current() && selectedId.value === id && !isAbortError(e)) logsError.value = e instanceof Error ? e.message : '读取通道事件失败'
  } finally {
    if (ticket.current()) logsLoading.value = false
  }
}

// ---- 样本显示 ----
function sampleOf(pointId: string) { return detailSamples.value[pointId] }
function sampleValueText(point: Point) {
  const sample = sampleOf(point.id)
  if (!sample || sample.value == null || sample.value === '') return '—'
  return String(sample.value) + ' ' + point.unit
}
function displayQuality(pointId: string) {
  const sample = sampleOf(pointId)
  if (!sample) return 'unknown'
  const connectedAt = status.value?.lastTransition
  const receivedAt = sample.receivedTime ? Date.parse(sample.receivedTime) : NaN
  const beforeConnection = connectedAt?.state === 'connected' && Number.isFinite(receivedAt) && receivedAt < connectedAt.timeMs
  return sample.value != null && (channelOffline.value || beforeConnection || inactiveStates.has(sample.connectionState || '')) ? 'stale' : sample.quality
}
function sampleQualityText(pointId: string) { return quality[displayQuality(pointId) || 'unknown'] || '未知' }
function sampleQualityTag(pointId: string) {
  const value = displayQuality(pointId)
  return value === 'good' ? 'tag good' : value === 'bad' ? 'tag bad' : (value === 'uncertain' || value === 'stale') ? 'tag warn' : 'tag'
}

// ---- 操作 ----
function select(c: Conn) {
  if (selectedId.value === c.id) return
  showList.value=false
  savedChannel=undefined
  tabFocus.value = 'basic'
  void router.push({ path: '/connections/' + encodeURIComponent(c.id), query: buildQuery({ treePage: treePage.value > 1 ? String(treePage.value) : '', treeQ: treeQuery.value, pointsPage: '', pointsQ: '',channelTab:'' }) })
}
function switchAccessView(list: boolean) {
  if(list){
    if(selectedId.value)savedChannel={...channelContext.value}
    showList.value=true
    if(selectedId.value)goAllConnections()
  }else{
    showList.value=false
    if(selectedId.value||!savedChannel)return
    const context={...savedChannel,treeQ:treeQuery.value,treePage:treePage.value}
    savedChannel=undefined
    void router.push(channelReturnLink(context))
  }
}
function goAllConnections() {
  void router.push({path:'/connections',query:buildQuery({treePage:treePage.value>1?String(treePage.value):'',
    treeQ:treeQuery.value,pointsPage:'',pointsQ:'',channelTab:''})})
}
async function refreshAll() {
  await loadConnections()
  if (selectedId.value) refreshDetail()
}
async function toggle(c: Conn) {
  busy.value = true; error.value = ''; tested.value = ''
  try {
    await request('/connections/' + encodeURIComponent(c.id) + '/' + (c.enabled ? 'stop' : 'start'), 'POST', {})
    await loadConnections()
    if (selectedId.value === c.id) refreshDetail()
  } catch (e) { msg(e) } finally { busy.value = false }
}
async function testConnection(c: Conn) {
  busy.value = true; error.value = ''; tested.value = ''
  try {
    const result = await request<{ ok: boolean; detail: string }>('/connections/' + encodeURIComponent(c.id) + '/test', 'POST', {})
    if (result.ok) tested.value=c.id
    else error.value = '连接「' + c.name + '」测试失败：' + (result.detail || '未知原因')
  } catch (e) { msg(e) } finally { busy.value = false }
}
async function restart(c: Conn) {
  if (!confirm('确定重启连接「' + c.name + '」？采集将短暂中断。')) return
  busy.value = true
  try {
    await request('/connections/' + encodeURIComponent(c.id) + '/restart', 'POST', {})
    await loadConnections()
    if (selectedId.value === c.id) refreshDetail()
  } catch (e) { msg(e) } finally { busy.value = false }
}
async function duplicate(c: Conn) {
  busy.value = true
  try {
    await request<{ name: string }>('/connections/' + encodeURIComponent(c.id) + '/duplicate', 'POST', {})
    await loadConnections()
  } catch (e) { msg(e) } finally { busy.value = false }
}
async function remove(c: Conn) {
  if (!confirm('确定删除连接「' + c.name + '」？仍有测点时将被拒绝。')) return
  removingId.value = c.id; busy.value = true
  try {
    await request('/connections/' + encodeURIComponent(c.id), 'DELETE', { expectedVersion: c.version })
    if(savedChannel?.id===c.id)savedChannel=undefined
    if (selectedId.value === c.id) goAllConnections()
    await loadConnections()
  } catch (e) { msg(e) } finally { removingId.value = ''; busy.value = false }
}

// ---- 新建连接弹窗 ----
const defaultNetwork = () => ({ host: '127.0.0.1', port: 502, timeoutMs: 3000, endpoint: 'opc.tcp://127.0.0.1:4840', allowInsecure: false, sampleMode: 'poll' })
const defaultRTU = () => ({ serialPort: '', baudRate: 9600, dataBits: 8, parity: 'none', stopBits: 1, timeoutMs: 1000, frameDelayMs: 0 })
const defaultHTTP = () => ({ url: 'https://', method: 'GET', body: '', timeoutMs: 3000, allowInsecure: false, caPem: '' })
const defaultMQTT = () => ({ broker: 'tcp://127.0.0.1:1883', timeoutMs: 3000, qos: 0, maxPoints: 1000, maxMessagesPerSecond: 1000, allowInsecure: false, caPem: '', clientId: '', keepaliveSec: 60, cleanSession: true })
const defaultOPCUASecurity = () => ({ mode: 'none', auth:'none', policy:'Basic256Sha256', username:'',password:'',clientKey:'',plain:false, fingerprint: '', clientCertPem: '', serverCrlPem: '', serverCaCertPem: '' })
const connection = reactive({ name: '', groupName: '', description: '', protocol: '', options: defaultNetwork() })
const rtuOptions = reactive(defaultRTU())
const httpOptions = reactive(defaultHTTP())
const httpHeaders = ref('')
const httpCidrs = ref('127.0.0.1/32')
const mqttOptions = reactive(defaultMQTT())
const opcuaSecurity = reactive(defaultOPCUASecurity())
watch(()=>opcuaSecurity.auth,(auth)=>{
  if(auth!=='username'){opcuaSecurity.username='';opcuaSecurity.password=''}
  if(auth!=='none' && opcuaSecurity.mode==='none')opcuaSecurity.mode='signAndEncrypt'
  opcuaSecurity.plain=false
})
watch(()=>opcuaSecurity.mode,(mode)=>{
  opcuaSecurity.plain=false
  connection.options.allowInsecure=false
  if(mode==='none')opcuaSecurity.clientKey=''
})
const connectionForm = ref<HTMLFormElement|null>(null)
function clearProtocolOptions() {
  Object.assign(connection.options, defaultNetwork())
  Object.assign(rtuOptions, defaultRTU())
  Object.assign(httpOptions, defaultHTTP())
  Object.assign(mqttOptions, defaultMQTT())
  Object.assign(opcuaSecurity, defaultOPCUASecurity())
  httpHeaders.value = ''; httpCidrs.value = '127.0.0.1/32'
}
watch(() => connection.protocol, clearProtocolOptions, { flush: 'sync' })
// 与后端保密的头名分类保持一致（大小写不敏感）；敏感头的值只写不读，
// 由主密钥加密保存在连接 secret 列，创建/修改时仅 HTTPS 允许。
const sensitiveHeaderNames = new Set(['authorization', 'proxy-authorization', 'cookie', 'set-cookie', 'x-api-key', 'api-key', 'apikey', 'x-auth-token', 'x-access-token'])
const sensitiveHeaderFragments = ['token', 'secret', 'password', 'passwd', 'apikey', 'api-key', 'access-key', 'accesskey', 'private-key', 'privatekey', 'credential', 'auth']
function isSensitiveHeaderName(name: string) {
  const lower = String(name || '').trim().toLowerCase()
  if (!lower) return false
  if (sensitiveHeaderNames.has(lower)) return true
  return sensitiveHeaderFragments.some(fragment => lower.includes(fragment))
}
function parsedHTTPHeaders(): Array<{ name: string; value: string; secret?: boolean }> {
  const value = httpHeaders.value.trim()
  if (!value) return []
  try {
    const parsed: unknown = JSON.parse(value)
    if (!Array.isArray(parsed) || parsed.some(x => !x || typeof x !== 'object')) throw new Error('bad')
    return parsed.map(raw => {
      const item = raw as { name?: unknown; value?: unknown; secret?: unknown }
      const name = String(item.name ?? '').trim()
      if (!name) throw new Error('bad')
      return { name, value: item.value === undefined ? '' : String(item.value), secret: item.secret === true }
    })
  } catch { throw new Error('自定义请求头必须是 JSON 数组，例如 [{"name":"X-ProjectID","value":"iotopo"}]；凭据类头（X-API-KEY、token、secret 等）会加密保存且值不会回显') }
}
function validateHTTPHeaders(headers: Array<{ name: string; value?: string; secret?: boolean }>, url: string) {
  const sensitive = headers.filter(h => h.secret || isSensitiveHeaderName(h.name))
  if (sensitive.length && !url.trim().toLowerCase().startsWith('https://')) {
    throw new Error('敏感请求头（' + sensitive.map(h => h.name).join('、') + '）仅允许 HTTPS 连接；请改用 https:// 地址')
  }
  return headers
}
function resetCreate(groupName = '') {
  connection.name = ''; connection.groupName = groupName; connection.description = ''; connection.protocol = ''
  clearProtocolOptions()
}
function openCreate() {
  if (busy.value) return
  resetCreate(selected.value?.groupName ?? '')
  error.value = ''
  createOpen.value = true
}
function closeCreate() {
  if (busy.value) return
  createOpen.value = false
  resetCreate()
  error.value = ''
}
function connectionOptions() {
  switch (connection.protocol) {
    case 'simulator': return {}
    case 'modbus_tcp': {
      const {host, port, timeoutMs} = connection.options
      return {host, port, timeoutMs}
    }
    case 'modbus_rtu': return {...rtuOptions}
    case 'mqtt': {
      const {allowInsecure, caPem, ...visible} = mqttOptions
      return {
        ...visible, clientId: visible.clientId.trim(),
        keepaliveSec: Math.max(1, Math.min(3600, Number(visible.keepaliveSec) || 60)),
        ...(visible.broker.startsWith('tcp://') ? {allowInsecure} : {}),
        ...(visible.broker.startsWith('ssl://') && caPem ? {caPem} : {}),
      }
    }
    case 'http': {
      const {allowInsecure, caPem, body, ...visible} = httpOptions
      const secure = visible.url.trim().toLowerCase().startsWith('https://')
      return {
        ...visible, headers: validateHTTPHeaders(parsedHTTPHeaders(), visible.url),
        allowedCidrs: httpCidrs.value.split(',').map(x => x.trim()).filter(Boolean),
        ...(visible.method === 'POST' ? {body} : {}),
        ...(secure && caPem ? {caPem} : {}),
        ...(!secure ? {allowInsecure} : {}),
      }
    }
    case 'opcua': {
      const {endpoint, timeoutMs, sampleMode, allowInsecure} = connection.options
      const o=opcuaSecurity
      const visible = {endpoint,timeoutMs,sampleMode,...(o.auth!=='none'?{authMode:o.auth}:{}),
        ...(o.auth==='username'&&o.mode!=='signAndEncrypt'?{allowUnencryptedPassword:o.plain}:{})}
      if(o.mode==='none')return {...visible,allowInsecure:o.auth==='username'?o.plain:allowInsecure}
      return {...visible,allowInsecure:false,securityMode:o.mode,securityPolicy:o.policy,
        serverCertFingerprint:o.fingerprint.trim().toLowerCase(),clientCertPem:o.clientCertPem,
        serverCrlPem:o.serverCrlPem,serverCaCertPem:o.serverCaCertPem}
    }
    default: throw new Error('请选择协议')
  }
}
async function createConnection() {
  if (busy.value || !connection.protocol || !connection.name || connectionForm.value?.reportValidity?.() === false) return
  busy.value = true; error.value = ''; tested.value = ''
  try {
    const options = connectionOptions()
    const isOPC=connection.protocol==='opcua'
    const sim=connection.protocol==='simulator'
    const o=opcuaSecurity
    const credentials=isOPC&&(o.auth==='username'||o.mode!=='none')?{username:o.username,password:o.password,clientKey:o.clientKey}:undefined
    const created=await request<{id:string}>('/connections', 'POST', { name: connection.name, groupName: connection.groupName, description: connection.description, protocol: connection.protocol, options,credentials })
    createOpen.value = false
    resetCreate()
    await loadConnections()
    if((isOPC||sim)&&created?.id){
      showList.value=false
      await router.push({path:'/connections/'+encodeURIComponent(created.id),query:{channelTab:sim?'points':'browse'}})
      simOpen.value=sim
    }
  } catch (e) { msg(e) } finally { busy.value = false }
}

watch(selectedId, (id, previous) => {
  if (id === previous) return
  browsing.value=false
  simOpen.value=false
  tested.value=''
  openSelection()
})
// React to inbound context even when Vue Router reuses the same connection.
watch(() => [selectedId.value, route.query.treeQ, route.query.treePage, route.query.pointsQ, route.query.pointsPage, route.query.channelTab] as const,
  ([id, treeQ, requestedTreePage, pointsQ, requestedPointsPage, requestedTab], [priorId, priorTreeQ, priorTreePage, priorPointsQ, priorPointsPage, priorTab]) => {
    if (treeQ !== priorTreeQ || requestedTreePage !== priorTreePage) {
      const q = routeParam(treeQ), page = parseRoutePage(requestedTreePage)
      if (treeQuery.value !== q || treePage.value !== page) {
        if (treeSearchTimer) clearTimeout(treeSearchTimer)
        treeQuery.value = treeSearchApplied.value = treeSearchInput.value = q
        treePage.value = page
        void loadConnections()
      }
    }
    if (!id || id !== priorId) return
    if (pointsQ !== priorPointsQ || requestedPointsPage !== priorPointsPage) {
      const q = routeParam(pointsQ), page = parseRoutePage(requestedPointsPage)
      if (pointsSearchApplied.value !== q || pointsPage.value !== page) {
        pointsSearchApplied.value = pointsSearchInput.value = q
        pointsPage.value = page
        void loadPoints()
      }
    }
    const next = channelTab(requestedTab)
    if (next !== 'browse') {
      if (channelTab(priorTab) === 'browse') browsing.value = false
      activateTab(next)
    }
  })
// The former browse tab is a compatibility deep link to the single dialog.
// Opening the dialog doesn't contact a node until the operator chooses Browse.
watch([() => selected.value?.id, () => selected.value?.protocol, () => route.query.channelTab], ([, protocol, queryTab]) => {
  if (protocol === 'opcua' && channelTab(queryTab) === 'browse') browsing.value=true
}, {immediate:true})
function closeBrowse() {
  browsing.value=false
  if (channelTab(route.query.channelTab) === 'browse') {
    void router.replace({path:route.path,query:buildQuery({channelTab:tab.value==='basic'?'':tab.value})})
    void nextTick(() => browseEntry.value?.focus({preventScroll:true}))
  }
}
onMounted(async () => {
  clearDetail()
  const initialId = selectedId.value
  await loadConnections()
  if (initialId && selectedId.value === initialId) openSelection()
})
onUnmounted(() => {
  stopPolling()
  stopStatusPolling()
  if (treeSearchTimer) clearTimeout(treeSearchTimer)
  treeGate.cancel()
  statusGate.cancel()
  pointsGate.cancel()
  logsGate.cancel()
})
</script>

<template>
  <div class="page page-fixed iot-page access-page">
    <div class="page-head access-title"><h1 class="visually-hidden">连接管理</h1><span>直连接入</span></div>
    <div class="access-tools">
      <nav class="iot-segment" aria-label="接入视图">
        <button type="button" :aria-pressed="!showList || !!selectedId" @click="switchAccessView(false)">通道视图</button>
        <router-link :to="deviceLink">设备视图</router-link>
      </nav>
      <button type="button" class="outline" :aria-pressed="showList && !selectedId" @click="switchAccessView(true)">全部连接</button>
      <div class="page-head-actions">
        <button ref="importEntry" type="button" class="outline" aria-haspopup="dialog" @click="importDialog?.showModal()">导入通道</button>
        <router-link class="link-button" :to="pointImportLink">打开点表导入</router-link>
      </div>
    </div>
    <dialog ref="importDialog" class="iot-dialog access-import" aria-labelledby="import-title" @cancel.prevent="closeImportDialog" @close="restoreImportFocus">
      <header><h2 id="import-title">通道模板导入（Modbus TCP）</h2><button type="button" class="iot-icon" aria-label="关闭导入通道" :disabled="importActivity === 'commit'" @click="closeImportDialog"><Close /></button></header>
      <ConnectionTemplateImport @activity="importActivity = $event" @committed="loadConnections" />
    </dialog>
    <div v-if="error" class="alert error" role="alert">{{ error }}<button class="text-button" @click="error = ''">关闭</button></div>
    <div class="split iot-split access-workspace">
      <aside v-show="treeOpen" id="channel-tree" class="pane-tree" aria-label="连接树">
        <div class="pane-head"><strong>通道列表</strong><span>
          <button type="button" class="iot-icon" title="刷新" :disabled="loading || busy" @click="refreshAll"><RefreshRight aria-hidden="true"/><span class="visually-hidden">{{ loading ? '读取中…' : '刷新' }}</span></button>
          <button type="button" class="iot-icon" title="新建连接" @click="openCreate"><Plus aria-hidden="true"/><span class="visually-hidden">新建连接</span></button>
        </span></div>
        <div class="iot-search"><Search aria-hidden="true"/><input :value="treeSearchInput" type="search" maxlength="120" aria-label="搜索连接名称、分组或备注" placeholder="关键字搜索" @input="onTreeSearchInput"></div>
        <div class="pane-body">
          <p v-if="connectionsError" class="empty">连接列表读取失败：{{ connectionsError }} <button type="button" class="text-button" @click="loadConnections">重试</button></p>
          <p v-else-if="loading" class="empty" role="status">正在读取连接…</p>
          <p v-else-if="!grouped.length" class="empty">{{ treeSearchApplied ? '没有匹配的连接' : '暂无连接' }}</p>
          <p v-if="selectedId && !connections.some(c => c.id === selectedId)" class="sub" style="padding: 4px 10px">当前连接不在本页（深链或跨页打开），右侧按连接 ID 加载。</p>
          <details v-for="group in grouped" v-show="!loading && !connectionsError" :key="group.name" :open="!foldedGroups.has(group.name)" @toggle="storeGroup(group.name,$event)">
            <summary><span>{{ group.name }}</span><small title="本页该分组的连接数">{{ group.items.length }}</small></summary>
            <button v-for="c in group.items" :key="c.id" type="button" class="tree-row" :class="{ active: selectedId === c.id }" :aria-pressed="selectedId === c.id" :title="c.name + ' · ' + stateText(c)" @click="select(c)">
              <small :class="stateTag(c)">{{ stateText(c) }}</small>
              <span class="channel-name">{{ c.name }}</span>
            </button>
          </details>
        </div>
        <div v-if="!loading && !connectionsError && (treeInfo.pageCount > 1 || treePage > 1)" class="pager">
          <span>第 {{ treeInfo.page }} / {{ treeInfo.pageCount }} 页 · 共 {{ connectionsTotal }} 个</span>
          <button class="outline" :disabled="loading || !treeInfo.hasPrev" @click="changeTreePage(-1)">上一页</button>
          <button class="outline" :disabled="loading || !treeInfo.hasNext" @click="changeTreePage(1)">下一页</button>
        </div>
      </aside>
      <button type="button" class="iot-fold" :aria-expanded="treeOpen" aria-controls="channel-tree" :aria-label="treeOpen ? '收起通道列表' : '展开通道列表'" @click="treeOpen = !treeOpen"></button>
      <div class="pane-main">
        <template v-if="selected">
          <section class="panel">
            <div class="panel-head">
              <div>
                <h2>{{ selected.name }}</h2>
                <p class="sub">{{ protocolText(selected.protocol) }} · <span :class="stateTag(selected)">{{ stateText(selected) }}</span> · 启用{{ selected.enabled ? '是' : '否' }} · 版本 {{ selected.version }}</p>
                <p v-if="status?.lastTransition" class="sub channel-transition">最近变化 {{formatTime(status.lastTransition.timeMs)}}</p>
              </div>
              <div class="panel-tools">
                <button class="outline" :disabled="busy" @click="testConnection(selected)">{{ tested===selected.id ? "通过" : "测试" }}</button>
                <div class="channel-operation-group" role="group" aria-label="采集启停">
                <button class="outline" :disabled="busy" @click="toggle(selected)">{{ selected.enabled ? '停止' : '启动' }}</button>
                <button class="outline" :disabled="busy || !selected.enabled" @click="restart(selected)">重启</button>
                </div>
                <button v-if="selected.protocol==='simulator'" class="primary" @click="simOpen=true">批量创建模拟点</button>
                <button v-if="selected.protocol === 'opcua'" ref="browseEntry" class="outline" aria-haspopup="dialog" @click="browsing = true">OPC UA 节点导入</button>
                <button class="outline" :disabled="busy" @click="editing = selected.id">编辑</button>
                <button class="outline" :disabled="busy" @click="duplicate(selected)">复制</button>
                <div class="channel-operation-group" role="group" aria-label="危险操作"><button class="danger" :disabled="busy" @click="remove(selected)">删除</button></div>
              </div>
            </div>
            <div class="tabs channel-detail-tabs" role="tablist" aria-label="通道详情"
              @keydown="onTabKey" @focusout="onTabFocusOut">
              <button v-for="item in detailTabs" :id="'channel-tab-' + item.id" :key="item.id" type="button" role="tab"
                :aria-selected="tab === item.id" :aria-controls="'channel-panel-' + item.id"
                :tabindex="tabFocus === item.id ? 0 : -1" :class="{ active: tab === item.id }"
                @focus="tabFocus = item.id" @click="switchTab(item.id)">{{ item.label }}</button>
            </div>
            <div v-for="item in detailTabs" v-show="tab === item.id" :id="'channel-panel-' + item.id" :key="item.id"
              role="tabpanel" :aria-labelledby="'channel-tab-' + item.id" tabindex="0" class="channel-detail-panel">
              <template v-if="tab === item.id">
              <div v-if="statusError && (tab === 'basic' || tab === 'status' || tab === 'realtime')" class="alert warning" role="alert">
                {{ statusError }}<template v-if="status">；状态栏仍显示上次成功读取的状态。</template>
                <button type="button" class="text-button" :disabled="statusLoading" @click="loadStatus">重试连接状态</button>
              </div>
              <div v-if="pointsError && (tab === 'points' || tab === 'realtime')" class="alert error" role="alert">
                {{ pointsError }}<button v-if="pointsFailed" type="button" class="text-button" :disabled="pointsLoading" @click="loadPoints">重试读取点位</button>
              </div>
              <template v-if="tab === 'basic'">
                <dl class="kv">
                  <dt>连接 ID</dt><dd class="mono">{{ selected.id }}</dd>
                  <dt>协议</dt><dd>{{ protocolText(selected.protocol) }}</dd>
                  <dt>分组</dt><dd>{{ selected.groupName || '默认分组' }}</dd>
                  <dt>备注</dt><dd>{{ selected.description || '—' }}</dd>
                  <dt>用量</dt><dd>{{ status?.pointCount ?? (knownPointPage && !pointsSearchApplied ? pointsTotal : '—') }} 个点位</dd>
                  <dt>最近状态变化</dt><dd>{{ status?.lastTransition ? formatTime(status.lastTransition.timeMs) + ' · ' + connectionStateLabel(status.lastTransition.state) + (status.lastTransition.reason ? '（' + connectionReasonLabel(status.lastTransition.reason) + '）' : '') : '—' }}</dd>
                </dl>
                <p class="sub" style="margin-top: 12px">只读边界：本系统不提供控制写入、下发或任意脚本；测试连接只做只读探测。</p>
              </template>
              <template v-else-if="tab === 'points'">
                <div class="toolbar" style="margin-bottom: 10px">
                  <form style="display: contents" @submit.prevent="applyPointsSearch">
                    <input :value="pointsSearchInput" class="search" maxlength="120" aria-label="搜索本连接点位代码或名称" placeholder="服务端搜索本连接点位代码或名称" @input="onPointsSearchInput">
                    <button type="submit" class="outline" :disabled="pointsLoading">搜索</button>
                  </form>
                  <span v-if="knownPointPage" class="sub" style="margin-left: auto">共 {{ pointsTotal }} 个点位 · 第 {{ pointsInfo.page }} / {{ pointsInfo.pageCount }} 页</span>
                </div>
                <div class="table-wrap">
                  <table>
                    <thead><tr><th>代码</th><th>名称</th><th>类型</th><th>单位</th><th>状态</th><th>操作</th></tr></thead>
                    <tbody>
                      <tr v-for="p in visiblePoints" :key="p.id"><td class="mono">{{ p.code }}</td><td>{{ p.name }}</td><td>{{ p.type }}</td><td>{{ p.unit || '—' }}</td><td>{{ p.enabled ? '启用' : '停用' }}</td><td><router-link class="text-button" :to="pointMaintenance(p.id)">在测点管理中维护</router-link></td></tr>
                      <tr v-if="!visiblePoints.length"><td colspan="6" class="empty">{{ pointsLoading ? '正在读取…' : pointsFailed ? '点位读取失败' : pointsSearchApplied ? '没有匹配的点位' : '该连接暂无点位' }}</td></tr>
                    </tbody>
                  </table>
                </div>
                <div class="pager" style="justify-content: flex-start">
                  <span v-if="knownPointPage">第 {{ pointsInfo.page }} / {{ pointsInfo.pageCount }} 页 · 共 {{ pointsTotal }} 个点位</span>
                  <button class="outline" :disabled="!knownPointPage || !pointsInfo.hasPrev" @click="changePointsPage(-1)">上一页点位</button>
                  <button class="outline" :disabled="!knownPointPage || !pointsInfo.hasNext" @click="changePointsPage(1)">下一页点位</button>
                </div>
              </template>
              <template v-else-if="tab === 'realtime'">
                <div class="toolbar" style="margin-bottom: 10px">
                  <form style="display: contents" @submit.prevent="applyPointsSearch">
                    <input :value="pointsSearchInput" class="search" maxlength="120" aria-label="搜索实时点位代码或名称" placeholder="服务端搜索本连接点位代码或名称" @input="onPointsSearchInput">
                    <button type="submit" class="outline" :disabled="pointsLoading">搜索</button>
                  </form>
                  <span class="sub" style="margin-left: auto">自动刷新 · {{ pollIntervalMs / 1000 }} 秒</span>
                  <button type="button" class="outline" :disabled="pointsLoading || valuesInFlight || !detailPoints.length" @click="refreshLive">立即刷新</button>
                </div>
                <div class="quick">
                  <span class="sub">{{ live.lastSuccessMs ? '最后更新：' + formatTime(live.lastSuccessMs) : '尚未成功更新' }}</span>
                  <span v-if="channelOffline" class="tag warn">通道未连接，缓存值仅供参考</span>
                </div>
                <div class="table-wrap">
                  <table>
                    <thead><tr><th>代码</th><th>名称</th><th>值</th><th>质量</th><th>接收时间</th><th>最后有效时间</th></tr></thead>
                    <tbody>
                      <tr v-for="p in visiblePoints" :key="p.id">
                        <td class="mono">{{ p.code }}</td><td>{{ p.name }}</td>
                        <td>{{ sampleValueText(p) }}</td>
                        <td><span :class="sampleQualityTag(p.id)">{{ sampleQualityText(p.id) }}<template v-if="sampleOf(p.id)?.source === 'simulator'">（仿真）</template></span></td>
                        <td>{{ formatTime(sampleOf(p.id)?.receivedTime) }}</td>
                        <td>{{ formatTime(sampleOf(p.id)?.lastGoodTime) }}</td>
                      </tr>
                      <tr v-if="!visiblePoints.length"><td colspan="6" class="empty">{{ pointsLoading ? '正在读取…' : pointsFailed ? '点位读取失败' : '暂无点位可显示' }}</td></tr>
                      <tr v-else-if="!hasAnySample"><td colspan="6" class="empty">{{ live.state === 'failed' ? '实时数据不可用：首次读取失败，未显示任何旧值' : live.state === 'loading' ? '正在读取实时数据…' : '暂无实时数据' }}</td></tr>
                    </tbody>
                  </table>
                </div>
                <div v-if="live.state === 'failed'" class="alert warning" role="status">{{ liveStatusText }}</div>
                <p v-else-if="liveStatusText" class="sub">{{ liveStatusText }}</p>
                <div class="pager" style="justify-content: flex-start">
                  <span v-if="knownPointPage">第 {{ pointsInfo.page }} / {{ pointsInfo.pageCount }} 页 · 共 {{ pointsTotal }} 个点位</span>
                  <button class="outline" :disabled="!knownPointPage || !pointsInfo.hasPrev" @click="changePointsPage(-1)">上一页点位</button>
                  <button class="outline" :disabled="!knownPointPage || !pointsInfo.hasNext" @click="changePointsPage(1)">下一页点位</button>
                </div>
              </template>
              <template v-else-if="eventTab(tab)">
                <dl v-if="tab === 'status'" class="kv">
                  <dt>当前运行状态</dt><dd>{{ stateText(selected) }}</dd>
                  <dt>点位数量</dt><dd>{{ status?.pointCount ?? '—' }}</dd>
                  <dt>最近状态变化</dt><dd>{{ status?.lastTransition ? formatTime(status.lastTransition.timeMs) + ' · ' + connectionStateLabel(status.lastTransition.state) + (status.lastTransition.reason ? '（' + connectionReasonLabel(status.lastTransition.reason) + '）' : '') : '—' }}</dd>
                </dl>
                <div class="quick">
                  <h3>{{ tab === 'status' ? '状态变化时间线' : '通道事件日志' }}</h3>
                  <button type="button" class="outline" :disabled="logsLoading" @click="loadLogs(false)">刷新记录</button>
                </div>
                <div v-if="logsError" role="alert" class="alert warning">
                  {{ logsError }}<template v-if="logsLoaded">；下方仍为此通道上次成功读取的记录。</template>
                  <button type="button" class="text-button" @click="loadLogs(logsRetryMore)">重试记录</button>
                </div>
                <div class="table-wrap">
                  <table :aria-label="tab === 'status' ? '状态变化时间线' : '通道事件日志'" :aria-busy="logsLoading">
                    <thead><tr><th>时间</th><th>状态</th><th>原因</th></tr></thead>
                    <tbody>
                      <tr v-for="item in logs" :key="item.id" :id="'channel-event-' + item.id"><td>{{ formatTime(item.timeMs) }}</td><td>{{ connectionStateLabel(item.state) }}</td><td>{{ connectionReasonLabel(item.reason) }}</td></tr>
                      <tr v-if="!logs.length"><td colspan="3" class="empty">{{ logsLoading ? '正在读取记录…' : logsError ? '未能读取记录' : '暂无连接事件记录' }}</td></tr>
                    </tbody>
                  </table>
                </div>
                <div class="quick"><button class="outline" :disabled="!logsNext || logsLoading || !!logsError" @click="loadLogs(true)">{{ logsNext ? '加载更早记录' : '没有更早记录' }}</button></div>
                <p v-if="tab === 'logs'" class="sub">记录通道状态事件，不是测点历史。</p>
              </template>
              </template>
            </div>
          </section>
        </template>
        <section v-else-if="selectedId" class="panel">
          <div class="panel-head"><div><h2>连接详情</h2><p class="sub">按连接 ID 加载；选中的连接可能不在连接树当前页。</p></div></div>
          <div v-if="statusError" class="alert error" role="alert">{{ statusError }} <button type="button" class="text-button" @click="loadStatus">重试连接状态</button></div>
          <p v-else class="empty">{{ detailLoading ? '正在读取连接…' : '连接不存在或已被删除' }}</p>
          <div class="quick"><button class="outline" @click="goAllConnections">返回连接列表</button></div>
        </section>
        <section v-else-if="!showList" class="iot-empty"><ElEmpty description="请选择一个通道"><button type="button" class="outline" @click="openCreate">添加通道</button></ElEmpty></section>
        <section v-else class="panel connection-register-panel" aria-labelledby="connection-register-title" :aria-busy="loading">
          <div class="panel-head connection-register-head">
            <div><h2 id="connection-register-title">全部连接</h2><p class="sub">选择名称查看详情；也可以在左侧搜索或翻页。</p></div>
            <span v-if="!loading && !connectionsError" class="connection-register-count" :title="'共 '+connectionsTotal+' 个连接'">本页 {{ connections.length }} / 共 {{ connectionsTotal }} 个</span>
          </div>
          <p v-if="loading" class="empty register-state-note" role="status">正在读取连接…</p>
          <div v-else-if="connectionsError" class="alert error" role="alert">
            连接列表读取失败：{{ connectionsError }} <button type="button" class="text-button" @click="loadConnections">重试</button>
          </div>
          <p v-else-if="!connections.length" class="empty register-state-note" role="status">{{ treeSearchApplied ? '没有匹配的连接' : '暂无连接，点击右上角新建连接' }}</p>
          <div v-else class="table-wrap connection-register">
            <table role="table" aria-label="全部连接">
              <colgroup>
                <col class="register-name-col"><col class="register-protocol-col"><col class="register-group-col"><col class="register-enabled-col"><col class="register-state-col"><col><col class="register-actions-col">
              </colgroup>
              <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">名称</th><th role="columnheader" scope="col">协议</th><th role="columnheader" scope="col">分组</th><th role="columnheader" scope="col">启用</th><th role="columnheader" scope="col">运行状态</th><th role="columnheader" scope="col">备注</th><th role="columnheader" scope="col">操作</th></tr></thead>
              <tbody role="rowgroup">
                <tr v-for="c in connections" :key="c.id" role="row" class="connection-register-row">
                  <td role="cell" class="register-name"><button type="button" class="text-button register-name-button" :title="c.name" @click="select(c)">{{ c.name }}</button></td>
                  <td role="cell" class="register-protocol"><span class="register-field" aria-hidden="true">协议</span><span class="register-protocol-value">{{ protocolText(c.protocol) }}</span></td>
                  <td role="cell" class="register-group"><span class="register-field" aria-hidden="true">分组</span><span class="register-group-value" :title="c.groupName || '默认分组'">{{ c.groupName || '默认分组' }}</span></td>
                  <td role="cell" class="register-enabled"><span class="register-field" aria-hidden="true">启用</span><span :class="c.enabled ? 'tag good' : 'tag'">{{ c.enabled ? '已启用' : '已停止' }}</span></td>
                  <td role="cell" class="register-state"><span class="register-field" aria-hidden="true">运行状态</span><span :class="stateTag(c)">{{ stateText(c) }}</span></td>
                  <td role="cell" class="register-note"><span class="register-field" aria-hidden="true">备注</span><span class="register-note-copy" :title="c.description || undefined">{{ c.description || '—' }}</span></td>
                  <td role="cell" class="register-actions"><div class="register-action-group" role="group" :aria-label="c.name + '的操作'">
                    <button type="button" class="outline" :disabled="busy" @click="toggle(c)">{{ c.enabled ? '停止' : '启动' }}</button>
                    <button type="button" class="outline" :disabled="busy" @click="testConnection(c)">{{ tested===c.id ? "通过" : "测试" }}</button>
                    <button type="button" class="outline" @click="editing = c.id">编辑</button>
                  </div></td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>
      </div>
    </div>

    <SimulatedPoints v-if="simOpen && selected?.protocol==='simulator'" :key="selected.id" :connection-id="selected.id" :connection-name="selected.name" :enabled="selected.enabled" @close="simOpen=false" @created="simCreated" />
    <OpcuaBrowser v-if="browsing && selected?.protocol==='opcua'" :key="selected.id" :connection-id="selected.id" :connection-name="selected.name" @close="closeBrowse" @created="refreshDetail();loadConnections()" />
    <RecordEditor v-if="editing" :key="editing" kind="connections" :id="editing" @close="editing = ''" @saved="editing = ''; loadConnections(); if (selectedId) refreshDetail()" />

    <AppModal v-if="createOpen" label="新建连接" size="large" @dismiss="closeCreate">
      <div class="modal-card">
        <header><h2>新建连接</h2><button type="button" class="text-button" :disabled="busy" @click="closeCreate">关闭</button></header>
        <div class="modal-body">
          <div v-if="error" class="alert error" role="alert">{{ error }}</div>
          <form ref="connectionForm" class="form-grid connection-create-form" :inert="busy" @submit.prevent="createConnection">
            <label class="span-2">协议
              <select v-model="connection.protocol" required autofocus>
                <option value="" disabled>请选择协议</option>
                <option value="simulator">仿真</option>
                <option value="modbus_tcp">Modbus TCP（只读）</option>
                <option value="modbus_rtu">Modbus RTU（只读）</option>
                <option value="opcua">OPC UA</option>
                <option value="mqtt">MQTT</option>
                <option value="http">HTTP JSON（只读 GET/POST）</option>
              </select>
            </label>
            <label>连接名称<input v-model.trim="connection.name" aria-label="连接名称" required maxlength="120"></label>
            <label>分组<input v-model.trim="connection.groupName" maxlength="120" placeholder="默认分组"></label>
            <template v-if="connection.protocol === 'modbus_tcp'">
              <label>主机<input v-model.trim="connection.options.host" required></label>
              <label>端口<input v-model.number="connection.options.port" type="number" min="1" max="65535" required></label>
              <label>超时（毫秒）<input v-model.number="connection.options.timeoutMs" type="number" min="1" max="30000" required></label>
            </template>
            <template v-if="connection.protocol === 'modbus_rtu'">
              <label>串口<input v-model.trim="rtuOptions.serialPort" placeholder="COM1 或 /dev/ttyUSB0" required></label>
              <label>波特率<input v-model.number="rtuOptions.baudRate" type="number" min="1200" max="4000000" required></label>
              <label>数据位<select v-model.number="rtuOptions.dataBits"><option :value="8">8</option><option :value="7">7</option></select></label>
              <label>校验<select v-model="rtuOptions.parity"><option value="none">无</option><option value="even">偶</option><option value="odd">奇</option></select></label>
              <label>停止位<select v-model.number="rtuOptions.stopBits"><option :value="1">1</option><option :value="2">2</option></select></label>
              <label>超时（毫秒）<input v-model.number="rtuOptions.timeoutMs" type="number" min="1" max="30000" required></label>
              <label>帧间隔（毫秒）<input v-model.number="rtuOptions.frameDelayMs" type="number" min="0" max="10000"></label>
            </template>
            <template v-if="connection.protocol === 'opcua'">
              <label class="span-2">OPC UA endpoint<input v-model.trim="connection.options.endpoint" required></label>
              <label>超时（毫秒）<input v-model.number="connection.options.timeoutMs" type="number" min="1" max="30000" required></label>
              <label>采样方式<select v-model="connection.options.sampleMode"><option value="poll">显式轮询</option><option value="subscription">订阅通知</option></select></label>
              <label>登录方式<select v-model="opcuaSecurity.auth"><option value="none">匿名</option><option value="username">用户名密码</option><option value="certificate">X.509 证书</option></select></label>
              <label>通道安全<select v-model="opcuaSecurity.mode"><option value="none" :disabled="opcuaSecurity.auth==='certificate'">None · 无加密</option><option value="sign">Sign · 仅签名</option><option value="signAndEncrypt">SignAndEncrypt · 签名加密</option></select></label>
              <template v-if="opcuaSecurity.auth==='username'">
                <label>用户名<input v-model="opcuaSecurity.username" required maxlength="1024" autocomplete="off"></label>
                <label>密码<input v-model="opcuaSecurity.password" required type="password" maxlength="1024" autocomplete="new-password"></label>
                <label v-if="opcuaSecurity.mode!=='signAndEncrypt'" class="span-2"><span><input v-model="opcuaSecurity.plain" type="checkbox" required> 允许非加密登录，密码可能以明文发送，仅限可信隔离网络</span></label>
              </template>
              <label v-if="opcuaSecurity.mode==='none' && opcuaSecurity.auth==='none'" class="span-2"><span><input v-model="connection.options.allowInsecure" type="checkbox" required> 我明确允许匿名无安全策略（仅隔离测试）</span></label>
              <template v-if="opcuaSecurity.mode!=='none'">
                <label class="span-2">安全策略<select v-model="opcuaSecurity.policy"><option>Basic256Sha256</option><option>Aes128_Sha256_RsaOaep</option><option>Aes256_Sha256_RsaPss</option><option value="Basic256">Basic256（旧版）</option><option value="Basic128Rsa15">Basic128Rsa15（旧版）</option></select></label>
                <label class="span-2">客户端私钥 PEM<textarea v-model="opcuaSecurity.clientKey" required maxlength="16384" rows="3" autocomplete="off" style="-webkit-text-security:disc"></textarea></label>
                <label class="span-2">服务器证书 SHA-256 指纹<input v-model.trim="opcuaSecurity.fingerprint" required maxlength="64" minlength="64" pattern="[0-9a-fA-F]{64}" placeholder="64 位十六进制"></label>
                <label class="span-2">客户端证书 PEM<textarea v-model="opcuaSecurity.clientCertPem" required maxlength="60000" rows="3"></textarea></label>
                <label class="span-2">服务器 CA 证书 PEM（可选）<textarea v-model="opcuaSecurity.serverCaCertPem" maxlength="60000" rows="2"></textarea></label>
                <label class="span-2">CRL PEM（可选）<textarea v-model="opcuaSecurity.serverCrlPem" maxlength="60000" rows="2"></textarea></label>
              </template>
            </template>
            <template v-if="connection.protocol === 'mqtt'">
              <label class="span-2">Broker URI<input v-model.trim="mqttOptions.broker" aria-label="MQTT Broker" required placeholder="ssl://host:8883"></label>
              <label>QoS<select v-model.number="mqttOptions.qos"><option :value="0">0</option><option :value="1">1</option><option :value="2">2</option></select></label>
              <label>超时（毫秒）<input v-model.number="mqttOptions.timeoutMs" type="number" min="1" max="30000" required></label>
              <label>测点上限<input v-model.number="mqttOptions.maxPoints" type="number" min="1" max="100000" required></label>
              <label>消息速率上限（条/秒）<input v-model.number="mqttOptions.maxMessagesPerSecond" type="number" min="1" max="1000000" required></label>
              <label class="span-2">Client ID（留空则按连接生成稳定默认值）<input v-model.trim="mqttOptions.clientId" aria-label="MQTT Client ID" maxlength="64" placeholder="例如 plant-a-line-1；留空使用稳定默认值，避免随机身份互踢"></label>
              <label>Keepalive（秒）<input v-model.number="mqttOptions.keepaliveSec" aria-label="MQTT Keepalive 秒" type="number" min="1" max="3600" placeholder="默认 60"></label>
              <label class="span-2"><span><input v-model="mqttOptions.cleanSession" aria-label="MQTT Clean Session" type="checkbox"> 使用 clean session（推荐；每次重连都重新订阅，不保留 broker 会话）</span></label>
              <label v-if="mqttOptions.broker.startsWith('tcp://')" class="span-2"><span><input v-model="mqttOptions.allowInsecure" type="checkbox"> 明确允许明文连接（仅隔离测试）</span></label>
              <label v-if="mqttOptions.broker.startsWith('ssl://')" class="span-2">自定义 CA PEM（可选）<textarea v-model="mqttOptions.caPem" maxlength="60000" rows="2"></textarea></label>
            </template>
            <template v-if="connection.protocol === 'http'">
              <label class="span-2">URL（不含查询参数和凭据）<input v-model.trim="httpOptions.url" aria-label="HTTP URL" required></label>
              <label>允许目标 CIDR（逗号分隔）<input v-model.trim="httpCidrs" required></label>
              <label>超时（毫秒）<input v-model.number="httpOptions.timeoutMs" type="number" min="1" max="30000" required></label>
              <label>请求方法<select v-model="httpOptions.method"><option value="GET">GET</option><option value="POST">POST（只读查询）</option></select></label>
              <label v-if="httpOptions.method === 'POST'" class="span-2">请求体（JSON，可选）<textarea v-model="httpOptions.body" maxlength="65536" rows="2"></textarea></label>
              <label class="span-2">自定义请求头（JSON 数组，可选；凭据类头如 X-API-KEY/token/secret 会加密保存、只写不回显，且仅允许 HTTPS）<textarea v-model="httpHeaders" aria-label="HTTP 自定义请求头" rows="2" placeholder='[{"name":"X-ProjectID","value":"iotopo"}] 或 [{"name":"X-API-KEY","value":"..."}]（仅 https）'></textarea></label>
              <label v-if="httpOptions.url.toLowerCase().startsWith('https://')" class="span-2">自定义 CA PEM（可选）<textarea v-model="httpOptions.caPem" maxlength="60000" rows="2"></textarea></label>
              <label v-if="httpOptions.url.startsWith('http://')" class="span-2"><span><input v-model="httpOptions.allowInsecure" type="checkbox"> 明确允许明文 HTTP（仅隔离测试）</span></label>
            </template>
            <label class="span-2">备注<input v-model="connection.description"></label>
          </form>
        </div>
        <footer>
          <span class="sub">创建后可单独执行只读测试。</span>
          <button type="button" class="outline" :disabled="busy" @click="closeCreate">取消</button>
          <button type="button" class="primary" :disabled="busy||!connection.protocol" @click="createConnection">{{ busy ? '创建中…' : '创建连接' }}</button>
        </footer>
      </div>
    </AppModal>
  </div>
</template>

<style scoped>
.access-page { background: var(--c-panel); border: 1px solid var(--c-line); gap: 0; }
.access-title { height: 39px; flex: none; background: var(--c-panel-2); border-bottom: 1px solid var(--c-line); }
.access-title span { line-height: 39px; padding: 0 20px; color: var(--c-accent); background: var(--c-panel); border-right: 1px solid var(--c-line); }
.access-tools { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; padding: 16px; }
.access-tools .page-head-actions { gap: 12px; }
.access-tools [aria-pressed=true].outline { background: var(--c-primary-soft); color: var(--c-primary); }
.access-workspace { margin: 0 16px 16px; }
.channel-operation-group{display:flex;gap:4px;align-items:center;padding-inline-start:6px;border-inline-start:1px solid var(--c-line)}
.channel-transition{margin-top:3px}
.access-workspace .iot-search { margin: 8px; }
.access-workspace .pane-body { padding: 0; flex: 1; }
.access-workspace .pane-main { overflow: auto; }
.access-workspace .pane-main > section { flex: 1; }
.access-workspace summary { padding: 7px 10px; color: var(--c-text-2); list-style: revert; cursor: pointer; overflow-wrap: anywhere; }
.access-workspace summary small { float: right; color: var(--c-primary); background: var(--c-primary-soft); line-height: 20px; border-radius: 12px; padding: 0 8px; }
.access-workspace .tree-row { height: 35px; font-size: 14px; padding-left: 20px; }
.channel-name { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.tree-row .tag { flex: none; padding: 0 4px; border: 0; }
.pane-tree .pager { padding: 6px; border-top: 1px solid var(--c-line); justify-content: center; flex-wrap: wrap; gap: 5px; }
.pane-tree .pager span { flex-basis: 100%; text-align: center; }
.iot-dialog.access-import{width:min(760px,calc(100vw - 32px));max-height:calc(100dvh - 48px);margin:auto;padding:20px;border-radius:6px}
.access-import :deep(.panel){padding:0;border:none;box-shadow:none;overflow:visible}
.access-import :deep(.inline-form){display:flex;flex-wrap:wrap;align-items:end;gap:12px}
.access-import :deep(label){flex:1 1 240px;min-width:0}
.access-import :deep(input[type=file]){width:100%;height:auto;padding:6px 8px;line-height:24px}
.access-import :deep(.table-wrap){overflow:auto;max-height:50vh}
.access-import :deep(table){min-width:640px}
.access-import :deep(.inline-form) { margin: 16px 0 0; }
.access-import :deep(.inline-form button){height:38px}
.access-import :deep(input) { max-width: 100%; }
.access-workspace .tabs { background: var(--c-panel-2); margin: 0 -16px; border-top: 1px solid var(--c-line); }
.access-workspace .tabs button { height: 40px; padding: 0 18px; }
.channel-detail-panel { margin-top: 12px; min-width: 0; }
.channel-detail-panel:focus-visible { outline: 2px solid var(--c-text); outline-offset: -2px; }
.access-workspace .tabs button.active { background: var(--c-panel); color: var(--c-accent); border-bottom: 0; }
/* The list width is the central pane, not the browser: a visible tree and
   navigation can make the register narrow even on a desktop. */
.connection-register-head{align-items:center}
.connection-register-count{flex:none;white-space:nowrap;padding:3px 9px;border:1px solid var(--c-line);border-radius:var(--radius);color:var(--c-text-2);background:var(--c-panel-2);font-size:12px;font-variant-numeric:tabular-nums}
.register-state-note{min-height:64px;display:grid;place-items:center;margin:0;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel-2)}
.connection-register{container:connection-register / inline-size}
.connection-register table{table-layout:fixed}
.connection-register .register-name-col{width:25%}
.connection-register .register-protocol-col{width:76px}
.connection-register .register-group-col{width:78px}
.connection-register .register-enabled-col{width:70px}
.connection-register .register-state-col{width:80px}
.connection-register .register-actions-col{width:145px}
.iot-page .connection-register :is(th,td){padding:9px 9px;border-right:0;text-align:left}
.iot-page .connection-register td{height:52px}
.register-field{display:none}
.register-protocol-value,.connection-register .tag{white-space:nowrap}
.register-name-button,.register-group-value{display:block;max-width:100%;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.iot-page .connection-register .register-name-button{text-align:left;padding:4px 0;font-weight:650}
.register-note-copy{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden;overflow-wrap:anywhere;color:var(--c-muted);font-size:12px;line-height:1.45}
.register-action-group{display:flex;flex-wrap:wrap;align-items:center;gap:4px}
.register-action-group button{min-height:28px;white-space:nowrap;padding:3px 6px;font-size:12px}
@container connection-register (max-width: 679px){
 .connection-register table,.connection-register tbody{display:block;position:relative}
 .connection-register colgroup{display:none}
 .connection-register thead{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}
 .connection-register-row{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px 12px;padding:12px;border-bottom:1px solid var(--c-line-light)}
 .connection-register-row:last-child{border-bottom:0}
 .iot-page .connection-register .connection-register-row td{height:auto;min-width:0;padding:0;border:0}
 .register-name,.register-note,.register-actions{grid-column:1/-1}
 .connection-register .register-name-button{white-space:normal;overflow-wrap:anywhere;text-overflow:clip;line-height:1.4}
 .register-field{display:block;color:var(--c-muted);font-size:11.5px;margin-bottom:2px}
 .register-note-copy{-webkit-line-clamp:unset}
 .register-action-group{padding-top:4px;gap:7px}
 .register-action-group button{min-height:34px;padding-inline:10px}
}
@media (max-width: 900px) {
  .access-tools { padding: 10px; }
  .access-tools .page-head-actions { margin-left: 0; gap: 6px; }
  .access-workspace { margin: 0 10px 10px; }
  .access-workspace .pane-tree { min-height: 195px; }
}
@media (max-width: 640px) {
  /* Keep naturally focused tabs inside the panel, without a second scroll axis. */
  .access-workspace .channel-detail-tabs { flex-wrap: wrap; overflow: visible; }
  .access-workspace .channel-detail-tabs button { max-width: 100%; white-space: normal; outline-offset: -2px; }
  /* A span-2 field otherwise creates an implicit second 220px track on phones. */
  .connection-create-form { grid-template-columns: minmax(0, 1fr); }
  .connection-create-form .span-2 { grid-column: 1 / -1; }
  .connection-create-form :is(label, input, select, textarea) { min-width: 0; max-width: 100%; }
}
</style>