import { test } from 'vitest'
import assert from 'node:assert/strict'
import {alignObjectToCanvas, cloneObjectForDuplicate, instantiateClipboard, instantiateClipboardList, isDeleteShortcut, moveLayerOrder, moveObjectCenterTo, objectCenter, objectDisplayOrigin, objectPivot, objectPivotPoint, moveObjectPivot, resetObjectPivot, reorderObjectZ, rotateObjectTo, pointerRotation, resizeHandlePosition, resizeObject, resizeRotatedObject, rotationDegrees, rotationHandlePosition, scaleSelection, selectionBounds, selectionBoxes, setLayerFlag, setObjectFlag, setObjectPivotPercent, toggleSelection, translateObjectBy, translateSelection} from '../src/features/screens/editor/editorOperations'
import {objectDisplayBox} from '../src/features/screens/editor/editorCapabilities'

const source={id:'a',type:'rect',layerId:'main',z:0,transform:[1,0,0,1,30,30],geometry:{width:10,height:10},style:{fill:'#123456'},bindings:[]}

test('duplicate inserts a deep copy after the source with a bounded offset', () => {
  const objects=[{...source,id:'before'},source,{...source,id:'after'}]
  const result=cloneObjectForDuplicate(objects,'a','copy')
  assert.ok(result)
  assert.deepEqual(result.objects.map(o=>o.id),['before','a','copy','after'])
  assert.equal(result.object.id,'copy')
  assert.deepEqual(result.object.transform,[1,0,0,1,42,42])
  result.object.geometry.width=99
  assert.equal(source.geometry.width,10)
  assert.equal(objects[1].id,'a')
})

test('duplicate rejects missing ids and id collisions', () => {
  assert.equal(cloneObjectForDuplicate([source],'missing','copy'),null)
  assert.equal(cloneObjectForDuplicate([source],'a','a'),null)
  assert.equal(cloneObjectForDuplicate([source],'a',''),null)
  assert.equal(cloneObjectForDuplicate(null,'a','copy'),null)
})

test('z-order moves within one layer and clamps at the ends', () => {
  const objects=[
    {id:'low',layerId:'main',z:0},
    {id:'mid',layerId:'main',z:1},
    {id:'high',layerId:'main',z:2},
    {id:'other',layerId:'overlay',z:0}
  ]
  const up=reorderObjectZ(objects,'mid',1)
  assert.equal(up.changed,true)
  assert.deepEqual(up.objects.map(o=>[o.id,o.z]),[['low',0],['mid',2],['high',1],['other',0]])
  const down=reorderObjectZ(up.objects,'mid',-1)
  assert.deepEqual(down.objects.map(o=>[o.id,o.z]),[['low',0],['mid',1],['high',2],['other',0]])
  assert.equal(reorderObjectZ(objects,'low',-1).changed,false)
  assert.equal(reorderObjectZ(objects,'high',1).changed,false)
  assert.equal(reorderObjectZ(objects,'missing',1).changed,false)
  assert.equal(reorderObjectZ(objects,'mid',0).changed,false)
  assert.equal(objects[1].z,1)
})

test('z-order ties are broken by array position deterministically', () => {
  const objects=[{id:'x',layerId:'main',z:1},{id:'y',layerId:'main',z:1},{id:'z',layerId:'main',z:1}]
  const result=reorderObjectZ(objects,'y',1)
  assert.deepEqual(result.objects.map(o=>o.id),['x','y','z'])
  assert.deepEqual(result.objects.map(o=>o.z),[0,2,1])
})

test('delete shortcut applies only outside form fields and without modifiers', () => {
  assert.equal(isDeleteShortcut({key:'Delete',target:{tagName:'DIV'}}),true)
  assert.equal(isDeleteShortcut({key:'Backspace',target:{tagName:'CANVAS'}}),true)
  for(const target of [{tagName:'INPUT'},{tagName:'TEXTAREA'},{tagName:'SELECT'},{tagName:'DIV',isContentEditable:true}]){
    assert.equal(isDeleteShortcut({key:'Delete',target}),false)
  }
  assert.equal(isDeleteShortcut({key:'Delete',target:{tagName:'DIV'},ctrlKey:true}),false)
  assert.equal(isDeleteShortcut({key:'Delete',target:{tagName:'DIV'},metaKey:true}),false)
  assert.equal(isDeleteShortcut({key:'a',target:{tagName:'DIV'}}),false)
  assert.equal(isDeleteShortcut(null),false)
  assert.equal(isDeleteShortcut({}),false)
})

test('clipboard paste creates isolated objects with a fresh id and offset', () => {
  const source={id:'a',type:'rect',layerId:'main',z:1,transform:[1,0,0,1,30,40],geometry:{width:10,height:20},style:{fill:'#123456'},bindings:[]}
  const snapshot=JSON.stringify(source)
  const clone=instantiateClipboard(snapshot,'copy')
  assert.ok(clone)
  assert.equal(clone.id,'copy')
  assert.deepEqual(clone.transform,[1,0,0,1,42,52])
  clone.geometry.width=99
  assert.equal(source.geometry.width,10)
  assert.equal(JSON.parse(snapshot).geometry.width,10)
  assert.equal(instantiateClipboard(snapshot,'copy2',5).transform[4],35)
})

test('clipboard paste rejects invalid snapshots', () => {
  assert.equal(instantiateClipboard('','copy'),null)
  assert.equal(instantiateClipboard('not-json','copy'),null)
  assert.equal(instantiateClipboard('[]','copy'),null)
  assert.equal(instantiateClipboard('null','copy'),null)
  assert.equal(instantiateClipboard(JSON.stringify({id:'a'}),''),null)
  assert.equal(instantiateClipboard(null,'copy'),null)
})

test('canvas alignment positions axis-aligned objects without rotation or scale', () => {
  const object={id:'a',type:'rect',layerId:'main',z:0,transform:[1,0,0,1,30,40],geometry:{width:40,height:20},style:{},bindings:[]}
  const aligned=(axis,position,width=200,height=100)=>{const next=alignObjectToCanvas(object,width,height,axis,position);return next?next.transform.slice(4):null}
  assert.deepEqual(aligned('x','left'),[0,40])
  assert.deepEqual(aligned('x','center'),[80,40])
  assert.deepEqual(aligned('x','right'),[160,40])
  assert.deepEqual(aligned('y','top'),[30,0])
  assert.deepEqual(aligned('y','middle'),[30,40])
  assert.deepEqual(aligned('y','bottom'),[30,80])
  assert.deepEqual(object.transform.slice(4),[30,40])
})

test('canvas alignment rejects unsupported geometry and rotation/scale', () => {
  const base={id:'a',type:'rect',layerId:'main',transform:[1,0,0,1,30,40],geometry:{width:40,height:20},style:{}}
  assert.equal(alignObjectToCanvas(base,200,100,'x','left').transform[4],0)
  assert.equal(alignObjectToCanvas(base,200,100,'z','left'),null)
  assert.equal(alignObjectToCanvas(base,200,100,'x','top'),null)
  assert.equal(alignObjectToCanvas({...base,transform:[2,0,0,2,0,0]},200,100,'x','left'),null)
  assert.equal(alignObjectToCanvas({...base,transform:[1,0,0,1,0]},200,100,'x','left'),null)
  assert.equal(alignObjectToCanvas({...base,geometry:{width:500,height:20}},200,100,'x','left'),null)
  assert.equal(alignObjectToCanvas({...base,geometry:{width:-1,height:20}},200,100,'x','left'),null)
  assert.equal(alignObjectToCanvas(base,0,100,'x','left'),null)
  assert.equal(alignObjectToCanvas(null,200,100,'x','left'),null)
})


test('layer flags preserve the rest of the scene and report meaningful changes', () => {
  const scene={canvas:{width:100,height:100},layers:[{id:'main',label:'Main'},{id:'overlay',visible:true,locked:false}],objects:[{id:'a'}]}
  const locked=setLayerFlag(scene,'main','locked',true)
  assert.equal(locked.changed,true)
  assert.equal(locked.scene.layers[0].locked,true)
  assert.equal(locked.scene.layers[0].label,'Main')
  assert.equal(locked.scene.layers[1],scene.layers[1])
  assert.equal(locked.scene.objects,scene.objects)
  assert.equal(scene.layers[0].locked,undefined)
  assert.equal(setLayerFlag(scene,'main','visible',true).changed,false)
  assert.equal(setLayerFlag(scene,'main','visible',false).changed,true)
  assert.equal(setLayerFlag(scene,'overlay','locked',false).changed,false)
  assert.equal(setLayerFlag(scene,'main','hidden',true),null)
  assert.equal(setLayerFlag(scene,'missing','visible',false),null)
  assert.equal(setLayerFlag(null,'main','visible',false),null)
  const visible=setLayerFlag(scene,'overlay','visible',false)
  assert.deepEqual(visible.scene.layers.map(l=>l.visible),[undefined,false])
})

test('layer order moves and clamps without mutating the source array', () => {
  const layers=[{id:'a'},{id:'b'},{id:'c'}]
  const up=moveLayerOrder(layers,'b',1)
  assert.equal(up.changed,true)
  assert.deepEqual(up.layers.map(l=>l.id),['a','c','b'])
  assert.deepEqual(layers.map(l=>l.id),['a','b','c'])
  assert.deepEqual(moveLayerOrder(up.layers,'b',-1).layers.map(l=>l.id),['a','b','c'])
  assert.equal(moveLayerOrder(layers,'a',-1).changed,false)
  assert.equal(moveLayerOrder(layers,'c',1).changed,false)
  assert.equal(moveLayerOrder(layers,'missing',1).changed,false)
  assert.equal(moveLayerOrder(layers,'a',0).changed,false)
})


test('selection toggles additively and replaces without mutating input', () => {
  const current=['a','b']
  assert.deepEqual(toggleSelection(current,'c',false),{ids:['c'],added:true})
  assert.deepEqual(toggleSelection(current,'b',false),{ids:['b'],added:false})
  assert.deepEqual(toggleSelection(current,'c',true),{ids:['a','b','c'],added:true})
  assert.deepEqual(toggleSelection(current,'a',true),{ids:['b'],added:false})
  assert.deepEqual(toggleSelection(undefined,'a',true),{ids:['a'],added:true})
  assert.deepEqual(toggleSelection(current,'',true),{ids:['a','b'],added:false})
  assert.deepEqual(current,['a','b'])
})

test('multi-object clipboard paste clones each object with fresh ids and offsets', () => {
  const items=[{id:'a',type:'rect',transform:[1,0,0,1,10,20],geometry:{width:5,height:5}},{id:'b',type:'text',transform:[1,0,0,1,30,40],geometry:{text:'x'}}]
  const clones=instantiateClipboardList(JSON.stringify(items),['copy-a','copy-b'])
  assert.ok(clones)
  assert.deepEqual(clones.map(item=>item.id),['copy-a','copy-b'])
  assert.deepEqual(clones.map(item=>item.transform.slice(4)),[[22,32],[42,52]])
  clones[0].geometry.width=99
  assert.equal(items[0].geometry.width,5)
  assert.deepEqual(instantiateClipboardList(JSON.stringify(items),['copy-a','copy-b'],5).map(item=>item.transform[4]),[15,35])
})

test('multi-object clipboard paste rejects mismatched or oversized snapshots', () => {
  const items=[{id:'a',transform:[1,0,0,1,0,0]},{id:'b',transform:[1,0,0,1,0,0]}]
  assert.equal(instantiateClipboardList(JSON.stringify(items),['one']),null)
  assert.equal(instantiateClipboardList(JSON.stringify(items),[]),null)
  assert.equal(instantiateClipboardList(JSON.stringify(items),['dup','dup']),null)
  assert.equal(instantiateClipboardList('not-json',['x']),null)
  assert.equal(instantiateClipboardList(null,['x']),null)
  const tooMany=Array.from({length:101},(_,i)=>({id:String(i)}))
  assert.equal(instantiateClipboardList(JSON.stringify(tooMany),Array.from({length:101},(_,i)=>'n'+i)),null)
  assert.equal(instantiateClipboardList(JSON.stringify([null]),['x']),null)
})


test('rotationDegrees reads pure rotation matrices only', () => {
  assert.equal(rotationDegrees([1,0,0,1,10,20]),0)
  assert.equal(rotationDegrees([0,1,-1,0,10,20]),90)
  assert.equal(rotationDegrees([-1,0,0,-1,10,20]),180)
  assert.equal(rotationDegrees([0,-1,1,0,10,20]),270)
  for(const bad of [[2,0,0,2,0,0],[0,2,-2,0,0,0],[1,1,0,1,0,0],[1,0,0,1,0],[1,0,0,NaN,0,0],null]){
    assert.equal(rotationDegrees(bad),null)
  }
})

test('rotation helpers preserve the geometric centre', () => {
  const object={id:'a',type:'rect',transform:[1,0,0,1,10,20],geometry:{width:100,height:50}}
  assert.deepEqual(objectCenter(object),{x:60,y:45})
  const rotated=rotateObjectTo(object,90)
  assert.deepEqual(rotated.transform,[0,1,-1,0,85,-5])
  assert.deepEqual(objectCenter(rotated),{x:60,y:45})
  const back=rotateObjectTo(rotated,0)
  assert.deepEqual(back.transform,[1,0,0,1,10,20])
  assert.equal(rotationDegrees(rotateObjectTo(object,-90).transform),270)
  assert.deepEqual(objectDisplayOrigin(rotated),{x:10,y:20})
  const moved=moveObjectCenterTo(rotated,200,100)
  assert.deepEqual(objectCenter(moved),{x:200,y:100})
  assert.equal(rotationDegrees(moved.transform),90)
  assert.equal(objectCenter({transform:[2,0,0,2,0,0],geometry:{width:10,height:10}}),null)
  assert.equal(rotateObjectTo(object,Infinity),null)
  assert.equal(moveObjectCenterTo(object,NaN,0),null)
})


test('selectionBoxes returns display outlines for valid selected objects', () => {
  const objects=[
    {id:'a',transform:[1,0,0,1,10,20],geometry:{width:100,height:50}},
    {id:'b',transform:[0,1,-1,0,85,-5],geometry:{width:100,height:50}},
    {id:'c',transform:[1,0,0,1,5,5],geometry:{width:20,height:10,points:[{x:0,y:0},{x:20,y:10}]}},
    {id:'bad-geometry',transform:[1,0,0,1,0,0],geometry:{width:0,height:10}},
    {id:'bad-transform',transform:[2,0,0,2,0,0],geometry:{width:10,height:10}}
  ]
  const boxes=selectionBoxes(objects,['a','b','c','bad-geometry','bad-transform','missing'])
  assert.deepEqual(boxes.map(b=>b.id),['a','b','c'])
  assert.deepEqual(boxes[0],{id:'a',x:10,y:20,width:100,height:50,rotation:0})
  assert.deepEqual(boxes[1],{id:'b',x:10,y:20,width:100,height:50,rotation:90})
  assert.equal(boxes[2].rotation,0)
  assert.deepEqual(selectionBoxes(objects,[]),[])
  assert.deepEqual(selectionBoxes(null,['a']),[])
})


test('resizeObject updates geometry while preserving origin and other fields', () => {
  const object={id:'a',type:'rect',transform:[1,0,0,1,10,20],geometry:{width:100,height:50},style:{fill:'#fff'}}
  const resized=resizeObject(object,220,80)
  assert.deepEqual(resized.geometry,{width:220,height:80})
  assert.deepEqual(resized.transform,[1,0,0,1,10,20])
  assert.equal(resized.style,object.style)
  assert.equal(resized.id,'a')
  assert.equal(object.geometry.width,100)
  assert.equal(resizeObject(object,1.23456,2.34567).geometry.width,1.235)
  for(const [w,h] of [[0,10],[10,0],[-1,10],[100001,10],[NaN,10],[10,Infinity]]){
    assert.equal(resizeObject(object,w,h),null)
  }
  assert.equal(resizeObject(null,10,10),null)
  assert.equal(resizeObject({id:'x'},10,10),null)
})


test('rotationHandlePosition follows the object rotation', () => {
  const object={id:'a',transform:[1,0,0,1,10,20],geometry:{width:100,height:50}}
  assert.deepEqual(rotationHandlePosition(object),{x:60,y:4,centerX:60,centerY:45,angle:0})
  const rotated={...object,transform:[0,1,-1,0,85,-5]}
  assert.deepEqual(rotationHandlePosition(rotated),{x:101,y:45,centerX:60,centerY:45,angle:90})
  assert.equal(rotationHandlePosition({transform:[2,0,0,2,0,0],geometry:{width:10,height:10}}),null)
  assert.equal(rotationHandlePosition(null),null)
})

test('pointerRotation maps pointer direction onto clockwise degrees', () => {
  const object={id:'a',transform:[1,0,0,1,10,20],geometry:{width:100,height:50}}
  assert.equal(rotationDegrees(pointerRotation(object,60,4).transform),0)
  assert.equal(rotationDegrees(pointerRotation(object,61,45).transform),90)
  assert.equal(rotationDegrees(pointerRotation(object,60,86).transform),180)
  assert.equal(rotationDegrees(pointerRotation(object,59,45).transform),270)
  const rotated={...object,transform:[0,1,-1,0,85,-5]}
  assert.equal(rotationDegrees(pointerRotation(rotated,101,45).transform),90)
  assert.equal(pointerRotation(object,60,45),null)
  assert.equal(pointerRotation(object,NaN,45),null)
  assert.equal(pointerRotation(null,1,1),null)
})


test('translateSelection moves every selected finite transform including mirror/scale/shear',() => {
  const objects=[
    {id:'a',transform:[1,0,0,1,10,20],geometry:{width:10,height:10}},
    {id:'b',transform:[0,1,-1,0,85,-5],geometry:{width:10,height:10}},
    {id:'c',transform:[1,0,0,1,0,0],geometry:{width:10,height:10}}
  ]
  const result=translateSelection(objects,['a','b'],5,-3)
  assert.equal(result.changed,true)
  assert.deepEqual(result.objects[0].transform,[1,0,0,1,15,17])
  assert.deepEqual(result.objects[1].transform,[0,1,-1,0,90,-8])
  assert.equal(result.objects[2].transform,objects[2].transform)
  assert.deepEqual(objects[0].transform,[1,0,0,1,10,20])
  assert.deepEqual(translateSelection(objects,['a'],0,0),{objects,changed:false})
  assert.equal(translateSelection(objects,['a'],Infinity,0).changed,false)
  assert.equal(translateSelection(objects,[],5,5).changed,false)
  assert.equal(translateSelection(objects,['missing'],5,5).changed,false)
  // R2 回归：平移只作用于 transform 的平移列，与线性部分（旋转/缩放/镜像/剪切）无关，
  // 因此镜像对象不能再被 rotationDegrees===null 的检查跳过。
  const mirrored={id:'m',transform:[-1,0,0,1,100,50],geometry:{width:40,height:20}}
  const mirroredResult=translateSelection([mirrored],['m'],10,0)
  assert.equal(mirroredResult.changed,true,'镜像对象不再被 translateSelection 跳过')
  assert.deepEqual(mirroredResult.objects[0].transform,[-1,0,0,1,110,50])
  const scaled={id:'s',transform:[2,0,0,2,0,0],geometry:{width:1,height:1}}
  const scaledResult=translateSelection([scaled],['s'],1,1)
  assert.equal(scaledResult.changed,true,'非纯旋转的缩放对象也能平移')
  assert.deepEqual(scaledResult.objects[0].transform,[2,0,0,2,1,1])
  const sheared={id:'h',transform:[1,0.5,0,1,7,9],geometry:{width:10,height:10}}
  assert.deepEqual(translateSelection([sheared],['h'],-3,4).objects[0].transform,[1,0.5,0,1,4,13])
  const mixed=translateSelection([objects[0],mirrored],['a','m'],10,0)
  assert.equal(mixed.changed,true,'多选包含镜像对象时对象同样移动')
  assert.deepEqual(mixed.objects[0].transform,[1,0,0,1,20,20])
  assert.deepEqual(mixed.objects[1].transform,[-1,0,0,1,110,50])
  // 6 元有限数值之外的 transform 仍然拒绝写入。
  for(const transform of [null,[1,0,0,1,0],[1,0,0,NaN,0,0],['1',0,0,1,0,0],undefined]){
    assert.equal(translateSelection([{id:'bad',transform}],['bad'],1,1).changed,false)
  }
})


test('selectionBounds and scaleSelection scale a multi-selection around its anchor',() => {
  const objects=[
    {id:'a',transform:[1,0,0,1,10,20],geometry:{width:100,height:50}},
    {id:'b',transform:[1,0,0,1,200,20],geometry:{width:80,height:40}},
    {id:'r',transform:[0,1,-1,0,85,-5],geometry:{width:100,height:50}}
  ]
  const bounds=selectionBounds(objects,['a','b'])
  assert.deepEqual(bounds,{x:10,y:20,width:270,height:50})
  const result=scaleSelection(objects,['a','b'],2,2,10,20)
  assert.equal(result.changed,true)
  assert.deepEqual(result.objects[0].transform,[1,0,0,1,10,20])
  assert.deepEqual(result.objects[0].geometry,{width:200,height:100})
  assert.equal(result.objects[1].transform[4],390)
  assert.equal(result.objects[1].geometry.width,160)
  assert.equal(objects[0].geometry.width,100)
  const skipped=scaleSelection(objects,['a','r'],2,2,0,0)
  assert.equal(skipped.skipped,1)
  assert.equal(skipped.objects[2].transform[4],85)
  assert.equal(scaleSelection(objects,['a'],0.5,0.5,0,0).objects[0].geometry.height,25)
  assert.equal(scaleSelection(objects,['a'],0.001,1,0,0).objects[0].geometry.width,1)
  for(const [sx,sy] of [[0,1],[-1,1],[101,1],[NaN,1],[1,Infinity]])assert.equal(scaleSelection(objects,['a'],sx,sy,0,0).changed,false)
  assert.equal(scaleSelection(objects,[],2,2,0,0).changed,false)
  assert.equal(selectionBounds(objects,[]),null)
})


test('resizeHandlePosition and resizeRotatedObject follow local axes', () => {
  const object={id:'a',transform:[1,0,0,1,10,20],geometry:{width:100,height:50}}
  assert.deepEqual(resizeHandlePosition(object),{x:110,y:70,rotation:0})
  const rotated={...object,transform:[0,1,-1,0,85,-5]}
  assert.deepEqual(resizeHandlePosition(rotated),{x:35,y:95,rotation:90})
  assert.equal(resizeRotatedObject(object,110,70).geometry.width,100)
  assert.equal(resizeRotatedObject(object,110,70).geometry.height,50)
  const bigger=resizeRotatedObject(object,210,120)
  assert.deepEqual(bigger.geometry,{width:200,height:100})
  assert.deepEqual(bigger.transform,[1,0,0,1,10,20])
  assert.equal(object.geometry.width,100)
  const kept=resizeRotatedObject(rotated,35,95)
  assert.deepEqual(kept.geometry,{width:100,height:50})
  const stretched=resizeRotatedObject(rotated,25,145)
  assert.deepEqual(stretched.geometry,{width:150,height:60})
  assert.equal(resizeRotatedObject(object,0,0).geometry.width,1)
  assert.equal(resizeRotatedObject({...object,transform:[2,0,0,2,0,0]},10,10),null)
  assert.equal(resizeRotatedObject(object,NaN,10),null)
  assert.equal(resizeRotatedObject(null,10,10),null)
  assert.equal(resizeHandlePosition({...object,geometry:{width:0,height:1}}),null)
})


test('setObjectFlag toggles visibility and editor lock flags',() => {
  const object={id:'a',type:'rect',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{}}
  const hidden=setObjectFlag(object,'visible',false)
  assert.equal(hidden.changed,true)
  assert.equal(hidden.object.visible,false)
  assert.equal(object.visible,undefined)
  assert.deepEqual(setObjectFlag(object,'visible',true),{object:{...object,visible:true},changed:false})
  const locked=setObjectFlag(object,'locked',true)
  assert.equal(locked.changed,true)
  assert.equal(locked.object.locked,true)
  assert.equal(setObjectFlag(locked.object,'locked',true).changed,false)
  assert.equal(setObjectFlag(locked.object,'locked',false).object.locked,false)
  assert.equal(setObjectFlag(object,'hidden',true),null)
  assert.equal(setObjectFlag(null,'visible',false),null)
})


test('pivot helpers validate percentages and reset to centre', () => {
  assert.deepEqual(objectPivot({}), [0.5, 0.5])
  assert.deepEqual(objectPivot({pivot: [-1, 2]}), [0.5, 0.5])
  assert.deepEqual(objectPivot({pivot: [0.25, 0.75]}), [0.25, 0.75])
  const changed = setObjectPivotPercent({id: 'a', pivot: [0.2, 0.8]}, 0, 25)
  assert.deepEqual(changed.pivot, [0.25, 0.8])
  assert.deepEqual(setObjectPivotPercent({id: 'a'}, 1, 12.5).pivot, [0.5, 0.125])
  for (const [object, index, percent] of [[null, 0, 10], [{}, 2, 10], [{}, 0, -1], [{}, 0, 101], [{}, 0, NaN]]) {
    assert.equal(setObjectPivotPercent(object, index, percent), null)
  }
  assert.equal(resetObjectPivot({id: 'a', pivot: [0.2, 0.3], geometry: {}}).pivot, undefined)
  assert.equal(resetObjectPivot(null), null)
})


test('pivot point and dragging round-trip through transforms', () => {
  const flat = {id: 'a', transform: [1, 0, 0, 1, 10, 20], geometry: {width: 100, height: 50}}
  assert.deepEqual(objectPivotPoint(flat), {x: 60, y: 45})
  assert.deepEqual(objectPivotPoint({...flat, pivot: [0, 0]}), {x: 10, y: 20})
  const moved = moveObjectPivot(flat, 10, 20)
  assert.deepEqual(moved.pivot, [0, 0])
  assert.deepEqual(moveObjectPivot(flat, -100, -100).pivot, [0, 0])
  assert.deepEqual(moveObjectPivot(flat, 1000, 1000).pivot, [1, 1])
  const rotated = {id: 'r', transform: [0, 1, -1, 0, 10, 20], geometry: {width: 100, height: 50}}
  const center = objectPivotPoint(rotated)
  assert.deepEqual(center, {x: -15, y: 70})
  assert.deepEqual(moveObjectPivot(rotated, center.x, center.y).pivot, [0.5, 0.5])
  assert.equal(objectPivotPoint({transform: [0, 0, 0, 0, 0, 0], geometry: {width: 1, height: 1}}), null)
  assert.equal(moveObjectPivot({transform: [2, 0, 0, 2, 0, 0], geometry: {width: 10, height: 10}}, 20, 20).pivot[0], 1)
  assert.equal(moveObjectPivot(null, 1, 1), null)
})

// ---------- R2 拖拽回归 ----------
// objectDisplayBox 对镜像/剪切变换返回四角 AABB，box.x 是 AABB 角点而不是
// matrix[4]。拖拽结束必须按“世界增量”平移（Leafer shape.x - 初始 box.x），
// 不能再把 box.x 写回 transform[4]，否则镜像对象会整体跳一个尺寸。
const dragScene = objects => ({schemaVersion: 1, mode: 'editable', canvas: {width: 400, height: 300}, layers: [{id: 'main'}], assets: [], objects})
const dragObject = (id, transform, width = 40, height = 20) => ({id, type: 'rect', layerId: 'main', z: 0, transform, geometry: {width, height}, style: {fill: '#ffffff'}, bindings: [], actions: []})

test('R2: dragging a mirrored object translates by the world delta without a size jump', () => {
  const mirrored = dragObject('mirror', [-1, 0, 0, 1, 100, 50])
  const scene = dragScene([mirrored])
  const before = objectDisplayBox(scene, mirrored)
  assert.deepEqual(before, {x: 60, y: 50, width: 40, height: 20, rotation: 0}, '镜像显示框是四角 AABB，x 为 60 而非 matrix[4]=100')
  const moved = translateObjectBy(mirrored, 10, 0)
  assert.ok(moved)
  assert.deepEqual(moved.transform, [-1, 0, 0, 1, 110, 50], '世界增量加到 transform[4] 上')
  assert.deepEqual(objectDisplayBox(scene, moved), {x: 70, y: 50, width: 40, height: 20, rotation: 0}, '拖拽后显示框只移动 +10，不再跳一个尺寸')
  // 旧实现：transform[4] 被写成 AABB 角点（before.x+10=70），显示框反向跳 -30。
  const legacy = {...mirrored, transform: [-1, 0, 0, 1, before.x + 10, 50]}
  assert.equal(objectDisplayBox(scene, legacy).x, 30, '旧实现会跳到 30，回归测试锁住这一缺陷')
  // 负缩放对象的纵向拖拽同理：AABB 高度与角点都不是 matrix[5]。
  const negative = dragObject('negative', [-2, 0, 0, 2, 100, 50])
  const negativeScene = dragScene([negative])
  assert.deepEqual(objectDisplayBox(negativeScene, negative), {x: 20, y: 50, width: 80, height: 40, rotation: 0})
  const movedY = translateObjectBy(negative, 0, 15)
  assert.deepEqual(movedY.transform, [-2, 0, 0, 2, 100, 65])
  assert.deepEqual(objectDisplayBox(negativeScene, movedY), {x: 20, y: 65, width: 80, height: 40, rotation: 0}, '负缩放对象纵向按世界增量移动')
})

test('R2: sheared and rotated+scaled objects shift their display box by the world delta', () => {
  const sheared = dragObject('shear', [1, 0.5, 0, 1, 100, 50])
  const shearScene = dragScene([sheared])
  assert.deepEqual(objectDisplayBox(shearScene, sheared), {x: 100, y: 50, width: 40, height: 40, rotation: 0})
  const movedShear = translateObjectBy(sheared, 10, 5)
  assert.deepEqual(movedShear.transform, [1, 0.5, 0, 1, 110, 55])
  assert.deepEqual(objectDisplayBox(shearScene, movedShear), {x: 110, y: 55, width: 40, height: 40, rotation: 0}, '剪切矩阵按世界增量平移，AABB 位移等于增量')
  const rotatedScaled = dragObject('rotated-scaled', [0, 2, -2, 0, 100, 50])
  const rotatedScene = dragScene([rotatedScaled])
  assert.deepEqual(objectDisplayBox(rotatedScene, rotatedScaled), {x: 40, y: 70, width: 80, height: 40, rotation: 90})
  const movedRotated = translateObjectBy(rotatedScaled, 10, 20)
  assert.deepEqual(movedRotated.transform, [0, 2, -2, 0, 110, 70])
  assert.deepEqual(objectDisplayBox(rotatedScene, movedRotated), {x: 50, y: 90, width: 80, height: 40, rotation: 90}, '旋转+正缩放对象的 AABB 位移等于世界增量')
})

test('translateObjectBy validates, rounds and never mutates the source object', () => {
  const object = dragObject('a', [1, 0, 0, 1, 10, 20])
  const moved = translateObjectBy(object, 1.23456, -1.23456)
  assert.ok(moved)
  assert.notEqual(moved, object)
  assert.deepEqual(moved.transform, [1, 0, 0, 1, 11.235, 18.765])
  assert.deepEqual(object.transform, [1, 0, 0, 1, 10, 20], '纯函数不修改入参')
  assert.deepEqual(translateObjectBy(object, 0, 0).transform, [1, 0, 0, 1, 10, 20])
  assert.equal(Object.is(translateObjectBy({...object, transform: [1, 0, 0, 1, 0, 0]}, -0.0001, 0).transform[4], 0), true, '不把 -0 写进场景')
  for(const bad of [null, {}, [], {transform: [1, 0, 0, 1, 10]}, {transform: [1, 0, 0, NaN, 10, 20]}, {transform: 'nope'}]){
    assert.equal(translateObjectBy(bad, 1, 1), null)
  }
  assert.equal(translateObjectBy(object, Infinity, 0), null)
  assert.equal(translateObjectBy(object, 0, NaN), null)
  assert.equal(translateObjectBy(object, 100001, 0), null)
})


test('rotated edge resize keeps the opposite edge fixed and scales path coordinates',()=>{
  const shape={id:'a',type:'polyline',transform:[0,1,-1,0,100,50],geometry:{width:40,height:20,points:[{x:0,y:0},{x:40,y:20}]}}
  const result=resizeRotatedObject(shape,90,30,0,.5)
  assert.deepEqual(result.transform,[0,1,-1,0,100,30])
  assert.equal(result.geometry.width,60)
  assert.deepEqual(result.geometry.points[1],{x:60,y:20})
  assert.deepEqual(resizeHandlePosition(result),resizeHandlePosition(shape))
  const path={...shape,transform:[1,0,0,1,0,0]}
  assert.deepEqual(scaleSelection([path],['a'],2,3,0,0).objects[0].geometry.points[1],{x:80,y:60})
  assert.equal(shape.geometry.points[1].x,40)
})
