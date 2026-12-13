import { test } from 'vitest'
import assert from 'node:assert/strict'
import {runtimeFlowOverride} from '../src/shared/scene/model/runtimeBindings'
import {compileBooleanAnimation,compileFlowBinding} from '../src/shared/scene/model/motionBinding'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {advanceFlow, drawScene, applySceneModel, applySceneModelChanges, createSceneState} from '../src/shared/scene/renderer/sceneCanvas'

const POINT='1'.repeat(32)
const binding=(extra={})=>({property:'flow',op:'bool',pointIds:[POINT],params:{},badPolicy:'placeholder',...extra})
const good=value=>({[POINT]:{quality:'good',value}})
const objects=bindings=>[{id:'leaf',type:'polyline',layerId:'main',transform:[1,0,0,1,0,0],geometry:{points:[{x:0,y:0},{x:10,y:10}]},style:{},bindings}]

test('flow bindings only animate on a reliable true value', () => {
  assert.deepEqual(runtimeFlowOverride(objects([binding()]),good(true)),{flow:true,issue:''})
  assert.deepEqual(runtimeFlowOverride(objects([binding()]),good(false)),{flow:false,issue:''})
  for(const sample of [{[POINT]:{quality:'bad',value:true}},{[POINT]:{quality:'stale',value:true}},good(1),good('true')]){
    const result=runtimeFlowOverride(objects([binding()]),sample)
    assert.equal(result.flow,false);assert.notEqual(result.issue,'')
  }
  assert.deepEqual(runtimeFlowOverride(objects([]),{}),{flow:false,issue:''})
})

test('unsupported or duplicate flow bindings never start the animation', () => {
  for(const invalid of [binding({op:'compare'}),binding({badPolicy:'hold'}),binding({params:{extra:1}}),binding({pointIds:[POINT,'2'.repeat(32)]})]){
    const result=runtimeFlowOverride(objects([invalid]),good(true))
    assert.equal(result.flow,false);assert.ok(result.issue.length>0)
  }
  const duplicate=runtimeFlowOverride(objects([binding(),binding()]),good(true))
  assert.equal(duplicate.flow,false);assert.ok(duplicate.issue.includes('重复'))
})

test('scene model exposes flow and the canvas returns dashed flow shapes', () => {
  class Shape{constructor(props){this.props=props;this.events={}}setTransform(m){this.matrix=m}add(v){(this.children??=[]).push(v)}on(name,fn){this.events[name]=fn}}
  class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
  const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'polyline',layerId:'main',transform:[1,0,0,1,5,5],geometry:{points:[{x:0,y:0},{x:10,y:10}]},style:{stroke:'#123456'},bindings:[binding()]}]}
  const model=buildSceneModel(scene,good(true),true)
  assert.equal(model.shapes[0].flow,true)
  const target={children:[],add(v){this.children.push(v)}}
  const result=drawScene(target,engine,model,1)
  assert.equal(result.flowShapes.length,1)
  assert.equal(result.flowShapes[0].offset,0)
  assert.deepEqual(target.children[0].props.dashPattern,[8,4])
  assert.equal(target.children[0].props.dashOffset,0)
  assert.equal(result.blinkShapes.length,0)
  const bandTarget={children:[],add(v){this.children.push(v)}}
  const band={...scene,objects:[{...scene.objects[0],style:{pipeBand:true,stroke:'#56aaf7',strokeWidth:10,dashPattern:[20,30]}}]}
  const bandResult=drawScene(bandTarget,engine,buildSceneModel(band,good(true),true),1)
  const strokes=bandTarget.children[0].children
  assert.equal(strokes.length,3)
  assert.equal(strokes[0].props.dashPattern,undefined)
  assert.equal(bandResult.flowShapes[0].shape,strokes[2])
  const off=buildSceneModel(scene,good(false),true)
  assert.equal(off.shapes[0].flow,false)
  const offTarget={children:[],add(v){this.children.push(v)}}
  assert.equal(drawScene(offTarget,engine,off,1).flowShapes.length,0)
  assert.equal(offTarget.children[0].props.dashPattern,undefined)
  const bad=buildSceneModel(scene,{[POINT]:{quality:'bad',value:true}},true)
  assert.equal(bad.shapes[0].flow,false)
  assert.equal(buildSceneModel(scene,good(true),false).shapes[0].flow,false)
})

test('flow offsets advance and wrap within the dash period', () => {
  assert.equal(advanceFlow(0),4)
  assert.equal(advanceFlow(28),0)
  assert.equal(advanceFlow(30),2)
  assert.equal(advanceFlow(5,7,10),2)
  assert.equal(advanceFlow(0,0,10),0)
  assert.equal(advanceFlow(1,-3,10),8)
  assert.equal(advanceFlow(5,4,0),9)
})

test('signed flow uses actual numerical sign, stops on bad values and suppresses inherited legacy boolean motion', () => {
 const signed=binding({op:'signedFlow'})
 const route=objects([signed])
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:route}
 for(const [value,direction] of [[3,1],[-7,-1],[0,undefined],[-0,undefined],['-7',undefined],[NaN,undefined],[Infinity,undefined]]){
  const sample=good(value)
  const runtime=runtimeFlowOverride(route,sample), compiled=buildSceneModel(scene,sample,true,[POINT]).shapes[0]
  assert.equal(runtime.direction,direction)
  assert.equal(runtime.flow,direction!==undefined)
  assert.equal(compiled.flowDirection,direction)
  assert.equal(compiled.flow,runtime.flow)
  if(typeof value!=='number'||!Number.isFinite(value)) assert.ok(runtime.issue)
 }
 const boolPoint='2'.repeat(32)
 const inherited={bindings:[binding({pointIds:[boolPoint]})]}
 const samples={[boolPoint]:{quality:'good',value:true},[POINT]:{quality:'stale',value:-7}}
 assert.equal(runtimeFlowOverride([inherited,...route],samples).flow,false)
 const other={bindings:[signed,binding({op:'signedFlow',pointIds:[boolPoint]})]}
 assert.ok(runtimeFlowOverride([other],samples).issue.includes('重复'))
 const opposing=runtimeFlowOverride([{bindings:[binding({op:'signedFlow',pointIds:[boolPoint]})]},...route],
  {[boolPoint]:{quality:'good',value:2},[POINT]:{quality:'good',value:-7}})
 assert.equal(opposing.flow,false)
 assert.ok(opposing.issue.includes('冲突'))
})

test('direction-only patch retains the same canvas node and phase; stale retires the animation',()=>{
 class Shape { constructor(props){Object.assign(this,props)} setTransform(m){this.matrix=m} on(){} off(){} }
 class Line extends Shape {}
 const engine={Line,PointerEvent:{TAP:'tap'}}
 const target={nodes:[],add(shape){this.nodes.push(shape)},remove(shape){this.nodes=this.nodes.filter(item=>item!==shape)}}
 const route=objects([binding({op:'signedFlow'})])
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:route}
 const firstModel=buildSceneModel(scene,good(7))
 const state=createSceneState()
 const first=applySceneModel(target,engine,firstModel,1,undefined,{},state).flowShapes[0]
 const retained=first.shape
 first.offset=8
 assert.equal(first.direction,1)
 const reverseModel=buildSceneModel(scene,good(-7),true,[POINT])
 const reverse=applySceneModelChanges(target,engine,reverseModel,1,undefined,{},state,['leaf']).flowShapes[0]
 assert.equal(reverse,first)
 assert.equal(reverse.shape,retained)
 assert.equal(reverse.offset,8)
 assert.equal(reverse.direction,-1)
 assert.equal(target.nodes.length,1)
 const staleModel=buildSceneModel(scene,{[POINT]:{value:-7,quality:'stale'}},true,[POINT])
 assert.equal(applySceneModelChanges(target,engine,staleModel,1,undefined,{},state,['leaf']).flowShapes.length,0)
 assert.equal(retained.dashOffset,0)
 assert.equal(target.nodes[0],retained)
})

test('shared motion parser distinguishes unsupported boolean rules and opaque signed flow',()=>{
 const boolean=binding()
 assert.deepEqual(compileBooleanAnimation(boolean),{kind:'eval',id:POINT})
 assert.deepEqual(compileBooleanAnimation(binding({params:{inverse:true}})),{kind:'invalid'})
 assert.deepEqual(compileFlowBinding(binding({op:'signedFlow'})),{kind:'signed-flow',id:POINT})
 const opaque=binding({op:'signedFlow',badPolicy:'lastGood'})
 assert.deepEqual(compileFlowBinding(opaque),{kind:'invalid-signed-flow'})
 const inherited={bindings:[binding({pointIds:['parent']})]}
 const all={...good(5),parent:{quality:'good',value:true}}
 const result=runtimeFlowOverride([objects([opaque])[0],inherited],all)
 assert.equal(result.flow,false)
 assert.equal(result.direction,undefined)
 assert.match(result.issue,/未支持/)
})
