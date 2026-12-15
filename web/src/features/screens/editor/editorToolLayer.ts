import { computed } from 'vue'
import { Group, Rect, Ellipse, Line, Text, type Leafer } from 'leafer-ui'
import { displayMode, preference } from '../../../shared/presentation/appearance'
import type { Position } from './editorPlacement'

// The active tool shares the editor's transform, raster window and scheduler.
// Never insert a transient node in the document registry or the command history.
const constructors = { rect: Rect, ellipse: Ellipse, line: Line, text: Text }
type Kind = keyof typeof constructors
type Node = Rect | Ellipse | Line | Text
type Shape = { kind: Kind; props: Record<string, unknown> }
type Frame = { owner: symbol; shapes: Shape[]; x: number; y: number }

export function createEditorToolLayer() {
  let target: Leafer | undefined
  let group: Group | undefined
  let frame: Frame | undefined
  const nodes: { kind: Kind; node: Node }[] = []

  function detach() {
    if (!group) return
    target?.remove(group)
    group.destroy()
    group = undefined
    nodes.length = 0
  }

  function paint(movedOnly: boolean) {
    if (!target || !frame) return
    if (!group) {
      group = new Group({ hittable: false, hitChildren: false })
      target.add(group)
      movedOnly = false
    }
    group.x = frame.x
    group.y = frame.y
    if (movedOnly) return
    const shapes = frame.shapes
    for (let i = 0; i < shapes.length; i++) {
      const { kind, props } = shapes[i]
      const old = nodes[i]
      if (old?.kind === kind) {
        // A lasso appends to its flat buffer. Notify Leafer without copying
        // every preceding vertex or serializing an SVG on every pointer event.
        const appended = old.node instanceof Line && old.node.points === props.points
        Object.assign(old.node, props)
        if (appended) old.node.forceUpdate('points')
      } else {
        if (old) {
          group.remove(old.node)
          old.node.destroy()
        }
        const node = new constructors[kind]({ ...props, hittable: false })
        group.addAt(node, i)
        nodes[i] = { kind, node }
      }
    }
    while (nodes.length > shapes.length) {
      const { node } = nodes.pop()!
      group.remove(node)
      node.destroy()
    }
  }

  function clear(owner: symbol) {
    if (frame?.owner !== owner) return
    frame = undefined
    detach()
  }

  function show(owner: symbol, shapes: Shape[], x = 0, y = 0) {
    if (!shapes.length) return clear(owner)
    if (frame && frame.owner !== owner) detach()
    const movedOnly = frame?.owner === owner && frame.shapes === shapes
    frame = { owner, shapes, x, y }
    paint(movedOnly)
  }

  function attach(next: Leafer | undefined) {
    if (target !== next) {
      detach()
      target = next
      if (next) paint(false)
    } else if (target && group && target.children.at(-1) !== group) {
      // A document edit or a new selection may have appended handles.
      target.remove(group)
      target.add(group)
    }
  }
  return { attach, show, clear }
}
export type EditorToolLayer = ReturnType<typeof createEditorToolLayer>

// Read the active tokens only when the palette changes, not while moving.
export const toolPalette = computed(() => {
  void preference.value.design
  void displayMode.value
  const css = typeof getComputedStyle === 'function' ? getComputedStyle(document.documentElement) : undefined
  const primary = css?.getPropertyValue('--c-primary').trim() || '#1890ff'
  const muted = css?.getPropertyValue('--c-muted').trim() || '#6b7280'
  return { primary, muted, tint: /^#[0-9a-f]{6}$/i.test(primary) ? primary + '3b' : '#1890ff3b' }
})

export function coordinates(points: readonly Position[]): number[] {
  const result = new Array<number>(points.length * 2)
  for (let i = 0; i < points.length; i++) {
    result[i * 2] = points[i].x
    result[i * 2 + 1] = points[i].y
  }
  return result
}

export function placementShapes(items: Record<string, any>[], zoom: number): Shape[] {
  const { primary, tint } = toolPalette.value
  const shapes: Shape[] = []
  for (const { type, geometry, transform, style } of items) {
    const x = transform[4], y = transform[5]
    const common = { x, y, opacity: 0.8, stroke: style?.stroke || primary,
      strokeWidth: 1.5 / zoom, strokeAlign: 'center' }
    const fill = style?.fill === 'none' ? undefined : style?.fill
    if (geometry.points) {
      shapes.push({ kind: 'line', props: { ...common, points: coordinates(geometry.points),
        closed: !!geometry.closed, fill } })
    } else {
      const { width, height } = geometry
      const ellipse = type === 'ellipse'
      shapes.push({ kind: ellipse ? 'ellipse' : 'rect', props: { ...common, width, height,
        fill: ellipse ? fill : type === 'rect' && style?.fill ? fill : tint } })
      if (type === 'text') shapes.push({ kind: 'text', props: { x, y, opacity: 0.8,
        text: geometry.text, fill: fill || primary, fontSize: style?.fontSize || 14 } })
    }
  }
  return shapes
}

export function pipeShapes(path: readonly Position[], waypoints: readonly { point: Position }[],
  port: Position | null, mode: string | undefined, zoom: number): Shape[] {
  const { primary, muted } = toolPalette.value
  const shapes: Shape[] = []
  if (path.length >= 2) {
    const points = coordinates(path)
    if (mode === 'flow' || mode === 'path') {
      shapes.push({ kind: 'line', props: { points, stroke: muted, strokeWidth: 10 } })
      shapes.push({ kind: 'line', props: { points, stroke: primary, strokeWidth: 10, dashPattern: [20, 30] } })
    } else if (mode === 'edge') {
      shapes.push({ kind: 'line', props: { points, stroke: muted, strokeWidth: 1 } })
    } else {
      shapes.push({ kind: 'line', props: { points, stroke: primary,
        strokeWidth: 3 / zoom, dashPattern: [6 / zoom, 4 / zoom] } })
    }
  }
  if (port) shapes.push({ kind: 'ellipse', props: { x: port.x - 6, y: port.y - 6,
    width: 12, height: 12, stroke: primary, strokeWidth: 2 / zoom, strokeAlign: 'center', fill: undefined } })
  for (const { point } of waypoints) shapes.push({ kind: 'ellipse',
    props: { x: point.x - 3, y: point.y - 3, width: 6, height: 6, fill: primary, stroke: undefined } })
  return shapes
}
