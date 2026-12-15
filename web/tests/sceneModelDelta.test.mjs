import { test } from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel, changedSamplePointIDs, compiledScene, COMPARE_RUNTIME_SAMPLES} from '../src/shared/scene/model/sceneModel'
import {compileScene} from '../src/shared/scene/model/compileScene'

// ---------------------------------------------------------------------------
// Incremental scene model equivalence tests.
//
// The behavioural oracle of the full build is the previous single-pass
// implementation, proven field-for-field by sceneModelCompile.test.mjs. This
// file proves that an incremental build (fourth argument = changed point IDs)
// is indistinguishable from a fresh full build of the same document and
// samples: same shapes, same order, same issues string and issue order, same
// truncated flag. A shallow copy of the scene document forces buildSceneModel
// to run a fresh compileScene() for the comparison, so the delta build cannot
// share any compilation state with the oracle build.
// ---------------------------------------------------------------------------

const id = n => n.toString(16).padStart(32, '0')
const HEX = char => char.repeat(32)
const good = value => ({quality: 'good', value})

// Force a fresh compilation for the oracle: buildSceneModel caches the compiled
// scene per scene object, and a shallow copy is a different (structurally
// identical) document, i.e. "the same scene on a new compiler".
function freshFullBuild(scene, samples, dynamic = true) {
  return buildSceneModel({...scene}, samples, dynamic)
}

function rng(seed) {
  let state = seed >>> 0
  return () => { state = (state * 1664525 + 1013904223) >>> 0; return state / 4294967296 }
}
const pick = (random, list) => list[Math.floor(random() * list.length)]

// Asserts a delta build equals a fresh full build and that exactly the shapes
// mapped by the reverse index to a changed point were re-evaluated (new shape
// object) while every other shape object is reused by reference. The previous
// model must stay untouched: the runtime renderer may still hold it.
function checkDelta(scene, previousModel, samples, changed, label) {
  const compiled = compileScene(scene)
  assert.ok(compiled, label + ': scene must compile')
  const index = compiled.pointToSlots
  const snapshot = JSON.stringify(previousModel)
  const delta = buildSceneModel(scene, samples, true, changed)
  const full = freshFullBuild(scene, samples, true)
  assert.deepEqual(delta, full, label + ': delta build must equal a fresh full build')
  assert.deepEqual(delta.issues, full.issues, label + ': global issue list and order')
  assert.equal(delta.truncated, full.truncated, label + ': truncated flag')
  assert.equal(JSON.stringify(previousModel), snapshot, label + ': previous model must not be mutated')
  assert.notEqual(delta, previousModel, label + ': the model container is always fresh')
  const expected = new Set()
  for (const pointID of changed) {
    const slots = index.get(pointID)
    if (slots === undefined) continue
    for (const slot of slots) expected.add(slot)
  }
  assert.equal(delta.shapes.length, previousModel.shapes.length, label + ': shape slots are stable')
  for (let slot = 0; slot < delta.shapes.length; slot += 1) {
    if (expected.has(slot)) assert.notEqual(delta.shapes[slot], previousModel.shapes[slot], label + ': affected slot ' + slot + ' must be re-evaluated')
    else assert.equal(delta.shapes[slot], previousModel.shapes[slot], label + ': unaffected slot ' + slot + ' must reuse the shape object')
  }
  return delta
}

// ---------------------------------------------------------------------------
// Binding fixtures (same shapes/params as the runtime tests).
// ---------------------------------------------------------------------------
const P = {
  fillGroup: id(0x101), visGroup: id(0x102), opacityGroup: id(0x103),
  fillOwn: id(0x104), strokeRange: id(0x105), flowLine: id(0x106),
  textIdentity: id(0x107), textFormat: id(0x108), textEnum: id(0x109),
  multiA: id(0x10a), multiB: id(0x10b), blink: id(0x10c), rotation: id(0x10d),
  levelRect: id(0x10e), levelEllipse: id(0x10f), visCompare: id(0x110),
  visAllA: id(0x111), visAllB: id(0x112), visAnyA: id(0x113), visAnyB: id(0x114),
  fillCompare: id(0x115), ancestorRotation: id(0x116),
  bogusProperty: id(0x117), invalidColorOp: id(0x118), invalidTransform: id(0x119),
  missingParent: id(0x11a), imageHash: id(0x11b),
}
const bindings = {
  fillEnum: p => ({property:'fill', op:'enumColor', pointIds:[p], params:{trueColor:'#00aa00', falseColor:'#cc0000', unknownColor:'#777777'}, badPolicy:'placeholder'}),
  fillRange: p => ({property:'fill', op:'rangeColor', pointIds:[p], params:{ranges:[{min:0,max:20,color:'#ff0000'},{min:20,max:50,color:'#00ff00'}], defaultColor:'#ffffff', unknownColor:'#777777'}, badPolicy:'placeholder'}),
  fillCompare: p => ({property:'fill', op:'compare', pointIds:[p], params:{operator:'>', value:50, trueColor:'#00ff00', falseColor:'#cc0000', unknownColor:'#777777'}, badPolicy:'placeholder'}),
  strokeRange: p => ({property:'stroke', op:'rangeColor', pointIds:[p], params:{ranges:[{min:0,max:20,color:'#ff0000'},{min:20,max:50,color:'#00ff00'}], defaultColor:'#ffffff', unknownColor:'#777777'}, badPolicy:'placeholder'}),
  visibleBool: p => ({property:'visible', op:'bool', pointIds:[p], params:{}, badPolicy:'placeholder'}),
  visibleCompare: p => ({property:'visible', op:'compare', pointIds:[p], params:{operator:'>=', value:50}, badPolicy:'placeholder'}),
  visibleAll: (a, b) => ({property:'visible', op:'all', pointIds:[a, b], params:{}}),
  visibleAny: (a, b) => ({property:'visible', op:'any', pointIds:[a, b], params:{}}),
  blink: p => ({property:'blink', op:'bool', pointIds:[p], params:{}}),
  flow: p => ({property:'flow', op:'bool', pointIds:[p], params:{}}),
  level: p => ({property:'level', op:'mapRange', pointIds:[p], params:{ranges:[{min:0,max:50,level:0.25}], defaultLevel:0.5, unknownLevel:0.75}}),
  rotation: p => ({property:'rotation', op:'mapRange', pointIds:[p], params:{ranges:[{min:0,max:50,degrees:90}], defaultDegrees:-90, unknownDegrees:45}}),
  opacity: p => ({property:'opacity', op:'mapRange', pointIds:[p], params:{ranges:[{min:0,max:50,opacity:0.5}], defaultOpacity:0.75, unknownOpacity:0.25}}),
  textIdentity: p => ({property:'text', op:'identity', pointIds:[p], params:{}}),
  textFormat: p => ({property:'value', op:'formatNumber', pointIds:[p], params:{decimals:2, suffix:' MPa'}}),
  textEnum: p => ({property:'text', op:'enumText', pointIds:[p], params:{map:{'0':'停止','1':'运行'}}}),
  textCompare: p => ({property:'text', op:'compare', pointIds:[p], params:{operator:'>', value:50, trueText:'超限', falseText:'正常', unknownText:'未知'}}),
  multiText: (a, b) => ({property:'text', op:'sum', pointIds:[a, b], params:{decimals:1}}),
}

const shape = (shapeID, type, extra = {}) => ({id:shapeID, type, layerId:'main', transform:[1,0,0,1,10,20], geometry:type === 'text' ? {text:'原始'} : type === 'polyline' ? {closed:false, points:[{x:0,y:0},{x:10,y:10}]} : {width:10,height:20}, style:{fill:'#222222', stroke:'#000000'}, bindings:[], actions:[], ...extra})

// A canonical scene that exercises every compiled plan kind: ancestor-chain
// bindings, multi-point bindings, text plans, duplicate/unsupported bindings,
// click capabilities and included/non-included entries whose warnings must be
// interleaved in the historical order.
function bindingScene() {
  const layers = [{id:'main'}, {id:'hidden', visible:false}, {id:'untrusted', visible:'yes'}]
  const objects = [
    shape('group-owner', 'group', {transform:[0,1,-1,0,0,0], style:{opacity:0.9}, bindings:[bindings.fillEnum(P.fillGroup), bindings.visibleBool(P.visGroup), bindings.opacity(P.opacityGroup)]}),
    {id:'bad-transform', type:'rect', layerId:'main', transform:null, geometry:{width:1,height:1}, style:{}, bindings:[bindings.fillEnum(P.invalidTransform)]},
    shape('r-own', 'rect', {parentId:'group-owner', bindings:[bindings.fillEnum(P.fillOwn)]}),
    shape('r-hidden', 'rect', {layerId:'hidden'}),
    shape('r-untrusted', 'rect', {layerId:'untrusted', bindings:[bindings.fillEnum(P.fillOwn)]}),
    shape('group-rotation', 'group', {bindings:[bindings.rotation(P.ancestorRotation)]}),
    shape('r-rotated', 'rect', {parentId:'group-rotation'}),
    shape('line', 'polyline', {bindings:[bindings.strokeRange(P.strokeRange), bindings.flow(P.flowLine)]}),
    shape('t-identity', 'text', {bindings:[bindings.textIdentity(P.textIdentity)]}),
    shape('t-format', 'text', {bindings:[bindings.textFormat(P.textFormat)]}),
    shape('t-enum', 'text', {bindings:[bindings.textEnum(P.textEnum)]}),
    shape('t-compare', 'text', {bindings:[bindings.textCompare(P.textIdentity)]}),
    shape('t-multi', 'text', {bindings:[bindings.multiText(P.multiA, P.multiB)]}),
    shape('r-blink', 'rect', {bindings:[bindings.blink(P.blink)]}),
    shape('r-rotation', 'rect', {bindings:[bindings.rotation(P.rotation)]}),
    shape('r-level', 'rect', {bindings:[bindings.level(P.levelRect)]}),
    shape('e-level', 'ellipse', {bindings:[bindings.level(P.levelEllipse)]}),
    shape('r-vis-compare', 'rect', {bindings:[bindings.visibleCompare(P.visCompare)]}),
    shape('r-vis-all', 'rect', {bindings:[bindings.visibleAll(P.visAllA, P.visAllB)]}),
    shape('r-vis-any', 'rect', {bindings:[bindings.visibleAny(P.visAnyA, P.visAnyB)]}),
    shape('r-fill-compare', 'rect', {bindings:[bindings.fillCompare(P.fillCompare)]}),
    shape('r-fill-range', 'rect', {bindings:[bindings.fillRange(P.fillCompare)]}),
    shape('r-static', 'rect'),
    shape('r-bogus-binding', 'rect', {bindings:[{property:'bogus', op:'identity', pointIds:[P.bogusProperty], params:{}}]}),
    shape('r-invalid-color', 'rect', {bindings:[{property:'fill', op:'nope', pointIds:[P.invalidColorOp], params:{}}]}),
    {id:'missing-parent', type:'rect', layerId:'main', parentId:'nope', transform:[1,0,0,1,0,0], geometry:{width:1,height:1}, style:{}, bindings:[bindings.fillEnum(P.missingParent)]},
    shape('r-action', 'rect', {bindings:[bindings.fillEnum(P.fillOwn)], actions:[{type:'navigate', trigger:'click', targetScreenId:HEX('e')}]}),
    shape('r-unsupported-action', 'rect', {actions:[{type:'unknown'}]}),
    shape('img-bad', 'image', {geometry:{width:10,height:10,assetHash:'bad'}}),
    shape('custom', 'custom-widget', {bindings:[bindings.fillEnum(P.fillOwn)]}),
  ]
  return {canvas:{width:400,height:300,background:'#f5f5f5'}, layers, objects}
}

function nextSamples(random, samples, pointIDs, count) {
  const next = {...samples}
  const changed = new Set()
  for (let index = 0; index < count; index += 1) {
    const pointID = pick(random, pointIDs)
    changed.add(pointID)
    if (random() < 0.15) { delete next[pointID]; continue }
    next[pointID] = {quality: pick(random, ['good','good','good','bad','stale']), value: pick(random, [true, false, 0, 12.5, 60, -1, 'text', NaN, Infinity])}
  }
  // Occasionally add a sample for a point no binding reads: it must not affect
  // the model but must still be tolerated by the delta.
  if (random() < 0.3) {
    const unknown = id(0x900 + Math.floor(random() * 50))
    next[unknown] = good(1)
    changed.add(unknown)
  }
  return {samples: next, changed}
}

// ---------------------------------------------------------------------------
// changedSamplePointIDs: the runtime derives the change set with this helper.
// ---------------------------------------------------------------------------
test('changedSamplePointIDs reports added, removed and replaced sample objects', () => {
  const shared1 = good(1), shared2 = good(2), shared3 = {quality:'bad', value:null}
  const a = {[id(1)]: shared1, [id(2)]: shared2, [id(3)]: shared3}
  const b = {[id(1)]: shared1, [id(2)]: shared2, [id(3)]: shared3}
  assert.deepEqual([...changedSamplePointIDs(a, b)], [], 'equal references mean no change')
  assert.deepEqual([...changedSamplePointIDs(a, a)], [], 'the same samples object means no change')
  const replaced = {...a, [id(2)]: good(3)}
  assert.deepEqual([...changedSamplePointIDs(a, replaced)], [id(2)], 'a replaced value object is reported')
  const removed = {...a}; delete removed[id(1)]
  assert.deepEqual([...changedSamplePointIDs(a, removed)], [id(1)], 'a removed point is reported')
  const added = {...a, [id(4)]: good(4)}
  assert.deepEqual([...changedSamplePointIDs(a, added)], [id(4)], 'an added point is reported')
  const mixed = {[id(2)]: shared2, [id(5)]: good(5)}
  assert.deepEqual([...changedSamplePointIDs(a, mixed)].sort(), [id(1), id(3), id(5)].sort(), 'removals and additions are all reported')
  assert.deepEqual([...changedSamplePointIDs(undefined, a)], Object.keys(a), 'a first snapshot reports every point')
  assert.deepEqual([...changedSamplePointIDs(a, undefined)], Object.keys(a).sort(), 'a cleared snapshot reports every point')
})

// ---------------------------------------------------------------------------
// Reverse index (compileScene.pointToSlots)
// ---------------------------------------------------------------------------
test('compileScene reverse index maps every sample-readable binding to its shape slots', () => {
  const scene = bindingScene()
  const compiled = compileScene(scene)
  assert.ok(compiled)
  const index = compiled.pointToSlots
  assert.ok(index instanceof Map)
  const slotOf = shapeID => {
    const model = buildSceneModel({...scene}, {}, true)
    const slot = model.shapes.findIndex(item => item.id === shapeID)
    assert.ok(slot >= 0, shapeID + ' is rendered')
    return slot
  }
  const slotsOf = pointID => index.get(pointID)
  // Own, ancestor-chain and multi-point bindings all map to the rendered entry.
  assert.ok(slotsOf(P.fillGroup).has(slotOf('r-own')), 'ancestor fill binding affects the descendant')
  assert.ok(slotsOf(P.ancestorRotation).has(slotOf('r-rotated')), 'ancestor rotation binding affects the descendant')
  assert.ok(slotsOf(P.visAllA).has(slotOf('r-vis-all')) && slotsOf(P.visAllB).has(slotOf('r-vis-all')), 'multi visibility maps both point IDs')
  assert.ok(slotsOf(P.multiA).has(slotOf('t-multi')) && slotsOf(P.multiB).has(slotOf('t-multi')), 'multi text maps both point IDs')
  assert.ok(slotsOf(P.textIdentity).has(slotOf('t-identity')), 'single-point text binding is indexed')
  // Shapes without sample-readable bindings are not indexed.
  for (const slots of index.values()) assert.ok(!slots.has(slotOf('r-static')), 'a shape without bindings is never indexed')
  assert.ok(!index.has(P.bogusProperty), 'an unsupported binding property is never read and not indexed')
  assert.ok(!index.has(P.invalidColorOp), 'an invalid color plan is never read and not indexed')
  // Slot sets are ascending and contain only included slots.
  for (const slots of index.values()) {
    const ordered = [...slots]
    for (let indexInSet = 1; indexInSet < ordered.length; indexInSet += 1) assert.ok(ordered[indexInSet - 1] < ordered[indexInSet], 'slots stay ascending')
    for (const slot of ordered) assert.ok(Number.isInteger(slot) && slot >= 0 && slot < compiled.includedCount)
  }
})

// ---------------------------------------------------------------------------
// Binding-heavy scene: every round of sample changes is compared to a fresh
// full build; the reverse index decides which shape objects may be new.
// ---------------------------------------------------------------------------
test('delta build equals a fresh full build and reuses unaffected shapes across sample rounds', () => {
  const scene = bindingScene()
  const pointIDs = [...compileScene(scene).pointToSlots.keys()]
  assert.ok(pointIDs.length >= 20, 'fixture exposes the bound point IDs')
  const random = rng(20261211)
  let samples = {}
  let model = buildSceneModel(scene, samples, true)
  assert.ok(model)
  for (let round = 0; round < 14; round += 1) {
    const next = nextSamples(random, samples, pointIDs, 1 + Math.floor(random() * 6))
    const delta = checkDelta(scene, model, next.samples, next.changed, 'round ' + round)
    // The compiled baseline now describes the delta model and its samples.
    const compiled = compiledScene(scene)
    assert.equal(compiled.lastModel, delta)
    assert.equal(compiled.lastSamples, next.samples)
    assert.equal(compiled.lastDynamic, true)
    model = delta
    samples = next.samples
  }
  // The final baseline must still produce a correct build after another change.
  const last = nextSamples(random, samples, pointIDs, 3)
  checkDelta(scene, model, last.samples, last.changed, 'final round')
})

// ---------------------------------------------------------------------------
// Edge cases around the change set itself.
// ---------------------------------------------------------------------------
test('delta build handles empty, unknown, added and removed points without changing the model', () => {
  const scene = bindingScene()
  const pointIDs = [...compileScene(scene).pointToSlots.keys()]
  const random = rng(987654)
  let samples = {}
  for (const pointID of pointIDs) samples[pointID] = good(pick(random, [true, false, 0, 25, 60]))
  const baseline = buildSceneModel(scene, samples, true)
  const full = freshFullBuild(scene, samples, true)
  assert.deepEqual(baseline, full, 'fixture baseline is correct')

  // Empty change set: nothing can differ, every shape is reused.
  const empty = buildSceneModel(scene, samples, true, new Set())
  assert.deepEqual(empty, full, 'empty change set keeps full equivalence')
  for (let slot = 0; slot < empty.shapes.length; slot += 1) assert.equal(empty.shapes[slot], baseline.shapes[slot], 'empty change set reuses slot ' + slot)

  // Unknown point IDs: not bound to any shape, every shape is reused.
  const unknown = buildSceneModel(scene, samples, true, new Set([id(0xdead), id(0xbeef)]))
  assert.deepEqual(unknown, full, 'unknown point IDs keep full equivalence')
  for (let slot = 0; slot < unknown.shapes.length; slot += 1) assert.equal(unknown.shapes[slot], baseline.shapes[slot], 'unknown point IDs reuse slot ' + slot)

  // A single string is accepted as one changed point ID.
  const single = buildSceneModel(scene, samples, true, P.fillOwn)
  assert.deepEqual(single, full, 'a single point ID is accepted')

  // Added point: the bound value appears and the shape is re-evaluated.
  const withFill = {...samples, [P.fillOwn]: good(true)}
  const added = buildSceneModel(scene, withFill, true, new Set([P.fillOwn]))
  assert.deepEqual(added, freshFullBuild(scene, withFill, true), 'added point equals a fresh full build')
  assert.notEqual(added.shapes[0], baseline.shapes[0])

  // Removed point: the shape falls back to the unreliable-value branch.
  const removedSamples = {...withFill}; delete removedSamples[P.fillOwn]
  buildSceneModel(scene, withFill, true) // baseline refresh
  const removed = buildSceneModel(scene, removedSamples, true, new Set([P.fillOwn]))
  assert.deepEqual(removed, freshFullBuild(scene, removedSamples, true), 'removed point equals a fresh full build')

  // null/undefined change sets mean "full build": fresh shape objects.
  const fullAgain = buildSceneModel(scene, samples, true, null)
  assert.deepEqual(fullAgain, full, 'null change set is a full build')
  assert.notEqual(fullAgain.shapes[0], baseline.shapes[0], 'a full build always materialises new shapes')
})

// ---------------------------------------------------------------------------
// Ancestor-chain and multi-point bindings: changing one input must mark the
// descendant shape as affected, not just the object that owns the binding.
// ---------------------------------------------------------------------------
test('delta build re-evaluates ancestor-chain and multi-point dependants', () => {
  const scene = bindingScene()
  const compiled = compileScene(scene)
  const index = compiled.pointToSlots
  const slotsOf = pointID => index.get(pointID)
  let samples = {}
  let model = buildSceneModel(scene, samples, true)

  // Ancestor fill: child shape slot changes, its group is not rendered itself.
  samples = {...samples, [P.fillGroup]: good(true)}
  let delta = buildSceneModel(scene, samples, true, new Set([P.fillGroup]))
  assert.deepEqual(delta, freshFullBuild(scene, samples, true), 'ancestor color delta equals full')
  const ownSlot = [...slotsOf(P.fillGroup)].find(slot => delta.shapes[slot].id === 'r-own')
  assert.notEqual(ownSlot, undefined)
  model = delta

  // Multi-point visibility: either input must invalidate the dependant shape.
  for (const pointID of [P.visAllA, P.visAllB]) {
    samples = {...samples, [pointID]: good(pointID === P.visAllA)}
    delta = buildSceneModel(scene, samples, true, new Set([pointID]))
    assert.deepEqual(delta, freshFullBuild(scene, samples, true), 'multi visibility delta equals full for ' + pointID)
    const slot = [...slotsOf(pointID)].find(candidate => delta.shapes[candidate].id === 'r-vis-all')
    assert.notEqual(slot, undefined)
    assert.notEqual(delta.shapes[slot], model.shapes[slot])
    model = delta
  }

  // Multi text aggregation: the second input must invalidate the text shape.
  samples = {...samples, [P.multiA]: good(1), [P.multiB]: good(2)}
  delta = buildSceneModel(scene, samples, true, new Set([P.multiA, P.multiB]))
  assert.deepEqual(delta, freshFullBuild(scene, samples, true), 'multi text delta equals full')
  model = delta
  samples = {...samples, [P.multiB]: good(7.5)}
  delta = buildSceneModel(scene, samples, true, new Set([P.multiB]))
  assert.deepEqual(delta, freshFullBuild(scene, samples, true), 'multi text second input delta equals full')
  const multiSlot = [...slotsOf(P.multiB)].find(slot => delta.shapes[slot].id === 't-multi')
  assert.notEqual(multiSlot, undefined)
  assert.notEqual(delta.shapes[multiSlot], model.shapes[multiSlot])
  assert.equal(delta.shapes[multiSlot].geometry.text, '8.5')
})

// ---------------------------------------------------------------------------
// Fallbacks: anything that is not an unchanged scene plus a known baseline is
// a full build (and must still be exactly right).
// ---------------------------------------------------------------------------
test('delta build falls back to a full build on scene replacement, structural edits and static mode', () => {
  const scene = bindingScene()
  const otherScene = bindingScene()
  otherScene.objects.push(shape('extra', 'rect'))
  const samples = {[P.fillOwn]: good(true), [P.fillGroup]: good(false), [P.multiA]: good(1), [P.multiB]: good(2)}
  const modelA = buildSceneModel(scene, samples, true)
  assert.ok(modelA)

  // A different scene object cannot reuse the previous model's shapes.
  const changed = new Set([P.fillOwn])
  const modelB = buildSceneModel(otherScene, samples, true, changed)
  assert.deepEqual(modelB, freshFullBuild(otherScene, samples, true), 'scene replacement equals a fresh full build')
  for (const item of modelB.shapes) assert.ok(!modelA.shapes.includes(item), 'no shape object is reused across scenes')

  // A structural edit (replaced binding element) invalidates the compiled cache.
  scene.objects[2].bindings[0] = {property:'fill', op:'enumColor', pointIds:[P.fillOwn], params:{trueColor:'#123456', falseColor:'#654321'}}
  const afterEditSamples = {...samples, [P.fillOwn]: good(true)}
  const edited = buildSceneModel(scene, afterEditSamples, true, changed)
  assert.deepEqual(edited, freshFullBuild(scene, afterEditSamples, true), 'structural edit equals a fresh full build')
  for (const item of edited.shapes) assert.ok(!modelA.shapes.includes(item), 'a recompiled scene materialises fresh shapes')

  // Static mode ignores the change set and always builds the static model.
  const staticModel = buildSceneModel(otherScene, samples, false, new Set([P.fillOwn]))
  assert.deepEqual(staticModel, freshFullBuild(otherScene, samples, false), 'static mode equals a fresh full static build')
  const staticFull = freshFullBuild(otherScene, samples, false)
  for (let slot = 0; slot < staticModel.shapes.length; slot += 1) assert.notEqual(staticModel.shapes[slot], staticFull.shapes[slot])

  // Invalid documents stay null, with or without a change set.
  assert.equal(buildSceneModel(null, samples, true, changed), null)
  assert.equal(buildSceneModel({canvas:{width:0,height:0}, objects:[]}, samples, true, changed), null)
})

// ---------------------------------------------------------------------------
// Randomised scenes: layouts, layers, parent chains and invalid bindings are
// generated randomly; every round compares the delta against a fresh full build
// and the reverse-index shape reuse contract.
// ---------------------------------------------------------------------------
const bindingFactories = [
  pool => bindings.fillEnum(pool[0]),
  pool => bindings.fillRange(pool[0]),
  pool => bindings.fillCompare(pool[0]),
  pool => bindings.strokeRange(pool[0]),
  pool => bindings.visibleBool(pool[0]),
  pool => bindings.visibleCompare(pool[0]),
  pool => bindings.visibleAll(pool[0], pool[1]),
  pool => bindings.visibleAny(pool[1], pool[2]),
  pool => bindings.blink(pool[0]),
  pool => bindings.flow(pool[0]),
  pool => bindings.level(pool[0]),
  pool => bindings.rotation(pool[0]),
  pool => bindings.opacity(pool[0]),
  pool => bindings.textIdentity(pool[0]),
  pool => bindings.textFormat(pool[0]),
  pool => bindings.textEnum(pool[0]),
  pool => bindings.textCompare(pool[0]),
  pool => bindings.multiText(pool[0], pool[1]),
  pool => ({property:'fill', op:'nope', pointIds:[pool[0]], params:{}}),
  pool => ({property:'visible', op:'unknown', pointIds:[pool[0]], params:{}}),
  pool => ({property:'bogus', op:'identity', pointIds:[pool[0]], params:{}}),
  pool => ({property:'fill', op:'enumColor', pointIds:[pool[0], pool[1]], params:{trueColor:'#00aa00', falseColor:'#cc0000'}}),
]

function randomBinding(random, pool) {
  return pick(random, bindingFactories)(pool)
}

function randomObject(random, index, pool) {
  const object = {
    id: index % 9 === 0 ? '' : 'obj-' + index,
    type: pick(random, ['rect','rect','text','polyline','ellipse','group','image','custom-widget',undefined]),
    layerId: pick(random, ['main','base','hidden','untrusted','missing']),
    transform: pick(random, [[1,0,0,1,index,index], [0,1,-1,0,0,0], null, [1,0,0,1,1e8,0]]),
    z: pick(random, [0, 1, -1, 2.5, undefined]),
    geometry: pick(random, [{width:10,height:20}, {width:5,height:5,text:'t'}, {closed:true,points:[{x:0,y:0},{x:5,y:5}]}, {assetHash:'a'.repeat(64)}, undefined]),
    style: pick(random, [{fill:'#123456', opacity:1}, {opacity:0.5}, {opacity:'bad'}, undefined]),
    bindings: Array.from({length:Math.floor(random() * 3)}, () => randomBinding(random, pool)),
    actions: pick(random, [[], [{type:'navigate', trigger:'click', targetScreenId:HEX('e')}], [{type:'unknown'}], undefined]),
  }
  if (index > 0 && random() < 0.5) object.parentId = random() < 0.2 ? 'missing-parent' : 'obj-' + Math.floor(random() * index)
  if (random() < 0.1) object.visible = pick(random, [true, false, 'no'])
  if (random() < 0.1) object.pivot = pick(random, [[0,0], [0.5,0.5], [1.5,0]])
  return object
}

const randomPool = [id(0x201), id(0x202), id(0x203), id(0x204), id(0x205), id(0x206)]

function randomScene(random) {
  return {
    canvas: pick(random, [{width:100,height:80}, {width:10,height:10}]),
    layers: pick(random, [[{id:'main'}], [{id:'main'}, {id:'base',visible:false}], [{id:'main'},{id:'untrusted',visible:'yes'}]]),
    objects: Array.from({length:1 + Math.floor(random() * 8)}, (_, index) => randomObject(random, index, randomPool)),
  }
}

function randomSamples(random) {
  const samples = {}
  for (const pointID of randomPool) {
    if (random() < 0.75) samples[pointID] = {quality: pick(random, ['good','good','bad','stale']), value: pick(random, [true, false, 0, 25, 60, -1, 'str', NaN])}
  }
  return samples
}

test('delta build equals a fresh full build on randomized scenes', () => {
  const random = rng(20261211)
  let checked = 0
  for (let sceneIndex = 0; sceneIndex < 60; sceneIndex += 1) {
    const scene = randomScene(random)
    let samples = randomSamples(random)
    let model = buildSceneModel(scene, samples, true)
    if (model === null) {
      assert.equal(freshFullBuild(scene, samples, true), null)
      continue
    }
    checked += 1
    for (let round = 0; round < 4; round += 1) {
      const next = {...samples}
      const changed = new Set()
      const mutations = 1 + Math.floor(random() * 3)
      for (let mutation = 0; mutation < mutations; mutation += 1) {
        const pointID = pick(random, randomPool)
        changed.add(pointID)
        if (random() < 0.2) delete next[pointID]
        else next[pointID] = {quality: pick(random, ['good','good','bad']), value: pick(random, [true, false, 0, 25, 60, 'str', NaN])}
      }
      const delta = checkDelta(scene, model, next, changed, 'scene ' + sceneIndex + ' round ' + round)
      model = delta
      samples = next
    }
  }
  assert.ok(checked >= 20, 'the randomized sweep covered at least ' + checked + ' valid scenes')
})

// ---------------------------------------------------------------------------
// Baseline refresh: a full build between two deltas updates the delta base, so
// the next incremental build still matches a fresh full build.
// ---------------------------------------------------------------------------
test('full builds refresh the delta baseline for the next incremental build', () => {
  const scene = bindingScene()
  const pointIDs = [...compileScene(scene).pointToSlots.keys()]
  const random = rng(424242)
  const first = {}
  const second = {}
  for (const pointID of pointIDs) {
    first[pointID] = good(pick(random, [true, false, 0, 25, 60]))
    second[pointID] = good(pick(random, [true, false, 0, 25, 60]))
  }
  buildSceneModel(scene, first, true)
  const baselineModel = buildSceneModel(scene, second, true) // full build, refreshes the baseline
  const compiled = compiledScene(scene)
  assert.equal(compiled.lastModel, baselineModel)
  assert.equal(compiled.lastSamples, second)
  const third = {...second}
  const changed = new Set()
  for (const pointID of [P.fillOwn, P.fillGroup, P.multiA]) {
    third[pointID] = good(pick(random, [true, false, 0, 60]))
    changed.add(pointID)
  }
  const delta = buildSceneModel(scene, third, true, changed)
  assert.deepEqual(delta, freshFullBuild(scene, third, true), 'delta after a full build equals a fresh full build')
  assert.equal(compiled.lastModel, delta)
  // A renderer holding the previous model keeps seeing the previous values.
  assert.equal(JSON.stringify(baselineModel), JSON.stringify(buildSceneModel({...scene}, second, true)))
})

test('delta baseline is available to a renderer without a strong historical link', () => {
  const scene = bindingScene()
  const previous = buildSceneModel(scene, {})
  const next = buildSceneModel(scene, {[P.textIdentity]: good(17)}, true, [P.textIdentity])
  const descriptor = Object.getOwnPropertyDescriptor(next, 'baseModel')
  assert.equal(next.baseModel, previous)
  assert.equal(descriptor.enumerable, false)
  assert.equal(typeof descriptor.get, 'function')
  assert.equal(Object.hasOwn(descriptor, 'value'), false)
})

test('bound image visibility does not change the compiled asset inventory', () => {
  const hash = 'a'.repeat(64)
  const point = P.visGroup
  const image = shape('image-stable', 'image', {geometry:{width:10,height:20,assetHash:hash}, bindings:[bindings.visibleBool(point)]})
  const scene = {schemaVersion:'1.0.0',canvas:{width:80,height:60},layers:[{id:'main'}],objects:[image]}
  const off = buildSceneModel(scene, {[point]:good(false)})
  const on = buildSceneModel(scene, {[point]:good(true)}, true, [point])
  assert.equal(off.shapes[0].visible, false)
  assert.equal(on.shapes[0].visible, true)
  assert.deepEqual(off.assetHashes, [hash])
  assert.equal(on.assetHashes, off.assetHashes, 'a data delta does not change asset load scope')
  const replacement = buildSceneModel({...scene,objects:[{...image,geometry:{...image.geometry,assetHash:'b'.repeat(64)}}]})
  assert.deepEqual(replacement.assetHashes, ['b'.repeat(64)])
})

test('malformed scalar format remains a placeholder without subscribing the shape to its sample',()=>{
 const bindings=[{property:'text',op:'formatNumber',pointIds:['unreadable'],params:{decimals:7}}]
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[
   {id:'label',type:'text',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:30,height:15,text:'static'},bindings},
 ]}
 assert.equal(compileScene(scene).pointToSlots.has('unreadable'),false)
 const model=buildSceneModel(scene,{unreadable:{quality:'good',value:42}},true)
 assert.equal(model.shapes[0].geometry.text,'—')
 assert.match(model.shapes[0].issue,/未支持的文本绑定/)
})

test('unbound deltas keep the frozen shape and issue arrays while refreshing the frame baseline',()=>{
 const scene=bindingScene()
 const outOfScene=id(0xff01)
 const before={[P.fillOwn]:good(false)}
 const previous=buildSceneModel(scene,before)
 const oldSlots=compiledScene(scene).lastSlotIssues
 const after={...before,[outOfScene]:good(true)}
 const next=buildSceneModel(scene,after,true,[outOfScene])
 assert.notEqual(next,previous,'the delta header is still fresh')
 assert.equal(next.baseModel,previous)
 assert.deepEqual(next.changedIds,[])
 assert.equal(next.shapes,previous.shapes)
 assert.equal(next.issues,previous.issues)
 assert.equal(compiledScene(scene).lastSlotIssues,oldSlots)
 assert.equal(compiledScene(scene).lastSamples,after)
 assert.deepEqual(next,freshFullBuild(scene,after))
 // Explicit changed points are a hint, not permission to omit another real update.
 const later={...after,[P.fillOwn]:good(true)}
 const fresh=buildSceneModel(scene,later,true,[outOfScene])
 assert.ok(fresh.changedIds.length>0)
 assert.deepEqual(fresh,freshFullBuild(scene,later))
})

test('a sparse value delta copies only shapes unless warning content actually changes',()=>{
 const point=id(0xfe01)
 const scene={schemaVersion:1,mode:'editable',canvas:{width:100,height:100},layers:[{id:'main'}],assets:[],objects:[{
  id:'lamp',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:12,height:14},style:{fill:'#551100'},
  bindings:[{property:'fill',op:'enumColor',pointIds:[point],params:{trueColor:'#118844',falseColor:'#551100',unknownColor:'#555555'}}],actions:[]
 }]}
 const initialSamples={[point]:good(false)}
 const initial=buildSceneModel(scene,initialSamples)
 const initialSlots=compiledScene(scene).lastSlotIssues
 const litSamples={[point]:good(true)}
 const lit=buildSceneModel(scene,litSamples,true,[point])
 assert.notEqual(lit.shapes,initial.shapes)
 assert.equal(lit.issues,initial.issues)
 assert.equal(compiledScene(scene).lastSlotIssues,initialSlots)
 assert.deepEqual(lit,freshFullBuild(scene,litSamples))
 const missingSamples={[point]:{value:null,quality:'unknown'}}
 const missing=buildSceneModel(scene,missingSamples,true,[point])
 assert.notEqual(missing.issues,lit.issues)
 assert.notEqual(compiledScene(scene).lastSlotIssues,initialSlots)
 assert.ok(missing.issues.length>0)
 assert.deepEqual(missing,freshFullBuild(scene,missingSamples))
 const recovered=buildSceneModel(scene,litSamples,true,[point])
 assert.deepEqual(recovered,freshFullBuild(scene,litSamples))
 assert.deepEqual(initial.issues,[],'older published model stays immutable')
})

test('unbound scene skips enumerating realtime samples while retaining its patch baseline', () => {
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[shape('unbound','rect')]}
  const first=buildSceneModel(scene,{[P.fillOwn]:good(false)},true)
  let scans=0
  const nextSamples=new Proxy({[P.fillOwn]:good(true)},{
    ownKeys(target){scans++;return Reflect.ownKeys(target)}
  })
  const next=buildSceneModel(scene,nextSamples,true,COMPARE_RUNTIME_SAMPLES)
  assert.equal(scans,0)
  assert.equal(next.baseModel,first)
  assert.equal(next.shapes[0],first.shapes[0])
  assert.deepEqual(next.changedIds,[])
})
