<script setup lang="ts">
import { Upload, Bell, Monitor, TrendCharts, Picture, DataAnalysis } from '@element-plus/icons-vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { request, type Overview } from '../../../shared/api/client'
import { formatTimeInZone } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'
import {
  OVERVIEW_POLL_MS,
  initialOverviewState,
  overviewReducer,
  connectionMetrics,
  connectionSummaryText,
  historianState,
  attentionView,
  queueView,
  overviewWarnings,
} from '../overviewState'

const state = ref(initialOverviewState())
const data = computed(() => state.value.data)
const metrics = computed(() => connectionMetrics(data.value))
const historian = computed(() => historianState(data.value))
const attention = computed(() => attentionView(data.value))
const queue = computed(() => queueView(data.value))
const warnings = computed(() => overviewWarnings(data.value))
const staleAt = computed(() => (state.value.stale ? state.value.lastSuccessAt : null))
const serverTime = computed(() => {
  const stamp=data.value?.generatedAt
  return typeof stamp==='number' && Number.isFinite(stamp) && stamp>0 ? stamp : null
})
const countText = (count: number | null | undefined) => typeof count==='number' && Number.isSafeInteger(count) && count>=0 ? String(count) : '—'
const queueBytes = computed(() => queue.value.bytes===null ? '磁盘占用未知' : (queue.value.bytes / 1048576).toFixed(1) + ' MiB')
const historianTone = computed(() => historian.value.key==='available' ? 'normal' : historian.value.key==='unavailable' ? 'invalid' : 'unavailable')
const collectorText = computed(() => {
  const value = data.value?.collector
  return value === 'running' ? '运行中' : value === 'stopped' ? '已停止' : '未知'
})
const stateLabels: Record<string, string> = { connected: '已连接', connecting: '连接中', reconnecting: '重连中', error: '异常', disconnected: '已断开', disabled: '未运行', unknown: '状态未知' }

let disposed = false
let seq = 0
let controller: AbortController | null = null
let timer: ReturnType<typeof setTimeout> | undefined

function stateText(item: { state: string }) {
  return stateLabels[item.state] || '未知'
}

function schedule() {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => void refresh(), OVERVIEW_POLL_MS)
}

async function refresh() {
  if (disposed) return
  const current = ++seq
  controller?.abort()
  controller = new AbortController()
  state.value = overviewReducer(state.value, { type: 'request', seq: current })
  try {
    const payload = await request<Overview>('/overview', 'GET', undefined, controller.signal)
    if (disposed) return
    state.value = overviewReducer(state.value, { type: 'success', seq: current, data: payload, now: Date.now() })
  } catch (error) {
    if (disposed) return
    if ((error as { name?: string } | null)?.name === 'AbortError') return
    const message = error instanceof Error ? error.message : '读取概览失败'
    state.value = overviewReducer(state.value, { type: 'failure', seq: current, error: message })
  } finally {
    if (!disposed && current === seq) schedule()
  }
}

onMounted(() => { void refresh() })
onUnmounted(() => {
  disposed = true
  controller?.abort()
  if (timer) clearTimeout(timer)
})
</script>

<template>
  <div class="page overview-page" :aria-busy="state.loading">
    <div v-if="state.error && !data" class="alert error" role="alert">{{ state.error }}</div>
    <div v-else-if="staleAt" class="alert warn" role="status">
      刷新失败（{{ state.error }}）。正在显示 {{ formatTimeInZone(serverTime ?? staleAt, configuredTimeZone) }} 的上一次成功数据。
    </div>
    <div v-if="warnings.length" class="alert warn" role="status">
      <ul class="overview-warnings"><li v-for="warning in warnings" :key="warning">{{ warning }}</li></ul>
    </div>
    <div class="overview-layout">
      <div class="overview-main">
        <section class="panel overview-hero">
          <div class="panel-head page-head">
            <h1>运行概览</h1>
            <div class="page-head-actions">
              <span v-if="state.updatedAt" class="sub overview-time">{{serverTime ? '数据生成于' : '上次接收'}} {{ formatTimeInZone(serverTime ?? state.updatedAt, configuredTimeZone) }} · {{configuredTimeZone}}</span>
              <button class="outline" :disabled="state.loading" @click="refresh">{{ state.loading ? '读取中…' : '刷新' }}</button>
            </div>
          </div>
          <p class="overview-hero-desc">开发版：支持仿真、Modbus、MQTT、HTTP JSON 与隔离环境 OPC UA 只读采集。通过通道接入设备与测点，实时监测采集状态并查看历史趋势。历史写入与组态发布前请核对诊断，请勿用于生产控制。</p>
        </section>
        <section class="panel overview-resources">
          <div class="panel-head"><h2>资源概览</h2></div>
          <p v-if="!data && !state.error" class="sub" role="status">正在读取资源指标…</p>
          <div class="overview-stats">
            <router-link class="overview-stat" to="/connections">
              <span>采集连接</span>
              <strong>{{ countText(metrics.total ?? data?.connections) }}</strong>
              <small v-if="metrics.known">{{ connectionSummaryText(metrics) }}</small>
              <small v-else>{{ data ? '连接分类未加载' : '尚未加载' }}</small>
            </router-link>
            <router-link class="overview-stat" to="/points">
              <span>测点总数</span>
              <strong>{{ countText(data?.points) }}</strong>
              <small>未归档测点，含停用；进入测点管理</small>
            </router-link>
            <router-link class="overview-stat" to="/settings/historian">
              <span>历史数据库</span>
              <strong class="workbench-status overview-kpi-status" :data-tone="historianTone">{{ historian.label }}</strong>
              <small>{{ historian.detail || '历史写入状态与 IoTDB 连接在系统管理中查看' }}</small>
            </router-link>
            <div class="overview-stat overview-stat-readout">
              <span>待补传历史</span>
              <strong>{{ queue.queued === null ? '未知' : queue.queued + ' 条' }}</strong>
              <small>{{ queueBytes }} · 内存队列 {{ countText(queue.memoryQueued) }} / {{ countText(queue.memoryCapacity) }} · 队列满丢弃 {{ countText(queue.dropped) }} 条</small>
            </div>
            <router-link class="overview-stat" to="/settings/status">
              <span>采集器状态</span>
              <strong>{{ collectorText }}</strong>
              <small>采集服务状态，不代表所有连接正常；查看运行状态</small>
            </router-link>
            <div class="overview-stat overview-stat-readout">
              <span>待处理连接</span>
              <strong>{{ countText(attention.total) }}</strong>
              <small>{{ attention.partial ? '仅统计已扫描连接 · ' : '' }}含连接中、重连中、异常和状态未知</small>
            </div>
          </div>
        </section>
        <section class="panel">
          <div class="panel-head">
            <div>
              <h2>连接异常与状态待核对</h2>
              <p class="sub">
                正常连接 {{ countText(metrics.connected) }} 个；待处理 {{ countText(attention.total) }} 个。
                <template v-if="attention.partial">仅统计已扫描连接。</template>
                <template v-if="attention.truncated">仅显示前 {{ attention.items.length }} 条，可从上方「采集连接」查看完整列表。</template>
              </p>
            </div>
          </div>
        <div v-if="!attention.items.length" class="empty-state">
          <DataAnalysis class="empty-symbol" aria-hidden="true" />
          <p v-if="state.error && !data">连接状态读取失败，请重试。</p>
          <p v-else-if="!attention.loaded">{{ state.loading ? '正在读取连接…' : '连接待处理统计不可用。' }}</p>
          <p v-else-if="attention.partial">已扫描的连接中没有待处理项；全量状态未知。</p>
          <p v-else>当前没有待处理连接。</p>
        </div>
        <div v-else class="table-wrap" role="region" aria-label="待处理连接列表" tabindex="0">
          <table>
            <thead><tr><th scope="col">连接</th><th scope="col">协议</th><th scope="col">状态</th><th scope="col">说明</th><th scope="col">操作</th></tr></thead>
            <tbody>
              <tr v-for="item in attention.items" :key="item.id">
                <td>{{ item.name }}</td>
                <td>{{ item.protocol }}</td>
                <td><span class="tag" :class="{ bad: item.state === 'error' || item.state === 'disconnected', warn: item.state !== 'error' && item.state !== 'disconnected' }">{{ stateText(item) }}</span></td>
                <td class="sub">{{ item.description || '—' }}</td>
                <td><router-link class="text-button" :to="'/connections/' + item.id">查看详情</router-link></td>
              </tr>
            </tbody>
          </table>
        </div>
        </section>
      </div>
      <aside class="overview-side">
        <section class="panel">
          <div class="panel-head"><h2>应用入口</h2></div>
          <div class="overview-apps">
            <router-link to="/points/import"><Upload aria-hidden="true" />点表导入</router-link>
            <router-link to="/alarms"><Bell aria-hidden="true" />报警管理</router-link>
            <router-link to="/realtime"><Monitor aria-hidden="true" />实时数据</router-link>
            <router-link to="/history"><TrendCharts aria-hidden="true" />历史趋势</router-link>
            <router-link to="/screens"><Picture aria-hidden="true" />画面管理</router-link>
          </div>
        </section>
        <section class="panel">
          <div class="panel-head"><h2>使用边界</h2></div>
          <p class="sub">仅用于只读监测，不支持控制写入、下发或执行任意脚本。</p>
        </section>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.overview-page,.overview-main,.overview-side { min-inline-size: 0; }
.overview-warnings { margin: 0; padding-inline-start: 1.3em; }
.overview-time,.overview-resources strong { font-variant-numeric: tabular-nums; }
.overview-layout .overview-stat { align-content:start; min-inline-size:0; min-block-size:104px; grid-template-columns:minmax(0,1fr); gap:4px; }
.overview-layout .overview-stat strong { font-size:clamp(19px,2vw,28px); overflow-wrap:anywhere; white-space:normal; }
.overview-layout .overview-stat .overview-kpi-status { justify-self:start; font-size:13px; color:var(--status-ink); }
.overview-layout .overview-stat small { color:var(--c-text-2); }
.overview-layout .overview-stat-readout:hover { background: var(--c-panel); border-color: var(--c-line-light); }
@media (prefers-reduced-motion: reduce) { .overview-stat { transition:none; } }
</style>
