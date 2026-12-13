// BindingRegistry, first slice: authored numeric animation mapRange operators.
// Only checked-in code is executable. A scene supplies data and selects an
// existing property/operator; it cannot register callbacks or expressions.
export type NumericAnimationProperty = 'rotation' | 'level' | 'opacity'
type RecordValue = Record<string, unknown>
export interface NumericBindingRange { min: number; max: number; value: number }
export interface NumericBindingPlan {
  kind: 'eval'
  id: string
  ranges: NumericBindingRange[]
  defaultValue: number
  unknownValue: number
}
type Selection = { count: number; plan: NumericBindingPlan | { kind: 'invalid' } | null }
type Samples = Record<string, { value: unknown; quality: string }>
interface Evaluation { override: number | null; issue: string }
interface RangeConfig {
  field: string
  fallback: string
  unknown: string
  min: number
  max: number
  label: string
}
interface NumericBindingOperator {
  readonly type: 'mapRange'
  readonly config: Readonly<RangeConfig>
  compile(binding: unknown): NumericBindingPlan | null
  evaluate(items: readonly (Selection | null)[], samples: Samples): Evaluation
}

const isRecord = (value: unknown): value is RecordValue => value !== null && typeof value === 'object' && !Array.isArray(value)
const bounded = (value: unknown, min: number, max: number): value is number =>
  typeof value === 'number' && Number.isFinite(value) && value >= min && value <= max
const EMPTY: Evaluation = Object.freeze({ override: null, issue: '' })
function addIssue(issues: string[] | null, issue: string): string[] {
  if (issues === null) return [issue]
  if (!issues.includes(issue)) issues.push(issue)
  return issues
}

function numericOperator(property: NumericAnimationProperty, input: RangeConfig): NumericBindingOperator {
  const config = Object.freeze(input)
  const {field, fallback, unknown, min, max, label} = config
  const duplicate = `存在重复的${label}绑定`, invalid = `存在未支持的${label}绑定`
  const badQuality = `${label}质量不可靠`, badType = `${label}绑定要求数值`
  return Object.freeze({
    type: 'mapRange' as const,
    config,
    compile(binding: unknown): NumericBindingPlan | null {
      if (!isRecord(binding) || binding.property !== property || binding.op !== 'mapRange' ||
          (binding.badPolicy !== undefined && binding.badPolicy !== 'placeholder')) return null
      const ids = binding.pointIds
      if (!Array.isArray(ids) || ids.length !== 1 || typeof ids[0] !== 'string' || ids[0] === '') return null
      const params = binding.params
      if (!isRecord(params) || Object.keys(params).length !== 3 || !Object.hasOwn(params,'ranges') ||
          !Object.hasOwn(params,fallback) || !Object.hasOwn(params,unknown)) return null
      const {ranges} = params
      const defaultValue = params[fallback], unknownValue = params[unknown]
      if (!Array.isArray(ranges) || ranges.length < 1 || ranges.length > 64 ||
          !bounded(defaultValue,min,max) || !bounded(unknownValue,min,max) || defaultValue === unknownValue) return null
      const compiled: NumericBindingRange[] = []
      for (const range of ranges) {
        if (!isRecord(range) || Object.keys(range).length !== 3 || !Object.hasOwn(range,'min') ||
            !Object.hasOwn(range,'max') || !Object.hasOwn(range,field)) return null
        const low = range.min, high = range.max, value = range[field]
        if (!bounded(low,-1e12,1e12) || !bounded(high,-1e12,1e12) || low >= high || !bounded(value,min,max)) return null
        compiled.push({ min: low, max: high, value })
      }
      return { kind: 'eval', id: ids[0], ranges: compiled, defaultValue, unknownValue }
    },
    evaluate(items: readonly (Selection | null)[], samples: Samples): Evaluation {
      let override: number | null = null, unknownValue: number | null = null, found = false
      let issues: string[] | null = null
      for (const selected of items) {
        if (!selected) continue
        found = true
        if (selected.count > 1) { issues = addIssue(issues, duplicate); continue }
        const plan = selected.plan
        if (plan === null) continue
        if (plan.kind === 'invalid') { issues = addIssue(issues, invalid); continue }
        const sample = Object.hasOwn(samples, plan.id) ? samples[plan.id] : undefined
        if (!sample || sample.quality !== 'good') { unknownValue ??= plan.unknownValue; issues = addIssue(issues, badQuality); continue }
        const numeric = sample.value
        if (typeof numeric !== 'number' || !Number.isFinite(numeric)) { unknownValue ??= plan.unknownValue; issues = addIssue(issues, badType); continue }
        let resolved = plan.defaultValue
        for (const range of plan.ranges) if (numeric >= range.min && numeric < range.max) { resolved = range.value; break }
        override ??= resolved
      }
      return found ? { override: unknownValue ?? override, issue: issues === null ? '' : issues.join('、') } : EMPTY
    },
  })
}

export const numericBindingRegistry: Readonly<Record<NumericAnimationProperty, NumericBindingOperator>> = Object.freeze({
  rotation: numericOperator('rotation', {field:'degrees',fallback:'defaultDegrees',unknown:'unknownDegrees',min:-3600,max:3600,label:'旋转'}),
  level: numericOperator('level', {field:'level',fallback:'defaultLevel',unknown:'unknownLevel',min:0,max:1,label:'液位'}),
  opacity: numericOperator('opacity', {field:'opacity',fallback:'defaultOpacity',unknown:'unknownOpacity',min:0,max:1,label:'透明度'}),
})

export function isNumericAnimationProperty(value: string): value is NumericAnimationProperty {
  return Object.hasOwn(numericBindingRegistry, value)
}
