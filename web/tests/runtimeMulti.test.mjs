import { test } from 'vitest'
import assert from 'node:assert/strict'
import {runtimeMultiText} from '../src/shared/scene/model/runtimeBindings'
import {compileMultiTextBinding,evaluateMultiTextBinding} from '../src/shared/scene/model/multiTextBinding'
import {runtimeVisibility, runtimeVisibilityChain} from '../src/shared/scene/model/runtimeVisibility'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

const A='1'.repeat(32), B='2'.repeat(32), C='3'.repeat(32)
const samples=values=>({[A]:{quality:'good',value:values[0]},[B]:{quality:'good',value:values[1]},[C]:{quality:'good',value:values[2]}})
const binding=(op='sum',extra={})=>({property:'text',op,pointIds:[A,B,C],params:{},badPolicy:'placeholder',...extra})

test('multi-point numeric text aggregation supports sum/min/max with bounded formatting', () => {
  assert.deepEqual(runtimeMultiText(binding('sum'),samples([1.5,2,3])).text,'6.5')
  assert.deepEqual(runtimeMultiText(binding('min'),samples([1.5,2,3])).text,'1.5')
  assert.deepEqual(runtimeMultiText(binding('max'),samples([1.5,2,3])).text,'3')
  assert.equal(runtimeMultiText(binding('sum',{params:{decimals:2,suffix:' m'}}),samples([1.234,2,3])).text,'6.23 m')
  assert.equal(runtimeMultiText(binding('sum',{params:{decimals:0}}),samples([1.6,2,3])).text,'7')
  assert.equal(runtimeMultiText(binding('sum'),samples([1e-9,0,0])).text,'0')
})

test('multi-point text rejects unreliable or unsupported inputs instead of showing a normal value', () => {
  for(const values of [[undefined,2,3],[{quality:'bad',value:2},2,3],[{quality:'stale',value:2},2,3],[{quality:'good',value:'2'},2,3],[{quality:'good',value:NaN},2,3]]){
    const sampleMap={[A]:values[0],[B]:values[1],[C]:values[2]}
    const result=runtimeMultiText(binding('sum'),sampleMap)
    assert.equal(result.text,'—')
    assert.notEqual(result.issue,'')
  }
  const overflow=runtimeMultiText(binding('sum'),samples([1e308,1e308,0]))
  assert.equal(overflow.text,'—');assert.ok(overflow.issue.includes('聚合结果'))
  for(const invalid of [binding('avg'),binding('sum',{pointIds:[A]}),binding('sum',{pointIds:[A,B,B]}),binding('sum',{pointIds:[A,B,C,C]})]){
    const result=runtimeMultiText(invalid,samples([1,2,3]))
    assert.equal(result.text,'—');assert.notEqual(result.issue,'')
  }
  for(const params of [{decimals:-1},{decimals:7},{decimals:1.5},{suffix:5},{suffix:'x'.repeat(65)},{extra:1}]){
    const result=runtimeMultiText(binding('sum',{params}),samples([1,2,3]))
    assert.equal(result.text,'—');assert.notEqual(result.issue,'')
  }
})

test('multi-point text integrates into the scene model and keeps duplicate bindings inert', () => {
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'leaf',type:'text',layerId:'main',transform:[1,0,0,1,0,0],geometry:{text:'x',width:10,height:10},style:{},bindings:[binding('sum')]}]}
  const model=buildSceneModel(scene,samples([1,2,3.5]),true)
  assert.equal(model.shapes[0].geometry.text,'6.5')
  const unreliable=buildSceneModel(scene,{[A]:{quality:'bad',value:1},[B]:{quality:'good',value:2},[C]:{quality:'good',value:3}},true)
  assert.equal(unreliable.shapes[0].geometry.text,'—')
})

test('multi-point all/any visibility requires every input to be reliable', () => {
  const all={property:'visible',op:'all',pointIds:[A,B],params:{},badPolicy:'placeholder'}
  const any={...all,op:'any'}
  const good=values=>({[A]:{quality:'good',value:values[0]},[B]:{quality:'good',value:values[1]}})
  assert.deepEqual(runtimeVisibility(all,good([true,true])),{visible:true,issue:''})
  assert.deepEqual(runtimeVisibility(all,good([true,false])),{visible:false,issue:''})
  assert.deepEqual(runtimeVisibility(any,good([true,false])),{visible:true,issue:''})
  assert.deepEqual(runtimeVisibility(any,good([false,false])),{visible:false,issue:''})
  assert.deepEqual(runtimeVisibility(any,{...good([true,false]),[B]:{quality:'bad',value:false}}),{visible:true,issue:'多点可见性输入不可靠'})
  assert.deepEqual(runtimeVisibility(any,{...good([true,false]),[A]:{quality:'good',value:1}}),{visible:true,issue:'多点可见性要求布尔值'})
  assert.deepEqual(runtimeVisibility({...any,params:{}},good([true,false])),{visible:true,issue:''})
  for(const patch of [{pointIds:[A]},{pointIds:[A,A]},{params:{operator:'>'}}]){
    assert.deepEqual(runtimeVisibility({...any,...patch},good([true,false])),{visible:true,issue:'存在未支持的绑定'})
  }
  const parent={bindings:[all]},child={bindings:[]}
  assert.deepEqual(runtimeVisibilityChain([child,parent],good([false,false])),{visible:false,issue:''})
})

test('compiled aggregate reads its own point IDs and refuses a partial total',()=>{
 const rule=binding('sum',{params:{decimals:2,suffix:' m'}})
 const plan=compileMultiTextBinding(rule)
 const input=samples([1.25,2,3.5])
 assert.equal(evaluateMultiTextBinding(plan,input).text,'6.75 m')
 const removed=rule.pointIds[1]
 assert.equal(Object.isFrozen(rule.pointIds),false)
 rule.pointIds[1]='absent'
 assert.equal(evaluateMultiTextBinding(plan,input).text,'6.75 m')
 delete input[removed]
 assert.deepEqual(evaluateMultiTextBinding(plan,input),{text:'—',issue:'多点输入质量不可靠'})
})
