import { readonly, shallowRef } from 'vue'

export const designs = [
  { id: 'blueprint', name: '精工蓝图', detail: '清晰网格 · 精密直线' },
  { id: 'grove', name: '松石绿洲', detail: '柔和曲面 · 轻盈层次' },
  { id: 'aurora', name: '极光紫境', detail: '渐变光带 · 通透面板' },
  { id: 'folio', name: '暖砂纸墨', detail: '衬线标题 · 温润纸感' },
  { id: 'graphite', name: '石墨高对比', detail: '鲜明轮廓 · 硬边留白' },
] as const
export const modes = [
  { id: 'light', name: '日间' },
  { id: 'dark', name: '夜间' },
  { id: 'system', name: '跟随系统' },
] as const
export type Design = typeof designs[number]['id']
export type Mode = typeof modes[number]['id']
export type Preference = { design: Design; mode: Mode }
export const appearanceKey = 'mini-scada.appearance.v1'
export const initial: Preference = { design: 'blueprint', mode: 'light' }
const current = shallowRef<Preference>(initial)
const effective = shallowRef<'light' | 'dark'>('light')
const persistent = shallowRef(true)
export const preference = readonly(current)
export const displayMode = readonly(effective)
export const savedLocally = readonly(persistent)
let media: MediaQueryList | undefined

// A fixed, versioned pair of IDs, never CSS or a stored object supplied by a page.
export function decodePreference(raw: string | null): Preference {
  if (!raw || raw.length > 48) return initial
  const parts = raw.split(':')
  if (parts.length !== 2) return initial
  const design = designs.find(item => item.id === parts[0])?.id
  const mode = modes.find(item => item.id === parts[1])?.id
  return design && mode ? { design, mode } : initial
}

function render(value: Preference) {
  const dark = value.mode === 'dark' || (value.mode === 'system' && media?.matches)
  const mode = dark ? 'dark' : 'light'
  document.documentElement.dataset.uiTheme = value.design
  document.documentElement.dataset.uiMode = mode
  current.value = value
  effective.value = mode
}

export function chooseAppearance(value: Preference) {
  const raw = value.design + ':' + value.mode
  const selected = decodePreference(raw)
  render(selected)
  try {
    window.localStorage.setItem(appearanceKey, selected.design + ':' + selected.mode)
    persistent.value = true
  } catch { persistent.value = false }
}

export function installAppearance() {
  media = window.matchMedia?.('(prefers-color-scheme: dark)')
  let raw: string | null = null
  try { raw = window.localStorage.getItem(appearanceKey) } catch { persistent.value = false }
  render(decodePreference(raw))
  const syncOS = () => { if (current.value.mode === 'system') render(current.value) }
  const syncTab = (event: StorageEvent) => {
    if (event.key !== appearanceKey && event.key !== null) return
    try {
      if (event.storageArea !== window.localStorage) return
      render(decodePreference(window.localStorage.getItem(appearanceKey)))
      persistent.value = true
    } catch { persistent.value = false }
  }
  media?.addEventListener('change', syncOS)
  window.addEventListener('storage', syncTab)
  return () => {
    media?.removeEventListener('change', syncOS)
    window.removeEventListener('storage', syncTab)
  }
}
