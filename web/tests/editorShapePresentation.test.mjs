import assert from 'node:assert/strict'
import { test } from 'vitest'
import { editorPaintOptions, editorPolylineOptions, editorTextOptions } from '../src/features/screens/editor/editorShapePresentation'

test('MGP static styles survive in the editor without accepting executable paint or font values', () => {
  const style = {fill: '#99aabb', stroke: '#123456', strokeWidth: 2, opacity: 0.8, fontFamily: '宋体', textAlign: 'center', textVAlign: 'middle', fontWeight: 'bold', fontStyle: 'italic'}
  assert.deepEqual(editorPaintOptions(style, 'polyline', false), {fill: '#99aabb', stroke: '#123456', strokeWidth: 2, opacity: 0.8})
  assert.deepEqual(editorTextOptions(style), {fontSize: 16, fontFamily: '"宋体", "Mini SCADA CJK", sans-serif', textAlign: 'center', verticalAlign: 'middle', fontWeight: 'bold', italic: true, lineHeight: undefined, textWrap: undefined})
  assert.equal(editorTextOptions({...style, fontSize: 40, textLineHeight: 1}).lineHeight, 40)
  assert.equal(editorPaintOptions({fill: 'url(https://example.invalid)'}, 'polyline', false).fill, undefined)
  assert.equal(editorTextOptions({fontFamily: 'url(evil)'}).fontFamily, 'sans-serif, "Mini SCADA CJK"')
  assert.equal(editorPaintOptions({opacity: .8}, 'rect', true).opacity, .2)
})

test('closed editable polyline keeps its closure and validated line options', () => {
  assert.deepEqual(editorPolylineOptions({closed: true}, {dashPattern: [2, 4], endArrow: 'diamond'}), {
    closed: true, dashPattern: [2, 4], dashOffset: undefined, startArrow: undefined, endArrow: 'diamond',
  })
  assert.equal(editorPolylineOptions({closed: false}, {}).closed, false)
})

test('editor opacity composes every static ancestor, matching the runtime and safe ungroup result', () => {
  const parents=[{opacity:0.5},{opacity:0.2}]
  assert.equal(editorPaintOptions({opacity:0.8},'rect',false,parents).opacity,0.8*0.5*0.2)
  assert.equal(editorPaintOptions({opacity:0.8},'rect',true,parents).opacity,0.8*0.5*0.2*0.25)
  assert.equal(editorPaintOptions({opacity:0.8},'polyline',false,[{opacity:0}]).opacity,0)
  assert.equal(editorPaintOptions({opacity:0.8},'image',false,[{},null]).opacity,0.8)
})

// Keep the editor and runtime contract deliberately narrow: other source
// wrapping modes have not been established by the supplied MGP reference.
test('editor only maps explicit no-soft-wrap while leaving legacy text at its engine default', () => {
  assert.equal(editorTextOptions({textWrap: 'none'}).textWrap, 'none')
  for (const value of [undefined, null, '', 'normal', 'break', 'NONE', true, {run: 'none'}]) {
    assert.equal(editorTextOptions({textWrap: value}).textWrap, undefined)
  }
})
