type SampleSet<T> = Record<string, T>
type Schedule = (flush: () => void) => () => void

// Transport validation and sequence advancement remain synchronous. Only the
// already-validated visual projection is coalesced, retaining the most recent
// frame value for each point. The caller bounds point IDs to the loaded scene.
export function createRuntimeSampleFrames<T>(commit: (latest: SampleSet<T>) => void, schedule: Schedule) {
  let pending: SampleSet<T> | null = null
  let cancel: (() => void) | null = null
  let generation = 0

  function take(): SampleSet<T> | null {
    const latest = pending
    const stop = cancel
    pending = null
    cancel = null
    generation++
    stop?.()
    return latest
  }

  function push(delta: SampleSet<T>) {
    if (!Object.keys(delta).length) return
    pending ??= Object.create(null) as SampleSet<T>
    Object.assign(pending, delta)
    if (cancel) return
    const scheduledGeneration = generation
    cancel = schedule(() => {
      if (generation !== scheduledGeneration) return
      const latest = take()
      if (latest) commit(latest)
    })
  }

  function discard() { take() }
  return {push, take, discard}
}

// Background browsers may suppress animation frames; do not depend on one
// exclusively. Whichever callback runs first invalidates the other.
export function scheduleRuntimeSampleFrame(flush: () => void): () => void {
  const frame = typeof requestAnimationFrame === 'function' ? requestAnimationFrame(flush) : undefined
  const timeout = setTimeout(flush, frame === undefined ? 16 : 100)
  return () => {
    clearTimeout(timeout)
    if (frame !== undefined && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(frame)
  }
}
