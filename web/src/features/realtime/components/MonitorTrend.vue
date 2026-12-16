<script setup lang="ts">
import {computed, onBeforeUnmount, ref, shallowRef, watch} from 'vue'
import * as echarts from 'echarts/core'
import { chartPalette } from '../../../shared/presentation/chartPalette'
import {LineChart} from 'echarts/charts'
import {AxisPointerComponent, DataZoomComponent, GridComponent, TooltipComponent} from 'echarts/components'
import {CanvasRenderer} from 'echarts/renderers'
import {request, type Point, type Sample} from '../../../shared/api/client'
import {chartSeries, historyQueryPayload, normalizeHistoryResponse, type HistoryQuery, type HistorySample} from '../../history/historyQuery'
import {crosshair, inspectionHTML, inspectionSeries} from '../../history/historyInspection'
import {formatAxisInZone, formatInZone} from '../../../shared/time/time'
import {configuredTimeZone} from '../../../shared/time/timeZone'

echarts.use([AxisPointerComponent, LineChart, DataZoomComponent, GridComponent, TooltipComponent, CanvasRenderer])

const props = defineProps<{ point: Point; minutes: number; range: {start:number;end:number}; live: boolean; asTable: boolean; sample?: Sample }>()
const emit = defineEmits<{ close: []; range: [minutes: number] }>()
const ranges = [{label: '15 分钟', minutes: 15}, {label: '1 小时', minutes: 60}, {label: '24 小时', minutes: 1440}]
const samples = shallowRef<HistorySample[]>([])
const bounds = ref<{start: number; end: number} | null>(null)
const chartHost = ref<HTMLElement | null>(null)
const busy = ref(false)
const error = ref('')
const hasMore = ref(false)
const loaded = ref(false)
const series = computed(() => chartSeries(samples.value, 'raw', 0, props.point.type))
const plotCount = computed(() => series.value.data.filter(row => row[1] !== null).length)
const tableRows = computed(() => samples.value.slice().reverse())
const canExport = computed(() => samples.value.length > 0 && !busy.value)
const qualityText: Record<string, string> = { good: '正常', bad: '无效', uncertain: '不确定', stale: '过期', unknown: '未知' }

let pending: AbortController | undefined
let chart: echarts.ECharts | undefined
let observer: ResizeObserver | undefined
let boundHost: HTMLElement | null = null

function disposeChart() {
  observer?.disconnect()
  observer = undefined
  chart?.dispose()
  chart = undefined
  boundHost = null
}

function appendLive(sample?: Sample) {
  if (!props.live) return
  const now = Date.now(), start = now - props.minutes * 60_000
  bounds.value = {start, end: now}
  loaded.value = true
  if (sample?.pointId !== props.point.id || !sample.receivedTime) {
    samples.value = []
    hasMore.value = false
    return
  }
  const timeMs = Date.parse(sample.receivedTime)
  const rows = samples.value.filter(row => row.timeMs >= start)
  const last = rows.at(-1)
  if (timeMs >= start && timeMs <= now && (!last || timeMs >= last.timeMs)) {
    if (last?.timeMs === timeMs) rows.pop()
    rows.push({timeMs, value: sample.value, quality: sample.quality})
  }
  if (rows.length > 1000) { rows.shift(); hasMore.value = true }
  samples.value = rows
}

async function load() {
  pending?.abort()
  pending = undefined
  if (props.live) {
    error.value = ''; busy.value = false
    appendLive(props.sample)
    return
  }
  const controller = new AbortController()
  pending = controller
  const timeout = setTimeout(() => controller.abort(), 15_000)
  busy.value = true
  loaded.value = false
  error.value = ''
  samples.value = []
  hasMore.value = false
  bounds.value = null
  const {id, type} = props.point
  const {start, end} = props.range
  const query: HistoryQuery = {
    pointIds: [id], start: new Date(start).toISOString(), end: new Date(end).toISOString(),
    mode: 'raw', aggregation: 'avg', bucketMs: 60000, limit: 1000, timeZone: configuredTimeZone.value,
  }
  try {
    const data = await request<unknown>('/values/history', 'POST', {...historyQueryPayload(query), cursor: ''}, controller.signal)
    if (pending !== controller) return
    if (controller.signal.aborted) throw Error('历史查询超时')
    const result = normalizeHistoryResponse(data, query, {[id]: type})
    samples.value = result.items.find(item => item.pointId === id)?.samples ?? []
    hasMore.value = !!result.nextCursor
    bounds.value = {start, end}
    loaded.value = true
  } catch (e) {
    if (pending === controller) error.value = controller.signal.aborted ? '历史查询超时' : e instanceof Error ? e.message : '历史查询失败'
  } finally {
    clearTimeout(timeout)
    if (pending === controller) {
      pending = undefined
      busy.value = false
    }
  }
}

function setRange(next: number) {
  emit('range', next)
}

const displayTime = (ms: number) => formatInZone(ms, configuredTimeZone.value)
const inspected = computed(() => new Map([[props.point.id, inspectionSeries(props.point.code, props.point.unit, samples.value)]]))
function render() {
  if (boundHost !== chartHost.value) disposeChart()
  if (!chartHost.value || !bounds.value || !plotCount.value) return
  if (!chart) {
    boundHost = chartHost.value
    chart = echarts.init(boundHost)
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(() => chart?.resize())
      observer.observe(boundHost)
    }
  }
  const data = series.value.data
  // A valid sample between quality gaps has no line segment. Keep it visible
  // without inventing an interpolation across the unavailable samples.
  const showSymbol = plotCount.value <= 80 || data.some((row, index) =>
    row[1] !== null && (data[index - 1]?.[1] ?? null) === null && (data[index + 1]?.[1] ?? null) === null,
  )
  const common = { left: 55, right: 40, top: 16, bottom: 68 }
  const palette = chartPalette.value
  chart.setOption({
    animation: false,
    grid: common,
    tooltip: {
      ...palette.tooltip,
      trigger: 'axis', renderMode: 'html',
      axisPointer: crosshair(palette.tooltip.textStyle.color, palette.tooltip.backgroundColor, palette.tooltip.textStyle.color),
      formatter: (raw: unknown) => inspectionHTML(raw, inspected.value, displayTime, quality => qualityText[quality] || qualityText.unknown),
    },
    xAxis: {...palette.axis, type: 'time', min: bounds.value.start, max: bounds.value.end, axisLabel: {...palette.axis.axisLabel, formatter: (ms: number) => formatAxisInZone(ms, configuredTimeZone.value), hideOverlap: true}},
    yAxis: {...palette.axis, type: 'value', scale: true},
    dataZoom: [{type: 'inside', zoomOnMouseWheel: 'ctrl'}, {...palette.slider, type: 'slider', height: 30, bottom: 12, labelFormatter: (ms: number) => formatAxisInZone(ms, configuredTimeZone.value)}],
    series: [{id: props.point.id, type: 'line', data, color: palette.primary, step: props.point.type === 'bool' ? 'end' : false, showSymbol, symbolSize: 5, connectNulls: false}],
  })
}
function resetZoom() { chart?.dispatchAction({type: 'dataZoom', start: 0, end: 100}) }

function exportSamples() {
  if (!canExport.value) return
  // 文本列禁止电子表格将测点名称或样本解释为公式。
  const cell = (value: unknown) => {
    const text = String(value ?? '')
    const prefix = typeof value === 'string' && /^\s*[=+@-]/.test(text) ? "'" : ''
    return `"${prefix}${text.replaceAll('"', '""')}"`
  }
  const rows = samples.value.map(item => [props.point.code, new Date(item.timeMs).toISOString(), item.value, props.point.unit, item.quality].map(cell).join(','))
  const file = new Blob(['\ufeff测点,时间(UTC),值,单位,质量\r\n', rows.join('\r\n')], {type: 'text/csv;charset=utf-8'})
  const link = document.createElement('a'), url = URL.createObjectURL(file)
  try { link.href = url; link.download = props.live ? 'realtime.csv' : 'history.csv'; link.click() }
  finally { setTimeout(() => URL.revokeObjectURL(url), 1000) }
}
defineExpose({load, canExport, exportSamples})
watch(() => props.live, () => { samples.value = []; hasMore.value = false; loaded.value = false; disposeChart() })
watch([() => props.live, () => props.live ? props.minutes : props.range], () => void load(), {immediate: true})
watch(() => props.sample, appendLive)
watch([chartHost, bounds, series, configuredTimeZone, chartPalette], render, {flush: 'post'})
onBeforeUnmount(() => { pending?.abort(); pending = undefined; disposeChart() })
</script>

<template>
  <section class="panel monitor-trend" :aria-label="live ? '测点实时趋势' : '测点历史趋势'">
    <div class="trend-bar">
      <div class="trend-title">
        <strong>{{ point.code }}</strong>
        <span class="sub">{{ live ? '实时趋势 · 本次选择后' : '历史趋势' }}<span v-if="point.unit"> · {{ point.unit }}</span></span>
      </div>
      <div class="trend-actions">
        <button v-for="range in ranges" :key="range.minutes" type="button" class="outline" :aria-pressed="(live ? minutes : (props.range.end - props.range.start) / 60000) === range.minutes" @click="setRange(range.minutes)">{{ range.label }}</button>
        <button v-if="plotCount && !asTable" type="button" class="text-button" @click="resetZoom">重置缩放</button>
        <button type="button" class="text-button" aria-label="关闭趋势" @click="emit('close')">×</button>
      </div>
    </div>
    <p v-if="error" class="alert error" role="alert">{{ error }} <button type="button" class="outline" :disabled="busy" @click="load()">重试查询</button></p>
    <p v-else-if="busy" class="empty" role="status">读取历史数据…</p>
    <p v-else-if="loaded && !samples.length" class="empty">{{live ? '该时段暂无实时样本' : '该时段没有历史数据'}}</p>
    <div v-else-if="asTable || point.type === 'text'" class="trend-text table-wrap">
      <table><thead><tr><th>时间</th><th>值</th><th>质量</th></tr></thead>
        <tbody><tr v-for="item in tableRows" :key="item.timeMs"><td>{{ displayTime(item.timeMs) }}</td><td>{{ item.value ?? '—' }}</td><td>{{ qualityText[item.quality] || '未知' }}</td></tr></tbody></table>
    </div>
    <div v-else-if="plotCount" ref="chartHost" class="trend-canvas" role="img" :aria-label="point.code + (live ? ' 实时曲线' : ' 历史曲线')"></div>
    <p v-else-if="loaded" class="empty">该时段没有可绘制的值</p>
    <p v-if="loaded && (hasMore || series.precisionLost)" class="sub trend-foot">
      <span v-if="hasMore">{{live ? '实时趋势仅保留最近 1000 条样本。' : '仅显示返回的首批样本；完整分页请到趋势分析。'}}</span>
      <span v-if="series.precisionLost">超出安全精度的整数保留为断点。 </span>
    </p>
  </section>
</template>

<style scoped>
.monitor-trend { padding: 0; flex: 1; min-height: 0; border: 0; display: flex; flex-direction: column; overflow: auto; }
.trend-bar { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; padding: 8px 12px; border-bottom: 1px solid var(--c-line); }
.trend-title,.trend-actions { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.trend-title strong { overflow-wrap: anywhere; }
.trend-actions button { min-height: 27px; }
.trend-actions button[aria-pressed=true] { color: var(--c-primary); border-color: var(--c-primary); }
.trend-canvas { width: 100%; flex: 1; min-height: 145px; }
.trend-text { flex: 1; min-height: 100px; border: 0; overflow-wrap: anywhere; }
.trend-foot,.monitor-trend > .alert { margin: 8px 12px; }
</style>
