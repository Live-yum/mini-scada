// Multi-point text values validate all declared inputs. Never aggregate a
// partial subset to disguise missing or unacceptable quality.
type SceneRecord = Record<string,unknown>
type SceneSamples = Record<string,{value:unknown;quality:string}>
type MultiParams = {decimals?:number;suffix?:string}
export type MultiTextOperator = 'sum'|'min'|'max'
export interface MultiTextResult {text:string;issue:string}
export type MultiTextPlan = {kind:'invalid'}|({kind:'multi';op:MultiTextOperator;ids:readonly string[]} & MultiParams)

export function isMultiTextOperator(op:unknown):op is MultiTextOperator {
  return op==='sum'||op==='min'||op==='max'
}

const MULTI_MAX_POINTS = 16

// 多点绑定参数：2..16 个不重复的非空字符串 pointId。
function multiPointIDs(binding: SceneRecord): string[] | null {
  const ids = binding.pointIds
  if (!Array.isArray(ids) || ids.length < 2 || ids.length > MULTI_MAX_POINTS) return null
  const seen = new Set<string>()
  const valid: string[] = []
  for (const id of ids) { if (typeof id !== "string" || !id) return null; if (seen.has(id)) return null; seen.add(id); valid.push(id) }
  return valid
}
// 多点聚合参数只允许 decimals(0..6) 与 suffix(长度<=64)；其余键一律不支持。
function multiParams(params: unknown): MultiParams | null {
  if (params === undefined) return {}
  if (!params || typeof params !== "object" || Array.isArray(params)) return null
  const record = params as SceneRecord
  const keys = Object.keys(record)
  if (keys.some(key => key !== "decimals" && key !== "suffix")) return null
  if (Object.hasOwn(record, "decimals")) {
    const decimals = record.decimals
    if (typeof decimals !== "number" || !Number.isInteger(decimals) || decimals < 0 || decimals > 6) return null
  }
  if (Object.hasOwn(record, "suffix")) {
    const suffix = record.suffix
    if (typeof suffix !== "string" || suffix.length > 64) return null
  }
  return record as MultiParams
}
function formatMulti(value: number, params: MultiParams): string {
  const text = params.decimals === undefined
    ? String(Number(value.toFixed(6)))
    : value.toFixed(params.decimals)
  return text + (params.suffix || "")
}

const INVALID=Object.freeze({kind:'invalid' as const})
const invalidPlan=Object.freeze({text:'—',issue:'存在未支持的多点文本绑定'})
const badQuality=Object.freeze({text:'—',issue:'多点输入质量不可靠'})
const badType=Object.freeze({text:'—',issue:'多点输入类型不符'})
const badTotal=Object.freeze({text:'—',issue:'多点聚合结果无效'})

export function compileMultiTextBinding(binding:SceneRecord):MultiTextPlan {
  if(!binding || typeof binding!=='object')return INVALID
  const {property,op,badPolicy,params}=binding
  if((property!=='text'&&property!=='value') || !isMultiTextOperator(op) ||
     (badPolicy!==undefined&&badPolicy!=='placeholder')) return INVALID
  const ids=multiPointIDs(binding), format=multiParams(params)
  if(!ids||!format)return INVALID
  return {kind:'multi',op,ids:Object.freeze(ids),decimals:format.decimals,suffix:format.suffix}
}

export function evaluateMultiTextBinding(plan:MultiTextPlan,samples:SceneSamples):MultiTextResult {
  if(plan.kind==='invalid')return invalidPlan
  // Initial identities preserve the earlier reduce/Math.min/Math.max order,
  // including floating-point addition and the sign of zero.
  let value = plan.op==='sum' ? 0 : plan.op==='min' ? Infinity : -Infinity
  for(const id of plan.ids){
    const sample=Object.hasOwn(samples,id)?samples[id]:undefined
    if(!sample||typeof sample!=='object'||sample.quality!=='good')return badQuality
    const raw=sample.value
    if(typeof raw!=='number'||!Number.isFinite(raw))return badType
    if(plan.op==='sum')value+=raw
    else if(plan.op==='min')value=Math.min(value,raw)
    else value=Math.max(value,raw)
  }
  if(!Number.isFinite(value)||Math.abs(value)>=1e21)return badTotal
  return {text:formatMulti(value,plan),issue:''}
}
