// Source text can be horizontally scaled about its alignment anchor. Expanding
// the layout box before scaling keeps its left/center/right anchor unchanged.
export function textHorizontalScale(value: unknown, width: number): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0 || value > 100 || !Number.isFinite(width) || width < 0 || width / value > 1e7) return 1
  return value
}

// Explicit source line height is an em multiplier, so later font-size edits
// retain the same layout relationship. Missing and invalid values leave the
// engine's default unchanged.
export function textLineHeight(value: unknown, fontSize: number): number | undefined {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0.5 || value > 3) return undefined
  return value * fontSize
}

// Source-derived top-anchored text keeps the first baseline fixed when its
// explicit line spacing differs from one em. Leafer otherwise adds half the
// leading above that baseline. No offset applies to ordinary/default text.
export function textTopAnchorOffset(value: unknown, fontSize: number, alignment: unknown): number {
  const height = textLineHeight(value, fontSize)
  return alignment === 'top' && height !== undefined ? (fontSize - height) / 2 : 0
}

// Source point-text may reserve an em-relative margin at its alignment
// anchor. Round outwards at native pixel scale, as in the measured GDI+ case.
export function textHorizontalAnchorOffset(value: unknown, fontSize: number, alignment: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0 || value > 0.5) return 0
  const inset = Math.ceil(fontSize * value)
  return alignment === 'right' ? -inset : alignment === 'left' ? inset : 0
}
