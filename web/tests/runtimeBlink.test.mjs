import { test } from 'vitest'
import assert from 'node:assert/strict'
import {runtimeBlinkOverride} from '../src/shared/scene/model/runtimeBindings'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {blinkOpacity, drawScene} from '../src/shared/scene/renderer/sceneCanvas'

const POINT='1'.repeat(32)
const binding=(extra={})=>({property:'blink',op:'bool',pointIds:[POINT],params:{},badPolicy:'placeholder',...extra})
const good=value=>({[POINT]:{quality:'good',value}})
const objects=bindings=>[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings}]

test('blink bindings only animate on a reliable true value', () => {
  assert.deepEqual(runtimeBlinkOverride(objects([binding()]),good(true)),{blink:true,issue:''})
  assert.deepEqual(runtimeBlinkOverride(objects([binding()]),good(false)),{blink:false,issue:''})
  for(const sample of [{[POINT]:{quality:'bad',value:true}},{[POINT]:{quality:'stale',value:true}},good(1),good('true')]){
    const result=runtimeBlinkOverride(objects([binding()]),sample)
    assert.equal(result.blink,false)
    assert.notEqual(result.issue,'')
  }
  assert.deepEqual(runtimeBlinkOverride(objects([]),{}),{blink:false,issue:''})
})

test('unsupported or duplicate blink bindings never start an animation', () => {
  for(const invalid of [binding({op:'compare'}),binding({badPolicy:'hold'}),binding({params:{extra:1}}),binding({pointIds:[POINT,'2'.repeat(32)]})]){
    const result=runtimeBlinkOverride(objects([invalid]),good(true))
    assert.equal(result.blink,false);assert.ok(result.issue.length>0)
  }
  const duplicate=runtimeBlinkOverride(objects([binding(),binding()]),good(true))
  assert.equal(duplicate.blink,false);assert.ok(duplicate.issue.includes('重复'))
})

test('ancestor and descendant blink bindings are combined', () => {
  const parent={bindings:[binding({pointIds:['parent']})]},child={bindings:[]}
  assert.equal(runtimeBlinkOverride([child,parent],{parent:{quality:'good',value:true}}).blink,true)
  assert.equal(runtimeBlinkOverride([child,parent],{parent:{quality:'bad',value:true}}).blink,false)
})

test('scene model exposes blink and the canvas returns blink shapes', () => {
  class Shape{constructor(props){this.props=props;this.events={}}setTransform(m){this.matrix=m}add(v){(this.children??=[]).push(v)}on(name,fn){this.events[name]=fn}}
  class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
  const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:10,height:10},style:{opacity:0.8},bindings:[binding()]}]}
  const model=buildSceneModel(scene,good(true),true)
  assert.equal(model.shapes[0].blink,true)
  const target={children:[],add(v){this.children.push(v)}}
  const result=drawScene(target,engine,model,1)
  assert.ok(Array.isArray(result.blinkShapes))
  assert.equal(result.blinkShapes.length,1)
  assert.equal(result.blinkShapes[0].shape,target.children[0])
  assert.equal(result.blinkShapes[0].opacity,0.8)
  const off=buildSceneModel(scene,good(false),true)
  assert.equal(off.shapes[0].blink,false)
  assert.equal(drawScene({children:[],add(){}},engine,off,1).blinkShapes.length,0)
  const bad=buildSceneModel(scene,{[POINT]:{quality:'bad',value:true}},true)
  assert.equal(bad.shapes[0].blink,false)
  assert.ok(bad.issues.some(x=>x.includes('闪烁')||x.includes('质量')))
  assert.equal(buildSceneModel(scene,good(true),false).shapes[0].blink,false)
})

test('blink phase keeps the base opacity when on and dims it when off', () => {
  assert.equal(blinkOpacity(0.8,true),0.8)
  assert.ok(Math.abs(blinkOpacity(0.8,false)-0.16)<1e-9)
  assert.equal(blinkOpacity(0,false),0)
})
