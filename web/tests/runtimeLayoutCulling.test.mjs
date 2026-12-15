import {expect, test} from 'vitest'
import {buildSceneModel, viewportSlots} from '../src/shared/scene/model/sceneModel'

const point = 'a'.repeat(32)
const view = {x: 0, y: 0, width: 100, height: 100}
const rect = (id, x, y, z, bindings = []) => ({
 id, type: 'rect', layerId: 'layer', z,
 transform: [1, 0, 0, 1, x, y], geometry: {width: 20, height: 20}, bindings,
})
const draft = objects => ({canvas: {width: 5000, height: 5000}, layers: [{id: 'layer'}], objects})
const binding = property => [{property, op: 'identity', pointIds: [point], badPolicy: 'placeholder'}]

test.each([
 ['x', 1700, 30, 50, shape => shape.matrix[4]],
 ['y', 30, 1700, 50, shape => shape.matrix[5]],
 ['width', -200, 30, 250, shape => shape.geometry.width],
 ['height', 30, -200, 250, shape => shape.geometry.height],
])('an incremental %s reading can bring a shape into a stationary viewport', (property, x, y, value, read) => {
 const drawing = draft([rect('far-static', 4900, 4900, 1), rect('moving', x, y, 3, binding(property)), rect('inside', 25, 25, 2)])
 const initial = buildSceneModel(drawing, {[point]: {quality: 'bad', value: null}})
 const slots = viewportSlots(initial, view)
 // SceneCanvas reuses this slot map for adjacent sample patches until the raster moves.
 expect([...slots.keys()]).toEqual(['inside', 'moving'])
 const next = buildSceneModel(drawing, {[point]: {quality: 'good', value}}, true, [point])
 expect(next.contentBounds).toBe(initial.contentBounds)
 expect(next.runtimePatch.objectIds.filter(id => slots.has(id))).toEqual(['moving'])
 expect(read(next.shapes[slots.get('moving')])).toBe(value)
 expect(next.runtimePatch.shapeById.get('moving')).toBe(next.shapes[slots.get('moving')])
 const bad = buildSceneModel(drawing, {[point]: {quality: 'bad', value: null}}, true, [point])
 expect(read(bad.shapes[slots.get('moving')])).toBe(read(initial.shapes[slots.get('moving')]))
 expect(bad.runtimePatch.objectIds.filter(id => slots.has(id))).toEqual(['moving'])
})
