import { test } from 'vitest'
import assert from 'node:assert/strict'
import {runtimeText} from '../src/shared/scene/model/runtimeBindings'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

const POINT='1'.repeat(32)
const params=(extra={})=>({operator:'>',value:50,trueText:'超限',falseText:'正常',unknownText:'故障',...extra})
const binding=(extra={})=>({property:'text',op:'compare',pointIds:[POINT],params:params(),badPolicy:'placeholder',...extra})
const good=value=>({[POINT]:{quality:'good',value}})

test('compare text maps numeric thresholds to configured texts', () => {
  assert.deepEqual(runtimeText(binding(),good(60)),{text:'超限',issue:''})
  assert.deepEqual(runtimeText(binding(),good(50)),{text:'正常',issue:''})
  assert.deepEqual(runtimeText(binding({params:params({operator:'>='})}),good(50)),{text:'超限',issue:''})
  assert.deepEqual(runtimeText(binding({params:params({operator:'<'})}),good(50)),{text:'正常',issue:''})
  assert.deepEqual(runtimeText(binding({params:params({operator:'=='})}),good(50)),{text:'超限',issue:''})
  assert.deepEqual(runtimeText(binding({params:params({operator:'!='})}),good(50)),{text:'正常',issue:''})
  assert.deepEqual(runtimeText(binding(),good(-1e300)),{text:'正常',issue:''})
  assert.deepEqual(runtimeText(binding({property:'value'}),good(60)),{text:'超限',issue:''})
})

test('compare text reports a fault text instead of a normal branch on unreliable input', () => {
  for(const sample of [undefined,{quality:'bad',value:60},{quality:'stale',value:60},{quality:'good',value:'60'},{quality:'good',value:true},{quality:'good',value:NaN},{quality:'good',value:Infinity}]){
    const result=runtimeText(binding(),sample?{[POINT]:sample}:{})
    assert.equal(result.text,'故障')
    assert.notEqual(result.issue,'')
  }
})

test('invalid compare text parameters are rejected', () => {
  const invalid=[
    binding({params:{operator:'>',value:50,trueText:'超限',falseText:'正常'}}),
    binding({params:params({operator:'!=='})}),
    binding({params:params({value:'50'})}),
    binding({params:params({value:1e13})}),
    binding({params:params({trueText:''})}),
    binding({params:params({falseText:5})}),
    binding({params:params({unknownText:'X'.repeat(257)})}),
    binding({params:params({unknownText:'超限'})}),
    binding({params:params({unknownText:'正常'})}),
    binding({params:params({extra:1})}),
    binding({op:'enumText'})
  ]
  for(const b of invalid){
    const result=runtimeText(b,good(60))
    assert.equal(result.text,'—')
    assert.ok(result.issue.includes('未支持')||result.issue.includes('文本'))
  }
})

test('scene model renders compare text and reports faults', () => {
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'text',layerId:'main',transform:[1,0,0,1,0,0],geometry:{text:'x',width:10,height:10},style:{},bindings:[binding()]}]}
  assert.equal(buildSceneModel(scene,good(60),true).shapes[0].geometry.text,'超限')
  assert.equal(buildSceneModel(scene,good(10),true).shapes[0].geometry.text,'正常')
  const bad=buildSceneModel(scene,{[POINT]:{quality:'bad',value:60}},true)
  assert.equal(bad.shapes[0].geometry.text,'故障')
  assert.ok(bad.issues.some(x=>x.includes('文本')))
})
