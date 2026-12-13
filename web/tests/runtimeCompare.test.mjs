import { test } from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

const POINT='1'.repeat(32)
const params=(extra={})=>({operator:'>',value:50,trueColor:'#ff0000',falseColor:'#00ff00',unknownColor:'#777777',...extra})
const binding=(extra={})=>({property:'fill',op:'compare',pointIds:[POINT],params:params(),badPolicy:'placeholder',...extra})
function model(samples,b){
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{fill:'#123456'},bindings:[b]}]}
  return buildSceneModel(scene,{[POINT]:samples},true)
}
const good=value=>({quality:'good',value})

test('compare colors map numeric thresholds to true/false branches', () => {
  assert.equal(model(good(60),binding()).shapes[0].style.fill,'#ff0000')
  assert.equal(model(good(50),binding()).shapes[0].style.fill,'#00ff00')
  assert.equal(model(good(-1e300),binding()).shapes[0].style.fill,'#00ff00')
  assert.equal(model(good(60),binding({params:params({operator:'>='})})).shapes[0].style.fill,'#ff0000')
  assert.equal(model(good(50),binding({params:params({operator:'>='})})).shapes[0].style.fill,'#ff0000')
  assert.equal(model(good(60),binding({params:params({operator:'<='})})).shapes[0].style.fill,'#00ff00')
  assert.equal(model(good(60),binding({params:params({operator:'=='})})).shapes[0].style.fill,'#00ff00')
  assert.equal(model(good(50),binding({params:params({operator:'=='})})).shapes[0].style.fill,'#ff0000')
  assert.equal(model(good(50),binding({params:params({operator:'!='})})).shapes[0].style.fill,'#00ff00')
})

test('compare unknown values and invalid parameters never take a normal branch', () => {
  for(const sample of [{quality:'bad',value:60},{quality:'stale',value:60},good(NaN),good(Infinity),good('60'),good(true)]){
    const m=model(sample,binding())
    assert.equal(m.shapes[0].style.fill,'#777777')
    assert.ok(m.issues.some(x=>x.includes('颜色')))
  }
  const invalid=[
    binding({op:'enumColor'}),
    binding({badPolicy:'hold'}),
    binding({pointIds:[POINT,'2'.repeat(32)]}),
    binding({params:params({operator:'!=='})}),
    binding({params:params({value:'50'})}),
    binding({params:params({value:1e13})}),
    binding({params:params({trueColor:'red'})}),
    binding({params:params({unknownColor:'#ff0000'})}),
    binding({params:{operator:'>',value:50,trueColor:'#ff0000',falseColor:'#00ff00'}}),
    binding({params:params({extra:1})})
  ]
  for(const b of invalid){
    const m=model(good(60),b)
    assert.equal(m.shapes[0].style.fill,'#123456')
    assert.ok(m.issues.some(x=>x.includes('未支持的颜色绑定')||x.includes('颜色绑定')))
  }
})
