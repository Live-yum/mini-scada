import {test} from 'vitest'
import {lockPublishedObjectList} from '../src/shared/scene/model/compileScene'
import {createSceneState,applySceneModel} from '../src/shared/scene/renderer/sceneCanvas'
import assert from 'node:assert/strict'
import {buildSceneModel, COMPARE_RUNTIME_SAMPLES} from '../src/shared/scene/model/sceneModel'
import {adjacentRuntimePatch} from '../src/shared/scene/model/runtimePatch'

const ids=['a'.repeat(32),'b'.repeat(32)]
function fixture(size) {
 const objects=Array.from({length:size},(_,i)=>({
  id:'rect-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,i%100*10,Math.floor(i/100)*10],geometry:{width:8,height:8},
  style:{fill:'#444444'},bindings:[{property:'fill',op:'enumColor',pointIds:[ids[i%2]],
   params:{trueColor:'#12cc88',falseColor:'#cc7711',unknownColor:'#999999'},badPolicy:'placeholder'}],
 }))
 return {canvas:{width:1000,height:600},layers:[{id:'main'}],objects}
}
const good=value=>({quality:'good',value})
const start={[ids[0]]:good(false),[ids[1]]:good(true)}
const lost=Object.fromEntries(ids.map(id=>[id,{quality:'bad',value:null}]))
const restored={[ids[0]]:good(true),[ids[1]]:lost[ids[1]]}

test('complete automatic change uses full reconciliation; next sparse patch has the correct baseline',()=>{
 const scene=fixture(5000)
 const initial=buildSceneModel(scene,start)
 const missing=buildSceneModel(scene,lost,true,COMPARE_RUNTIME_SAMPLES)
 assert.ok(adjacentRuntimePatch(missing,initial)===null,'dense update should avoid a complete delta index')
 assert.deepEqual(missing,buildSceneModel(fixture(5000),lost))
 assert.equal(initial.shapes[0].style.fill,'#cc7711')
 assert.equal(missing.shapes[0].style.fill,'#999999')
 const next=buildSceneModel(scene,restored,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(adjacentRuntimePatch(next,missing).objectIds.length,2500)
 assert.ok(adjacentRuntimePatch(next,initial)===null,'patch applied to skipped frame')
 assert.equal(next.shapes[1],missing.shapes[1])
 assert.equal(next.shapes[0].style.fill,'#12cc88')
 assert.deepEqual(next,buildSceneModel(fixture(5000),restored))
 const duplicate=buildSceneModel(scene,restored,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(adjacentRuntimePatch(duplicate,next).objectIds.length,0)
})

test('smaller drawings and explicit delta callers preserve the patch contract',()=>{
 for(const [size,hint] of [[4999,COMPARE_RUNTIME_SAMPLES],[5000,[]],[5000,ids]]){
  const scene=fixture(size)
  const initial=buildSceneModel(scene,start)
  const next=buildSceneModel(scene,lost,true,hint)
  const patch=adjacentRuntimePatch(next,initial)
  assert.equal(patch.objectIds.length,size)
  assert.equal(patch.shapeById.size,size)
 }
})


test('unbound shapes and unchanged indexed IDs retain identity even with unrelated changes',()=>{
 const scene=fixture(5000)
 scene.objects[4999].bindings=[]
 const initial=buildSceneModel(scene,start)
 const missing=buildSceneModel(scene,lost,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(adjacentRuntimePatch(missing,initial).objectIds.length,4999)
 assert.equal(missing.shapes[4999],initial.shapes[4999])
 const allBound=fixture(5000)
 const first=buildSceneModel(allBound,start)
 const partial={...start,[ids[0]]:lost[ids[0]],['c'.repeat(32)]:good(true)}
 const second=buildSceneModel(allBound,partial,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(adjacentRuntimePatch(second,first).objectIds.length,2500)
 assert.equal(second.shapes[1],first.shapes[1])
 assert.deepEqual(second,buildSceneModel(fixture(5000),partial))
})

test('full-grid reconciliation preserves nodes and matches a fresh draw across fallback boundaries',()=>{
 class Rect{
  constructor(props){this.props=props}
  set opacity(v){this.props.opacity=v}
  setTransform(matrix){this.matrix=matrix}
  on(){}
 }
 const engine={Rect,PointerEvent:{TAP:'tap'}}
 const target=()=>({list:[],add(item){this.list.push(item)},remove(item){this.list.splice(this.list.indexOf(item),1)}})
 const scene=fixture(5000)
 const state=createSceneState(),out=target()
 const a=buildSceneModel(scene,start)
 applySceneModel(out,engine,a,1,undefined,{},state)
 const original=out.list.slice()
 const b=buildSceneModel(scene,lost,true,COMPARE_RUNTIME_SAMPLES)
 function compare(model,scale,callback){
  const ref=target(),fresh=createSceneState()
  applySceneModel(ref,engine,model,scale,callback,{},fresh)
  applySceneModel(out,engine,model,scale,callback,{},state)
  assert.deepEqual(state.order,fresh.order)
  assert.deepEqual(out.list,ref.list)
  assert.deepEqual([...state.blink.keys()],[...fresh.blink.keys()])
 }
 const click=()=>{}
 compare(b,2,click)
 assert.ok(out.list.every((node,index)=>node===original[index]))
 assert.equal(state.nodes.get('rect-1').onPoint,click)
 assert.equal(out.list[1].props.fill,'#999999')
 assert.equal(out.list[1].matrix.e,20)
 for(const change of [{blink:true},{level:0.25},{visible:false},{id:'rect-2'}]){
  const shapes=b.shapes.slice()
  shapes[4999]={...shapes[4999],...change}
  compare({...b,shapes},1)
  compare(a,1)
 }
 compare({...a,shapes:a.shapes.slice().reverse()},1)
 compare(b,2)
})

test('published lists can skip identity scans but replacement and mutable callers still recompile',()=>{
 const scene=fixture(5000)
 lockPublishedObjectList(scene)
 assert.ok(Object.isFrozen(scene.objects))
 assert.ok(Object.isFrozen(scene.objects[0]))
 assert.ok(Object.isFrozen(scene.objects[0].bindings))
 const a=buildSceneModel(scene,start)
 assert.throws(()=>{scene.objects[0].bindings[0]=null},TypeError)
 const b=buildSceneModel(scene,lost,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(b.shapes[0].geometry,a.shapes[0].geometry)
 assert.ok(Object.isFrozen(b.shapes[0].geometry))
 assert.throws(()=>{b.shapes[0].geometry.width=0},TypeError)
 assert.equal(b.shapes[0].style.fill,'#999999')
 assert.equal(a.shapes[0].style.fill,'#cc7711')
 const replacement=fixture(5000)
 replacement.objects[0].transform=[1,0,0,1,42,42]
 scene.objects=replacement.objects
 const c=buildSceneModel(scene,lost,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(c.shapes[0].matrix[4],42)
 assert.equal(adjacentRuntimePatch(c,b),null)
 scene.objects[0].transform=[1,0,0,1,77,77]
 lockPublishedObjectList(scene)
 const d=buildSceneModel(scene,lost,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(d.shapes[0].matrix[4],77)
 scene.layers[0].visible=false
 const e=buildSceneModel(scene,lost,true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(adjacentRuntimePatch(e,d),null)
 const ordinary=fixture(5000)
 Object.freeze(ordinary.objects)
 buildSceneModel(ordinary,start)
 ordinary.objects[0].transform=[1,0,0,1,55,55]
 assert.equal(buildSceneModel(ordinary,start,true,COMPARE_RUNTIME_SAMPLES).shapes[0].matrix[4],55)
})
