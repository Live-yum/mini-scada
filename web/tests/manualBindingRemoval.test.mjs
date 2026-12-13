import { test } from 'vitest'
import assert from 'node:assert/strict'
import {inspectManualBindingRemoval} from '../src/features/screens/editor/bindings/manualBindingRemoval'

const point='a'.repeat(32)
const base={property:'text',op:'identity',pointIds:[point]}
const text={id:'label',type:'text',geometry:{},bindings:[base]}
const scene=(object=text)=>({objects:[object]})
const inspect=(object,property='text')=>inspectManualBindingRemoval(scene(object),object.id,property)

test('preview contains the entire supported binding and removal validation does not mutate it',()=>{
 const original=structuredClone(scene()), result=inspectManualBindingRemoval(original,'label','text')
 assert.equal(result.valid,true);assert.deepEqual(JSON.parse(result.preview),base);assert.deepEqual(original,scene())
 const legacy={...base,property:'fill',op:'enumColor',params:{trueColor:'#00aa00',falseColor:'#cc0000'}}
 assert.equal(inspect({id:'group',type:'group',geometry:{},bindings:[legacy]},'fill').valid,true)
})

test('duplicate or unknown semantics cannot be removed through the guided UI',()=>{
 for(const bindings of [[base,{...base,property:'value'}],[base,base],[{...base,script:'evil'}],[{...base,badPolicy:'lastGood'}],[{...base,pointIds:[point,point]}],[null,base],[{...base,params:{script:'evil'}}]]) {
  const result=inspect({...text,bindings})
  assert.equal(result.valid,false);assert.ok(result.message)
 }
 assert.equal(inspectManualBindingRemoval({objects:[text,text]},'label','text').valid,false)
 assert.equal(inspect({...text,type:'rect'}).valid,false)
})

test('recognized numeric, boolean visibility and colors are removable only with safe parameters',()=>{
 const format={...base,op:'formatNumber',params:{decimals:2}}
 const bool={...base,property:'visible',op:'bool'}
 const range={...base,property:'fill',op:'rangeColor',params:{ranges:[{min:0,max:10,color:'#00aa00'}],defaultColor:'#dddddd',unknownColor:'#777777'}}
 assert.equal(inspect({...text,bindings:[format]}).valid,true)
 assert.equal(inspect({...text,bindings:[bool]},'visible').valid,true)
 assert.equal(inspect({id:'rect',type:'rect',geometry:{},bindings:[range]},'fill').valid,true)
 assert.equal(inspect({id:'line',type:'polyline',geometry:{closed:false},bindings:[range]},'fill').valid,false)
 assert.equal(inspect({id:'rect',type:'rect',geometry:{},bindings:[{...range,params:{...range.params,script:'x'}}]},'fill').valid,false)
})
