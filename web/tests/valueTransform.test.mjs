import {it,expect} from 'vitest'
import {compileTransform} from '../src/shared/scene/model/valueTransform'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
it('allows bounded scalar transformations and quality handling',()=>{
 const run=compileTransform("if(quality!==192) return '--'; const n=Math.max(0,value*2); return n.toFixed(2)+' '+data.id")
 expect(run({value:2,quality:'good'},'point','node','text')).toBe('4.00 node')
 expect(run({value:null,quality:'bad'},'point','node','text')).toBe('--')
 for(const script of ['while(true){}','return fetch("/")','return data.constructor','return this','return window','return value[0]','return Math.constructor("1")()']){
  expect(()=>compileTransform(script)).toThrow()
 }
})
it('converts independently per property including incremental updates',()=>{
 const id='a'.repeat(32)
 const scene={schemaVersion:1,canvas:{width:300,height:200},layers:[{id:'main'}],objects:[
  {id:'readout',type:'text',layerId:'main',geometry:{width:100,height:24,text:'abc'},style:{},transform:[1,0,0,1,0,0],bindings:[
   {property:'text',op:'identity',pointIds:[id],transformScript:'return value*10'},
   {property:'fill',op:'rangeColor',pointIds:[id],params:{ranges:[{min:0,max:10,color:'#008060'}],defaultColor:'#dbe5ea',unknownColor:'#626e78'}}
  ]}
 ]}
 for(const value of [2,3]){
  const result=buildSceneModel(scene,{[id]:{value,quality:'good'}},true,[id])
  expect(result.shapes[0].geometry.text).toBe(String(value*10))
  expect(result.shapes[0].style.fill).toBe('#008060')
 }
})

it('applies layout values in parent coordinates, preserves size on invalid input',()=>{
 const id='b'.repeat(32)
 const scene={schemaVersion:1,canvas:{width:300,height:200},layers:[{id:'main'}],objects:[
  {id:'g',type:'group',layerId:'main',transform:[2,0,0,2,10,10]},
  {id:'box',parentId:'g',type:'rect',layerId:'main',geometry:{width:50,height:20},style:{},transform:[1,0,0,1,0,0],bindings:[
   {property:'x',op:'identity',pointIds:[id],transformScript:'return value+10'},
   {property:'width',op:'identity',pointIds:[id]}
  ]}
 ]}
 for(const value of [15,-1]){
  const box=buildSceneModel(scene,{[id]:{value,quality:'good'}},true,[id]).shapes[0]
  expect(box.matrix[4]).toBe(10+2*(value+10))
  expect(box.geometry.width).toBe(value>0?value:50)
 }
})

it('assigns only the local value and initialized mutable variables',()=>{
 const run=compileTransform('let offset = 4; if (quality === 192) { offset = offset + 2; value = value * 3 + offset; } return value - data.value;')
 const sample={value:2,quality:'good',receivedTime:'2026-01-01T00:00:00Z'}
 expect(run(sample,'point','object','text')).toBe(10)
 expect(run({...sample,quality:'uncertain'},'point','object','text')).toBe(0)
 expect(sample.value).toBe(2)
 expect(run(sample,'point','object','text')).toBe(10)
 for(const source of [
  'quality = 192; return value;', 'timestamp = ""; return value;', 'data.value = 42; return value;',
  'let n = 1; n += 2; return n;', 'const n = 1; n = 2; return n;', 'unknown = 1; return value;',
  'return (value = 42);', 'value = (quality = 192); return value;', 'value = fetch("/"); return value;',
  'if (true) { let local = 2; } local = 3; return value;',
 ])expect(()=>compileTransform(source)).toThrow()
})

it('supplies an actual source range and keeps runtime domain checks',()=>{
 expect(()=>compileTransform('return value + typo')).toThrow(expect.objectContaining({from:15,to:19}))
 const range=compileTransform('value = 2 / value; return value')
 expect(()=>range({value:0,quality:'good'},'point','object','text')).toThrow(/有限数值/)
 expect(range({value:2,quality:'good'},'point','object','text')).toBe(1)
})
