import { test } from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel, compiledScene} from '../src/shared/scene/model/sceneModel'
import {compileScene} from '../src/shared/scene/model/compileScene'
import { runtimeVisibilityChain } from '../src/shared/scene/model/runtimeVisibility'
import { runtimeBlinkOverride, runtimeColorChain, runtimeFlowOverride, runtimeLevelOverride, runtimeMultiText, runtimeOpacityOverride, runtimeRotationOverride, runtimeText } from '../src/shared/scene/model/runtimeBindings'
import { rotationPivot, rotationPivotValid } from '../src/shared/scene/model/sceneRotation'
import { composeWorldMatrix, validMatrix } from '../src/shared/scene/model/sceneMatrix'

// Reference implementation: verbatim copy of the previous single-pass
// sceneModel.ts buildSceneModel (git HEAD ad49e82). The equivalence tests below
// deepEqual the new cached build against this implementation; the benchmark
// script carries the same copy. Keep both copies in sync with each other and do
// not "fix" them: they are the behavioural oracle.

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

// ---------------------------------------------------------------------------
// Equivalence oracle: new cached build vs the previous single-pass algorithm.
// ---------------------------------------------------------------------------
const HEX = char => char.repeat(32)
const good = value => ({quality:'good', value})
const POINT = HEX('a'), OTHER = HEX('b'), PARENT = HEX('c')

function compare(scene, samples, dynamic, label) {
  const expected = buildSceneModelReference(scene, samples, dynamic)
  const actual = buildSceneModel(scene, samples, dynamic)
  assert.deepEqual(actual, expected, label || 'new build must equal reference build')
  return actual
}

// Typical scenes taken from the existing runtime* / sceneCanvas tests.
function typicalScenes() {
  const layer = {id:'main'}
  const group = (id, extra={}) => ({id, type:'group', layerId:'main', transform:[1,0,0,1,0,0], geometry:{}, style:{}, bindings:[], actions:[], ...extra})
  const rect = (id, extra={}) => ({id, type:'rect', layerId:'main', transform:[1,0,0,1,10,20], geometry:{width:10,height:20}, style:{fill:'#222222', stroke:'#000000'}, bindings:[], actions:[], ...extra})
  const color = {property:'fill', op:'enumColor', pointIds:[POINT], params:{trueColor:'#12aBcD', falseColor:'#123456'}, badPolicy:'placeholder'}
  const color3 = {...color, params:{trueColor:'#00aa00', falseColor:'#cc0000', unknownColor:'#777777'}}
  const range = {property:'fill', op:'rangeColor', pointIds:[POINT], params:{ranges:[{min:0,max:20,color:'#ff0000'},{min:10,max:30,color:'#00ff00'}], defaultColor:'#ffffff', unknownColor:'#777777'}, badPolicy:'placeholder'}
  const compare = {property:'fill', op:'compare', pointIds:[POINT], params:{operator:'>', value:50, trueColor:'#00ff00', falseColor:'#cc0000', unknownColor:'#777777'}, badPolicy:'placeholder'}
  const visibility = {property:'visible', op:'bool', pointIds:[POINT], params:{}, badPolicy:'placeholder'}
  const visibleCompare = {...visibility, op:'compare', params:{operator:'>=', value:50}}
  const visibleAll = {property:'visible', op:'all', pointIds:[POINT, OTHER], params:{}}
  const visibleAny = {...visibleAll, op:'any'}
  const blink = {property:'blink', op:'bool', pointIds:[POINT], params:{}}
  const flow = {property:'flow', op:'bool', pointIds:[POINT], params:{}}
  const level = {property:'level', op:'mapRange', pointIds:[POINT], params:{ranges:[{min:0,max:50,level:0.25}], defaultLevel:0.5, unknownLevel:0.75}}
  const rotation = {property:'rotation', op:'mapRange', pointIds:[POINT], params:{ranges:[{min:0,max:50,degrees:90}], defaultDegrees:-90, unknownDegrees:45}}
  const opacity = {property:'opacity', op:'mapRange', pointIds:[POINT], params:{ranges:[{min:0,max:50,opacity:0.5}], defaultOpacity:0.75, unknownOpacity:0.25}}
  const text = {property:'text', op:'identity', pointIds:[POINT], params:{}}
  const format = {property:'value', op:'formatNumber', pointIds:[POINT], params:{decimals:2, suffix:' MPa'}}
  const enumText = {property:'text', op:'enumText', pointIds:[POINT], params:{map:{'0':'停止','1':'运行'}}}
  const compareText = {property:'text', op:'compare', pointIds:[POINT], params:{operator:'>', value:50, trueText:'超限', falseText:'正常', unknownText:'未知'}}
  const multi = {property:'text', op:'sum', pointIds:[POINT, OTHER, HEX('d')], params:{decimals:1}}
  const navigate = id => ({type:'navigate', trigger:'click', targetScreenId:HEX(id)})
  const scenes = [
    ['minimal static', {canvas:{width:100,height:80}, layers:[layer], objects:[rect('r1')]}, {}, false],
    ['minimal dynamic', {canvas:{width:100,height:80}, layers:[layer], objects:[rect('r1')]}, {}, true],
    ['color inherit from group', {canvas:{width:100,height:100}, layers:[layer], objects:[group('g', {bindings:[color]}), rect('r', {parentId:'g'})]}, {[POINT]:good(true)}, true],
    ['color bad quality', {canvas:{width:100,height:100}, layers:[layer], objects:[group('g', {bindings:[color]}), rect('r', {parentId:'g'})]}, {[POINT]:{quality:'bad',value:true}}, true],
    ['three color unknown', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[color3]})]}, {}, true],
    ['range color', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[range]})]}, {[POINT]:good(15)}, true],
    ['compare color', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[compare]})]}, {[POINT]:good(60)}, true],
    ['color unsupported type', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {type:'custom-widget', bindings:[color]})]}, {[POINT]:good(true)}, true],
    ['duplicate colors', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[color, color]})]}, {[POINT]:good(true)}, true],
    ['visibility bool', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[visibility]})]}, {[POINT]:good(false)}, true],
    ['visibility compare', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[visibleCompare]})]}, {[POINT]:good(50)}, true],
    ['visibility all/any', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[visibleAll]}), rect('r2', {bindings:[visibleAny]})]}, {[POINT]:good(true), [OTHER]:good(false)}, true],
    ['visibility missing sample', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[visibility]})]}, {}, true],
    ['blink and flow', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[blink, flow]})]}, {[POINT]:good(true)}, true],
    ['level rect', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[level]})]}, {[POINT]:good(10)}, true],
    ['level ellipse unsupported', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {type:'ellipse', bindings:[level]})]}, {[POINT]:good(10)}, true],
    ['rotation and opacity', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[rotation, opacity]})]}, {[POINT]:good(10)}, true],
    ['text identity', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('t', {type:'text', geometry:{text:'原始'}, bindings:[text]})]}, {[POINT]:good(true)}, true],
    ['text format', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('t', {type:'text', geometry:{text:'原始'}, bindings:[format]})]}, {[POINT]:good(12.345)}, true],
    ['text enum', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('t', {type:'text', geometry:{text:'原始'}, bindings:[enumText]})]}, {[POINT]:good(1)}, true],
    ['text compare', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('t', {type:'text', geometry:{text:'原始'}, bindings:[compareText]})]}, {[POINT]:good(60)}, true],
    ['text multi', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('t', {type:'text', geometry:{text:'原始'}, bindings:[multi]})]}, {[POINT]:good(1),[OTHER]:good(2),[HEX('d')]:good(3.5)}, true],
    ['duplicate text', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('t', {type:'text', geometry:{text:'原始'}, bindings:[text, enumText]})]}, {[POINT]:good(1)}, true],
    ['unsupported text binding', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[{...text, params:{_unsupported:true}}]})]}, {[POINT]:good(1)}, true],
    ['navigation', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[color], actions:[navigate('e')]})]}, {[POINT]:good(true)}, true],
    ['back action', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {actions:[{type:'back',trigger:'click'}]})]}, {}, true],
    ['history action', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {actions:[{type:'history',trigger:'click',pointId:POINT}]})]}, {}, true],
    ['popup action', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {actions:[{type:'popup',trigger:'click',pointId:POINT}]})]}, {}, true],
    ['dblclick action', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {actions:[navigate('e'), {type:'back',trigger:'dblclick'}]})]}, {}, true],
    ['unsupported action', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {actions:[{type:'unknown'}]})]}, {}, true],
    ['parent unsupported binding', {canvas:{width:100,height:100}, layers:[layer], objects:[group('g', {bindings:[{property:'bogus', op:'identity', pointIds:[POINT], params:{}}]}), rect('r', {parentId:'g'})]}, {[POINT]:good(1)}, true],
    ['parent unsupported action', {canvas:{width:100,height:100}, layers:[layer], objects:[group('g', {actions:[{type:'back',trigger:'click'}]}), rect('r', {parentId:'g'})]}, {}, true],
    ['duplicate binding arrays', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {bindings:[visibility, visibility]})]}, {[POINT]:good(true)}, true],
    ['invalid transform', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {transform:null})]}, {}, true],
    ['matrix overflow', {canvas:{width:100,height:100}, layers:[layer], objects:[group('g', {transform:[1e7,0,0,1e7,1e7,1e7]}), rect('r', {parentId:'g'})]}, {}, true],
    ['missing parent', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {parentId:'nope'})]}, {}, false],
    ['parent cycle', {canvas:{width:100,height:100}, layers:[layer], objects:[group('a', {parentId:'b'}), group('b', {parentId:'a'})]}, {}, true],
    ['nested rotation chain', {canvas:{width:100,height:100}, layers:[layer], objects:[
      {id:'root', type:'group', layerId:'main', z:0, transform:[0,1,-1,0,0,0], geometry:{}, style:{}, bindings:[], actions:[]},
      {id:'child', type:'group', layerId:'main', z:1, parentId:'root', transform:[1,0,0,1,100,0], geometry:{}, style:{}, bindings:[], actions:[]},
      rect('leaf', {parentId:'child', transform:[1,0,0,1,0,0]})]}, {}, false],
    ['hidden layer and untrusted layer', {canvas:{width:100,height:100}, layers:[{id:'main'}, {id:'hidden', visible:false}, {id:'untrusted', visible:'yes'}], objects:[
      rect('a'), rect('b', {layerId:'hidden'}), rect('c', {layerId:'untrusted'}), group('g', {layerId:'untrusted'}), rect('d', {parentId:'g'})]}, {}, true],
    ['opacity chain', {canvas:{width:100,height:100}, layers:[layer], objects:[group('g1', {style:{opacity:0.5}}), group('g2', {parentId:'g1', style:{opacity:0.5}}), rect('leaf', {parentId:'g2', style:{opacity:0.5}, bindings:[{property:'text',op:'identity',pointIds:[POINT],params:{}}]})]}, {[POINT]:good(true)}, true],
    ['invalid opacity and pivot', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {style:{opacity:'half'}, pivot:[2,0], bindings:[opacity]})]}, {[POINT]:good(10)}, true],
    ['image ok and invalid', {canvas:{width:100,height:100}, layers:[layer], objects:[
      {id:'img1', type:'image', layerId:'main', transform:[1,0,0,1,0,0], geometry:{width:10,height:10,assetHash:'a'.repeat(64)}, style:{}, bindings:[], actions:[]},
      {id:'img2', type:'image', layerId:'main', transform:[1,0,0,1,0,0], geometry:{width:10,height:10,assetHash:'bad'}, style:{}, bindings:[], actions:[]}]}, {}, false],
    ['unknown type', {canvas:{width:100,height:100}, layers:[layer], objects:[rect('r', {type:'custom-widget'})]}, {}, true],
    ['pointer capabilities', {canvas:{width:100,height:100}, layers:[layer], objects:[
      rect('direct', {bindings:[color, {...color, property:'stroke'}]}),
      rect('ambiguous', {bindings:[color, {...color, pointIds:[OTHER]}]}),
      rect('unsupported', {bindings:[{...color, params:{_unsupported:true}}]}),
      rect('dup fill', {bindings:[color, color]})]}, {[POINT]:good(true), [OTHER]:good(true)}, true],
  ]
  return scenes
}

test('new buildSceneModel output equals the previous single-pass algorithm on typical scenes', () => {
  for (const [name, scene, samples, dynamic] of typicalScenes()) compare(scene, samples, dynamic, name)
})

// Deterministic pseudo random generator so failures are reproducible.
function rng(seed) {
  let state = seed >>> 0
  return () => { state = (state * 1664525 + 1013904223) >>> 0; return state / 4294967296 }
}
const pick = (random, list) => list[Math.floor(random() * list.length)]
const maybe = (random, probability) => random() < probability

function randomBinding(random) {
  const id = () => pick(random, [POINT, OTHER, PARENT, '', 'not-hex'])
  const property = pick(random, ['visible','fill','stroke','blink','flow','level','rotation','opacity','text','value','bogus'])
  const op = pick(random, ['bool','identity','enumColor','rangeColor','compare','mapRange','sum','min','max','unknown'])
  const binding = {property, op, pointIds: pick(random, [[id()], [id()], [id(), id()], [], undefined]), params: pick(random, [undefined, {}, {_unsupported:true}])}
  if (maybe(random, 0.7)) binding.badPolicy = pick(random, [undefined, 'placeholder', 'lastGood'])
  return binding
}

function randomObject(random, index) {
  const object = {
    id: maybe(random, 0.1) ? '' : 'obj-' + index,
    type: pick(random, ['rect','ellipse','text','polyline','image','group','custom-widget', undefined]),
    layerId: pick(random, ['main','base','hidden','missing']),
    transform: pick(random, [[1,0,0,1,index,index], [0,1,-1,0,0,0], null, [1,0,0,1,1e8,0], 'bad']),
    z: pick(random, [0, 1, -1, 2.5, 'x', undefined]),
  }
  if (maybe(random, 0.6)) object.parentId = maybe(random, 0.2) ? 'obj-' + Math.floor(random() * index) : pick(random, ['missing-parent', ''])
  if (maybe(random, 0.7)) object.geometry = pick(random, [{width:10,height:20}, {width:5,height:5,text:'t'}, {closed:true,points:[{x:0,y:0}]}, {assetHash:'a'.repeat(64)}, null, []])
  if (maybe(random, 0.7)) object.style = pick(random, [{fill:'#123456', opacity:1}, {opacity:0.5}, {opacity:'bad'}, {fill:'#fff'}, null])
  if (maybe(random, 0.7)) object.bindings = Array.from({length:Math.floor(random() * 4)}, () => randomBinding(random))
  if (maybe(random, 0.4)) object.actions = pick(random, [[{type:'navigate',trigger:'click',targetScreenId:'a'.repeat(32)}], [{type:'back',trigger:'click'}], [{type:'history',trigger:'click',pointId:'b'.repeat(32)}], [{type:'popup',trigger:'click',pointId:'c'.repeat(32)}], [{type:'unknown'}], [], undefined])
  if (maybe(random, 0.1)) object.visible = pick(random, [true, false, 'no', 0])
  if (maybe(random, 0.1)) object.pivot = pick(random, [[0,0], [0.5,0.5], [1.5,0], 'bad'])
  return object
}

function randomScene(random) {
  const scene = {
    canvas: pick(random, [{width:100,height:80}, {width:0,height:10}, {width:10,height:10}, null]),
    layers: pick(random, [[{id:'main'}], [{id:'main'}, {id:'base',visible:false}], [{id:'main'},{id:'main',visible:'yes'}], [], undefined]),
    objects: Array.from({length:Math.floor(random() * 12)}, (_, index) => randomObject(random, index)),
  }
  if (maybe(random, 0.05)) scene.objects = undefined
  return scene
}

function randomSamples(random) {
  const samples = {}
  for (const id of [POINT, OTHER, PARENT]) {
    if (!maybe(random, 0.7)) continue
    samples[id] = {quality: pick(random, ['good','good','bad','stale']), value: pick(random, [true, false, 0, 25, 60, -1, 'str', NaN, Infinity])}
  }
  return samples
}

test('elaboration equivalence on randomized/boundary scenes', () => {
  const random = rng(20251210)
  for (let index = 0; index < 400; index += 1) {
    const scene = randomScene(random), samples = randomSamples(random)
    for (const dynamic of [true, false]) {
      const expected = buildSceneModelReference(scene, samples, dynamic)
      const actual = buildSceneModel(scene, samples, dynamic)
      assert.deepEqual(actual, expected, 'random scene #' + index + ' dynamic=' + dynamic)
    }
  }
})

test('truncation keeps the first 10000 objects and the historical warning order', () => {
  const objects = []
  for (let index = 0; index < 10001; index += 1) {
    objects.push({id:'r' + index, type:'rect', layerId:'main', transform:[1,0,0,1,index,0], geometry:{width:1,height:1}, style:{}, bindings:index % 1000 === 0 ? [{property:'fill', op:'enumColor', pointIds:['not-hex'], params:{}}] : []})
  }
  objects.push({id:'invalid', type:'rect', layerId:'main', transform:null, geometry:{}, style:{}})
  const scene = {canvas:{width:10,height:10}, layers:[{id:'main'}], objects}
  const expected = buildSceneModelReference(scene, {}, true)
  const actual = buildSceneModel(scene, {}, true)
  assert.deepEqual(actual, expected)
  assert.equal(actual.shapes.length, 10000)
  assert.equal(actual.truncated, true)
})

// ---------------------------------------------------------------------------
// Compilation cache behaviour
// ---------------------------------------------------------------------------
test('the compiled scene is cached per scene object and reused across builds', () => {
  const scene = {canvas:{width:100,height:100}, layers:[{id:'main'}], objects:[
    {id:'g', type:'group', layerId:'main', transform:[1,0,0,1,0,0], geometry:{}, style:{opacity:0.5}, bindings:[], actions:[]},
    {id:'r', type:'rect', layerId:'main', parentId:'g', transform:[1,0,0,1,10,20], geometry:{width:10,height:20}, style:{fill:'#224466'}, bindings:[{property:'fill', op:'enumColor', pointIds:[POINT], params:{trueColor:'#00ff00', falseColor:'#ff0000'}}], actions:[]},
  ]}
  const first = buildSceneModel(scene, {[POINT]:good(true)}, true)
  const compiled = compiledScene(scene)
  assert.ok(compiled, 'compiled scene is cached after a successful build')
  assert.equal(compiledScene(scene), compiled, 'the same compiled object is returned for the same scene')
  const second = buildSceneModel(scene, {[POINT]:good(false)}, true)
  assert.equal(compiledScene(scene), compiled, 'a second build reuses the cached compilation (no recompile)')
  // Compiled data is reused: matrices/pivot arrays are shared across builds.
  assert.equal(first.shapes[0].pivot, second.shapes[0].pivot)
  assert.equal(first.shapes[0].matrix, second.shapes[0].matrix)
  // Sample changes only change binding outputs; shape objects are fresh.
  assert.notEqual(first.shapes[0], second.shapes[0])
  assert.equal(first.shapes[0].style.fill, '#00ff00')
  assert.equal(second.shapes[0].style.fill, '#ff0000')
  assert.equal(first.shapes[0].visible, second.shapes[0].visible)
  assert.deepEqual(first.shapes[0].geometry, second.shapes[0].geometry)
})

test('structural edits invalidate the compiled cache and still match the reference', () => {
  const scene = {canvas:{width:100,height:100}, layers:[{id:'main'}], objects:[
    {id:'g', type:'group', layerId:'main', transform:[1,0,0,1,0,0], geometry:{}, style:{}, bindings:[{property:'fill', op:'enumColor', pointIds:[POINT], params:{trueColor:'#00ff00', falseColor:'#ff0000'}}], actions:[]},
    {id:'r', type:'rect', layerId:'main', parentId:'g', transform:[1,0,0,1,0,0], geometry:{width:10,height:10}, style:{fill:'#222222'}, bindings:[], actions:[]},
  ]}
  compare(scene, {[POINT]:good(true)}, true, 'baseline')
  assert.ok(compiledScene(scene))
  // Replacing one binding element in place (as an existing regression test does).
  scene.objects[0].bindings[0] = {property:'fill', op:'enumColor', pointIds:[POINT], params:{_unsupported:true}}
  assert.deepEqual(buildSceneModel(scene, {[POINT]:good(true)}, true), buildSceneModelReference(scene, {[POINT]:good(true)}, true), 'binding replacement is observed')
  // Replacing the whole objects array.
  scene.objects = [{id:'t', type:'text', layerId:'main', transform:[1,0,0,1,0,0], geometry:{text:'原始文字'}, style:{fill:'#222222'}, bindings:[{property:'text', op:'identity', pointIds:[POINT], params:{_unsupported:true}}], actions:[]}]
  assert.deepEqual(buildSceneModel(scene, {[POINT]:good(true)}, true), buildSceneModelReference(scene, {[POINT]:good(true)}, true), 'objects replacement is observed')
  // In-place ancestor opacity edit (as an existing regression test does).
  const opacityScene = {canvas:{width:100,height:100}, layers:[{id:'main'}], objects:[
    {id:'g1', type:'group', layerId:'main', transform:[1,0,0,1,0,0], geometry:{}, style:{opacity:0.5}, bindings:[], actions:[]},
    {id:'g2', type:'group', layerId:'main', parentId:'g1', transform:[1,0,0,1,0,0], geometry:{}, style:{opacity:0.5}, bindings:[], actions:[]},
    {id:'leaf', type:'rect', layerId:'main', parentId:'g2', transform:[1,0,0,1,0,0], geometry:{width:10,height:10}, style:{opacity:0.5}, bindings:[], actions:[]},
  ]}
  assert.equal(buildSceneModel(opacityScene, {}, true).shapes[0].style.opacity, 0.125)
  opacityScene.objects[0].style.opacity = 0
  assert.deepEqual(buildSceneModel(opacityScene, {}, true), buildSceneModelReference(opacityScene, {}, true), 'in-place opacity edit is observed')
  assert.equal(buildSceneModel(opacityScene, {}, true).shapes[0].style.opacity, 0)
})

test('compileScene is a pure reusable description and returns null for invalid documents', () => {
  const scene = {canvas:{width:10,height:10}, layers:[{id:'main'}], objects:[{id:'r', type:'rect', layerId:'main', transform:[1,0,0,1,0,0], geometry:{width:1,height:1}, style:{}, bindings:[], actions:[]}]}
  const compiled = compileScene(scene)
  assert.ok(compiled)
  assert.equal(compiled.width, 10)
  assert.equal(compiled.height, 10)
  assert.equal(compiled.background, '#fff')
  assert.equal(compiled.truncated, false)
  assert.equal(compiled.includedCount, 1)
  assert.equal(compiled.entries.length, 1)
  assert.equal(compiled.entries[0].matrix.length, 6)
  assert.equal(compiled.entries[0].id, 'r')
  assert.equal(compileScene(null), null)
  assert.equal(compileScene({}), null)
  assert.equal(compileScene({canvas:{width:0,height:10}, objects:[]}), null)
  assert.equal(buildSceneModel(null), null)
  assert.equal(buildSceneModel({canvas:{width:10,height:10}}), null)
})

test('compiled multi-point visibility keeps its original point IDs after in-place input edits',()=>{
  const pointIds=['a','b']
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[
    {id:'node',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:20,height:15},
      bindings:[{property:'visible',op:'all',pointIds,params:{},badPolicy:'placeholder'}]},
  ]}
  const samples={a:{quality:'good',value:true},b:{quality:'good',value:false},c:{quality:'good',value:true}}
  const first=buildSceneModel(scene,samples,true)
  assert.equal(first.shapes[0].visible,false)
  assert.equal(Object.isFrozen(pointIds),false)
  pointIds[1]='c'
  // A new scene publishes the edited binding. A compiled snapshot does not
  // silently adopt in-place mutations to the draft's array.
  const second=buildSceneModel(scene,samples,true)
  assert.equal(second.shapes[0].visible,false)
  const third=buildSceneModel({...scene,objects:[...scene.objects]},samples,true)
  assert.equal(third.shapes[0].visible,true)
})
