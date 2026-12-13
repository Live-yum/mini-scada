import { test } from 'vitest'
import assert from 'node:assert/strict'
import {groupObjects, groupParentIdentity, ungroupIssue, ungroupObject} from '../src/shared/scene/model/sceneGroup'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

const scene=()=>({schemaVersion:1,mode:'editable',canvas:{width:800,height:600},layers:[{id:'main'}],objects:[
 {id:'a',type:'rect',layerId:'main',z:0,transform:[1,0,0,1,10,20],geometry:{width:100,height:50},style:{fill:'#fff'},bindings:[],actions:[]},
 {id:'b',type:'ellipse',layerId:'main',z:1,transform:[1,0,0,1,200,20],geometry:{width:80,height:40},style:{fill:'#0f0'},bindings:[],actions:[]},
]})

test('groupObjects adds an identity group and parents the children',()=>{
 const original=scene()
 const result=groupObjects(original,['a','b'],'group-12345678')
 assert.ok(result)
 assert.equal(result.scene.objects.length,3)
 const group=result.scene.objects[2]
 assert.equal(group.type,'group')
 assert.equal(group.id,'group-12345678')
 assert.deepEqual(group.transform,[1,0,0,1,0,0])
 assert.equal(group.layerId,'main')
 assert.equal(group.z,2)
 assert.equal(result.scene.objects[0].parentId,'group-12345678')
 assert.equal(result.scene.objects[1].parentId,'group-12345678')
 assert.equal(original.objects[0].parentId,undefined)
 assert.equal(original.objects.length,2)
})

test('groupObjects rejects invalid selections',()=>{
 assert.equal(groupObjects(null,['a','b'],'group-12345678'),null)
 assert.equal(groupObjects(scene(),['a'],'group-12345678'),null)
 assert.equal(groupObjects(scene(),['a','missing'],'group-12345678'),null)
 assert.equal(groupObjects(scene(),['a','b'],'bad'),null)
 const nested={...scene(),objects:[{id:'a',type:'rect',layerId:'main',parentId:'x',transform:[1,0,0,1,0,0],geometry:{width:1,height:1},style:{}},{id:'b',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:1,height:1},style:{}}]}
 assert.equal(groupObjects(nested,['a','b'],'group-12345678'),null)
})

test('ungroupObject removes the group and releases its children only',()=>{
 const grouped=groupObjects(scene(),['a','b'],'group-12345678').scene
 const result=ungroupObject(grouped,'group-12345678')
 assert.ok(result)
 assert.equal(result.scene.objects.length,2)
 assert.deepEqual(result.childIds.sort(),['a','b'])
 assert.equal(result.scene.objects[0].parentId,undefined)
 const other={...grouped,objects:[...grouped.objects,{id:'c',type:'rect',layerId:'main',parentId:'other-group',transform:[1,0,0,1,0,0],geometry:{width:1,height:1},style:{}}]}
 assert.equal(ungroupObject(other,'group-12345678').scene.objects.find(o=>o.id==='c').parentId,'other-group')
 assert.equal(ungroupObject(scene(),'group-12345678'),null)
 assert.equal(ungroupObject(grouped,'missing'),null)
})

test('groupParentIdentity only accepts identity organisational groups',()=>{
 const grouped=groupObjects(scene(),['a','b'],'group-12345678').scene
 assert.equal(groupParentIdentity(grouped,'group-12345678'),true)
 const moved={...grouped,objects:grouped.objects.map(o=>o.id==='group-12345678'?{...o,transform:[1,0,0,1,50,0]}:o)}
 assert.equal(groupParentIdentity(moved,'group-12345678'),false)
 assert.equal(groupParentIdentity(grouped,'missing'),false)
 assert.equal(groupParentIdentity(null,'group-12345678'),false)
})

test('identity groups do not change runtime matrices',()=>{
 const grouped=groupObjects(scene(),['a','b'],'group-12345678').scene
 const model=buildSceneModel(grouped,{},false)
 assert.ok(model)
 assert.equal(model.shapes.length,2)
 const shape=model.shapes.find(item=>item.id==='a')
 assert.ok(shape)
 assert.deepEqual(shape.matrix,[1,0,0,1,10,20])
 assert.equal(model.issues.length,0)
})

test('ungroup preserves nested world transforms and reconnects the former grandparent',()=>{
 const group=(id,transform,parentId)=>({id,type:'group',layerId:'main',transform,geometry:{width:0,height:0},style:{},bindings:[],actions:[],...(parentId?{parentId}:{})})
 const leaf={...scene().objects[0],parentId:'inner',bindings:[{property:'fill',op:'enumColor',pointIds:['a'.repeat(32)],params:{true:'#00ff00',false:'#ff0000'}}]}
 const original={...scene(),objects:[group('outer',[0,1,-1,0,300,20]),group('inner',[2,0,0,3,40,50],'outer'),leaf]}
 const before=buildSceneModel(original,{},false)
 const result=ungroupObject(original,'inner')
 assert.ok(result)
 const after=buildSceneModel(result.scene,{},false)
 assert.deepEqual(after.shapes.map(shape=>[shape.id,shape.matrix]),before.shapes.map(shape=>[shape.id,shape.matrix]))
 const released=result.scene.objects.find(object=>object.id==='a')
 assert.equal(released.parentId,'outer')
 assert.deepEqual(released.transform,[2,0,0,3,60,110])
 assert.deepEqual(released.bindings,leaf.bindings)
 assert.equal(original.objects[2].parentId,'inner','input document stays unchanged')
 assert.equal(original.objects.length,3)
})

test('ungroup transfers static visibility and multiplicative opacity without double-transforming descendants',()=>{
 const original={...scene(),objects:[
  {id:'container',type:'group',layerId:'main',transform:[0,1,-1,0,80,90],geometry:{width:0,height:0},style:{opacity:0.5},visible:false,bindings:[],actions:[]},
  {id:'child-group',type:'group',parentId:'container',layerId:'main',transform:[1,0,0,1,10,20],geometry:{width:0,height:0},style:{opacity:0.4},bindings:[],actions:[]},
  {...scene().objects[0],parentId:'child-group',style:{fill:'#ffffff',opacity:0.6}},
 ]}
 const before=buildSceneModel(original,{},false)
 const result=ungroupObject(original,'container')
 assert.ok(result)
 const child=result.scene.objects.find(object=>object.id==='child-group')
 assert.equal(child.parentId,undefined)
 assert.equal(child.visible,false)
 assert.equal(child.style.opacity,0.2)
 assert.equal(result.scene.objects.find(object=>object.id==='a').parentId,'child-group')
 const after=buildSceneModel(result.scene,{},false)
 assert.deepEqual(after.shapes[0].matrix,before.shapes[0].matrix)
 assert.equal(after.shapes[0].visible,before.shapes[0].visible)
 assert.equal(after.shapes[0].style.opacity,before.shapes[0].style.opacity)
})

test('ungroup rejects lost dynamic semantics, lock bypasses, unknown style and invalid transforms atomically',()=>{
 const grouped=groupObjects(scene(),['a','b'],'group-12345678').scene
 for(const patch of [{locked:true},{bindings:[{property:'visible',op:'bool',pointIds:['p']}]},{actions:[{type:'back'}]},{style:{customEffect:true}},{transform:[1e7,0,0,1e7,0,0]}]){
  const source={...grouped,objects:grouped.objects.map(object=>object.type==='group'?{...object,...patch}:object)}
  const snapshot=JSON.stringify(source)
  assert.equal(ungroupObject(source,'group-12345678'),null,JSON.stringify(patch))
  assert.ok(ungroupIssue(source,'group-12345678'))
  assert.equal(JSON.stringify(source),snapshot)
 }
 const childLocked={...grouped,objects:grouped.objects.map(object=>object.id==='a'?{...object,locked:true}:object)}
 assert.equal(ungroupObject(childLocked,'group-12345678'),null)
 const layerLocked={...grouped,layers:[{id:'main',locked:true}]}
 assert.equal(ungroupObject(layerLocked,'group-12345678'),null)
})

test('grouping accepts null root parents but refuses different or locked layers',()=>{
 const base=scene()
 base.objects.forEach(object=>object.parentId=null)
 assert.ok(groupObjects(base,['a','b'],'group-12345678'))
 base.layers.push({id:'other'})
 base.objects[1].layerId='other'
 assert.equal(groupObjects(base,['a','b'],'group-12345678'),null)
 base.objects[1].layerId='main'
 base.layers[0].locked=true
 assert.equal(groupObjects(base,['a','b'],'group-12345678'),null)
})

test('authoring three group levels preserves geometry, bindings and published world placement',()=>{
 const original=scene()
 original.objects.push({...original.objects[1],id:'c',z:2},{...original.objects[1],id:'d',z:3})
 const leaf=original.objects[0]
 leaf.bindings=[{property:'fill',op:'enumColor',pointIds:['a'.repeat(32)],params:{trueColor:'#118844',falseColor:'#771100',unknownColor:'#555555'}}]
 const first=groupObjects(original,['a','b'],'group-level001').scene
 const second=groupObjects(first,['group-level001','c'],'group-level002').scene
 const third=groupObjects(second,['group-level002','d'],'group-level003').scene
 const find=(drawing,id)=>drawing.objects.find(o=>o.id===id)
 assert.equal(find(third,'a').parentId,'group-level001')
 assert.equal(find(third,'group-level001').parentId,'group-level002')
 assert.equal(find(third,'group-level002').parentId,'group-level003')
 assert.equal(find(third,'a').bindings,leaf.bindings)
 const world=drawing=>buildSceneModel(drawing,{},false).shapes.map(o=>[o.id,o.matrix])
 assert.deepEqual(world(third),world(original))
 const released=ungroupObject(third,'group-level001').scene
 assert.equal(find(released,'a').parentId,'group-level002')
 assert.deepEqual(world(released),world(third))
 assert.equal(find(original,'a').parentId,undefined)
})

test('grouping siblings inside a parent leaves world positions unchanged and rejects unsafe trees',()=>{
 const grouped=groupObjects(scene(),['a','b'],'group-outer001').scene
 const outer=grouped.objects.find(o=>o.id==='group-outer001')
 outer.transform=[0,1,-1,0,350,0]
 const nested=groupObjects(grouped,['a','b'],'group-inner001').scene
 assert.equal(nested.objects.find(o=>o.id==='group-inner001').parentId,'group-outer001')
 const world=drawing=>buildSceneModel(drawing,{},false).shapes.map(o=>o.matrix)
 assert.deepEqual(world(nested),world(grouped))
 assert.equal(groupObjects(grouped,['a','group-outer001'],'group-fail0001'),null)
 outer.locked=true
 assert.equal(groupObjects(grouped,['a','b'],'group-fail0002'),null)
 outer.locked=false
 outer.parentId='a'
 assert.equal(groupObjects(grouped,['a','b'],'group-fail0003'),null)
 assert.equal(groupObjects({...grouped,objects:[...grouped.objects,{...outer}]},['a','b'],'group-fail0004'),null)
})
