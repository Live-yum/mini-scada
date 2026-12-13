import { describe, expect, it } from 'vitest'
import { primitiveSymbol, PRIMITIVE_SYMBOLS } from '../src/shared/scene/model/symbolRegistry'
import { CLICK_TYPES, POINT_TYPES } from '../src/shared/scene/model/compileScene'
import { editorNodeSpec } from '../src/features/screens/editor/editorNode'
import { DRAWABLE_TYPES } from '../src/features/screens/editor/editorCapabilities'

const types = ['rect', 'ellipse', 'text', 'polyline', 'image']

describe('V1 primitive symbols', () => {
  it('preserves the editor/model primitive allowlists and image action distinction', () => {
    expect(PRIMITIVE_SYMBOLS.map(symbol => symbol.kind)).toEqual(types)
    expect(DRAWABLE_TYPES).toEqual(types)
    expect([...CLICK_TYPES]).toEqual(types)
    expect([...POINT_TYPES]).toEqual(types.slice(0, 4))
    for (const type of types.slice(0, 4)) {
      expect(primitiveSymbol(type)).toEqual({ kind: type, pointReference: true, pointerPolicy: 'direct' })
    }
    expect(primitiveSymbol('image')).toEqual({ kind: 'image', pointReference: false, pointerPolicy: 'verified-image' })
  })


  it('selects the same primitive kind in the editor and preserves missing images', () => {
    for (const type of types) {
      const object = { id: 'primitive-' + type, type, layerId: 'main', transform: [1, 0, 0, 1, 0, 0],
        geometry: { width: 120, height: 60, text: 'P1', points: [{ x: 0, y: 0 }, { x: 20, y: 20 }], assetHash: 'a'.repeat(64) },
        style: {}, bindings: [], actions: [] }
      const scene = { canvas: { width: 640, height: 480 }, layers: [{ id: 'main' }], objects: [object] }
      expect(editorNodeSpec(scene, object, () => 'blob:test')?.kind).toBe(type)
      if (type === 'image') expect(editorNodeSpec(scene, object, () => '')?.kind).toBe('missing')
    }
  })

  it('accepts no additional syntax or inherited keys', () => {
    for (const value of ['group', 'pump', 'symbol', 'Text', 'constructor', '__proto__', '', 3, ['rect'], null]) {
      expect(primitiveSymbol(value)).toBeNull()
    }
    expect(Object.isFrozen(PRIMITIVE_SYMBOLS)).toBe(true)
    expect(PRIMITIVE_SYMBOLS.every(Object.isFrozen)).toBe(true)
  })
})
