import { SCENE_OBJECT_LIMIT } from '../src/shared/scene/model/sceneLimits'
import {test} from 'vitest'
import assert from 'node:assert/strict'
import {planComponentAppend,planCurveAppend,planArrowAppend} from '../src/shared/scene/model/sceneComponents'
import {planPolylineAppend} from '../src/shared/scene/model/scenePolyline'

test('native tool planners append on the first editable layer in a 5000-object scene',()=>{
 const scene={layers:[{id:'held',locked:true},{id:'visible'}],objects:Array.from({length:5000},(_,i)=>({
  id:'existing'+i,layerId:'visible',z:i,
 }))}
 const plans=[planPolylineAppend(scene,'line-abc1234'),planComponentAppend(scene,'pump','pump-abcdef31'),
  planComponentAppend(scene,'valve','valve-abcdef31'),planCurveAppend(scene,'curve-abcdef31'),planArrowAppend(scene,'arrow-abcdef31')]
 assert.deepEqual(plans.map(p=>p.objects.length),[1,3,3,1,2])
 for(const p of plans){
  assert.equal(p.source,scene)
  assert.equal(p.objects[0].layerId,'visible')
  assert.equal(p.objects[0].z,5000)
 }
 assert.equal(scene.objects.length,5000)
 assert.equal(planPolylineAppend(scene,'line-abc1234','held'),null)
 assert.equal(planPolylineAppend(scene,'line-abc1234','missing'),null)
 assert.equal(planArrowAppend({...scene,objects:Array(SCENE_OBJECT_LIMIT-1).fill(scene.objects[0])},'arrow-abcdef32')===null,true)
})
