import { test } from 'vitest'
import assert from 'node:assert/strict'
import {runtimeLevelOverride} from '../src/shared/scene/model/runtimeBindings'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {drawScene} from '../src/shared/scene/renderer/sceneCanvas'

const POINT='1'.repeat(32)
const params=(extra={})=>({ranges:[{min:0,max:50,level:0.25},{min:50,max:100,level:0.75}],defaultLevel:0,unknownLevel:0.5,...extra})
const binding=(extra={})=>({property:'level',op:'mapRange',pointIds:[POINT],params:params(),badPolicy:'placeholder',...extra})
const good=value=>({[POINT]:{quality:'good',value}})
const objects=bindings=>[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings}]

test('level mapRange resolves bounded fill ratios and explicit unknown level', () => {
  assert.equal(runtimeLevelOverride(objects([binding()]),good(25)).override,0.25)
  assert.equal(runtimeLevelOverride(objects([binding()]),good(50)).override,0.75)
  assert.equal(runtimeLevelOverride(objects([binding()]),good(1000)).override,0)
  assert.equal(runtimeLevelOverride(objects([binding()]),{[POINT]:{quality:'bad',value:25}}).override,0.5)
  assert.equal(runtimeLevelOverride(objects([binding()]),good(Infinity)).override,0.5)
  assert.deepEqual(runtimeLevelOverride(objects([]),{}),{override:null,issue:''})
})

test('unsupported or duplicate level bindings never become a normal level', () => {
  for(const invalid of [
    binding({op:'compare'}),
    binding({badPolicy:'hold'}),
    binding({params:{...params(),ranges:[]}}),
    binding({params:{...params(),defaultLevel:2}}),
    binding({params:{...params(),unknownLevel:0}}),
    binding({params:{...params(),ranges:[{min:1,max:0,level:0.4}]}}),
    binding({pointIds:[POINT,'2'.repeat(32)]})
  ]){const result=runtimeLevelOverride(objects([invalid]),good(25));assert.equal(result.override,null);assert.ok(result.issue.length>0)}
  const duplicate=runtimeLevelOverride(objects([binding(),binding()]),good(25))
  assert.equal(duplicate.override,null);assert.ok(duplicate.issue.includes('重复'))
})

test('scene model exposes level only for supported rectangles', () => {
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,100,50],geometry:{width:10,height:10},style:{fill:'#123456',stroke:'#abcdef'},bindings:[binding()]}]}
  assert.equal(buildSceneModel(scene,good(25),true).shapes[0].level,0.25)
  assert.equal(buildSceneModel(scene,{[POINT]:{quality:'bad',value:25}},true).shapes[0].level,0.5)
  assert.equal(buildSceneModel(scene,good(25),false).shapes[0].level,null)
  const ellipse={...scene,objects:[{...scene.objects[0],type:'ellipse'}]}
  const m=buildSceneModel(ellipse,good(25),true)
  assert.equal(m.shapes[0].level,null)
  assert.ok(m.issues.includes('图元不支持液位绑定'))
})

test('canvas renders a clipped liquid rectangle for level shapes', () => {
  class Shape{constructor(props){this.props=props;this.events={}}setTransform(m){this.matrix=m}add(v){(this.children??=[]).push(v)}on(name,fn){this.events[name]=fn}}
  class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
  const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,100,50],geometry:{width:10,height:10},style:{fill:'#123456',stroke:'#abcdef'},bindings:[binding()]}]}
  const draw=value=>{const model=buildSceneModel(scene,good(value),true);const target={children:[],add(v){this.children.push(v)}};drawScene(target,engine,model,1);return target}
  const quarter=draw(25)
  assert.equal(quarter.children.length,2)
  assert.equal(quarter.children[0].props.fill,undefined)
  assert.equal(quarter.children[0].props.stroke,'#abcdef')
  assert.equal(quarter.children[1].props.height,2.5)
  assert.equal(quarter.children[1].props.fill,'#123456')
  assert.equal(quarter.children[1].matrix.e,100)
  assert.equal(quarter.children[1].matrix.f,57.5)
  const full=draw(60)
  assert.equal(full.children[1].props.height,7.5)
  assert.equal(full.children[1].matrix.f,52.5)
  const empty=draw(1000)
  assert.equal(empty.children[1].props.height,0)
  const plain=buildSceneModel({...scene,objects:[{...scene.objects[0],bindings:[]}]},{},true)
  const plainTarget={children:[],add(v){this.children.push(v)}};drawScene(plainTarget,engine,plain,1)
  assert.equal(plainTarget.children.length,1)
  assert.equal(plainTarget.children[0].props.fill,'#123456')
})
