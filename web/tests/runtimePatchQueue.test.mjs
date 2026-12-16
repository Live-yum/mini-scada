import {test} from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {createRuntimePatchQueue} from '../src/shared/scene/renderer/runtimePatchQueue'

const fill='1'.repeat(32),visibility='2'.repeat(32)
const good=value=>({value,quality:'good'})
function sequence(){
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[
  {id:'lamp',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{fill:'#000000'},
   bindings:[{property:'fill',op:'enumColor',pointIds:[fill],params:{trueColor:'#118844',falseColor:'#771100',unknownColor:'#555555'}}]},
  {id:'pump',type:'rect',layerId:'main',transform:[1,0,0,1,20,0],geometry:{width:10,height:10},
   bindings:[{property:'visible',op:'bool',pointIds:[visibility]}]},
 ]}
 const samplesA={[fill]:good(false),[visibility]:good(true)}
 const samplesB={...samplesA,[fill]:good(true)}
 const samplesC={...samplesB,[visibility]:good(false)}
 const samplesD={...samplesC,[fill]:{value:null,quality:'unknown'}}
 return [
  buildSceneModel(scene,samplesA),buildSceneModel(scene,samplesB,true,[fill]),
  buildSceneModel(scene,samplesC,true,[visibility]),buildSceneModel(scene,samplesD,true,[fill]),
 ]
}

test('merges consecutive updates by object ID using the latest quality and visibility',()=>{
 const [a,b,c,d]=sequence()
 const queue=createRuntimePatchQueue()
 queue.reset(a)
 queue.offer(b);queue.offer(c);queue.offer(d);queue.offer(d)
 const plan=queue.plan(d,a)
 assert.equal(plan.kind,'patch')
 assert.deepEqual(plan.patch.objectIds,['lamp','pump'])
 assert.equal(plan.patch.shapeById.get('lamp'),d.shapes[0])
 assert.equal(plan.patch.shapeById.get('lamp').style.fill,'#555555')
 assert.equal(plan.patch.shapeById.get('pump').visible,false)
 queue.reset(d)
 assert.deepEqual(queue.plan(d,d).patch.objectIds,[])
})

test('a skipped frame causes full reconcile until commit; reset cannot leak old deltas',()=>{
 const [a,b,c,d]=sequence()
 const queue=createRuntimePatchQueue()
 queue.reset(a)
 queue.offer(c);queue.offer(d)
 assert.deepEqual(queue.plan(d,a),{kind:'full',reason:'discontinuous'})
 queue.reset(c)
 assert.equal(queue.plan(d,c).kind,'patch')
 assert.deepEqual(queue.plan(d,undefined),{kind:'full',reason:'initial'})
 queue.reset(a)
 assert.deepEqual(queue.plan(b,a).patch.objectIds,['lamp'])
})

test('overflow bounds pending object state and conservatively reconciles',()=>{
 const [a,b,c,d]=sequence()
 const queue=createRuntimePatchQueue(1)
 queue.reset(a)
 queue.offer(b);queue.offer(c)
 assert.deepEqual(queue.plan(d,a),{kind:'full',reason:'too-many-objects'})
 queue.reset(c)
 assert.deepEqual(queue.plan(d,c).patch.objectIds,['lamp'])
})

test('an authorized large-scene batch does not trigger full redraw at 10001 objects',()=>{
 const [a]=sequence()
 const ids=Array.from({length:10001},(_,i)=>'r'+i)
 const changed=new Map(ids.map(id=>[id,{...a.shapes[0],id}]))
 const b={...a,runtimePatch:{baseModel:a,objectIds:ids,shapeById:changed}}
 const queue=createRuntimePatchQueue()
 queue.reset(a);queue.offer(b)
 assert.equal(queue.plan(b,a).kind,'patch')
 assert.equal(queue.plan(b,a).patch.objectIds.length,10001)
})
