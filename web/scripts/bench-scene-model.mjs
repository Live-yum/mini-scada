// Mini SCADA Phase 5 scene model benchmark: cached static compilation and the
// incremental (delta) build vs the previous single-pass buildSceneModel.
//
// What is measured:
//   1) compile-cache: 100 buildSceneModel() calls on the 5000-shape scene with
//      the original 64-point sample map; the new implementation compiles the
//      scene once (timed as "compile") and only re-evaluates sample-dependent
//      bindings on every call. The baseline is a verbatim copy of the previous
//      single-pass implementation (also carried by
//      web/tests/sceneModelCompile.test.mjs).
//   2) delta build: the same 5000-shape scene with a sample map covering every
//      bound point ID (3000 distinct points). Each of the 100 ticks replaces 50
//      value objects (>=1% of the points) and passes those changed IDs as the
//      fourth buildSceneModel argument, so only the shapes bound to them are
//      re-evaluated while all other shape objects are reused by reference. The
//      "full" column is the same build without the change set.
//
// Limits: pure Node function timing, no browser/DOM/Leafer canvas. It measures
// model construction only and must not be extrapolated to frame rate. The
// allocation number is a heapUsed delta over the timed loop; without
// --expose-gc it includes garbage that has not been collected yet. The delta
// loop builds its sample map copy and change set before the timed section (the
// runtime does that work in the parent component); the in-build baseline diff
// over the sample keys is included in the delta timing.
//
// Run: node web/scripts/bench-scene-model.mjs
import {performance} from 'node:perf_hooks'
import os from 'node:os'
import assert from 'node:assert/strict'
import { bundleImport } from './lib/bundleImport.mjs'

// 场景模块已迁移为 TypeScript，node 不能直接 import：用 esbuild 打包成临时 ESM 后
// 取回命名空间。全部依赖模块放进同一个 bundle，保证模块实例与编译缓存唯一。
const { sceneModel: sceneModelModule, compileScene: compileSceneModule, runtimeVisibility, runtimeBindings, sceneRotation, sceneMatrix } = await bundleImport({
 sceneModel: '../src/shared/scene/model/sceneModel.ts',
 compileScene: '../src/shared/scene/model/compileScene.ts',
 runtimeVisibility: '../src/shared/scene/model/runtimeVisibility.ts',
 runtimeBindings: '../src/shared/scene/model/runtimeBindings.ts',
 sceneRotation: '../src/shared/scene/model/sceneRotation.ts',
 sceneMatrix: '../src/shared/scene/model/sceneMatrix.ts',
})
const {buildSceneModel} = sceneModelModule
const {compileScene} = compileSceneModule
const { runtimeVisibilityChain } = runtimeVisibility
const { runtimeBlinkOverride, runtimeColorChain, runtimeFlowOverride, runtimeLevelOverride, runtimeMultiText, runtimeOpacityOverride, runtimeRotationOverride, runtimeText } = runtimeBindings
const { rotationPivot, rotationPivotValid } = sceneRotation
const { composeWorldMatrix, validMatrix } = sceneMatrix

// ---- previous single-pass implementation (verbatim, oracle + baseline) ----

const obj = v => v !== null && typeof v === 'object' && !Array.isArray(v) ? v : {}
const text = v => typeof v === 'string' ? v : ''
const number = (v, fallback=0) => typeof v === 'number' && Number.isFinite(v) && Math.abs(v) <= 1e7 ? v : fallback
const color = (v, fallback) => {const c=text(v);return /^#(?:[a-f\d]{3}|[a-f\d]{4}|[a-f\d]{6}|[a-f\d]{8})$/i.test(c)||['none','transparent','black','white'].includes(c)?c:fallback}

// The server resolves only bindings on the selected object itself, not actions
// or its ancestors. Ambiguous/malformed bindings never create a click target.
function ownPointID(object) {
 if(!Array.isArray(object.bindings)||!object.bindings.length)return ''
 const ids=new Set()
 for(const raw of object.bindings){
  if(!raw||typeof raw!=='object'||Array.isArray(raw)||typeof raw.property!=='string'||!raw.property||typeof raw.op!=='string'||!raw.op||!Array.isArray(raw.pointIds)||!raw.pointIds.length||obj(raw.params)._unsupported===true)return ''
  for(const id of raw.pointIds){if(typeof id!=='string'||!/^[0-9a-f]{32}$/.test(id))return '';ids.add(id)}
 }
 return ids.size===1?[...ids][0]:''
}

// Navigation is only offered for one explicit inert click action. The server
// resolves and rechecks the destination from the unfiltered published scene.
function ownNavigationID(object) {
 if(!Array.isArray(object.actions)||object.actions.length!==1)return ''
 const action=object.actions[0]
 if(!action||typeof action!=='object'||Array.isArray(action)||Object.keys(action).length!==3||action.type!=='navigate'||action.trigger!=='click'||typeof action.targetScreenId!=='string'||!/^[0-9a-f]{32}$/.test(action.targetScreenId))return ''
 return action.targetScreenId
}


// A dblclick action is parsed separately from the single click action: the server
// allows at most one action per trigger, so this never widens the click surface.
function ownDblClickAction(object) {
 if(!Array.isArray(object.actions)||object.actions.length>2)return null
 const candidates=object.actions.filter(a=>a&&typeof a==="object"&&!Array.isArray(a)&&a.trigger==="dblclick")
 if(candidates.length!==1)return null
 const action=candidates[0]
 const keys=Object.keys(action).sort().join(",")
 if(action.type==="navigate"){
  if(keys!=="targetScreenId,trigger,type"||typeof action.targetScreenId!=="string"||!/^[0-9a-f]{32}$/.test(action.targetScreenId))return null
  return {type:"navigate",targetScreenId:action.targetScreenId}
 }
 if(action.type==="back"){
  return keys==="trigger,type"?{type:"back"}:null
 }
 if(action.type==="history"){
  if(keys!=="pointId,trigger,type"||typeof action.pointId!=="string"||!/^[0-9a-f]{32}$/.test(action.pointId))return null
  return {type:"history",pointId:action.pointId}
 }
 return null
}


// A popup action resolves one point through the published action:popup binding.
function ownPopupClick(object) {
 if(!Array.isArray(object.actions)||object.actions.length!==1)return false
 const action=object.actions[0]
 if(!action||typeof action!=="object"||Array.isArray(action))return false
 const keys=Object.keys(action).sort().join(",")
 if(keys!==(action.trigger===undefined?"pointId,type":"pointId,trigger,type"))return false
 if(action.type!=="popup"||(action.trigger!==undefined&&action.trigger!=="click"))return false
 return typeof action.pointId==="string"&&/^[0-9a-f]{32}$/.test(action.pointId)
}

// A history action is the third supported click action; the server exposes its
// point only through the published object bindings, so no point ID is trusted here.
function ownHistoryClick(object) {
 if(!Array.isArray(object.actions)||object.actions.length!==1)return false
 const action=object.actions[0]
 if(!action||typeof action!=='object'||Array.isArray(action))return false
 const keys=Object.keys(action).sort().join(',')
 if(keys!==(action.trigger===undefined?'pointId,type':'pointId,trigger,type'))return false
 if(action.type!=='history'||(action.trigger!==undefined&&action.trigger!=='click'))return false
 return typeof action.pointId==='string'&&/^[0-9a-f]{32}$/.test(action.pointId)
}

// A back action is the only other supported click action. It must be a single
// inert action with no extra fields; the runtime performs history.back().
function ownBackClick(object) {
 if(!Array.isArray(object.actions)||object.actions.length!==1)return false
 const action=object.actions[0]
 if(!action||typeof action!=='object'||Array.isArray(action))return false
 const keys=Object.keys(action).sort().join(',')
 if(keys!==(action.trigger===undefined?'type':'trigger,type'))return false
 return action.type==='back'&&(action.trigger===undefined||action.trigger==='click')
}

// The only input to either renderer is this bounded, non-executable model.
// The static mode never evaluates bindings or actions.
function buildSceneModelReference(value, samples={}, dynamic=true) {
 const scene=obj(value), canvas=obj(scene.canvas), width=number(canvas.width), height=number(canvas.height)
 if(width<=0||height<=0||!Array.isArray(scene.objects))return null
 const layers=Array.isArray(scene.layers)?scene.layers:[], lookup=new Map()
 layers.forEach((value,index)=>{const l=obj(value);lookup.set(text(l.id),{index,visible:l.visible!==false,trusted:l.visible===undefined||typeof l.visible==='boolean'})})
 const all=scene.objects.slice(0,10000).map((value,order)=>({o:obj(value),order})),byID=new Map(all.map(v=>[text(v.o.id),v.o]))
 const warnings=new Set()
 // world collects the parent chain (immediate parent first) and composes it with
 // the shared editor/runtime matrix helper. Root transform applies before its
 // children, so a rotated group moves every descendant exactly like the editor.
 function world(o){
  if(!validMatrix(o.transform)){warnings.add('图元变换无效');return null}
  let p=text(o.parentId),seen=new Set([text(o.id)]);const chain=[o]
  while(p){
   if(seen.has(p)){warnings.add('图元层级无效');return null}
   seen.add(p)
   const parent=byID.get(p)
   if(!parent){warnings.add('图元父级缺失');return null}
   if(!lookup.get(text(parent.layerId))?.visible)return null
   chain.push(parent)
   if(!validMatrix(parent.transform)){warnings.add('图元变换无效');return null}
   p=text(parent.parentId)
   if(seen.size>1000){warnings.add('图元层级过深');return null}
  }
  const matrix=composeWorldMatrix(o.transform,chain.slice(1).map(parent=>parent.transform))
  if(!matrix){warnings.add('图元变换超出范围');return null}
  return {matrix,chain}
 }
 const shapes=[]
 for(const {o,order} of all){
  const type=text(o.type),id=text(o.id),layer=lookup.get(text(o.layerId));if(!id||!layer||!layer.visible||type==='group')continue
  const worldState=world(o);if(!worldState)continue
  const geometry={...obj(o.geometry)},style={...obj(o.style)};let visible=worldState.chain.every(item=>item.visible!==false);const issues=new Set()
  let effectiveOpacity=1, visibilityTrusted=layer.trusted
  for(const item of worldState.chain){
   if((item.visible!==undefined&&typeof item.visible!=='boolean')||!lookup.get(text(item.layerId))?.trusted){issues.add('图元可见性无效');visibilityTrusted=false}
   const opacity=obj(item.style).opacity
   if(opacity===undefined)continue
   if(typeof opacity!=='number'||!Number.isFinite(opacity)){issues.add('图元透明度无效');visibilityTrusted=false;continue}
   if(opacity<0||opacity>1){issues.add('图元透明度无效');visibilityTrusted=false}
   effectiveOpacity*=Math.max(0,Math.min(1,opacity))
  }
  style.opacity=effectiveOpacity
  const pivot=rotationPivot(o.pivot)
  if(o.pivot!==undefined&&!rotationPivotValid(o.pivot))issues.add('图元旋转中心无效')
  if(!['rect','ellipse','text','polyline','image'].includes(type))issues.add('存在未支持的图元')
  if(type==='image'&&!/^[0-9a-f]{64}$/.test(text(geometry.assetHash)))issues.add('图片资源无效')
  let rotationDegrees=0, levelValue=null, blinkValue=false, flowValue=false
  if(dynamic){
   const visibility=runtimeVisibilityChain(worldState.chain,samples),colors=runtimeColorChain(worldState.chain,samples,type,geometry)
   visible=visible&&visibility.visible;visibilityTrusted=visibilityTrusted&&!visibility.issue;Object.assign(style,colors.overrides)
	   const rotation=runtimeRotationOverride(worldState.chain,samples)
   const level=runtimeLevelOverride(worldState.chain,samples)
   const blink=runtimeBlinkOverride(worldState.chain,samples)
   if(blink.blink)blinkValue=true
   const flow=runtimeFlowOverride(worldState.chain,samples)
   if(flow.flow)flowValue=true
   if(level.override!==null){if(type==='rect')levelValue=level.override;else issues.add('图元不支持液位绑定')}
	   if(rotation.override!==null)rotationDegrees=rotation.override
	   const opacity=runtimeOpacityOverride(worldState.chain,samples)
   if(opacity.override!==null)style.opacity=Math.max(0,Math.min(1,effectiveOpacity*opacity.override))
   for(const issue of [visibility.issue,colors.issue,opacity.issue,rotation.issue,level.issue,blink.issue,flow.issue])if(issue)for(const item of issue.split('、'))issues.add(item)
   const bindings=(Array.isArray(o.bindings)?o.bindings:[]).map(obj),textBindings=bindings.filter(b=>b.property==='text'||b.property==='value')
   if(type==='text'&&textBindings.length>1){geometry.text='—';issues.add('存在重复的文本绑定')}
   for(const b of bindings){if(['visible','fill','stroke','blink','flow','level','rotation','opacity'].includes(b.property))continue;if(type==='text'&&(b.property==='text'||b.property==='value')){if(textBindings.length===1){const multi=['sum','min','max'].includes(b.op);const result=multi?runtimeMultiText(b,samples):runtimeText(b,samples);geometry.text=result.text;if(result.issue)issues.add(result.issue)}}else issues.add('存在未支持的绑定')}
   if(Array.isArray(o.actions)&&o.actions.length&&!ownNavigationID(o)&&!ownBackClick(o)&&!ownHistoryClick(o)&&!ownDblClickAction(o)&&!ownPopupClick(o))issues.add('动作未执行')
   for(const parent of worldState.chain.slice(1)){if((Array.isArray(parent.bindings)&&parent.bindings.some(raw=>!['visible','fill','stroke'].includes(text(obj(raw).property))))||(Array.isArray(parent.actions)&&parent.actions.length))issues.add('父级存在未支持的绑定或动作')}
  }else if(worldState.chain.some(item=>(Array.isArray(item.bindings)&&item.bindings.length)||(Array.isArray(item.actions)&&item.actions.length)))issues.add('静态预览不执行绑定或动作')
  for(const issue of issues)warnings.add(issue)
  const pointId=dynamic&&visible&&['rect','ellipse','text','polyline'].includes(type)&&number(style.opacity,1)>0?ownPointID(o):''
  const safeAncestors=worldState.chain.slice(1).every(item=>item.actions===undefined||(Array.isArray(item.actions)&&item.actions.length===0))
  const clickable=dynamic&&visible&&visibilityTrusted&&safeAncestors&&['rect','ellipse','text','polyline','image'].includes(type)&&number(style.opacity,1)>0
 const navigateTarget=clickable?ownNavigationID(o):''
 const backAction=clickable&&ownBackClick(o)
 const historyAction=clickable&&ownHistoryClick(o)
 const popupAction=clickable&&ownPopupClick(o)
 const dblAction=clickable?ownDblClickAction(o):null
  shapes.push({id,type,geometry,style,matrix:worldState.matrix,z:number(o.z),order,layer:layer.index,issue:[...issues].join('、'),visible,pointId,navigateTarget,backAction,historyAction,dblAction,popupAction,rotation:rotationDegrees,pivot,level:levelValue,blink:blinkValue,flow:flowValue})
 }
 shapes.sort((a,b)=>a.layer-b.layer||a.z-b.z||a.order-b.order)
 return {width,height,background:color(canvas.background,'#fff'),shapes,issues:[...warnings],truncated:scene.objects.length>10000}
}


const ITERATIONS = 100
const WARMUP = 10
const RECTS = 3000, TEXTS = 1000, LINES = 800, ELLIPSES = 200
const GROUPS = 100, GROUP_SIZE = 5

const id = n => n.toString(16).padStart(32, '0').slice(-32)
const rect = (n, extra={}) => ({id:id(n), type:'rect', layerId:'main', z:n % 97, transform:[1,0,0,1,(n % 100) * 10, Math.floor(n / 100) * 10], geometry:{width:8,height:6}, style:{fill:'#224466', stroke:'#445566', strokeWidth:1, opacity:1}, bindings:[], actions:[], ...extra})
const textShape = (n, extra={}) => ({id:id(n), type:'text', layerId:'main', z:n % 89, transform:[1,0,0,1,(n % 100) * 10, 320 + Math.floor(n / 100) * 10], geometry:{width:60,height:16,text:'T' + n}, style:{fill:'#111111',fontSize:12}, bindings:[], actions:[], ...extra})
const line = (n, extra={}) => ({id:id(n), type:'polyline', layerId:'main', z:n % 83, transform:[1,0,0,1,(n % 100) * 10, 480 + Math.floor(n / 100) * 10], geometry:{closed:false, width:20, height:10, points:[{x:0,y:0},{x:20,y:10}]}, style:{stroke:'#123456',strokeWidth:1}, bindings:[], actions:[], ...extra})
const ellipse = (n, extra={}) => ({id:id(n), type:'ellipse', layerId:'main', z:n % 79, transform:[1,0,0,1,(n % 20) * 10, 640 + Math.floor(n / 20) * 10], geometry:{width:8,height:8}, style:{fill:'#334455',stroke:'#8899aa'}, bindings:[], actions:[], ...extra})

const fillEnum = n => ({property:'fill', op:'enumColor', pointIds:[id(90000 + n)], params:{trueColor:'#00aa00', falseColor:'#cc0000', unknownColor:'#777777'}, badPolicy:'placeholder'})
const strokeRange = n => ({property:'stroke', op:'rangeColor', pointIds:[id(90000 + n)], params:{ranges:[{min:0,max:20,color:'#ff0000'},{min:20,max:50,color:'#00ff00'}], defaultColor:'#ffffff', unknownColor:'#777777'}, badPolicy:'placeholder'})
const fillCompare = n => ({property:'fill', op:'compare', pointIds:[id(90000 + n)], params:{operator:'>', value:50, trueColor:'#00ff00', falseColor:'#cc0000', unknownColor:'#777777'}, badPolicy:'placeholder'})
const opacityRange = n => ({property:'opacity', op:'mapRange', pointIds:[id(90000 + n)], params:{ranges:[{min:0,max:50,opacity:0.5}], defaultOpacity:0.75, unknownOpacity:0.25}, badPolicy:'placeholder'})
const blinkBool = n => ({property:'blink', op:'bool', pointIds:[id(90000 + n)], params:{}, badPolicy:'placeholder'})
const flowBool = n => ({property:'flow', op:'bool', pointIds:[id(90000 + n)], params:{}, badPolicy:'placeholder'})
const textFormat = n => ({property:'value', op:'formatNumber', pointIds:[id(90000 + n)], params:{decimals:2,suffix:' MPa'}, badPolicy:'placeholder'})
const textEnum = n => ({property:'text', op:'enumText', pointIds:[id(90000 + n)], params:{map:{'0':'停止','1':'运行','2':'故障'}}, badPolicy:'placeholder'})
const rotateRange = n => ({property:'rotation', op:'mapRange', pointIds:[id(90000 + n)], params:{ranges:[{min:0,max:50,degrees:90}], defaultDegrees:-90, unknownDegrees:45}, badPolicy:'placeholder'})
const navigate = n => ({type:'navigate', trigger:'click', targetScreenId:id(80000 + n)})

const objects = []
const groups = []
for (let g = 0; g < GROUPS; g += 1) groups.push({id:'group-' + g, type:'group', layerId:'main', z:g, transform:[0,1,-1,0,g * 10, g * 10], geometry:{}, style:{opacity:0.9}, bindings:[], actions:[]})
for (let n = 0; n < RECTS; n += 1) {
  const bindings = []
  if (n % 5 !== 4) bindings.push(fillEnum(n))
  if (n % 7 === 0) bindings.push(opacityRange(n))
  if (n % 11 === 0) bindings.push(blinkBool(n))
  if (n % 13 === 0) bindings.push(rotateRange(n))
  const actions = n % 17 === 0 ? [navigate(n)] : []
  const parentId = n < GROUPS * GROUP_SIZE ? 'group-' + (n % GROUPS) : undefined
  objects.push(rect(n, {bindings, actions, ...(parentId ? {parentId} : {})}))
}
for (let n = 0; n < TEXTS; n += 1) {
  const bindings = n % 5 !== 4 ? [n % 2 === 0 ? textFormat(n) : textEnum(n)] : []
  objects.push(textShape(RECTS + n, {bindings}))
}
for (let n = 0; n < LINES; n += 1) {
  const bindings = n % 2 === 0 ? [strokeRange(n)] : []
  if (n % 9 === 0) bindings.push(flowBool(n))
  objects.push(line(RECTS + TEXTS + n, {bindings}))
}
for (let n = 0; n < ELLIPSES; n += 1) objects.push(ellipse(RECTS + TEXTS + LINES + n, {bindings: n % 2 === 0 ? [fillCompare(n)] : []}))
objects.unshift(...groups)

function makeScene() {
  const samples = {}
  for (let n = 0; n < 64; n += 1) samples[id(90000 + n)] = {quality: n % 11 === 0 ? 'bad' : 'good', value: n % 3 === 0 ? n % 2 === 0 : n * 2}
  return {canvas:{width:1920, height:1080, background:'#f5f5f5'}, layers:[{id:'main'}], objects}
}

const scene = makeScene()
const samples = (() => { const map = {}; for (let n = 0; n < 64; n += 1) map[id(90000 + n)] = {quality: n % 11 === 0 ? 'bad' : 'good', value: n * 2}; return map })()

function percentile(sorted, p) { return sorted[Math.max(1, Math.ceil((p / 100) * sorted.length)) - 1] }
function measure(run) { const durations = []; for (let i = 0; i < ITERATIONS; i += 1) { const started = performance.now(); run(); durations.push(performance.now() - started) } return durations }
const stats = durations => {
  const sorted = durations.slice().sort((a, b) => a - b)
  const total = durations.reduce((sum, value) => sum + value, 0)
  return {avg:durations.length ? total / durations.length : 0, p50:percentile(sorted, 50), p95:percentile(sorted, 95), min:sorted[0], max:sorted[sorted.length - 1], total}
}

// Equivalence oracle on the benchmark scene (before timing).
assert.deepEqual(buildSceneModel(scene, samples, true), buildSceneModelReference(scene, samples, true), 'cached build differs from the previous implementation')
assert.deepEqual(buildSceneModel(scene, {}, false), buildSceneModelReference(scene, {}, false), 'static build differs from the previous implementation')

// ---------------- old algorithm (no cache) ----------------
for (let i = 0; i < WARMUP; i += 1) buildSceneModelReference(scene, samples, true)
const heapBeforeOld = process.memoryUsage().heapUsed
const oldDurations = measure(() => buildSceneModelReference(scene, samples, true))
const heapAfterOld = process.memoryUsage().heapUsed

// ---------------- new algorithm ----------------
const compileStarted = performance.now()
const compiled = compileScene(scene)
const compileMs = performance.now() - compileStarted
assert.ok(compiled)
// First build pays compilation through the public API; then the cache is hot.
for (let i = 0; i < 1; i += 1) buildSceneModel(scene, samples, true)
for (let i = 0; i < WARMUP; i += 1) buildSceneModel(scene, samples, true)
const heapBeforeNew = process.memoryUsage().heapUsed
const newDurations = measure(() => buildSceneModel(scene, samples, true))
const heapAfterNew = process.memoryUsage().heapUsed

// ---------------- incremental (delta) build: 5000 shapes, 50 points/tick ----------------
// Every binding of the benchmark scene references id(90000 + n) and the rect band
// covers n = 0..2999, so that is the full set of distinct bound points.
const BOUND_POINTS = RECTS
const DELTA_POINTS = 50
const boundPointID = n => id(90000 + n)
function makeRichSamples() {
 const map = {}
 for (let n = 0; n < BOUND_POINTS; n += 1) map[boundPointID(n)] = {quality: n % 11 === 0 ? 'bad' : 'good', value: n % 3 === 0 ? n % 2 === 0 : n * 2}
 return map
}
// Replaces DELTA_POINTS sample value objects per tick (>1% of the bound points),
// mimicking a partial runtime frame: a new sample map with untouched value
// objects shared by reference and the changed IDs collected for the caller.
function tickRichSamples(previous, step) {
 const samples = {...previous}
 const changed = new Set()
 for (let index = 0; index < DELTA_POINTS; index += 1) {
  const n = (step * DELTA_POINTS + index) % BOUND_POINTS
  samples[boundPointID(n)] = {quality: 'good', value: (step * 97 + index) % 200 - 50}
  changed.add(boundPointID(n))
 }
 return {samples, changed}
}
// Like measure(), but the per-tick sample preparation (caller-side work) runs
// before the timer; only the build call is timed.
function measurePrepared(prepare, run) {
 const durations = []
 for (let i = 0; i < ITERATIONS; i += 1) {
  const prepared = prepare(i)
  const started = performance.now()
  run(prepared)
  durations.push(performance.now() - started)
 }
 return durations
}
function countReused(shapes, previous) {
 let reused = 0
 for (let index = 0; index < shapes.length; index += 1) if (shapes[index] === previous.shapes[index]) reused += 1
 return reused
}

let richSamples = makeRichSamples()
const richBaseline = buildSceneModel(scene, richSamples, true)
assert.deepEqual(buildSceneModelReference(scene, richSamples, true), richBaseline, 'rich-sample full build differs from the reference implementation')

// Full build with the rich sample map (same workload as the delta loop).
for (let i = 0; i < WARMUP; i += 1) {
 richSamples = tickRichSamples(richSamples, i).samples
 buildSceneModel(scene, richSamples, true)
}
const fullDurations = measurePrepared(step => tickRichSamples(richSamples, step), prepared => {
 richSamples = prepared.samples
 buildSceneModel(scene, richSamples, true)
})

// Incremental build: one full build establishes the baseline, then every tick
// passes only the changed point IDs.
richSamples = makeRichSamples()
let previousModel = buildSceneModel(scene, richSamples, true)
let deltaReused = 0, deltaRecomputed = 0
const deltaTick = prepared => {
 const next = buildSceneModel(scene, prepared.samples, true, prepared.changed)
 const reused = countReused(next.shapes, previousModel)
 deltaReused += reused
 deltaRecomputed += next.shapes.length - reused
 previousModel = next
 richSamples = prepared.samples
}
for (let i = 0; i < WARMUP; i += 1) deltaTick(tickRichSamples(richSamples, i))
deltaReused = 0
deltaRecomputed = 0
const deltaDurations = measurePrepared(step => tickRichSamples(richSamples, step), deltaTick)

// Equivalence of the final incrementally built model against the single-pass
// reference implementation (the full build is proven equal by the asserts above
// and by web/tests/sceneModelCompile.test.mjs).
const richOracle = buildSceneModelReference(scene, richSamples, true)
assert.deepEqual(previousModel, richOracle, 'incremental build differs from the single-pass reference implementation')

// ---------------- report ----------------
const oldStats = stats(oldDurations), newStats = stats(newDurations)
const speedup = oldStats.avg / newStats.avg
const fullRichStats = stats(fullDurations), deltaStats = stats(deltaDurations)
const richSpeedup = fullRichStats.avg / deltaStats.avg
const reusedAvg = deltaReused / ITERATIONS, recomputedAvg = deltaRecomputed / ITERATIONS
const shapes = buildSceneModel(scene, samples, true).shapes.length
const richShapes = buildSceneModel(scene, richSamples, true).shapes.length
console.log('== mini-scada scene model benchmark (compile cache + incremental delta) ==')
console.log('node             : ' + process.version + ' (' + process.platform + ' ' + process.arch + ')')
console.log('cpu              : ' + ((os.cpus()[0] || {}).model || 'unknown'))
console.log('module           : web/src/shared/scene/model/sceneModel.ts buildSceneModel')
console.log('scene            : ' + shapes + ' shapes (' + RECTS + ' rect/' + TEXTS + ' text/' + LINES + ' polyline/' + ELLIPSES + ' ellipse, ' + GROUPS + ' rotated groups), mixed bindings')
console.log('iterations       : ' + ITERATIONS + ' (warmup ' + WARMUP + ', cache hit for the new build)')
console.log('compile_ms       : ' + compileMs.toFixed(3) + ' (one-time compileScene of the benchmark scene)')
console.log('old_avg_ms       : ' + oldStats.avg.toFixed(3) + '  old_p95_ms: ' + oldStats.p95.toFixed(3) + '  old_min_ms: ' + oldStats.min.toFixed(3))
console.log('new_avg_ms       : ' + newStats.avg.toFixed(3) + '  new_p95_ms: ' + newStats.p95.toFixed(3) + '  new_min_ms: ' + newStats.min.toFixed(3))
console.log('speedup_x        : ' + speedup.toFixed(2) + ' (old avg / new avg)')
console.log('old_alloc_mb     : ' + ((heapAfterOld - heapBeforeOld) / 1048576).toFixed(2) + ' heapUsed delta over ' + ITERATIONS + ' builds')
console.log('new_alloc_mb     : ' + ((heapAfterNew - heapBeforeNew) / 1048576).toFixed(2) + ' heapUsed delta over ' + ITERATIONS + ' builds')
console.log('-- incremental (delta) build, ' + DELTA_POINTS + ' changed points/tick --')
console.log('rich_samples     : ' + BOUND_POINTS + ' bound points, ' + DELTA_POINTS + ' replaced per tick (' + (100 * DELTA_POINTS / BOUND_POINTS).toFixed(1) + '%)')
console.log('fullrich_avg_ms  : ' + fullRichStats.avg.toFixed(3) + '  fullrich_p95_ms: ' + fullRichStats.p95.toFixed(3) + '  fullrich_min_ms: ' + fullRichStats.min.toFixed(3))
console.log('delta_avg_ms     : ' + deltaStats.avg.toFixed(3) + '  delta_p95_ms: ' + deltaStats.p95.toFixed(3) + '  delta_min_ms: ' + deltaStats.min.toFixed(3))
console.log('delta_speedup_x  : ' + richSpeedup.toFixed(2) + ' (rich full avg / delta avg)')
console.log('delta_reused     : ' + reusedAvg.toFixed(1) + ' shapes reused avg, ' + recomputedAvg.toFixed(1) + ' re-evaluated of ' + richShapes + ' (' + (100 * reusedAvg / richShapes).toFixed(1) + '% reused)')
console.log('note             : Node pure-function timing; NOT browser frame rate. heapUsed delta without GC until collects.')
console.log('json             : ' + JSON.stringify({node:process.version, platform:process.platform + ' ' + process.arch, shapes, iterations:ITERATIONS, compileMs:+compileMs.toFixed(3), oldAvgMs:+oldStats.avg.toFixed(3), oldP95Ms:+oldStats.p95.toFixed(3), newAvgMs:+newStats.avg.toFixed(3), newP95Ms:+newStats.p95.toFixed(3), speedup:+speedup.toFixed(2), oldAllocMb:+(heapAfterOld - heapBeforeOld).toFixed(2), newAllocMb:+(heapAfterNew - heapBeforeNew).toFixed(2), boundPoints:BOUND_POINTS, changedPerTick:DELTA_POINTS, fullRichShapes:richShapes, fullRichAvgMs:+fullRichStats.avg.toFixed(3), fullRichP95Ms:+fullRichStats.p95.toFixed(3), deltaAvgMs:+deltaStats.avg.toFixed(3), deltaP95Ms:+deltaStats.p95.toFixed(3), deltaSpeedup:+richSpeedup.toFixed(2), reusedAvg:+reusedAvg.toFixed(1), recomputedAvg:+recomputedAvg.toFixed(1), reusedPct:+(100 * reusedAvg / richShapes).toFixed(1)}))
if (!(shapes === RECTS + TEXTS + LINES + ELLIPSES)) { console.error('benchmark validation failed: unexpected shape count ' + shapes); process.exitCode = 2 }