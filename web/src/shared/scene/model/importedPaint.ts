// Only static, validated colours reach Leafer. Relative endpoints track resize.
export function polygonFill(fill: string | undefined, style: Record<string, unknown>) {
  const end = style.gradientColor
  const dir = style.gradientDirection
  if (!fill || typeof end !== 'string' || !/^#(?:[a-f0-9]{3,4}|[a-f0-9]{6}|[a-f0-9]{8})$/i.test(end)) return fill
  if (dir !== 'linear.east' && dir !== 'linear.south') return fill
  return { type: 'linear', from: dir === 'linear.east' ? 'left' : 'top',
    to: dir === 'linear.east' ? 'right' : 'bottom', stops: [fill, end] }
}

// Only auto-scaled, centred single-line tags opt in. Respect a narrower
// source ratio when the natural text would exceed the original box.
export function fitTagScale(scale: number, width: number, measured: number) {
  if (!Number.isFinite(measured) || measured <= 0 || width <= 0) return scale
  if (measured <= width) return 1
  return Math.min(scale, width / measured)
}

const baselines = new Map<string, number>()
let context: CanvasRenderingContext2D | null | undefined

// HT uses a middle baseline, Leafer uses an alphabetic baseline with a
// 0.35 em descent-to-centre distance. Measure fonts once per face and size.
export function importedTextOffset(style: Record<string, unknown>, fontSize: number, family: string,
  width: number, height: number, align: string, vertical: string, text = '', scale = 1) {
  if (style.htText !== true || typeof document === 'undefined') return undefined
  context ??= document.createElement('canvas').getContext('2d')
  if (!context) return undefined
  const font = (style.fontStyle === 'italic' ? 'italic ' : '') +
    (style.fontWeight === 'bold' ? 'bold ' : '') + fontSize + 'px ' + family
  let baseline = baselines.get(font)
  if (baseline === undefined) {
    context.font = font
    context.textBaseline = 'middle'
    baseline = -context.measureText('M').alphabeticBaseline
    if (!Number.isFinite(baseline)) return undefined
    if (baselines.size >= 256) baselines.clear()
    baselines.set(font, baseline)
  }
  const dx = align === 'center' ? Math.round(width / 2) - width / 2 : align === 'right' ? -2 : 2
  const center = vertical === 'middle' ? Math.round(height / 2) - height / 2 : 0
  // A top-aligned row in HT uses approximately 1.35em of leading.
  const leading = vertical === 'top' ? -0.075 * fontSize : 0
  let dy = baseline - 0.35 * fontSize + center + leading
  if (align === 'center' && vertical === 'middle' && scale !== 1 && style.textWrap === 'none' &&
      !style.textAnchorInset && !style.textLineHeight && text && !/[\r\n]/.test(text)) {
    context.font = font
    const measured = context.measureText(text).width
    scale = fitTagScale(scale, width, measured)
    // Compressed labels use the box centre, avoiding a second vertical
    // rounding when the label and its backing plate have different heights.
    if (scale < 1) dy = 0
  }
  return {dx, dy, scale}
}
