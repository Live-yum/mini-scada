type XY = Readonly<{x: number; y: number}>

// Quantize only near a visible grid line, in screen pixels rather than drawing
// units. A pointer moving in one axis must never nudge the stationary axis.
export function gridSnapDelta(anchor: XY, delta: XY, step: number, zoom: number): XY {
  if (![anchor.x, anchor.y, delta.x, delta.y, step, zoom].every(Number.isFinite) || step <= 0 || zoom <= 0) return delta
  const axis = (origin: number, motion: number) => {
    if (Math.abs(motion) < 0.001) return motion
    const end = origin + motion
    const nearest = Math.round(end / step) * step
    const limit = Math.min(step / 2, 5 / zoom)
    return Math.abs(nearest - end) <= limit ? nearest - origin : motion
  }
  return {x:axis(anchor.x,delta.x), y:axis(anchor.y,delta.y)}
}
