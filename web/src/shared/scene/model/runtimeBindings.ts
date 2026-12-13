import {compileMultiTextBinding,evaluateMultiTextBinding,type MultiTextResult} from './multiTextBinding'
export type {MultiTextResult} from './multiTextBinding'
import {compileColorBinding,evaluateColorBinding,type ColorValueResult} from './colorBinding'
import {compileScalarTextBinding,evaluateScalarTextBinding} from './scalarTextBinding'
import { createPipeFlowEvaluation } from './pipeFlow'
import {compileBooleanAnimation,compileFlowBinding,observeFlowBinding} from './motionBinding'
import {numericBindingRegistry,type NumericAnimationProperty} from './bindingRegistry'
// 运行态只接受一个有意的、不可执行的绑定子集。未知参数与不支持的质量策略不会被
// 解释成默认值：配置可能来自另一个系统，静默套用默认值会把故障显示成正常数据。
//
// 场景 JSON 与采样快照都是外部数据：统一用宽松记录类型接收，访问具体字段前先做
// 运行时校验收窄，绝不把输入当作可信结构。
type SceneRecord = Record<string, unknown>
interface SceneSample { value: unknown; quality: string }
type SceneSamples = Record<string, SceneSample>

export interface OpacityOverrideResult { override: number | null; issue: string }
export interface RotationOverrideResult { override: number | null; issue: string }
export interface LevelOverrideResult { override: number | null; issue: string }
export interface BlinkOverrideResult { blink: boolean; issue: string }
export interface FlowOverrideResult { flow: boolean; issue: string; direction?: -1 | 1 }

const isRecord = (value: unknown): value is SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value)

export function runtimeMultiText(binding:SceneRecord,samples:SceneSamples):MultiTextResult {
  return evaluateMultiTextBinding(compileMultiTextBinding(binding),samples)
}

export function runtimeText(binding: SceneRecord, samples: SceneSamples): {text:string;issue:string} {
  return evaluateScalarTextBinding(compileScalarTextBinding(binding),samples)
}

function colorValue(binding: SceneRecord, samples: SceneSamples): ColorValueResult {
  return evaluateColorBinding(compileColorBinding(binding),samples)
}

// 流动绑定驱动虚线动画，失败策略与闪烁相同：只有可靠的真值才启动动画，其余情况停止
// 并报告原因，避免把未知状态显示为正常流动。
export function runtimeFlowOverride(objects: SceneRecord[], samples: SceneSamples): FlowOverrideResult {
  const evaluator = createPipeFlowEvaluation()
  for (const object of objects) {
    const bindings = Array.isArray(object.bindings) ? object.bindings : []
    const matches = bindings.filter((b): b is SceneRecord => isRecord(b) && b.property === "flow")
    if (matches.length > 1) { evaluator.issue("存在重复的流动绑定"); continue }
    if (!matches.length) continue
    observeFlowBinding(evaluator,compileFlowBinding(matches[0]),samples)
  }
  return evaluator.result()
}

// 闪烁绑定是布尔且失败安全的：数据源不可靠时停止动画（false），不在未知数据上闪烁。
// 祖先的闪烁作用于后代；任一相关对象的有效真值即可点亮。
export function runtimeBlinkOverride(objects: SceneRecord[], samples: SceneSamples): BlinkOverrideResult {
  let blink = false, found = false
  const issues = new Set<string>()
  for (const object of objects) {
    const bindings = Array.isArray(object.bindings) ? object.bindings : []
    const matches = bindings.filter((b): b is SceneRecord => isRecord(b) && b.property === "blink")
    if (matches.length > 1) { found = true; issues.add("存在重复的闪烁绑定"); continue }
    if (!matches.length) continue
    found = true
    const plan = compileBooleanAnimation(matches[0])
    if (plan.kind==='invalid') { issues.add("存在未支持的闪烁绑定"); continue }
    const sample = Object.hasOwn(samples,plan.id)?samples[plan.id]:undefined
    if (!sample || typeof sample !== "object" || sample.quality !== "good") { issues.add("闪烁质量不可靠"); continue }
    if (typeof sample.value !== "boolean") { issues.add("闪烁绑定要求布尔值"); continue }
    if (sample.value) blink = true
  }
  if (!found) return { blink: false, issue: "" }
  return { blink, issue: [...issues].join("、") }
}

// Direct inspection and the compiled scene use the same numeric range rule.
const invalidRangePlan=Object.freeze({kind:'invalid' as const})
type NumericSelection=Parameters<typeof numericBindingRegistry.rotation.evaluate>[0][number]
function runtimeNumericOverride(property:NumericAnimationProperty,objects:SceneRecord[],samples:SceneSamples) {
  const rule=numericBindingRegistry[property]
  const selected:NumericSelection[]=[]
  for(const object of objects) {
    const bindings=Array.isArray(object.bindings)?object.bindings:[]
    let count=0, binding:SceneRecord|null=null
    for(const entry of bindings) {
      if(!isRecord(entry)||entry.property!==property)continue
      if(++count===1)binding=entry
    }
    if(count!==0)selected.push({count,plan:binding&&count===1?rule.compile(binding)??invalidRangePlan:null})
  }
  return rule.evaluate(selected,samples)
}

export function runtimeLevelOverride(objects:SceneRecord[],samples:SceneSamples):LevelOverrideResult {
  return runtimeNumericOverride('level',objects,samples)
}
export function runtimeRotationOverride(objects:SceneRecord[],samples:SceneSamples):RotationOverrideResult {
  return runtimeNumericOverride('rotation',objects,samples)
}
export function runtimeOpacityOverride(objects:SceneRecord[],samples:SceneSamples):OpacityOverrideResult {
  return runtimeNumericOverride('opacity',objects,samples)
}

export function runtimeColorChain(objects: SceneRecord[], samples: SceneSamples, shapeType: string, geometry: SceneRecord): { overrides: Record<string, string>; issue: string } {
  const overrides: Record<string, string> = {}, issues = new Set<string>()
  for (const property of ['fill','stroke']) {
    let chosen: string | null = null, unknown: string | null = null, invalid = false, found = false
    for (const object of objects) {
      const bindings = Array.isArray(object.bindings) ? object.bindings : []
      const matches = bindings.filter((b): b is SceneRecord => isRecord(b) && b.property === property)
      if (matches.length > 1) { found = true; invalid = true; issues.add('存在重复的颜色绑定'); continue }
      if (!matches.length) continue
      found = true
      const result = colorValue(matches[0], samples)
      if (result.issue) { if(result.unknown && unknown===null)unknown=result.color as string;else if(!result.unknown)invalid=true;issues.add(result.issue) }
      else if (chosen === null) chosen = result.color
    }
    if (!found) continue
    const supported = property === 'fill'
      ? ['rect','ellipse','text'].includes(shapeType) || (shapeType === 'polyline' && geometry.closed === true)
      : ['rect','ellipse','polyline'].includes(shapeType)
    if (!supported) { issues.add('图元不支持该颜色属性'); continue }
    if (unknown !== null) overrides[property] = unknown
    else if (!invalid && chosen !== null) overrides[property] = chosen
  }
  return {overrides,issue:[...issues].join('、')}
}
