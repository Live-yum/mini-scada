import {afterEach,expect,test,vi} from 'vitest'
import {wheelZoom} from '../src/shared/scene/model/sceneViewport'
import {createWheelZoom} from '../src/shared/scene/renderer/wheelZoom'

afterEach(()=>vi.unstubAllGlobals())

test('one notch is gentle, trackpad motion is proportional and opposite steps cancel',()=>{
 const step=wheelZoom(1,-100)
 expect(step).toBeGreaterThan(1.04)
 expect(step).toBeLessThan(1.05)
 expect(wheelZoom(1,-1)).toBeLessThan(1.001)
 expect(wheelZoom(1,-3,1)).toBe(step)
 expect(wheelZoom(1,-1,2)).toBe(step)
 expect(wheelZoom(1,-1000)).toBe(step)
 expect(wheelZoom(step,100)).toBe(1)
 expect(wheelZoom(4,-100)).toBe(4)
 expect(wheelZoom(.1,100,0,.1)).toBe(.1)
})

test('continuous input progresses every frame, keeps its anchor and honors cancellation',()=>{
 let now=0,callback,zoom=1
 vi.stubGlobal('window',{})
 vi.stubGlobal('performance',{now:()=>now})
 vi.stubGlobal('requestAnimationFrame',cb=>{callback=cb;return 1})
 vi.stubGlobal('cancelAnimationFrame',()=>{callback=undefined})
 const fresh=[]
 const wheel=createWheelZoom((z,x,y,newAnchor)=>{zoom=z;fresh.push(newAnchor)})
 const push=(clientX=10)=>wheel.push({clientX,clientY:30,deltaY:-100,deltaMode:0},zoom)
 for(let i=0;i<5;i++){
  push()
  const previous=zoom
  callback(now+=16)
  expect(zoom).toBeGreaterThan(previous)
  expect(zoom).toBeLessThan(1.25)
 }
 callback(now+=90)
 expect(zoom).toBe(1.25)
 expect(fresh).toEqual([true,false,false,false,false,false])
 push()
 callback(now+=16)
 push(20)
 callback(now+=16)
 expect(fresh.slice(-2)).toEqual([true,true])
 wheel.cancel()
 expect(callback).toBeUndefined()
})

test('reduced motion applies the smaller step without animation',()=>{
 vi.stubGlobal('window',{matchMedia:()=>({matches:true})})
 const apply=vi.fn()
 createWheelZoom(apply).push({clientX:20,clientY:30,deltaY:-100,deltaMode:0},1)
 expect(apply).toHaveBeenCalledWith(wheelZoom(1,-100),20,30,true)
})
