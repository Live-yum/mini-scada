// Shared authored/compiled visibility contract. A bad, stale or malformed
// input never hides equipment. Compiler captures the point IDs, not the draft
// array itself, so the plan keeps the snapshot seen at compilation.
type SceneRecord = Record<string, unknown>
interface SceneSample { value: unknown; quality: string }
type SceneSamples = Record<string, SceneSample>
export interface VisibilityResult { readonly visible: boolean; readonly issue: string }
export interface VisibilityMultiPlan { kind: 'multi'; op: 'all' | 'any'; ids: readonly string[] }
export interface VisibilityComparePlan { kind: 'compare'; id: string; operator: string; value: number }
export interface VisibilityBoolPlan { kind: 'bool'; id: string }
export type VisibilityPlan = {kind:'invalid'} | VisibilityMultiPlan | VisibilityComparePlan | VisibilityBoolPlan

const operators: ReadonlySet<string> = new Set(['>', '>=', '<', '<=', '==', '!='])
export function isComparisonOperator(value: unknown): value is string {
  return typeof value === 'string' && operators.has(value)
}
export function compareNumericValue(value: number, operator: string, threshold: number): boolean {
  switch (operator) {
    case '>': return value > threshold
    case '>=': return value >= threshold
    case '<': return value < threshold
    case '<=': return value <= threshold
    case '==': return value === threshold
    default: return value !== threshold
  }
}

const isRecord = (value: unknown): value is SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value)
const emptyParams = (value: unknown) => value === undefined || (isRecord(value) && Object.keys(value).length === 0)
const INVALID = Object.freeze({kind:'invalid' as const})
export function compileVisibilityBinding(binding: unknown): VisibilityPlan {
  if (!isRecord(binding) || binding.property !== 'visible' || (binding.badPolicy !== undefined && binding.badPolicy !== 'placeholder')) return INVALID
  const {pointIds: ids, op, params} = binding
  if (!Array.isArray(ids)) return INVALID
  if (op === 'all' || op === 'any') {
    if (ids.length < 2 || ids.length > 16 || !emptyParams(params)) return INVALID
    const output = new Set<string>()
    for (const id of ids) {
      if (typeof id !== 'string' || !id || output.has(id)) return INVALID
      output.add(id)
    }
    return {kind:'multi', op, ids:Object.freeze([...output])}
  }
  if (ids.length !== 1 || typeof ids[0] !== 'string' || !ids[0]) return INVALID
  const id = ids[0]
  if (op === 'bool') return emptyParams(params) ? {kind:'bool',id} : INVALID
  if (op !== 'compare' || !isRecord(params) || Object.keys(params).length !== 2 ||
      !Object.hasOwn(params,'operator') || !Object.hasOwn(params,'value') ||
      !isComparisonOperator(params.operator) || typeof params.value !== 'number' ||
      !Number.isFinite(params.value) || Math.abs(params.value)>1e12) return INVALID
  return {kind:'compare',id,operator:params.operator,value:params.value}
}

const SHOWN=Object.freeze({visible:true,issue:''})
const HIDDEN=Object.freeze({visible:false,issue:''})
const UNSUPPORTED=Object.freeze({visible:true,issue:'存在未支持的绑定'})
const MULTI_QUALITY=Object.freeze({visible:true,issue:'多点可见性输入不可靠'})
const MULTI_TYPE=Object.freeze({visible:true,issue:'多点可见性要求布尔值'})
const BAD_QUALITY=Object.freeze({visible:true,issue:'可见性质量不可靠'})
const NUMBER_REQUIRED=Object.freeze({visible:true,issue:'可见性比较要求数值'})
const BOOL_REQUIRED=Object.freeze({visible:true,issue:'可见性绑定要求布尔值'})
function goodSample(samples:SceneSamples,id:string) {
  const sample=Object.hasOwn(samples,id) ? samples[id] : undefined
  return sample && typeof sample === 'object' && sample.quality === 'good' ? sample : undefined
}

export function evaluateVisibilityBinding(plan: VisibilityPlan, samples: SceneSamples): VisibilityResult {
  if (plan.kind === 'invalid') return UNSUPPORTED
  if (plan.kind === 'multi') {
    let all=true, any=false
    for (const id of plan.ids) {
      const sample=goodSample(samples,id)
      if (!sample) return MULTI_QUALITY
      if (typeof sample.value !== 'boolean') return MULTI_TYPE
      all=all && sample.value
      any=any || sample.value
    }
    return (plan.op==='all' ? all : any) ? SHOWN : HIDDEN
  }
  const sample=goodSample(samples,plan.id)
  if (!sample) return BAD_QUALITY
  if (plan.kind === 'compare') {
    if (typeof sample.value !== 'number' || !Number.isFinite(sample.value)) return NUMBER_REQUIRED
    return compareNumericValue(sample.value,plan.operator,plan.value) ? SHOWN : HIDDEN
  }
  if (typeof sample.value !== 'boolean') return BOOL_REQUIRED
  return sample.value ? SHOWN : HIDDEN
}
