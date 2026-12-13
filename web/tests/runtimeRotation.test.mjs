import { test } from 'vitest'
import assert from 'node:assert/strict'
import {runtimeRotationOverride} from '../src/shared/scene/model/runtimeBindings'
import {runtimeLevelOverride,runtimeOpacityOverride} from '../src/shared/scene/model/runtimeBindings'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {drawScene} from '../src/shared/scene/renderer/sceneCanvas'

const POINT='1'.repeat(32)
const params=(extra={})=>({ranges:[{min:0,max:50,degrees:90},{min:50,max:100,degrees:180}],defaultDegrees:0,unknownDegrees:-90,...extra})
const binding=(extra={})=>({property:'rotation',op:'mapRange',pointIds:[POINT],params:params(),badPolicy:'placeholder',...extra})
const good=value=>({[POINT]:{quality:'good',value}})
const objects=bindings=>[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings}]

test('rotation mapRange resolves bounded degrees and explicit unknown angle', () => {
  assert.equal(runtimeRotationOverride(objects([binding()]),good(25)).override,90)
  assert.equal(runtimeRotationOverride(objects([binding()]),good(50)).override,180)
  assert.equal(runtimeRotationOverride(objects([binding()]),good(1000)).override,0)
  assert.equal(runtimeRotationOverride(objects([binding()]),{[POINT]:{quality:'bad',value:25}}).override,-90)
  assert.equal(runtimeRotationOverride(objects([binding()]),good(Infinity)).override,-90)
  assert.deepEqual(runtimeRotationOverride(objects([]),{}),{override:null,issue:''})
})

test('unsupported or duplicate rotation bindings never produce a normal angle', () => {
  const bad=runtimeRotationOverride(objects([binding({params:{...params(),ranges:[{min:0,max:50,degrees:4000}]}})]),good(25))
  assert.equal(bad.override,null);assert.ok(bad.issue.length>0)
  const cases=[
    [binding({op:'compare'}),{...params(),operator:'>'}]
    ,[binding({badPolicy:'hold'}),null]
    ,[binding({params:{...params(),ranges:[]}}),null]
    ,[binding({params:{...params(),defaultDegrees:4000}}),null]
    ,[binding({params:{...params(),unknownDegrees:0}}),null]
    ,[binding({pointIds:[POINT,'2'.repeat(32)]}),null]
    ,[binding(),binding()]
  ]
  for(const entry of cases){const result=runtimeRotationOverride(objects(Array.isArray(entry)?[entry[0],entry[1]].filter(Boolean):[entry[0]]),good(25));assert.equal(result.override,null);assert.ok(result.issue.length>0)}
})

test('scene model publishes rotation degrees and keeps faults visible', () => {
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,100,50],geometry:{width:10,height:10},style:{},bindings:[binding()]}]}
  assert.equal(buildSceneModel(scene,good(25),true).shapes[0].rotation,90)
  assert.equal(buildSceneModel(scene,{[POINT]:{quality:'bad',value:25}},true).shapes[0].rotation,-90)
  assert.equal(buildSceneModel(scene,good(25),false).shapes[0].rotation,0)
})

test('canvas rotates a shape about its geometry centre', () => {
  class Shape{constructor(props){this.props=props;this.events={}}setTransform(m){this.matrix=m}add(v){(this.children??=[]).push(v)}on(name,fn){this.events[name]=fn}}
  class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
  const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,100,50],geometry:{width:10,height:10},style:{},bindings:[binding()]}]}
  const draw=(value,scale=1)=>{const model=buildSceneModel(scene,good(value),true);const target={children:[],add(v){this.children.push(v)}};drawScene(target,engine,model,scale);return target.children[0].matrix}
  const approx=(actual,expected)=>{for(const key of ['a','b','c','d','e','f'])assert.ok(Math.abs(actual[key]-expected[key])<1e-9, key+': '+actual[key]+' vs '+expected[key])}
  approx(draw(25),{a:0,b:1,c:-1,d:0,e:110,f:50})
  approx(draw(50),{a:-1,b:0,c:0,d:-1,e:110,f:60})
  approx(draw(25,0.5),{a:0,b:0.5,c:-0.5,d:0,e:55,f:25})
  // No rotation leaves the authored matrix untouched.
  approx(draw(1000),{a:1,b:0,c:0,d:1,e:100,f:50})
})

test('scene model carries the rotation pivot and warns on invalid anchors', () => {
  const object = {id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,100,50],geometry:{width:10,height:10},style:{},bindings:[]}
  const scene = {canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{...object,pivot:[0,0]}]}
  assert.deepEqual(buildSceneModel(scene,{},true).shapes[0].pivot,[0,0])
  const fallback = buildSceneModel({...scene,objects:[{...object,pivot:[2,0]}]},{},true)
  assert.deepEqual(fallback.shapes[0].pivot,[0.5,0.5])
  assert.ok(fallback.issues.includes('图元旋转中心无效'))
})


test('all direct numeric paths keep authoritative unknown and duplicate diagnostics',()=>{
  const props=[
    ['rotation','degrees','defaultDegrees','unknownDegrees',90,15,runtimeRotationOverride],
    ['opacity','opacity','defaultOpacity','unknownOpacity',.7,.2,runtimeOpacityOverride],
    ['level','level','defaultLevel','unknownLevel',.8,.25,runtimeLevelOverride],
  ]
  const id='n', parent='p'
  for(const [property,field,fallback,unknown,active,unknownValue,resolve] of props){
    const raw={property,op:'mapRange',pointIds:[id],params:{ranges:[{min:0,max:10,[field]:active}],[fallback]:0,[unknown]:unknownValue}}
    const captured=[{bindings:[raw]},{bindings:[{...raw,pointIds:[parent]}]}]
    const good={quality:'good',value:5}
    assert.deepEqual(resolve(captured,{[id]:good,[parent]:good}),{override:active,issue:''})
    const withBad=resolve(captured,{[id]:good,[parent]:{quality:'stale',value:5}})
    assert.equal(withBad.override,unknownValue)
    assert.match(withBad.issue,/质量不可靠/)
    const duplicate=resolve([{bindings:[raw,raw]},captured[1]],{[id]:good,[parent]:good})
    assert.equal(duplicate.override,active)
    assert.match(duplicate.issue,/重复/)
  }
})
