import { describe, expect, it } from 'vitest'
import { latencyUpperMs, windowLatency } from '../e2e/helpers/runtimeWindowLatency'

describe('isolated runtime latency windows', () => {
  it('uses nearest ranks with counts across all tabs, including the last valid bin', () => {
    const pages = [[[12, 94], [70, 1]], [[12, 1], [80, 3], [10000, 1]]]
    expect(windowLatency(pages)).toEqual({ samples: 100, p95UpperMs: 12, p99UpperMs: 80, maxUpperMs: 10000 })
    expect(windowLatency([[[0, 1]]])).toEqual({ samples: 1, p95UpperMs: 0, p99UpperMs: 0, maxUpperMs: 0 })
    expect(windowLatency(pages).p95UpperMs).toBe(12)
  })
  it('distinguishes no data from zero delay and never manufactures missing ranks', () => {
    expect(windowLatency([[], []])).toEqual({ samples: 0, p95UpperMs: null, p99UpperMs: null, maxUpperMs: null })
    expect(latencyUpperMs([1, 1], 10)).toBeNull()
  })
  it('rejects malformed, duplicated, unsorted, out-of-range or wrapped counters', () => {
    for (const bins of [[[1, -1]], [[1, 0]], [[1.1, 1]], [[10001, 1]], [[0, 1], [0, 2]], [[5, 1], [1, 1]]]) {
      expect(() => windowLatency([bins])).toThrow(/invalid synthetic/)
    }
  })
})
