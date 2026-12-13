// Mini SCADA Phase 5 canvas patch benchmark: SceneCanvas delta patch vs full
// re-specification (applySceneModelChanges vs applySceneModel).
//
// What is measured:
//   1) canvas-only: one data tick on a live 5000-shape canvas. "full" regenerates
//      a spec for all 5000 shapes and writes every node; "patch" regenerates the
//      50 changed shapes (delta model's changedIds/shapeById) and leaves the
//      other 4950 nodes untouched. Both paths update persistent target/state
//      pairs, so the measurement is the per-frame work the component performs,
//      not the one-time initial draw.
//   2) end-to-end build+apply: the delta model build (buildSceneModel with the
//      changed point IDs) plus the canvas patch vs a full model build plus the
//      full canvas apply. The delta path still pays the model build; this row
//      shows what the canvas patch adds on top of it.
//
// Equivalence: every tick asserts the delta model deepEquals a full build of the
// same samples, and that the patched canvas nodes equal the fully re-specified
// canvas nodes (class, props, matrix, nested children) field for field.
//
// Limits: pure Node timing with a plain stub engine and target, no browser/DOM/
// Leafer rendering, no Vue scheduling, no requestAnimationFrame, no style/layout
// /paint cost. Do NOT extrapolate to browser frame rate or paint time. Sample
// preparation (new sample map + changed ID set) is outside the timed section,
// matching the runtime where the parent component prepares the snapshot.
//
// Run: node web/scripts/bench-scene-patch.mjs
import {performance} from 'node:perf_hooks'
import os from 'node:os'
import assert from 'node:assert/strict'
import { bundleImport } from './lib/bundleImport.mjs'

// 场景模块已迁移为 TypeScript，node 不能直接 import：用 esbuild 打包成临时 ESM 后
// 取回命名空间；两个模块放进同一个 bundle，保证模块实例唯一。
const { sceneModel: sceneModelModule, sceneCanvas: sceneCanvasModule } = await bundleImport({
 sceneModel: '../src/shared/scene/model/sceneModel.ts',
 sceneCanvas: '../src/shared/scene/renderer/sceneCanvas.ts',
})
const {buildSceneModel} = sceneModelModule
const {applySceneModel,applySceneModelChanges,createSceneState} = sceneCanvasModule

// ---- stub engine + canvas target (same child semantics as sceneCanvas tests) ----
class Shape{constructor(props){this.props=props||{};this.events={};this.children=[]}setTransform(matrix){this.matrix=matrix}add(item){this.children.push(item)}on(name,fn){this.events[name]=fn}}
class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}
function target(){return {children:[],add(item){this.children.push(item)},remove(item){const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1)}}}
function snapshot(destination){
 return destination.children.map(node=>({name:node.constructor.name,props:{...node.props},matrix:{...node.matrix},children:(node.children||[]).map(inner=>({name:inner.constructor.name,props:{...inner.props},matrix:{...inner.matrix}}))}))
}

const ITERATIONS = 100
const WARMUP = 10
const RECTS = 3000, TEXTS = 1000, LINES = 800, ELLIPSES = 200
const SHAPES = RECTS + TEXTS + LINES + ELLIPSES
const CHANGED_PER_TICK = 50

const id = n => n.toString(16).padStart(32, '0').slice(-32)
const good = value => ({quality:'good', value})
const binding = (property, op, pointIds, params) => ({property, op, pointIds, params, badPolicy:'placeholder'})
const make = (n, type, extra) => ({id:id(n), type, layerId:'main', z:n % 97, transform:[1,0,0,1,(n % 100) * 10, Math.floor(n / 100) * 10], geometry:{width:8,height:6}, style:{fill:'#224466', stroke:'#445566', strokeWidth:1, opacity:1}, bindings:[], actions:[], ...extra})

// 50 of the 3000 fill-bound rect points change per tick; the other 4950 shapes
// (text/polyline/ellipse + the other rects) are untouched by those samples.
function makeScene(){
 const objects = []
 for (let n = 0; n < RECTS; n += 1) objects.push(make(n, 'rect', {bindings:[binding('fill', 'enumColor', [id(100000 + n)], {trueColor:'#00aa00', falseColor:'#cc0000', unknownColor:'#777777'})]}))
 for (let n = 0; n < TEXTS; n += 1) objects.push(make(RECTS + n, 'text', {geometry:{width:60,height:16}, style:{fill:'#111111', fontSize:12}, bindings:[binding('value', 'formatNumber', [id(200000 + n)], {decimals:2, suffix:' MPa'})]}))
 for (let n = 0; n < LINES; n += 1) objects.push(make(RECTS + TEXTS + n, 'polyline', {geometry:{closed:false, points:[{x:0,y:0},{x:20,y:10}]}, style:{stroke:'#123456'}, bindings:[binding('flow', 'bool', [id(300000 + n)], {})]}))
 for (let n = 0; n < ELLIPSES; n += 1) objects.push(make(RECTS + TEXTS + LINES + n, 'ellipse', {bindings:[binding('fill', 'compare', [id(400000 + n)], {operator:'>', value:50, trueColor:'#00ff00', falseColor:'#cc0000', unknownColor:'#777777'})]}))
 return {canvas:{width:1920, height:1080, background:'#f5f5f5'}, layers:[{id:'main'}], objects}
}
const patchScene = makeScene(), fullScene = makeScene()

function makeSamples(){
 const samples = {}
 for (let n = 0; n < RECTS; n += 1) samples[id(100000 + n)] = good(n % 2 === 0)
 for (let n = 0; n < TEXTS; n += 1) samples[id(200000 + n)] = good(n * 2.5)
 for (let n = 0; n < LINES; n += 1) samples[id(300000 + n)] = good(n % 3 !== 0)
 for (let n = 0; n < ELLIPSES; n += 1) samples[id(400000 + n)] = good(n * 7)
 return samples
}
// Replaces CHANGED_PER_TICK value objects of the fill-bound rect points per tick
// (a new immutable sample map sharing every other value object by reference).
function nextSamples(previous, step){
 const samples = {...previous}
 const changed = new Set()
 for (let index = 0; index < CHANGED_PER_TICK; index += 1) {
  const n = (step * CHANGED_PER_TICK + index) % RECTS
  samples[id(100000 + n)] = good(!previous[id(100000 + n)].value)
  changed.add(id(100000 + n))
 }
 return {samples, changed}
}

const percentile = (sorted, p) => sorted[Math.max(1, Math.ceil((p / 100) * sorted.length)) - 1]
function stats(durations){
 const sorted = durations.slice().sort((a, b) => a - b)
 const total = durations.reduce((sum, value) => sum + value, 0)
 return {avg:durations.length ? total / durations.length : 0, p50:percentile(sorted, 50), p95:percentile(sorted, 95), min:sorted[0], max:sorted[sorted.length - 1], total}
}
function measure(run){
 const durations = []
 for (let i = 0; i < ITERATIONS; i += 1) {
  const started = performance.now()
  run(i)
  durations.push(performance.now() - started)
 }
 return durations
}

// ---- initial draw on both canvases ----
let patchSamples = makeSamples()
let fullSamples = patchSamples
const fullBaselineModel = buildSceneModel(patchScene, patchSamples, true)
assert.ok(fullBaselineModel)
assert.equal(fullBaselineModel.shapes.length, SHAPES)
const fullBaseline = buildSceneModel(fullScene, fullSamples, true)
assert.ok(fullBaseline)
const patchTarget = target(), patchState = createSceneState()
applySceneModel(patchTarget, engine, fullBaselineModel, 1, undefined, {}, patchState)
const fullTarget = target(), fullState = createSceneState()
applySceneModel(fullTarget, engine, fullBaseline, 1, undefined, {}, fullState)
assert.deepEqual(snapshot(patchTarget), snapshot(fullTarget), 'initial canvas draw differs')

// Warmup: same per-tick work as the measured loop, discarded.
function runTick(step){
 const prepared = nextSamples(patchSamples, step)
 let deltaModel = null, fullModel = null
 const deltaBuildStart = performance.now()
 deltaModel = buildSceneModel(patchScene, prepared.samples, true, prepared.changed)
 const deltaBuildMs = performance.now() - deltaBuildStart
 const fullBuildStart = performance.now()
 fullModel = buildSceneModel(fullScene, prepared.samples, true)
 const fullBuildMs = performance.now() - fullBuildStart
 const fullApplyStart = performance.now()
 applySceneModel(fullTarget, engine, fullModel, 1, undefined, {}, fullState)
 const fullApplyMs = performance.now() - fullApplyStart
 const patchApplyStart = performance.now()
 applySceneModelChanges(patchTarget, engine, deltaModel, 1, undefined, {}, patchState, deltaModel.changedIds)
 const patchApplyMs = performance.now() - patchApplyStart
 patchSamples = prepared.samples
 assert.deepEqual(deltaModel, fullModel, 'delta model differs from a full build at tick ' + step)
 assert.deepEqual(snapshot(patchTarget), snapshot(fullTarget), 'patched canvas differs from a fully re-specified canvas at tick ' + step)
 assert.ok(Array.isArray(deltaModel.changedIds) && deltaModel.changedIds.length === CHANGED_PER_TICK, 'unexpected changedIds length at tick ' + step)
 return {deltaBuildMs, fullBuildMs, fullApplyMs, patchApplyMs}
}
for (let i = 0; i < WARMUP; i += 1) runTick(i)
assert.equal(patchState.flow.size, fullState.flow.size, 'patched flow animation entry count differs')
assert.equal(patchState.blink.size, fullState.blink.size, 'patched blink animation entry count differs')

// ---- measured loop ----
const deltaBuild = [], fullBuild = [], fullApply = [], patchApply = []
for (let i = 0; i < ITERATIONS; i += 1) {
 const result = runTick(WARMUP + i)
 deltaBuild.push(result.deltaBuildMs)
 fullBuild.push(result.fullBuildMs)
 fullApply.push(result.fullApplyMs)
 patchApply.push(result.patchApplyMs)
}
const deltaBuildStats = stats(deltaBuild), fullBuildStats = stats(fullBuild)
const fullApplyStats = stats(fullApply), patchApplyStats = stats(patchApply)
const canvasSpeedup = fullApplyStats.avg / patchApplyStats.avg
const fullPipeline = fullBuildStats.avg + fullApplyStats.avg
const patchPipeline = deltaBuildStats.avg + patchApplyStats.avg
const pipelineSpeedup = fullPipeline / patchPipeline
const reused = SHAPES - CHANGED_PER_TICK

console.log('== mini-scada scene canvas patch benchmark (applySceneModel vs applySceneModelChanges) ==')
console.log('node             : ' + process.version + ' (' + process.platform + ' ' + process.arch + ')')
console.log('cpu              : ' + ((os.cpus()[0] || {}).model || 'unknown'))
console.log('module           : web/src/shared/scene/renderer/sceneCanvas.ts')
console.log('scene            : ' + SHAPES + ' shapes (' + RECTS + ' rect/' + TEXTS + ' text/' + LINES + ' polyline/' + ELLIPSES + ' ellipse)')
console.log('changed_per_tick : ' + CHANGED_PER_TICK + ' (' + (100 * CHANGED_PER_TICK / SHAPES).toFixed(1) + '% of shapes; ' + reused + ' reused per tick)')
console.log('iterations       : ' + ITERATIONS + ' (warmup ' + WARMUP + ')')
console.log('-- canvas-only (per data tick on a live canvas) --')
console.log('full_apply_avg_ms   : ' + fullApplyStats.avg.toFixed(4) + '  full_apply_p95_ms: ' + fullApplyStats.p95.toFixed(4))
console.log('patch_apply_avg_ms  : ' + patchApplyStats.avg.toFixed(4) + '  patch_apply_p95_ms: ' + patchApplyStats.p95.toFixed(4))
console.log('canvas_speedup_x    : ' + canvasSpeedup.toFixed(2) + ' (full avg / patch avg)')
console.log('-- end-to-end build+apply (per data tick) --')
console.log('full_build_avg_ms   : ' + fullBuildStats.avg.toFixed(4) + '  full_build_p95_ms: ' + fullBuildStats.p95.toFixed(4))
console.log('delta_build_avg_ms  : ' + deltaBuildStats.avg.toFixed(4) + '  delta_build_p95_ms: ' + deltaBuildStats.p95.toFixed(4))
console.log('full_pipeline_avg_ms: ' + fullPipeline.toFixed(4) + '  (full build + full apply)')
console.log('patch_pipeline_avg_ms: ' + patchPipeline.toFixed(4) + '  (delta build + patch apply)')
console.log('pipeline_speedup_x  : ' + pipelineSpeedup.toFixed(2) + ' (full pipeline / patch pipeline)')
console.log('note             : Node stub-engine timing; NOT browser frame rate/paint. Sample preparation is outside the timer.')
console.log('json             : ' + JSON.stringify({node:process.version, platform:process.platform + ' ' + process.arch, shapes:SHAPES, changedPerTick:CHANGED_PER_TICK, iterations:ITERATIONS, fullApplyAvgMs:+fullApplyStats.avg.toFixed(4), fullApplyP95Ms:+fullApplyStats.p95.toFixed(4), patchApplyAvgMs:+patchApplyStats.avg.toFixed(4), patchApplyP95Ms:+patchApplyStats.p95.toFixed(4), canvasSpeedup:+canvasSpeedup.toFixed(2), fullBuildAvgMs:+fullBuildStats.avg.toFixed(4), deltaBuildAvgMs:+deltaBuildStats.avg.toFixed(4), fullPipelineAvgMs:+fullPipeline.toFixed(4), patchPipelineAvgMs:+patchPipeline.toFixed(4), pipelineSpeedup:+pipelineSpeedup.toFixed(2), reused}))
if (fullBaselineModel.shapes.length !== SHAPES) { console.error('benchmark validation failed: unexpected shape count'); process.exitCode = 2 }
