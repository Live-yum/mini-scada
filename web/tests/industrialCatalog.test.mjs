import { SCENE_OBJECT_LIMIT } from '../src/shared/scene/model/sceneLimits'
import { expect, test } from 'vitest'
import { catalogCategories, industrialCatalog, catalogPreviewBox } from '../src/components/editor/industrialCatalog'
import { insertEditorPreset } from '../src/components/editor/editorPresets'

test('every catalog group works, and vector symbols add native geometry to the first editable layer', () => {
  const scene = {schemaVersion: 1, mode: 'editable', canvas: {width: 800,height: 600},
    layers: [{id: 'locked', locked: true}, {id: 'active'}], assets: [], objects: []}
  for (const category of catalogCategories) expect(industrialCatalog.some(item => item.category === category.id)).toBe(true)
  const native = industrialCatalog.filter(item => 'objects' in item)
  expect(native.length).toBeGreaterThanOrEqual(9)
  for (const item of native) {
    const viewBox = catalogPreviewBox(item.objects).split(' ').map(Number)
    expect(viewBox.every(Number.isFinite)).toBe(true)
    expect(viewBox.slice(2).every(value => value > 0)).toBe(true)
    const result = insertEditorPreset(scene, item, 'catalog-aaaaaaaa')
    expect(result.objectIds.length).toBe(item.objects.length)
    expect(result.scene.assets).toEqual([])
    expect(scene.objects).toEqual([])
    for (const object of result.scene.objects) {
      expect(['rect','ellipse','text','polyline']).toContain(object.type)
      expect(object.layerId).toBe('active')
      expect(object.geometry.width).toBeGreaterThan(0)
      expect(object.geometry.height).toBeGreaterThan(0)
      expect(object.bindings).toEqual([])
      expect(object.actions).toEqual([])
    }
  }
})

test('catalog inserts on a 2829-element drawing up to, but not beyond, the runtime budget', () => {
  const sample = industrialCatalog.find(item => item.key === 'pipe')
  const scene = {layers: [{id: 'active'}], objects: Array.from({length: 2829}, (_, i) => ({id: `part-${i}`}))}
  expect(insertEditorPreset(scene, sample, 'catalog-aaaaaaaa').scene.objects.length).toBe(2832)
  const nearLimit = {...scene,objects:Array(SCENE_OBJECT_LIMIT-2).fill(null)}
  expect(insertEditorPreset(nearLimit, sample, 'catalog-aaaaaaaa')===null).toBe(true)
  const large = {...scene,objects:Array.from({length:10000},(_,i)=>({id:'part-'+i}))}
  expect(insertEditorPreset(large, sample, 'catalog-aaaaaaaa')?.scene.objects.length).toBe(10003)
})
