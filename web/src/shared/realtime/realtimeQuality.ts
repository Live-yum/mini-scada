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
export const RUNTIME_COMPACT_ENCODING='compact-v1' as const
export const RUNTIME_INDEXED_ENCODING='indexed-v1' as const
export type RuntimeSampleEncoding=typeof RUNTIME_COMPACT_ENCODING|typeof RUNTIME_INDEXED_ENCODING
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
  let indexedScope: string[]|undefined
  return (items:unknown,complete=true,encoding?:RuntimeSampleEncoding)=>encoding===RUNTIME_INDEXED_ENCODING
    ? normalizeIndexedSampleFrame(items,indexedScope??=Array.from(allowed).sort(),allowed,complete)
    : normalizeSampleFrame(items,allowed,complete,encoding)
}
function normalizeSampleFrame(items: unknown, allowed:ReadonlySet<string>,complete:boolean,encoding?:RuntimeSampleEncoding):Record<string,Sample>{
  if (!Array.isArray(items)||items.length>allowed.size)throw Error('实时数据格式无效')
  const output: Record<string, Sample> = Object.create(null)
  for (const raw of items as unknown[]) {
    let pointId:unknown,incoming:unknown,rawState:unknown,received:unknown,lastGood:unknown,source:unknown,reportedQuality:unknown
    if(!raw||typeof raw!=='object'||Array.isArray(raw))throw Error('实时数据测点不匹配')
    const sample=raw as Record<string,unknown>
    if(encoding===RUNTIME_COMPACT_ENCODING&&Object.hasOwn(sample,'i')){
      if((sample.g!==undefined&&sample.g!==true)||(sample.g===true&&sample.l!==undefined))throw Error('实时压缩样本格式无效')
      // Project directly from the compact sample; expanding it first would
      // recreate another full object for every point in a dense frame.
      pointId=sample.i;incoming=sample.v;rawState=sample.q;received=sample.t;source=sample.s
      reportedQuality=sample.r;lastGood=sample.g===true?received:sample.l
    }else{
      pointId=sample.pointId;incoming=sample.value;rawState=sample.quality;received=sample.receivedTime
      source=sample.source;reportedQuality=sample.rawQuality;lastGood=sample.lastGoodTime
    }
    if(typeof pointId!=='string'||!allowed.has(pointId)||Object.hasOwn(output,pointId))throw Error('实时数据测点不匹配')
    const receivedTime=validTime(received)?received:undefined
    output[pointId]=projectRealtimeSample(pointId,incoming,rawState,receivedTime,lastGood,source,reportedQuality)
  }
  if (complete) for (const id of allowed) if (!Object.hasOwn(output, id)) output[id] = { pointId: id, value: null, quality: 'unknown' }
  return output
}

// The legacy and indexed routes share the same value/quality policy. The latter
// only bypasses RFC3339 parsing for a range-checked canonical UTC receipt.
function projectRealtimeSample(pointId:string,incoming:unknown,rawState:unknown,receivedTime:string|undefined,lastGood:unknown,source:unknown,reportedQuality:unknown):Sample{
  let quality = typeof rawState==='string'&&qualities.has(rawState)?rawState:'unknown'
  let value:Sample['value']=null
  const lastGoodTime=lastGood===receivedTime?receivedTime:validTime(lastGood)?lastGood:undefined
  let rawQuality=typeof reportedQuality==='string'?reportedQuality:undefined
  if(quality==='good'||quality==='uncertain'){
    if(scalar(incoming)&&receivedTime)value=incoming
    else{
      quality='unknown'
      if(!receivedTime)rawQuality='invalid_received_time'
    }
  }
  const normalized:Sample={pointId,quality,value}
  if(typeof source==='string')normalized.source=source
  if(receivedTime)normalized.receivedTime=receivedTime
  if(lastGoodTime)normalized.lastGoodTime=lastGoodTime
  if(rawQuality!==undefined)normalized.rawQuality=rawQuality
  return normalized
}

const minUnixSecond=-62135596800 // 0001-01-01 (the existing positive-year validation)
const maxUnixSecond=253402300799 // 9999-12-31
const nsPerSecond=1_000_000_000
const maxDelta=86_401 * nsPerSecond
const numericFrameError=()=>Error('实时索引样本格式无效')
const int=(x:unknown):x is number=>typeof x==='number'&&Number.isSafeInteger(x)
function boundedArray(x:unknown,n:number):x is unknown[]{return Array.isArray(x)&&x.length<=n}
type TimeOverride={i:number;t:string|null}

function checkOverrides(raw:unknown,n:number,nullable:boolean):TimeOverride[]{
  if(raw===undefined)return []
  if(!boundedArray(raw,n))throw numericFrameError()
  let previous=-1
  for(const row of raw){
    if(!row||typeof row!=='object'||Array.isArray(row))throw numericFrameError()
    const {i,t}=row as {i?:unknown;t?:unknown}
    if(!int(i)||i<=previous||i>=n||(!nullable||t!==null)&&!validTime(t))throw numericFrameError()
    previous=i
  }
  return raw as TimeOverride[]
}

function normalizeIndexedSampleFrame(raw:unknown,ids:readonly string[],allowed:ReadonlySet<string>,complete:boolean):Record<string,Sample>{
  if(!Array.isArray(raw)||raw.length!==1||!raw[0]||typeof raw[0]!=='object'||Array.isArray(raw[0]))throw numericFrameError()
  const {b,r,i,v,t,a,m,l,o,s}=raw[0] as Record<string,unknown>
  if(!int(b)||b<minUnixSecond||b>maxUnixSecond||!boundedArray(i,ids.length)||!boundedArray(v,i.length)||
    v.length!==i.length||!boundedArray(t,i.length)||t.length!==i.length||!boundedArray(m,i.length))throw numericFrameError()
  if(complete){
    if(!boundedArray(r,ids.length)||r.length!==ids.length||ids.some((id,k)=>id!==r[k]))throw numericFrameError()
  }else if(r!==undefined)throw numericFrameError()
  if(i.length&&m.length===0||a!==undefined&&(!boundedArray(a,i.length)||a.length!==i.length)||a===undefined&&m.length>1)throw numericFrameError()
  for(const row of m)if(!Array.isArray(row)||row.length!==4||row.some(field=>typeof field!=='string'))throw numericFrameError()
  const last=checkOverrides(l,i.length,true)
  // The rest of the app presently doesn't show source time. Still enforce
  // the field's shape and scope instead of granting malformed rows a seq.
  checkOverrides(s,i.length,false)
  if(o!==undefined&&!boundedArray(o,ids.length-i.length))throw numericFrameError()
  const output=o===undefined?Object.create(null) as Record<string,Sample>:normalizeSampleFrame(o,allowed,false)
  let previous=-1,lastSlot=0,lastSecond=Number.NaN,prefix=''
  for(let k=0;k<i.length;k++){
    const slot=i[k],ns=t[k],tag=Array.isArray(a)?a[k]:0
    if(!int(slot)||slot<=previous||slot>=ids.length||!int(ns)||ns< -maxDelta||ns>=maxDelta||
      !int(tag)||tag<0||tag>=m.length)throw numericFrameError()
    previous=slot
    const pointId=ids[slot]
    if(o!==undefined&&Object.hasOwn(output,pointId))throw numericFrameError()
    const secOffset=Math.floor(ns/nsPerSecond),sec=b+secOffset,nanos=ns-secOffset*nsPerSecond
    if(sec!==lastSecond){
      if(sec<minUnixSecond||sec>maxUnixSecond)throw numericFrameError()
      prefix=new Date(sec*1000).toISOString().slice(0,19)
      lastSecond=sec
    }
    // Match Go's RFC3339Nano (drop trailing zeroes, not leading ones).
    const receivedTime=nanos===0?prefix+'Z':prefix+'.'+String(nanos+nsPerSecond).slice(1).replace(/0+$/,'')+'Z'
    const lg=last[lastSlot]?.i===k?last[lastSlot++].t:receivedTime
    const [quality,source,rawQuality]=(m[tag] as [string,string,string,string])
    output[pointId]=projectRealtimeSample(pointId,v[k],quality,receivedTime,lg,source,rawQuality||undefined)
  }
  if(complete)for(const id of ids)if(!Object.hasOwn(output,id))output[id]={pointId:id,value:null,quality:'unknown'}
  return output
}
