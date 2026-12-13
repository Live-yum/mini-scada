import { test } from 'vitest'
import assert from 'node:assert/strict'
import {insertPolylineObject, setPolylinePoints} from '../src/shared/scene/model/scenePolyline'

const scene=()=>({schemaVersion:1,canvas:{width:800,height:600},layers:[{id:'main'},{id:'overlay'}],objects:[]})

test('insertPolylineObject appends a default line without mutating the scene',()=>{
 const original=scene()
 const result=insertPolylineObject(original,'line-abc123')
 assert.ok(result)
 assert.equal(result.objectId,'line-abc123')
 const object=result.scene.objects[0]
 assert.equal(object.type,'polyline')
 assert.equal(object.layerId,'main')
 assert.deepEqual(object.transform,[1,0,0,1,30,30])
 assert.deepEqual(object.geometry.points,[{x:0,y:0},{x:200,y:0}])
 assert.equal(object.geometry.width,200)
 assert.equal(object.geometry.height,1)
 assert.deepEqual(object.bindings,[])
 assert.deepEqual(object.actions,[])
 assert.equal(original.objects.length,0)
 assert.equal(insertPolylineObject(original,'line-abc123','overlay').scene.objects[0].layerId,'overlay')
})

test('insertPolylineObject validates ids, layers and limits',()=>{
 assert.equal(insertPolylineObject(null,'line-abc123'),null)
 assert.equal(insertPolylineObject({objects:[],layers:[]},'line-abc123'),null)
 assert.equal(insertPolylineObject(scene(),'bad'),null)
 assert.equal(insertPolylineObject(scene(),'line-abc123').objectId,'line-abc123')
 const duplicate={...scene(),objects:[{id:'line-abc123'}]}
 assert.equal(insertPolylineObject(duplicate,'line-abc123'),null)
})

test('setPolylinePoints validates and derives geometry',()=>{
 const object={id:'line',type:'polyline',geometry:{width:200,height:1,points:[{x:0,y:0},{x:200,y:0}]}}
 const updated=setPolylinePoints(object,'[{"x":-10,"y":5},{"x":40,"y":55},{"x":100,"y":20}]')
 assert.ok(updated)
 assert.deepEqual(updated.geometry.points,[{x:-10,y:5},{x:40,y:55},{x:100,y:20}])
 assert.equal(updated.geometry.width,110)
 assert.equal(updated.geometry.height,50)
 assert.equal(object.geometry.width,200)
 assert.deepEqual(setPolylinePoints(object,[{x:0,y:0},{x:1.23456,y:2}]).geometry.points,[{x:0,y:0},{x:1.235,y:2}])
})

test('setPolylinePoints rejects malformed input',()=>{
 const object={id:'line',type:'polyline',geometry:{width:200,height:1,points:[{x:0,y:0},{x:200,y:0}]}}
 for(const bad of ['', 'no-json', '[1,2]', '[{"x":0}]', '[{"x":"0","y":0},{"x":1,"y":1}]', '[]', '[{"x":0,"y":0}]']){
  assert.equal(setPolylinePoints(object,bad),null)
 }
 assert.equal(setPolylinePoints(object,[{x:Infinity,y:0},{x:1,y:1}]),null)
 assert.equal(setPolylinePoints(object,[{x:100001,y:0},{x:1,y:1}]),null)
 assert.equal(setPolylinePoints(null,[{x:0,y:0},{x:1,y:1}]),null)
 assert.equal(setPolylinePoints({id:'x'},[{x:0,y:0},{x:1,y:1}]),null)
 const tooMany=Array.from({length:1001},(_,i)=>({x:i,y:0}))
 assert.equal(setPolylinePoints(object,tooMany),null)
})
