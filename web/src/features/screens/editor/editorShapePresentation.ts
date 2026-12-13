// Static editor paint mirrors the runtime's bounded color/typography options.
// Only recognized primitives go to the canvas engine (never raw source data).
import { polylineRenderOptions } from '../../../shared/scene/model/polylineStyle'
import { textLineHeight } from '../../../shared/scene/model/textLayout'
import { sceneFontFamily } from '../../../shared/scene/model/sceneFont'
import { record } from './editorSceneModel'

const color = /^#(?:[a-f\d]{3}|[a-f\d]{4}|[a-f\d]{6}|[a-f\d]{8})$/i
const bounded = (value: unknown, fallback: number, max: number): number =>
  typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.min(max, value)) : fallback
const paint = (value: unknown, fallback?: string): string | undefined =>
  value === 'none' ? undefined : typeof value === 'string' && (color.test(value) || value === 'transparent' || value === 'black' || value === 'white') ? value : fallback

export function editorPaintOptions(rawStyle: unknown, kind: unknown, faint: boolean, ancestorStyles: unknown[] = []) {
  const style = record(rawStyle)
  let opacity = bounded(style.opacity, 1, 1)
  for (const ancestor of ancestorStyles) opacity *= bounded(record(ancestor).opacity, 1, 1)
  return {
    fill: paint(style.fill, kind === 'text' ? '#000' : undefined),
    stroke: paint(style.stroke),
    strokeWidth: bounded(style.strokeWidth, 0, 1024),
    opacity: faint ? opacity * 0.25 : opacity,
  }
}

export function editorTextOptions(rawStyle: unknown) {
  const style = record(rawStyle)
  const fontSize = Math.max(1, bounded(style.fontSize, 16, 512))
  return {
    fontSize,
    fontFamily: sceneFontFamily(style.fontFamily),
    textAlign: style.textAlign === 'center' || style.textAlign === 'right' ? style.textAlign : 'left',
    verticalAlign: style.textVAlign === 'middle' || style.textVAlign === 'bottom' ? style.textVAlign : 'top',
    fontWeight: style.fontWeight === 'bold' ? 'bold' : undefined,
    italic: style.fontStyle === 'italic',
    lineHeight: textLineHeight(style.textLineHeight, fontSize),
    // Importers may opt a proven source text into no soft wrapping.
    // Never promote unknown source values to engine options.
    textWrap: style.textWrap === 'none' ? 'none' : undefined,
  } as const
}

export function editorPolylineOptions(rawGeometry: unknown, rawStyle: unknown) {
  const geometry = record(rawGeometry)
  const {dashPattern, dashOffset, startArrow, endArrow} = polylineRenderOptions(rawStyle, false)
  const closed = geometry.closed === true
  return {closed, dashPattern, dashOffset, startArrow, endArrow}
}
