import { test } from 'vitest'
import assert from 'node:assert/strict'
import {
  CANVAS_BACKGROUND_DEFAULT, CANVAS_BACKGROUND_NONE, CANVAS_MAX_SIZE, CANVAS_MIN_SIZE, DEFAULT_CANVAS_SETTINGS_DRAFT,
  applyCanvasSettings, canvasBackgroundFill, canvasSettingsDraft, normalizeCanvasColor, normalizeCanvasDimension,
  validateCanvasSettings,
} from '../src/features/screens/editor/editorCanvasSettings'

const scene = (over = {}) => ({
  schemaVersion: 1,
  canvas: { width: 1280, height: 720 },
  mode: 'editable',
  layers: [{ id: 'main' }],
  assets: [{ hash: 'a'.repeat(64), mime: 'image/png', kind: 'image' }],
  objects: [{ id: 'o1', type: 'rect', layerId: 'main', z: 0, transform: [1, 0, 0, 1, 10, 20], geometry: { width: 40, height: 20 }, style: {}, bindings: [{ property: 'fill', pointIds: ['p1'], op: 'identity' }], actions: [] }],
  ...over,
})

test('canvas dimensions accept only integers in 1..50000', () => {
  assert.equal(CANVAS_MIN_SIZE, 1)
  assert.equal(CANVAS_MAX_SIZE, 50000)
  for (const value of [1, 800, 4097, 50000, '1', ' 1280 ', '50000']) assert.equal(normalizeCanvasDimension(value), Number(String(value).trim()), 'accept ' + JSON.stringify(value))
  for (const value of [0, -1, 1.5, 50001, 1e9, '0', '-1', '1.5', 'abc', '', ' ', '1e2', null, undefined, true, {}, []]) {
    assert.equal(normalizeCanvasDimension(value), null, 'reject ' + JSON.stringify(value))
  }
})

test('canvas colors accept the runtime hex whitelist and normalize case', () => {
  assert.equal(normalizeCanvasColor('#AABBCC'), '#aabbcc')
  assert.equal(normalizeCanvasColor(' #abc '), '#abc')
  assert.equal(normalizeCanvasColor('#aabbccdd'), '#aabbccdd')
  for (const value of ['red', '#12', '#12345', '#GGGGGG', '', null, undefined, 12]) assert.equal(normalizeCanvasColor(value), null, 'reject ' + JSON.stringify(value))
})

test('the settings dialog draft reflects the current canvas and background', () => {
  assert.deepEqual(canvasSettingsDraft(scene()), { width: '1280', height: '720', color: '#ffffff', transparent: false, fit: 'contain', align: 'center', overflow: 'auto' })
  assert.deepEqual(canvasSettingsDraft(scene({ canvas: { width: 800, height: 600, background: '#AABBCC' } })), { width: '800', height: '600', color: '#aabbcc', transparent: false, fit: 'contain', align: 'center', overflow: 'auto' })
  assert.deepEqual(canvasSettingsDraft(scene({ canvas: { width: 320, height: 240, background: 'none' } })), { width: '320', height: '240', color: '#ffffff', transparent: true, fit: 'contain', align: 'center', overflow: 'auto' })
  assert.deepEqual(canvasSettingsDraft(scene({ canvas: { width: 320, height: 240, background: 'transparent' } })), { width: '320', height: '240', color: '#ffffff', transparent: true, fit: 'contain', align: 'center', overflow: 'auto' })
  assert.deepEqual(canvasSettingsDraft(scene({ canvas: { width: 320, height: 240, background: '#abc' } })), { width: '320', height: '240', color: '#aabbcc', transparent: false, fit: 'contain', align: 'center', overflow: 'auto' })
  assert.deepEqual(canvasSettingsDraft(scene({ canvas: { width: 320, height: 240, background: 'black' } })).color, '#000000')
  assert.deepEqual(canvasSettingsDraft(scene({ canvas: { width: 0, height: 'bad' } })), { width: '0', height: '', color: '#ffffff', transparent: false, fit: 'contain', align: 'center', overflow: 'auto' })
  assert.deepEqual(canvasSettingsDraft(null), DEFAULT_CANVAS_SETTINGS_DRAFT)
  assert.deepEqual(canvasSettingsDraft('nope'), DEFAULT_CANVAS_SETTINGS_DRAFT)
})

test('validation reports每 field without writing invalid values', () => {
  const valid = validateCanvasSettings({ width: '1920', height: '1080', color: '#123456', transparent: false })
  assert.equal(valid.ok, true)
  assert.deepEqual(valid.settings, { width: 1920, height: 1080, background: '#123456' })
  const transparent = validateCanvasSettings({ width: 640, height: 480, color: 'red', transparent: true })
  assert.equal(transparent.ok, true)
  assert.deepEqual(transparent.settings, { width: 640, height: 480, background: CANVAS_BACKGROUND_NONE })
  const width = validateCanvasSettings({ width: '0', height: '1080', color: '#123456', transparent: false, fit: 'none', align: 'top-left', overflow: 'auto' })
  assert.equal(width.ok, false)
  assert.deepEqual(width.issues.map(issue => issue.field), ['width'])
  assert.match(width.message, /画布宽度需为 1–50000 的整数/)
  const height = validateCanvasSettings({ width: '1920', height: '1.5', color: '#123456', transparent: false, fit: 'none', align: 'top-left', overflow: 'auto' })
  assert.equal(height.ok, false)
  assert.deepEqual(height.issues.map(issue => issue.field), ['height'])
  const color = validateCanvasSettings({ width: '1920', height: '1080', color: 'red', transparent: false, fit: 'none', align: 'top-left', overflow: 'auto' })
  assert.equal(color.ok, false)
  assert.deepEqual(color.issues.map(issue => issue.field), ['color'])
  assert.match(color.message, /背景色需为 #RRGGBB/)
  const multiple = validateCanvasSettings({ width: '', height: '50001', color: '#12345', transparent: false, fit: 'none', align: 'top-left', overflow: 'auto' })
  assert.equal(multiple.ok, false)
  assert.deepEqual(multiple.issues.map(issue => issue.field), ['width', 'height', 'color'])
  assert.equal(multiple.message.split('；').length, 3)
  assert.equal(validateCanvasSettings(null).ok, false)
  assert.equal(validateCanvasSettings(undefined).ok, false)
})

test('applying settings only rewrites canvas size/background and keeps objects, layers and bindings', () => {
  const base = scene()
  const result = applyCanvasSettings(base, { width: 1920, height: 1080, background: '#123456' })
  assert.ok(result)
  assert.equal(result.changed, true)
  assert.notEqual(result.scene, base)
  assert.deepEqual(result.scene.canvas, { width: 1920, height: 1080, background: '#123456' })
  assert.equal(result.scene.objects, base.objects, 'objects keep their reference')
  assert.equal(result.scene.layers, base.layers, 'layers keep their reference')
  assert.equal(result.scene.assets, base.assets, 'assets keep their reference')
  assert.equal(result.scene.schemaVersion, 1)
  assert.deepEqual(result.scene.objects[0].bindings, base.objects[0].bindings)
})

test('no-op applies return the same scene so the editor does not mark it dirty', () => {
  const base = scene()
  const same = applyCanvasSettings(base, { width: 1280, height: 720, background: CANVAS_BACKGROUND_DEFAULT })
  assert.ok(same)
  assert.equal(same.changed, false)
  assert.equal(same.scene, base)
  const withNone = scene({ canvas: { width: 1280, height: 720, background: 'none' } })
  const keepNone = applyCanvasSettings(withNone, { width: 1280, height: 720, background: 'none' })
  assert.equal(keepNone.changed, false)
  assert.equal(keepNone.scene, withNone)
  const withTransparent = scene({ canvas: { width: 1280, height: 720, background: 'transparent' } })
  assert.equal(applyCanvasSettings(withTransparent, { width: 1280, height: 720, background: 'none' }).changed, false)
})

test('background changes are written and other canvas keys are preserved', () => {
  const base = scene({ canvas: { width: 1280, height: 720, fit: 'contain' } })
  const transparent = applyCanvasSettings(base, { width: 1280, height: 720, background: 'none' })
  assert.ok(transparent)
  assert.equal(transparent.changed, true)
  assert.deepEqual(transparent.scene.canvas, { width: 1280, height: 720, fit: 'contain', background: 'none' })
  const color = applyCanvasSettings(scene({ canvas: { width: 1280, height: 720, background: '#000000' } }), { width: 1280, height: 720, background: '#ffffff' })
  assert.equal(color.changed, true)
  assert.equal(color.scene.canvas.background, '#ffffff')
  const resizeOnly = applyCanvasSettings(scene(), { width: 640, height: 480, background: CANVAS_BACKGROUND_DEFAULT })
  assert.equal(resizeOnly.changed, true)
  assert.deepEqual(resizeOnly.scene.canvas, { width: 640, height: 480 }, 'unchanged default background stays absent')
})

test('applying an invalid scene or settings returns null instead of corrupting the scene', () => {
  assert.equal(applyCanvasSettings(null, { width: 10, height: 10, background: '#ffffff' }), null)
  assert.equal(applyCanvasSettings([], { width: 10, height: 10, background: '#ffffff' }), null)
  assert.equal(applyCanvasSettings('scene', { width: 10, height: 10, background: '#ffffff' }), null)
  assert.equal(applyCanvasSettings(scene(), { width: 0, height: 10, background: '#ffffff' }), null)
  assert.equal(applyCanvasSettings(scene(), { width: 10, height: 50001, background: '#ffffff' }), null)
  assert.equal(applyCanvasSettings(scene(), { width: 10, height: 10, background: 'red' }), null)
})

test('the editor fill maps none/transparent to a transparent Leafer fill', () => {
  assert.equal(canvasBackgroundFill(undefined), CANVAS_BACKGROUND_DEFAULT)
  assert.equal(canvasBackgroundFill('none'), 'transparent')
  assert.equal(canvasBackgroundFill('transparent'), 'transparent')
  assert.equal(canvasBackgroundFill('#AABBCC'), '#aabbcc')
  assert.equal(canvasBackgroundFill('black'), 'black')
  assert.equal(canvasBackgroundFill('white'), 'white')
  assert.equal(canvasBackgroundFill('red'), CANVAS_BACKGROUND_DEFAULT)
  assert.equal(canvasBackgroundFill('red', '#000000'), '#000000')
})

test('layout settings round-trip while absent legacy defaults stay absent',()=>{
 const base=scene()
 const draft=canvasSettingsDraft(base)
 assert.deepEqual([draft.fit,draft.align,draft.overflow],['contain','center','auto'])
 const validated=validateCanvasSettings(draft)
 assert.equal(validated.ok,true)
 assert.equal(applyCanvasSettings(base,validated.settings).changed,false)
 const edited=validateCanvasSettings({...draft,fit:'width',align:'center',overflow:'hidden'})
 assert.equal(edited.ok,true)
 const result=applyCanvasSettings(base,edited.settings)
 assert.equal(result.changed,true)
 assert.deepEqual(result.scene.canvas,{width:1280,height:720,fit:'width',overflow:'hidden'})
 assert.equal(result.scene.objects,base.objects)
 assert.equal(result.scene.assets,base.assets)
 const reopened=canvasSettingsDraft(JSON.parse(JSON.stringify(result.scene)))
 assert.deepEqual([reopened.fit,reopened.align,reopened.overflow],['width','center','hidden'])
 assert.equal(applyCanvasSettings(result.scene,validateCanvasSettings(reopened).settings).changed,false)
})

test('invalid viewport values are rejected instead of silently overwritten',()=>{
 for(const original of ['unconfirmed-original-mode',3,null,false]){
  const draft=canvasSettingsDraft(scene({canvas:{width:800,height:600,fit:original}}))
  assert.equal(draft.fit,String(original))
  assert.equal(validateCanvasSettings(draft).ok,false)
 }
 for(const field of ['fit','align','overflow']){
  const result=validateCanvasSettings({...canvasSettingsDraft(scene()),[field]:'invalid'})
  assert.equal(result.ok,false)
  assert.deepEqual(result.issues.map(issue=>issue.field),[field])
  assert.equal(applyCanvasSettings(scene(),{width:800,height:600,background:'#ffffff',[field]:'invalid'}),null)
 }
})

test('editing size or layout preserves alpha and original equivalent background spelling',()=>{
 for(const background of ['#1234','#11223344','#abcdef80']){
  const base=scene({canvas:{width:1280,height:720,background}})
  const draft=canvasSettingsDraft(base)
  assert.equal(applyCanvasSettings(base,validateCanvasSettings(draft).settings).changed,false)
  const settings=validateCanvasSettings({...draft,width:'1920',fit:'contain',align:'center'})
  assert.equal(settings.ok,true)
  const result=applyCanvasSettings(base,settings.settings)
  assert.equal(result.scene.canvas.background,background)
  assert.equal(result.scene.canvas.fit,undefined)
  const changedColor=validateCanvasSettings({...draft,color:'#ff0000'})
  assert.equal(changedColor.settings.background,'#ff0000'+draft.alpha)
 }
 const draft=canvasSettingsDraft(scene({canvas:{width:1280,height:720,background:'black'}}))
 assert.equal(draft.alpha,undefined)
 assert.equal(validateCanvasSettings({...draft,alpha:'xx'}).ok,false)
})
