import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import {afterAll, beforeAll, test} from 'vitest'
import {installMockRendererRoot, mockRendererRoot} from './helpers/mockRendererRoot.mjs'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse, compileScript} from '@vue/compiler-sfc'
import {createRenderer, nextTick} from 'vue'
import {
  deletableSelectionIDs, mgpCanvasSelectionTarget, mgpGroupDisplayBox, mgpGroupMoveMembers, mgpImportNote, objectDisplayBox, objectDisplayIssue, objectDisplayable, objectEditable, objectPropertiesEditable,
  objectReadonlyReasons, objectSelectable, objectWorldMatrix, sceneCapabilitySummary, scenePlaceholders, sceneSelectionBoxes,
} from '../src/features/screens/editor/editorCapabilities'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {groupObjects, ungroupObject} from '../src/shared/scene/model/sceneGroup'

// ---------- pure capability model ----------
const hex = (char, length = 32) => char.repeat(length)
const sceneWith = objects => ({
  schemaVersion: 1,
  mode: 'editable',
  canvas: {width: 400, height: 300},
  layers: [{id: 'main'}, {id: 'base', locked: true}],
  assets: [{hash: 'a'.repeat(64), mime: 'image/png', kind: 'image'}],
  objects,
})
const shape = (id, extra = {}) => ({id, type: 'rect', layerId: 'main', z: 0, transform: [1, 0, 0, 1, 10, 10], geometry: {width: 40, height: 20}, style: {fill: '#ffffff'}, ...extra})
const rotation = degrees => { const r = degrees * Math.PI / 180; return [Math.cos(r), Math.sin(r), -Math.sin(r), Math.cos(r), 100, 100] }

const bound = shape(hex('a'), {
  bindings: [{property: 'fill', op: '=', pointIds: [hex('e')], params: {}}],
  actions: [{type: 'navigate', trigger: 'click', targetScreenId: hex('1')}],
})
const historyAction = shape(hex('b'), {actions: [{type: 'history', trigger: 'click', pointId: hex('e')}]})
const popupAction = shape(hex('c'), {actions: [{type: 'popup', trigger: 'click', pointId: hex('e')}]})
const plain = shape(hex('d'))
const parentGroup = {id: 'group-' + 'f'.repeat(24), type: 'group', layerId: 'main', z: 3, transform: rotation(30), geometry: {width: 80, height: 40}, style: {}, bindings: [], actions: []}
const child = shape(hex('2'), {z: 4, parentId: parentGroup.id, transform: [1, 0, 0, 1, 8, 6]})
const lockedImage = {id: hex('3'), type: 'image', layerId: 'base', z: 0, transform: [1, 0, 0, 1, 20, 100], geometry: {width: 20, height: 10, assetHash: 'a'.repeat(64)}, style: {}, bindings: [], actions: []}
const custom = shape(hex('4'), {type: 'custom-widget'})
const capabilityScene = sceneWith([bound, historyAction, popupAction, plain, parentGroup, child, lockedImage, custom])

test('MGP symbol selection uses the outer group and movement includes all nested primitives or none', () => {
  const group = {id:'symbol',type:'group',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:0,height:0},style:{},compat:{source:{a:{'mgp.type':33,'mgp.id':1397}}}}
  const inner = {...group,id:'inner',parentId:'symbol',compat:{source:{a:{'mgp.type':33,'mgp.id':4}}}}
  const background = shape('background',{parentId:'inner',transform:[1,0,0,1,10,10],geometry:{width:76,height:18}})
  const value = shape('value',{type:'text',parentId:'symbol',transform:[1,0,0,1,10,12],geometry:{width:76,height:18,text:'888888.88'}})
  const unit = shape('unit',{type:'text',parentId:'symbol',transform:[1,0,0,1,86,12],geometry:{width:23,height:18,text:'HZ'}})
  const scene = sceneWith([group,inner,background,value,unit])
  assert.deepEqual(new Set(deletableSelectionIDs(scene,['symbol'])),new Set(['symbol','inner','background','value','unit']))
  assert.deepEqual(new Set(deletableSelectionIDs(scene,['symbol','value'])),new Set(['symbol','inner','background','value','unit']),'overlapping selection is deduplicated')
  assert.equal(mgpCanvasSelectionTarget(scene,background),group)
  assert.equal(mgpCanvasSelectionTarget(scene,value),group)
  assert.deepEqual(mgpGroupMoveMembers(scene,group).map(item=>item.id),['background','value','unit'])
  assert.deepEqual(mgpGroupDisplayBox(scene,group),{x:10,y:10,width:99,height:20,rotation:0})
  assert.deepEqual(sceneSelectionBoxes(scene,['symbol']),[{id:'symbol',x:10,y:10,width:99,height:20,rotation:0}])
  const baseline = [group,inner,background,value,unit].map(item => Object.fromEntries(['id','type','parentId','layerId','transform','geometry','style','visible'].map(key => [key,item[key] ?? null])))
  group.compat.mgpSymbol = {sourceBounds:{x:10,y:10,width:99.25,height:21},boundsBaseline:JSON.parse(JSON.stringify(baseline))}
  assert.deepEqual(mgpGroupDisplayBox(scene,group),{x:10,y:10,width:99.25,height:21,rotation:0},'use the source bounds while the original structure is intact')
  for (const leaf of [background,value,unit]) { leaf.transform[4] += 12; leaf.transform[5] += 9 }
  assert.deepEqual(mgpGroupDisplayBox(scene,group),{x:22,y:19,width:99.25,height:21,rotation:0},'uniform movement preserves the original bounding box')
  value.geometry.width += 5
  assert.deepEqual(mgpGroupDisplayBox(scene,group),{x:22,y:19,width:99,height:20,rotation:0},'editing one child invalidates the source box and uses live geometry')
  value.geometry.width -= 5
  for (const leaf of [background,value,unit]) { leaf.transform[4] -= 12; leaf.transform[5] -= 9 }
  background.transform[4] += 1
  assert.notEqual(mgpGroupDisplayBox(scene,group).width,99.25,'moving a single child must not retain stale source bounds')
  background.transform[4] -= 1
  const extra = shape('extra',{parentId:'symbol',transform:[1,0,0,1,150,10]})
  scene.objects.push(extra)
  assert.equal(mgpGroupDisplayBox(scene,group).width,180,'new children expand the live selection bounds')
  scene.objects.pop()
  value.bindings = [{property:'text',pointIds:['point']}]
  assert.equal(mgpGroupMoveMembers(scene,group),null,'never move only part of a symbol')
  assert.equal(deletableSelectionIDs(scene,['symbol']),null,'a bound child prevents deleting the entire group')
  assert.equal(deletableSelectionIDs(scene,['background','value']),null,'a mixed selection must not partially delete')
  value.bindings = []
  inner.transform = rotation(30)
  assert.equal(mgpGroupMoveMembers(scene,group),null,'unsupported parent transforms remain guarded')
  assert.equal(mgpCanvasSelectionTarget(scene,plain),plain,'ordinary objects retain their selection behavior')
})

test('many selected MGP groups inspect their own subtrees without rescanning all scene objects', () => {
  let parentReads = 0
  const objects = [], ids = []
  for (let i=0; i<300; i++) {
    const id='group-'+i
    ids.push(id)
    objects.push({id,type:'group',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:0,height:0},style:{},compat:{source:{a:{'mgp.type':33}}}})
    for (let child=0;child<2;child++) {
      const item=shape('item-'+i+'-'+child,{transform:[1,0,0,1,i,child*20]})
      Object.defineProperty(item,'parentId',{enumerable:true,get(){parentReads++;return id}})
      objects.push(item)
    }
  }
  const boxes=sceneSelectionBoxes(sceneWith(objects),ids)
  assert.equal(boxes.length,300)
  assert.ok(parentReads<20000,`unexpected repeated global scans: ${parentReads} parent lookups`)
  assert.deepEqual(boxes[0],{id:'group-0',x:0,y:0,width:40,height:40,rotation:0})
})

test('displayable objects with bindings, actions, rotated parent or locked layer are drawn and selectable but read-only', () => {
  for (const object of [bound, historyAction, popupAction]) {
    assert.equal(objectDisplayable(capabilityScene, object), true, 'binding/action objects are displayable')
    assert.equal(objectSelectable(capabilityScene, object), true, 'binding/action objects are selectable')
    assert.equal(objectEditable(capabilityScene, object), false, 'binding/action objects are guarded from structural manipulation')
    assert.equal(objectPropertiesEditable(capabilityScene, object), true, 'base properties can change without rewriting bindings/actions')
  }
  assert.ok(objectReadonlyReasons(capabilityScene, bound).includes('绑定'))
  assert.ok(objectReadonlyReasons(capabilityScene, bound).includes('动作'))
  assert.ok(objectReadonlyReasons(capabilityScene, historyAction).includes('动作'))
  assert.ok(objectReadonlyReasons(capabilityScene, popupAction).includes('动作'))
  assert.equal(objectDisplayable(capabilityScene, child), true, 'rotated parent group children are displayed')
  assert.equal(objectSelectable(capabilityScene, child), true)
  assert.equal(objectEditable(capabilityScene, child), false, 'children of rotated groups are read-only')
  assert.ok(objectReadonlyReasons(capabilityScene, child).includes('父组'))
  assert.equal(objectDisplayable(capabilityScene, lockedImage), true, 'locked base map stays visible')
  assert.equal(objectSelectable(capabilityScene, lockedImage), true)
  assert.ok(objectReadonlyReasons(capabilityScene, lockedImage).includes('锁定图层'))
  assert.equal(objectEditable(capabilityScene, plain), true, 'plain objects keep the strict editable path')
  assert.equal(objectEditable(capabilityScene, parentGroup), false)
  const summary = sceneCapabilitySummary(capabilityScene)
  assert.equal(summary.displayable, 6, 'bound, history, popup, plain, child and the locked-layer image are drawable; the group container is counted separately')
  assert.equal(summary.dynamic, 3)
  assert.equal(summary.placeholders, 1)
})

test('children of rotated parent groups are displayed at the composed world transform and overlays match', () => {
  const box = objectDisplayBox(capabilityScene, child)
  assert.ok(box, 'child has a display box')
  assert.ok(Math.abs(box.rotation - 30) < 1e-6, 'world rotation composes the parent rotation')
  const boxes = sceneSelectionBoxes(capabilityScene, [child.id, plain.id])
  assert.equal(boxes.length, 2)
  const childBox = boxes.find(item => item.id === child.id)
  assert.ok(Math.abs(childBox.x - box.x) < 1e-6 && Math.abs(childBox.y - box.y) < 1e-6, 'selection overlay matches the drawn box')
})

test('unsupported draw types produce placeholders instead of being silently skipped', () => {
  assert.equal(objectDisplayable(capabilityScene, custom), false)
  assert.match(objectDisplayIssue(capabilityScene, custom), /类型/)
  const placeholders = scenePlaceholders(capabilityScene)
  assert.equal(placeholders.length, 1)
  assert.equal(placeholders[0].id, custom.id)
  assert.match(placeholders[0].reason, /custom-widget/)
  const hidden = shape(hex('5'), {visible: false})
  assert.equal(scenePlaceholders(sceneWith([hidden])).length, 0, 'intentionally hidden objects never become placeholders')
  const missingLayer = shape(hex('6'), {layerId: 'missing'})
  assert.match(objectDisplayIssue(sceneWith([missingLayer]), missingLayer), /图层/)
})

test('MGP import copy states the built-in Go engine and reports removed Docker fallback', () => {
  const fallbackCopy = mgpImportNote(null)
  assert.match(fallbackCopy.summary, /内置 Go 引擎/)
  assert.match(fallbackCopy.summary, /无需安装 Docker/)
  assert.equal(fallbackCopy.dockerNote, '')
  assert.doesNotMatch(fallbackCopy.summary, /必须.*镜像|需要先配置本机隔离转换镜像/)
  assert.match(fallbackCopy.fontLine, /未加载/)
  const goCopy = mgpImportNote({engine: 'go', isolation: 'worker', converterVersion: 'mgp-go-1', embeddedFont: {available: true, license: 'OFL'}, fonts: [{family: 'sans-serif'}]})
  assert.match(goCopy.capabilityLine, /内置 Go 引擎/)
  assert.match(goCopy.capabilityLine, /mgp-go-1/)
  assert.match(goCopy.fontLine, /随包中文字体可用/)
  assert.equal(goCopy.imageRequired, false)
  const dockerCopy = mgpImportNote({engine: 'docker', isolation: 'worker', converterVersion: 'py-1'})
  assert.equal(dockerCopy.imageRequired, false)
  assert.match(dockerCopy.dockerNote, /已移除/)
  assert.match(dockerCopy.summary, /已移除/)
  assert.doesNotMatch(mgpImportNote(null).summary, /MINISCADA_MGP_IMAGE/)
})

// ---------- D06: hierarchical world coordinates ----------
// A group is an organisational container: its transform applies to descendants.
// The correct order is root parent * ... * immediate parent * local, so the fix is
// a regression guard against the old immediate-parent-first left multiply.
const nestedGroup = (id, transform, parentId) => ({ id, type: 'group', layerId: 'main', z: 0, transform, geometry: {width: 0, height: 0}, style: {}, bindings: [], actions: [], ...(parentId ? {parentId} : {}) })
const nestedShape = (id, transform, parentId) => ({ id, type: 'rect', layerId: 'main', z: 0, transform, geometry: {width: 10, height: 10}, style: {fill: '#ffffff'}, bindings: [], actions: [], ...(parentId ? {parentId} : {}) })
const matrixNear = (actual, expected, label) => {
  assert.ok(Array.isArray(actual), label + ' 世界矩阵存在')
  expected.forEach((value, index) => assert.ok(Math.abs(actual[index] - value) < 1e-9, label + ' 第 ' + index + ' 项 ' + actual[index] + ' != ' + value))
}
const cloned = value => JSON.parse(JSON.stringify(value))

test('D06: root rotation plus child translation composes root-to-leaf and matches the runtime renderer', () => {
  const root = nestedGroup('root', [0, 1, -1, 0, 0, 0])
  const child = nestedGroup('child', [1, 0, 0, 1, 100, 0], 'root')
  const leaf = nestedShape('leaf', [1, 0, 0, 1, 0, 0], 'child')
  const scene = sceneWith([root, child, leaf])
  matrixNear(objectWorldMatrix(scene, leaf), [0, 1, -1, 0, 0, 100], '旋转根组 + 平移子组')
  const model = buildSceneModel(scene, {}, false)
  const runtimeLeaf = model.shapes.find(item => item.id === 'leaf')
  matrixNear(runtimeLeaf.matrix, objectWorldMatrix(scene, leaf), '编辑画布与运行态')
  const reopened = { ...scene, objects: cloned(scene.objects) }
  matrixNear(objectWorldMatrix(reopened, reopened.objects.find(item => item.id === 'leaf')), [0, 1, -1, 0, 0, 100], '保存重开后的世界矩阵')
})

test('D06: four-level translate/rotate/scale chains stay in parent order', () => {
  const root = nestedGroup('root', [1, 0, 0, 1, 10, 20])
  const rotated = nestedGroup('rotated', [0, 1, -1, 0, 0, 0], 'root')
  const scaled = nestedGroup('scaled', [2, 0, 0, 3, 0, 0], 'rotated')
  const leaf = nestedShape('leaf', [1, 0, 0, 1, 5, 7], 'scaled')
  const scene = sceneWith([root, rotated, scaled, leaf])
  matrixNear(objectWorldMatrix(scene, leaf), [0, 2, -3, 0, -11, 30], '四层组合')
  const box = objectDisplayBox(scene, leaf)
  assert.ok(box)
  // R2: the leaf is rotated (90°) and scaled (2×/3×), so the rotated box is
  // centred on the transformed centre instead of anchored at the translation.
  assert.deepEqual({ x: box.x, y: box.y, width: box.width, height: box.height }, { x: -36, y: 25, width: 20, height: 30 })
  const runtimeLeaf = buildSceneModel(scene, {}, false).shapes.find(item => item.id === 'leaf')
  matrixNear(runtimeLeaf.matrix, objectWorldMatrix(scene, leaf), '四层组合的编辑/运行一致')
})

test('D06: mirrored parents and different parent depths keep independent world origins', () => {
  const mirror = nestedGroup('mirror', [-1, 0, 0, 1, 100, 0])
  const child = nestedGroup('child', [1, 0, 0, 1, 10, 5], 'mirror')
  const deep = nestedShape('deep', [1, 0, 0, 1, 0, 0], 'child')
  const direct = nestedShape('direct', [1, 0, 0, 1, 0, 100], 'mirror')
  const scene = sceneWith([mirror, child, deep, direct])
  matrixNear(objectWorldMatrix(scene, deep), [-1, 0, 0, 1, 90, 5], '镜像父组三层叶子')
  matrixNear(objectWorldMatrix(scene, direct), [-1, 0, 0, 1, 100, 100], '同一父组的直接叶子')
  const cycleA = nestedGroup('cycle-a', [1, 0, 0, 1, 0, 0], 'cycle-b')
  const cycleB = nestedGroup('cycle-b', [1, 0, 0, 1, 0, 0], 'cycle-a')
  assert.equal(objectWorldMatrix(sceneWith([cycleA, cycleB]), cycleA), null, '循环父链没有世界矩阵')
  const orphan = nestedShape('orphan', [1, 0, 0, 1, 0, 0], 'missing-group')
  assert.equal(objectWorldMatrix(sceneWith([orphan]), orphan), null, '缺失父组没有世界矩阵')
})

test('D06: grouping and un-grouping keep child world coordinates stable', () => {
  const first = nestedShape('group-child-a', [1, 0, 0, 1, 10, 20])
  const second = nestedShape('group-child-b', [1, 0, 0, 1, 60, 20])
  const scene = sceneWith([first, second])
  const before = objectWorldMatrix(scene, first)
  const grouped = groupObjects(scene, [first.id, second.id], 'group-1234abcd')
  assert.ok(grouped, '组合成功')
  const groupedChild = grouped.scene.objects.find(item => item.id === first.id)
  assert.ok(grouped.scene.objects.find(item => item.id === grouped.groupId))
  matrixNear(objectWorldMatrix(grouped.scene, groupedChild), before, '组合后的子图元世界坐标')
  const ungrouped = ungroupObject(grouped.scene, grouped.groupId)
  assert.ok(ungrouped, '解组成功')
  const ungroupedChild = ungrouped.scene.objects.find(item => item.id === first.id)
  matrixNear(objectWorldMatrix(ungrouped.scene, ungroupedChild), before, '解组后的子图元世界坐标')
  assert.deepEqual(ungrouped.scene.objects, scene.objects, '解组恢复原始层级')
})

test('D06: selection overlays reuse the composed world transform instead of re-deriving positions', () => {
  const root = nestedGroup('root', [0, 1, -1, 0, 0, 0])
  const child = nestedGroup('child', [1, 0, 0, 1, 100, 0], 'root')
  const leaf = nestedShape('leaf', [1, 0, 0, 1, 0, 0], 'child')
  const sibling = nestedShape('sibling', [1, 0, 0, 1, 5, 6])
  const scene = sceneWith([root, child, leaf, sibling])
  const box = objectDisplayBox(scene, leaf)
  assert.deepEqual({ x: box.x, y: box.y }, { x: -10, y: 100 })
  const boxes = sceneSelectionBoxes(scene, [leaf.id, sibling.id])
  const leafBox = boxes.find(item => item.id === leaf.id)
  const siblingBox = boxes.find(item => item.id === sibling.id)
  assert.deepEqual({ x: leafBox.x, y: leafBox.y }, { x: box.x, y: box.y }, '选框与显示框一致')
  assert.deepEqual({ x: siblingBox.x, y: siblingBox.y, rotation: siblingBox.rotation }, { x: 5, y: 6, rotation: 0 }, '无父组图元仍用自身变换')
})

// ---------- R2: mirrored / negative-scale display boxes ----------
// A display box is either a rotated rectangle (rotation plus positive scale) or
// the axis-aligned bounds of the four transformed corners. Mirror and shear
// matrices have no rotation angle, so their overlay must be the tight AABB and
// must never keep reporting a bogus rotation or the matrix translation as the
// top-left corner.
const matrixShape = (id, transform, width = 40, height = 20) => ({ id, type: 'rect', layerId: 'main', z: 0, transform, geometry: { width, height }, style: { fill: '#ffffff' }, bindings: [], actions: [] })
const boxOf = object => objectDisplayBox(sceneWith([object]), object)

test('R2: mirror transforms use the transformed-corner AABB and report rotation 0', () => {
  const mirrored = matrixShape('mirror', [-1, 0, 0, 1, 100, 50])
  // Probe matrix [-1,0,0,1,100,50]: the old fallback reported x=100 (the
  // translation) so the overlay was one full width to the right and rotation 180.
  assert.deepEqual(boxOf(mirrored), { x: 60, y: 50, width: 40, height: 20, rotation: 0 })
  const negative = matrixShape('negative', [-2, 0, 0, 2, 100, 50])
  assert.deepEqual(boxOf(negative), { x: 20, y: 50, width: 80, height: 40, rotation: 0 })
  // A mirrored rotated rectangle keeps the AABB of its true corners, not a
  // rotated box anchored at the translation.
  const rotatedMirror = matrixShape('rotated-mirror', [0, 1, 1, 0, 100, 50])
  assert.deepEqual(boxOf(rotatedMirror), { x: 100, y: 50, width: 20, height: 40, rotation: 0 })
  for (const object of [mirrored, negative, rotatedMirror]) {
    const box = boxOf(object)
    const boxes = sceneSelectionBoxes(sceneWith([object]), [object.id])
    assert.deepEqual(boxes, [{ id: object.id, ...box }], '选框复用同一个显示框: ' + object.id)
  }
})

test('R2: rotated and positive-scaled transforms keep a real rotation angle', () => {
  const plainRotation = matrixShape('plain-rotation', rotation(30))
  const plain = boxOf(plainRotation)
  assert.ok(Math.abs(plain.rotation - 30) < 1e-6, '纯旋转保留角度: ' + plain.rotation)
  assert.deepEqual({ width: plain.width, height: plain.height }, { width: 40, height: 20 }, '纯旋转不放大几何')
  const scaledRotation = matrixShape('scaled-rotation', [0, 2, -2, 0, 100, 50])
  assert.deepEqual(boxOf(scaledRotation), { x: 40, y: 70, width: 80, height: 40, rotation: 90 }, '旋转 + 正缩放按旋转矩形绘制')
  const negativeUniform = matrixShape('negative-uniform', [-2, 0, 0, -2, 100, 50])
  assert.deepEqual(boxOf(negativeUniform), { x: 20, y: 10, width: 80, height: 40, rotation: 180 }, '等比负缩放等价于 180° 旋转')
  const axisScale = matrixShape('axis-scale', [2, 0, 0, 3, 10, 20])
  assert.deepEqual(boxOf(axisScale), { x: 10, y: 20, width: 80, height: 60, rotation: 0 }, '纯正缩放仍保留原语义')
})

test('R2: mirrored parent groups and scaled parents keep children in world space', () => {
  const mirror = nestedGroup('mirror', [-1, 0, 0, 1, 100, 0])
  const child = nestedGroup('child', [1, 0, 0, 1, 10, 5], 'mirror')
  const leaf = nestedShape('leaf', [1, 0, 0, 1, 0, 0], 'child')
  const scene = sceneWith([mirror, child, leaf])
  matrixNear(objectWorldMatrix(scene, leaf), [-1, 0, 0, 1, 90, 5], '镜像父组世界矩阵')
  assert.deepEqual(objectDisplayBox(scene, leaf), { x: 80, y: 5, width: 10, height: 10, rotation: 0 }, '镜像父组子图元没有 180° 旋转')
  const rotatedParent = nestedGroup('rotated-parent', rotation(90))
  const scaledChild = nestedShape('scaled-child', [2, 0, 0, 2, 0, 0], 'rotated-parent')
  const scaledScene = sceneWith([rotatedParent, scaledChild])
  const scaledBox = objectDisplayBox(scaledScene, scaledChild)
  assert.deepEqual({ width: scaledBox.width, height: scaledBox.height, rotation: scaledBox.rotation }, { width: 20, height: 20, rotation: 90 }, '父组旋转 + 子图元正缩放可表示为旋转矩形')
})

// ---------- component integration (Screens + SceneEditor) ----------
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const virtual = {
  'leafer-ui': 'export const Run = undefined; export class Leafer { constructor(p){Object.assign(this,p||{});this.shapes=[];globalThis.__editorTestDraw=this} add(s){this.shapes.push(s)} remove(s){const i=this.shapes.indexOf(s);if(i>=0)this.shapes.splice(i,1)} destroy(){} }\nclass Shape { constructor(p){Object.assign(this,p);this.handlers={}} on(k,f){this.handlers[k]=f} }\nexport class Rect extends Shape {} export class Ellipse extends Shape {} export class Text extends Shape {} export class Image extends Shape {} export class Line extends Shape {} export class Group extends Shape { children=[];add(child){this.children.push(child)} }\nexport const PointerEvent={DOWN:"down"}, DragEvent={END:"end"}',
  'vue-router': 'export function useRouter(){return globalThis.__editorTestRouter}',
  'test-api': 'export function request(...args){return globalThis.__editorTestRequest(...args)} export function upload(){throw Error("unexpected upload")}',
  'test-stub': 'export default {render(){return null}}',
}
const result = await build({
  entryPoints:[resolve(root,'src/features/screens/pages/Screens.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',
  plugins:[elementPlusStub,{name:'editor-test',setup(b){
    b.onResolve({filter:/^(leafer-ui|vue-router)$/},args=>({path:args.path,namespace:'test-virtual'}))
    b.onResolve({filter:/^(?:\.\.\/)+(?:shared\/)?api\/client$/},()=>({path:'test-api',namespace:'test-virtual'}))
    b.onResolve({filter:/(?:ScenePreview|ScreenVersions|SceneJsonEditor|TransformEditor)\.vue$/},()=>({path:'test-stub',namespace:'test-virtual'}))
    b.onLoad({filter:/.*/,namespace:'test-virtual'},args=>({contents:virtual[args.path],loader:'js'}))
    b.onLoad({filter:/\.vue$/},async args=>{
      const source=await readFile(args.path,'utf8'), descriptor=parse(source,{filename:args.path}).descriptor
      // This in-memory renderer has no HTML parser/insertStaticContent hook.
      // Compile static nodes as normal host nodes so real option elements and
      // their values participate in the same component behavior assertions.
      return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true,templateOptions:{compilerOptions:{hoistStatic:false}}}).content,loader:'ts',resolveDir:resolve(args.path,'..')}
    })
  }}],
})
const vueURL=vueModuleURL()
const code=result.outputFiles[0].text.replaceAll('from "vue"','from '+JSON.stringify(vueURL))
const {default:Screens}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'))

let restoreRoot
beforeAll(() => { restoreRoot = installMockRendererRoot() })
afterAll(() => { restoreRoot?.() })

class Node {
  getRootNode(){return mockRendererRoot()}

  constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.style={};this.dataset={};this.value='';this.listeners={};this.tagName=type.toUpperCase()}
  get options(){return this.children.filter(child=>child.type==='option')}
  close(){this.open=false}
  showModal(){this.open=true}
  addEventListener(name, fn){(this.listeners[name]??=[]).push(fn)}
  removeEventListener(){}
  setAttribute(name,value){this.props[name]=value}
  removeAttribute(name){delete this.props[name]}
}
class Input extends Node {}
const renderer=createRenderer({
  createElement(type){return type==='input'?new Input(type):new Node(type)},
  createText(text){const n=new Node('#text');n.text=text;return n},
  createComment(text){const n=new Node('#comment');n.text=text;return n},
  setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},
  parentNode(n){return n.parent},nextSibling(n){if(!n.parent)return null;const list=n.parent.children;return list[list.indexOf(n)+1]||null},
  insert(n,parent,anchor){if(n.parent){const index=n.parent.children.indexOf(n);if(index>=0)n.parent.children.splice(index,1)};n.parent=parent;const index=anchor?parent.children.indexOf(anchor):-1;if(index<0)parent.children.push(n);else parent.children.splice(index,0,n)},
  remove(n){if(n.parent){const index=n.parent.children.indexOf(n);if(index>=0)n.parent.children.splice(index,1);n.parent=null}},
  patchProp(n,key,old,value){n.props[key]=value;if(key==='value')n.value=value;if(key==='data-editor-key')n.dataset.editorKey=value},
})
const settle=async()=>{for(let i=0;i<6;i++){await Promise.resolve();await nextTick()}}
function nodes(root,match){return [root,...root.children.flatMap(child=>nodes(child,match))].filter(match)}
function label(n){return [n.text,...n.children.map(label)].join('')}
function click(n){assert.ok(n,'control exists');const f=n.props.onClick;assert.equal(typeof f,'function');f({target:n,preventDefault(){},stopPropagation(){}})}
function button(root,text){return nodes(root,n=>n.type==='button'&&label(n)===text)[0]}
function input(root,key){return nodes(root,n=>n.type==='input'&&n.dataset.editorKey===key)[0]}

const screenID='11111111111111111111111111111111',draftID='22222222222222222222222222222222'
const editorScene=sceneWith([plain,bound,historyAction,popupAction,parentGroup,child,lockedImage,custom])

async function mountScreens(mgp,sourceScene=editorScene){
  globalThis.HTMLInputElement=Input
  globalThis.window={addEventListener(){},removeEventListener(){}}
  globalThis.document={activeElement:null}
  globalThis.confirm=()=>true
  globalThis.__editorTestRouter={beforeEach(){return()=>{}}}
  const state={version:1,puts:[]}
  const screen=()=>({id:screenID,name:'capability',slug:'capability',mode:'editable',version:state.version,draftVersionId:draftID,publishedVersionId:''})
  globalThis.__editorTestRequest=async(path,method='GET',body)=>{
    // Screens.vue now loads the list through the server-side pagination contract
    // (D05) and resolves a single screen by detail route, so both shapes are served.
    if(path==='/screens'||path.startsWith('/screens?'))return {items:[screen()],total:1,page:1,pageSize:200}
    if(path==='/screens/'+screenID)return screen()
    if(path==='/imports')return {items:[]}
    if(path==='/screens/folders')return {items:[]}
    if(path==='/settings')return mgp===undefined?{}:{mgp}
    if(path==='/screens/'+screenID+'/draft'&&method==='GET')return {scene:structuredClone(state.puts.at(-1)?.scene ?? sourceScene),versionId:draftID,screenVersion:state.version}
    if(path==='/screens/'+screenID+'/draft'&&method==='PUT'){state.puts.push(structuredClone(body));state.version++;return {versionId:draftID}}
    if(path==='/screens/'+screenID+'/tokens')return {items:[]}
    throw Error('unexpected request '+method+' '+path)
  }
  const host=new Node('root'),app=renderer.createApp(Screens)
  app.mount(host);await settle();click(button(host,'编辑草稿'));await settle()
  return {host,state,close(){app.unmount();delete globalThis.__editorTestRouter;delete globalThis.__editorTestRequest;delete globalThis.__editorTestDraw;delete globalThis.confirm;delete globalThis.window;delete globalThis.document;delete globalThis.HTMLInputElement}}
}

test('production editor keeps bound/action objects non-draggable but allows field editing without losing their metadata', async () => {
  const {host,state,close}=await mountScreens(undefined)
  try{
    const draw=globalThis.__editorTestDraw
    const names=draw.shapes.map(value=>value.name).filter(Boolean)
    for(const object of [plain,bound,historyAction,popupAction,child,lockedImage])assert.ok(names.includes(object.id),'drawn: '+object.type+' '+object.id)
    assert.ok(!names.includes(custom.id),'unsupported type is not drawn as a shape')
    assert.ok(!names.includes(parentGroup.id),'group container is not drawn as a shape')
    const placeholder=nodes(host,n=>n.props['data-placeholder-id']===custom.id)[0]
    assert.ok(placeholder,'unsupported type gets a canvas placeholder')
    placeholder.props.onPointerdown({preventDefault(){},stopPropagation(){}})
    await settle()
    assert.match(label(host),/无法绘制/)
    assert.equal(input(host,custom.id+':width'),undefined,'placeholder object has no property inputs')
    assert.ok(nodes(host,n=>n.type==='button'&&n.props['data-object-id']===custom.id&&!String(n.props.title).includes(custom.id)&&label(n).includes('占位'))[0],'object list marks the unrenderable object')

    const boundShape=draw.shapes.find(value=>value.name===bound.id)
    assert.equal(boundShape.draggable,false,'read-only object is not draggable')
    boundShape.handlers.down({})
    await settle()
    assert.ok(input(host,bound.id+':width'),'bound object offers safe property inputs')
    assert.equal(button(host,'删除图元'),undefined,'bound object cannot be deleted by property panel')
    const width=input(host,bound.id+':width')
    width.value='64'
    const editorHost=nodes(host,n=>typeof n.props.onInputCapture==='function')[0]
    assert.ok(editorHost,'editor tracks native input before change/blur')
    editorHost.props.onInputCapture({target:width})
    await settle()
    assert.equal(width.value,'64','pending state must not reset the native field to the old Scene value')
    width.props.onChange({target:width})
    await settle()
    const expected=structuredClone(editorScene)
    expected.objects.find(object=>object.id===bound.id).geometry.width=64

    const plainShape=draw.shapes.find(value=>value.name===plain.id)
    plainShape.handlers.down({})
    await settle()
    assert.ok(input(host,plain.id+':width'),'plain object keeps the editable property form')
    assert.equal(input(host,bound.id+':width'),undefined)

    click(button(host,'保存草稿'));await settle()
    assert.equal(state.puts.length,1,'saving the untouched scene still writes once')
    assert.deepEqual(state.puts[0].scene,expected,'save modifies only the requested geometry field')
    const savedBound=state.puts[0].scene.objects.find(object=>object.id===bound.id)
    assert.deepEqual(savedBound.bindings,bound.bindings)
    assert.deepEqual(savedBound.actions,bound.actions)
    assert.deepEqual(state.puts[0].scene.objects.find(object=>object.id===parentGroup.id).transform,parentGroup.transform)
    assert.deepEqual(state.puts[0].scene.objects.find(object=>object.id===lockedImage.id).geometry,lockedImage.geometry)

    click(button(host,'编辑草稿'));await settle()
    click(button(host,'保存草稿'));await settle()
    assert.equal(state.puts.length,2,'reopened draft can be saved again')
    assert.deepEqual(state.puts[1].scene,expected,'reopening and saving keeps the edited JSON, assets, bindings and actions unchanged')
  }finally{close()}
})

test('Screens import copy uses real server capabilities: default Go engine needs no Docker and removed Docker config is reported', async () => {
  const def=await mountScreens(undefined)
  try{
    const text=label(def.host)
    assert.match(text,/内置 Go 引擎/)
    assert.match(text,/无需安装 Docker/)
    assert.doesNotMatch(text,/需要先配置本机隔离转换镜像/)
    assert.doesNotMatch(text,/必须.*隔离.*镜像/)
    assert.doesNotMatch(text,/MINISCADA_MGP_IMAGE/)
  }finally{def.close()}
  const docker=await mountScreens({engine:'docker',isolation:'worker',converterVersion:'py-1'})
  try{
    const text=label(docker.host)
    assert.match(text,/已移除/)
    assert.doesNotMatch(text,/MINISCADA_MGP_IMAGE/)
    assert.match(text,/py-1/)
  }finally{docker.close()}
  const go=await mountScreens({engine:'go',isolation:'worker',converterVersion:'mgp-go-1',embeddedFont:{available:true,license:'OFL'},fonts:[]})
  try{
    const text=label(go.host)
    assert.match(text,/内置 Go 引擎/)
    assert.match(text,/mgp-go-1/)
    assert.match(text,/随包中文字体可用/)
    assert.doesNotMatch(text,/MINISCADA_MGP_IMAGE/)
  }finally{go.close()}
})
// ---------- 画面设置：尺寸/背景通过真实编辑器的 commit()/撤销链路生效 ----------
test('画面设置 applies canvas size and background through the editor commit path and stays undoable', async () => {
  const {host,state,close}=await mountScreens(undefined)
  try{
    // Leafer renders the visible window with margins. The page owns the unscaled dimensions and background.
    const currentDraw=()=>{
      const styleOf=name=>nodes(host,n=>String(n.props.class||'').split(' ').includes(name))[0].props.style
      const size=styleOf('canvas-scaler')
      return {width:parseFloat(size.width),height:parseFloat(size.height),fill:styleOf('canvas-sizer').backgroundColor}
    }
    assert.equal(currentDraw().width,400,'默认画布宽度来自草稿')
    assert.equal(currentDraw().height,300)
    const openSettings=async()=>{click(button(host,'画面设置'));await settle()}
    const form=()=>nodes(host,n=>n.type==='form'&&n.props.id==='canvas-settings-form')[0]
    const field=name=>nodes(form(),n=>n.type==='input'&&n.props['aria-label']===name)[0]
    const apply=async()=>{form().props.onSubmit({preventDefault(){}});await settle()}

    assert.match(label(host),/图纸属性/,'未选择图元时显示画纸属性')
    await openSettings()
    field('画布宽度').props['onUpdate:modelValue']('640')
    field('画布高度').props['onUpdate:modelValue']('480')
    field('背景颜色').props['onUpdate:modelValue']('#123456')
    await apply()
    assert.equal(nodes(host,n=>n.type==='form'&&n.props.id==='canvas-settings-form').length,0,'应用后关闭弹窗')
    assert.equal(currentDraw().width,640,'画布按新宽度重绘')
    assert.equal(currentDraw().height,480,'画布按新高度重绘')
    assert.equal(currentDraw().fill,'#123456','画布背景按新颜色重绘')
    assert.equal(button(host,'撤销').props.disabled,false,'画面设置进入撤销栈')

    click(button(host,'撤销'));await settle()
    assert.equal(currentDraw().width,400,'撤销恢复原画布宽度')
    assert.equal(currentDraw().height,300)
    assert.equal(currentDraw().fill,'#ffffff')
    click(button(host,'重做'));await settle()
    assert.equal(currentDraw().width,640,'重做再次应用画面设置')
    assert.equal(currentDraw().fill,'#123456')

    await openSettings()
    field('画布宽度').props['onUpdate:modelValue']('0')
    await apply()
    assert.ok(form(),'非法值不会关闭弹窗')
    assert.match(label(host),/画布宽度需为 1–50000 的整数/,'非法值给出提示')
    assert.equal(currentDraw().width,640,'非法值不写入画布')
    field('画布宽度').props['onUpdate:modelValue']('640')
    click(button(form().parent.parent,'取消'));await settle()
    assert.equal(form(),undefined,'取消关闭弹窗且不写入')

    await openSettings()
    nodes(form(),n=>n.type==='input'&&n.props.type==='checkbox')[0].props['onUpdate:modelValue'](true)
    await settle()
    field('画布宽度').props['onUpdate:modelValue']('800')
    nodes(form(),n=>n.type==='select'&&n.props['aria-label']==='画面适配')[0].props['onUpdate:modelValue']('contain')
    nodes(form(),n=>n.type==='select'&&n.props['aria-label']==='画面对齐')[0].props['onUpdate:modelValue']('center')
    await apply()
    assert.equal(currentDraw().fill,'transparent','透明背景以 none 写入并重绘为透明')
    click(button(host,'保存草稿'));await settle()
    const saved=state.puts[state.puts.length-1].scene
    assert.deepEqual(saved.canvas,{width:800,height:480,background:'none'},'保存草稿包含新的画布设置，未改动的缺省适配字段保持缺失')
    assert.deepEqual(saved.objects,structuredClone(editorScene.objects),'画面设置不改变任何图元/绑定/图层')
    assert.deepEqual(saved.layers,structuredClone(editorScene.layers))
  }finally{close()}
})

test('hidden parent opacity is composed in the actual editor and pointerdown cannot re-enable child dragging', async()=>{
  const parent={id:'faint-group',type:'group',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:0,height:0},style:{opacity:0.5},visible:false,bindings:[],actions:[]}
  const leaf=shape('faint-child',{parentId:parent.id,style:{fill:'#123456',opacity:0.8}})
  const original=sceneWith([parent,leaf])
  const {host,state,close}=await mountScreens(undefined,original)
  try{
    const drawn=globalThis.__editorTestDraw.shapes.find(object=>object.name===leaf.id)
    assert.equal(drawn.opacity,0.1,'static group opacity and editor hidden hint are both composed')
    assert.equal(drawn.draggable,false)
    drawn.handlers.down({})
    await settle()
    assert.equal(drawn.draggable,false,'selecting a faint child must not override its hidden ancestor')
    const x=drawn.x,y=drawn.y
    drawn.x=x+100;drawn.y=y+100
    drawn.handlers.end()
    await settle()
    assert.deepEqual([drawn.x,drawn.y],[x,y],'a synthetic stale drag also resets the node position')
    click(button(host,'保存草稿'));await settle()
    assert.deepEqual(state.puts.at(-1).scene,original,'no invisible child move is persisted')
  }finally{close()}
})

test('MGP leaves stay editable through nested organizational groups and preserve source style', async () => {
  // Matches ConvertHT: an explicit null parent on the root and identity
  // transforms on each ancestor; imported text has font/layout metadata.
  const root = shape('root-group', {type: 'group', parentId: null, transform: [1, 0, 0, 1, 0, 0]})
  const nested = shape('child-group', {type: 'group', parentId: root.id, transform: [1, 0, 0, 1, 0, 0]})
  const text = shape('imported-text', {
    type: 'text', parentId: nested.id, sourceRef: {format: 'HT', objectId: 31},
    transform: [1, 0, 0, 1, 8, 6], geometry: {width: 40, height: 16, text: '原图'},
    style: {fill: '#e4e8ef', fontFamily: '宋体', fontWeight: 'bold', textAlign: 'center', textVAlign: 'middle', opacity: 0.8},
  })
  const closed = shape('imported-shape', {
    type: 'polyline', parentId: nested.id,
    geometry: {width: 20, height: 20, closed: true, points: [{x: 12, y: 24}, {x: 32, y: 24}, {x: 32, y: 44}]},
    style: {fill: '#90a0b2', stroke: '#526478', dashPattern: [2, 2]},
  })
  const scene = sceneWith([root, nested, text, closed])
  assert.equal(objectEditable(scene, text), true)
  assert.equal(objectEditable(scene, closed), true)
  assert.deepEqual(objectReadonlyReasons(scene, text), [])
  assert.equal(sceneCapabilitySummary(scene).editable, 2)
  assert.deepEqual(objectDisplayBox(scene, closed), {x:22,y:34,width:20,height:20,rotation:0})

  const metadata = structuredClone({style: text.style, sourceRef: text.sourceRef})
  const {applyEditorInput} = await import('../src/features/screens/editor/editorInputRules')
  assert.equal(applyEditorInput(text, 'text', '修改后').status, 'applied')
  assert.equal(text.geometry.text, '修改后')
  assert.deepEqual({style: text.style, sourceRef: text.sourceRef}, metadata)
  assert.equal(applyEditorInput(text, 'x', '29').status, 'applied')
  assert.equal(objectWorldMatrix(scene, text)[4], 29)

  root.locked = true
  assert.equal(objectEditable(scene, text), false, 'locking an ancestor locks its children')
  root.locked = false
  root.transform[4] = 18
  assert.equal(objectEditable(scene, text), false, 'world-space handles still require identity ancestors')
})


test('production editor preserves explicit no-soft-wrap and Chinese line breaks through width edit, save and reopen', async () => {
  const imported=shape('nowrap-imported-text',{
    type:'text',sourceRef:{format:'HT',objectId:31},
    geometry:{width:8,height:80,text:'RUN MSSV BPHH\n中文说明'},
    style:{fill:'#111111',fontFamily:'宋体',fontSize:16,textWrap:'none'},bindings:[],actions:[],
  })
  const legacy=shape('legacy-text',{
    type:'text',geometry:{width:8,height:80,text:'保留原默认'},
    style:{fill:'#222222',fontSize:16},bindings:[],actions:[],
  })
  const original=sceneWith([imported,legacy])
  const {host,state,close}=await mountScreens(undefined,original)
  const drawn=id=>globalThis.__editorTestDraw.shapes.find(item=>item.name===id)
  try {
    assert.equal(drawn(imported.id).textWrap,'none')
    assert.equal(drawn(imported.id).text,imported.geometry.text)
    assert.equal(drawn(legacy.id).textWrap,undefined,'unflagged text retains the engine default')
    drawn(imported.id).handlers.down({})
    await settle()
    const width=input(host,imported.id+':width')
    assert.ok(width,'imported text remains editable')
    width.value='16'
    width.props.onChange({target:width})
    await settle()
    assert.equal(drawn(imported.id).textWrap,'none','redrawing after an ordinary edit retains the imported style')
    click(button(host,'保存草稿'));await settle()
    const expected=structuredClone(original)
    expected.objects[0].geometry.width=16
    assert.deepEqual(state.puts[0].scene,expected,'saving changes only the requested geometry field')

    click(button(host,'编辑草稿'));await settle()
    assert.equal(drawn(imported.id).width,16)
    assert.equal(drawn(imported.id).textWrap,'none')
    assert.equal(drawn(imported.id).text,imported.geometry.text)
    assert.equal(drawn(legacy.id).textWrap,undefined)
    click(button(host,'保存草稿'));await settle()
    assert.deepEqual(state.puts[1].scene,expected,'reopen/save preserves the source style, text and absence of legacy defaults')
    const runtime=buildSceneModel(JSON.parse(JSON.stringify(state.puts[1].scene)),{},false)
    assert.equal(runtime.shapes.find(item=>item.id===imported.id).style.textWrap,'none')
    assert.equal(runtime.shapes.find(item=>item.id===imported.id).geometry.text,imported.geometry.text)
  } finally { close() }
})
