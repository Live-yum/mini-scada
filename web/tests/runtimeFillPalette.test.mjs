import {test} from 'vitest'
import assert from 'node:assert/strict'
import {lockPublishedObjectList} from '../src/shared/scene/model/compileScene'
import {buildSceneModel,COMPARE_RUNTIME_SAMPLES,paletteOnlyChange} from '../src/shared/scene/model/sceneModel'
import {applyRuntimeObjectPatch,applySceneModel,createSceneState} from '../src/shared/scene/renderer/sceneCanvas'

const pointId='b'.repeat(32)
const passive=(i)=>({id:'passive'+i,type:'rect',layerId:'l',transform:[1,0,0,1,0,0],geometry:{width:3,height:3},style:{fill:'#aabbcc'}})
const scene=()=>({canvas:{width:100,height:100},layers:[{id:'l'}],objects:[
 {id:'lamp',type:'rect',layerId:'l',transform:[1,0,0,1,10,20],geometry:{width:20,height:10},style:{fill:'#abcdef'},
  bindings:[{property:'fill',op:'enumColor',pointIds:[pointId],params:{trueColor:'#227722',falseColor:'#aa3344',unknownColor:'#556677'},badPolicy:'placeholder'}]},
 ...Array.from({length:4999},(_,i)=>passive(i)),
]})
const samples=(value,quality='good')=>({[pointId]:{value,quality}})
test('locked palettes avoid geometry writes but match the complete projection on quality transitions',()=>{
 const doc=scene(),reference=scene()
 lockPublishedObjectList(doc)
 const a=buildSceneModel(doc,samples(false),true)
 const b=buildSceneModel(doc,samples(true),true,COMPARE_RUNTIME_SAMPLES)
 assert.deepEqual(b,buildSceneModel(reference,samples(true),true))
 assert.equal(paletteOnlyChange(a.shapes[0],b.shapes[0]),true)
 const same=buildSceneModel(doc,samples(true),true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(same.shapes,b.shapes)
 assert.deepEqual(same.runtimePatch.objectIds,[])
 class Rect{
  constructor(props){this.props=props;this.geometryWrites=0}
  setTransform(matrix){this.geometryWrites++;this.matrix=matrix}
  add(){}
  on(){}
 }
 const t={add(){},remove(){}},engine={Rect}
 const state=createSceneState()
 applySceneModel(t,engine,a,1,undefined,{},state)
 const node=state.nodes.get('lamp')
 applyRuntimeObjectPatch(t,engine,b.runtimePatch,()=>b.shapes,1,undefined,{},state)
 assert.equal(state.nodes.get('lamp'),node)
 assert.equal(node.shape.props.fill,'#227722')
 assert.equal(node.shape.geometryWrites,1)
 const scaled=buildSceneModel(doc,samples(false),true,COMPARE_RUNTIME_SAMPLES)
 assert.equal(scaled.shapes[0],a.shapes[0],'a recurring color reuses its immutable projection')
 applyRuntimeObjectPatch(t,engine,scaled.runtimePatch,()=>scaled.shapes,2,undefined,{},state)
 assert.equal(node.shape.geometryWrites,2)
 assert.equal(node.shape.matrix.e,20)
 const bad=buildSceneModel(doc,samples(null,'bad'),true,COMPARE_RUNTIME_SAMPLES)
 assert.deepEqual(bad,buildSceneModel(reference,samples(null,'bad'),true))
 assert.equal(paletteOnlyChange(scaled.shapes[0],bad.shapes[0]),false)
 const restored=buildSceneModel(doc,samples(false),true,COMPARE_RUNTIME_SAMPLES)
 assert.deepEqual(restored,buildSceneModel(reference,samples(false),true))
 assert.notEqual(restored.shapes[0],a.shapes[0],'quality transitions must rebuild before reusing colors')
})
