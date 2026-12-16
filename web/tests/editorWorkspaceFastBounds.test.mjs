import {test} from 'vitest'
import assert from 'node:assert/strict'
import {flatPrimitivesStayInCanvas} from '../src/features/screens/editor/editorWorkspaceFastBounds'

test('skip the workspace scan only for proven contained flat primitives',()=>{
 const contained={type:'rect',transform:[1,0,0,1,8,8],geometry:{width:4,height:3},style:{fill:'#223344'}}
 const scene={canvas:{width:10.5,height:13},objects:Array.from({length:10000},()=>contained)}
 assert.equal(flatPrimitivesStayInCanvas(scene),false)
 scene.canvas.width=12
 assert.equal(flatPrimitivesStayInCanvas(scene),true)
 for(const last of [{...contained,parentId:'group'},{...contained,bindings:[{property:'x'}]},
   {...contained,transform:[1,0,0,1,Infinity,0]},{...contained,type:'text'},
   {...contained,style:{stroke:'#ff0000',strokeWidth:2}}]){
  assert.equal(flatPrimitivesStayInCanvas({...scene,objects:[...scene.objects.slice(1),last]}),false)
 }
})
