import { expect,it } from 'vitest'
import { buildSceneModel } from '../src/shared/scene/model/sceneModel'
import { parsePositionRanges } from '../src/shared/scene/model/positionBinding'

const id='a'.repeat(32)
const binding={property:'position',op:'mapRange',pointIds:[id],params:{ranges:[{min:0,max:20,dx:35,dy:60},{min:20,max:90,dx:-30,dy:-50}]}}
const scene={canvas:{width:400,height:300},layers:[{id:'main'}],objects:[
 {id:'plain',type:'text',layerId:'main',transform:[1,0,0,1,0,0],geometry:{text:'固定'},bindings:[]},
 {id:'thing',type:'rect',layerId:'main',transform:[1,0,0,1,100,100],geometry:{width:20,height:20},bindings:[binding]},
]}
it('applies a bounded per-object delta and restores authored location on unknown, without moving unrelated nodes',()=>{
 const base=buildSceneModel(scene,{},true)
 const moved=buildSceneModel(scene,{[id]:{quality:'good',value:19}},true,[id])
 expect(moved.shapes[1].matrix).toEqual([1,0,0,1,135,160])
 expect(moved.shapes[0]).toBe(base.shapes[0])
 expect(moved.changedIds).toEqual(['thing'])
 expect(base.shapes[1].matrix).toEqual([1,0,0,1,100,100])
 const upper=buildSceneModel(scene,{[id]:{quality:'good',value:20}},true,[id])
 expect(upper.shapes[1].matrix).toEqual([1,0,0,1,70,50])
 const expired=buildSceneModel(scene,{[id]:{quality:'stale',value:20}},true,[id])
 expect(expired.shapes[1].matrix).toEqual(scene.objects[1].transform)
 expect(expired.shapes[1].issue).toContain('位置质量不可靠')
 expect(buildSceneModel(scene,{[id]:{quality:'good',value:20}},false).shapes[1].matrix).toEqual(scene.objects[1].transform)
})
it('rejects overlap, coercions and out-of-bounds coordinate parameters',()=>{
 expect(parsePositionRanges({ranges:[{min:0,max:15,dx:5,dy:0},{min:14,max:20,dx:6,dy:0}]})).toBeNull()
 expect(parsePositionRanges({ranges:[{min:0,max:15,dx:'5',dy:0}]})).toBeNull()
 expect(parsePositionRanges({ranges:[{min:0,max:15,dx:4097,dy:0}]})).toBeNull()
})
