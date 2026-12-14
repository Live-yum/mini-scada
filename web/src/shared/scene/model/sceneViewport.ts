// 运行态查看器的缩放/平移辅助函数；全部为纯函数，便于在没有浏览器的情况下验证触屏与全屏行为。
export const MIN_ZOOM = 0.25
export const MAX_ZOOM = 4

// Runtime uses a windowed raster. Keep even a 50,000-unit drawing below
// the browser layout limit while allowing a whole drawing to shrink to a dot.
export const VIEW_MIN_ZOOM = 0.001
export const VIEW_MAX_ZOOM = 512

// 值域夹取：非法输入按 1 倍处理，min/max 非法时退回默认边界。
export function clampZoom(value: number, min: number = MIN_ZOOM, max: number = MAX_ZOOM): number {
  const lo = Number.isFinite(min) ? min : MIN_ZOOM
  const hi = Number.isFinite(max) ? max : MAX_ZOOM
  if (!Number.isFinite(value)) return 1
  return Math.min(hi, Math.max(lo, value))
}

// 按钮单步缩放：每次 1.25 倍，方向为 0 时只做夹取。
export function zoomStep(current: number, direction: number, min: number = MIN_ZOOM, max: number = MAX_ZOOM): number {
  if (!Number.isFinite(current)) return 1
  if (direction > 0) return clampZoom(current * 1.25, min, max)
  if (direction < 0) return clampZoom(current / 1.25, min, max)
  return clampZoom(current, min, max)
}

// Five wheel notches equal one toolbar step. Keep fractional trackpad deltas
// and cap accelerated wheel packets so a single event cannot cause a jump.
export function wheelZoom(current:number, delta:number, mode=0, min=MIN_ZOOM, max=MAX_ZOOM) {
  if (!Number.isFinite(delta) || !delta) return clampZoom(current,min,max)
  const ticks = mode===1 ? delta/3 : mode===2 ? Math.sign(delta) : delta/100
  const value = current * 1.25 ** (-Math.max(-1,Math.min(1,ticks))/5)
  return clampZoom(Math.round(value*1e9)/1e9,min,max)
}

// 双指缩放：按当前距离与起始距离的比例缩放，距离非法时保持原缩放。
export function pinchZoom(startDistance: number, currentDistance: number, startZoom: number, min: number = MIN_ZOOM, max: number = MAX_ZOOM): number {
  if (!Number.isFinite(startDistance) || startDistance <= 0 || !Number.isFinite(currentDistance) || currentDistance <= 0) return clampZoom(startZoom, min, max)
  return clampZoom(startZoom * (currentDistance / startDistance), min, max)
}

// 拖拽平移：偏移量叠加到起始滚动位置并夹取到 0 以上；任一参数非法返回 null。
export function dragScroll(startLeft: number, startTop: number, startX: number, startY: number, currentX: number, currentY: number): { left: number; top: number } | null {
  if (![startLeft, startTop, startX, startY, currentX, currentY].every(Number.isFinite)) return null
  return { left: Math.max(0, startLeft - (currentX - startX)), top: Math.max(0, startTop - (currentY - startY)) }
}

// 两触点距离；任一处坐标非法返回 0。
export function touchDistance(first: { clientX: number; clientY: number } | null | undefined, second: { clientX: number; clientY: number } | null | undefined): number {
  if (!first || !second || !Number.isFinite(first.clientX) || !Number.isFinite(first.clientY) || !Number.isFinite(second.clientX) || !Number.isFinite(second.clientY)) return 0
  return Math.hypot(second.clientX - first.clientX, second.clientY - first.clientY)
}


// Per-drawing presentation settings.
export type SceneViewportSettings = {
  fit: 'none' | 'contain' | 'cover' | 'width' | 'height'
  align: 'top-left' | 'center'
  overflow: 'auto' | 'hidden'
}

export function readViewportSettings(canvas: unknown): SceneViewportSettings {
  const value = canvas && typeof canvas === 'object' && !Array.isArray(canvas) ? canvas as Record<string, unknown> : {}
  return {
    fit: ['none', 'contain', 'cover', 'width', 'height'].includes(String(value.fit)) ? value.fit as SceneViewportSettings['fit'] : 'contain',
    align: value.align === 'top-left' ? 'top-left' : 'center',
    overflow: value.overflow === 'hidden' ? 'hidden' : 'auto',
  }
}

export type SceneViewportLayout = { scale: number; width: number; height: number; left: number; top: number }
export function layoutSceneViewport(width: number, height: number, viewportWidth: number, viewportHeight: number, settings: SceneViewportSettings, zoom = 1): SceneViewportLayout {
  if (![width, height, viewportWidth, viewportHeight].every(value => Number.isFinite(value) && value > 0)) {
    return { scale: 1, width: 0, height: 0, left: 0, top: 0 }
  }
  const x = viewportWidth / width, y = viewportHeight / height
  const base = settings.fit === 'contain' ? Math.min(x, y) : settings.fit === 'cover' ? Math.max(x, y) : settings.fit === 'width' ? x : settings.fit === 'height' ? y : 1
  const scale = base * clampZoom(zoom,VIEW_MIN_ZOOM,VIEW_MAX_ZOOM), drawnWidth = width * scale, drawnHeight = height * scale
  // With scrolling, retain access to the entire oversized drawing. With clipping,
  // centering intentionally crops equally on both sides (including cover mode).
  const offset = (available: number, drawn: number) => settings.align !== 'center' ? 0 : settings.overflow === 'auto' ? Math.max(0, (available - drawn) / 2) : (available - drawn) / 2
  return { scale, width: drawnWidth, height: drawnHeight, left: offset(viewportWidth, drawnWidth), top: offset(viewportHeight, drawnHeight) }
}

// Preserve the logical extent, pointer mapping and the requested zoom even on
// high-density displays. Cap only the backing store, allowing for rounding up.
export function canvasPixelRatio(width: number, height: number, deviceRatio: number): number {
  if (![width, height].every(value => Number.isFinite(value) && value > 0)) throw RangeError('invalid canvas size')
  const dpr = Number.isFinite(deviceRatio) && deviceRatio > 0 ? deviceRatio : 1
  const maxSide = 16384, maxPixels = 64_000_000
  const withinBudget = (ratio: number) => {
    const w = Math.ceil(width * ratio), h = Math.ceil(height * ratio)
    return w <= maxSide && h <= maxSide && w * h <= maxPixels
  }
  if (withinBudget(dpr)) return dpr
  const limit = Math.min(maxSide / width, maxSide / height, Math.sqrt(maxPixels / (width * height)))
  if (withinBudget(limit)) return limit
  return Math.min((Math.floor(width * limit) || 1) / width, (Math.floor(height * limit) || 1) / height)
}

// Small surfaces cost less to keep than to redraw while panning. Otherwise
// keep one step behind and one to two ahead, independent of the document size.
// Integer CSS origins keep the bitmap stable while the DOM handles small pans.
const PAN_STEP = 128
const SMALL_SURFACE = 1_200_000

function rasterAxis(size: number, view: number, scroll: number, step: number) {
  const visible = Math.max(1, Math.ceil(view || 1024))
  const length = Math.min(size, visible + step * 3)
  const origin = Math.floor((scroll || 0) / step) * step - step
  return { length, offset: Math.max(0, Math.min(size - length, origin)) }
}

export function rasterWindow(width: number, height: number, viewWidth: number, viewHeight: number, left: number, top: number, density = 1) {
  if (width * height <= SMALL_SURFACE && Math.max(width, height) <= 2048) {
    return { width, height, x: 0, y: 0 }
  }
  // Bound overscan in device pixels on dense displays, without reducing
  // glyph or line resolution. Keep at least 64 CSS pixels for fast pans.
  const step = density >= 2 ? PAN_STEP / 2 : PAN_STEP
  const x = rasterAxis(width, viewWidth, left, step)
  const y = rasterAxis(height, viewHeight, top, step)
  return { width: x.length, height: y.length, x: x.offset, y: y.offset }
}
