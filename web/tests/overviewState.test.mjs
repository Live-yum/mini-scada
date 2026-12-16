import { test } from 'vitest'
import assert from 'node:assert/strict'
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
} from '../src/features/overview/overviewState'

const payload = (extra = {}) => ({
  connections: 3,
  points: 10,
  collector: 'running',
  historian: 'configured',
  historyQueued: 2,
  historyQueuedBytes: 100,
  historyDropped: 0,
  historyMemoryQueued: 1,
  historyMemoryCapacity: 100,
  historyQueueKnown: true,
  generatedAt: 1000,
  connectionSummary: {
    total: 3, enabled: 2, disabled: 1, connected: 1, connecting: 0, abnormal: 1, unknown: 0, scanned: 2, truncated: false, partial: false,
  },
  attention: { items: [{ id: 'a', name: 'A', protocol: 'mqtt', description: '', state: 'error' }], total: 1, truncated: false },
  history: { status: 'available', checkedAt: 1000 },
  warnings: [],
  ...extra,
})

test('initial state is empty and distinguishable from real zero', () => {
  const state = initialOverviewState()
  assert.equal(state.data, null)
  assert.equal(state.loading, false)
  assert.equal(OVERVIEW_POLL_MS, 15000)
  const metrics = connectionMetrics(null)
  assert.equal(metrics.total, null)
  assert.equal(metrics.known, false)
  assert.equal(queueView(null).queued, null)
})

test('latest request wins and older responses are ignored', () => {
  let state = initialOverviewState()
  state = overviewReducer(state, { type: 'request', seq: 1 })
  state = overviewReducer(state, { type: 'request', seq: 2 })
  state = overviewReducer(state, { type: 'success', seq: 1, data: payload({ connections: 1 }), now: 10 })
  assert.equal(state.data, null)
  assert.equal(state.ignored, 1)
  state = overviewReducer(state, { type: 'success', seq: 2, data: payload(), now: 11 })
  assert.equal(state.loading, false)
  assert.equal(state.data.connections, 3)
  assert.equal(state.updatedAt, 11)
  assert.equal(state.pendingSeq, 0)
})

test('a failed refresh keeps the last good payload and marks it stale', () => {
  let state = initialOverviewState()
  state = overviewReducer(state, { type: 'request', seq: 1 })
  state = overviewReducer(state, { type: 'success', seq: 1, data: payload(), now: 10 })
  state = overviewReducer(state, { type: 'request', seq: 2 })
  state = overviewReducer(state, { type: 'failure', seq: 2, error: '网络错误' })
  assert.equal(state.error, '网络错误')
  assert.equal(state.stale, true)
  assert.equal(state.data.connections, 3)
  assert.equal(state.lastSuccessAt, 10)
  // The next success clears staleness but keeps the failure history out of the way.
  state = overviewReducer(state, { type: 'request', seq: 3 })
  state = overviewReducer(state, { type: 'success', seq: 3, data: payload({ connections: 4 }), now: 20 })
  assert.equal(state.stale, false)
  assert.equal(state.error, '')
  assert.equal(state.data.connections, 4)
})

test('first refresh failure has no stale data to show', () => {
  let state = initialOverviewState()
  state = overviewReducer(state, { type: 'request', seq: 1 })
  state = overviewReducer(state, { type: 'failure', seq: 1, error: '读取失败' })
  assert.equal(state.stale, false)
  assert.equal(state.data, null)
  assert.equal(state.error, '读取失败')
})

test('connection metrics expose counts and partial aggregates', () => {
  const metrics = connectionMetrics(payload())
  assert.deepEqual(metrics, {
    known: true, total: 3, enabled: 2, connected: 1, disabled: 1, abnormal: 1, connecting: 0, unknown: 0, idle: null, partial: false,
  })
  const partial = connectionMetrics(payload({ connectionSummary: { total: 3, enabled: 2, disabled: 1, connected: 1, abnormal: 1, scanned: 2, partial: true } }))
  assert.equal(partial.partial, true)
  assert.equal(partial.unknown, null)
})

test('historian state distinguishes available/unavailable/unconfigured/unknown', () => {
  assert.deepEqual(historianState(payload()).key, 'available')
  assert.deepEqual(historianState(payload({ history: { status: 'unavailable' } })).key, 'unavailable')
  assert.deepEqual(historianState(payload({ history: { status: 'unconfigured' } })).key, 'unconfigured')
  assert.deepEqual(historianState(payload({ history: undefined })).key, 'unknown')
  assert.equal(historianState(payload({ history: { status: 'unavailable' } })).tone, 'bad')
})

test('attention stays bounded and reports truncation', () => {
  const view = attentionView(payload())
  assert.equal(view.total, 1)
  assert.equal(view.truncated, false)
  const truncated = attentionView(payload({ attention: { items: [{ id: 'x', name: 'X', protocol: 'opcua', description: '', state: 'error' }], total: 201, truncated: true } }))
  assert.equal(truncated.total, 201)
  assert.equal(truncated.truncated, true)
  assert.equal(truncated.items.length, 1)
  assert.equal(attentionView(null).loaded, false)
})

test('queue stats prefer honest unknown over fake zero', () => {
  assert.equal(queueView(payload()).queued, 2)
  const unknown = queueView(payload({ historyQueueKnown: false }))
  assert.equal(unknown.known, false)
  assert.equal(unknown.queued, null)
  assert.equal(unknown.dropped, null)
  const missing = payload()
  delete missing.historyQueueKnown
  assert.equal(queueView(missing).queued, 2)
})

test('warnings surface server degradation notices', () => {
  assert.deepEqual(overviewWarnings(payload()), [])
  assert.deepEqual(overviewWarnings(payload({ warnings: ['历史数据库不可达'] })), ['历史数据库不可达'])
  assert.deepEqual(overviewWarnings(null), [])
})
test('idle connections are shown as no collection task, not as abnormal', () => {
  const idleMetrics = connectionMetrics(payload({ connectionSummary: { total: 201, enabled: 201, disabled: 0, connected: 0, connecting: 0, abnormal: 0, unknown: 0, idle: 201, partial: false } }))
  assert.equal(idleMetrics.idle, 201)
  const text = connectionSummaryText(idleMetrics)
  assert.match(text, /无采集任务 201/)
  assert.match(text, /状态未知 0/)
  assert.doesNotMatch(text, /异常 201/)
  // unknown vs idle remain distinguishable: no worker state is not a fault.
  const unknownMetrics = connectionMetrics(payload({ connectionSummary: { total: 2, enabled: 2, disabled: 0, connected: 0, connecting: 0, abnormal: 0, unknown: 2, idle: 0, partial: false } }))
  assert.equal(unknownMetrics.idle, 0)
  assert.match(connectionSummaryText(unknownMetrics), /状态未知 2/)
  assert.doesNotMatch(connectionSummaryText(unknownMetrics), /无采集任务/)
  assert.equal(connectionSummaryText({ known: false }), '')
})

test('absent attention and an unscanned fleet do not turn into confident zeroes', () => {
  assert.deepEqual(attentionView(payload({ attention: undefined })), {
    items: [], total: null, truncated: false, loaded: false, partial: false,
  })
  const exact = attentionView(payload({ attention: { items: [], total: 0, truncated: false } }))
  assert.equal(exact.loaded, true)
  assert.equal(exact.total, 0)
  const partial = attentionView(payload({
    connectionSummary: { total: 11000, enabled: 11000, partial: true },
    attention: { items: [], total: 0, truncated: false },
  }))
  assert.equal(partial.total, 0)
  assert.equal(partial.partial, true)
})

test('a retry from stale state keeps the source error until successful replacement', () => {
  let state = overviewReducer(initialOverviewState(), {type:'request',seq:1})
  state = overviewReducer(state, {type:'success',seq:1,data:payload(),now:10})
  state = overviewReducer(state, {type:'request',seq:2})
  state = overviewReducer(state, {type:'failure',seq:2,error:'等待再次读取'})
  state = overviewReducer(state, {type:'request',seq:3})
  assert.equal(state.error, '等待再次读取')
  assert.equal(state.stale, true)
  assert.equal(state.loading, true)
  assert.equal(queueView(payload({historyQueued:undefined,historyQueuedBytes:undefined,historyDropped:undefined})).known,false)
})
