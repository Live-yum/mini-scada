import { test } from 'vitest'
import assert from 'node:assert/strict'
import {boundHistory, commitHistory, stepHistory, commitSceneHistory, stepSceneHistory, applySceneHistoryCommand, HISTORY_COUNT_LIMIT} from '../src/features/screens/editor/editorHistory'
import {applyEditorInput} from '../src/features/screens/editor/editorInputRules'
import {pointInPolygon, objectsInMarquee, objectsInLasso, sceneObjectAABB} from '../src/features/screens/editor/editorGeometry'
import {DEFAULT_LAYOUT, clampLayoutValue, fitLayoutToWindow, resetPanelValue, resizePanelLayout, loadStoredLayout, persistLayout} from '../src/features/screens/editor/editorLayout'
import {expandedSide, anchorFromViewport, centerScroll, fitZoom, minimapView, scrollFromAnchor} from '../src/features/screens/editor/editorViewport'
import {filterByQuery, filterScreens, objectRows, layerRows, shortId, typeLabel, pointIdsText, bindingParamsText} from '../src/features/screens/editor/editorSceneModel'

const shape = (id, x, z = 0, layerId = 'main') => ({id, type: 'rect', layerId, z, transform: [1, 0, 0, 1, x, 30], geometry: {width: 20, height: 10, text: 'x'}, style: {fill: '#ffffff'}, bindings: [], actions: []})
const scene = {schemaVersion: 1, canvas: {width: 320, height: 240}, layers: [{id: 'main'}, {id: 'top'}], assets: [], objects: [shape('a', 10), shape('b', 50, 1), shape('c', 0, 0, 'top')]}

// ---------- history ----------

test('scene command history stores only changed entities and round-trips undo/redo',()=>{
 const before={schemaVersion:1,canvas:{width:800,height:600},layers:[{id:'main',visible:true}],assets:[],objects:[shape('a',10),shape('b',50),shape('c',90)],compat:{keep:true}}
 const after=structuredClone(before)
 after.objects[1].style.fill='#ff0000'
 const stacks={undo:[],redo:[]}
 const committed=commitSceneHistory(stacks,JSON.stringify(before),JSON.stringify(after))
 assert.equal(committed.notice,'')
 assert.equal(stacks.undo.length,1)
 assert.ok(stacks.undo[0].bytes<1000,'a single property edit stores a compact command, not a full scene snapshot')
 const undo=stepSceneHistory(stacks,'undo',JSON.stringify(after))
 assert.ok(undo)
 assert.deepEqual(JSON.parse(undo.snapshot),before)
 const redo=stepSceneHistory(stacks,'redo',undo.snapshot)
 assert.ok(redo)
 assert.deepEqual(JSON.parse(redo.snapshot),after)
})

test('scene command history preserves object insertion/deletion order and top-level fields',()=>{
 const before={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[shape('a',0),shape('b',20)],assets:[],unknown:{source:'keep'}}
 const after=structuredClone(before)
 after.objects.splice(1,0,shape('new',10))
 after.objects[2].geometry.width=55
 after.canvas.width=200
 const stacks={undo:[],redo:[]}
 commitSceneHistory(stacks,JSON.stringify(before),JSON.stringify(after))
 const undo=stepSceneHistory(stacks,'undo',JSON.stringify(after))
 assert.ok(undo)
 assert.deepEqual(JSON.parse(undo.snapshot),before)
 const redo=stepSceneHistory(stacks,'redo',undo.snapshot)
 assert.ok(redo)
 assert.deepEqual(JSON.parse(redo.snapshot),after)
})

test('large scene history memory is bounded by the changed object command',()=>{
 const objects=Array.from({length:5000},(_,index)=>shape('node-'+index,index))
 const before={schemaVersion:1,canvas:{width:1000,height:800},layers:[{id:'main'}],objects,assets:[],compat:{payload:'x'.repeat(4_000_010)}}
 const after=structuredClone(before)
 after.objects[2500].style.fill='#00aa55'
 const stacks={undo:[],redo:[]}
 const committed=commitSceneHistory(stacks,JSON.stringify(before),JSON.stringify(after))
 assert.equal(committed.notice,'')
 assert.ok(stacks.undo[0].bytes<1000,'history cost should be proportional to the changed object')
 const undo=stepSceneHistory(stacks,'undo',JSON.stringify(after))
 assert.ok(undo)
 assert.equal(JSON.parse(undo.snapshot).objects[2500].style.fill,'#ffffff')
 assert.equal(JSON.parse(undo.snapshot).compat.payload.length,4_000_010)
})

test('history commit pushes the previous checkpoint and clears redo', () => {
  const stacks = {undo: [], redo: ['old']}
  const result = commitHistory(stacks, 'a', 'b')
  assert.deepEqual(stacks.undo, ['a'])
  assert.deepEqual(stacks.redo, [])
  assert.equal(result.checkpoint, 'b')
  assert.equal(result.notice, '')
})
test('history commit keeps the checkpoint unchanged when nothing changed', () => {
  const stacks = {undo: [], redo: ['keep']}
  const result = commitHistory(stacks, 'a', 'a')
  assert.deepEqual(stacks.undo, [])
  assert.deepEqual(stacks.redo, ['keep'])
  assert.equal(result.checkpoint, 'a')
})
test('history commit by default evicts snapshots beyond the count cap with a notice', () => {
  const stacks = {undo: [], redo: []}
  let checkpoint = 's0'
  let notice = ''
  for (let index = 1; index <= HISTORY_COUNT_LIMIT + 2; index++) {
    const result = commitHistory(stacks, checkpoint, 's' + index)
    checkpoint = result.checkpoint
    if (result.notice) notice = result.notice
  }
  assert.equal(stacks.undo.length, HISTORY_COUNT_LIMIT)
  assert.equal(notice, '撤销历史已达到容量上限，仅保留最近的操作。')
})
test('oversized checkpoints are not retained and say so', () => {
  const stacks = {undo: ['x'], redo: ['y']}
  const result = commitHistory(stacks, '123456', '1234567', 5)
  assert.deepEqual(stacks.undo, [])
  assert.equal(result.notice, '画面超过撤销历史容量，当前操作无法撤销。')
  assert.equal(result.checkpoint, '1234567')
})
test('history step moves the current scene to the opposite stack', () => {
  const stacks = {undo: ['a'], redo: []}
  const result = stepHistory(stacks, 'undo', 'b')
  assert.equal(result.snapshot, 'a')
  assert.deepEqual(stacks.undo, [])
  assert.deepEqual(stacks.redo, ['b'])
  const redo = stepHistory(stacks, 'redo', 'a')
  assert.equal(redo.snapshot, 'b')
  assert.deepEqual(stacks.undo, ['a'])
})
test('history step refuses to keep an oversized reverse snapshot', () => {
  const stacks = {undo: ['a'], redo: []}
  const result = stepHistory(stacks, 'undo', '12345', 4)
  assert.equal(result.notice, '画面超过撤销历史容量，无法保留反向操作。')
  assert.deepEqual(stacks.redo, [])
})
test('boundHistory honours the byte budget', () => {
  const undo = ['aaaa', 'bbbb'], redo = ['cccc']
  assert.equal(boundHistory(undo, redo, 'undo', 9, 20), true)
  assert.ok(undo.length + redo.length < 3)
})

// ---------- inspector input rules ----------
const object = () => ({id: 'A', type: 'rect', transform: [1, 0, 0, 1, 10, 20], geometry: {width: 20, height: 10, text: 'x'}, style: {fill: '#ffffff'}, bindings: [], actions: []})
test('numeric input rules apply and validate exactly like the inspector', () => {
  const target = object()
  assert.equal(applyEditorInput(target, 'x', '30').status, 'applied')
  assert.equal(target.transform[4], 30)
  assert.equal(applyEditorInput(target, 'y', '40').status, 'applied')
  assert.equal(target.transform[5], 40)
  assert.equal(applyEditorInput(target, 'width', '0').error, '宽高必须大于零')
  assert.equal(applyEditorInput(target, 'width', '').error, '数值不能为空')
  assert.equal(applyEditorInput(target, 'width', 'abc').error, '数值无效或超出范围')
  assert.equal(applyEditorInput(target, 'fontSize', '999').error, '字号必须为 1–512')
  assert.equal(applyEditorInput(target, 'height', '12').status, 'applied')
  assert.equal(target.geometry.height, 12)
})
test('text, colour, arrow, dash, pivot and points rules keep the old values and messages', () => {
  const target = object()
  assert.equal(applyEditorInput(target, 'text', 'hello').status, 'applied')
  assert.equal(target.geometry.text, 'hello')
  assert.equal(applyEditorInput(target, 'fill', '#abcdef').status, 'applied')
  assert.equal(target.style.fill, '#abcdef')
  assert.equal(applyEditorInput(target, 'fill', 'red').status, 'ignored')
  assert.equal(target.style.fill, '#abcdef')
  assert.equal(applyEditorInput(target, 'startArrow', 'arrow').status, 'applied')
  assert.equal(target.style.startArrow, 'arrow')
  assert.equal(applyEditorInput(target, 'startArrow', 'bogus').error, '箭头类型无效')
  assert.equal(applyEditorInput(target, 'dashPattern', '8,4').status, 'applied')
  assert.deepEqual(target.style.dashPattern, [8, 4])
  assert.equal(applyEditorInput(target, 'dashPattern', 'x').error, '虚线需为 2–64 个偶数个 0–1000 数值，逗号分隔')
  assert.equal(applyEditorInput(target, 'pivotX', '50').status, 'applied')
  assert.equal(applyEditorInput(target, 'rotation', '90').status, 'applied')
  assert.equal(applyEditorInput(target, 'rotation', '400').error, '旋转角度必须为 0–360 度')
  assert.equal(applyEditorInput(target, 'points', 'bad').error, '点坐标必须是 2–1000 个 {x,y} 数值')
  assert.equal(applyEditorInput(target, 'unknownKey', '5').status, 'applied')
})

// ---------- geometry ----------
test('marquee/lasso hit testing uses the same rotated bounds and selectable rules', () => {
  assert.deepEqual(objectsInMarquee(scene, {x: 0, y: 0, width: 30, height: 100}), ['a', 'c'])
  assert.deepEqual(objectsInLasso(scene, [{x: 0, y: 0}, {x: 30, y: 0}, {x: 30, y: 100}, {x: 0, y: 100}]), ['a', 'c'])
  assert.equal(pointInPolygon(5, 5, [{x: 0, y: 0}, {x: 10, y: 0}, {x: 10, y: 10}, {x: 0, y: 10}]), true)
  assert.equal(pointInPolygon(20, 5, [{x: 0, y: 0}, {x: 10, y: 0}, {x: 10, y: 10}, {x: 0, y: 10}]), false)
  const rotated = {...shape('r', 0), transform: [Math.SQRT1_2, Math.SQRT1_2, -Math.SQRT1_2, Math.SQRT1_2, 0, 0]}
  const bounds = sceneObjectAABB({...scene, objects: [rotated]}, rotated)
  assert.ok(bounds && bounds.width > 20 && bounds.height > 10, 'rotated AABB grows')
})

test('D06: marquee hit testing uses the composed parent-group world coordinates', () => {
  const group = (id, transform, parentId) => ({id, type: 'group', layerId: 'main', z: 0, transform, geometry: {width: 0, height: 0}, style: {}, bindings: [], actions: [], ...(parentId ? {parentId} : {})})
  const leaf = (id, transform, parentId) => ({id, type: 'rect', layerId: 'main', z: 0, transform, geometry: {width: 10, height: 10}, style: {fill: '#ffffff'}, bindings: [], actions: [], ...(parentId ? {parentId} : {})})
  const root = group('root', [0, 1, -1, 0, 0, 0])
  const child = group('child', [1, 0, 0, 1, 100, 0], 'root')
  const nested = leaf('nested', [1, 0, 0, 1, 0, 0], 'child')
  const flat = leaf('flat', [1, 0, 0, 1, 5, 6])
  const nestedScene = {schemaVersion: 1, canvas: {width: 400, height: 300}, layers: [{id: 'main'}], assets: [], objects: [root, child, nested, flat]}
  const bounds = sceneObjectAABB(nestedScene, nested)
  assert.ok(bounds)
  assert.ok(Math.abs(bounds.x + 10) < 1e-6 && Math.abs(bounds.y - 100) < 1e-6, '嵌套图元 AABB 来自世界矩阵: ' + JSON.stringify(bounds))
  assert.deepEqual(objectsInMarquee(nestedScene, {x: 0, y: 95, width: 20, height: 20}), ['nested'])
  assert.deepEqual(objectsInMarquee(nestedScene, {x: 90, y: 0, width: 20, height: 20}), [], '不会命中旧父链顺序得到的 (100,0) 位置')
  assert.deepEqual(objectsInMarquee(nestedScene, {x: 0, y: 0, width: 30, height: 20}), ['flat'])
  assert.deepEqual(objectsInLasso(nestedScene, [{x: 0, y: 0}, {x: 30, y: 0}, {x: 30, y: 20}, {x: 0, y: 20}]), ['flat'])
})

test('R2: mirrored objects are hit-tested inside their real bounds, not one width to the right', () => {
  const mirrored = {id: 'mirror', type: 'rect', layerId: 'main', z: 0, transform: [-1, 0, 0, 1, 100, 50], geometry: {width: 40, height: 20}, style: {fill: '#ffffff'}, bindings: [], actions: []}
  const mirroredScene = {schemaVersion: 1, canvas: {width: 400, height: 300}, layers: [{id: 'main'}], assets: [], objects: [mirrored]}
  const bounds = sceneObjectAABB(mirroredScene, mirrored)
  assert.ok(bounds)
  assert.deepEqual({x: bounds.x, y: bounds.y, width: bounds.width, height: bounds.height}, {x: 60, y: 50, width: 40, height: 20})
  assert.deepEqual(objectsInMarquee(mirroredScene, {x: 60, y: 50, width: 20, height: 20}), ['mirror'], '框选真实镜像位置命中')
  assert.deepEqual(objectsInMarquee(mirroredScene, {x: 110, y: 50, width: 20, height: 20}), [], '旧行为把框放到 100–140，镜像位置右侧不再命中')
})

// ---------- layout ----------
test('layout clamp/fit/reset/resize math stays within the documented limits', () => {
  assert.equal(clampLayoutValue(100, 220, 420, 264), 220)
  assert.equal(clampLayoutValue(undefined, 220, 420, 264), 264)
  assert.equal(clampLayoutValue(420.6, 220, 420, 264), 420, 'rounded before clamping')
  const fitted = fitLayoutToWindow({...DEFAULT_LAYOUT}, 900)
  assert.ok(fitted.left + fitted.right <= Math.max(500, 900 - 360))
  assert.equal(resetPanelValue({...DEFAULT_LAYOUT, left: 400}, 'left').left, DEFAULT_LAYOUT.left)
  const resized = resizePanelLayout({...DEFAULT_LAYOUT}, {kind: 'left', startX: 100, startY: 100, startLeft: 264, startRight: 330, startBottom: 208}, 200, 100)
  assert.equal(resized.left, 364)
})
test('layout persists and reloads through localStorage', () => {
  const store = new Map()
  globalThis.window = {innerWidth: 1600, localStorage: {getItem: key => store.has(key) ? store.get(key) : null, setItem: (key, value) => store.set(key, value)}}
  try {
    assert.equal(loadStoredLayout(), null)
    persistLayout({...DEFAULT_LAYOUT, left: 300})
    const loaded = loadStoredLayout()
    assert.equal(loaded.left, 300)
    assert.equal(loaded.right, DEFAULT_LAYOUT.right)
  } finally {
    delete globalThis.window
  }
})

// ---------- viewport ----------
test('workspace growth follows zoom and respects the logical size limit',()=>{
  assert.equal(expandedSide(972,620,6,0.25,50000),4000)
  assert.equal(expandedSide(620,1012,6,0.25,50000),4000)
  assert.equal(expandedSide(1920,1080,6,0.01,50000),50000)
  assert.equal(expandedSide(0,0,6,1,50000),0)
})

test('viewport math drives minimap, zoom anchoring and fit', () => {
  assert.deepEqual(centerScroll(320, 240, 1, 1000, 800, 24), {left: 0, top: 0})
  const anchor = anchorFromViewport(0, 0, 1000, 800, 24, 1)
  assert.equal(anchor.x, 476)
  assert.equal(anchor.y, 376)
  assert.deepEqual(scrollFromAnchor({x: 0, y: 0}, 1, 1000, 800, 24), {left: 0, top: 0})
  assert.equal(fitZoom(320, 240, 1000, 800, 24), Math.min(952 / 320, 752 / 240))
  assert.deepEqual(minimapView(320, 240, 24, 24, 1000, 800, 24, 1), {x: 0, y: 0, width: 320, height: 240})
})

// ---------- scene model ----------
test('scene model builds ordered rows, filters and labels', () => {
  const rows = objectRows(scene, ['a'])
  assert.deepEqual(rows.map(row => row.object.id), ['a', 'b', 'c'])
  assert.equal(rows[0].selected, true)
  const layers = layerRows(scene, [])
  assert.equal(layers.length, 2)
  assert.deepEqual(layers[0].objects.map(row => row.object.id), ['a', 'b'])
  assert.deepEqual(filterScreens([{id: 's1', name: '流程'}, {id: 's2', name: '总览'}], '流程'), [{id: 's1', name: '流程'}])
  assert.deepEqual(filterByQuery([{label: '泵', meta: 'm', key: 'pump'}, {label: '阀', meta: 'm', key: 'valve'}], '泵'), [{label: '泵', meta: 'm', key: 'pump'}])
  assert.equal(typeLabel('rect'), '矩形')
  assert.equal(typeLabel('unknown'), 'unknown')
  assert.equal(shortId('abcdefghijklmn'), 'abcdefgh…')
  assert.equal(pointIdsText({pointIds: ['a', 'b']}), 'a、b')
  assert.equal(bindingParamsText({params: {k: 1}}), '{"k":1}')
})
