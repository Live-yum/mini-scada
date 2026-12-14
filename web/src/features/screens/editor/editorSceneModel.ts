// 可视化编辑器的纯场景读模型。不依赖 Vue、DOM 或 Leafer，
// 因此标签、行构建器与过滤器可直接在 Node 测试中复用。
import { objectDisplayable, objectDisplayBox, objectInspectable, objectReadonly, withEditorSceneLookup } from './editorCapabilities'

/**
 * 场景 JSON 记录的宽松类型：字段由服务端与编辑器共同维护。
 * 访问具体字段前先用 isRecord/record 收窄；未声明字段一律视为 unknown。
 */
export type SceneRecord = Record<string, unknown>

const obj = (value: unknown): SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as SceneRecord : {}

export function record(value: unknown): SceneRecord { return obj(value) }
export function isRecord(value: unknown): value is SceneRecord { return value !== null && typeof value === 'object' && !Array.isArray(value) }
export function num(value: unknown, fallback = 0): number { return typeof value === 'number' && Number.isFinite(value) && Math.abs(value) <= 100000 ? value : fallback }
const hexColor = /^#(?:[a-f\d]{3}|[a-f\d]{4}|[a-f\d]{6}|[a-f\d]{8})$/i
export function color(value: unknown, fallback: string): string { return typeof value === 'string' && (hexColor.test(value) || ['black', 'white', 'transparent'].includes(value)) ? value : fallback }

export const ANIMATION_PROPERTIES: string[] = ['blink', 'flow', 'level', 'rotation', 'opacity', 'position']
export const TYPE_LABELS: Record<string, string> = { rect: '矩形', ellipse: '椭圆', text: '文本', polyline: '折线', image: '图片', group: '组合' }
export const PROPERTY_LABELS: Record<string, string> = { x:'横坐标',y:'纵坐标',width:'宽度',height:'高度',text: '文本', value: '数值文本', visible: '显隐', fill: '填充颜色', stroke: '描边颜色', level: '液位', rotation: '旋转', opacity: '透明度', blink: '闪烁', flow: '流动', position: '位置偏移' }

export function typeLabel(value: unknown): string { const key = String(value ?? ''); return TYPE_LABELS[key] || (key || '未知') }
export function shortId(value: unknown): string { const text = String(value ?? ''); return text.length > 12 ? text.slice(0, 8) + '…' : text }
export function bindingCount(object: unknown): number { const bindings = record(object).bindings; return Array.isArray(bindings) ? bindings.length : 0 }
export function actionCount(object: unknown): number { const actions = record(object).actions; return Array.isArray(actions) ? actions.length : 0 }
export function propertyLabel(value: unknown): string { const key = String(value ?? ''); return PROPERTY_LABELS[key] || key || '未知属性' }
export function pointIdsText(binding: unknown): string { const pointIds = record(binding).pointIds; const ids = Array.isArray(pointIds) ? pointIds.map(String) : []; return ids.length ? ids.join('、') : '—' }
export function bindingParamsText(binding: unknown): string { const params = record(binding).params; if (params === undefined) return '（无参数）'; try { return JSON.stringify(params) } catch { return '参数无法显示' } }
export function actionText(action: unknown): string { try { return JSON.stringify(action) } catch { return '动作无法显示' } }

// 左侧资源面板共用的客户端过滤器：查询词按给定字段做大小写不敏感匹配，
// 与原内联实现一致。
export function filterByQuery<T = SceneRecord>(items: T[], query: unknown, fields: string[] = ['label', 'meta', 'key']): T[] {
  const text = String(query ?? '').trim().toLowerCase()
  if (!text) return Array.isArray(items) ? [...items] : []
  return (Array.isArray(items) ? items : []).filter(item => fields.some(field => String(record(item)[field] ?? '').toLowerCase().includes(text)))
}

export function filterScreens(screens: Array<{ id: string; name: string }> | unknown, query: unknown): Array<{ id: string; name: string }> {
  const text = String(query ?? '').trim().toLowerCase()
  return (Array.isArray(screens) ? screens : []).filter(item => !text || String(record(item).name).toLowerCase().includes(text) || String(record(item).id).includes(text))
}

// 图层顺序索引，用于按“图层序 + z”排序图元行/图形。
export function layerOrderMap(scene: unknown): Map<string, number> {
  const map = new Map<string, number>()
  const layers = Array.isArray(record(scene).layers) ? record(scene).layers as unknown[] : []
  layers.forEach((layer, index) => map.set(String(record(layer).id), index))
  return map
}

export function objectDepth(object: SceneRecord, byID: Map<string, SceneRecord>): number {
  let depth = 0
  let cursor: SceneRecord | undefined = object
  const seen = new Set<string>()
  while (cursor && typeof cursor.parentId === 'string' && depth < 32) {
    const parentId = cursor.parentId
    if (seen.has(parentId)) break
    seen.add(parentId)
    const parent = byID.get(parentId)
    if (!parent) break
    depth++
    cursor = parent
  }
  return depth
}

export interface EditorObjectRow {
  object: SceneRecord
  depth: number
  selected: boolean
  displayable: boolean
  inspectable: boolean
  readonly: boolean
}

export interface EditorLayerRow {
  /** 图层行约定：Scene 图层带 id，行构建器用 String 兜底展示。 */
  layer: SceneRecord & { id: string }
  objects: EditorObjectRow[]
}

// 扁平图元行（下方面板“列表”页签），按图层序再按 z 排序。
export function objectRows(scene: unknown, selectedIds: string[]): EditorObjectRow[] {
  const objects = Array.isArray(record(scene).objects) ? (record(scene).objects as unknown[]).filter(isRecord) : []
  const byID = new Map<string, SceneRecord>()
  for (const object of objects) byID.set(String(object.id), object)
  const order = layerOrderMap(scene)
  const selected = new Set(Array.isArray(selectedIds) ? selectedIds : [])
  const sorted = [...objects].sort((a, b) => Number(order.get(String(a.layerId)) ?? 0) - Number(order.get(String(b.layerId)) ?? 0) || num(a.z) - num(b.z))
  return withEditorSceneLookup(scene, () => sorted.map(object => ({
    object,
    depth: objectDepth(object, byID),
    selected: selected.has(String(object.id)),
    displayable: objectDisplayable(scene, object),
    inspectable: objectInspectable(scene, object),
    readonly: objectReadonly(scene, object),
  })))
}

// 图层卡片（下方面板“图层”页签）：每个图层附带其有序图元行。
export function layerRows(scene: unknown, selectedIds: string[], rows = objectRows(scene, selectedIds)): EditorLayerRow[] {
  const layers = Array.isArray(record(scene).layers) ? (record(scene).layers as unknown[]).filter(isRecord) : []
  const byLayer = new Map<string, EditorObjectRow[]>()
  for (const row of rows) {
    const key = String(row.object.layerId)
    const layerRows = byLayer.get(key)
    if (layerRows) layerRows.push(row)
    else byLayer.set(key, [row])
  }
  return layers.map(layer => ({ layer: layer as EditorLayerRow['layer'], objects: byLayer.get(String(layer.id)) ?? [] }))
}
