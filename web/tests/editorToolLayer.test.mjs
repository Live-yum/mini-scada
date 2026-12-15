import { test, expect, vi } from 'vitest'
import { Group, Rect, Line, Ellipse, Text } from 'leafer-ui'
import { createEditorToolLayer, pipeShapes, placementShapes } from '../src/features/screens/editor/editorToolLayer'

vi.mock('leafer-ui', () => {
  class Shape {
    constructor(opts) { this.writes = 0; Object.assign(this, opts) }
    set x(value) { this.writes++; this._x = value }
    get x() { return this._x }
    destroy() {
      if (this.disposed) throw Error('double destroy')
      this.disposed = true
    }
    forceUpdate(name) { this.invalidated = name }
  }
  class ToolGroup extends Shape {
    children = []
    add(node) { this.children.push(node) }
    addAt(node, index) { this.children.splice(index, 0, node) }
    remove(node) {
      if (!this.children.includes(node)) throw Error('wrong parent')
      this.children.splice(this.children.indexOf(node), 1)
    }
    destroy() { this.children.forEach(child => child.destroy()); super.destroy() }
  }
  return { Group: ToolGroup, Line: class extends Shape {}, Rect: class extends Shape {},
    Ellipse: class extends Shape {}, Text: class extends Shape {} }
})

test('hover translates one passive group without touching its children or document nodes', () => {
  const root = new Group(), layer = createEditorToolLayer(), owner = Symbol()
  const doc = new Rect({ x: 25 })
  root.add(doc)
  layer.attach(root)
  const items = Array.from({ length: 50 }, (_, i) => ({
    type: 'rect', transform: [1,0,0,1,10 + i,20], geometry: { width: 4, height: 6 }
  }))
  const shapes = placementShapes(items, 2)
  layer.show(owner, shapes, 10, 20)
  const group = root.children[1], nodes = [...group.children]
  expect(group.hittable).toBe(false)
  expect(group.hitChildren).toBe(false)
  for (let i = 0; i < 500; i++) layer.show(owner, shapes, i, i * 2)
  expect(root.children).toEqual([doc, group])
  expect([group.x, group.y]).toEqual([499, 998])
  expect(nodes.every((n,i) => n === group.children[i] && n.writes === 1 && n.x === 10+i &&
    n.hittable === false && n.strokeWidth === 0.75)).toBe(true)
  layer.clear(owner)
  expect(root.children).toEqual([doc])
  expect(nodes.every(n => n.disposed)).toBe(true)
  expect(doc.writes).toBe(1)
})

test('tool switches, stale unmount and remount retain the current owner only', () => {
  const a = new Group(), b = new Group(), layer = createEditorToolLayer()
  const old = Symbol(), active = Symbol()
  const shape = [{ kind: 'rect', props: { x: -10 } }]
  layer.show(old, shape)
  layer.attach(a)
  const oldGroup = a.children[0]
  layer.show(active, shape)
  layer.clear(old)
  expect(oldGroup.disposed).toBe(true)
  expect(a.children).toHaveLength(1)
  const current = a.children[0]
  layer.attach(undefined)
  expect(current.disposed).toBe(true)
  expect(a.children).toHaveLength(0)
  layer.attach(b)
  expect(b.children[0].children[0].x).toBe(-10)
  const handle = new Rect()
  b.add(handle)
  layer.attach(b)
  expect(b.children[0]).toBe(handle)
  layer.show(active, [])
  expect(b.children).toEqual([handle])
})

test('placement reuses the right type and keeps closed vectors and text in paint order', () => {
  const root = new Group(), layer = createEditorToolLayer(), key = Symbol()
  layer.attach(root)
  const make = (type, geometry = {}) => ({ type, transform: [1,0,0,1,-20,7],
    geometry: { width: 30, height: 20, ...geometry }, style: { fill: 'none' } })
  const items = [make('ellipse'), make('text', { text: 'A' }),
    make('polyline', { closed: true, points: [{x:3,y:0},{x:5,y:7},{x:1,y:2}] })]
  layer.show(key, placementShapes(items, 0.5))
  const children = root.children[0].children
  const [ellipse, box, label, polygon] = children
  expect(ellipse).toBeInstanceOf(Ellipse)
  expect(box).toBeInstanceOf(Rect)
  expect(label).toBeInstanceOf(Text)
  expect(polygon).toBeInstanceOf(Line)
  expect(polygon.closed).toBe(true)
  expect(polygon.points).toEqual([3,0,5,7,1,2])
  layer.show(key, placementShapes([make('rect')], 1))
  expect(children).toHaveLength(1)
  expect(children[0]).toBeInstanceOf(Rect)
  expect([ellipse,box,label,polygon].every(node => node.disposed)).toBe(true)
})

test('port rings do not leak into waypoint dots and shifted routes retain flat coordinates', () => {
  const root = new Group(), layer = createEditorToolLayer(), key = Symbol()
  const a = { x: 50, y: 60 }, b = { x: 300, y: 110 }
  layer.attach(root)
  layer.show(key, pipeShapes([a, {x:50,y:110}, b], [{point:a}], b, 'orthogonal', 2))
  const nodes = root.children[0].children
  const [path, ring, dot] = nodes
  expect(path.points).toEqual([50,60,50,110,300,110])
  expect(path.dashPattern).toEqual([3,2])
  expect(ring.width).toBe(12)
  expect(ring.strokeWidth).toBe(1)
  layer.show(key, pipeShapes([a,b], [{point:a}], null, 'orthogonal', 2))
  expect(nodes).toEqual([path,ring])
  expect(dot.disposed).toBe(true)
  expect(ring.width).toBe(6)
  expect(ring.stroke).toBeUndefined()
  expect(ring.fill).toBeTruthy()
  expect(pipeShapes([a,b], [], null, 'flow', 2)).toHaveLength(2)
})

test('in-place lasso append invalidates the existing line, not the document', () => {
  const root = new Group(), layer = createEditorToolLayer(), key = Symbol()
  const coords = [0,0,20,25]
  layer.attach(root)
  const paint = () => layer.show(key, [{kind:'line',props:{points:coords}}])
  paint()
  const line = root.children[0].children[0]
  coords.push(-30,70)
  paint()
  expect(line.points).toBe(coords)
  expect(line.invalidated).toBe('points')
  expect(root.children[0].children[0]).toBe(line)
})
