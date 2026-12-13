// 画面管理列表的“卡片/表格”视图偏好与表格单元格文案。
// 视图选择只属于界面状态（localStorage 持久化），不写入任何画面数据；
// 这里的纯函数不依赖 Vue/DOM，可直接在 Node 测试中复用。
import type { Screen } from './types'

export type ScreensViewMode = 'cards' | 'table'

export const SCREENS_VIEW_KEY: string = 'miniscada.screens.view'
export const SCREENS_VIEW_DEFAULT: ScreensViewMode = 'cards'
export const SCREENS_VIEW_MODES: ReadonlyArray<{ value: ScreensViewMode; label: string }> = [
  { value: 'cards', label: '卡片' },
  { value: 'table', label: '表格' },
]

export interface ScreensViewStorage {
  getItem(key: string): string | null
  setItem(key: string, value: string): void
}

export function normalizeScreensViewMode(value: unknown): ScreensViewMode {
  return value === 'table' ? 'table' : SCREENS_VIEW_DEFAULT
}

export function toggleScreensViewMode(value: unknown): ScreensViewMode {
  return normalizeScreensViewMode(value) === 'table' ? 'cards' : 'table'
}

// 浏览器提供 localStorage 时返回；隐私模式、SSR 与测试环境可能不存在或抛错，
// 此时调用方继续使用本次会话内的默认视图。
export function screensViewStorage(): ScreensViewStorage | null {
  try {
    if (typeof window === 'undefined') return null
    const storage = (window as unknown as { localStorage?: unknown }).localStorage
    if (!storage || typeof storage !== 'object') return null
    const candidate = storage as Partial<ScreensViewStorage>
    return typeof candidate.getItem === 'function' && typeof candidate.setItem === 'function' ? (storage as ScreensViewStorage) : null
  } catch {
    return null
  }
}

export function loadScreensViewMode(storage: ScreensViewStorage | null = screensViewStorage()): ScreensViewMode {
  if (!storage) return SCREENS_VIEW_DEFAULT
  try {
    return normalizeScreensViewMode(storage.getItem(SCREENS_VIEW_KEY))
  } catch {
    return SCREENS_VIEW_DEFAULT
  }
}

// 返回最终生效的视图，便于调用方把 ref 更新成同一个值。
export function persistScreensViewMode(mode: unknown, storage: ScreensViewStorage | null = screensViewStorage()): ScreensViewMode {
  const normalized = normalizeScreensViewMode(mode)
  if (!storage) return normalized
  try {
    storage.setItem(SCREENS_VIEW_KEY, normalized)
  } catch {
    // 存储不可用：仅保留本次会话内的视图。
  }
  return normalized
}

const MODE_LABELS: Record<string, string> = { editable: '可编辑', appearance: '外观', hybrid: '混合' }

export function screenModeLabel(mode: unknown): string {
  const key = String(mode ?? '').trim()
  return MODE_LABELS[key] || key || '未知模式'
}

// 表格“草稿/发布状态”列：草稿是否存在 + 是否发布。与卡片上的标签语义一致。
export function screenStatusLabels(screen: Screen): string[] {
  const labels: string[] = []
  if (screen && screen.draftVersionId) labels.push('草稿')
  labels.push(screen && screen.publishedVersionId ? '已发布' : '未发布')
  return labels
}

// 列表接口目前不返回更新时间；若服务端未来补充 updatedMs/updatedAt，
// 表格直接显示，否则显示“—”，不猜测时间。
export function screenUpdatedMs(screen: Screen): number | null {
  if (!screen || typeof screen !== 'object') return null
  const record = screen as unknown as Record<string, unknown>
  for (const field of ['updatedMs', 'updatedAt']) {
    const value = record[field]
    const numeric = typeof value === 'number'
      ? value
      : typeof value === 'string' && value.trim() ? Date.parse(value) : NaN
    if (Number.isFinite(numeric) && numeric > 0) return numeric
  }
  return null
}

export function screenUpdatedText(screen: Screen, format: (timeMs: number) => string): string {
  const updatedMs = screenUpdatedMs(screen)
  return updatedMs === null ? '—' : format(updatedMs)
}
