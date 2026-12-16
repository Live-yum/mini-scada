<script setup lang="ts">
import {computed, ref, watch, onMounted, onUnmounted, nextTick, useId} from 'vue'
import {onBeforeRouteLeave} from 'vue-router'
import { ElEmpty } from 'element-plus/es/components/empty/index'
import 'element-plus/es/components/empty/style/css'
import * as echarts from 'echarts/core'
import { chartPalette } from '../../../shared/presentation/chartPalette'
import {LineChart} from 'echarts/charts'
import {AxisPointerComponent, GridComponent, TooltipComponent, DataZoomComponent, LegendComponent} from 'echarts/components'
import {CanvasRenderer} from 'echarts/renderers'
import {request, download, type Point} from '../../../shared/api/client'
import {historyQuery, historyQueryPayload, sameHistoryQuery, chartSeries, normalizeHistoryResponse, type HistoryQuery} from '../historyQuery'
import {historyStats, historyTextEvents} from '../historyStats'
import {crosshair, inspectionHTML, inspectionSeries} from '../historyInspection'
import {formatAxisInZone, formatInZone, formatInputInZone, convertZoneInput, zoneLabel} from '../../../shared/time/time'
import {configuredTimeZone} from '../../../shared/time/timeZone'
import HistoryPointPicker from './HistoryPointPicker.vue'
import TrendGroupList from './TrendGroupList.vue'

echarts.use([AxisPointerComponent, LineChart, GridComponent, TooltipComponent, DataZoomComponent, LegendComponent, CanvasRenderer])
type Item = {pointId: string; samples: Array<{timeMs: number; value: unknown; quality: string}>}
type TabKey = 'chart' | 'table' | 'stats'
type TrendGroup = {id:string;name:string;description:string;version:number;points:Point[]}

const props=defineProps<{initialPoint?:Point;initialTemporary?:boolean}>()
const selected = ref<Point[]>(props.initialPoint?[props.initialPoint]:[]), start = ref(''), end = ref(''), error = ref(''), items = ref<Item[]>([]), cursor = ref(''), busy = ref(false)
// Result metadata belongs to the successful query, not the editable picker.
const resultPoints = ref<Point[]>([])
const group=ref<TrendGroup|null>(null),temporary=ref(!!props.initialTemporary),groupBusy=ref(false),groupError=ref(''),groupRefresh=ref(0),editingGroup=ref(false)
const groupName=ref(''),groupDescription=ref('')
const groupsOpen=ref(true)
const groupDirty=computed(()=>!!group.value&&JSON.stringify(selected.value.map(p=>p.id))!==JSON.stringify(group.value.points.map(p=>p.id)))
const mode = ref('raw'), aggregation = ref('avg'), bucketMs = ref(60000), lastQuery = ref<HistoryQuery | null>(null)
const lastPoint = ref(''), pageNumber = ref(0), chartWarning = ref('')
const tab = ref<TabKey>('chart')
const tabBase = useId()
const tabElements = ref<HTMLElement | null>(null)
const hiddenSeries = ref(new Set<string>())
const curveStyles = ['solid','dashed','dotted'] as const
const selectedLegend = () => Object.fromEntries(resultPoints.value.map(p => [p.id,!hiddenSeries.value.has(p.id)]))
function toggleSeries(pointId: string) {
  const next = new Set(hiddenSeries.value)
  if (next.has(pointId)) next.delete(pointId)
  else next.add(pointId)
  hiddenSeries.value = next
  chart?.setOption({legend:{selected:selectedLegend()}})
}

const chartElement = ref<HTMLElement | null>(null)
const tabs: Array<{key: TabKey; label: string}> = [
  {key: 'chart', label: '趋势曲线'},
  {key: 'table', label: '数据表'},
  {key: 'stats', label: '当前页统计'},
]
const qualityText: Record<string, string> = {
  good: '良好', bad: '坏质量', uncertain: '不确定', stale: '陈旧', unknown: '未知', aggregate: '良好样本聚合',
}
const aggregationOptions = ['avg', 'min', 'max', 'first', 'last']

const pointById = computed<Record<string, Point>>(() => Object.fromEntries(resultPoints.value.map(point => [point.id, point] as const)))
const hasResult = computed(() => lastQuery.value !== null)
// 时区来自系统设置，切换后已打开页面通过响应式状态立即重新渲染。
const zoneText = computed(() => zoneLabel(configuredTimeZone.value))
const rows = computed(() => items.value.flatMap(group => {
  const point = pointById.value[group.pointId]
  return group.samples.map(sample => ({pointId: group.pointId, point, sample}))
}))
const perPointStats = computed(() => {
  if (lastQuery.value?.mode !== 'raw') return []
  return resultPoints.value.map(p => {
    const item = items.value.find(x => x.pointId === p.id)
    return {point: p, stats: historyStats(item ? item.samples : [], p.type), textEvents: p.type === 'text' ? historyTextEvents(item ? item.samples : []) : null}
  })
})
const matchesResult = computed(() => {
  if (!lastQuery.value) return false
  try {
    const metadata=(points:Point[])=>points.map(({id,code,name,type,unit,archived})=>({id,code,name,type,unit,archived}))
    return sameHistoryQuery(currentQuery(), lastQuery.value)&&JSON.stringify(metadata(selected.value))===JSON.stringify(metadata(resultPoints.value))
  } catch { return false }
})

let chart: echarts.ECharts | undefined, resizeObserver: ResizeObserver | undefined
let active = true, pending: AbortController | undefined

// 时间统一按系统配置的 IANA 时区显示，不再依赖浏览器本地时区。
function formatTime(value: number) {
  return formatInZone(value, configuredTimeZone.value)
}
// 保留服务端原始表示：int64 等字符串不转 Number，避免精度丢失。
function formatValue(value: unknown, type?: string) {
  if (value === null || value === undefined) return '—'
  if (type === 'bool') return value === true ? '真' : value === false ? '假' : String(value)
  return typeof value === 'string' ? value : String(value)
}
function pointLabel(pointId: string) { return pointById.value[pointId]?.code ?? pointId.slice(0, 8) + '…' }
function qualityTag(quality: string) {
  if (quality === 'good' || quality === 'aggregate') return 'tag good'
  if (quality === 'bad' || quality === 'unknown') return 'tag bad'
  if (quality === 'stale' || quality === 'uncertain') return 'tag warn'
  return 'tag'
}
function pointUnit(pointId: string) { const unit = pointById.value[pointId]?.unit; return unit ? ` · ${unit}` : '' }
// datetime-local 的值按配置时区生成：浏览器所在时区不参与计算。
function setRange(hours: number) {
  const now = Date.now()
  start.value = formatInputInZone(now - hours * 3600 * 1000, configuredTimeZone.value)
  end.value = formatInputInZone(now, configuredTimeZone.value)
}
// 切换系统时区时保持绝对查询范围：把输入框里的墙上时间从旧时区换算到新时区，
// 已选范围不会因为时区变化而偏移；无法解析的输入保持原样让用户修正。
watch(configuredTimeZone, (next, previous) => {
  if (!next || next === previous) return
  try { start.value = convertZoneInput(start.value, previous || next, next) } catch { /* 保留原输入 */ }
  try { end.value = convertZoneInput(end.value, previous || next, next) } catch { /* 保留原输入 */ }
  chart?.setOption({
    xAxis:{axisLabel:{formatter:chartAxisLabel}},
    dataZoom:{id:'history-slider',labelFormatter:chartAxisLabel},
  })
})
function selectTab(next: TabKey) {
  tab.value = next
  if (next === 'chart') nextTick(() => {
    if (!chart) renderChart()
    chart?.resize()
  })
}
function tabKey(event: KeyboardEvent, index: number) {
  const target = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 :
    event.key === 'ArrowLeft' ? (index + tabs.length - 1) % tabs.length :
    event.key === 'ArrowRight' ? (index + 1) % tabs.length : -1
  if (target < 0) return
  event.preventDefault()
  selectTab(tabs[target].key)
  tabElements.value?.querySelectorAll('button')[target]?.focus()
}
function onSelect(points: Point[]) { if (busy.value||groupBusy.value) return; selected.value = points }
function clearResult(){items.value=[];resultPoints.value=[];cursor.value='';lastQuery.value=null;lastPoint.value='';pageNumber.value=0;error.value='';chartWarning.value=''}
function mayLeaveGroup(){return !groupDirty.value||confirm('当前趋势组的测点选择尚未保存，确定切换吗？')}
function warnBeforeUnload(event:BeforeUnloadEvent){if(groupDirty.value||groupBusy.value){event.preventDefault();event.returnValue=''}}
onBeforeRouteLeave(()=>!groupBusy.value&&mayLeaveGroup())
function validGroup(g:TrendGroup,id:string):boolean{
 return !!g&&g.id===id&&typeof g.name==='string'&&typeof g.description==='string'&&Number.isSafeInteger(g.version)&&g.version>0&&Array.isArray(g.points)&&g.points.length<=20&&g.points.every(p=>p&&typeof p.id==='string'&&/^[0-9a-f]{32}$/.test(p.id)&&typeof p.code==='string'&&typeof p.name==='string'&&typeof p.type==='string'&&typeof p.archived==='boolean')&&new Set(g.points.map(p=>p.id)).size===g.points.length
}
async function selectGroup(id:string){
 if(busy.value||groupBusy.value||!active||!mayLeaveGroup())return
 groupBusy.value=true;groupError.value=''
 try{
  const next=await request<TrendGroup>(`/trend-groups/${id}`)
  if(!active)return
  if(!validGroup(next,id))throw Error('趋势组响应无效')
  group.value=next;selected.value=next.points;temporary.value=false;clearResult()
  void nextTick(()=>chart?.resize())
 }catch(e){if(active)groupError.value=e instanceof Error?e.message:'读取趋势组失败'}
 finally{if(active)groupBusy.value=false}
}
function startTemporary(){if(busy.value||groupBusy.value||!mayLeaveGroup())return;group.value=null;selected.value=[];temporary.value=true;groupError.value='';clearResult();void nextTick(()=>chart?.resize())}
function closeTemporary(){if(busy.value||groupBusy.value)return;temporary.value=false;selected.value=[];clearResult()}
function removeGroup(id:string){if(group.value?.id!==id)return;group.value=null;selected.value=[];temporary.value=false;groupError.value='';clearResult()}
async function saveGroup(name:string,description:string,points:Point[]){
 const current=group.value;if(!current||busy.value||groupBusy.value)return
 groupBusy.value=true;groupError.value=''
 try{
  const updated=await request<TrendGroup>(`/trend-groups/${current.id}`,'PUT',{name,description,pointIds:points.map(p=>p.id),expectedVersion:current.version})
  if(!active)return
  if(!validGroup(updated,current.id))throw Error('保存响应无效，请重新选择趋势组')
  group.value=updated;selected.value=updated.points;groupRefresh.value++;editingGroup.value=false
 }catch(e){if(active)groupError.value=e instanceof Error?e.message:'保存趋势组失败'}
 finally{if(active)groupBusy.value=false}
}
function openGroupEditor(){if(!group.value||groupDirty.value||busy.value||groupBusy.value)return;groupName.value=group.value.name;groupDescription.value=group.value.description;editingGroup.value=true}
function saveGroupEditor(){if(!group.value)return;void saveGroup(groupName.value,groupDescription.value,group.value.points)}
// 初始范围在 setup 内确定（挂载后再改表单会触发一次额外渲染，轻量测试渲染器不支持该场景）。
setRange(1)

function currentQuery() {
  return historyQuery({pointIds: selected.value.map(p => p.id), start: start.value, end: end.value, mode: mode.value, aggregation: aggregation.value, bucketMs: bucketMs.value, timeZone: configuredTimeZone.value})
}
// ECharts 默认按浏览器本地时区格式化时间轴/提示；这里显式用配置时区格式化。
function chartAxisLabel(value: unknown) { return formatAxisInZone(value as number, configuredTimeZone.value) }
function renderChart() {
  if (!chartElement.value) return
  if (!chart) chart = echarts.init(chartElement.value)
  const queryMode = lastQuery.value?.mode || 'raw', bucket = lastQuery.value?.bucketMs || 0, agg = lastQuery.value?.aggregation || ''
  let precisionLost = false
  const inspected = new Map<string, ReturnType<typeof inspectionSeries>>()
  const series = resultPoints.value.map((p, index) => {
    const item = items.value.find(x => x.pointId === p.id)
    const rows = item?.samples ?? []
    inspected.set(p.id,inspectionSeries(p.code,p.unit,rows))
    const s = chartSeries(rows, queryMode, bucket, p.type, agg)
    precisionLost ||= s.precisionLost
    return {id:p.id, name:p.id, type:'line', lineStyle:{type:curveStyles[index % curveStyles.length]}, step:p.type === 'bool' ? 'end' : false, showSymbol:false, connectNulls:false, data:s.data}
  })
  chartWarning.value = precisionLost ? '部分整数超过图表安全精度，已留空；请以数据表为准。' : ''
  const palette = chartPalette.value
  chart.setOption({
    color: palette.colors,
    legend: {...palette.legend, show:false, selected:selectedLegend()},
    tooltip: {
      ...palette.tooltip, trigger:'axis', renderMode:'html',
      axisPointer:crosshair(palette.tooltip.textStyle.color,palette.tooltip.backgroundColor,palette.tooltip.textStyle.color),
      formatter: (raw:unknown) => inspectionHTML(raw,inspected,formatTime,quality=>qualityText[quality] || qualityText.unknown),
    },
    grid: {left:55,right:25,top:18,bottom:65},
    xAxis: {...palette.axis, type: 'time', axisLabel: {...palette.axis.axisLabel, formatter: chartAxisLabel, hideOverlap: true}},
    yAxis: {...palette.axis, type: 'value', scale: true},
    dataZoom: [{type: 'inside'}, {...palette.slider, id:'history-slider', type:'slider', labelFormatter:chartAxisLabel}],
    series,
  }, true)
}
// Merge only visual properties: no data rebuild, query, legend or zoom reset.
watch(chartPalette, palette => {
  chart?.setOption({
    color: palette.colors, legend: palette.legend,
    tooltip:{...palette.tooltip,axisPointer:crosshair(palette.tooltip.textStyle.color,palette.tooltip.backgroundColor,palette.tooltip.textStyle.color)},
    xAxis: palette.axis, yAxis: palette.axis, dataZoom: [{type: 'inside'}, {...palette.slider, id:'history-slider', type:'slider'}],
  })
})
watch(items, () => nextTick(renderChart))
onMounted(() => {
  if(typeof window!=='undefined')window.addEventListener('beforeunload',warnBeforeUnload)
  if (chartElement.value && typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => chart?.resize())
    resizeObserver.observe(chartElement.value)
  }
})
onUnmounted(() => { active = false; pending?.abort(); resizeObserver?.disconnect(); chart?.dispose();if(typeof window!=='undefined')window.removeEventListener('beforeunload',warnBeforeUnload) })

async function query(next = false, preset?: HistoryQuery) {
  if (busy.value || groupBusy.value || !active) return
  error.value = ''
  busy.value = true
  const controller = new AbortController(); pending = controller
  const timeout = setTimeout(() => controller.abort(), 30000)
  try {
    const params = preset ?? currentQuery()
    if (!selected.value.length || params.pointIds.length !== selected.value.length) throw Error('请选择测点')
    if (next && (!cursor.value || !matchesResult.value)) throw Error('查询条件已改变，请重新查询')
    const queryPoints=(next ? resultPoints.value : selected.value).map(point=>({...point}))
    const queryTypes=Object.fromEntries(queryPoints.map(point=>[point.id,point.type]))
    const response = await request<unknown>('/values/history', 'POST', {...historyQueryPayload(params), cursor: next ? cursor.value : ''}, controller.signal)
    if (!active) return
    if (controller.signal.aborted) throw Error('历史查询超时')
    const data = normalizeHistoryResponse(response, params, queryTypes)
    if (!next) resultPoints.value=queryPoints
    items.value = data.items
    cursor.value = data.nextCursor
    if (!next) {
      lastQuery.value = params
      lastPoint.value = queryPoints.map(p => p.code).join('、')
      pageNumber.value = 1
    } else pageNumber.value++
  } catch (e) {
    if (active) error.value = controller.signal.aborted ? '历史查询超时' : e instanceof Error ? e.message : '查询失败'
  } finally {
    clearTimeout(timeout)
    if (pending === controller) pending = undefined
    if (active) busy.value = false
  }
}
function refreshLast() {
  if (busy.value || groupBusy.value) return
  if (!lastQuery.value) { error.value = '尚无成功查询，请先选择测点与时间范围并查询'; return }
  if (!matchesResult.value) { error.value = '查询条件已改变，请点击“查询”以使用当前条件'; return }
  void query(false, lastQuery.value)
}
async function exportCSV() {
  if (busy.value || groupBusy.value || !active) return
  error.value = ''
  busy.value = true
  const controller = new AbortController(); pending = controller
  const timeout = setTimeout(() => controller.abort(), 30000)
  try {
    const params = currentQuery()
    if (!selected.value.length || params.pointIds.length !== selected.value.length) throw Error('请选择测点')
    const file = await download('/values/history/export', {pointIds: params.pointIds, start: params.start, end: params.end, mode: 'raw', limit: 10000}, controller.signal)
    if (!active) return
    if (controller.signal.aborted) throw Error('历史导出超时')
    const url = URL.createObjectURL(file)
    const a = document.createElement('a'); a.href = url; a.download = 'history.csv'; a.click()
    URL.revokeObjectURL(url)
  } catch (e) {
    if (active) error.value = controller.signal.aborted ? '历史导出超时' : e instanceof Error ? e.message : '导出失败'
  } finally {
    clearTimeout(timeout)
    if (pending === controller) pending = undefined
    if (active) busy.value = false
  }
}
</script>

<template>
  <div class="history-workspace split iot-split">
    <TrendGroupList v-show="groupsOpen" id="trend-groups" :active-id="group?.id||''" :disabled="busy||groupBusy" :dirty="groupDirty" :refresh-token="groupRefresh" @select="selectGroup" @removed="removeGroup" />
    <button type="button" class="iot-fold" :aria-expanded="groupsOpen" aria-controls="trend-groups" :aria-label="groupsOpen ? '收起趋势组' : '展开趋势组'" @click="groupsOpen = !groupsOpen"></button>
    <div v-if="!group&&!temporary" class="history-empty iot-empty" aria-label="趋势组空状态">
      <p v-if="groupError" class="alert error" role="alert">{{groupError}}</p>
      <ElEmpty description="请在左侧选择趋势组" />
      <button type="button" class="text-button" :disabled="busy||groupBusy" @click="startTemporary">临时查询</button>
    </div>
    <div v-show="!!group||temporary" class="history-session split">
    <aside class="pane-tree history-picker-pane" aria-label="历史测点选择">
      <div class="pane-head">
        <strong>测点选择</strong>
        <span class="sub">{{ selected.length }} / 20</span>
      </div>
      <div class="pane-body history-picker-body">
        <HistoryPointPicker :model-value="selected" :disabled="busy||groupBusy" @update:model-value="onSelect" />
      </div>
      <div v-if="group" class="pane-foot"><button type="button" class="primary" :disabled="busy||groupBusy||!groupDirty" @click="saveGroup(group.name,group.description,selected)">保存测点</button><span v-if="groupDirty" class="sub"> 有未保存的测点更改</span></div>
    </aside>

    <div class="pane-main history-main">
      <section class="panel history-query">
        <div class="panel-head">
          <div><h2>{{group?.name||'临时历史查询'}}</h2><p v-if="group?.description" class="sub">{{group.description}}</p></div>
          <button v-if="group" type="button" class="outline" :disabled="busy||groupBusy||groupDirty" @click="openGroupEditor">编辑趋势组</button><button v-else type="button" class="outline" :disabled="busy||groupBusy" @click="closeTemporary">关闭临时查询</button>
        </div>
        <p v-if="groupError" class="alert error" role="alert">{{groupError}}</p>
        <form @submit.prevent="query(false)">
          <div class="history-fields" role="group" aria-label="时间范围">
            <label>开始时间<input v-model="start" type="datetime-local" required></label>
            <label>结束时间<input v-model="end" type="datetime-local" required></label>
          </div>
          <div class="history-presets">
            <div class="history-button-group" role="group" aria-label="快速范围">
              <button type="button" class="outline" :disabled="busy" @click="setRange(1)">最近 1 小时</button>
              <button type="button" class="outline" :disabled="busy" @click="setRange(24)">最近 24 小时</button>
              <button type="button" class="outline" :disabled="busy" @click="setRange(168)">最近 7 天</button>
            </div>
            <span class="sub">当前时区：{{ zoneText }}</span>
          </div>
          <div class="history-fields history-mode" role="group" aria-label="查询选项">
            <label>查询方式<select v-model="mode"><option value="raw">原始值</option><option value="aggregate">时间桶聚合</option></select></label>
            <template v-if="mode === 'aggregate'">
              <label>聚合<select v-model="aggregation"><option v-for="value in aggregationOptions" :key="value">{{ value }}</option></select></label>
              <label>时间桶（毫秒）<input v-model.number="bucketMs" type="number" min="1" required></label>
            </template>
          </div>
          <div class="history-actions">
            <div class="history-button-group" role="group" aria-label="查询与分页">
              <button type="submit" class="primary" :disabled="busy||groupBusy">{{ busy ? '查询中…' : '查询' }}</button>
              <button type="button" class="outline" :disabled="busy || groupBusy || !cursor || !matchesResult" @click="query(true)">下一页</button>
            </div>
            <div class="history-button-group" role="group" aria-label="结果工具">
              <button type="button" class="outline" :disabled="busy" @click="refreshLast">刷新</button>
              <button type="button" class="outline" :disabled="busy" @click="exportCSV">导出原始 CSV</button>
            </div>
          </div>
        </form>
        <p v-if="!selected.length || !start || !end" class="sub" role="status">{{ !selected.length ? '请先在左侧选择测点' : '请补全开始和结束时间' }}</p>
        <p v-else-if="start>=end" class="alert warning">结束时间应晚于开始时间</p>
        <p v-if="error" class="alert error" role="alert">{{ error }} <button type="button" :disabled="busy||groupBusy" @click="query()">重新查询</button><template v-if="hasResult">；下方仍显示上次成功的查询结果。</template></p>
        <p v-if="hasResult" class="sub history-meta">显示上次成功查询：{{ lastPoint }} · {{ lastQuery?.mode === 'aggregate' ? '时间桶聚合' : '原始值' }} · 时区 {{ zoneText }} · 第 {{ pageNumber }} 页<template v-if="!matchesResult">；筛选条件已改变，请重新查询</template>。<template v-if="cursor"> 还有更早数据，可用“下一页”继续。</template></p>
        <p v-else class="sub">请选择测点和时间范围后查询。</p>
        <details class="sub"><summary>查询说明</summary><p>查询包含开始时间，不包含结束时间。时间按系统配置时区输入和显示；CSV 最多导出 10000 条原始值，CSV 时间列为 UTC。历史库不可用时会显示错误。</p></details>
      </section>

      <section class="panel history-result">
        <div ref="tabElements" class="tabs" role="tablist" aria-label="历史结果视图">
          <button v-for="(item,index) in tabs" :id="tabBase+'-tab-'+item.key" :key="item.key" type="button" role="tab"
            :aria-controls="tabBase+'-panel-'+item.key" :aria-selected="tab === item.key" :tabindex="tab === item.key ? 0 : -1"
            :class="{active: tab === item.key}" @click="selectTab(item.key)" @keydown="tabKey($event,index)">{{ item.label }}</button>
        </div>

        <div class="history-content">
          <div class="history-pane" :class="{hidden: tab !== 'chart'}" role="tabpanel" :aria-labelledby="tabBase+'-tab-chart'" :id="tabBase+'-panel-chart'" tabindex="0">
            <p v-if="hasResult" class="sub">坏质量及无法安全表示的数值显示为断点；文本请查看数据表。</p>
            <p v-if="chartWarning" class="alert warning">{{ chartWarning }}</p>
            <div v-if="hasResult && resultPoints.length" class="history-legend" role="group" aria-label="显示趋势曲线">
              <button v-for="(p,index) in resultPoints" :key="p.id" type="button" class="outline" :aria-pressed="!hiddenSeries.has(p.id)"
                :aria-label="p.code+' 趋势曲线'" @click="toggleSeries(p.id)">
                <span class="legend-line" :style="{borderTopStyle:curveStyles[index % curveStyles.length],borderTopColor:chartPalette.colors[index % chartPalette.colors.length]}" aria-hidden="true"></span>{{p.code}}
              </button>
            </div>
            <div ref="chartElement" class="chart-box" aria-label="历史趋势"></div>
          </div>

          <div class="history-pane" :class="{hidden: tab !== 'table'}" role="tabpanel" :aria-labelledby="tabBase+'-tab-table'" :id="tabBase+'-panel-table'" tabindex="0">
            <div class="table-wrap history-table">
              <table>
                <thead><tr><th>时间（{{ zoneText }}）</th><th>测点</th><th>值</th><th>质量</th></tr></thead>
                <tbody>
                  <tr v-for="row in rows" :key="row.pointId + '-' + row.sample.timeMs">
                    <td>{{ formatTime(row.sample.timeMs) }}</td>
                    <td>{{ row.point?.code ?? pointLabel(row.pointId) }}{{ pointUnit(row.pointId) }}</td>
                    <td class="mono">{{ formatValue(row.sample.value, row.point?.type) }}</td>
                    <td><span :class="qualityTag(row.sample.quality)">{{ qualityText[row.sample.quality] ?? row.sample.quality }}</span></td>
                  </tr>
                  <tr v-if="!rows.length"><td colspan="4" class="empty">{{ busy ? '正在查询…' : hasResult ? '当前页没有结果' : '尚未查询' }}</td></tr>
                </tbody>
              </table>
            </div>
            <p class="sub">文本、布尔、坏质量与 int64 值按服务端原样显示，未做二次舍入。</p>
          </div>

          <div class="history-pane stats-pane" :class="{hidden: tab !== 'stats'}" role="tabpanel" :aria-labelledby="tabBase+'-tab-stats'" :id="tabBase+'-panel-stats'" tabindex="0">
            <p class="sub">仅统计当前页实际返回、质量良好且类型正确的原始样本；缺测、其他质量、无法安全表示的整数均不计入。翻页后统计随页面变化，不代表整个查询区间。数值按服务端返回原样显示，不做二次舍入；小数位取决于源精度与浏览器显示。</p>
            <p v-if="!hasResult" class="sub">请先查询。</p>
            <p v-else-if="lastQuery?.mode !== 'raw'" class="sub">聚合结果不再二次统计，以免对不同样本数量的时间桶错误加权。请切换原始值查询。</p>
            <template v-else>
              <div v-for="entry in perPointStats" :key="entry.point.id" class="stats-entry">
                <p><strong>{{ entry.point.code }}</strong>{{ entry.point.unit ? ` · 单位 ${entry.point.unit}` : '' }}：本页返回 {{ entry.stats.total }} 条 · 纳入 {{ entry.stats.included }} 条 · 排除 {{ entry.stats.excluded }} 条</p>
                <p v-if="!entry.stats.included" class="sub">当前页没有符合条件的样本。</p>
                <p v-else-if="entry.stats.kind === 'number'">最小 {{ entry.stats.min }} · 最大 {{ entry.stats.max }} · 平均约 {{ entry.stats.mean?.toPrecision(8) }} · 首值 {{ entry.stats.first }} · 末值 {{ entry.stats.last }}</p>
                <p v-else-if="entry.stats.kind === 'bool'">真 {{ entry.stats.trueCount }} 条 · 假 {{ entry.stats.falseCount }} 条</p>
                <template v-else-if="entry.stats.kind === 'text'">
                  <p>本页含 {{ entry.stats.included }} 条良好文本事件<template v-if="entry.textEvents?.total">（列出 {{ entry.textEvents.items.length }} 条<template v-if="entry.textEvents.truncated">，其余省略</template>）</template>。</p>
                  <ul v-if="entry.textEvents?.items.length" class="events"><li v-for="event in entry.textEvents.items" :key="event.timeMs">{{ formatTime(event.timeMs) }} — <code>{{ event.value }}</code></li></ul>
                </template>
                <p v-else class="sub">该类型暂不支持统计。</p>
              </div>
              <p v-if="lastQuery?.mode === 'raw' && !perPointStats.length" class="sub">查询后显示所选测点的当前页统计。</p>
            </template>
          </div>
        </div>
      </section>
    </div>
    </div>
    <div v-if="editingGroup&&group" class="history-modal-backdrop" @click.self="!groupBusy&&(editingGroup=false)"><div class="history-modal" role="dialog" aria-modal="true" aria-labelledby="history-edit-group-title"><header><h2 id="history-edit-group-title">编辑趋势组</h2><button type="button" aria-label="关闭编辑趋势组" :disabled="groupBusy" @click="editingGroup=false">×</button></header><form @submit.prevent="saveGroupEditor"><label>趋势组名称<input v-model="groupName" aria-label="趋势组名称" maxlength="40" required></label><label>描述<textarea v-model="groupDescription" aria-label="趋势组描述" maxlength="400" rows="3"></textarea></label><p v-if="groupError" class="alert error" role="alert">{{groupError}}</p><footer><button type="button" class="outline" :disabled="groupBusy" @click="editingGroup=false">取消</button><button class="primary" :disabled="groupBusy">保存</button></footer></form></div></div>
  </div>
</template>

<style scoped>
.history-workspace { flex: 1; min-height: 0; }
.history-session { flex:1;min-width:0;min-height:0; }
.history-session > .history-picker-pane { width: 300px; }
.history-empty { flex: 1; min-width: 0; position: relative; }
.history-empty .text-button { position: absolute; right: 12px; top: 10px; }
.history-empty .alert { margin: 32px 12px 0; }
.history-main { overflow: auto; }
.history-main > .panel { overflow: visible; }
.history-picker-body { flex: 1; overflow: auto; }
.pane-foot { padding: 8px 10px 10px; border-top: 1px solid var(--c-line); margin: 0; }
.history-main { min-height: 0; }
.history-query { flex: none; }
.history-query { container-type:inline-size; }
.history-query form { display:grid; gap:10px; margin-bottom:8px; }
.history-fields { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:8px 10px; }
.history-fields label { display:grid; gap:4px; min-width:0; font-size:12px; font-weight:600; color:var(--c-text-2); }
.history-fields :is(input,select) { width:100%; min-width:0; font-weight:400; }
.history-presets,.history-actions { display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:7px 12px; }
.history-button-group { display:flex; flex-wrap:wrap; align-items:center; gap:6px; min-width:0; }
.history-presets .outline { border-color:var(--c-line); padding-inline:8px; }
.history-presets .outline:hover:not(:disabled) { border-color:var(--c-primary); }
.history-mode { grid-template-columns:repeat(auto-fit,minmax(min(100%,8rem),1fr)); }
.history-mode:not(:has(label + label)) { max-width:16rem; }
.history-actions { padding-top:9px; border-top:1px solid var(--c-line-light); }
@container (max-width: 430px) {
  .history-fields:not(.history-mode) { grid-template-columns:minmax(0,1fr); }
}
.history-meta { margin-top:8px; overflow-wrap:anywhere; }
.history-result { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.history-result .tabs { flex: none; margin-bottom: 10px; }
.history-content { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.history-pane { flex: 1; min-height: 0; display: flex; flex-direction: column; gap: 8px; }
.history-pane.hidden { display: none; }
.history-legend { display:flex; gap:4px; flex-wrap:wrap; max-height:100px; overflow:auto; }
.history-legend button { min-height:30px; display:inline-flex; align-items:center; gap:5px; color:var(--c-text); }
.history-legend button[aria-pressed=false] { color:var(--c-muted); text-decoration:line-through; }
.legend-line { width:18px; border-top-width:2px; flex:none; }
.chart-box { flex: 1; min-height: 260px; width: 100%; }
.history-table { flex: 1; min-height: 0; overflow: auto; }
.stats-pane { overflow: auto; }
.stats-entry + .stats-entry { margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--c-line); }
.events { margin: 6px 0 0; padding-left: 18px; }
.history-modal-backdrop{position:fixed;inset:0;background:var(--ui-backdrop);z-index:100;display:grid;place-items:center}.history-modal{width:min(500px,calc(100vw - 32px));background:var(--c-panel);padding:16px;box-sizing:border-box;box-shadow:var(--shadow)}.history-modal header{display:flex;justify-content:space-between;align-items:center;margin-bottom:16px}.history-modal h2{margin:0;font-size:18px}.history-modal header button{border:0;background:transparent;font-size:20px}.history-modal form{display:grid;gap:14px}.history-modal label{display:grid;gap:6px}.history-modal input,.history-modal textarea{width:100%;box-sizing:border-box}.history-modal footer{display:flex;justify-content:flex-end;gap:8px}
@media (max-width: 1100px) {
  .history-session > .history-picker-pane { width: 260px; }
}
@media (max-width: 900px) {
  .history-session > .history-picker-pane { width: 100%; max-height: 280px; }
  .chart-box { min-height: 220px; }
}
</style>
