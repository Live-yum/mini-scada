import {test} from 'vitest'
import assert from 'node:assert/strict'
import {readSceneAnchor} from '../src/shared/scene/model/sceneEdge'
import {buildPipePortIndex,pipePortPoint,pipePortPointInScene} from '../src/features/screens/editor/pipePorts'
import {reconcilePipe} from '../src/features/screens/editor/pipeTopology'

const rect={id:'device',type:'rect',layerId:'main',parentId:'group',transform:[1,0,0,1,10,15],geometry:{width:20,height:10},style:{}}
const parent={id:'group',type:'group',layerId:'main',transform:[0,2,-3,0,200,30],geometry:{width:0,height:0},style:{}}
const scene=()=>({objects:[{...parent},{...rect}],layers:[{id:'main'}]})
const resolve=(drawing,object,side)=>pipePortPointInScene(drawing,object,side)

test('projected nested anchors use the device world basis, not its local translation',()=>{
 const drawing=scene(),object=drawing.objects[1]
 assert.equal(pipePortPoint(object,'right'),null,'legacy root-only lookup still fails closed')
 const world=resolve(drawing,object,'right')
 assert.deepEqual(world,{x:140,y:90})
 assert.deepEqual(buildPipePortIndex(drawing).nearest(world,1,1),{...world,side:'right',objectId:'device'})
 drawing.objects[0].visible=false
 assert.equal(buildPipePortIndex(drawing).nearest(world,1,1),null)
 assert.deepEqual(resolve(drawing,object,'right'),world,'hide does not detach stored links')
 assert.equal(readSceneAnchor({objectId:'device',side:'center'}),undefined)
 assert.deepEqual(readSceneAnchor({objectId:'device',side:'right'}),{objectId:'device',side:'right'})
})

test('the same link survives a move of its transformed parent and updates only resolved geometry',()=>{
 const drawing=scene(),device=drawing.objects[1]
 const old=resolve(drawing,device,'right')
 const edge={version:1,start:{objectId:'device',side:'right'},waypoints:[{point:old,verticalFirst:false},{point:{x:240,y:90},verticalFirst:false}]}
 assert.equal(reconcilePipe(edge,()=>device,(o,side)=>resolve(drawing,o,side)),null)
 drawing.objects[0].transform=[0,2,-3,0,220,30]
 const move=reconcilePipe(edge,()=>device,(o,side)=>resolve(drawing,o,side))
 assert.deepEqual(move.topology.start,edge.start)
 assert.deepEqual(move.topology.waypoints[0].point,{x:160,y:90})
 assert.deepEqual(edge.waypoints[0].point,old)
 assert.equal(resolve({...drawing,objects:[device]},device,'right'),null,'missing ancestor is rejected')
})
