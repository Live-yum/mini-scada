import { computed, onUnmounted, reactive, ref, type Ref } from 'vue'
import { request, type Connection, type Point, type Sample } from '../../../shared/api/client'
import { createRequestGate, isAbortError, markSamplesStale, ownedSamples, samePointIds } from '../connectionsView'

interface SampleContext {
  status: Readonly<Ref<{ lastTransition?: { state: string; timeMs: number } | null } | null>>
  selectedId: Readonly<Ref<string>>
  selected: Readonly<Ref<Connection | null>>
  tab: Readonly<Ref<string>>
  detailPoints: Readonly<Ref<Point[]>>
  pollIntervalMs: Readonly<Ref<number>>
  valueTimeoutMs: Readonly<Ref<number>>
}

export function useConnectionSamples(context: SampleContext) {
  const { status, selectedId, selected, tab, detailPoints, pollIntervalMs, valueTimeoutMs } = context
  const valuesGate = createRequestGate()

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

  function resetSamples() {
    detailSamples.value = {}
    samplesLoaded.value = false
    live.state = 'idle'
    live.lastSuccessMs = 0
    live.lastAttemptMs = 0
    live.failures = 0
    live.error = ''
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

  function displayQuality(pointId: string) {
    const sample = detailSamples.value[pointId]
    if (!sample) return 'unknown'
    const connectedAt = status.value?.lastTransition
    const receivedAt = sample.receivedTime ? Date.parse(sample.receivedTime) : NaN
    const beforeConnection = connectedAt?.state === 'connected' && Number.isFinite(receivedAt) && receivedAt < connectedAt.timeMs
    return sample.value != null && (channelOffline.value || beforeConnection || inactiveStates.has(sample.connectionState || '')) ? 'stale' : sample.quality
  }

  onUnmounted(stopPolling)
  return {
    detailSamples, displayQuality, hasAnySample, live, valuesInFlight, channelOffline,
    resetSamples, loadValues, startPolling, stopPolling,
  }
}
