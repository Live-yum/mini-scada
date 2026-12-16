// 传输链路失败后，浏览器不能继续把上一个正常样本标记为最新值：
// 只保留真实的“最后正常时间”，不保留被当作当前值的旧读数；其余质量状态保持非正常。
import type { Sample } from '../api/client'

// 断流后把样本降级为 stale：good 样本清空当前值并记录 delivery_unavailable；
// 非 good 样本只清空值，保留原有质量标签，避免把“不确定/无效”伪装成正常。
export function markRealtimeUnavailable(samples: Record<string, Sample>): Record<string, Sample> {
  const output: Record<string, Sample> = Object.create(null)
  for (const [id, sample] of Object.entries(samples)) {
    if (!sample || typeof sample !== 'object') continue
    if (sample.quality !== 'good') {
      output[id] = { ...sample, value: null }
      continue
    }
    const lastGoodTime = validTime(sample.lastGoodTime) ? sample.lastGoodTime : validTime(sample.receivedTime) ? sample.receivedTime : undefined
    output[id] = { ...sample, value: null, quality: 'stale', rawQuality: 'delivery_unavailable', ...(lastGoodTime ? { lastGoodTime } : {}) }
  }
  return output
}

const qualities = new Set<string>(['good', 'bad', 'uncertain', 'stale', 'unknown'])
// The live/detail transports send RFC3339Nano. Date.parse on its own accepts
// ambiguous inputs (such as "0") and normalizes impossible calendar dates.
const monthDays=[31,28,31,30,31,30,31,31,30,31,30,31]
const receiptPattern = /^(\d{4})-(\d{2})-(\d{2})T([01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d{1,9})?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$/
function validTime(value: unknown): value is string {
  if (typeof value !== 'string') return false
  const match = receiptPattern.exec(value)
  if (!match || match[0] !== value || !Number.isFinite(Date.parse(value))) return false
  const year = Number(match[1]), month = Number(match[2]), day = Number(match[3])
  const leap = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0)
  return year >= 1 && month >= 1 && month <= 12 && day >= 1 && day <= (month===2&&leap?29:monthDays[month-1])
}
// 可显示值只接受有限标量，与后端详情/历史载荷的契约一致。
function scalar(value: unknown): value is string | number | boolean { return typeof value === 'string' || typeof value === 'boolean' || typeof value === 'number' && Number.isFinite(value) }

// 用精确订阅校验快照、HTTP 轮询与增量帧：完整结果中缺失的测点记为 unknown；
// 非法或重复的测点 ID 直接拒绝整个结果，而不是意外沿用上一个正常样本。
const STANDARD_REALTIME_POINT_LIMIT=1000
export function normalizeRealtimeSamples(items: unknown, pointIDs: string[], complete = true): Record<string, Sample> {
  return createRealtimeSampleNormalizer(pointIDs,STANDARD_REALTIME_POINT_LIMIT)(items,complete)
}

// Scope membership is defined by the immutable validated scene, not by
// network input. Compile the membership once for a published version.
export function createRealtimeSampleNormalizer(pointIDs: readonly string[], limit: number){
  if(!Array.isArray(pointIDs)||!Number.isSafeInteger(limit)||limit<0||pointIDs.length>limit)throw Error('实时数据格式无效')
  const allowed=new Set(pointIDs)
  if(allowed.size!==pointIDs.length||pointIDs.some(id=>typeof id!=='string'||!id))throw Error('实时订阅无效')
  return (items:unknown,complete=true)=>normalizeSampleFrame(items,allowed,complete)
}
function normalizeSampleFrame(items: unknown, allowed:ReadonlySet<string>,complete:boolean):Record<string,Sample>{
  if (!Array.isArray(items)||items.length>allowed.size)throw Error('实时数据格式无效')
  const output: Record<string, Sample> = Object.create(null)
  for (const raw of items as unknown[]) {
    const sample = raw as Record<string, unknown> | null
    if (!sample || typeof sample !== 'object' || Array.isArray(sample) || typeof sample.pointId !== 'string' || !allowed.has(sample.pointId) || Object.hasOwn(output, sample.pointId)) throw Error('实时数据测点不匹配')
    let quality = typeof sample.quality === 'string' && qualities.has(sample.quality) ? sample.quality : 'unknown'
    // 与后端详情/历史载荷保持同一可显示契约：good 与 uncertain 必须携带真实标量
    // 和接收时间，其余一律折叠为 unknown 并屏蔽值；uncertain 保留自身标签，绝不升级成 good。
    let value: Sample['value'] = null
    const receivedTime = validTime(sample.receivedTime) ? sample.receivedTime : undefined
    const lastGoodTime = sample.lastGoodTime === receivedTime ? receivedTime : validTime(sample.lastGoodTime) ? sample.lastGoodTime : undefined
    let rawQuality = typeof sample.rawQuality === 'string' ? sample.rawQuality : undefined
    if (quality === 'good' || quality === 'uncertain') {
      if (scalar(sample.value) && receivedTime) value = sample.value
      else {
        quality = 'unknown'
        if (!receivedTime) rawQuality = 'invalid_received_time'
      }
    }
    output[sample.pointId] = {
      pointId: sample.pointId, quality, value,
      ...(typeof sample.source === 'string' ? { source: sample.source } : {}),
      ...(receivedTime ? { receivedTime } : {}),
      ...(lastGoodTime ? { lastGoodTime } : {}),
      ...(rawQuality !== undefined ? { rawQuality } : {}),
    }
  }
  if (complete) for (const id of allowed) if (!Object.hasOwn(output, id)) output[id] = { pointId: id, value: null, quality: 'unknown' }
  return output
}
