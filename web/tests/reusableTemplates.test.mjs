import {test} from 'vitest'
import assert from 'node:assert/strict'
import {captureComponentTemplate,planReusableTemplateInsert} from '../src/features/screens/editor/reusableTemplates'

function drawing(){return {layers:[{id:'source'}],objects:[
 {id:'base',name:'部件',type:'rect',layerId:'source',z:1,transform:[1,0,0,1,15,12],geometry:{width:30,height:20},style:{fill:'#555'},bindings:[],actions:[],sourceRef:{inert:'source-metadata'}},
 {id:'label',name:'文字',type:'text',layerId:'source',z:3,transform:[1,0,0,1,19,17],geometry:{width:22,height:15,text:'泵'},style:{fontSize:12,textVAlign:'middle'},bindings:[],actions:[]},
]}}
test('static selection becomes a detached template and inserts independent native nodes',()=>{
 const source=drawing()
 const old=structuredClone(source)
 const out=captureComponentTemplate(source,['base','label'],'s1')
 assert.equal(out.ok,true)
 assert.deepEqual(source,old)
 assert.deepEqual(out.document.objects.map(x=>x.transform.slice(4)),[[0,0],[4,5]])
 for(const v of out.document.objects)for(const field of ['id','layerId','z','bindings','actions','sourceRef'])
  assert.equal(Object.hasOwn(v,field),false)
 const target={layers:[{id:'hidden',visible:false},{id:'destination'}],objects:[]}
 const pasted=planReusableTemplateInsert(target,out.document,n=>Array.from({length:n},(_,i)=>'new'+i))
 assert.equal(pasted.ok,true)
 assert.deepEqual(pasted.objects.map(x=>[x.id,x.layerId,x.transform.slice(4)]),[['new0','destination',[40,40]],['new1','destination',[44,45]]])
 assert.deepEqual(target.objects,[])
})
test('does not silently strip imported visual behavior, images or active connections from a selection',()=>{
 for(const patch of [{bindings:[{property:'visible'}]}, {pipeTopology:{from:'device'}}, {type:'image'}, {style:{dashOffset:7}}, {actions:[{type:'navigate'}]}]){
  const s=drawing();Object.assign(s.objects[0],patch)
  assert.equal(captureComponentTemplate(s,['base','label']).ok,false)
 }
 assert.equal(planReusableTemplateInsert(drawing(),{schemaVersion:2,objects:[]},()=>[]).ok,false)
})

test('50 static objects insert twice as independent copies; 51 never allocate IDs',()=>{
 const source=drawing()
 source.objects=Array.from({length:51},(_,i)=>({
   ...structuredClone(source.objects[0]),id:'part-'+i,z:i,transform:[1,0,0,1,15+2*i,12],
 }))
 const ids=source.objects.map(o=>o.id)
 const original=structuredClone(source)
 assert.equal(captureComponentTemplate(source,ids,'screen-a').ok,false)
 const captured=captureComponentTemplate(source,ids.slice(0,50),'screen-a')
 assert.equal(captured.ok,true)
 assert.equal(captured.document.objects.length,50)
 const target={layers:[{id:'destination'}],objects:[]}
 const oversized=structuredClone(captured.document)
 oversized.objects.push(structuredClone(oversized.objects[0]))
 assert.equal(planReusableTemplateInsert(target,oversized,()=>assert.fail('allocated before validation')).ok,false)
 const insert=prefix=>{
   const plan=planReusableTemplateInsert(target,captured.document,n=>Array.from({length:n},(_,i)=>prefix+i))
   assert.equal(plan.ok,true)
   assert.equal(plan.objects.length,50)
   target.objects.push(...plan.objects)
   return plan.objects
 }
 const first=insert('a-'),second=insert('b-')
 assert.equal(new Set(target.objects.map(o=>o.id)).size,100)
 const secondBefore=structuredClone(second)
 first[0].style.fill='#aaa'
 first[1].geometry.width=70
 first[2].transform[4]=123
 first[3].bindings=[{property:'visible',op:'bool',pointIds:['p']}]
 assert.equal(captured.document.objects[0].style.fill,'#555')
 const firstBefore=structuredClone(first)
 captured.document.objects[0].style.fill='#fff'
 captured.document.objects[1].geometry.width=45
 captured.document.objects[2].transform[4]=500
 assert.deepEqual(first,firstBefore)
 assert.deepEqual(second,secondBefore)
 assert.deepEqual(source,original)
})
