import {test} from 'vitest'
import assert from 'node:assert/strict'
import {composeWorldMatrix,projectScenePoint,sceneLocalDelta,unprojectScenePoint} from '../src/shared/scene/model/sceneMatrix'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {editorAffineLeafFrame} from '../src/features/screens/editor/editorNode'
import {objectDisplayBox,objectWorldMatrix,planWorldObjectTranslation} from '../src/features/screens/editor/editorCapabilities'

test('nested rotation, nonuniform scale and leaf translation agree across model, editor and projection',()=>{
 const transform=[1,0,0,1,7,11],inner=[2,0,0,3,16,5],outer=[0,1,-1,0,300,60]
 const group=(id,transform,parentId)=>({id,type:'group',layerId:'main',transform,geometry:{width:0,height:0},style:{},parentId})
 const leaf={id:'pipe',type:'polyline',layerId:'main',parentId:'inner',transform,geometry:{width:5,height:4,points:[{x:0,y:0},{x:5,y:4}]},style:{stroke:'#123456'}}
 const scene={canvas:{width:500,height:500},layers:[{id:'main'}],objects:[group('outer',outer,null),group('inner',inner,'outer'),leaf]}
 const expected=[0,2,-3,0,262,90]
 assert.deepEqual(composeWorldMatrix(transform,[inner,outer]),expected)
 assert.deepEqual(objectWorldMatrix(scene,leaf),expected)
 assert.deepEqual(buildSceneModel(scene,{},false).shapes[0].matrix,expected)
 assert.deepEqual(objectDisplayBox(scene,leaf),{x:250,y:90,width:12,height:10,rotation:0})
 const rect={...leaf,type:'rect',geometry:{width:20,height:10}}
 assert.deepEqual(editorAffineLeafFrame(scene,rect),{
  props:{x:262,y:90,width:20,height:10,rotation:0},
  matrix:{a:0,b:2,c:-3,d:0,e:262,f:90}
 })
 const out={x:0,y:0}
 assert.equal(projectScenePoint(expected,5,4,out),out)
 assert.deepEqual(out,{x:250,y:100})
 assert.deepEqual(unprojectScenePoint(expected,out.x,out.y),{x:5,y:4})
 assert.deepEqual(planWorldObjectTranslation(scene,leaf,9,0),[1,0,0,1,7,8])
 const moved={...leaf,transform:planWorldObjectTranslation(scene,leaf,9,0)}
 assert.deepEqual(objectWorldMatrix(scene,moved),[0,2,-3,0,271,90])
 assert.equal(planWorldObjectTranslation(scene,{...leaf,locked:true},9,0),null)
 assert.equal(planWorldObjectTranslation(scene,{...leaf,bindings:[{}]},9,0),null)
})

test('gesture deltas ignore parent translation and reject singular or unstable maps',()=>{
 const rotatedScaled=[0,2,-3,0,262,90]
 assert.deepEqual(sceneLocalDelta(rotatedScaled,-12,10),{x:5,y:4})
 assert.deepEqual(sceneLocalDelta([0,2,-3,0,0,0],-12,10),{x:5,y:4})
 assert.equal(unprojectScenePoint([1,1,1,1,0,0],2,2),null)
 assert.equal(sceneLocalDelta([1,0,1,1e-17,0,0],2,2),null)
 assert.equal(sceneLocalDelta(rotatedScaled,Infinity,10),null)
})
