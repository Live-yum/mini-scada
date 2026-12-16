import type { Overview } from '../../shared/api/client'

export const OVERVIEW_POLL_MS = 15000

export interface OverviewViewState {
  data: Overview | null
  loading: boolean
  error: string
  stale: boolean
  updatedAt: number | null
  lastSuccessAt: number | null
  pendingSeq: number
  appliedSeq: number
  ignored: number
}

export type OverviewAction =
  | { type: 'request'; seq: number }
  | { type: 'success'; seq: number; data: Overview; now: number }
  | { type: 'failure'; seq: number; error: string }
  | { type: 'reset' }

export interface ConnectionMetrics {
  known: boolean
  total: number | null
  enabled: number | null
  connected: number | null
  disabled: number | null
  abnormal: number | null
  connecting: number | null
  unknown: number | null
  idle: number | null
  partial: boolean
}

export interface HistorianState { key: string; label: string; tone: 'good' | 'warn' | 'bad'; detail: string }

export interface AttentionItem { id: string; name: string; protocol: string; description: string; state: string }
export interface AttentionView { items: AttentionItem[]; total: number | null; truncated: boolean; loaded: boolean; partial: boolean }

export interface QueueView { known: boolean; queued: number | null; bytes: number | null; dropped: number | null; memoryQueued: number | null; memoryCapacity: number | null }

export function initialOverviewState(): OverviewViewState {
  return {
    data: null,
    loading: false,
    error: '',
    stale: false,
    updatedAt: null,
    lastSuccessAt: null,
    pendingSeq: 0,
    appliedSeq: 0,
    ignored: 0,
  }
}

// overviewReducer 在刷新失败时保留最后一次成功的载荷，并拒绝乱序响应：
// 只有最新的请求才能更新视图状态。
export function overviewReducer(state: OverviewViewState, action: OverviewAction): OverviewViewState {
  switch (action.type) {
    case 'request':
      return { ...state, loading: true, error: state.stale ? state.error : '', pendingSeq: action.seq }
    case 'success': {
      if (action.seq !== state.pendingSeq) {
        return { ...state, ignored: state.ignored + 1 }
      }
      return {
        ...state,
        loading: false,
        error: '',
        stale: false,
        data: action.data,
        updatedAt: action.now,
        lastSuccessAt: action.now,
        pendingSeq: 0,
        appliedSeq: action.seq,
      }
    }
    case 'failure': {
      if (action.seq !== state.pendingSeq) {
        return { ...state, ignored: state.ignored + 1 }
      }
      return {
        ...state,
        loading: false,
        error: action.error,
        stale: state.data !== null,
        pendingSeq: 0,
      }
    }
    case 'reset':
      return initialOverviewState()
    default:
      return state
  }
}

// connectionMetrics 把“未加载”（null）与真实的零区分开，并在服务端只扫描了有界
// 前缀时标记部分聚合。
export function connectionMetrics(data: Overview | null): ConnectionMetrics {
  const summary = data && data.connectionSummary
  if (!summary) {
    return {
      known: false,
      total: data && Number.isFinite(data.connections) ? data.connections : null,
      enabled: null,
      connected: null,
      disabled: null,
      abnormal: null,
      connecting: null,
      unknown: null,
      idle: null,
      partial: false,
    }
  }
  const value = (key: 'total' | 'enabled' | 'connected' | 'disabled' | 'abnormal' | 'connecting' | 'unknown' | 'idle'): number | null => {
    const raw = summary[key]
    return Number.isFinite(raw) ? raw as number : null
  }
  return {
    known: true,
    total: value('total'),
    enabled: value('enabled'),
    connected: value('connected'),
    disabled: value('disabled'),
    abnormal: value('abnormal'),
    connecting: value('connecting'),
    unknown: value('unknown'),
    idle: value('idle'),
    partial: Boolean(summary.partial || summary.truncated),
  }
}

export function historianState(data: Overview | null): HistorianState {
  const status = (data && data.history && data.history.status) || 'unknown'
  switch (status) {
    case 'available':
      return { key: 'available', label: '已配置（可用）', tone: 'good', detail: '' }
    case 'unavailable':
      return { key: 'unavailable', label: '不可用', tone: 'bad', detail: '历史写入会积压在队列' }
    case 'unconfigured':
      return { key: 'unconfigured', label: '未配置', tone: 'warn', detail: '仅实时数据可用' }
    default:
      return { key: 'unknown', label: '状态未知', tone: 'warn', detail: '依赖探测未完成或繁忙' }
  }
}

export function attentionView(data: Overview | null): AttentionView {
  const attention = data?.attention
  const items: AttentionItem[] = Array.isArray(attention?.items) ? attention.items : []
  const raw = attention?.total
  const total = typeof raw === 'number' && Number.isSafeInteger(raw) && raw >= items.length ? raw : null
  return {
    items,
    total,
    truncated: Boolean(attention?.truncated || (total !== null && total > items.length)),
    loaded: Array.isArray(attention?.items) && total !== null,
    partial: connectionMetrics(data).partial,
  }
}

export function queueView(data: Overview | null): QueueView {
  const known = Boolean(data && data.historyQueueKnown !== false && [data.historyQueued,data.historyQueuedBytes,data.historyDropped].some(Number.isFinite))
  if (!data) {
    return { known: false, queued: null, bytes: null, dropped: null, memoryQueued: null, memoryCapacity: null }
  }
  return {
    known,
    queued: known && Number.isFinite(data.historyQueued) ? data.historyQueued : null,
    bytes: known && Number.isFinite(data.historyQueuedBytes) ? data.historyQueuedBytes : null,
    dropped: known && Number.isFinite(data.historyDropped) ? data.historyDropped : null,
    memoryQueued: Number.isFinite(data.historyMemoryQueued) ? data.historyMemoryQueued : null,
    memoryCapacity: Number.isFinite(data.historyMemoryCapacity) ? data.historyMemoryCapacity : null,
  }
}

export function overviewWarnings(data: Overview | null): string[] {
  return data && Array.isArray(data.warnings) ? data.warnings : []
}

// connectionSummaryText 渲染仪表盘上的紧凑连接分类。空闲（启用但无采集工作，例如没有测点）
// 显示为“无采集任务”，而不是隐藏或误报为异常：就绪检查把同样的连接视为无信号，两处一致。
export function connectionSummaryText(metrics: ConnectionMetrics): string {
  if (!metrics || !metrics.known) return ''
  const parts = ['已连接 ' + (metrics.connected ?? '—'), '未运行 ' + (metrics.disabled ?? '—'), '异常 ' + (metrics.abnormal ?? '—'), '连接或重连中 ' + (metrics.connecting ?? '—'), '状态未知 ' + (metrics.unknown ?? '—')]
  if (Number.isFinite(metrics.idle) && (metrics.idle as number) > 0) parts.push('无采集任务 ' + metrics.idle)
  if (metrics.partial) parts.push('部分统计')
  return parts.join(' · ')
}
