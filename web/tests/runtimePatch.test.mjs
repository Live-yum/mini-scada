import {test} from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {adjacentRuntimePatch} from '../src/shared/scene/model/runtimePatch'

const point='a'.repeat(32)
const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[
 {id:'lamp',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},
 style:{fill:'#000000'},bindings:[{property:'fill',op:'enumColor',pointIds:[point],params:{trueColor:'#118844',falseColor:'#771100',unknownColor:'#555555'}}]},
]}
const samples=(value,quality='good')=>({[point]:{value,quality}})

test('the runtime patch is an immutable engine-independent contract on an otherwise unchanged snapshot',()=>{
 const first=buildSceneModel(scene,samples(false))
 const second=buildSceneModel(scene,samples(true),true,[point])
 const patch=adjacentRuntimePatch(second,first)
 assert.ok(patch)
 assert.equal(patch,second.runtimePatch)
 assert.ok(Object.isFrozen(patch))
 assert.ok(Object.isFrozen(patch.objectIds))
 assert.deepEqual(patch.objectIds,['lamp'])
 assert.equal(patch.shapeById.get('lamp'),second.shapes[0])
 assert.equal(patch.shapeById.get('lamp').style.fill,'#118844')
 assert.throws(()=>patch.shapeById.clear(),/read-only/)
 assert.equal(typeof Object.getOwnPropertyDescriptor(patch,'baseModel').get,'function')
 assert.ok(!Object.keys(second).includes('runtimePatch'))
 assert.equal(second.runtimePatch.baseModel,first)
 assert.deepEqual(second,buildSceneModel({...scene},samples(true)))
})

test('the patch is not applicable across a skipped frame, missing predecessor or replacement',()=>{
 const first=buildSceneModel(scene,samples(false))
 const second=buildSceneModel(scene,samples(true),true,[point])
 const unknown=samples(true,'unknown')
 const lostQuality=buildSceneModel(scene,unknown,true,[point])
 assert.equal(adjacentRuntimePatch(lostQuality,first),null)
 assert.equal(adjacentRuntimePatch(lostQuality,undefined),null)
 assert.equal(adjacentRuntimePatch(lostQuality,second)?.shapeById.get('lamp').style.fill,'#555555')
 assert.equal(adjacentRuntimePatch(buildSceneModel({...scene},samples(false)),lostQuality),null)
 const empty=buildSceneModel(scene,unknown,true,[])
 assert.deepEqual(adjacentRuntimePatch(empty,lostQuality)?.objectIds,[])
})
