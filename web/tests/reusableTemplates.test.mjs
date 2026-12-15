import {test} from 'vitest'
import assert from 'node:assert/strict'
import {captureComponentTemplate,planReusableTemplateInsert,configureStaticInstance} from '../src/features/screens/editor/reusableTemplates'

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

test('typed instance overrides create one isolated ordinary V1 copy',()=>{
 const doc=captureComponentTemplate(drawing(),['base','label']).document
 const before=structuredClone(doc)
 const changed=configureStaticInstance(doc,1,{opacity:0,fill:'#294881',text:'泵组 A\n额定 50',bold:true})
 assert.equal(changed.ok,true)
 assert.deepEqual(doc,before)
 assert.equal(changed.document.schemaVersion,1)
 assert.deepEqual(changed.document.objects[0],doc.objects[0])
 const edited=changed.document.objects[1]
 assert.equal(edited.geometry.text,'泵组 A\n额定 50')
 assert.deepEqual(edited.style,{fontSize:12,textVAlign:'middle',fill:'#294881',fontWeight:'bold',opacity:0})
 const another=configureStaticInstance(changed.document,1,{text:'',bold:false})
 assert.equal(another.document.objects[1].geometry.text,'')
 assert.equal(another.document.objects[1].style.fontWeight,'normal')
 assert.equal(edited.style.fontWeight,'bold')
 const target={layers:[{id:'only'}],objects:[]}
 const plan=planReusableTemplateInsert(target,changed.document,()=>['copy-a','copy-b'])
 assert.equal(plan.ok,true)
 assert.equal(plan.objects[1].style.opacity,0)
 assert.deepEqual(plan.objects.map(o=>o.id),['copy-a','copy-b'])
 assert.deepEqual(target.objects,[])
 assert.equal(configureStaticInstance(doc,1,{text:'温'.repeat(2048)}).ok,true)
})
test('invalid instance parameters never change any source object',()=>{
 const doc=captureComponentTemplate(drawing(),['base','label']).document
 const before=structuredClone(doc)
 for(const [index,patch] of [
  [0,{text:'not a text'}],[0,{bold:true}],[1,{text:3}],[1,{bold:1}],[1,{fill:'url(example)'}],
  [1,{opacity:NaN}],[1,{opacity:Infinity}],[1,{opacity:'0.3'}],[1,{opacity:1.01}],[1,{opacity:-.01}],
  [1,{fill:'#abc',text:'bad\u202e'}],[1,{text:'a\u0000'}],[1,{text:'x'.repeat(2049)}],[1,{text:'\ud800'}],
  [1,{actions:[]}],[1,{pointIds:['other']}],[1,{bindings:[]}],[1,{'style.fill':'#123'}],
  [1,JSON.parse('{"__proto__":{"bold":true}}')],[1,null],[-1,{}],[2,{}],[.5,{}]
 ]){
  assert.equal(configureStaticInstance(doc,index,patch).ok,false)
  assert.deepEqual(doc,before)
 }
 for(const extra of [{pipeTopology:{from:'x'}},{bindings:[{}]},{actions:[{}]}]){
   const unsafe=structuredClone(doc)
   Object.assign(unsafe.objects[0],extra)
   assert.equal(configureStaticInstance(unsafe,1,{text:'valid'}).ok,false)
 }
})
