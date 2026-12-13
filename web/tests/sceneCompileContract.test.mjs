import { test } from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel, compiledScene} from '../src/shared/scene/model/sceneModel'
import {compileScene} from '../src/shared/scene/model/compileScene'

// F-04 回归：compileScene 的编译结果是输入 scene 的不可变快照。
//
// 缓存守卫（compiledSceneIntact）只比较容器/元素引用，不做每帧深比较，因此
// 编译结果绝不能与输入 scene 共享可变引用：否则对同一个 scene 对象做就地修改会
// 绕过守卫直接改变后续构建的输出（矩阵别名会让 transform 修改“碰巧生效”，
// 而几何/样式快照又读不到新值，行为自相矛盾）。这里固定三项契约：
//   1) 编译结果与 model 输出不与输入共享 geometry/style/matrix/pivot/文本绑定引用；
//   2) 首次编译后对输入做就地修改，后续构建保持编译时快照值（guard 仍复用缓存）；
//   3) 替换受跟踪容器或传入新的 scene 对象会触发重编译并反映修改。
// 历史例外：visible 与 style.opacity 仍从实时链对象重读（既有回归测试依赖），
// 本文件不修改这两项，它们由 sceneModelCompile.test.mjs 的既有用例覆盖。

const HEX = char => char.repeat(32)
const POINT = HEX('a')
const good = value => ({quality:'good', value})

// 覆盖：有祖先链的图元（矩阵合成）、无祖先图元（transform 别名风险）、
// 嵌套数组几何、带 pivot、持有独立标量配置的文本计划。
function contractScene() {
 return {
  canvas:{width:200,height:120},
  layers:[{id:'main'}],
  objects:[
   {id:'g', type:'group', layerId:'main', transform:[2,0,0,2,10,20], geometry:{}, style:{opacity:0.5}, bindings:[], actions:[]},
   {id:'r1', type:'polyline', layerId:'main', parentId:'g', transform:[1,0,0,1,5,6], z:1,
    geometry:{closed:true, points:[{x:0,y:0},{x:10,y:20}], width:10, height:20},
    style:{fill:'#123456', stroke:'#654321'},
    pivot:[0.25,0.75],
    bindings:[{property:'fill', op:'enumColor', pointIds:[POINT], params:{trueColor:'#00ff00', falseColor:'#ff0000'}}],
    actions:[]},
   {id:'t1', type:'text', layerId:'main', transform:[1,0,0,1,0,0], z:2,
    geometry:{text:'原始文字'}, style:{fill:'#222222'},
    bindings:[{property:'text', op:'formatNumber', pointIds:[POINT], params:{decimals:1, suffix:' MPa'}}],
    actions:[]},
  ],
 }
}

test('编译快照不与输入 scene 共享 geometry/style/matrix/pivot/文本绑定引用', () => {
 const scene = contractScene()
 buildSceneModel(scene, {[POINT]:good(12.34)}, true)
 const compiled = compiledScene(scene)
 assert.ok(compiled)
 const inputGroup = scene.objects[0], inputR1 = scene.objects[1], inputT1 = scene.objects[2]
 const r1 = compiled.entries[1], t1 = compiled.entries[2]
 assert.equal(r1.included, true)
 assert.equal(t1.included, true)
 // 几何/样式容器与嵌套数组、数组元素都必须脱离输入引用
 assert.notEqual(r1.geometryBase, inputR1.geometry)
 assert.notEqual(r1.geometryBase.points, inputR1.geometry.points)
 assert.notEqual(r1.geometryBase.points[0], inputR1.geometry.points[0])
 assert.notEqual(r1.styleBase, inputR1.style)
 // 无祖先时 composeWorldMatrix 原样返回 local（输入 transform 数组），编译必须复制
 assert.notEqual(t1.matrix, inputT1.transform)
 assert.deepEqual(t1.matrix, [1,0,0,1,0,0])
 // 有祖先时矩阵是合成本身的新数组，同样不与任何输入 transform 共享
 assert.notEqual(r1.matrix, inputR1.transform)
 assert.notEqual(r1.matrix, inputGroup.transform)
 assert.deepEqual(r1.matrix, [2,0,0,2,20,32])
 // pivot 数组复制（rotationPivot 已返回新数组，契约仍需保证）
 assert.notEqual(r1.pivot, inputR1.pivot)
 assert.deepEqual(r1.pivot, [0.25,0.75])
 // 标量文本仅保留自己的格式规则，不再保留输入绑定或参数引用。
 const textPlan = t1.dynamic.text
 assert.ok(textPlan)
 const item = textPlan.items[0]
 assert.equal(item.multi, false)
 assert.equal(item.numericReadout, true)
 assert.equal(Object.hasOwn(item,'binding'),false)
 assert.deepEqual(item.plan,{kind:'format',id:POINT,decimals:1,suffix:' MPa'})
 assert.equal(Object.isFrozen(item.plan),true)
 // model 输出同样不与输入共享可变引用
 const model = buildSceneModel(scene, {[POINT]:good(12.34)}, true)
 const shapeR1 = model.shapes.find(item => item.id === 'r1')
 const shapeT1 = model.shapes.find(item => item.id === 't1')
 assert.notEqual(shapeR1.geometry, inputR1.geometry)
 assert.notEqual(shapeR1.geometry.points, inputR1.geometry.points)
 assert.notEqual(shapeR1.style, inputR1.style)
 assert.notEqual(shapeR1.matrix, inputR1.transform)
 assert.notEqual(shapeR1.pivot, inputR1.pivot)
 assert.notEqual(shapeT1.matrix, inputT1.transform)
 assert.equal(shapeT1.geometry.text, '12.3 MPa')
})

test('就地修改输入 scene 后构建输出保持编译时快照且不触发重编译', () => {
 const scene = contractScene()
 const first = buildSceneModel(scene, {[POINT]:good(12.34)}, true)
 const compiled = compiledScene(scene)
 assert.ok(compiled)
 const baseline = JSON.parse(JSON.stringify(first))
 // 就地修改（容器与元素引用都不替换，缓存 guard 不会失效）：transform 元素、
 // 几何标量与嵌套数组元素、样式标量、pivot 元素、文本绑定参数。
 scene.objects[2].transform[4] = 999
 scene.objects[1].geometry.width = 50
 scene.objects[1].geometry.points[0].x = 9
 scene.objects[1].style.fill = '#ffffff'
 scene.objects[1].pivot[0] = 0.9
 scene.objects[2].bindings[0].params.decimals = 4
 const second = buildSceneModel(scene, {[POINT]:good(12.34)}, true)
 // 输出与首次构建逐字段一致：快照值不读取被改引用，也不崩溃
 assert.deepEqual(second, first)
 assert.deepEqual(JSON.parse(JSON.stringify(second)), baseline)
 const shapeR1 = second.shapes.find(item => item.id === 'r1')
 const shapeT1 = second.shapes.find(item => item.id === 't1')
 assert.deepEqual(shapeR1.matrix, [2,0,0,2,20,32])
 assert.equal(shapeR1.geometry.width, 10)
 assert.equal(shapeR1.geometry.points[0].x, 0)
 assert.equal(shapeR1.style.fill, '#123456')
 assert.deepEqual(shapeR1.pivot, [0.25,0.75])
 assert.deepEqual(shapeT1.matrix, [1,0,0,1,0,0])
 // 文本绑定参数按编译时快照求值（若读实时引用会是 12.3400 MPa）
 assert.equal(shapeT1.geometry.text, '12.3 MPa')
 // guard 保持引用比较，不因就地修改重编译（编译缓存对象仍是同一个）
 assert.equal(compiledScene(scene), compiled)
})

test('替换受跟踪容器或传入新 scene 对象会重编译并反映修改', () => {
 const scene = contractScene()
 buildSceneModel(scene, {[POINT]:good(12.34)}, true)
 const before = compiledScene(scene)
 assert.ok(before)
 // 替换 style 容器（引用变化）-> 缓存守卫失效 -> 重编译并反映新样式
 scene.objects[2].style = {fill:'#abcdef'}
 const replaced = buildSceneModel(scene, {[POINT]:good(12.34)}, true)
 const after = compiledScene(scene)
 assert.notEqual(after, before)
 assert.equal(replaced.shapes.find(item => item.id === 't1').style.fill, '#abcdef')
 // 新的 scene 对象（弱引用缓存 miss）-> 重新编译并反映新 transform
 const nextScene = {...scene, objects:scene.objects.map((object, index) => index === 2 ? {...object, transform:[1,0,0,1,77,88]} : object)}
 const nextModel = buildSceneModel(nextScene, {[POINT]:good(12.34)}, true)
 assert.equal(nextModel.shapes.find(item => item.id === 't1').matrix[4], 77)
 assert.equal(nextModel.shapes.find(item => item.id === 't1').style.fill, '#abcdef')
 assert.notEqual(compiledScene(nextScene), after)
 // 静态模式同样走快照（不执行绑定，但几何/移动矩阵来自编译结果）
 const staticModel = buildSceneModel(scene, {}, false)
 assert.equal(staticModel.shapes.find(item => item.id === 't1').matrix[4], 0)
})

test('增量构建同样读取编译快照而非被就地修改的输入', () => {
 const scene = contractScene()
 const first = buildSceneModel(scene, {[POINT]:good(12.34)}, true)
 // 就地修改后触发一次 delta：受影响槽位重新求值，其余 shape 直接复用
 scene.objects[1].style.fill = '#000000'
 scene.objects[1].geometry.width = 999
 const delta = buildSceneModel(scene, {[POINT]:good(12.34)}, true, new Set([POINT]))
 assert.deepEqual(delta, first)
 assert.deepEqual(delta.changedIds.slice().sort(), ['r1','t1'])
 assert.equal(delta.shapeById.get('r1').style.fill, '#123456')
 assert.equal(delta.shapeById.get('r1').geometry.width, 10)
 assert.equal(delta.shapeById.get('t1').geometry.text, '12.3 MPa')
})

test('compileScene 对无效文档仍返回 null（快照不改变边界行为）', () => {
 assert.equal(compileScene(null), null)
 assert.equal(compileScene({}), null)
 assert.equal(compileScene({canvas:{width:0,height:10}, objects:[]}), null)
})

test('renderer input is deeply read-only and later frames reuse only safe values', () => {
 const imported = contractScene()
 const source = imported.objects[1]
 source.geometry.legacy = {handles:[{x:8}], attributes:{name:'retained'}}
 source.style.legacy = {fontFallbacks:['serif']}
 imported.objects[2].actions = [{type:'navigate', targetScreenId:HEX('b'), trigger:'dblclick'}]
 const original = buildSceneModel(imported, {[POINT]:good(12.34)}, true)
 const fromImport = original.shapes.find(item => item.id === 'r1')
 const textShape = original.shapes.find(item => item.id === 't1')
 assert.equal(textShape.dblAction.targetScreenId,HEX('b'))
 const compiled = compiledScene(imported)
 const plan = compiled.entries[2].dynamic.text.items[0].plan
 assert.equal(plan.kind,'format')
 for (const change of [
  () => { fromImport.geometry.points[0].x = 400 },
  () => { fromImport.geometry.legacy.handles[0].x = 400 },
  () => { fromImport.style.legacy.fontFallbacks.push('sans-serif') },
  () => { fromImport.matrix[4] = 900 },
  () => { fromImport.pivot[0] = 0 },
  () => { fromImport.visible = false },
  () => { plan.decimals = 5 },
  () => { textShape.dblAction.targetScreenId = HEX('c') },
  () => { original.shapes.splice(0,1) },
  () => { original.issues.push('injected') },
 ]) assert.throws(change,TypeError)
 const sample = {[POINT]:good(18.25)}
 const next = buildSceneModel(imported,sample,true,[POINT])
 assert.equal(next.shapeById instanceof Map,true)
 assert.throws(() => next.changedIds.pop(),TypeError)
 assert.throws(() => next.shapeById.clear(),TypeError)
 assert.throws(() => Map.prototype.clear.call(next.shapeById),TypeError)
 assert.ok([...new Map(next.shapeById).keys()].includes('r1'))
 const updatedLine = next.shapeById.get('r1')
 assert.equal(updatedLine.geometry.legacy.handles[0].x,8)
 assert.equal(updatedLine.geometry.legacy,fromImport.geometry.legacy,'reuse frozen nested snapshot')
 assert.equal(updatedLine.matrix,fromImport.matrix)
 assert.equal(next.baseModel,original)
 assert.equal(source.geometry.points[0].x,0,'renderer never wrote into importer/editor document')
 assert.notEqual(source.geometry.legacy,fromImport.geometry.legacy)
 source.geometry.legacy.handles[0].x = 9
 source.geometry.points[0].x = 4
 source.style.legacy.fontFallbacks.push('monospace')
 const freshDraft = {...imported}
 const editedModel = buildSceneModel(freshDraft,sample,false)
 assert.equal(editedModel.shapes.find(item => item.id === 'r1').geometry.legacy.handles[0].x,9)
 assert.equal(buildSceneModel(imported,sample,true).shapes.find(item => item.id === 'r1').geometry.legacy.handles[0].x,8)
})

test('historical JSON extension fields survive snapshotting, without leaking live objects', () => {
 const draft = contractScene()
 const extension = Object.create(null)
 extension.old = {labels:['opaque vendor data']}
 Object.defineProperty(extension,'__proto__',{value:{data:true},enumerable:true})
 const original = draft.objects[1].geometry
 original.extension = extension
 original.impermissible = new Map([['mutable',100]])
 original.callback = () => 1
 let getterInvoked = false
 Object.defineProperty(original,'legacyAccessor',{enumerable:true,get(){ getterInvoked = true; return 1 }})
 const shape = buildSceneModel(draft,{},false).shapes.find(item=>item.id==='r1')
 assert.equal(Object.getPrototypeOf(shape.geometry.extension),null)
 assert.equal(shape.geometry.extension.__proto__.data,true)
 assert.deepEqual(shape.geometry.extension.old.labels,['opaque vendor data'])
 assert.equal(getterInvoked,false)
 assert.equal(shape.geometry.impermissible,undefined)
 assert.equal(shape.geometry.callback,undefined)
 assert.equal(Object.isFrozen(original.impermissible),false)
 assert.equal(Object.isFrozen(extension),false)
 // Top-level class instances reached through the unknown input are not scene records.
 const malformed = {...draft,objects:draft.objects.map(o=>o.id==='r1'?{...o,geometry:new (class Geometry {})(),style:new Date()}:o)}
 const fallback = buildSceneModel(malformed,{},false).shapes.find(item=>item.id==='r1')
 assert.deepEqual(fallback.geometry,{})
 assert.ok(Object.isFrozen(fallback.geometry))
})
