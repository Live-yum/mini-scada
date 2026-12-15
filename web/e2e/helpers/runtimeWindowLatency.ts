/** The probe rounds each sample's local wall time up to a millisecond. */
export type BucketCounts = Array<[ageUpperMs: number, samples: number]>

export function latencyUpperMs(counts: number[], total: number, percent = 95): number | null {
  if (!total) return null
  const rank = Math.ceil(total * percent / 100)
  let seen = 0
  for (let ms = 0; ms < counts.length; ms++) {
    seen += counts[ms]
    if (seen >= rank) return ms
  }
  return null
}

/** Merge the actual sample counts, not per-tab percentiles or cumulative history. */
export function windowLatency(pages: BucketCounts[]) {
  const counts = Array<number>(10_001).fill(0)
  let samples = 0, maximum = 0
  for (const page of pages) {
    let previous = -1
    for (const [age, n] of page) {
      if (!Number.isSafeInteger(age) || age <= previous || age >= counts.length ||
          !Number.isSafeInteger(n) || n <= 0) throw Error('invalid synthetic latency bucket')
      previous = age
      maximum = Math.max(maximum, age)
      counts[age] += n
      samples += n
    }
  }
  return {
    samples,
    p95UpperMs: latencyUpperMs(counts, samples),
    p99UpperMs: latencyUpperMs(counts, samples, 99),
    maxUpperMs: samples ? maximum : null,
  }
}
