import { test } from 'vitest'
import assert from 'node:assert/strict'
import {validateManualBinding} from '../src/features/screens/editor/bindings/manualBindingValidation'

const point={id:'a'.repeat(32),type:'float64'}
const text={id:'label',type:'text',bindings:[],geometry:{}}
const rect={id:'rect',type:'rect',bindings:[],geometry:{}}
const run=(object,property,op,paramsJSON,p=point)=>validateManualBinding({object,point:p,property,op,paramsJSON})

test('numeric format and enum enforce runtime contract',()=>{
  assert.deepEqual(run(text,'text','formatNumber','{"decimals":2,"suffix":"℃"}'),{op:'formatNumber',params:{decimals:2,suffix:'℃'}})
  assert.deepEqual(run(text,'text','enumText','{"map":{"0":"关闭","1":"开启"}}'),{op:'enumText',params:{map:{0:'关闭',1:'开启'}}})
  for(const params of ['{}','{"decimals":7}','{"decimals":2,"extra":true}','{"decimals":2,"suffix":"'+ '😀'.repeat(33) +'"}'])assert.throws(()=>run(text,'text','formatNumber',params))
  for(const params of ['null','{"map":{}}','{"map":{"x":null}}','{"map":{"x":"ok"},"extra":1}'])assert.throws(()=>run(text,'text','enumText',params))
  for(const op of ['identity','formatNumber','enumText'])assert.throws(()=>run(text,'text',op,'{}',{...point,type:'int64'}),/int64/)
})

test('range colors check geometry, quality colors, types and duplicate properties',()=>{
  const good='{"ranges":[{"min":0,"max":10,"color":"#00aa00"}],"defaultColor":"#dddddd","unknownColor":"#777777"}'
  assert.equal(run(rect,'fill','rangeColor',good).op,'rangeColor')
  assert.throws(()=>run(text,'stroke','rangeColor',good),/图元/)
  assert.throws(()=>run({...rect,type:'polyline',geometry:{closed:false}},'fill','rangeColor',good),/图元/)
  assert.throws(()=>run(rect,'fill','rangeColor',good,{...point,type:'int64'}),/int64/)
  assert.throws(()=>run({...rect,bindings:[{property:'fill'}]},'fill','rangeColor',good),/已有绑定/)
  assert.throws(()=>run(rect,'fill','rangeColor',good.replace('#777777','#00AA00')),/无效/)
  assert.throws(()=>run(rect,'fill','rangeColor',good.replace('"min":0','"min":10')),/无效/)
  assert.throws(()=>run(rect,'fill','rangeColor','not json'),/JSON/)
})

test('manual boolean colors need a boolean point, supported shape and three distinct colors',()=>{
 const params='{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#777777"}',bool={...point,type:'bool'}
 assert.equal(run(rect,'fill','enumColor',params,bool).op,'enumColor')
 assert.throws(()=>run(rect,'fill','enumColor',params),/布尔测点/)
 assert.throws(()=>run(text,'stroke','enumColor',params,bool),/图元/)
 assert.throws(()=>run(rect,'fill','enumColor',params.replace('#cc0000','#00AA00'),bool),/不同/)
 assert.throws(()=>run(rect,'fill','enumColor',params.replace('#777777','#CC0000'),bool),/不同/)
 assert.throws(()=>run(rect,'fill','enumColor','{"trueColor":"#00aa00","falseColor":"#cc0000"}',bool),/三个/)
 assert.throws(()=>run({...rect,bindings:[{property:'fill'}]},'fill','enumColor',params,bool),/已有绑定/)
})

test('full 128-entry enum accepts heavily escaped values and rejects oversized parameters',()=>{
  const map={}
  for(let i=0;i<128;i++)map[String(i).padStart(3,'0')+'\u0001'.repeat(125)]='\u0001'.repeat(256)
  const params=JSON.stringify({map}), size=new TextEncoder().encode(params).length
  assert.ok(size>256*1024 && size<384*1024,`enum test size ${size}`)
  assert.equal(Object.keys(run(text,'text','enumText',params).params.map).length,128)
  assert.throws(()=>run(text,'text','enumText',params+' '.repeat(384*1024)),/参数过大/)
})

test('level bindings need a rect, numeric point and distinct bounded levels',()=>{
 const good='{"ranges":[{"min":0,"max":100,"level":0.5}],"defaultLevel":0,"unknownLevel":0.2}'
 assert.equal(run(rect,'level','mapRange',good).op,'mapRange')
 assert.throws(()=>run(text,'level','mapRange',good),/矩形/)
 assert.throws(()=>run(rect,'level','mapRange','not json'),/JSON/)
 assert.throws(()=>run(rect,'level','mapRange',good,{...point,type:'bool'}),/数值测点/)
 assert.throws(()=>run(rect,'level','mapRange',good,{...point,type:'int64'}),/int64/)
 assert.throws(()=>run(rect,'level','identity',good),/操作/)
 for(const bad of ['{"ranges":[],"defaultLevel":0,"unknownLevel":0.2}','{"ranges":[{"min":10,"max":10,"level":0.5}],"defaultLevel":0,"unknownLevel":0.2}','{"ranges":[{"min":0,"max":1,"level":1.5}],"defaultLevel":0,"unknownLevel":0.2}','{"ranges":[{"min":0,"max":1,"level":0.5}],"defaultLevel":0.2,"unknownLevel":0.2}','{"ranges":[{"min":0,"max":1,"level":0.5,"extra":1}],"defaultLevel":0,"unknownLevel":0.2}'])assert.throws(()=>run(rect,'level','mapRange',bad))
 assert.throws(()=>run({...rect,bindings:[{property:'level'}]},'level','mapRange',good),/已有绑定/)
})


test('manual animation authoring uses the runtime rule and rejects unsupported shapes or values',()=>{
 const bool={...point,type:'bool'},shape={...rect,type:'polyline'}
 assert.deepEqual(run(rect,'blink','bool','',bool),{op:'bool'})
 assert.deepEqual(run(shape,'flow','bool','{}',bool),{op:'bool'})
 assert.throws(()=>run(rect,'flow','bool','',bool),/图元/)
 assert.throws(()=>run(rect,'blink','bool','',point),/布尔/)
 assert.throws(()=>run(rect,'blink','bool','{"unexpected":1}',bool))
 const rotation={ranges:[{min:0,max:100,degrees:90}],defaultDegrees:0,unknownDegrees:45}
 const opacity={ranges:[{min:0,max:100,opacity:1}],defaultOpacity:0.6,unknownOpacity:0.3}
 assert.deepEqual(run(rect,'rotation','mapRange',JSON.stringify(rotation)),{op:'mapRange',params:rotation})
 assert.deepEqual(run(rect,'opacity','mapRange',JSON.stringify(opacity)),{op:'mapRange',params:opacity})
 assert.throws(()=>run(rect,'rotation','mapRange',JSON.stringify({...rotation,defaultDegrees:null})))
 assert.throws(()=>run(rect,'opacity','mapRange',JSON.stringify({...opacity,unknownOpacity:0.6})))
})
