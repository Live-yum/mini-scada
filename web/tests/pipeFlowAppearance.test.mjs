import {expect,test} from 'vitest'
import {pipeFlowMotion,readPipeFlowAppearance} from '../src/shared/scene/model/pipeFlow'

test('flow appearance keeps old boolean/signed defaults; reverses and scales only when requested',()=>{
 const baseline=readPipeFlowAppearance({})
 expect(pipeFlowMotion(baseline)).toEqual({step:4,cycle:32})
 expect(pipeFlowMotion(baseline,1)).toEqual({step:-4,cycle:12})
 expect(pipeFlowMotion(baseline,-1)).toEqual({step:4,cycle:12})
 const changed=readPipeFlowAppearance({flowRate:2,flowReverse:true})
 expect(pipeFlowMotion(changed,1)).toEqual({step:8,cycle:12})
 expect(pipeFlowMotion(changed,-1)).toEqual({step:-8,cycle:12})
 expect(pipeFlowMotion(changed)).toEqual({step:-8,cycle:32})
 for(const rate of [undefined,'2',0,5,Infinity,NaN]){
  expect(readPipeFlowAppearance({flowRate:rate,flowReverse:'true'})).toEqual({rate:1,reverse:false})
 }
})

test('high speeds advance in substeps rather than aliasing across a full dash cycle',async()=>{
 const {vi}=await import('vitest')
 const {createSceneAnimations}=await import('../src/shared/scene/renderer/sceneAnimations')
 vi.useFakeTimers()
 const anim=createSceneAnimations({hidden:false,reduced:false,subscribe:()=>()=>{}})
 try{
  const base={shape:{dashOffset:0},offset:0,direction:1,appearance:{rate:4,reverse:false}}
  anim.sync({flow:new Map([['pipe',base]])},{flowShapes:[base],blinkShapes:[]},null)
  vi.advanceTimersByTime(30)
  expect(base.shape.dashOffset).toBe(8)
  vi.advanceTimersByTime(30)
  expect(base.shape.dashOffset).toBe(4)
 }finally{anim.stop();vi.useRealTimers()}
})
