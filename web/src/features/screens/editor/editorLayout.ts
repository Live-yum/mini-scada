// 编辑器工作台面板布局：宽度、夹取规则、localStorage 持久化与拖拽缩放数学。
// 仅属于界面状态，绝不写入 Scene。
export type ResizeKind = 'left' | 'right' | 'bottom'

export interface PanelLayout {
  left: number
  right: number
  bottom: number
  collapsedLeft: boolean
  collapsedRight: boolean
  collapsedBottom: boolean
}

export interface PanelResizeState {
  kind: ResizeKind
  startX: number
  startY: number
  startLeft: number
  startRight: number
  startBottom: number
}

export const LAYOUT_KEY: string = 'mini-scada.editor.layout.v1'
export const LEFT_MIN: number = 220, LEFT_MAX: number = 420
export const RIGHT_MIN: number = 280, RIGHT_MAX: number = 520
export const BOTTOM_MIN: number = 120, BOTTOM_MAX: number = 420
export const CENTER_MIN: number = 360, RAIL_WIDTH: number = 30
// Default desktop panel widths.
// panel sizes remain authoritative; narrow windows still use fitLayoutToWindow.
// Reserve the rest of the inspector for property rows.
export const DEFAULT_LAYOUT: PanelLayout = { left: 270, right: 360, bottom: 120, collapsedLeft: false, collapsedRight: false, collapsedBottom: false }

export function clampLayoutValue(value: unknown, min: number, max: number, fallback: number): number {
  const numeric = typeof value === 'number' && Number.isFinite(value) ? Math.round(value) : fallback
  return Math.min(max, Math.max(min, numeric))
}

export function windowWidthSafe(): number {
  return typeof window !== 'undefined' && Number.isFinite(window.innerWidth) && window.innerWidth > 0 ? window.innerWidth : 0
}

export function fitLayoutToWindow(state: PanelLayout, width: number = windowWidthSafe()): PanelLayout {
  if (!width) return state
  const budget = Math.max(LEFT_MIN + RIGHT_MIN, width - CENTER_MIN)
  if (state.left + state.right <= budget) return state
  const next = { ...state }
  next.right = clampLayoutValue(Math.min(next.right, budget - next.left), RIGHT_MIN, RIGHT_MAX, next.right)
  next.left = clampLayoutValue(Math.min(next.left, budget - next.right), LEFT_MIN, LEFT_MAX, next.left)
  return next
}

export function layoutStorage(): Storage | null {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return null
    return window.localStorage
  } catch {
    return null
  }
}

// 从 localStorage 返回完全夹取过的布局；缺失或损坏时返回 null。
export function loadStoredLayout(width: number = windowWidthSafe()): PanelLayout | null {
  const storage = layoutStorage()
  if (!storage) return null
  let stored: unknown = null
  try {
    const raw = storage.getItem(LAYOUT_KEY)
    if (!raw) return null
    stored = JSON.parse(raw)
  } catch {
    return null
  }
  if (stored === null || typeof stored !== 'object' || Array.isArray(stored)) return null
  const data = stored as Record<string, unknown>
  return fitLayoutToWindow({
    left: clampLayoutValue(data.left, LEFT_MIN, LEFT_MAX, DEFAULT_LAYOUT.left),
    right: clampLayoutValue(data.right, RIGHT_MIN, RIGHT_MAX, DEFAULT_LAYOUT.right),
    bottom: clampLayoutValue(data.bottom, BOTTOM_MIN, BOTTOM_MAX, DEFAULT_LAYOUT.bottom),
    collapsedLeft: data.collapsedLeft === true,
    collapsedRight: data.collapsedRight === true,
    collapsedBottom: data.collapsedBottom === true,
  }, width)
}

export function persistLayout(state: PanelLayout): void {
  const storage = layoutStorage()
  if (!storage) return
  try {
    storage.setItem(LAYOUT_KEY, JSON.stringify(state))
  } catch {
    // 存储不可用：仅保留本次会话内的布局。
  }
}

// 把某一维重置为默认值，并按当前窗口重新适配。
export function resetPanelValue(state: PanelLayout, kind: ResizeKind): PanelLayout {
  const next = { ...state }
  if (kind === 'left') next.left = DEFAULT_LAYOUT.left
  else if (kind === 'right') next.right = DEFAULT_LAYOUT.right
  else next.bottom = DEFAULT_LAYOUT.bottom
  return fitLayoutToWindow(next)
}

// 拖拽缩放数学：对被拖拽的分隔条应用指针位移。
export function resizePanelLayout(state: PanelLayout, resize: PanelResizeState, clientX: number, clientY: number): PanelLayout {
  const deltaX = clientX - resize.startX
  const deltaY = clientY - resize.startY
  const next = { ...state }
  if (resize.kind === 'left') next.left = clampLayoutValue(resize.startLeft + deltaX, LEFT_MIN, LEFT_MAX, next.left)
  else if (resize.kind === 'right') next.right = clampLayoutValue(resize.startRight - deltaX, RIGHT_MIN, RIGHT_MAX, next.right)
  else next.bottom = clampLayoutValue(resize.startBottom - deltaY, BOTTOM_MIN, BOTTOM_MAX, next.bottom)
  return fitLayoutToWindow(next)
}
