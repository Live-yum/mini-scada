import { test } from 'vitest'
import assert from 'node:assert/strict'
import { createEditorClipboard, editorClipboardSize, pasteEditorClipboard, planEditorClipboardPaste } from '../src/features/screens/editor/editorClipboard'
import { buildSceneModel } from '../src/shared/scene/model/sceneModel'
import { groupObjects } from '../src/shared/scene/model/sceneGroup'
import { deletableSelectionIDs, objectEditable } from '../src/features/screens/editor/editorCapabilities'

const shape=(id,layerId='source',z=0)=>({id,type:'rect',layerId,z,transform:[1,0,0,1,30,40],geometry:{width:20,height:10},style:{fill:'#123456'},bindings:[],actions:[]})
const scene=()=>({schemaVersion:1,mode:'editable',canvas:{width:640,height:480},layers:[{id:'source'}],assets:[],objects:[shape('a'),shape('b','source',2)]})

test('copy detaches organizational parents while preserving static inherited appearance',()=>{
 const original=scene()
 original.objects=[
  {id:'group',type:'group',layerId:'source',transform:[1,0,0,1,0,0],geometry:{width:0,height:0},style:{opacity:0.5},visible:false,bindings:[],actions:[]},
  {...shape('a'),parentId:'group',style:{fill:'#123456',opacity:0.4}},
 ]
 const before=JSON.stringify(original)
 const copied=createEditorClipboard(original,['a'],'first')
 assert.equal(copied.ok,true)
 assert.equal(editorClipboardSize(copied.snapshot),1)
 const pasted=pasteEditorClipboard(original,copied.snapshot,['copy-a'],'first',0)
 assert.equal(pasted.ok,true)
 const copy=pasted.scene.objects.find(object=>object.id==='copy-a')
 assert.equal(copy.parentId,undefined)
 assert.equal(copy.visible,false)
 assert.equal(copy.style.opacity,0.2)
 const model=buildSceneModel(pasted.scene,{},false)
 assert.deepEqual(model.shapes.find(object=>object.id==='copy-a').matrix,model.shapes.find(object=>object.id==='a').matrix)
 assert.equal(JSON.stringify(original),before)
 copy.geometry.width=100
 assert.equal(original.objects[1].geometry.width,20,'clipboard is an isolated snapshot')
})

test('cross-drawing paste resolves destination layers and preserves stacking, with no dangling parent IDs',()=>{
 const source=scene()
 source.layers.push({id:'overlay'})
 source.objects.push({...shape('top','overlay',-100),parentId:null})
 const copied=createEditorClipboard(source,['top','b','a'],'first')
 assert.equal(copied.ok,true)
 const target={...scene(),layers:[{id:'locked',locked:true},{id:'hidden',visible:false},{id:'destination'}],objects:[shape('old','destination',90)]}
 const before=JSON.stringify(target)
 const pasted=pasteEditorClipboard(target,copied.snapshot,['new-a','new-b','new-top'],'second')
 assert.equal(pasted.ok,true)
 const copies=pasted.scene.objects.slice(1)
 assert.deepEqual(copies.map(object=>object.layerId),['destination','destination','destination'])
 assert.deepEqual(copies.map(object=>object.z),[91,92,93])
 assert.deepEqual(copies.map(object=>object.transform.slice(4)),[[42,52],[42,52],[42,52]])
 assert.ok(copies.every(object=>object.parentId===undefined))
 assert.equal(JSON.stringify(target),before)
 assert.equal(buildSceneModel(pasted.scene,{},false).shapes.length,4)
})

test('a selection containing a locked object or an inherited binding fails as one operation',()=>{
 const source=scene()
 source.objects[1].locked=true
 assert.equal(createEditorClipboard(source,['a','b']).ok,false)
 assert.equal(source.objects.length,2)
 source.objects=[
  {id:'group',type:'group',layerId:'source',transform:[1,0,0,1,0,0],geometry:{width:0,height:0},style:{},bindings:[{property:'visible',op:'bool',pointIds:['a'.repeat(32)]}],actions:[]},
  {...shape('a'),parentId:'group'},
 ]
 const result=createEditorClipboard(source,['a'])
 assert.equal(result.ok,false)
 assert.match(result.error,/父组包含绑定或动作/)
})

test('paste rejects missing image declarations, collisions and malformed references without mutating the draft',()=>{
 const hash='a'.repeat(64)
 const source={...scene(),assets:[{hash,kind:'image',mime:'image/png'}],objects:[{...shape('image'),type:'image',geometry:{assetHash:hash,width:20,height:20}}]}
 const copied=createEditorClipboard(source,['image'],'source-screen')
 assert.equal(copied.ok,true)
 const target=scene(),before=JSON.stringify(target)
 const missing=pasteEditorClipboard(target,copied.snapshot,['pasted'],'other-screen')
 assert.equal(missing.ok,false)
 assert.match(missing.error,/图片资源/)
 assert.equal(JSON.stringify(target),before)
 target.assets=source.assets
 assert.equal(pasteEditorClipboard(target,copied.snapshot,['pasted'],'other-screen').ok,true)
 assert.equal(pasteEditorClipboard(target,copied.snapshot,['a'],'other-screen').ok,false)
 const bad=JSON.parse(copied.snapshot)
 bad.objects[0].parentId='missing-source-parent'
 assert.equal(pasteEditorClipboard(target,JSON.stringify(bad),['pasted'],'other-screen').ok,false)
 assert.equal(editorClipboardSize('not-json'),0)
})

test('paste refuses empty and duplicate IDs, overflow, and an unavailable editable target layer',()=>{
 const source=scene()
 const copied=createEditorClipboard(source,['a','b'],'first')
 assert.equal(copied.ok,true)
 for(const ids of [[],['one'],['dup','dup'],['','valid']]) assert.equal(pasteEditorClipboard(source,copied.snapshot,ids,'first').ok,false)
 const noLayer={...source,layers:[{id:'source',locked:true}]}
 assert.equal(pasteEditorClipboard(noLayer,copied.snapshot,['c','d'],'first').ok,false)
 assert.equal(pasteEditorClipboard(source,copied.snapshot,['c','d'],'first',1e20).ok,false)
 const full={...source,objects:Array.from({length:100000},(_,index)=>shape('existing-'+index))}
 assert.equal(pasteEditorClipboard(full,copied.snapshot,['c','d'],'first').ok,false)
 assert.equal(full.objects.length,100000)
})

test('plan gives only detached additions and allocates IDs after the input is validated',()=>{
 const target=scene()
 const before=JSON.stringify(target)
 const copied=createEditorClipboard(target,['a','b'],'same')
 const calls=[]
 const allocate=count=>{calls.push(count);return ['copy-a','copy-b']}
 assert.equal(planEditorClipboardPaste(target,'invalid',allocate,'same').ok,false)
 const plan=planEditorClipboardPaste(target,copied.snapshot,allocate,'same',0)
 assert.equal(plan.ok,true)
 assert.deepEqual(calls,[2])
 assert.deepEqual(plan.objects.map(o=>[o.id,o.transform.slice(4)]),[['copy-a',[30,40]],['copy-b',[30,40]]])
 plan.objects[0].geometry.width=99
 assert.equal(JSON.stringify(target),before)
})

test('a copied three-level group rebinds all child IDs and stays detached and editable',()=>{
 const first=scene()
 first.objects.push(shape('c','source',3),shape('d','source',4))
 const a=groupObjects(first,['a','b'],'group-copy0001').scene
 const b=groupObjects(a,['group-copy0001','c'],'group-copy0002').scene
 const c=groupObjects(b,['group-copy0002','d'],'group-copy0003').scene
 const snapshot=createEditorClipboard(c,['group-copy0003','a'],'one')
 assert.ok(snapshot.ok)
 assert.equal(snapshot.count,7,'dedup a leaf selected along with its ancestor')
 assert.equal(editorClipboardSize(snapshot.snapshot),7)
 const target={...scene(),layers:[{id:'destination'}],objects:[shape('untouched','destination')]}
 const ids=Array.from({length:7},(_,index)=>'fresh-'+index)
 const data=JSON.parse(snapshot.snapshot)
 const mapping=new Map(data.objects.map((object,index)=>[object.id,ids[index]]))
 const result=pasteEditorClipboard(target,snapshot.snapshot,ids,'two',12)
 assert.ok(result.ok)
 const copied=result.scene.objects.slice(1)
 assert.equal(copied.length,7)
 assert.equal(result.scene.objects[0],target.objects[0])
 for (let i=0;i<copied.length;i++){
  const before=data.objects[i],after=copied[i]
  assert.equal(after.layerId,'destination')
  assert.equal(after.parentId,before.parentId===undefined?undefined:mapping.get(before.parentId))
  if(before.type==='group')assert.deepEqual(after.transform,[1,0,0,1,0,0])
  else {assert.deepEqual(after.transform.slice(4),[42,52]);assert.equal(objectEditable(result.scene,after),true)}
 }
 const list=deletableSelectionIDs(result.scene,[mapping.get('group-copy0003'),mapping.get('a')])
 assert.deepEqual(new Set(list),new Set(ids),'deletion includes the complete tree exactly once')
 copied.find(o=>o.id===mapping.get('a')).locked=true
 assert.equal(deletableSelectionIDs(result.scene,[mapping.get('group-copy0003')]),null)
 assert.equal(createEditorClipboard(result.scene,[mapping.get('group-copy0003')]).ok,false)
 data.objects.find(o=>o.id==='group-copy0003').parentId='group-copy0001'
 assert.equal(editorClipboardSize(JSON.stringify(data)),0,'clipboard cannot contain a cycle')
})
