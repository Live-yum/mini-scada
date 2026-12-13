export interface HistoryStats {
  kind: 'number' | 'bool' | 'text' | 'unsupported'
  total: number; included: number; excluded: number
  min: number | null; max: number | null; mean: number | null; first: number | null; last: number | null
  trueCount: number; falseCount: number
}
export interface HistoryTextEvent { timeMs: number; value: string }
export interface HistoryTextEvents { items: HistoryTextEvent[]; total: number; truncated: boolean }

// 只统计返回页内的原始样本；派生聚合桶被刻意排除，因为对桶再求平均会改变权重。
export function historyStats(samples: Array<{timeMs: number; value: unknown; quality: string}>, type: string): HistoryStats {
  const kind = type === 'bool' ? 'bool' : type === 'text' ? 'text' : ['int32','int64','float32','float64'].includes(type) ? 'number' : 'unsupported'
  const result: HistoryStats = {kind, total:samples.length, included:0, excluded:0, min:null, max:null, mean:null, first:null, last:null, trueCount:0, falseCount:0}
  for (const sample of samples) {
    if (sample.quality !== 'good' || !Number.isFinite(sample.timeMs)) { result.excluded++; continue }
    const value = sample.value
    if (kind === 'bool' && typeof value === 'boolean') {
      result.included++
      if (value) result.trueCount++; else result.falseCount++
      continue
    }
    if (kind === 'text' && typeof value === 'string') { result.included++; continue }
    if (kind !== 'number') { result.excluded++; continue }
    let n: number | null = null
    if (type === 'int64' && typeof value === 'string' && /^-?\d+$/.test(value)) {
      const candidate = Number(value)
      if (Number.isSafeInteger(candidate)) n = candidate
    } else if (typeof value === 'number' && Number.isFinite(value)) {
      if (type === 'int32' && Number.isInteger(value) && value >= -2147483648 && value <= 2147483647) n = value
      else if (type === 'int64' && Number.isSafeInteger(value)) n = value
      else if (type === 'float32' || type === 'float64') n = value
    }
    if (n === null) { result.excluded++; continue }
    result.included++
    if (result.first === null) { result.first = n; result.min = n; result.max = n; result.mean = n }
    else {
      result.min = Math.min(result.min as number, n)
      result.max = Math.max(result.max as number, n)
      // 同号相减不会溢出；异号时用加权形式，避免差值溢出。两个分支都不会产生无限和。
      const mean = result.mean as number
      if ((mean >= 0 && n >= 0) || (mean <= 0 && n <= 0)) result.mean = mean + (n - mean) / result.included
      else result.mean = mean * (1 - 1/result.included) + n/result.included
    }
    result.last = n
  }
  return result
}

// historyTextEvents 列出 good 文本样本用于事件式复核。聚合桶与非字符串值被忽略；
// 列表有界，并报告是否还有更多匹配样本。
export function historyTextEvents(samples: Array<{ timeMs: number; value: unknown; quality: string }>, limit = 20): HistoryTextEvents {
  const out: HistoryTextEvent[] = []
  let total = 0
  const max = Number.isSafeInteger(limit) && limit > 0 ? limit : 20
  for (const sample of Array.isArray(samples) ? samples : []) {
    if (!sample || typeof sample !== 'object' || Array.isArray(sample)) continue
    if (sample.quality !== 'good' || typeof sample.value !== 'string') continue
    if (!Number.isSafeInteger(sample.timeMs) || sample.timeMs < 0) continue
    total += 1
    if (out.length < max) out.push({ timeMs: sample.timeMs, value: sample.value.slice(0, 200) })
  }
  return { items: out, total, truncated: total > max }
}
