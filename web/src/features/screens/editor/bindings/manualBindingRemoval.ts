import { runtimeText, runtimeColorChain } from '../../../../shared/scene/model/runtimeBindings'
import { isAnimationProperty, validateManualBinding } from './manualBindingValidation'
import { runtimeVisibility } from '../../../../shared/scene/model/runtimeVisibility'

export interface ManualBindingRemoval { valid: boolean; message: string; preview: string }

// 仅对单个对象上一个语义明确的绑定提供移除；未知或重复的语义必须回到 Scene JSON 人工核对。
export function inspectManualBindingRemoval(scene: unknown, objectId: string, property: string): ManualBindingRemoval {
  const invalid = (message: string): ManualBindingRemoval => ({ valid: false, message, preview: '' })
  const stage = scene as { objects?: unknown }
  if (!scene || typeof scene !== 'object' || Array.isArray(scene) || !Array.isArray(stage.objects) || typeof objectId !== 'string' || !objectId || typeof property !== 'string' || !property) return invalid('请选择图元和绑定属性')
  const objects = (stage.objects as unknown[]).filter(o => o && typeof o === 'object' && !Array.isArray(o) && (o as { id?: unknown }).id === objectId)
  if (objects.length !== 1) return invalid('图元不存在或存在歧义，请核对 Scene JSON')
  const object = objects[0] as { type?: unknown; geometry?: unknown; bindings?: unknown }
  const bindings = object.bindings
  if (!Array.isArray(bindings) || bindings.some(b => !b || typeof b !== 'object' || Array.isArray(b) || typeof (b as { property?: unknown }).property !== 'string' || !(b as { property?: unknown }).property)) return invalid('绑定结构不明确，请核对 Scene JSON')
  const alias = (p: unknown): unknown => p === 'text' || p === 'value' ? 'text' : p
  const matches = (bindings as unknown[]).filter(b => alias((b as { property?: unknown }).property) === alias(property))
  const preview = JSON.stringify(matches.length === 1 ? matches[0] : matches, null, 2)
  const fail = (message: string): ManualBindingRemoval => ({ valid: false, message, preview })
  if (matches.length !== 1 || (matches[0] as { property?: unknown }).property !== property) return fail('绑定不存在或属性语义重复，请核对 Scene JSON')
  const b = matches[0] as Record<string, unknown>
  const pointIds = b.pointIds
  if (!Object.keys(b).every(k => ['id', 'property', 'op', 'pointIds', 'params', 'badPolicy', 'transformScript'].includes(k)) || (b.id !== undefined && (typeof b.id !== 'string' || new TextEncoder().encode(b.id).length > 256)) || !Array.isArray(pointIds) || pointIds.length !== 1 || typeof pointIds[0] !== 'string' || !/^[0-9a-f]{32}$/.test(pointIds[0] as string) || (b.badPolicy !== undefined && b.badPolicy !== 'placeholder')) return fail('绑定包含未知字段或不支持的语义，请核对 Scene JSON')
  const samples: Record<string, { quality: string; value: unknown }> = { [pointIds[0] as string]: { quality: 'good', value: true } }
  let valid = false
  const objectType = object.type
  if(['x','y','width','height'].includes(String(b.property)))valid=b.op==='identity'&&b.params===undefined
  else if (isAnimationProperty(String(b.property))) {
    try {
      validateManualBinding({object:{id:objectId,type:String(objectType),geometry:object.geometry,bindings:[]}, point:{id:pointIds[0],type:b.property==='blink'||b.property==='flow'||b.property==='spin'?'bool':'float64'}, property:String(b.property), op:String(b.op), paramsJSON: b.params===undefined ? '' : JSON.stringify(b.params)})
      valid = true
    } catch { /* Preserve unsupported imports. */ }
  } else if (b.property === 'visible' && ['rect', 'ellipse', 'text', 'polyline', 'image', 'group'].includes(objectType as string)) valid = !runtimeVisibility(b, samples).issue
  else if (['text', 'value'].includes(b.property as string) && objectType === 'text' && ['identity', 'formatNumber', 'enumText'].includes(b.op as string)) {
    const params = b.params as { map?: Record<string, unknown> } | null | undefined
    samples[pointIds[0] as string].value = b.op === 'formatNumber' ? 0 : b.op === 'enumText' ? Object.keys(params?.map || {})[0] : 'x'
    valid = !runtimeText(b, samples).issue
  } else if (['fill', 'stroke'].includes(b.property as string) && ['enumColor', 'rangeColor'].includes(b.op as string)) {
    samples[pointIds[0] as string].value = b.op === 'rangeColor' ? 0 : true
    // 分组颜色由子图元继承；用一个同时支持填充与描边的代表性图元校验规则。
    valid = !runtimeColorChain([{ bindings: [b] }], samples, objectType === 'group' ? 'rect' : objectType as string, (object.geometry || {}) as Record<string, unknown>).issue
  }
  return valid ? { valid: true, message: '', preview } : fail('绑定规则或图元属性不受支持，请核对 Scene JSON')
}
