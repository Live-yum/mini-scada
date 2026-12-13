import { planPolylineAppend } from '../../../shared/scene/model/scenePolyline'

export type ShapePreset = 'rounded' | 'hexagon' | 'triangle' | 'star' | 'sector'
type Point = { x: number; y: number }

function polar(x: number, y: number, radius: number, angle: number): Point {
  return { x: x + radius * Math.cos(angle), y: y + radius * Math.sin(angle) }
}

function outline(kind: ShapePreset): Point[] {
  if (kind === 'rounded') {
    return [[86, 10], [86, 86], [10, 86], [10, 10]].flatMap(([x, y], corner) =>
      Array.from({ length: 6 }, (_, i) => polar(x, y, 10, (corner - 1 + i / 5) * Math.PI / 2)))
  }
  if (kind === 'sector') {
    return [{x: 48, y: 48}, ...Array.from({ length: 31 }, (_, i) => polar(48, 48, 48, i * Math.PI / 20))]
  }
  const count = kind === 'hexagon' ? 6 : kind === 'star' ? 10 : 3
  const start = kind === 'hexagon' ? 0 : -Math.PI / 2
  return Array.from({ length: count }, (_, i) =>
    polar(48, 48, kind === 'star' && i % 2 ? 20 : 48, start + 2 * Math.PI * i / count))
}

// Keep presets in the native closed-polyline format for editing and round trips.
export function planShapePreset(scene: unknown, id: string, kind: ShapePreset) {
  const plan = planPolylineAppend(scene, id)
  if (!plan) return null
  const raw = outline(kind)
  const left = Math.min(...raw.map(p => p.x)), top = Math.min(...raw.map(p => p.y))
  const points = raw.map(p => ({ x: +((p.x - left).toFixed(3)), y: +((p.y - top).toFixed(3)) }))
  const width = Math.max(...points.map(p => p.x)), height = Math.max(...points.map(p => p.y))
  plan.objects[0].geometry = { width, height, points, closed: true }
  plan.objects[0].style = { fill: '#d8d8d8', stroke: '#999999', strokeWidth: 1 }
  return plan
}
