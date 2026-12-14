// 图元式编辑器真实可插入的图标与图库预设。
// 每个预设只由 Scene schema 已支持的基础图元（rect / ellipse / text / polyline）
// 组成，插入后是普通可编辑对象——没有隐藏分组、没有位图占位资源、不引入新的
// 后端依赖。insertEditorPreset() 是纯函数且防御式：非法预设整体拒绝，
// 不产出半合法草稿。
import type { SceneRecord } from '../../features/screens/editor/editorSceneModel'

const LIMIT = 100000
// Align insertion with the published Scene object budget (backend still validates).
const MAX_OBJECTS = 10000
const HEX = /^#[0-9a-f]{6}$/i
const STYLE_KEYS = ["fill", "stroke", "strokeWidth", "fontSize", "opacity"]
const COLORS: Record<string, string> = {
  ink: "#172b3a",
  line: "#476b86",
  soft: "#d9eafa",
  accent: "#2f6fed",
  water: "#4fa3e3",
  warn: "#d92b4b",
  sun: "#f5c542",
  brown: "#8a6d1d",
  flame: "#f08a24",
  steel: "#9db8cc",
}

// 图标条目按参考站图标族渲染为单色（#2c2c2c 墨色 + 浅灰填充），
// 与图库/组件面板的单色命令图形保持同族
const MONO = {
  ink: "#2c2c2c",   // 描边与实心部件
  fill: "#f2f2f2",  // 主体浅灰填充
  shade: "#d9d9d9", // 次级部件
}

export interface EditorPresetPrimitive {
  type: string
  name?: string
  x?: number
  y?: number
  width?: number
  height?: number
  points?: Array<{ x: number; y: number }>
  closed?: boolean
  text?: string
  style?: Record<string, unknown>
}

export interface EditorPreset {
  key: string
  label: string
  glyph: string
  kind: 'icon' | 'gallery'
  meta?: string
  origin?: { x: number; y: number }
  objects: EditorPresetPrimitive[]
  /** 可选：优先使用的图层（不在预设契约内，但插入时读取）。 */
  layerId?: string
}

export interface InsertPresetResult {
  scene: SceneRecord
  objectIds: string[]
}

interface EditorPresetSeed {
  key: string
  label: string
  glyph: string
  origin?: { x: number; y: number }
  meta?: string
  objects: EditorPresetPrimitive[]
}

function isObject(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value)
}

function isColor(value: unknown): boolean {
  return typeof value === "string" && (HEX.test(value) || value === "transparent")
}

function isStyle(style: unknown): boolean {
  if (!isObject(style)) return false
  const s = style as Record<string, unknown>
  for (const key of Object.keys(s)) if (!STYLE_KEYS.includes(key)) return false
  if (s.fill !== undefined && !isColor(s.fill)) return false
  if (s.stroke !== undefined && !isColor(s.stroke)) return false
  if (s.strokeWidth !== undefined && (!Number.isFinite(s.strokeWidth) || (s.strokeWidth as number) < 0 || (s.strokeWidth as number) > 64)) return false
  if (s.opacity !== undefined && (typeof s.opacity !== "number" || !Number.isFinite(s.opacity) || s.opacity < 0 || s.opacity > 1)) return false
  if (s.fontSize !== undefined && (!Number.isInteger(s.fontSize) || (s.fontSize as number) < 1 || (s.fontSize as number) > 512)) return false
  return true
}

function rect(x: number, y: number, width: number, height: number, style: Record<string, unknown>): EditorPresetPrimitive {
  return { type: "rect", x, y, width, height, style }
}
function ellipse(x: number, y: number, width: number, height: number, style: Record<string, unknown>): EditorPresetPrimitive {
  return { type: "ellipse", x, y, width, height, style }
}
function polyline(x: number, y: number, points: Array<{ x: number; y: number }>, style: Record<string, unknown>, closed = false): EditorPresetPrimitive {
  return { type: "polyline", x, y, points, style, ...(closed ? { closed: true } : {}) }
}
function text(x: number, y: number, width: number, height: number, value: string, fontSize = 13): EditorPresetPrimitive {
  return { type: "text", x, y, width, height, text: value, style: { fill: COLORS.ink, fontSize } }
}

function primitiveToObject(raw: unknown, id: string, layerId: string, z: number, originX: number, originY: number): SceneRecord | null {
  if (!isObject(raw)) return null
  const p = raw as unknown as EditorPresetPrimitive
  const x = typeof p.x === "number" && Number.isFinite(p.x) ? p.x : 0
  const y = typeof p.y === "number" && Number.isFinite(p.y) ? p.y : 0
  const style = isObject(p.style) ? { ...p.style } : {}
  if (!isStyle(style)) return null
  const round = (value: number): number => Math.round(value * 1000) / 1000
  const base: SceneRecord = {
    id,
    layerId,
    z,
    ...(typeof p.name==="string"&&p.name.length<=40&&/^[^\p{Cc}\p{Cf}<>]+$/u.test(p.name)?{name:p.name}:{}),
    transform: [1, 0, 0, 1, round(originX + x), round(originY + y)],
    bindings: [],
    actions: [],
  }
  if (p.type === "rect" || p.type === "ellipse") {
    const width = p.width, height = p.height
    if (!Number.isFinite(width) || !Number.isFinite(height) || (width as number) <= 0 || (height as number) <= 0 || (width as number) > LIMIT || (height as number) > LIMIT) return null
    return { ...base, type: p.type, geometry: { width, height }, style }
  }
  if (p.type === "text") {
    if (typeof p.text !== "string" || !p.text.trim() || p.text.length > 1000) return null
    const width = p.width, height = p.height
    if (!Number.isFinite(width) || !Number.isFinite(height) || (width as number) <= 0 || (height as number) <= 0 || (width as number) > LIMIT || (height as number) > LIMIT) return null
    return { ...base, type: "text", geometry: { width, height, text: p.text }, style }
  }
  if (p.type === "polyline") {
    if (!Array.isArray(p.points) || p.points.length < 2 || p.points.length > 1000) return null
    const points: Array<{ x: number; y: number }> = []
    for (const item of p.points) {
      if (!isObject(item)) return null
      const px = item.x, py = item.y
      if (!Number.isFinite(px) || !Number.isFinite(py) || Math.abs(px as number) > LIMIT || Math.abs(py as number) > LIMIT) return null
      points.push({ x: px as number, y: py as number })
    }
    const xs = points.map((point) => point.x), ys = points.map((point) => point.y)
    const minX = Math.min(...xs), minY = Math.min(...ys)
    const width = Math.max(1, Math.round((Math.max(...xs) - minX) * 1000) / 1000)
    const height = Math.max(1, Math.round((Math.max(...ys) - minY) * 1000) / 1000)
    const local = points.map((point) => ({ x: point.x - minX, y: point.y - minY }))
    const transform = [1, 0, 0, 1, round(originX + x + minX), round(originY + y + minY)]
    return {
      ...base,
      transform,
      type: "polyline",
      geometry: { width, height, points: local, ...(p.closed ? { closed: true } : {}) },
      style,
    }
  }
  return null
}

function editableLayerId(scene: SceneRecord, preferred: unknown): string {
  const layers: unknown[] = Array.isArray(scene.layers) ? scene.layers as unknown[] : []
  const candidate = (layer: unknown): boolean => isObject(layer) && typeof layer.id === "string" && !!layer.id && layer.visible !== false && layer.locked !== true
  if (typeof preferred === "string" && preferred && layers.some((layer) => candidate(layer) && (layer as Record<string, unknown>).id === preferred)) return preferred
  const first = layers.find(candidate)
  return first ? (first as Record<string, unknown>).id as string : ""
}

// Validate the complete batch before the editor mutates its current document.
// No copy or serialization of existing scene records.
export function buildEditorPresetAppend(scene: unknown, preset: unknown, baseId: string): SceneRecord[] | null {
  if (!isObject(scene) || !isObject(preset)) return null
  const s = scene as SceneRecord
  const p = preset as unknown as EditorPreset
  if (!Array.isArray(s.objects) || !Array.isArray(s.layers) || s.layers.length === 0) return null
  if (typeof baseId !== "string" || !/^[a-z]+-[0-9a-f]{8,40}$/.test(baseId)) return null
  const primitives = Array.isArray(p.objects) ? p.objects : []
  if (primitives.length === 0 || primitives.length > 64) return null
  if ((s.objects as unknown[]).length + primitives.length > MAX_OBJECTS) return null
  const layerId = editableLayerId(s, typeof p.layerId === "string" ? p.layerId : "")
  if (!layerId) return null
  const ids = primitives.map((_, index) => baseId + "-" + (index + 1))
  const newIDs = new Set(ids)
  let z = 0
  for (const object of s.objects as unknown[]) {
    if (object && newIDs.has((object as Record<string, unknown>).id as string)) return null
    if (object && typeof (object as Record<string, unknown>).z === "number" && Number.isFinite((object as Record<string, unknown>).z)) z = Math.max(z, (object as Record<string, unknown>).z as number)
  }
  const rawOrigin = isObject(p.origin) ? p.origin as { x?: unknown; y?: unknown } : {} as { x?: unknown; y?: unknown }
  const stagger = ((s.objects as unknown[]).length % 8) * 14
  const originX = (Number.isFinite(rawOrigin.x) ? rawOrigin.x as number : 80) + stagger
  const originY = (Number.isFinite(rawOrigin.y) ? rawOrigin.y as number : 80) + stagger
  const inserted: SceneRecord[] = []
  for (let index = 0; index < primitives.length; index++) {
    const object = primitiveToObject(primitives[index], ids[index], layerId, z + index + 1, originX, originY)
    if (!object) return null
    inserted.push(object)
  }
  return inserted
}

// Standalone value API for callers that need an independently mutable scene.
export function insertEditorPreset(scene: unknown, preset: unknown, baseId: string): InsertPresetResult | null {
  const inserted = buildEditorPresetAppend(scene, preset, baseId)
  if (!inserted) return null
  let copy: SceneRecord
  try { copy = JSON.parse(JSON.stringify(scene)) } catch { return null }
  ;(copy.objects as unknown[]).push(...inserted)
  return { scene: copy, objectIds: inserted.map(object => String(object.id)) }
}

// 重新插入 Scene 已引用的图片（内容寻址资源）。
// 自然像素尺寸不在 Scene 的资产条目中，因此使用中性的 160x100 框，
// 可在属性检查器中调整。
export function planAssetImageAppend(scene: unknown, asset: unknown, layerId: string = ""): SceneRecord | null {
  if (!isObject(scene) || !isObject(asset)) return null
  const s = scene as SceneRecord
  const a = asset as SceneRecord
  if (!Array.isArray(s.objects) || !Array.isArray(s.layers) || s.layers.length === 0) return null
  const hash = a.hash
  if (typeof hash !== "string" || !/^[0-9a-f]{64}$/.test(hash)) return null
  if (a.mime !== "image/png" && a.mime !== "image/jpeg") return null
  if ((s.objects as unknown[]).length >= MAX_OBJECTS) return null
  const layer = editableLayerId(s, layerId)
  if (!layer) return null
  const assets: unknown[] = Array.isArray(s.assets) ? s.assets as unknown[] : []
  if (!assets.some((item) => item && (item as Record<string, unknown>).hash === hash && (item as Record<string, unknown>).kind === "image")) return null
  const occupied = new Set(s.objects.map(object => isObject(object) ? object.id : null))
  const base = "image-" + hash.slice(0, 12)
  let objectId = base
  for (let suffix = 2; occupied.has(objectId); suffix++) {
    if (suffix > 100) return null
    objectId = base + "-" + suffix
  }
  return {
    id: objectId,
    type: "image",
    layerId: layer,
    z: s.objects.length,
    transform: [1, 0, 0, 1, 40, 40],
    geometry: { assetHash: hash, width: 160, height: 100 },
    style: {},
    bindings: [],
    actions: [],
  }
}

// Stable value API for callers that need their own independently mutable
// scene. The live editor uses the append planner and its incremental history.
export function insertAssetImage(scene: unknown, asset: unknown, layerId: string = ""): InsertPresetResult | null {
  const object = planAssetImageAppend(scene, asset, layerId)
  if (!object) return null
  let copy: SceneRecord
  try { copy = JSON.parse(JSON.stringify(scene)) } catch { return null }
  ;(copy.objects as unknown[]).push(object)
  return { scene: copy, objectIds: [String(object.id)] }
}

const iconList: EditorPresetSeed[] = [
  {
    key: "power", label: "电源", glyph: "⏻",
    objects: [
      ellipse(0, 2, 36, 36, { fill: "transparent", stroke: MONO.ink, strokeWidth: 2 }),
      polyline(18, 4, [{ x: 0, y: 0 }, { x: 0, y: 14 }], { stroke: MONO.ink, strokeWidth: 3 }),
    ],
  },
  {
    key: "bell", label: "报警铃", glyph: "⌂",
    objects: [
      polyline(2, 4, [{ x: 2, y: 22 }, { x: 6, y: 16 }, { x: 8, y: 4 }, { x: 18, y: 4 }, { x: 20, y: 16 }, { x: 24, y: 22 }], { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }, true),
      ellipse(9, 22, 8, 8, { fill: MONO.ink }),
    ],
  },
  {
    key: "gear", label: "齿轮", glyph: "⚙",
    objects: [
      ellipse(4, 4, 28, 28, { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }),
      rect(15, 0, 6, 7, { fill: MONO.ink }),
      rect(15, 29, 6, 7, { fill: MONO.ink }),
      rect(0, 15, 7, 6, { fill: MONO.ink }),
      rect(29, 15, 7, 6, { fill: MONO.ink }),
    ],
  },
  {
    key: "pipe", label: "管道", glyph: "⌐",
    objects: [
      polyline(0, 6, [{ x: 0, y: 20 }, { x: 14, y: 20 }, { x: 14, y: 2 }, { x: 32, y: 2 }], { stroke: MONO.ink, strokeWidth: 4 }),
      rect(0, 15, 6, 10, { fill: MONO.shade, stroke: MONO.ink, strokeWidth: 1 }),
    ],
  },
  {
    key: "gauge", label: "仪表", glyph: "◔",
    objects: [
      ellipse(0, 8, 32, 32, { fill: "#ffffff", stroke: MONO.ink, strokeWidth: 2 }),
      polyline(16, 24, [{ x: 0, y: 0 }, { x: 8, y: -12 }], { stroke: MONO.ink, strokeWidth: 3 }),
      ellipse(13, 21, 6, 6, { fill: MONO.ink }),
    ],
  },
  {
    key: "fan", label: "风机", glyph: "✳",
    objects: [
      ellipse(4, 4, 28, 28, { fill: "transparent", stroke: MONO.ink, strokeWidth: 2 }),
      polyline(18, 18, [{ x: 0, y: 0 }, { x: -10, y: -6 }], { stroke: MONO.ink, strokeWidth: 3 }),
      polyline(18, 18, [{ x: 0, y: 0 }, { x: 10, y: -6 }], { stroke: MONO.ink, strokeWidth: 3 }),
      polyline(18, 18, [{ x: 0, y: 0 }, { x: 0, y: 11 }], { stroke: MONO.ink, strokeWidth: 3 }),
    ],
  },
  {
    key: "flame", label: "火焰", glyph: "▲",
    objects: [
      polyline(0, 0, [{ x: 14, y: 0 }, { x: 22, y: 12 }, { x: 26, y: 22 }, { x: 14, y: 32 }, { x: 2, y: 22 }, { x: 6, y: 12 }], { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }, true),
    ],
  },
  {
    key: "drop", label: "水滴", glyph: "●",
    objects: [
      polyline(0, 0, [{ x: 12, y: 0 }, { x: 24, y: 16 }, { x: 18, y: 30 }, { x: 6, y: 30 }, { x: 0, y: 16 }], { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }, true),
    ],
  },
  {
    key: "bolt", label: "闪电", glyph: "ϟ",
    objects: [
      polyline(0, 0, [{ x: 18, y: 0 }, { x: 6, y: 18 }, { x: 14, y: 18 }, { x: 8, y: 32 }, { x: 24, y: 12 }, { x: 16, y: 12 }], { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }, true),
    ],
  },
  {
    key: "warn", label: "警告", glyph: "!",
    objects: [
      polyline(0, 2, [{ x: 16, y: 0 }, { x: 32, y: 30 }, { x: 0, y: 30 }], { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }, true),
      polyline(16, 12, [{ x: 0, y: 0 }, { x: 0, y: 10 }], { stroke: MONO.ink, strokeWidth: 3 }),
      ellipse(13, 24, 6, 6, { fill: MONO.ink }),
    ],
  },
  {
    key: "valve", label: "阀门", glyph: "◇",
    objects: [
      polyline(0, 6, [{ x: 0, y: 12 }, { x: 10, y: 2 }, { x: 20, y: 12 }, { x: 10, y: 22 }], { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }, true),
      polyline(10, 6, [{ x: 0, y: 0 }, { x: 0, y: -6 }], { stroke: MONO.ink, strokeWidth: 2 }),
    ],
  },
  {
    key: "arrow", label: "方向箭头", glyph: "→",
    objects: [
      polyline(0, 14, [{ x: 0, y: 0 }, { x: 30, y: 0 }], { stroke: MONO.ink, strokeWidth: 4 }),
      polyline(30, 14, [{ x: 0, y: -7 }, { x: 9, y: 0 }, { x: 0, y: 7 }], { fill: MONO.ink, stroke: MONO.ink, strokeWidth: 1 }, true),
    ],
  },
  {
    key: "lock", label: "锁定", glyph: "▣",
    objects: [
      rect(4, 14, 24, 18, { fill: MONO.fill, stroke: MONO.ink, strokeWidth: 2 }),
      polyline(8, 14, [{ x: 0, y: 0 }, { x: 0, y: -8 }, { x: 4, y: -12 }, { x: 12, y: -12 }, { x: 16, y: -8 }, { x: 16, y: 0 }], { stroke: MONO.ink, strokeWidth: 2 }),
    ],
  },
]

const galleryList: EditorPresetSeed[] = [
  {
    key: "pump-station", label: "泵站", glyph: "◍", origin: { x: 80, y: 80 },
    objects: [
      rect(0, 0, 190, 110, { fill: "transparent", stroke: COLORS.steel, strokeWidth: 1 }),
      ellipse(20, 28, 58, 58, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 2 }),
      polyline(49, 57, [{ x: -15, y: -15 }, { x: 15, y: 15 }], { stroke: COLORS.line, strokeWidth: 2 }),
      polyline(49, 57, [{ x: 15, y: -15 }, { x: -15, y: 15 }], { stroke: COLORS.line, strokeWidth: 2 }),
      text(96, 30, 80, 20, "泵 P-101", 14),
      polyline(78, 84, [{ x: 0, y: 0 }, { x: 96, y: 0 }], { stroke: COLORS.line, strokeWidth: 4 }),
    ],
  },
  {
    key: "valve-group", label: "阀门组", glyph: "◇", origin: { x: 80, y: 80 },
    objects: [
      polyline(0, 20, [{ x: 0, y: 12 }, { x: 12, y: 2 }, { x: 24, y: 12 }, { x: 12, y: 22 }], { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 2 }, true),
      polyline(12, 20, [{ x: 0, y: 0 }, { x: 0, y: -8 }], { stroke: COLORS.line, strokeWidth: 2 }),
      polyline(24, 32, [{ x: 0, y: 0 }, { x: 40, y: 0 }], { stroke: COLORS.line, strokeWidth: 4 }),
      polyline(64, 20, [{ x: 0, y: 12 }, { x: 12, y: 2 }, { x: 24, y: 12 }, { x: 12, y: 22 }], { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 2 }, true),
      polyline(76, 20, [{ x: 0, y: 0 }, { x: 0, y: -8 }], { stroke: COLORS.line, strokeWidth: 2 }),
      text(0, 52, 92, 20, "阀门组 XV-01", 13),
    ],
  },
  {
    key: "tank", label: "储罐", glyph: "▭", origin: { x: 80, y: 80 },
    objects: [
      rect(16, 8, 84, 92, { fill: "#eaf3fb", stroke: COLORS.line, strokeWidth: 2 }),
      polyline(20, 66, [{ x: 0, y: 0 }, { x: 76, y: 0 }], { stroke: COLORS.water, strokeWidth: 3 }),
      polyline(100, 52, [{ x: 0, y: 0 }, { x: 44, y: 0 }], { stroke: COLORS.line, strokeWidth: 4 }),
      text(16, 102, 84, 18, "T-201", 13),
    ],
  },
  {
    key: "heat-exchanger", label: "换热器", glyph: "≋", origin: { x: 80, y: 80 },
    objects: [
      rect(0, 18, 110, 54, { fill: "#eef6fb", stroke: COLORS.line, strokeWidth: 2 }),
      polyline(12, 28, [{ x: 0, y: 0 }, { x: 10, y: 24 }, { x: 20, y: 0 }, { x: 30, y: 24 }, { x: 40, y: 0 }, { x: 50, y: 24 }, { x: 60, y: 0 }, { x: 70, y: 24 }, { x: 80, y: 0 }, { x: 86, y: 12 }], { stroke: COLORS.warn, strokeWidth: 2 }),
      rect(0, 6, 14, 78, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 1 }),
      rect(96, 6, 14, 78, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 1 }),
      text(0, 80, 110, 18, "换热器 E-301", 13),
    ],
  },
  {
    key: "cabinet", label: "控制柜", glyph: "▤", origin: { x: 80, y: 80 },
    objects: [
      rect(0, 0, 96, 126, { fill: "#eef2f6", stroke: COLORS.line, strokeWidth: 2 }),
      rect(10, 12, 32, 20, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 1 }),
      rect(54, 12, 32, 20, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 1 }),
      rect(10, 44, 76, 68, { fill: "#ffffff", stroke: COLORS.line, strokeWidth: 1 }),
      text(10, 112, 76, 14, "控制柜", 12),
    ],
  },
  {
    key: "pipe-loop", label: "管道回路", glyph: "⌐", origin: { x: 80, y: 80 },
    objects: [
      polyline(0, 64, [{ x: 0, y: 0 }, { x: 60, y: 0 }, { x: 60, y: -48 }, { x: 168, y: -48 }, { x: 168, y: 0 }], { stroke: COLORS.line, strokeWidth: 4 }),
      polyline(168, 64, [{ x: 0, y: -7 }, { x: 10, y: 0 }, { x: 0, y: 7 }], { fill: COLORS.line, stroke: COLORS.line, strokeWidth: 1 }, true),
      ellipse(30, 42, 44, 44, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 2 }),
      text(36, 54, 40, 16, "P-01", 11),
    ],
  },
  {
    key: "motor-drive", label: "电机驱动", glyph: "Ⓜ", origin: { x: 80, y: 80 },
    objects: [
      ellipse(0, 10, 48, 48, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 2 }),
      text(16, 22, 24, 20, "M", 18),
      polyline(48, 34, [{ x: 0, y: 0 }, { x: 36, y: 0 }], { stroke: COLORS.line, strokeWidth: 4 }),
      ellipse(84, 14, 40, 40, { fill: COLORS.soft, stroke: COLORS.line, strokeWidth: 2 }),
      text(0, 64, 48, 16, "电机", 11),
      text(80, 58, 48, 16, "泵", 11),
    ],
  },
  {
    key: "alarm-tower", label: "报警灯柱", glyph: "▮", origin: { x: 80, y: 80 },
    objects: [
      rect(26, 44, 8, 60, { fill: COLORS.steel, stroke: COLORS.line, strokeWidth: 1 }),
      ellipse(14, 0, 32, 32, { fill: COLORS.warn, stroke: "#8a1d2e", strokeWidth: 2 }),
      ellipse(18, 26, 24, 10, { fill: COLORS.sun, stroke: COLORS.brown, strokeWidth: 1 }),
      ellipse(22, 34, 16, 8, { fill: "#3fa66a", stroke: "#1d7a44", strokeWidth: 1 }),
      text(0, 106, 60, 16, "报警 AS-01", 12),
    ],
  },
]

function withMeta(items: EditorPresetSeed[], kind: 'icon' | 'gallery'): EditorPreset[] {
  return items.map((item) => ({
    ...item,
    kind,
    meta: item.meta || (item.objects.length + " 个可编辑图元"),
  }))
}

export const iconPresets: EditorPreset[] = withMeta(iconList, "icon")
export const galleryPresets: EditorPreset[] = withMeta(galleryList, "gallery")
export const ASSET_IMAGE_SIZE: { width: number; height: number } = { width: 160, height: 100 }
