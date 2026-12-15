import { computed, ref } from 'vue'
import { describe, expect, it } from 'vitest'
import { createEditorSceneLookup, editorObjectsByIds, objectLayer, parentChain, withEditorSceneLookup } from '../src/features/screens/editor/editorCapabilities'

describe('editor scene topology index', () => {
  it('reuses the index across property edits in a 5,000-object drawing', () => {
    let builds = 0
    const scene = ref({
      layers: [{ id: 'base', visible: true }],
      objects: Array.from({ length: 5000 }, (_, i) => ({
        id: 'o' + i, layerId: 'base', parentId: '', transform: [1, 0, 0, 1, i, 0],
        style: { fill: '#333333' },
      })),
    })
    const index = computed(() => { builds++; return createEditorSceneLookup(scene.value) })
    const read = (ids) => withEditorSceneLookup(scene.value, () => editorObjectsByIds(scene.value, ids), index.value)
    expect(read(['o4999', 'o2', 'o2']).map(o => o.id)).toEqual(['o2', 'o4999'])
    const target = scene.value.objects[4999]
    target.style = { fill: '#ffffff' }
    target.transform[4] = 10
    expect(read(['o4999'])[0]).toBe(target)
    expect(read(['o4999'])[0].style.fill).toBe('#ffffff')
    expect(builds).toBe(1)

    // Topology changes rebuild before the next read, including in-place reparenting.
    target.parentId = 'o2'
    const result = withEditorSceneLookup(scene.value, () => parentChain(scene.value, target), index.value)
    expect(result.ok).toBe(true)
    expect(result.chain.map(o => o.id)).toEqual(['o2'])
    expect(builds).toBe(2)
    scene.value.layers[0].visible = false
    expect(withEditorSceneLookup(scene.value, () => objectLayer(scene.value, target), index.value).visible).toBe(false)
    expect(builds).toBe(2)
    scene.value.objects.splice(4999, 1, { ...target, id: 'replacement' })
    expect(read(['o4999', 'replacement']).map(o => o.id)).toEqual(['replacement'])
    expect(builds).toBe(3)
  })

  it('preserves document order for malformed duplicate IDs', () => {
    const scene = { objects: [{ id: 'a', z: 3 }, { id: 'b', z: 1 }, { id: 'a', z: 2 }] }
    const index = createEditorSceneLookup(scene)
    expect(withEditorSceneLookup(scene, () => editorObjectsByIds(scene, ['b', 'a']), index).map(o => o.z)).toEqual([3, 1, 2])
  })
})

describe('indexed selection equivalence', () => {
  it('preserves order, identity, single-pass input and missing IDs at all selection sizes', () => {
    const scene = { objects: Array.from({length: 5000}, (_,i) => ({id:'item-'+i,z:5000-i})) }
    const lookup = createEditorSceneLookup(scene)
    for (const n of [0,1,100,1000,5000]) {
      const sorted = scene.objects.slice(0,n).map(o=>o.id)
      const reverse = [...sorted].reverse()
      const noncontiguous = sorted.filter((_,i)=>i%3!==0)
      for (const ids of [sorted,reverse,noncontiguous,['absent', ...reverse, ...sorted]]) {
        const wanted = new Set(ids)
        const expected = scene.objects.filter(o=>wanted.has(o.id))
        for (const input of [ids, new Set(ids), ids.values()]) {
          const result = withEditorSceneLookup(scene, () => editorObjectsByIds(scene, input), lookup)
          expect(result.length).toBe(expected.length)
          expect(result.every((o,i)=>o===expected[i])).toBe(true)
        }
      }
    }
    expect(withEditorSceneLookup(scene, () => editorObjectsByIds(scene, ['absent']), lookup)).toEqual([])
    const other = {objects:[{id:'item-0'}]}
    expect(withEditorSceneLookup(scene, () => editorObjectsByIds(other, ['item-0']), lookup)[0]).toBe(other.objects[0])
  })
})
