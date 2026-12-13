// 编辑器“画面设置”的纯逻辑：画布尺寸、背景和发布布局的读取、校验与写回。
// 只改 scene.canvas 的显式设置，绝不触碰 objects/layers/bindings；
// 应用结果交给 SceneEditor 的画布事务，不改动对象历史。
import { CANVAS_MAX_SIZE } from '../../../shared/scene/model/sceneLimits'
import { record } from './editorSceneModel'
import { readViewportSettings, type SceneViewportSettings } from '../../../shared/scene/model/sceneViewport'

export const CANVAS_MIN_SIZE: number = 1
export { CANVAS_MAX_SIZE } from '../../../shared/scene/model/sceneLimits'
export const CANVAS_BACKGROUND_NONE: string = 'none'
export const CANVAS_BACKGROUND_DEFAULT: string = '#ffffff'

export interface CanvasSettings extends Partial<SceneViewportSettings> {
  width: number
  height: number
  background: string
}

// 弹窗表单值：输入框保存原始字符串，便于在非法输入时只提示、不写入。
export interface CanvasSettingsDraft {
  width: string
  height: string
  color: string
  transparent: boolean
  // The browser color input cannot represent alpha; retain it while editing
  // dimensions/layout, so opening this dialog never makes a translucent canvas opaque.
  alpha?: string
  fit?: string
  align?: string
  overflow?: string
}

export interface CanvasSettingsIssue {
  field: 'width' | 'height' | 'color' | 'fit' | 'align' | 'overflow'
  message: string
}

export type CanvasSettingsValidation =
  | { ok: true; settings: CanvasSettings }
  | { ok: false; issues: CanvasSettingsIssue[]; message: string }

export interface CanvasSettingsApplyResult {
  scene: Record<string, unknown>
  changed: boolean
}

export const DEFAULT_CANVAS_SETTINGS_DRAFT: CanvasSettingsDraft = { width: '', height: '', color: CANVAS_BACKGROUND_DEFAULT, transparent: false, ...readViewportSettings({}) }

const HEX_COLOR = /^#(?:[a-f\d]{3}|[a-f\d]{4}|[a-f\d]{6}|[a-f\d]{8})$/i
const DIGITS = /^\d+$/
const WIDTH_ERROR = '画布宽度需为 1–50000 的整数'
const HEIGHT_ERROR = '画布高度需为 1–50000 的整数'
const COLOR_ERROR = '背景色需为 #RRGGBB 形式的十六进制颜色'
const VIEWPORT_OPTIONS = {
  fit: ['none', 'contain', 'cover', 'width', 'height'],
  align: ['top-left', 'center'],
  overflow: ['auto', 'hidden'],
} as const
const VIEWPORT_ERRORS = { fit: '请选择有效的画面适配方式', align: '请选择有效的画面对齐方式', overflow: '请选择有效的滚动方式' }

// 只接受十进制整数文本/数字；空串、小数、负数、超范围都返回 null（调用方提示，不写入）。
export function normalizeCanvasDimension(value: unknown): number | null {
  if (typeof value !== 'number' && typeof value !== 'string') return null
  const text = String(value).trim()
  if (!DIGITS.test(text)) return null
  const numeric = Number(text)
  return Number.isSafeInteger(numeric) && numeric >= CANVAS_MIN_SIZE && numeric <= CANVAS_MAX_SIZE ? numeric : null
}

// scene 允许的颜色白名单与运行时一致：3/4/6/8 位十六进制（透明由 none 表示）。
export function normalizeCanvasColor(value: unknown): string | null {
  const text = typeof value === 'string' ? value.trim() : ''
  return HEX_COLOR.test(text) ? text.toLowerCase() : null
}

function backgroundText(value: unknown): string {
  return typeof value === 'string' ? value.trim().toLowerCase() : ''
}

function dimensionText(value: unknown): string {
  if (typeof value === 'number' && Number.isFinite(value)) return String(value)
  if (typeof value === 'string' && DIGITS.test(value.trim())) return value.trim()
  return ''
}

// 颜色选择器只接受 #rrggbb；3/4/8 位十六进制与命名色在打开弹窗时归一化显示。
function colorInputValue(raw: string): string {
  const hex = normalizeCanvasColor(raw)
  if (!hex) return CANVAS_BACKGROUND_DEFAULT
  if (hex.length === 4) return '#' + hex.slice(1).split('').map(char => char + char).join('')
  if (hex.length === 5) return '#' + hex.slice(1, 4).split('').map(char => char + char).join('')
  return hex.slice(0, 7)
}

function comparableColor(raw: string): string {
  const named = raw === 'white' || raw === '' ? '#ffffff' : raw === 'black' ? '#000000' : raw
  const hex = normalizeCanvasColor(named)
  if (!hex) return raw
  const expanded = hex.length === 4 || hex.length === 5 ? '#' + hex.slice(1).split('').map(char => char + char).join('') : hex
  return expanded.length === 7 ? expanded + 'ff' : expanded
}

export function canvasSettingsDraft(scene: unknown): CanvasSettingsDraft {
  const canvas = record(record(scene).canvas)
  const background = backgroundText(canvas.background)
  const transparent = background === CANVAS_BACKGROUND_NONE || background === 'transparent'
  const named = background === 'black' ? '#000000' : background === 'white' ? CANVAS_BACKGROUND_DEFAULT : ''
  const layout = readViewportSettings(canvas)
  const hex = normalizeCanvasColor(background)
  const alpha = hex?.length === 5 ? hex[4].repeat(2) : hex?.length === 9 ? hex.slice(7) : undefined
  return {
    width: dimensionText(canvas.width),
    height: dimensionText(canvas.height),
    color: transparent ? CANVAS_BACKGROUND_DEFAULT : (named || colorInputValue(background)),
    transparent,
    ...(alpha && alpha !== 'ff' ? { alpha } : {}),
    fit: canvas.fit === undefined ? layout.fit : String(canvas.fit),
    align: canvas.align === undefined ? layout.align : String(canvas.align),
    overflow: canvas.overflow === undefined ? layout.overflow : String(canvas.overflow),
  }
}

// 非法值只返回 issues，由弹窗提示；合法时返回要写入 canvas 的规范化设置。
export function validateCanvasSettings(draft: CanvasSettingsDraft | null | undefined): CanvasSettingsValidation {
  const value = draft && typeof draft === 'object' ? draft : DEFAULT_CANVAS_SETTINGS_DRAFT
  const issues: CanvasSettingsIssue[] = []
  const width = normalizeCanvasDimension(value.width)
  if (width === null) issues.push({ field: 'width', message: WIDTH_ERROR })
  const height = normalizeCanvasDimension(value.height)
  if (height === null) issues.push({ field: 'height', message: HEIGHT_ERROR })
  let background = CANVAS_BACKGROUND_NONE
  if (!value.transparent) {
    const color = normalizeCanvasColor(value.color)
    if (color === null) issues.push({ field: 'color', message: COLOR_ERROR })
    else if (value.alpha !== undefined && !/^[0-9a-f]{2}$/i.test(value.alpha)) issues.push({ field: 'color', message: '背景透明度无效' })
    else background = value.alpha !== undefined && value.alpha.toLowerCase() !== 'ff' ? colorInputValue(color) + value.alpha.toLowerCase() : color
  }
  const viewport: Partial<SceneViewportSettings> = {}
  for (const key of ['fit', 'align', 'overflow'] as const) {
    if (value[key] === undefined) continue
    if (!(VIEWPORT_OPTIONS[key] as readonly string[]).includes(String(value[key]))) issues.push({ field: key, message: VIEWPORT_ERRORS[key] })
    else Object.assign(viewport, { [key]: value[key] })
  }
  if (width === null || height === null || issues.length) return { ok: false, issues, message: issues.map(issue => issue.message).join('；') }
  return { ok: true, settings: { width, height, background, ...viewport } }
}

// 写回 canvas：对象、图层、绑定与顶层其它字段保持原引用；
// 背景未实际变化时保留原值（缺省白色与 #ffffff 视为同一语义），避免无意义脏状态。
export function applyCanvasSettings(scene: unknown, settings: CanvasSettings): CanvasSettingsApplyResult | null {
  if (!scene || typeof scene !== 'object' || Array.isArray(scene)) return null
  if (!settings || typeof settings !== 'object') return null
  const width = normalizeCanvasDimension(settings.width)
  const height = normalizeCanvasDimension(settings.height)
  if (width === null || height === null) return null
  const target = settings.background === CANVAS_BACKGROUND_NONE ? CANVAS_BACKGROUND_NONE : normalizeCanvasColor(settings.background)
  if (target === null) return null
  for (const key of ['fit', 'align', 'overflow'] as const) {
    if (settings[key] !== undefined && !(VIEWPORT_OPTIONS[key] as readonly string[]).includes(String(settings[key]))) return null
  }
  const source = scene as Record<string, unknown>
  const canvas = record(source.canvas)
  const current = backgroundText(canvas.background)
  const currentTransparent = current === CANVAS_BACKGROUND_NONE || current === 'transparent'
  const sameSize = normalizeCanvasDimension(canvas.width) === width && normalizeCanvasDimension(canvas.height) === height
  const sameBackground = target === CANVAS_BACKGROUND_NONE
    ? currentTransparent
    : comparableColor(current) === comparableColor(target)
  const layout = readViewportSettings(canvas)
  const layoutChanges: Partial<SceneViewportSettings> = {}
  for (const key of ['fit', 'align', 'overflow'] as const) {
    const value = settings[key]
    if (value !== undefined && (layout[key] !== value || (canvas[key] !== undefined && canvas[key] !== value))) Object.assign(layoutChanges, { [key]: value })
  }
  if (sameSize && sameBackground && !Object.keys(layoutChanges).length) return { scene: source, changed: false }
  const nextCanvas: Record<string, unknown> = { ...canvas, width, height, ...layoutChanges }
  if (!sameBackground) nextCanvas.background = target
  return { scene: { ...source, canvas: nextCanvas }, changed: true }
}

// 编辑器画布与运行态一致的填充色：none/transparent 交给 Leafer 画成透明。
export function canvasBackgroundFill(value: unknown, fallback: string = CANVAS_BACKGROUND_DEFAULT): string {
  const text = backgroundText(value)
  if (text === CANVAS_BACKGROUND_NONE || text === 'transparent') return 'transparent'
  if (text === 'black' || text === 'white') return text
  return normalizeCanvasColor(text) ?? fallback
}
