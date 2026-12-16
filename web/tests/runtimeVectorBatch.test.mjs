
import {test} from 'vitest'
import assert from 'node:assert/strict'
import {lockPublishedObjectList} from '../src/shared/scene/model/compileScene'
import {buildSceneModel,COMPARE_RUNTIME_SAMPLES,nativeRuntimeViewportSlots,viewportSlots} from '../src/shared/scene/model/sceneModel'
import {runtimeVectorBatch} from '../src/shared/scene/renderer/runtimeVectorBatch'

const rect=(id,x,y)=>({id,type:'rect',layerId:'main',transform:[1,0,0,1,x,y],geometry:{width:4,height:4},style:{fill:'#229944'}})
test('only immutable passive rects enter vector tiles; preserve overlap, dynamic nodes, ordering barriers and culling',()=>{
 const point='d'.repeat(32)
 const dynamic={...rect('dynamic',0,0),bindings:[{property:'fill',op:'enumColor',pointIds:[point],params:{trueColor:'#223344',falseColor:'#334455',unknownColor:'#556677'},badPolicy:'placeholder'}]}
 const overlap=rect('overlap',2,2)
 const grid=Array.from({length:14000},(_,i)=>rect('grid'+i,10+i%200*6,20+Math.floor(i/200)*6))
 const label={...rect('unbounded-label',20,25),type:'text',geometry:{text:'unknown extent'},z:1}
 const after={...rect('after-label',600,600),z:2}
 const scene={canvas:{width:1400,height:720},layers:[{id:'main'}],objects:[dynamic,overlap,...grid,label,after]}
 assert.equal(runtimeVectorBatch(buildSceneModel(structuredClone(scene))),null)
 lockPublishedObjectList(scene)
 const model=buildSceneModel(scene,{[point]:{value:false,quality:'good'}})
 const plan=runtimeVectorBatch(model)
 assert.ok(plan&&plan.ids.size>10000)
 assert.equal(plan.ids.has('dynamic'),false)
 assert.equal(plan.ids.has('overlap'),false)
 assert.equal(plan.ids.has('unbounded-label'),false)
 assert.equal(plan.ids.has('after-label'),false)
 assert.equal(plan.tiles.flatMap(tile=>tile.ids).length,plan.ids.size)
 assert.ok(plan.tiles.every(tile=>tile.commands.length===5*tile.ids.length&&tile.commands[0]===21))
 const next=buildSceneModel(scene,{[point]:{value:true,quality:'good'}},true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(runtimeVectorBatch(next),plan)
 const slots=viewportSlots(next,{x:-1,y:-1,width:1402,height:722},plan.ids)
 assert.equal(slots.has('dynamic'),true)
 assert.equal(slots.has('overlap'),true)
 assert.equal([...plan.ids].some(id=>slots.has(id)),false)
 for(const view of [{x:-1,y:-1,width:1402,height:722},{x:590,y:590,width:40,height:40},{x:1000,y:950,width:20,height:20}]){
  assert.deepEqual([...nativeRuntimeViewportSlots(next,view,plan.ids)],[...viewportSlots(next,view,plan.ids)])
  assert.deepEqual([...nativeRuntimeViewportSlots(model,view,plan.ids)],[...viewportSlots(model,view,plan.ids)])
 }
})


test('plain open polylines guard their stroke extent without blocking disjoint later rectangles',()=>{
 const line={id:'line',type:'polyline',layerId:'main',transform:[1,0,0,1,0,0],
  geometry:{closed:false,points:[{x:1,y:5},{x:10,y:1},{x:12,y:5}]},style:{stroke:'#335577',strokeWidth:2}}
 const nearby=rect('near-stroke',15,5)
 const grid=Array.from({length:14000},(_,i)=>rect('rect-'+i,100+i%200*6,60+Math.floor(i/200)*6))
 const build=(first)=>{
  const doc={canvas:{width:1400,height:720},layers:[{id:'main'}],objects:[first,nearby,...grid]}
  lockPublishedObjectList(doc)
  return runtimeVectorBatch(buildSceneModel(doc))
 }
 const plan=build(line)
 assert.ok(plan&&plan.ids.size>10000)
 assert.equal(plan.ids.has(line.id),false)
 assert.equal(plan.ids.has(nearby.id),false)
 assert.ok(plan.ids.has('rect-100'))
 for(const modified of [{...line,style:{...line.style,endArrow:'arrow'}},
  {...line,style:{...line.style,pipeBand:true}},
  {...line,geometry:{...line.geometry,closed:true}},
  {...line,transform:[1,1,0,1,0,0]}])assert.equal(build(modified),null)
})
