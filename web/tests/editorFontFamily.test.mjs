import assert from 'node:assert/strict'
import { test } from 'vitest'
import { applyEditorInput } from '../src/features/screens/editor/editorInputRules'
import { editorTextOptions } from '../src/features/screens/editor/editorShapePresentation'
import { sceneFontFamily } from '../src/shared/scene/model/sceneFont'

test('plain Latin and Chinese families are stored and resolved identically by both canvases', () => {
  const figure = {
    id: 'sample-mgp-label', type: 'text', sourceRef: { format: 'HT', objectId: 6 },
    transform: [1, 0, 0, 1, 7, 12], geometry: { text: '主机柜' },
    style: { fontFamily: 'Arial', fontSize: 19, fill: '#121212' }, bindings: [], actions: [],
  }
  const before = structuredClone(figure)
  for (const family of ['Noto Sans CJK SC', '宋体', 'ABC_123-Bold', 'A'.repeat(80)]) {
    assert.equal(applyEditorInput(figure, 'fontFamily', ' ' + family + ' ').status, 'applied')
    assert.deepEqual(figure, { ...before, style: { ...before.style, fontFamily: family } })
    assert.equal(editorTextOptions(figure.style).fontFamily, sceneFontFamily(family))
    assert.ok(editorTextOptions(figure.style).fontFamily.startsWith(`"${family}", `))
  }
  assert.equal(applyEditorInput(figure, 'fontFamily', '').status, 'applied')
  const {fontFamily, ...fallbackStyle} = before.style
  assert.deepEqual(figure, {...before, style: fallbackStyle})
  assert.equal(editorTextOptions(figure.style).fontFamily, sceneFontFamily(undefined))
})

test('rejects CSS lists, controls, escapes and overlong names without mutating the text', () => {
  const figure = {type:'text', style:{fontFamily:'Arial'}}
  for (const input of ['Arial, monospace', 'url(https://example.invalid/font)', 'Arial";', 'A\\B', 'A\n', 'A\u202eB', 'A'.repeat(81)]) {
    assert.equal(applyEditorInput(figure, 'fontFamily', input).status, 'invalid', JSON.stringify(input))
    assert.deepEqual(figure, {type:'text', style:{fontFamily:'Arial'}})
  }
  const rect = {type:'rect', style:{}}
  assert.equal(applyEditorInput(rect, 'fontFamily', 'Arial').status, 'ignored')
  assert.deepEqual(rect, {type:'rect', style:{}})
})
