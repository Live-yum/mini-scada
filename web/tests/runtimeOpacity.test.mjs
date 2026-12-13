import { test } from 'vitest'
import assert from 'node:assert/strict'
import {runtimeOpacityOverride} from '../src/shared/scene/model/runtimeBindings'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

const POINT='1'.repeat(32)
const params={ranges:[{min:0,max:50,opacity:0.2},{min:50,max:100,opacity:1}],defaultOpacity:0.8,unknownOpacity:0.9}
const binding=(extra={})=>({property:'opacity',op:'mapRange',pointIds:[POINT],params,badPolicy:'placeholder',...extra})
const object=(bindings)=>[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{opacity:0.5},bindings}]
const good=(value)=>({[POINT]:{quality:'good',value}})

test('opacity mapRange resolves bounded multipliers and defaults', () => {
  assert.equal(runtimeOpacityOverride(object([binding()]),good(25)).override,0.2)
  assert.equal(runtimeOpacityOverride(object([binding()]),good(50)).override,1)
  assert.equal(runtimeOpacityOverride(object([binding()]),good(1000)).override,0.8)
  assert.equal(runtimeOpacityOverride(object([binding()]),{[POINT]:{quality:'bad',value:25}}).override,0.9)
  assert.equal(runtimeOpacityOverride(object([binding()]),good(Infinity)).override,0.9)
  assert.deepEqual(runtimeOpacityOverride(object([]),{}),{override:null,issue:''})
})

test('unsupported or duplicate opacity bindings never become a default value', () => {
  const bad=params.ranges.map(r=>({...r,opacity:2}))
  const cases=[
    object([binding({op:'enumColor'})]),
    object([binding({badPolicy:'hold'})]),
    object([binding({params:{...params,ranges:[]}})]),
    object([binding({params:{...params,defaultOpacity:2}})]),
    object([binding({params:{...params,unknownOpacity:params.defaultOpacity}})]),
    object([binding({params:{...params,ranges:bad}})]),
    object([binding({pointIds:[POINT,'2'.repeat(32)]})]),
    object([binding(),binding()])
  ]
  for(const objects of cases){const result=runtimeOpacityOverride(objects,good(25));assert.equal(result.override,null);assert.ok(result.issue.length>0)}
})

test('scene model applies opacity bindings after inherited opacity and disables clicks at zero', () => {
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{opacity:0.5},bindings:[{property:'text',op:'identity',pointIds:[POINT],params:{}},binding()]}]}
  const model=buildSceneModel(scene,{[POINT]:{quality:'good',value:25}},true)
  assert.equal(model.shapes[0].style.opacity,0.1)
  const zero={...params,ranges:[{min:0,max:50,opacity:0}],defaultOpacity:0.8,unknownOpacity:0.9}
  const hiddenScene={...scene,objects:[{...scene.objects[0],bindings:[{property:'text',op:'identity',pointIds:[POINT],params:{}},{...binding(),params:zero}]}]}
  const hidden=buildSceneModel(hiddenScene,{[POINT]:{quality:'good',value:25}},true)
  assert.equal(hidden.shapes[0].style.opacity,0)
  assert.equal(hidden.shapes[0].pointId,'')
})
