<script setup lang="ts">
import { Connection, LocationInformation, Upload, Bell, Monitor, TrendCharts, Picture, Document, DataAnalysis } from '@element-plus/icons-vue'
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
  <div class="page">
    <div v-if="state.error && !data" class="alert error" role="alert">{{ state.error }}</div>
    <div v-else-if="staleAt" class="alert warn" role="status">
      刷新失败（{{ state.error }}），当前显示 {{ formatTimeInZone(staleAt, configuredTimeZone) }} 的数据，可能已经陈旧。
    </div>
    <div v-if="warnings.length" class="alert warn" role="status">
      <span v-for="warning in warnings" :key="warning">{{ warning }}</span>
    </div>
    <div class="overview-layout">
      <div class="overview-main">
        <section class="panel overview-hero">
          <div class="panel-head page-head">
            <h1>运行概览</h1>
            <div class="page-head-actions">
              <span v-if="state.updatedAt" class="sub">上次更新时间 {{ formatTimeInZone(state.updatedAt, configuredTimeZone) }} · {{configuredTimeZone}}</span>
              <button class="outline" :disabled="state.loading" @click="refresh">{{ state.loading ? '读取中…' : '刷新' }}</button>
            </div>
          </div>
          <p class="overview-hero-desc">开发版：支持仿真、Modbus、MQTT、HTTP JSON 与隔离环境 OPC UA 只读采集。通过通道接入设备与测点，实时监测采集状态并查看历史趋势。历史写入与组态发布前请核对诊断，请勿用于生产控制。</p>
        </section>
        <section class="panel">
          <div class="panel-head"><h2>资源概览</h2></div>
          <div class="overview-stats">
            <router-link class="overview-stat" to="/connections">
              <span>采集连接</span>
              <strong>{{ metrics.known ? metrics.total : (data ? data.connections : '—') }}</strong>
              <small v-if="metrics.known">{{ connectionSummaryText(metrics) }}</small>
              <small v-else>{{ data ? '连接分类未加载' : '尚未加载' }}</small>
            </router-link>
            <router-link class="overview-stat" to="/points">
              <span>测点总数</span>
              <strong>{{ data ? data.points : '—' }}</strong>
              <small>点击进入测点管理，可批量维护与导入</small>
            </router-link>
            <router-link class="overview-stat" to="/settings/historian">
              <span>历史数据库</span>
              <strong :class="{ unavailable: historian.tone !== 'good', good: historian.tone === 'good' }">{{ historian.label }}</strong>
              <small>{{ historian.detail || '历史写入状态与 IoTDB 连接在系统管理中查看' }}</small>
            </router-link>
            <router-link class="overview-stat" to="/settings/status">
              <span>待补传历史</span>
              <strong>{{ queue.known ? (queue.queued ?? '—') + ' 条' : '未知' }}</strong>
              <small>{{ queue.known ? ((queue.bytes ?? 0) / 1048576).toFixed(1) + ' MiB' : '队列统计不可用' }} · 内存队列 {{ queue.memoryQueued ?? '—' }} / {{ queue.memoryCapacity ?? '—' }} · 队列满丢弃 {{ queue.dropped ?? '—' }} 条</small>
            </router-link>
            <router-link class="overview-stat" to="/settings/status">
              <span>采集器状态</span>
              <strong>{{ collectorText }}</strong>
              <small>采集服务运行状态，重启与日志在运行状态中查看</small>
            </router-link>
            <router-link class="overview-stat" to="/connections">
              <span>待处理连接</span>
              <strong>{{ attention.loaded ? attention.total : '—' }}</strong>
              <small>异常或状态未知的连接，正常 {{ metrics.connected ?? '—' }} 个</small>
            </router-link>
          </div>
        </section>
        <section class="panel">
          <div class="panel-head">
            <div>
              <h2>连接异常与状态未知</h2>
              <p class="sub">
                正常连接 {{ metrics.connected ?? '—' }} 个；待处理 {{ attention.loaded ? attention.total : '—' }} 个。
                <template v-if="attention.truncated">仅显示前 {{ attention.items.length }} 条，其余请在连接管理中查看。</template>
              </p>
            </div>
            <router-link class="link-button" to="/connections">连接管理</router-link>
          </div>
        <div v-if="!attention.items.length" class="empty-state">
          <DataAnalysis class="empty-symbol" aria-hidden="true" />
          <p v-if="!attention.loaded">{{ state.loading ? '正在读取连接…' : '连接状态尚未加载。' }}</p>
          <p v-else-if="state.error">连接状态读取失败，请重试。</p>
          <p v-else>当前没有异常或状态未知的连接。</p>
        </div>
        <div v-else class="table-wrap">
          <table>
            <thead><tr><th>连接</th><th>协议</th><th>状态</th><th>说明</th><th>操作</th></tr></thead>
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
            <router-link to="/connections"><Connection aria-hidden="true" />连接管理</router-link>
            <router-link to="/points"><LocationInformation aria-hidden="true" />测点管理</router-link>
            <router-link to="/points/import"><Upload aria-hidden="true" />点表导入</router-link>
            <router-link to="/alarms"><Bell aria-hidden="true" />报警管理</router-link>
            <router-link to="/realtime"><Monitor aria-hidden="true" />实时数据</router-link>
            <router-link to="/history"><TrendCharts aria-hidden="true" />历史趋势</router-link>
            <router-link to="/screens"><Picture aria-hidden="true" />画面管理</router-link>
            <router-link to="/settings/status"><Document aria-hidden="true" />运行状态与日志</router-link>
          </div>
        </section>
        <section class="panel">
          <div class="panel-head"><h2>采集器状态</h2></div>
          <p class="sub">当前状态：{{ collectorText }}。只读边界：控制写入、下发与任意脚本不在本系统范围内。</p>
        </section>
      </aside>
    </div>
  </div>
</template>
