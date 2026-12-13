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
