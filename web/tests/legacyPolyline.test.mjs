import {expect,test} from 'vitest'
import {isTuplePath} from '../src/shared/scene/model/legacyPolyline'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {editorNodeSpec} from '../src/features/screens/editor/editorNode'
import {objectDisplayBox,objectPropertiesEditable,objectEditable,planWorldObjectTranslation} from '../src/features/screens/editor/editorCapabilities'

function drawing(){
 const objects=[
  {id:'group',type:'group',layerId:'main',transform:[1,0,0,1,20,20],geometry:{width:210,height:170},style:{}},
  {id:'item-2',type:'polyline',parentId:'group',layerId:'main',transform:[1,0,0,1,24,20],
    geometry:{points:[[0,70],[120,70],[120,120]]},style:{stroke:'#94d8f7',strokeWidth:3},bindings:[],actions:[]},
 ]
 return {schemaVersion:1,mode:'hybrid',canvas:{width:6000,height:4500},layers:[{id:'main'}],objects,assets:[]}
}

test('工程样例坐标对在编辑器、发布模型及世界包围盒一致，原始数据不改写',()=>{
 const scene=drawing(),before=structuredClone(scene),line=scene.objects[1]
 const expected=[{x:0,y:70},{x:120,y:70},{x:120,y:120}]
 const node=editorNodeSpec(scene,line,()=>undefined)
 expect(node?.props.points).toEqual(expected)
 expect(node?.matrix).toEqual({a:1,b:0,c:0,d:1,e:44,f:40})
 expect(node?.props.draggable).toBe(false)
 expect(objectDisplayBox(scene,line)).toEqual({x:44,y:110,width:120,height:50,rotation:0})
 expect(objectEditable(scene,line)).toBe(false)
 expect(objectPropertiesEditable(scene,line)).toBe(false)
 expect(planWorldObjectTranslation(scene,line,1,2)).toBeNull()
 const model=buildSceneModel(scene,{},true)
 const shape=model.shapes.find(o=>o.id===line.id)
 expect(shape.geometry.points).toEqual(expected)
 expect(shape.matrix).toEqual([1,0,0,1,44,40])
 expect(scene).toEqual(before)
 line.geometry.points[0][0]=99
 expect(shape.geometry.points[0].x).toBe(0)
})

test('旧坐标对拒绝混合、空洞、非有限、越界及超长数组；常规折线仍可编辑',()=>{
 const bad=[[[1,2]],[[1,2],{x:1,y:2}],[[1,2],[3,4,5]],[[1,2],['3',4]],[[1,2],[NaN,4]],
  [[1,2],[3,Infinity]],[[1,2],[3,100001]],Array(2),Array.from({length:1001},()=>[1,2])]
 for(const points of bad)expect(isTuplePath(points)).toBe(false)
 const scene=drawing(),line=scene.objects[1]
 delete line.parentId
 line.geometry.points=[{x:0,y:3},{x:1,y:2}]
 expect(objectEditable(scene,line)).toBe(true)
 expect(editorNodeSpec(scene,line,()=>undefined)?.props.points).toEqual(line.geometry.points)
})
