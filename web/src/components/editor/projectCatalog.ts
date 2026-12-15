import {catalogPreviewBounds} from './industrialCatalog'
import type {EditorPresetPrimitive} from './editorPresets'
import type {MiniShape} from './paintMinimap'

const color = (value: unknown) =>
  typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value) ? value : undefined

/** Native symbols only: no image URLs, HTML, SVG parsing or runtime actions. */
export function projectCatalog(objects: readonly EditorPresetPrimitive[], width: number, height: number) {
  const bounds = catalogPreviewBounds(objects)
  const scale = Math.min(width / bounds.width, height / bounds.height)
  const box = {
    x: bounds.x - (width / scale - bounds.width) / 2,
    y: bounds.y - (height / scale - bounds.height) / 2,
    width: width / scale, height: height / scale,
  }
  const shapes: MiniShape[] = []
  for (const object of objects) {
    const {type, style} = object
    if (type !== 'rect' && type !== 'ellipse' && type !== 'polyline' && type !== 'text') continue
    const shape: MiniShape = {
      kind: type === 'polyline' && object.closed ? 'polygon' : type,
      width: object.width ?? 0, height: object.height ?? 0,
      matrix: [1, 0, 0, 1, object.x ?? 0, object.y ?? 0],
      fill: color(style?.fill) ?? 'transparent',
      // The shared preview painter uses CSS-space strokes in its final pass.
      strokeWidth: 0,
    }
    if (typeof style?.strokeWidth === 'number' && style.strokeWidth > 0) {
      shape.stroke = color(style.stroke)
      shape.strokeWidth = style.strokeWidth * scale
    }
    if (type === 'text') {
      shape.text = object.text
      shape.fontSize = typeof style?.fontSize === 'number' ? style.fontSize : 14
    } else if (type === 'polyline') {
      shape.points = []
      for (const point of object.points ?? []) shape.points.push(point.x, point.y)
    }
    shapes.push(shape)
  }
  return {box, shapes}
}
