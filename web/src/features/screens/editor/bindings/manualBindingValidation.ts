import { runtimeBlinkOverride, runtimeColorChain, runtimeFlowOverride, runtimeText } from '../../../../shared/scene/model/runtimeBindings'

import { numericBindingRegistry, type NumericAnimationProperty } from '../../../../shared/scene/model/bindingRegistry'

import {parsePositionRanges,supportsPosition} from '../../../../shared/scene/model/positionBinding'

export type AnimationProperty = 'rotation' | 'blink' | 'opacity' | 'level' | 'flow' | 'position' | 'spin'
export const ANIMATION_ORDER: readonly AnimationProperty[] = ['position', 'rotation', 'spin', 'blink', 'opacity', 'level', 'flow']
export const ANIMATION_LABEL: Record<AnimationProperty, string> = { rotation: '旋转', blink: '闪烁', opacity: '透明度', level: '液位', flow: '流动', position: '位置偏移', spin: '持续旋转' }
type RangeProperty = NumericAnimationProperty
export const ANIMATION_RANGE: Record<RangeProperty, { field: string; fallback: string; unknown: string; label: string; min: number; max: number; defaults: [number, number, number] }> = {
  rotation: { ...numericBindingRegistry.rotation.config, label: '角度（°）', defaults: [90, 0, 45] },
  opacity: { ...numericBindingRegistry.opacity.config, label: '透明度（0–1）', defaults: [1, 0.6, 0.3] },
  level: { ...numericBindingRegistry.level.config, label: '液位（0–1）', defaults: [0.5, 0, 0.2] },
}
export function isAnimationProperty(p: string): p is AnimationProperty {
  return (ANIMATION_ORDER as readonly string[]).includes(p)
}
export function supportsAnimation(p: AnimationProperty, type: string, geometry?:unknown): boolean {
  if(p==='spin')return type==='polyline'&&!!geometry&&typeof geometry==='object'&&!Array.isArray(geometry)&&(geometry as {closed?:unknown}).closed===true
  if (p === 'position') return supportsPosition(type)
  if (p === 'level') return type === 'rect'
  if (p === 'flow') return type === 'polyline'
  return ['rect', 'ellipse', 'text', 'polyline', 'image', 'group'].includes(type)
}

export interface ManualObject { id: string; type: string; geometry?: unknown; bindings: unknown[] }
export interface ManualPoint { id: string; type: string }
export interface ManualBindingInput { object: ManualObject; point: ManualPoint; property: string; op: string; paramsJSON: string }
export interface ManualBindingRule { op: string; params?: unknown }

// 复用真实渲染契约，编辑器无法写出运行时立即判为不支持的绑定。
export function validateManualBinding({ object, point, property, op, paramsJSON }: ManualBindingInput): ManualBindingRule {
  if (!object || !point || typeof point.id !== 'string') throw Error('请选择图元和测点')
  if (!Array.isArray(object.bindings)) throw Error('图元绑定格式无效')
  if (object.bindings.some(b => b && typeof b === 'object' && ((b as { property?: unknown }).property === property || (property === 'text' && (b as { property?: unknown }).property === 'value')))) throw Error('该属性已有绑定，请先修改原绑定')
  if (['x','y','width','height'].includes(property)) {
    if(op!=='identity'||!['rect','text','ellipse','image'].includes(object.type)||!['int32','float32','float64'].includes(point.type))throw Error('布局属性需要数值测点')
    return {op}
  }
  if (isAnimationProperty(property)) {
    const label = ANIMATION_LABEL[property]
    if (!supportsAnimation(property, object.type, object.geometry)) throw Error(property === 'level' ? '液位绑定需要矩形图元' : `图元不支持${label}`)
    if (property === 'flow' && op === 'signedFlow') {
      if (!['int32','float32','float64'].includes(point.type)) throw Error('带符号流向需要数值测点（不支持 int64）')
      if (paramsJSON.trim() && paramsJSON.trim() !== '{}') throw Error('带符号流向不接受参数')
      return {op}
    }
    const boolean = property === 'blink' || property === 'flow' || property === 'spin'
    if (boolean) {
      if (op !== 'bool' || point.type !== 'bool') throw Error(`${label}需要布尔测点`)
      if (paramsJSON.trim() && paramsJSON.trim() !== '{}') throw Error(`${label}不接受参数`)
      if(property==='spin')return {op}
      const rule = property === 'blink' ? runtimeBlinkOverride : runtimeFlowOverride
      if (rule([{bindings: [{property, op, pointIds: [point.id]}]}], {[point.id]: {quality: 'good', value: true}}).issue) throw Error(`${label}绑定无效`)
      return {op}
    }
    if (!['int32', 'float32', 'float64'].includes(point.type)) throw Error(`${label}需要数值测点（不支持 int64）`)
    if (op !== 'mapRange') throw Error(`${label}绑定操作无效`)
    if (new TextEncoder().encode(paramsJSON).length > 384 * 1024) throw Error('绑定参数过大')
    let params: unknown
    try { params = JSON.parse(paramsJSON) } catch { throw Error('参数 JSON 无效') }
    if(property==='position'){
      if(!parsePositionRanges(params))throw Error('位置区间或偏移无效')
      return {op,params}
    }
    if (!numericBindingRegistry[property].compile({property, op, pointIds: [point.id], params})) throw Error(`${label}区间或回退参数无效`)
    return {op, params}
  }
  if (property === 'visible') {
    if (op !== 'bool' || point.type !== 'bool') throw Error('可见性需要布尔测点')
    return {op: 'bool'}
  }
  if (property === 'text' && object.type !== 'text') throw Error('文本绑定需要文本图元')
  if (['identity', 'formatNumber', 'enumText', 'rangeColor'].includes(op) && point.type === 'int64') throw Error('当前实时链路无法保证 int64 精度，请选择其他类型测点')
  if ((op === 'formatNumber' || op === 'rangeColor') && !['int32', 'float32', 'float64'].includes(point.type)) throw Error('此绑定需要数值测点')
  if (op === 'enumColor' && point.type !== 'bool') throw Error('布尔颜色需要布尔测点')
  if (property === 'text' && op === 'identity') return {op}
  const maxParamsBytes = 384 * 1024
  if (new TextEncoder().encode(paramsJSON).length > maxParamsBytes) throw Error('绑定参数过大')
  let params: unknown
  try { params = JSON.parse(paramsJSON) } catch { throw Error('参数 JSON 无效') }
  if (new TextEncoder().encode(JSON.stringify(params)).length > maxParamsBytes) throw Error('绑定参数过大')
  const binding: Record<string, unknown> = {property, op, pointIds: [point.id], params}
  if (property === 'text' && ['formatNumber', 'enumText'].includes(op)) {
    const paramsObject = params as { map?: Record<string, unknown> } | null | undefined
    const value = op === 'formatNumber' ? 0 : Object.keys(paramsObject?.map || {})[0]
    const result = runtimeText(binding, {[point.id]: {quality: 'good', value}})
    if (result.issue) throw Error('文本绑定参数无效')
    return {op, params}
  }
  if (['fill', 'stroke'].includes(property) && op === 'rangeColor') {
    const result = runtimeColorChain([{bindings: [binding]}], {[point.id]: {quality: 'good', value: 0}}, object.type, (object.geometry || {}) as Record<string, unknown>)
    if (result.issue) throw Error('范围颜色参数或图元属性无效')
    return {op, params}
  }
  if (['fill', 'stroke'].includes(property) && op === 'enumColor') {
    const paramsObject = params as Record<string, unknown> | null | undefined
    if (!params || typeof params !== 'object' || Array.isArray(params) || Object.keys(params).length !== 3 || !['trueColor', 'falseColor', 'unknownColor'].every(key => Object.hasOwn(params as object, key) && typeof (params as Record<string, unknown>)[key] === 'string' && /^#[0-9a-f]{6}$/i.test((params as Record<string, unknown>)[key] as string)) || new Set([(paramsObject?.trueColor as string).toLowerCase(), (paramsObject?.falseColor as string).toLowerCase(), (paramsObject?.unknownColor as string).toLowerCase()]).size !== 3) throw Error('布尔颜色需要三个不同的六位颜色')
    const result = runtimeColorChain([{bindings: [binding]}], {[point.id]: {quality: 'good', value: true}}, object.type, (object.geometry || {}) as Record<string, unknown>)
    if (result.issue) throw Error('布尔颜色参数或图元属性无效')
    return {op, params}
  }
  throw Error('不支持此绑定操作')
}
