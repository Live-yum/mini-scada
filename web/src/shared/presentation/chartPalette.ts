import { computed } from 'vue'
import { displayMode, preference } from './appearance'

// ECharts paints pixels, not DOM. Read the palette once for each appearance
// change, not for each incoming point. Server-side tests have no CSSOM.
export const chartPalette = computed(() => {
  const { design } = preference.value
  const mode = displayMode.value
  const css = typeof document !== 'undefined' && typeof getComputedStyle === 'function'
    ? getComputedStyle(document.documentElement) : null
  const read = (token: string, fallback: string) =>
    css?.getPropertyValue('--' + token).trim() || fallback
  const primary = read('c-primary', '#1056b6')
  const muted = read('c-muted', '#52667c')
  const line = read('c-line', '#cdd9e5')
  const panel = read('c-panel', '#fff')
  const strong = read('c-line-strong', '#879bb2')
  const textStyle = { color: read('c-text', '#11253f') }
  const axisLabel = { color: muted }
  const axis = {
    axisLabel, axisLine: { lineStyle: { color: strong } },
    axisTick: { lineStyle: { color: strong } }, splitLine: { lineStyle: { color: line } },
  }
  const slider = {
    fillerColor: read('c-primary-soft', '#e5efff'), backgroundColor: panel,
    borderColor: line, textStyle, moveHandleStyle: { color: strong },
    handleStyle: { color: panel, borderColor: primary },
    dataBackground: { lineStyle: { color: strong }, areaStyle: { color: line } },
    selectedDataBackground: { lineStyle: { color: primary }, areaStyle: { color: primary, opacity: 0.24 } },
  }
  const tooltip = { backgroundColor: panel, borderColor: strong, textStyle }
  const legend = { textStyle, inactiveColor: muted, pageIconColor: primary,
    pageIconInactiveColor: strong, pageTextStyle: textStyle }
  const other = read('ui-chart-other', '#007369, #9b4816, #8345b4').split(/,\s*/)
  return { design, mode, primary, colors: [primary, ...other], legend, tooltip, axis, slider }
})
