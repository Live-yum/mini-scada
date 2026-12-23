<script setup lang="ts">
import WorkbenchHeader from '../../../components/ui/WorkbenchHeader.vue'
import WorkbenchPager from '../../../components/ui/WorkbenchPager.vue'
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { ApiError, request, type Connection, type DeviceLabel, type Page, type Point } from '../../../shared/api/client'
import {channelQuery,channelReturnLink,workspaceID,type ChannelReturn} from '../../connections/connectionWorkspace'
import SimulatedPoints from '../../connections/components/SimulatedPoints.vue'
import RecordEditor from '../components/RecordEditor.vue'
import AppModal from '../../../components/ui/AppModal.vue'
import {onBeforeRouteLeave,onBeforeRouteUpdate,useRoute,useRouter} from 'vue-router'

const props=defineProps<{channelContext?:ChannelReturn;maintenancePointId?:string}>()
const route=useRoute(),router=useRouter()
const returnToChannel=computed(()=>channelReturnLink(props.channelContext))
const importLink=computed(()=>({path:'/points/import',query:props.channelContext?channelQuery(props.channelContext):{}}))
const connections = ref<Connection[]>([])
const points = ref<Point[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(true)
const verifiedList = ref(false)
const failed = ref(false)
const error = ref('')
const listError = ref('')
const createError = ref(''), createUnknown=ref(false), actionNotice=ref(''), applyWarning=ref('')
const busy = ref(false)
const searchInput = ref('')
const appliedSearch = ref('')
const searchBusy = ref(false)
const title = ref<HTMLElement|null>(null)
const pagerStatus = ref<HTMLElement|null>(null)
const editingRecord=ref<InstanceType<typeof RecordEditor>|null>(null)
const filterConnection = ref(workspaceID(props.channelContext?.id))
const filterType = ref('')
const filterEnabled = ref('')
// 设备筛选：'' = 全部设备；UNSET_DEVICE = 只匹配未设置设备标签的测点（deviceLabel= 空串精确过滤）。
const UNSET_DEVICE = '__unset__'
const filterDevice = ref('')
const deviceLabels = ref<DeviceLabel[]>([])
const batchDeviceLabel = ref('')
const selected = ref<string[]>([])
const selectionHint = ref('')
let listRequest: AbortController | undefined
const editing = ref(workspaceID(props.maintenancePointId))
const createOpen = ref(false)
const editingLocked=computed(()=>busy.value||!!editingRecord.value?.writesInProgress)
const canLeave=()=>!editingLocked.value
onBeforeRouteLeave(canLeave)
onBeforeRouteUpdate(canLeave)
function preventWriteExit(event:BeforeUnloadEvent){
  if(!editingLocked.value)return
  event.preventDefault();event.returnValue=''
}
watch(()=>props.channelContext?.id,id=>{ filterConnection.value=workspaceID(id) })
watch(()=>props.maintenancePointId,id=>{ editing.value=workspaceID(id) })
function closeEdit(){
  editing.value=''
  if(route?.query?.editPoint) {
    const {editPoint:_editPoint,...query}=route.query
    void router.replace({path:'/points',query})
  }
}
function savedEdit(){
  actionNotice.value='测点配置已保存。'
  closeEdit()
  // Refresh may remove the edited row from the filtered results.
  void nextTick(()=>{title.value?.focus?.({preventScroll:true});void load()})
}

const protocolLabels: Record<string, string> = { simulator: '仿真', modbus_tcp: 'Modbus TCP', modbus_rtu: 'Modbus RTU', opcua: 'OPC UA', mqtt: 'MQTT', http: 'HTTP JSON' }
const typeOptions = ['bool', 'int32', 'int64', 'float32', 'float64', 'text']
const historyLabels: Record<string, string> = { off: '关闭', interval: '定期', change: '变化', all: '全部' }
const selectedOnPage = computed(() => points.value.filter(p => selected.value.includes(p.id)))
const allOnPageSelected = computed(() => points.value.length > 0 && selectedOnPage.value.length === points.value.length)
const hasFilters=computed(()=>!!(filterConnection.value||filterDevice.value||filterType.value||filterEnabled.value||appliedSearch.value))
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

function connName(id: string) { return connections.value.find(c => c.id === id)?.name || id.slice(0, 8) }
function requestReason(e:unknown) { return e instanceof Error ? e.message : '请求失败' }
function collectorPending(e:unknown) { return e instanceof ApiError&&e.code==='COLLECTOR_ERROR' }
function writeUnknown(e:unknown) { return !(e instanceof ApiError)||e.status>=500||e.status===408 }
async function refreshAfterWriteError(e:unknown){
  if(collectorPending(e))applyWarning.value='配置已保存，但采集器尚未应用。请检查采集器运行状态，不要重发该修改。'
  else if(writeUnknown(e))error.value='未能确认操作结果。已重新请求测点列表，请核对配置后再操作。'
  else error.value=requestReason(e)
  if(collectorPending(e)||writeUnknown(e)) {
    clearSelection()
    await Promise.all([load(),loadDeviceLabels()])
  }
}
function toggleAll(event: Event) {
  if (loading.value || failed.value || busy.value || !verifiedList.value) return
  selectionHint.value = ''
  const checked = (event.target as HTMLInputElement).checked
  selected.value = checked ? points.value.map(p => p.id) : []
}
function toggleOne(id: string) {
  if (loading.value || failed.value || busy.value || !verifiedList.value) return
  selectionHint.value = ''
  selected.value = selected.value.includes(id) ? selected.value.filter(x => x !== id) : [...selected.value, id]
}
function queryString(targetPage=page.value) {
  const params = new URLSearchParams({ page: String(targetPage), pageSize: String(pageSize) })
  if (appliedSearch.value) params.set('q', appliedSearch.value)
  if (filterConnection.value) params.set('connectionId', filterConnection.value)
  if (filterType.value) params.set('type', filterType.value)
  if (filterEnabled.value) params.set('enabled', filterEnabled.value)
  if (filterDevice.value === UNSET_DEVICE) params.set('deviceLabel', '')
  else if (filterDevice.value) params.set('deviceLabel', filterDevice.value)
  return params.toString()
}
function clearSelection() {
  if (selected.value.length) selectionHint.value = '范围已变更，原选择已清空'
  selected.value = []
}
async function load() {
  if (filterTimer) clearTimeout(filterTimer)
  const controller = new AbortController()
  listRequest?.abort()
  listRequest = controller
  loading.value = true
  verifiedList.value = false
  failed.value = false
  listError.value = ''
  try {
    const queryPage=page.value
    const fetchPage=(target:number)=>request<Page<Point>>('/points?' + queryString(target), 'GET', undefined, controller.signal)
    let result=await fetchPage(queryPage)
    if (listRequest !== controller) return
    const lastPage=Math.max(1,Math.ceil(result.total/pageSize))
    if(queryPage>lastPage){
      page.value=lastPage
      result=await fetchPage(lastPage)
      if(listRequest!==controller)return
    }
    points.value = result.items
    total.value = result.total
    verifiedList.value = true
    selected.value = selected.value.filter(id => result.items.some(p => p.id === id))
  } catch (e) {
    if (listRequest === controller) { failed.value = true; listError.value = e instanceof Error ? e.message : '测点列表读取失败' }
  } finally {
    if (listRequest === controller) { listRequest = undefined; loading.value = false }
  }
}
async function applySearch() {
  if (searchBusy.value || busy.value) return
  const value = searchInput.value.trim()
  if (new TextEncoder().encode(value).length > 120) { error.value = '搜索条件不能超过 120 字节'; return }
  searchBusy.value = true
  try {
    appliedSearch.value = value
    page.value = 1
    clearSelection()
    await load()
  } finally { searchBusy.value = false }
}
async function changePage(delta: number) {
  if(loading.value||failed.value||busy.value||!verifiedList.value)return
  const next = Math.min(totalPages.value, Math.max(1, page.value + delta))
  if (next === page.value) return
  page.value = next
  clearSelection()
  await load()
  await nextTick()
  pagerStatus.value?.focus?.({preventScroll:true})
}
let filterTimer: ReturnType<typeof setTimeout> | undefined
watch([filterConnection, filterType, filterEnabled, filterDevice], () => {
  if (filterTimer) clearTimeout(filterTimer)
  listRequest?.abort()
  listRequest = undefined
  clearSelection()
  page.value = 1
  points.value = []
  total.value = 0
  verifiedList.value = false
  loading.value = true
  filterTimer = setTimeout(() => { void load() }, 200)
}, { flush: 'sync' })
async function archive(p: Point) {
  if (busy.value || loading.value || failed.value || !verifiedList.value) return
  if (!confirm('确定归档测点「' + p.name + '」？历史将保留，已绑定画面时将被拒绝。')) return
  busy.value = true; error.value='';actionNotice.value=''
  try {
    await request('/points/' + p.id, 'DELETE', { expectedVersion: p.version })
    actionNotice.value='测点已归档。'
    await load()
  } catch (e) { await refreshAfterWriteError(e) }
  finally { busy.value = false }
}
// 批量变更摘要：设备标签为空串表示清空标签，必须在确认框里说清楚。
function batchChangeText(change: { enabled?: boolean; historyMode?: string; historyMs?: number; deviceLabel?: string }): string {
  const parts: string[] = []
  if (change.enabled === true) parts.push('启用采集')
  if (change.enabled === false) parts.push('停用采集')
  if (change.historyMode !== undefined) parts.push('历史策略：' + (historyLabels[change.historyMode] || change.historyMode))
  if (change.historyMs !== undefined) parts.push('历史间隔：' + change.historyMs + ' 毫秒')
  if (change.deviceLabel !== undefined) parts.push(change.deviceLabel ? '设备标签：' + change.deviceLabel : '清空设备标签（设备视图将不再显示这些测点）')
  return parts.join('；')
}
async function batchPoints(change: { enabled?: boolean; historyMode?: string; historyMs?: number; deviceLabel?: string }) {
  if (loading.value || failed.value || busy.value || !verifiedList.value) return
  const chosen = points.value.filter(p => selected.value.includes(p.id))
  if (!chosen.length) return
  if (!confirm('确定批量修改 ' + chosen.length + ' 个测点？\n' + batchChangeText(change) + '\n' + chosen.map(p => p.code + ' · ' + p.name).join('\n') + '\n采集配置将在保存后同步，期间可能仍产生旧配置的样本。')) return
  busy.value = true; error.value = '';actionNotice.value=''
  try {
    await request('/points/batch', 'POST', { points: chosen.map(p => ({ id: p.id, version: p.version })), ...change })
    selected.value = []
    actionNotice.value='已保存 '+chosen.length+' 个测点的配置。'
    await Promise.all([load(), loadDeviceLabels()])
  } catch (e) { await refreshAfterWriteError(e) } finally { busy.value = false }
}
// 设备下拉的标签来源：只用于筛选与候选提示，失败时保留“全部/未设置”两项。
async function loadDeviceLabels() {
  try {
    const result = await request<Page<DeviceLabel>>('/points/device-labels?page=1&pageSize=200')
    deviceLabels.value = Array.isArray(result?.items) ? result.items : []
  } catch { deviceLabels.value = [] }
}
const batchHistoryMode = ref('interval')
const batchHistoryMS = ref(10000)

// ---- 新建测点抽屉 ----
const point = reactive({ connectionId: '', code: '', name: '', deviceLabel: '', unit: '', value: 0, scanMs: 1000, historyMode: 'interval', historyMs: 10000, source: { unit: 1, area: 'holding', address: 0, type: 'float32', order: 'ABCD' } })
const simulation = reactive({ kind: 'constant', amplitude: 1, offset: 0, periodMs: 10000, steps: '0,1', min: 0, max: 100, seed: 1, boolValue: false, toggleMs: 0 })
const opcSource = reactive({ namespaceUri: '', identifier: '' })
const mqttSource = reactive({ topic: '', jsonPath: '' })
const httpSource = reactive({ jsonPath: '' })
const opcType = ref('float64')
const simOpen=ref(false)
const selectedConnection=computed(()=>connections.value.find(c=>c.id===point.connectionId))
const selectedProtocol=computed(()=>selectedConnection.value?.protocol || '')
function openCreate(){if(!busy.value){createError.value='';createUnknown.value=false;createOpen.value=true}}
function closeCreate(){
  if(busy.value||simOpen.value)return
  createOpen.value=false;createError.value=''
  if(createUnknown.value){ resetPoint(); void load() }
}
function simulatedCreated(){
  simOpen.value=false
  createOpen.value=false
  page.value=1
  resetPoint()
  void load()
}
function simulatorSource() {
  switch (simulation.kind) {
    case 'constant': return { kind: 'constant', value: point.value }
    case 'sine': return { kind: 'sine', offset: simulation.offset, amplitude: simulation.amplitude, periodMs: simulation.periodMs }
    case 'step': { const tokens = simulation.steps.split(',').map(x => x.trim()); if (tokens.some(x => x === '' || !Number.isFinite(Number(x)))) throw Error('阶梯值必须为逗号分隔的数值'); return { kind: 'step', values: tokens.map(Number), intervalMs: simulation.periodMs } }
    case 'random': return { kind: 'random', min: simulation.min, max: simulation.max, seed: simulation.seed, intervalMs: simulation.periodMs }
    case 'bool': return { kind: 'bool', value: simulation.boolValue, toggleMs: simulation.toggleMs }
    default: throw Error('仿真类型无效')
  }
}
function resetPoint() {
  point.connectionId = filterConnection.value
  point.code = ''; point.name = ''; point.deviceLabel = ''; point.unit = ''; point.value = 0
  point.scanMs = 1000; point.historyMode = 'interval'; point.historyMs = 10000
  simulation.kind = 'constant'
}
async function createPoint() {
  if (busy.value || createUnknown.value || !selectedConnection.value) return
  busy.value = true; createError.value = '';actionNotice.value=''
  let submitted=false
  try {
    const base = { ...point, value: point.value }
    const body = selectedProtocol.value === 'simulator'
      ? { ...base, source: simulatorSource(), type: simulation.kind === 'bool' ? 'bool' : 'float64' }
      : selectedProtocol.value === 'opcua' ? { ...base, source: opcSource, type: opcType.value }
      : selectedProtocol.value === 'mqtt' ? { ...base, source: mqttSource, type: opcType.value }
      : selectedProtocol.value === 'http' ? { ...base, source: httpSource, type: opcType.value }
      : base
    submitted=true
    await request('/points', 'POST', body)
    actionNotice.value='测点配置已保存。'
    resetPoint()
    await Promise.all([load(), loadDeviceLabels()])
    // The opener must be enabled when AppModal restores its focus.
    busy.value = false
    await nextTick()
    createOpen.value = false
  } catch (e) {
    if(submitted&&collectorPending(e)){
      applyWarning.value='测点配置已保存，但采集器尚未应用。请检查采集器运行状态，不要重复新建。'
      resetPoint()
      await Promise.all([load(),loadDeviceLabels()])
      busy.value=false
      await nextTick()
      createOpen.value=false
    }else if(submitted&&writeUnknown(e)){
      createUnknown.value=true
      createError.value='未能确认是否已创建。请关闭表单并在列表中核对，不要重复新建。'
    }else createError.value=requestReason(e)
  } finally { busy.value = false }
}
onMounted(async () => {
  if(typeof window!=='undefined')window.addEventListener('beforeunload',preventWriteExit)
  try { connections.value = (await request<{ items: Connection[] }>('/connections?page=1&pageSize=200')).items } catch { connections.value = [] }
  await Promise.all([load(), loadDeviceLabels()])
})
onUnmounted(() => { if(typeof window!=='undefined')window.removeEventListener('beforeunload',preventWriteExit); if (filterTimer) clearTimeout(filterTimer); listRequest?.abort(); listRequest = undefined })
</script>

<template>
  <div class="page">
    <WorkbenchHeader>
      <h1 ref="title" tabindex="-1">测点管理</h1>
      <p class="sub">范围：{{ filterConnection ? connName(filterConnection) : '全部连接' }}<template v-if="filterDevice"> · {{ filterDevice === UNSET_DEVICE ? '未设置设备' : filterDevice }}</template></p>
      <router-link v-if="channelContext?.id" class="text-button" :to="returnToChannel">返回通道点位</router-link>
      <template #actions>
        <router-link class="outline link-button" :to="importLink">点表导入</router-link>
        <a class="outline link-button" href="/api/v1/points/export.xlsx">导出</a>
        <button class="primary" :disabled="busy" @click="openCreate">新增测点</button>
      </template>
    </WorkbenchHeader>
    <div v-if="error" class="alert error" role="alert">{{ error }}<button class="text-button" @click="error = ''">关闭</button></div>
    <div v-if="applyWarning" class="alert warning" role="alert">{{ applyWarning }}<button type="button" class="text-button" @click="applyWarning=''">关闭提示</button></div>
    <p v-if="actionNotice" class="sub" role="status">{{ actionNotice }}</p>
    <section class="panel flush point-list" aria-label="测点查询与结果">
      <div class="filters point-controls">
        <form class="point-search" @submit.prevent="applySearch">
          <input v-model="searchInput" class="search" maxlength="120" :disabled="busy || searchBusy" aria-label="搜索测点代码、名称或别名" placeholder="搜索代码、名称或别名">
          <button type="submit" class="outline" :disabled="busy || searchBusy">搜索</button>
        </form>
        <select class="point-connection" v-model="filterConnection" :disabled="busy" aria-label="按连接筛选">
          <option value="">全部连接</option>
          <option v-for="c in connections" :key="c.id" :value="c.id">{{ c.name }}</option>
        </select>
        <select v-model="filterType" :disabled="busy" aria-label="按类型筛选">
          <option value="">全部类型</option>
          <option v-for="t in typeOptions" :key="t" :value="t">{{ t }}</option>
        </select>
        <select v-model="filterEnabled" :disabled="busy" aria-label="按启用状态筛选">
          <option value="">全部状态</option>
          <option value="1">启用</option>
          <option value="0">停用</option>
        </select>
        <select v-model="filterDevice" :disabled="busy" aria-label="按设备筛选">
          <option value="">全部设备</option>
          <option :value="UNSET_DEVICE">未设置设备</option>
          <option v-for="device in deviceLabels" :key="device.label" :value="device.label">{{ device.label }}（{{ device.count }}）</option>
          <option v-if="filterDevice && filterDevice !== UNSET_DEVICE && !deviceLabels.some(device => device.label === filterDevice)" :value="filterDevice">{{ filterDevice }}（当前筛选，标签列表未包含）</option>
        </select>
        <span v-if="appliedSearch" class="sub">已应用搜索：{{ appliedSearch }}</span>
      </div>
      <div class="toolbar point-controls" role="group" aria-label="本页测点批量维护">
        <label style="display: flex; align-items: center; gap: 6px"><input type="checkbox" :checked="allOnPageSelected" :disabled="loading || failed || busy || !points.length" @change="toggleAll"> 本页全选</label>
        <span class="sub" aria-live="polite">已选 {{ selected.length }} 个（当前页；提交前会显示名单）</span>
        <span v-if="selectionHint" class="sub" role="status">{{ selectionHint }}</span>
        <div class="batch-actions" :class="{ 'no-selection': !selected.length }">
          <button class="outline" :disabled="busy || loading || failed || !selected.length" @click="batchPoints({ enabled: true })">批量启用</button>
          <button class="outline" :disabled="busy || loading || failed || !selected.length" @click="batchPoints({ enabled: false })">批量停用</button>
          <label style="display: flex; align-items: center; gap: 5px">历史策略
            <select v-model="batchHistoryMode"><option v-for="(label, key) in historyLabels" :key="key" :value="key">{{ label }}</option></select>
          </label>
          <label style="display: flex; align-items: center; gap: 5px">间隔（毫秒）<input v-model.number="batchHistoryMS" type="number" min="100" max="86400000" style="width: 110px"></label>
          <button class="outline" :disabled="busy || loading || failed || !selected.length || !Number.isInteger(batchHistoryMS) || batchHistoryMS < 100 || batchHistoryMS > 86400000" @click="batchPoints({ historyMode: batchHistoryMode, historyMs: batchHistoryMS })">应用历史设置</button>
          <label style="display: flex; align-items: center; gap: 5px">设备标签
            <input v-model="batchDeviceLabel" maxlength="120" style="width: 150px" aria-label="批量设备标签" placeholder="留空=清除标签">
          </label>
          <button class="outline" :disabled="busy || loading || failed || !selected.length" @click="batchPoints({ deviceLabel: batchDeviceLabel.trim() })">设置设备标签</button>
        </div>
      </div>
      <div class="table-wrap points-table" role="region" aria-label="测点列表滚动区" tabindex="0">
        <table aria-label="测点列表">
          <thead><tr><th style="width: 42px">选择</th><th>代码</th><th>名称</th><th>连接</th><th>设备</th><th>类型</th><th>单位</th><th>状态</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="p in loading || failed ? [] : points" :key="p.id">
              <td><input type="checkbox" :checked="selected.includes(p.id)" :disabled="loading || busy || !verifiedList" :aria-label="'选择测点 ' + p.name" @change="toggleOne(p.id)"></td>
              <td class="mono">{{ p.code }}</td>
              <td>{{ p.name }}</td>
              <td>{{ connName(p.connectionId) }}</td>
              <td>{{ p.deviceLabel || '—' }}</td>
              <td>{{ p.type }}</td>
              <td>{{ p.unit || '—' }}</td>
              <td><span :class="p.enabled ? 'tag good' : 'tag'">{{ p.enabled ? '启用' : '停用' }}</span></td>
              <td>
                <button type="button" class="text-button" :disabled="busy || !verifiedList" @click="editing = p.id">编辑</button>
                <button class="text-button danger-text" :disabled="busy || !verifiedList" @click="archive(p)">归档</button>
              </td>
            </tr>
            <tr v-if="loading || failed || !points.length"><td colspan="9" class="empty">
              <template v-if="failed"><span role="alert">读取失败：{{listError}}</span> <button type="button" class="text-button" :disabled="busy" @click="load()">重试</button></template>
              <span v-else role="status">{{loading ? '正在读取…' : hasFilters ? '没有匹配的测点，可调整筛选或搜索。' : '暂无测点'}}</span>
            </td></tr>
          </tbody>
        </table>
      </div>
      <WorkbenchPager class="point-pager" label="测点列表分页" :disabled="busy || loading || failed"
        :has-prev="page > 1" :has-next="page < totalPages" @change="changePage">
        <span ref="pagerStatus" role="status" tabindex="-1">{{ failed ? `第 ${page} 页读取失败` : !verifiedList ? `正在核对第 ${page} 页…` : `第 ${page} / ${totalPages} 页 · 共 ${total} 条` }}</span>
      </WorkbenchPager>
    </section>

    <SimulatedPoints v-if="simOpen&&selectedConnection" :connection-id="selectedConnection.id" :connection-name="selectedConnection.name" :enabled="selectedConnection.enabled" @close="simOpen=false" @created="simulatedCreated"/>
    <AppModal v-if="editing" label="编辑测点" size="medium" :return-focus="title" @dismiss="editingRecord?.requestClose()">
      <RecordEditor ref="editingRecord" :key="editing" class="modal-card point-edit-popup" kind="points" :id="editing" @close="closeEdit" @saved="savedEdit" />
    </AppModal>

    <AppModal v-if="createOpen" label="新增测点" variant="drawer" class="points-create-modal" @dismiss="closeCreate">
      <form class="drawer points-create" @submit.prevent="createPoint">
        <header><h2>新增测点</h2><button type="button" class="text-button" :disabled="busy" @click="closeCreate">关闭</button></header>
        <div class="drawer-body">
          <div v-if="createError" class="alert error" role="alert">{{ createError }}</div>
          <p v-if="busy" class="sub" role="status">正在保存配置，请等待结果。</p>
          <fieldset class="form-grid create-fields" :disabled="busy">
            <label>连接<select v-model="point.connectionId" required autofocus><option value="" disabled>请选择连接</option><option v-for="c in connections" :key="c.id" :value="c.id">{{ c.name }}（{{ protocolLabels[c.protocol] || c.protocol }}）</option></select></label>
            <label>测点代码<input v-model.trim="point.code" required maxlength="120"></label>
            <label>测点名称<input v-model.trim="point.name" required maxlength="120"></label>
            <label>设备标签<input v-model.trim="point.deviceLabel" maxlength="120" aria-label="设备标签" placeholder="可选，例如 TI-100"></label>
            <label>单位<input v-model="point.unit" maxlength="32"></label>
            <template v-if="selectedProtocol === 'simulator'">
              <label>仿真模式<select v-model="simulation.kind"><option value="constant">常量</option><option value="sine">正弦</option><option value="step">阶梯</option><option value="random">固定种子随机</option><option value="bool">布尔</option></select></label>
              <label v-if="simulation.kind === 'constant'">常量值<input v-model.number="point.value" type="number" step="any" required></label>
              <label v-if="simulation.kind === 'sine'">偏移<input v-model.number="simulation.offset" type="number" step="any" required></label>
              <label v-if="simulation.kind === 'sine'">振幅<input v-model.number="simulation.amplitude" type="number" min="0" step="any" required></label>
              <label v-if="simulation.kind === 'step'" class="span-2">阶梯值（逗号分隔）<input v-model="simulation.steps" required></label>
              <label v-if="simulation.kind === 'random'">最小值<input v-model.number="simulation.min" type="number" step="any" required></label>
              <label v-if="simulation.kind === 'random'">最大值<input v-model.number="simulation.max" type="number" step="any" required></label>
              <label v-if="simulation.kind === 'random'">种子<input v-model.number="simulation.seed" type="number" step="1" required></label>
              <label v-if="['sine', 'step', 'random'].includes(simulation.kind)">周期或间隔（毫秒）<input v-model.number="simulation.periodMs" type="number" min="100" max="86400000" required></label>
              <label v-if="simulation.kind === 'bool'"><span><input v-model="simulation.boolValue" type="checkbox"> 初始为真</span></label>
              <label v-if="simulation.kind === 'bool'">翻转周期（毫秒）<input v-model.number="simulation.toggleMs" type="number" min="0" max="86400000" required></label>
              <label>采样周期（毫秒）<input v-model.number="point.scanMs" type="number" min="100" max="3600000" required></label>
            </template>
            <template v-if="selectedProtocol === 'modbus_tcp' || selectedProtocol === 'modbus_rtu'">
              <label>站号<input v-model.number="point.source.unit" type="number" min="1" max="247" required></label>
              <label>寄存器区<select v-model="point.source.area"><option value="holding">保持寄存器</option><option value="input">输入寄存器</option><option value="coil">线圈</option><option value="discrete">离散输入</option></select></label>
              <label>零基地址<input v-model.number="point.source.address" type="number" min="0" max="65535" required></label>
              <label>数据类型<select v-model="point.source.type"><option v-for="t in ['bool', 'int16', 'uint16', 'int32', 'uint32', 'int64', 'float32', 'float64']" :key="t">{{ t }}</option></select></label>
              <label>字节序<select v-model="point.source.order"><option v-for="o in ['AB', 'BA', 'ABCD', 'BADC', 'CDAB', 'DCBA']" :key="o">{{ o }}</option></select></label>
              <label>采样周期（毫秒）<input v-model.number="point.scanMs" type="number" min="100" max="3600000" required></label>
            </template>
            <template v-if="selectedProtocol === 'opcua'">
              <label class="span-2">Namespace URI<input v-model.trim="opcSource.namespaceUri" required></label>
              <label>标识符（如 s=Temperature）<input v-model.trim="opcSource.identifier" required></label>
              <label>数据类型<select v-model="opcType"><option v-for="t in ['bool', 'int32', 'int64', 'float32', 'float64', 'text']" :key="t">{{ t }}</option></select></label>
              <label>采样周期（毫秒）<input v-model.number="point.scanMs" type="number" min="100" max="3600000" required></label>
            </template>
            <template v-if="selectedProtocol === 'mqtt'">
              <label class="span-2">主题或受限通配符<input v-model.trim="mqttSource.topic" required placeholder="plant/+/temperature"></label>
              <label>JSON 字段路径（可选）<input v-model.trim="mqttSource.jsonPath"></label>
              <label>数据类型<select v-model="opcType"><option v-for="t in ['bool', 'int32', 'int64', 'float32', 'float64', 'text']" :key="t">{{ t }}</option></select></label>
            </template>
            <template v-if="selectedProtocol === 'http'">
              <label>JSON 字段路径（根标量可留空）<input v-model.trim="httpSource.jsonPath"></label>
              <label>数据类型<select v-model="opcType"><option v-for="t in ['bool', 'int32', 'int64', 'float32', 'float64', 'text']" :key="t">{{ t }}</option></select></label>
              <label>采样周期（毫秒）<input v-model.number="point.scanMs" type="number" min="100" max="3600000" required></label>
            </template>
            <label>历史策略<select v-model="point.historyMode"><option value="off">关闭</option><option value="interval">定期</option><option value="change">变化</option><option value="all">全部</option></select></label>
            <label>历史间隔（毫秒）<input v-model.number="point.historyMs" type="number" min="100" max="86400000" required></label>
          </fieldset>
        </div>
        <footer>
          <button type="button" v-if="selectedProtocol==='simulator'" class="outline" :disabled="busy" @click="simOpen=true">批量创建模拟点</button>
          <button type="button" class="outline" :disabled="busy" @click="closeCreate">取消</button>
          <button type="submit" class="primary" :disabled="busy || createUnknown || !connections.length">{{ busy ? '创建中…' : '创建测点' }}</button>
        </footer>
      </form>
    </AppModal>
  </div>
</template>

<style scoped>
.point-list { flex:1; min-height:0; min-inline-size:0; display:flex; flex-direction:column; }
.point-controls { border:0; border-bottom:1px solid var(--c-line); border-radius:0; flex-wrap:wrap; }
.point-controls > * { max-inline-size:100%; min-inline-size:0; overflow-wrap:anywhere; }
.point-search,.batch-actions { display:contents; }
.points-table { border:0; border-radius:0; flex:1; min-height:0; min-inline-size:0; }
.point-pager { padding:8px 12px; border-top:1px solid var(--c-line); flex-wrap:wrap; }
.point-edit-popup { min-inline-size:0; width:100%; overflow:auto; }
@media(max-width:560px){ .point-list { flex-basis:auto; } .points-table { min-block-size:225px; } }
.points-create-modal { padding:0; align-items:stretch; justify-content:flex-end; }
.points-create footer { flex-wrap:wrap; }
.create-fields { border:0; margin:0; padding:0; min-width:0; }
.create-fields > label { min-width:0; }
@media(max-width:560px){
 .batch-actions.no-selection { display:none; }
 .point-search { display:flex; gap:var(--ui-space-2); flex-basis:100%; }
 .point-search .search { min-inline-size:0; flex:1; }
 .point-controls > select { flex:1 1 40%; width:0; }
 .point-controls > .point-connection { flex-basis:100%; }
 .point-controls :is(input:not([type=checkbox]),button,select) { min-height:36px; }
 .points-table table { min-inline-size:720px; }
 .create-fields { grid-template-columns:minmax(0,1fr); }
 .create-fields .span-2 { grid-column:1/-1; }
}
</style>
