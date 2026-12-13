import { DEFAULT_TIMEZONE, normalizeTimeZone, parseLocalInputToUTC } from '../../shared/time/time'

export interface HistoryForm { pointId?: string; pointIds?: string[]; start: string; end: string; mode: string; aggregation: string; bucketMs: number; timeZone?: string }
export interface HistoryQuery { pointIds: string[]; start: string; end: string; timeZone: string; mode: string; aggregation: string; bucketMs: number; limit: number }
export interface HistorySample { timeMs: number; value: unknown; quality: string }
export interface HistoryResponseItem { pointId: string; samples: HistorySample[] }
export interface HistoryResponse { items: HistoryResponseItem[]; nextCursor: string }

/** Number.isSafeInteger 的类型守卫版本：运行时行为与直接调用完全一致。 */
function safeInteger(value: unknown): value is number {
  return Number.isSafeInteger(value)
}

// 查询参数按页链只捕获一次，改变表单后不能悄悄复用另一个测点集合或时间范围的游标。
// datetime-local 输入没有时区后缀，必须按系统配置的 IANA 时区解释；服务端只接收
// RFC3339 UTC（toISOString），timeZone 仅随查询快照用于界面提示，不进入 API 载荷。
export function historyQuery(form: HistoryForm, options: { timeZone?: string } = {}): HistoryQuery {
  const pointIds = Array.isArray(form.pointIds) ? form.pointIds.slice() : (form.pointId ? [form.pointId] : [])
  if (!pointIds.length || pointIds.length > 20 || pointIds.some(id => typeof id !== 'string' || !id.trim())) throw new Error('请选择测点')
  const timeZone = normalizeTimeZone(form.timeZone ?? options.timeZone ?? DEFAULT_TIMEZONE)
  let start = Number.NaN, end = Number.NaN
  try {
    start = parseLocalInputToUTC(form.start, timeZone)
    end = parseLocalInputToUTC(form.end, timeZone)
  } catch {
    throw new Error('结束时间必须晚于开始时间')
  }
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) throw new Error('结束时间必须晚于开始时间')
  if (!['raw', 'aggregate'].includes(form.mode)) throw new Error('查询方式无效')
  if (form.mode === 'aggregate' && (!Number.isSafeInteger(form.bucketMs) || form.bucketMs < 1 || !['avg','min','max','first','last'].includes(form.aggregation))) throw new Error('聚合参数无效')
  return {pointIds, start:new Date(start).toISOString(), end:new Date(end).toISOString(), timeZone, mode:form.mode, aggregation:form.mode === 'aggregate' ? form.aggregation : 'avg', bucketMs:form.mode === 'aggregate' ? form.bucketMs : 60000, limit:1000}
}

// 服务端历史接口只接受 UTC 瞬间；展示时区不能改变请求语义，也不能作为未知字段发送。
export function historyQueryPayload(query: HistoryQuery): Omit<HistoryQuery, 'timeZone'> {
  const { timeZone, ...payload } = query
  return payload
}

// 比较两次查询是否等价：只比较会发给服务端的条件，切换展示时区不应把已成功的
// 查询标记为“条件已改变”（绝对瞬间没有变化）。
export function sameHistoryQuery(left: HistoryQuery | null | undefined, right: HistoryQuery | null | undefined): boolean {
  if (!left || !right) return false
  return JSON.stringify(historyQueryPayload(left)) === JSON.stringify(historyQueryPayload(right))
}

export function sampleQuality(mode: string, quality?: unknown): string {
  if (['good', 'bad', 'uncertain', 'stale', 'unknown'].includes(quality as string)) return quality as string
  return mode === 'aggregate' && (quality === undefined || quality === null || quality === '') ? 'aggregate' : 'unknown'
}

export function chartValue(value: unknown, quality: string, type: string, aggregation = ''): { value: number | null; precisionLost: boolean } {
  if ((quality !== 'good' && quality !== 'uncertain' && quality !== 'aggregate') || type === 'text') return {value:null, precisionLost:false}
  if (type === 'bool') return {value:typeof value === 'boolean' ? (value ? 1 : 0) : null, precisionLost:false}
  if (type === 'int64' && typeof value === 'string' && (aggregation === 'avg' && quality === 'aggregate' ? /^-?\d+(?:\.\d+)?$/ : /^-?\d+$/).test(value)) {
    const n = Number(value)
    if (Number.isFinite(n) && Math.abs(n) < Number.MAX_SAFE_INTEGER && (aggregation === 'avg' || Number.isInteger(n))) return {value:n, precisionLost:false}
    if (Number.isSafeInteger(n) && /^-?\d+$/.test(value)) return {value:n, precisionLost:false}
    return {value:null, precisionLost:true}
  }
  if (type === 'int64' && typeof value === 'number') return Number.isSafeInteger(value) ? {value,precisionLost:false} : {value:null,precisionLost:true}
  if (type === 'int32' && typeof value === 'number' && Number.isFinite(value) && value >= -2147483648 && value <= 2147483647 && (Number.isInteger(value) || quality === 'aggregate' && aggregation === 'avg')) return {value,precisionLost:false}
  if ((type === 'float32' || type === 'float64') && typeof value === 'number' && Number.isFinite(value)) return {value,precisionLost:false}
  return {value:null, precisionLost:false}
}

export function chartSeries(samples: HistorySample[], mode: string, bucketMs: number, type: string, aggregation = ''): {data: Array<Array<number | null>>; precisionLost: boolean} {
  const data: Array<Array<number | null>> = []
  let previous: number | undefined, precisionLost = false
  for (const sample of samples) {
    if (mode === 'aggregate' && previous !== undefined && sample.timeMs - previous > bucketMs) data.push([previous + bucketMs, null])
    const mapped = chartValue(sample.value, sample.quality, type, aggregation)
    precisionLost ||= mapped.precisionLost
    data.push([sample.timeMs, mapped.value])
    previous = sample.timeMs
  }
  return {data, precisionLost}
}

// 不得把别的测点样本显示在错误的标题下；int64 保留精确字符串。不确定（uncertain）样本
// 携带最后读数，可显示（带自身质量标签），而 bad/stale/unknown 的值保持屏蔽。
// types 把 pointId 映射到标量类型；响应必须恰好包含请求的测点且每个只出现一次。
export function normalizeHistoryResponse(data: unknown, query: HistoryQuery, types: Record<string, string>): HistoryResponse {
  // data 为 null 时由下方 !data 短路，不会读取 response 的属性。
  const response = data as { items?: unknown; nextCursor?: unknown }
  if (!data || !Array.isArray(response.items) || response.items.length === 0 || response.items.length > query.pointIds.length || response.items.some(it => {
    const item = it as { pointId?: unknown; samples?: unknown } | null
    return !item || typeof item !== 'object' || typeof item.pointId !== 'string' || !query.pointIds.includes(item.pointId) || !Array.isArray(item.samples) || item.samples.length > query.limit
  }) || typeof response.nextCursor !== 'string' || response.nextCursor.length > 16384 || (query.mode === 'aggregate' && response.nextCursor !== '')) throw Error('历史响应与查询条件不一致')
  const seen = new Set<string>()
  const items = response.items as Array<{ pointId: string; samples: unknown[] }>
  for (const item of items) {
    if (seen.has(item.pointId)) throw Error('历史响应含重复测点')
    seen.add(item.pointId)
  }
  const start=Date.parse(query.start),end=Date.parse(query.end)
  const normalized=items.map(item=>{
    const type=types[item.pointId]
    if (typeof type !== 'string') throw Error('测点类型缺失')
    let previous=-Infinity
    const samples=item.samples.map(sample=>{
      if (!sample || typeof sample !== 'object' || Array.isArray(sample)) throw Error('历史样本无效')
      const row = sample as { timeMs?: unknown; time?: unknown; quality?: unknown; value?: unknown }
      const rawTimeMs = row.timeMs ?? (typeof row.time === 'string' ? Date.parse(row.time) : NaN)
      if (!safeInteger(rawTimeMs) || rawTimeMs < start || rawTimeMs >= end || rawTimeMs <= previous) throw Error('历史样本时间无效')
      const timeMs = rawTimeMs
      previous=timeMs
      let quality=sampleQuality(query.mode,row.quality)
      let value=row.value
      // good/uncertain/aggregate 携带可显示值；bad/stale/unknown 不携带。
      if (quality !== 'good' && quality !== 'uncertain' && quality !== 'aggregate') value=null
      else if (value === null || value === undefined) {value=null;quality='unknown'}
      else {
        const valid = type === 'text' ? typeof value === 'string' : type === 'bool' ? typeof value === 'boolean' : type === 'int64' ? (typeof value === 'string' && value.length <= 32 && (query.mode === 'aggregate' && query.aggregation === 'avg' ? /^-?\d+(?:\.\d+)?$/ : /^-?\d+$/).test(value)) : type === 'int32' ? (typeof value === 'number' && Number.isFinite(value) && value >= -2147483648 && value <= 2147483647 && (Number.isInteger(value) || query.mode === 'aggregate' && query.aggregation === 'avg')) : (type === 'float32' || type === 'float64') && typeof value === 'number' && Number.isFinite(value)
        if (!valid) throw Error('历史样本类型不匹配')
      }
      return {timeMs,value,quality}
    })
    return {pointId:item.pointId,samples}
  })
  return {items:normalized,nextCursor:response.nextCursor}
}
