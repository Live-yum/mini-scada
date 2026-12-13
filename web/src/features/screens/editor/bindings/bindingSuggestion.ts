// 绑定建议：候选/测点与图元的唯一、类型兼容匹配方案（计划 §7）。
// BindingCandidates 与测点浏览面板共用同一套规则。
import type { Point } from '../../../../shared/api/client'

export interface BindingSuggestionRule {
  property: 'text' | 'visible'
  op: string
  paramsJSON: string
}

export interface BindingSuggestion {
  rule?: BindingSuggestionRule
  label: string
  reason?: string
}

type BindingLike = { property?: unknown }
type ObjectLike = { id?: unknown; type?: unknown; bindings?: unknown } | null | undefined

export function suggestBinding(point: Pick<Point, 'type'>, object: ObjectLike): BindingSuggestion {
  if (!object || typeof object.id !== 'string') return { label: '', reason: '未选择图元' }
  const bindings: BindingLike[] = Array.isArray(object.bindings) ? (object.bindings as unknown[]).filter((b): b is BindingLike => !!b && typeof b === 'object') : []
  const taken = (property: string) => bindings.some(b => b.property === property)
  const type = String(point.type || '')
  const objectType = String(object.type || '')
  if (type === 'bool' && objectType !== 'text') {
    if (taken('visible')) return { label: '', reason: '可见性已有绑定' }
    return { rule: { property: 'visible', op: 'bool', paramsJSON: '' }, label: '可见性 ← 布尔' }
  }
  if (objectType === 'text' && !taken('text')) {
    if (type === 'int64') return { label: '', reason: 'int64 精度受限，请手动绑定' }
    if (['int32', 'float32', 'float64'].includes(type)) return { rule: { property: 'text', op: 'formatNumber', paramsJSON: '{"decimals":2,"suffix":""}' }, label: '文本 ← 数值(2位小数)' }
    return { rule: { property: 'text', op: 'identity', paramsJSON: '' }, label: '文本 ← 直显' }
  }
  return { label: '', reason: taken('text') ? '文本已有绑定' : '类型不兼容，请手动绑定' }
}
