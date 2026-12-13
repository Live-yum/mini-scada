import { test } from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {runtimeColorChain, runtimeText} from '../src/shared/scene/model/runtimeBindings'
import {compileColorBinding,evaluateColorBinding} from '../src/shared/scene/model/colorBinding'
import {compileScalarTextBinding,evaluateScalarTextBinding} from '../src/shared/scene/model/scalarTextBinding'

const sample = {point:{quality:'good',value:true},parent:{quality:'good',value:false}}
const binding = {property:'fill',op:'enumColor',pointIds:['point'],params:{trueColor:'#12aBcD',falseColor:'#123456'},badPolicy:'placeholder'}
const parent = {bindings:[{...binding,pointIds:['parent'],params:{trueColor:'#aaaaaa',falseColor:'#bbbbbb'}}]}
test('boolean color uses explicit values and inherits with leaf priority',()=>{
  assert.deepEqual(runtimeColorChain([{bindings:[binding]},parent],sample,'rect',{}),{overrides:{fill:'#12aBcD'},issue:''})
  assert.deepEqual(runtimeColorChain([{bindings:[]},parent],sample,'rect',{}),{overrides:{fill:'#bbbbbb'},issue:''})
  assert.deepEqual(runtimeColorChain([{bindings:[{...binding,property:'stroke'}]}],sample,'polyline',{}),{overrides:{stroke:'#12aBcD'},issue:''})
})
test('invalid, unsupported, duplicate and unreliable color settings keep the original style',()=>{
  for(const patch of [{op:'rangeColor'},{pointIds:[]},{pointIds:['point','parent']},{badPolicy:'lastGood'},{params:{...binding.params,_unsupported:true}},{params:{...binding.params,invert:true}},{params:{trueColor:'url(javascript:evil)',falseColor:'#000000'}},{params:{trueColor:'#ffffff00',falseColor:'#000000'}},{params:{trueColor:'#fff',falseColor:'#000'}},{params:null}]) {
    const result=runtimeColorChain([{bindings:[{...binding,...patch}]}],sample,'rect',{})
    assert.deepEqual(result.overrides,{})
    assert.ok(result.issue)
  }
  for(const value of [undefined,{quality:'bad',value:true},{quality:'stale',value:false},{quality:'good',value:1},{quality:'good',value:'false'}]) {
    const result=runtimeColorChain([{bindings:[binding]}],value?{point:value}:{},'rect',{})
    assert.deepEqual(result.overrides,{})
    assert.ok(result.issue)
  }
  assert.deepEqual(runtimeColorChain([{bindings:[binding,binding]}],sample,'rect',{}).overrides,{})
  assert.deepEqual(runtimeColorChain([{bindings:[binding]},parent],{...sample,parent:{quality:'bad',value:false}},'rect',{}).overrides,{})
  assert.ok(runtimeColorChain([{bindings:[binding]}],sample,'polyline',{closed:false}).issue)
  assert.ok(runtimeColorChain([{bindings:[{...binding,property:'stroke'}]}],sample,'text',{}).issue)
})
test('three-color boolean bindings show explicit unknown for missing, bad or wrong-type samples',()=>{
 const safe={...binding,params:{trueColor:'#00aa00',falseColor:'#cc0000',unknownColor:'#777777'}}
 for(const [value,color] of [[true,'#00aa00'],[false,'#cc0000']])assert.deepEqual(runtimeColorChain([{bindings:[safe]}],{point:{quality:'good',value}},'rect',{}),{overrides:{fill:color},issue:''})
 for(const value of [undefined,{quality:'bad',value:true},{quality:'stale',value:false},{quality:'good',value:1}]){
  const result=runtimeColorChain([{bindings:[safe]}],value?{point:value}:{},'rect',{})
  assert.equal(result.overrides.fill,'#777777');assert.ok(result.issue)
 }
 const inherited=runtimeColorChain([{bindings:[binding]},{bindings:[{...safe,pointIds:['parent']}]}],{point:{quality:'good',value:true},parent:{quality:'bad',value:false}},'rect',{})
 assert.equal(inherited.overrides.fill,'#777777');assert.ok(inherited.issue)
 for(const params of [{...safe.params,unknownColor:'#00AA00'},{...safe.params,falseColor:'#00AA00'},{...safe.params,unknownColor:null},{...safe.params,script:'evil'}]) {
  const invalid=runtimeColorChain([{bindings:[{...safe,params}]}],sample,'rect',{})
  assert.deepEqual(invalid.overrides,{});assert.ok(invalid.issue)
 }
 // Legacy two-color rules retain their prior fail-closed behavior on bad quality.
 assert.deepEqual(runtimeColorChain([{bindings:[binding]}],{point:{quality:'bad',value:true}},'rect',{}).overrides,{})
})
test('range colors use ordered half-open intervals and an explicit default',()=>{
 const range={property:'fill',op:'rangeColor',pointIds:['point'],params:{ranges:[{min:0,max:20,color:'#ff0000'},{min:10,max:30,color:'#00ff00'}],defaultColor:'#ffffff',unknownColor:'#777777'},badPolicy:'placeholder'}
 const render=value=>runtimeColorChain([{bindings:[range]}],{point:{quality:'good',value}},'rect',{}).overrides.fill
 for(const [value,expected] of [[-1,'#ffffff'],[0,'#ff0000'],[10,'#ff0000'],[19.99,'#ff0000'],[20,'#00ff00'],[29.99,'#00ff00'],[30,'#ffffff']])assert.equal(render(value),expected)
 for(const quality of ['bad','stale','unknown']){
  const result=runtimeColorChain([{bindings:[range]}],{point:{quality,value:10}},'rect',{})
  assert.equal(result.overrides.fill,'#777777');assert.equal(result.issue,'颜色质量不可靠')
 }
 const missing=runtimeColorChain([{bindings:[range]}],{},'rect',{})
 assert.equal(missing.overrides.fill,'#777777');assert.ok(missing.issue)
 const invalidSample=runtimeColorChain([{bindings:[range]}],{point:{quality:'good',value:'10'}},'rect',{})
 assert.equal(invalidSample.overrides.fill,'#777777');assert.equal(invalidSample.issue,'颜色绑定要求数值')
 // An unreliable ancestor's explicit unknown color wins over a normal leaf.
 const combined=runtimeColorChain([{bindings:[binding]},{bindings:[{...range,pointIds:['parent']}]}],{point:{quality:'good',value:true},parent:{quality:'stale',value:10}},'rect',{})
 assert.equal(combined.overrides.fill,'#777777');assert.ok(combined.issue)
})
test('range colors reject missing, ambiguous or executable parameters',()=>{
 const params={ranges:[{min:0,max:20,color:'#ff0000'}],defaultColor:'#ffffff',unknownColor:'#777777'}
 const range={property:'stroke',op:'rangeColor',pointIds:['point'],params,badPolicy:'placeholder'}
 for(const patch of [
  {ranges:[]},{ranges:[{min:1,max:1,color:'#ff0000'}]},{ranges:[{min:0,max:20,color:'#ff0000',inclusive:true}]},
  {ranges:[{min:0,max:20,color:'url(javascript:evil)'}]},{ranges:[{min:0,max:1e13,color:'#ff0000'}]},
  {ranges:Array(65).fill({min:0,max:1,color:'#ff0000'})},{defaultColor:'#fff'},{unknownColor:'#FF0000'},
  {unknownColor:'#ffffff'},{unknownColor:undefined},{script:'evil'},{_unsupported:true},
 ]){
  const result=runtimeColorChain([{bindings:[{...range,params:{...params,...patch}}]}],{point:{quality:'good',value:1}},'rect',{})
  assert.deepEqual(result.overrides,{});assert.equal(result.issue,'存在未支持的颜色绑定')
 }
})
test('text identity rejects unknown parameters and quality policy',()=>{
  const good={property:'text',op:'identity',pointIds:['point'],params:{},badPolicy:'placeholder'}
  assert.deepEqual(runtimeText(good,sample),{text:'true',issue:''})
  for(const patch of [{params:{_unsupported:true}},{params:{suffix:' kW'}},{badPolicy:'lastGood'},{op:'formatNumber'},{pointIds:['point','parent']}]) {
    const result=runtimeText({...good,...patch},sample)
    assert.equal(result.text,'—');assert.ok(result.issue)
  }
  assert.ok(runtimeText(good,{point:{quality:'bad',value:123}}).issue)
  assert.equal(runtimeText(good,{point:{quality:'bad',value:123}}).text,'—')
})
test('numeric text formatting accepts only explicit bounded options and good numbers',()=>{
 const binding={property:'value',op:'formatNumber',pointIds:['point'],params:{decimals:2,suffix:' MPa'},badPolicy:'placeholder'}
 assert.deepEqual(runtimeText(binding,{point:{quality:'good',value:12.345}}),{text:'12.35 MPa',issue:''})
 assert.deepEqual(runtimeText({...binding,params:{decimals:0}},{point:{quality:'good',value:-12.6}}),{text:'-13',issue:''})
 for(const params of [{},{decimals:-1},{decimals:7},{decimals:1.5},{decimals:2,suffix:1},{decimals:2,suffix:'x'.repeat(65)},{decimals:2,suffix:'',script:'alert(1)'},{decimals:2,_unsupported:true}]) {
  assert.equal(runtimeText({...binding,params},{point:{quality:'good',value:5}}).text,'—')
 }
 for(const value of ['1',true,null,Infinity,NaN,1e21])assert.equal(runtimeText(binding,{point:{quality:'good',value}}).text,'—')
 for(const quality of ['bad','stale','unknown'])assert.deepEqual(runtimeText(binding,{point:{quality,value:12}}),{text:'—',issue:'文本质量不可靠'})
})
test('enum text only looks up explicitly declared scalar mappings',()=>{
 const binding={property:'text',op:'enumText',pointIds:['point'],params:{map:{'0':'停止','1':'运行','true':'开启','__proto__':'普通文本'}},badPolicy:'placeholder'}
 for(const [value,text] of [[0,'停止'],[1,'运行'],[true,'开启']])assert.deepEqual(runtimeText(binding,{point:{quality:'good',value}}),{text,issue:''})
 assert.deepEqual(runtimeText(binding,{point:{quality:'good',value:2}}),{text:'—',issue:'枚举文本未匹配'})
 assert.equal(runtimeText(binding,{point:{quality:'stale',value:1}}).text,'—')
 for(const params of [{map:{}},{map:{a:1}},{map:{a:'x'.repeat(257)}},{map:{},script:'ignored'},{map:{a:'ok'},_unsupported:true},{map:[]},{}])assert.equal(runtimeText({...binding,params},{point:{quality:'good',value:'a'}}).text,'—')
 const prototype=JSON.parse('{"map":{"__proto__":"safe","constructor":"also safe"}}')
 assert.equal(runtimeText({...binding,params:prototype},{point:{quality:'good',value:'__proto__'}}).text,'safe')
 assert.equal(runtimeText({...binding,params:prototype},{point:{quality:'good',value:'toString'}}).text,'—')
})
test('runtime model preserves inherited colors and quality warnings',()=>{
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'group',type:'group',layerId:'main',transform:[1,0,0,1,0,0],geometry:{},style:{},bindings:[binding],actions:[]},{id:'rect',type:'rect',layerId:'main',parentId:'group',transform:[1,0,0,1,0,0],geometry:{width:10,height:20},style:{fill:'#222222',stroke:'#000000'},bindings:[],actions:[]}]}
 const good=buildSceneModel(scene,sample,true);assert.equal(good.shapes[0].style.fill,'#12aBcD')
 const bad=buildSceneModel(scene,{point:{quality:'bad',value:true}},true);assert.equal(bad.shapes[0].style.fill,'#222222');assert.ok(bad.issues.includes('颜色质量不可靠'))
 scene.objects[0].bindings[0]={...binding,params:{...binding.params,_unsupported:true}}
 const unsupported=buildSceneModel(scene,sample,true);assert.equal(unsupported.shapes[0].style.fill,'#222222');assert.ok(unsupported.issues.includes('存在未支持的颜色绑定'))
 scene.objects=[{id:'text',type:'text',layerId:'main',transform:[1,0,0,1,0,0],geometry:{text:'原始文字'},style:{fill:'#222222'},bindings:[{property:'text',op:'identity',pointIds:['point'],params:{_unsupported:true}}],actions:[]}]
 const invalidText=buildSceneModel(scene,sample,true);assert.equal(invalidText.shapes[0].geometry.text,'—');assert.ok(invalidText.issues.includes('存在未支持的文本绑定'))
})

test('shared color plans retain legacy booleans and explicit fallback behavior', () => {
  const good=value=>({point:{quality:'good',value}})
  const stale={point:{quality:'stale',value:true}}
  const legacy={property:'fill',op:'enumColor',pointIds:['point'],params:{trueColor:'#00aa00',falseColor:'#aa0000'}}
  const plan=compileColorBinding(legacy)
  assert.deepEqual(evaluateColorBinding(plan,good(true)),{color:'#00aa00',issue:''})
  assert.deepEqual(evaluateColorBinding(plan,stale),{color:null,issue:'颜色质量不可靠'})
  const withUnknown={...legacy,params:{...legacy.params,unknownColor:'#808080'}}
  const unknown=evaluateColorBinding(compileColorBinding(withUnknown),stale)
  assert.deepEqual(unknown,{color:'#808080',issue:'颜色质量不可靠',unknown:true})
  assert.deepEqual(runtimeColorChain([{bindings:[withUnknown]}],stale,'rect',{}),{overrides:{fill:'#808080'},issue:unknown.issue})
  const ranges={property:'stroke',op:'rangeColor',pointIds:['point'],params:{ranges:[{min:1,max:2,color:'#0000aa'}],defaultColor:'#909090',unknownColor:'#c0c0c0'}}
  const captured=compileColorBinding(ranges)
  ranges.params.ranges[0].color='#cc0000'
  assert.deepEqual(evaluateColorBinding(captured,good(1)),{color:'#0000aa',issue:''})
  assert.deepEqual(evaluateColorBinding(captured,good(2)),{color:'#909090',issue:''})
  assert.deepEqual(evaluateColorBinding(captured,good(NaN)),{color:'#c0c0c0',issue:'颜色绑定要求数值',unknown:true})
  assert.deepEqual(evaluateColorBinding(compileColorBinding({...legacy,property:'html'}),good(true)),{color:null,issue:'存在未支持的颜色绑定'})
})

test('scalar text plan owns its enum keys and preserves explicit comparison fallback',()=>{
 const good=value=>({point:{quality:'good',value}})
 const mapping=JSON.parse('{"__proto__":"label vector","1":"old"}')
 const binding={property:'value',op:'enumText',pointIds:['point'],params:{map:mapping}}
 const parsed=compileScalarTextBinding(binding)
 mapping['1']='new'
 assert.deepEqual(evaluateScalarTextBinding(parsed,good(1)),{text:'old',issue:''})
 assert.deepEqual(runtimeText(binding,good(1)),{text:'new',issue:''})
 assert.deepEqual(evaluateScalarTextBinding(parsed,good('__proto__')),{text:'label vector',issue:''})
 assert.deepEqual(evaluateScalarTextBinding(parsed,good('constructor')),{text:'—',issue:'枚举文本未匹配'})
 const compare=compileScalarTextBinding({property:'text',op:'compare',pointIds:['point'],params:{operator:'>=',value:10,trueText:'ON',falseText:'OFF',unknownText:'?'}})
 assert.deepEqual(evaluateScalarTextBinding(compare,good(10)),{text:'ON',issue:''})
 assert.deepEqual(evaluateScalarTextBinding(compare,{point:{quality:'stale',value:20}}),{text:'?',issue:'文本质量不可靠'})
})
