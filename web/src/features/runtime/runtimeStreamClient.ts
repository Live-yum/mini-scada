// 运行画面（已发布画面）的 WebSocket 客户端。
//
// 后端路由为 /api/v1/runtime/:slug/stream：认证与管理会话或受限画面令牌一致，绑定集合由
// 已发布版本确定，服务端不接受订阅命令。本模块只负责传输与协议状态机，页面据此继续渲染，
// 并在传输不可用时展示可见的降级模式。
//
// 协议契约（internal/transport/runtime_stream.go）：
//   {op:"snapshot", samples:[...], streamId, seq, watermark, version}
//   {op:"delta", samples:[...], seq, watermark}
//   {op:"heartbeat", seq, watermark, time}
//   {op:"pong", requestId, seq, watermark}
//   {op:"error", code:"UNSUPPORTED", requestId}
//   {op:"version-changed", code:"SCENE_CHANGED", version}
// 关闭码 4001 表示已发布版本变化；seq 缺口说明增量基线未知，唯一安全的恢复方式是重新拉快照。
//
// 本模块不发起 HTTP：页面负责有界 HTTP 轮询兜底，只通过注入的 probe（一次有界 GET）在重试前
// 判断套接字关闭原因（401/403 会话被撤销，409 画面被重新发布）。

import {bridgeConfirm,bridgeWireURL,bridgeWireOpen,bridgeWireStart,bridgeWireParsed,type WireRow} from '../../local-diagnostics/cohortBridge'
import { RUNTIME_COMPACT_ENCODING, RUNTIME_INDEXED_ENCODING, type RuntimeSampleEncoding } from '../../shared/realtime/realtimeQuality'

export const RUNTIME_STREAM_BACKOFF_MS: readonly number[] = Object.freeze([1000, 2000, 5000, 10000, 15000])
export const RUNTIME_STREAM_PING_MS = 10000
export const RUNTIME_STREAM_RESYNC_MS = 30000
export const RUNTIME_STREAM_STALE_MS = 22000
export const RUNTIME_STREAM_SNAPSHOT_MS = 12000
export const RUNTIME_STREAM_WATCHDOG_MS = 3000
export const RUNTIME_STREAM_DEGRADE_AFTER = 3

export interface RuntimeStreamDetail {
  reason?: string
  retryInMs?: number
  attempt?: number
  version?: string
  status?: number
}

export interface RuntimeStreamSamplesMeta {
  kind: 'snapshot' | 'delta'
  seq: number
  watermark: number
  streamId: string
  sampleEncoding?:RuntimeSampleEncoding
}

export interface RuntimeStreamClientOptions {
  slug: string
  location?: { protocol?: string; host?: string }
  WebSocket?: unknown
  acceptCompactSamples?:boolean
  acceptIndexedSamples?:boolean
  setTimeout?: (fn: () => void, ms: number) => unknown
  clearTimeout?: (id: unknown) => void
  now?: () => number
  backoff?: readonly number[]
  pingMs?: number
  resyncMs?: number
  staleMs?: number
  snapshotMs?: number
  watchdogMs?: number
  degradeAfter?: number
  probe?: (version: string) => Promise<{ status?: number }> | { status?: number }
  onState?: (state: string, detail: RuntimeStreamDetail) => void
  onSamples?: (samples: unknown[], meta: RuntimeStreamSamplesMeta) => void
  onInvalid?: (reason: string) => void
  onVersionChanged?: (detail: RuntimeStreamDetail) => void
  onUnauthorized?: (detail: RuntimeStreamDetail) => void
}

export interface RuntimeStreamClient {
  start(version?: string): void
  stop(): void
  resync(): void
  getState(): string
  getSeq(): number
  getWatermark(): number
}

// 定时器句柄由注入的 setTimeout 决定，客户端只透传。
type TimerHandle = unknown

// 最小 WebSocket 形状：只连接、发送与关闭；事件处理器由客户端写入，不在此读取。
interface StreamSocket {
  onopen: unknown
  onmessage: unknown
  onerror: unknown
  onclose: unknown
  send(data: string): void
  close(): void
}

// 旧声明保持 WebSocket 选项为 unknown（调用方从全局环境取值）；仅在 new 之前断言为构造器。
type StreamSocketConstructor = new (url: string) => StreamSocket

// 服务端帧属于未信任输入：先按 unknown 解析，再逐字段做类型守卫。
interface StreamMessage {
  op?: unknown
  samples?: unknown
  sampleEncoding?:unknown
  seq?: unknown
  watermark?: unknown
  streamId?: string
  version?: string
  code?: unknown
  requestId?: unknown
}

function safeInteger(value: unknown): value is number {
  return Number.isSafeInteger(value)
}

function validDataWatermark(value: unknown): boolean {
  // Keep accepting frames from legacy sources that omit the watermark, but
  // never let an explicitly malformed value renew liveness or advance seq.
  return value === undefined || (safeInteger(value) && value >= 0)
}

function validDataVersion(value: unknown): value is string | undefined {
  return value === undefined || (typeof value === 'string' && /^[0-9a-f]{32}$/.test(value))
}

// 输入无法组成合法的同源流地址时返回空串；调用方必须视为“推送不可用”并降级。
export function runtimeStreamURL(location: { protocol?: string; host?: string } | undefined, slug: string, version: string, compact=false,indexed=false): string {
  if (!location || typeof location.host !== 'string' || !location.host) return ''
  if (typeof slug !== 'string' || !/^[a-z0-9][a-z0-9-]{0,79}$/.test(slug)) return ''
  if (typeof version !== 'string' || !/^[0-9a-f]{32}$/.test(version)) return ''
  const scheme = location.protocol === 'https:' ? 'wss' : 'ws'
  return scheme + '://' + location.host + '/api/v1/runtime/' + encodeURIComponent(slug) + '/stream?version=' + version + (indexed?'&samples='+RUNTIME_INDEXED_ENCODING:compact?'&samples='+RUNTIME_COMPACT_ENCODING:'')
}

export function createRuntimeStreamClient(options: RuntimeStreamClientOptions): RuntimeStreamClient {
  const {
    slug = '',
    acceptCompactSamples=false,
    acceptIndexedSamples=false,
    location = typeof globalThis === 'object' ? globalThis.location : undefined,
    WebSocket: WebSocketImpl = typeof globalThis === 'object' ? globalThis.WebSocket : undefined,
    setTimeout: schedule = typeof globalThis === 'object' ? globalThis.setTimeout : undefined,
    clearTimeout: unschedule = typeof globalThis === 'object' ? (globalThis.clearTimeout as ((id: unknown) => void) | undefined) : undefined,
    now = () => Date.now(),
    backoff = RUNTIME_STREAM_BACKOFF_MS,
    pingMs = RUNTIME_STREAM_PING_MS,
    resyncMs = RUNTIME_STREAM_RESYNC_MS,
    staleMs = RUNTIME_STREAM_STALE_MS,
    snapshotMs = RUNTIME_STREAM_SNAPSHOT_MS,
    watchdogMs = RUNTIME_STREAM_WATCHDOG_MS,
    degradeAfter = RUNTIME_STREAM_DEGRADE_AFTER,
    probe,
    onState = () => {},
    onSamples = () => {},
    onInvalid = () => {},
    onVersionChanged = () => {},
    onUnauthorized = () => {},
  } = options

  const timers = new Set<TimerHandle>()
  let socket: StreamSocket | null = null
  let state = 'idle'
  let version = ''
  let session = 0
  let stopped = true
  let terminal = false
  let everLive = false
  let attempt = 0
  let connectFailures = 0
  let lastSeq = 0
  let streamId = ''
  let activeEncoding:RuntimeSampleEncoding|undefined
  let watermark = 0
  let lastMessageAt = 0
  let pingSeq = 0
  let resyncSeq = 0
  let retryTimer: TimerHandle, watchdogTimer: TimerHandle, pingTimer: TimerHandle, resyncTimer: TimerHandle, snapshotTimer: TimerHandle

  function later(fn: () => void, ms: number): TimerHandle {
    if (typeof schedule !== 'function') return undefined
    const id = schedule(() => {
      timers.delete(id)
      fn()
    }, ms)
    timers.add(id)
    return id
  }

  function cancel(id: TimerHandle): void {
    if (id === undefined || id === null) return
    timers.delete(id)
    if (typeof unschedule === 'function') unschedule(id)
  }

  function cancelSocketTimers(): void {
    cancel(watchdogTimer); watchdogTimer = undefined
    cancel(pingTimer); pingTimer = undefined
    cancel(resyncTimer); resyncTimer = undefined
    cancel(snapshotTimer); snapshotTimer = undefined
  }

  function cancelRetry(): void {
    cancel(retryTimer); retryTimer = undefined
  }

  function clearTimers(): void {
    for (const id of timers) {
      if (typeof unschedule === 'function') { try { unschedule(id) } catch { /* 已执行 */ } }
    }
    timers.clear()
    retryTimer = watchdogTimer = pingTimer = resyncTimer = snapshotTimer = undefined
  }

  function setState(next: string, detail: RuntimeStreamDetail = {}): void {
    state = next
    onState(next, detail)
  }

  function closeSocket(): void {
    const ws = socket
    socket = null
    if (!ws) return
    try {
      ws.onopen = ws.onmessage = ws.onerror = ws.onclose = null
    } catch { /* 测试假对象可能不可写 */ }
    try { ws.close() } catch { /* 已关闭 */ }
  }

  function emitInvalid(reason: string): void {
    onInvalid(reason)
  }

  function stopWithTerminal(next: string, reason: string): void {
    terminal = true
    cancelRetry()
    cancelSocketTimers()
    closeSocket()
    setState(next, { reason })
  }

  function sendCommand(command: { op: string; requestId: string }): void {
    const ws = socket
    if (!ws) return
    try {
      ws.send(JSON.stringify(command))
    } catch {
      retire('实时推送发送失败')
    }
  }

  function scheduleRetry(reason: string): void {
    if (stopped || terminal) return
    if (!everLive && connectFailures >= degradeAfter) {
      const delay = backoff[backoff.length - 1]
      setState('degraded', { reason, attempt, retryInMs: delay })
      retryTimer = later(() => { retryTimer = undefined; openSocket() }, delay)
      return
    }
    const delay = backoff[Math.min(Math.max(attempt - 1, 0), backoff.length - 1)]
    setState('retrying', { reason, attempt, retryInMs: delay })
    retryTimer = later(() => { retryTimer = undefined; openSocket() }, delay)
  }

  // retire 在协议/存活失败后丢弃当前套接字：立即标记数值陈旧，再按退避重连。
  function retire(reason: string): void {
    if (stopped || terminal) return
    emitInvalid(reason)
    closeSocket()
    cancelSocketTimers()
    attempt++
    if (!everLive) connectFailures++
    scheduleRetry(reason)
  }

  function protocolError(reason: string): void {
    retire(reason)
  }

  function startWatchdog(): void {
    cancel(watchdogTimer)
    const tick = (): void => {
      if (!socket || stopped || terminal) return
      if (now() - lastMessageAt > staleMs) {
        retire('实时数据已陈旧，正在重新连接')
        return
      }
      watchdogTimer = later(tick, watchdogMs)
    }
    watchdogTimer = later(tick, watchdogMs)
  }

  function startPing(): void {
    cancel(pingTimer)
    const tick = (): void => {
      if (!socket || stopped || terminal) return
      sendCommand({ op: 'ping', requestId: 'runtime-' + (++pingSeq) })
      pingTimer = later(tick, pingMs)
    }
    pingTimer = later(tick, pingMs)
  }

  function startResync(): void {
    cancel(resyncTimer)
    const tick = (): void => {
      if (!socket || stopped || terminal) return
      // 周期性权威快照用于校正本地状态：服务端现在会在快照与增量中直接下发
      // quality=unknown 的条目（删除/禁用/未上报的测点），同时快照也能修复
      // 错过的质量变化与本地漂移。
      sendCommand({ op: 'resync', requestId: 'runtime-resync-' + (++resyncSeq) })
      resyncTimer = later(tick, resyncMs)
    }
    resyncTimer = later(tick, resyncMs)
  }

  function openSocket(): void {
    if (stopped || terminal) return
    const baseURL=runtimeStreamURL(location,slug,version,acceptCompactSamples,acceptIndexedSamples)
    const url=baseURL?bridgeWireURL(baseURL):baseURL
    if (!url) {
      terminal = true
      setState('degraded', { reason: '当前环境无法建立实时推送连接' })
      return
    }
    if (typeof WebSocketImpl !== 'function') {
      terminal = true
      setState('degraded', { reason: '当前浏览器不支持 WebSocket' })
      return
    }
    let ws: StreamSocket
    try {
      ws = new (WebSocketImpl as StreamSocketConstructor)(url)
    } catch {
      attempt++
      if (!everLive) connectFailures++
      emitInvalid('实时推送连接创建失败')
      scheduleRetry('实时推送连接创建失败')
      return
    }
    const wireSocket=bridgeWireOpen()
    socket = ws
    lastSeq = 0
    streamId = ''
    activeEncoding=undefined
    watermark = 0
    lastMessageAt = now()
    const current = session
    ws.onopen = () => {
      if (socket !== ws || current !== session || stopped || terminal) return
      lastMessageAt = now()
      startWatchdog()
      startPing()
      startResync()
    }
    ws.onmessage = (event: { data?: unknown }) => {
      if (socket !== ws || current !== session || stopped || terminal) return
      handleMessage(event?.data,bridgeWireStart(wireSocket,event?.data))
    }
    ws.onerror = () => {}
    ws.onclose = (event: { code?: unknown }) => {
      if (socket !== ws || current !== session || stopped || terminal) return
      handleClose(event)
    }
    snapshotTimer = later(() => {
      if (socket !== ws || stopped || terminal) return
      if (state === 'live') return
      retire('实时推送连接超时')
    }, snapshotMs)
  }

  function validEncoding(encoding:unknown):encoding is RuntimeSampleEncoding|undefined{
    return encoding===undefined||(acceptCompactSamples&&encoding===RUNTIME_COMPACT_ENCODING)||(acceptIndexedSamples&&encoding===RUNTIME_INDEXED_ENCODING)
  }
  function applySnapshot(message: StreamMessage): void {
    if (!Array.isArray(message.samples) || !validEncoding(message.sampleEncoding) || !safeInteger(message.seq) || message.seq < 1 ||
        typeof message.streamId !== 'string' || !message.streamId ||
        !validDataWatermark(message.watermark) || !validDataVersion(message.version)) {
      protocolError('实时快照格式无效')
      return
    }
    if (streamId && (message.streamId !== streamId || message.seq <= lastSeq || message.sampleEncoding!==activeEncoding)) {
      protocolError('实时快照与当前推送流不一致')
      return
    }
    if (message.version !== undefined && message.version !== version) {
      stopWithTerminal('versionChanged', '画面发布版本已变化')
      onVersionChanged({ reason: '画面发布版本已变化', version: message.version })
      return
    }
    const nextWatermark = safeInteger(message.watermark) && message.watermark > watermark ? message.watermark : watermark
    // 页面校验成功后才提交序号/水位/状态：校验失败时整帧作废并进入重连，
    // 避免“seq 已推进但仍 live”让后续非法帧被继续接受。
    try {
      onSamples(message.samples, { kind: 'snapshot', seq: message.seq, watermark: nextWatermark, streamId: message.streamId, ...(message.sampleEncoding?{sampleEncoding:message.sampleEncoding}:{}) })
    } catch {
      protocolError('实时数据校验失败')
      return
    }
    lastMessageAt = now()
    lastSeq = message.seq
    streamId = message.streamId
    activeEncoding=message.sampleEncoding
    watermark = nextWatermark
    bridgeConfirm(streamId,lastSeq)
    everLive = true
    connectFailures = 0
    attempt = 0
    cancelRetry()
    cancel(snapshotTimer); snapshotTimer = undefined
    setState('live', {})
  }

  function applyDelta(message: StreamMessage): void {
    // 增量帧不重复 streamId（服务端只在快照中下发）；若携带则仍必须与当前流一致。
    const seq = message.seq
    if (!Array.isArray(message.samples) || !safeInteger(seq) || !streamId || message.sampleEncoding!==activeEncoding ||
        (message.streamId !== undefined && message.streamId !== streamId) || seq !== lastSeq + 1) {
      protocolError('实时数据序号缺口或流标识不匹配')
      return
    }
    if (!validDataWatermark(message.watermark) || (message.version !== undefined && message.version !== version)) {
      protocolError('实时增量版本或时标无效')
      return
    }
    const nextWatermark = safeInteger(message.watermark) && message.watermark > watermark ? message.watermark : watermark
    // 与快照一致：只有页面校验成功后才推进 lastSeq，失败帧不能成为后续 delta 的基线。
    try {
      onSamples(message.samples, { kind: 'delta', seq, watermark: nextWatermark, streamId, ...(activeEncoding?{sampleEncoding:activeEncoding}:{}) })
    } catch {
      protocolError('实时数据校验失败')
      return
    }
    lastMessageAt = now()
    lastSeq = seq
    watermark = nextWatermark
    bridgeConfirm(streamId,lastSeq)
  }

  function handleMessage(raw: unknown,wire?:WireRow): void {
    let message: StreamMessage
    try {
      message = JSON.parse(typeof raw === 'string' ? raw : String(raw)) as StreamMessage
    } catch {
      protocolError('实时数据格式无效')
      return
    }
    bridgeWireParsed(wire,message)
    if (!message || typeof message !== 'object') return
    switch (message.op) {
      case 'snapshot': applySnapshot(message); return
      case 'delta': applyDelta(message); return
      case 'heartbeat':
      case 'pong':
        // The server reports the current stream sequence on both controls.
        // Unrecognized or malformed metadata cannot extend the lifetime of
        // the last good sample snapshot.
        if (!streamId || message.seq !== lastSeq ||
            !safeInteger(message.watermark) || message.watermark < 0 ||
            (message.op === 'pong' && (typeof message.requestId !== 'string' || !message.requestId))) return
        lastMessageAt = now()
        if (message.watermark > watermark) watermark = message.watermark
        return
      case 'version-changed':
        stopWithTerminal('versionChanged', '画面发布版本已变化')
        onVersionChanged({ reason: '画面发布版本已变化', version: message.version })
        return
      case 'error':
        // 固定绑定集合在设计上拒绝 subscribe/unsubscribe；其他服务端错误说明本地流状态不可用。
        if (message.code === 'UNSUPPORTED') return
        protocolError('实时推送返回错误')
        return
      default:
        // 未知 op 一律忽略，便于较新的服务端增加元数据帧。
        return
    }
  }

  function handleClose(event: { code?: unknown } | null | undefined): void {
    closeSocket()
    cancelSocketTimers()
    if (stopped || terminal) return
    if (event?.code === 4001) {
      stopWithTerminal('versionChanged', '画面发布版本已变化')
      onVersionChanged({ reason: '画面发布版本已变化' })
      return
    }
    attempt++
    if (!everLive) connectFailures++
    emitInvalid('实时推送连接中断，正在重连')
    if (typeof probe !== 'function') {
      scheduleRetry('实时推送连接中断，正在重连')
      return
    }
    const probing = session
    Promise.resolve()
      .then(() => probe(version))
      .then(result => {
        if (probing !== session || stopped || terminal) return
        const status = Number(result?.status) || 0
        if (status === 401 || status === 403) {
          stopWithTerminal('unauthorized', '画面会话已失效')
          onUnauthorized({ reason: '画面会话已失效', status })
          return
        }
        if (status === 409) {
          stopWithTerminal('versionChanged', '画面发布版本已变化')
          onVersionChanged({ reason: '画面发布版本已变化', status })
          return
        }
        scheduleRetry('实时推送连接中断，正在重连')
      })
      .catch(() => {
        if (probing !== session || stopped || terminal) return
        scheduleRetry('实时推送连接中断，正在重连')
      })
  }

  function start(nextVersion?: string): void {
    clearTimers()
    closeSocket()
    stopped = false
    terminal = false
    everLive = false
    attempt = 0
    connectFailures = 0
    version = typeof nextVersion === 'string' ? nextVersion : ''
    session++
    setState('connecting', {})
    openSocket()
  }

  function stop(): void {
    stopped = true
    terminal = false
    session++
    clearTimers()
    closeSocket()
    setState('stopped', {})
  }

  function resync(): void {
    if (!socket || state !== 'live') return
    sendCommand({ op: 'resync', requestId: 'runtime-resync-manual-' + (++resyncSeq) })
  }

  return {
    start,
    stop,
    resync,
    getState: () => state,
    getSeq: () => lastSeq,
    getWatermark: () => watermark,
  }
}
