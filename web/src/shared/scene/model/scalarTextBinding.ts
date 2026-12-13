// Validate the authored scalar text rule once. Live samples only perform
// bounded projection against the compiled rule; no per-frame format parsing.
import {compareNumericValue,isComparisonOperator} from './visibilityBinding'

type SceneRecord = Record<string,unknown>
type SceneSamples = Record<string,{value:unknown;quality:string}>
type TextResult = {text:string;issue:string}
type FormatNumberParams = {decimals:number;suffix?:string}
type TextMapParams = {map:Record<string,string>}
type CompareTextParams = {operator:string;value:number;trueText:string;falseText:string;unknownText:string}
export type ScalarTextPlan =
  | {kind:'invalid'}
  | {kind:'identity';id:string}
  | ({kind:'format';id:string} & FormatNumberParams)
  | ({kind:'enum';id:string} & TextMapParams)
  | ({kind:'compare';id:string} & CompareTextParams)

const INVALID = Object.freeze({kind:'invalid' as const})
const unsupported = Object.freeze({text:'—',issue:'存在未支持的文本绑定'})
const badQuality = Object.freeze({text:'—',issue:'文本质量不可靠'})
const invalidValue = Object.freeze({text:'—',issue:'文本绑定值无效'})
const enumMissing = Object.freeze({text:'—',issue:'枚举文本未匹配'})
const emptyParams = (params:unknown) => params === undefined ||
  (params !== null && typeof params === 'object' && !Array.isArray(params) && Object.keys(params).length===0)

export function compileScalarTextBinding(binding:SceneRecord):ScalarTextPlan {
  if (!binding || typeof binding !== 'object') return INVALID
  const {property,op,params,badPolicy,pointIds}=binding
  if ((property!=='text' && property!=='value') || (badPolicy!==undefined && badPolicy!=='placeholder') ||
      !Array.isArray(pointIds) || pointIds.length!==1 || typeof pointIds[0]!=='string' || !pointIds[0]) return INVALID
  const id=pointIds[0]
  if (op==='identity') return emptyParams(params)?{kind:'identity',id}:INVALID
  if (op==='formatNumber') return validFormatNumberParams(params)?{kind:'format',id,decimals:params.decimals,suffix:params.suffix}:INVALID
  if (op==='enumText') {
    if (!validTextMap(params)) return INVALID
    const map=Object.create(null) as Record<string,string>
    for (const [key,value] of Object.entries(params.map)) map[key]=value
    return {kind:'enum',id,map:Object.freeze(map)}
  }
  if (op==='compare' && validCompareTextParams(params)) {
    return {kind:'compare',id,operator:params.operator,value:params.value,trueText:params.trueText,falseText:params.falseText,unknownText:params.unknownText}
  }
  return INVALID
}

export function evaluateScalarTextBinding(plan:ScalarTextPlan,samples:SceneSamples):TextResult {
  if (plan.kind==='invalid') return unsupported
  const sample=Object.hasOwn(samples,plan.id)?samples[plan.id]:undefined
  if (plan.kind==='compare') {
    if (!sample || sample.quality!=='good') return {text:plan.unknownText,issue:'文本质量不可靠'}
    const numeric=sample.value
    if (typeof numeric!=='number'||!Number.isFinite(numeric)) return {text:plan.unknownText,issue:'文本比较要求数值'}
    return {text:compareNumericValue(numeric,plan.operator,plan.value)?plan.trueText:plan.falseText,issue:''}
  }
  if (!sample || sample.quality!=='good') return badQuality
  const value=sample.value
  if (plan.kind==='format') {
    if (typeof value!=='number'||!Number.isFinite(value)||Math.abs(value)>=1e21) return invalidValue
    return {text:value.toFixed(plan.decimals)+(plan.suffix||''),issue:''}
  }
  if (typeof value!=='string'&&typeof value!=='boolean'&&!(typeof value==='number'&&Number.isFinite(value))) return invalidValue
  const key=String(value)
  if (plan.kind==='identity') return {text:key,issue:''}
  return key.length<=128&&Object.hasOwn(plan.map,key)?{text:plan.map[key],issue:''}:enumMissing
}

// formatNumber 参数校验：只允许 decimals(0..6，必填) 与 suffix(长度<=64)。
function validFormatNumberParams(params: unknown): params is FormatNumberParams {
  if (!params || typeof params !== 'object' || Array.isArray(params)) return false
  const record = params as SceneRecord
  if (!Object.keys(record).every(k=>['decimals','suffix'].includes(k))) return false
  const decimals = record.decimals
  if (typeof decimals !== 'number' || !Number.isInteger(decimals) || decimals < 0 || decimals > 6) return false
  const suffix = record.suffix
  return suffix === undefined || (typeof suffix === 'string' && suffix.length <= 64)
}

function validCompareTextParams(params: unknown): params is CompareTextParams {
  if (!params || typeof params !== "object" || Array.isArray(params)) return false
  const record = params as SceneRecord
  if (Object.keys(record).length !== 5 || !Object.hasOwn(record, "operator") || !Object.hasOwn(record, "value") || !Object.hasOwn(record, "trueText") || !Object.hasOwn(record, "falseText") || !Object.hasOwn(record, "unknownText")) return false
  const operator = record.operator
  if (!isComparisonOperator(operator)) return false
  const value = record.value
  if (typeof value !== "number" || !Number.isFinite(value) || Math.abs(value) > 1e12) return false
  const texts = [record.trueText, record.falseText, record.unknownText]
  if (!texts.every(text => typeof text === "string" && text.length > 0 && text.length <= 256)) return false
  return new Set(texts.map(text => (text as string).toLowerCase())).size === 3
}

function validTextMap(params: unknown): params is TextMapParams {
  if(!params || typeof params!=='object' || Array.isArray(params) || Object.keys(params).length!==1 || !Object.hasOwn(params,'map'))return false
  const values=(params as SceneRecord).map
  if(!values || typeof values!=='object' || Array.isArray(values))return false
  const entries=Object.entries(values)
  return entries.length>0 && entries.length<=128 && entries.every(([key,value])=>key.length<=128 && typeof value==='string' && value.length<=256)
}

