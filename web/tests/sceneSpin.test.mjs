import { expect, test, vi } from 'vitest'
import { buildSceneModel } from '../src/shared/scene/model/sceneModel'
import { applySceneModel, createSceneState } from '../src/shared/scene/renderer/sceneCanvas'
import { createSceneSpin, spinMatrix } from '../src/shared/scene/renderer/sceneSpin'
const id='1'.repeat(32)
const binding={property:'spin',op:'bool',pointIds:[id]}
const part={id:'rotor',type:'polyline',layerId:'main',transform:[1,0,0,1,40,60],style:{fill:'#447099'},
 geometry:{width:40,height:40,closed:true,points:[{x:0,y:0},{x:40,y:10},{x:0,y:40}]},bindings:[binding],actions:[]}
const doc=(objects=[part])=>({canvas:{width:200,height:150},layers:[{id:'main'}],objects})
const samples=(value,quality='good')=>({[id]:{value,quality}})
const model=(value,quality)=>buildSceneModel(doc(),samples(value,quality),true)

test('rotation only runs on Good true on a closed leaf, never for wrong type or bad quality',()=>{
 expect(model(true).shapes[0].spin).toBe(true)
 expect(model(false).shapes[0].spin).toBeUndefined()
 expect(model(1).shapes[0].spin).toBeUndefined()
 expect(model(true,'bad').shapes[0].spin).toBeUndefined()
 expect(model(true,'bad').issues.join(' ')).toContain('持续旋转质量不可靠')
 expect(buildSceneModel(doc([{...part,geometry:{...part.geometry,closed:false}}]),samples(true),true).shapes[0].spin).toBeUndefined()
 expect(buildSceneModel(doc([{...part,bindings:[binding,binding]}]),samples(true),true).shapes[0].spin).toBeUndefined()
 expect(buildSceneModel(doc(),samples(true),false).shapes[0].spin).toBeUndefined()
})

test('point delta starts and stops spin on the actual retained node and restores the base affine matrix',()=>{
 class Node{constructor(props){this.props=props}setTransform(matrix){this.matrix=matrix}add(){}on(){}}
 const engine={Rect:Node,Ellipse:Node,Text:Node,Image:Node,Line:Node,Group:Node}
 const target={children:[],add(x){this.children.push(x)},remove(x){this.children=this.children.filter(y=>x!==y)}}
 const state=createSceneState()
 const published=doc()
 buildSceneModel(published,samples(false),true)
 const delta=buildSceneModel(published,samples(true),true,[id])
 expect(delta.changedIds).toContain('rotor')
 applySceneModel(target,engine,delta,1,undefined,{},state)
 const node=target.children[0], rotor=state.spin.get('rotor')
 const base=rotor.base
 node.setTransform(spinMatrix(base,rotor.cx,rotor.cy,45))
 expect(node.matrix).not.toEqual(base)
 applySceneModel(target,engine,model(true,'bad'),1,undefined,{},state)
 expect(target.children[0]).toBe(node)
 expect(node.matrix).toEqual(base)
 expect(state.spin.size).toBe(0)
 const centre=spinMatrix(base,20,20,90)
 expect(centre.a*20+centre.c*20+centre.e).toBeCloseTo(60)
 expect(centre.b*20+centre.d*20+centre.f).toBeCloseTo(80)
})

test('one capped surface clock pauses for reduced motion, visibility and destruction',()=>{
 vi.useFakeTimers()
 const media={matches:false,addEventListener:vi.fn(),removeEventListener:vi.fn()}
 const doc={hidden:false,addEventListener:vi.fn(),removeEventListener:vi.fn()}
 vi.stubGlobal('window',{matchMedia:()=>media});vi.stubGlobal('document',doc)
 let time=0
 const controller=createSceneSpin(()=>time)
 const item={shape:{setTransform:vi.fn()},base:{a:1,b:0,c:0,d:1,e:10,f:20},angle:0,cx:20,cy:20}
 const set=new Map([['one',item]])
 try{
  controller.sync(set,null)
  expect(vi.getTimerCount()).toBe(1)
  time=60;vi.advanceTimersByTime(50)
  expect(item.angle).toBeGreaterThan(0)
  const phase=item.angle
  media.matches=true;media.addEventListener.mock.calls[0][1]()
  expect(item.shape.setTransform.mock.lastCall[0]).toEqual(item.base)
  expect(vi.getTimerCount()).toBe(0)
  time=6000;vi.advanceTimersByTime(500)
  expect(item.angle).toBe(phase)
  doc.hidden=true;media.matches=false;media.addEventListener.mock.calls[0][1]()
  expect(vi.getTimerCount()).toBe(0)
  doc.hidden=false;doc.addEventListener.mock.calls[0][1]()
  expect(vi.getTimerCount()).toBe(1)
  controller.sync(new Map(),null)
  expect(vi.getTimerCount()).toBe(0)
  expect(doc.removeEventListener).toHaveBeenCalled()
 }finally{controller.stop();vi.unstubAllGlobals();vi.useRealTimers()}
})
