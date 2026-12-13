import { expect, it } from 'vitest'
import { buildSceneModel } from '../src/shared/scene/model/sceneModel'
import { sceneFontFamily,sceneReadoutFont } from '../src/shared/scene/model/sceneFont'

const id='a'.repeat(32)
const shape=(id,bindings)=>({id,type:'text',layerId:'main',geometry:{text:'原值 888',width:100,height:25},style:{fontFamily:'Georgia'},transform:[1,0,0,1,0,0],bindings})
const binding=(op,params)=>({property:'text',op,pointIds:[id],params})
const scene={schemaVersion:1,mode:'editable',canvas:{width:500,height:400},layers:[{id:'main'}],objects:[
 shape('readout',[binding('formatNumber',{decimals:2,suffix:' MPa'})]),
 shape('label',[]),shape('plain',[binding('identity')]),
]}
it('adds a numeric face only to explicitly formatted runtime values',()=>{
 const normal=sceneFontFamily('Georgia')
 const live=buildSceneModel(scene,{[id]:{quality:'good',value:1.2}},true)
 const byID=Object.fromEntries(live.shapes.map(s=>[s.id,s]))
 expect(byID.readout.geometry.text).toBe('1.20 MPa')
 expect(byID.readout.numericReadout).toBe(true)
 expect(sceneReadoutFont(byID.readout.style.fontFamily,byID.readout.numericReadout)).toBe('"Mini SCADA Digits", '+normal)
 for(const name of ['plain','label']){
  expect(byID[name].numericReadout).toBeUndefined()
  expect(sceneReadoutFont(byID[name].style.fontFamily,byID[name].numericReadout)).toBe(normal)
 }
 const draft=buildSceneModel(scene,{},false)
 expect(draft.shapes.find(s=>s.id==='readout').numericReadout).toBeUndefined()
 const expired=buildSceneModel(scene,{[id]:{quality:'stale',value:1.2}},true)
 expect(expired.shapes.find(s=>s.id==='readout').geometry.text).toBe('—')
})
