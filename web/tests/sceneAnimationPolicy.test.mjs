import { afterEach,expect,it,vi } from 'vitest'
import { createSceneAnimations } from '../src/shared/scene/renderer/sceneAnimations'

afterEach(()=>{vi.unstubAllGlobals();vi.useRealTimers()})
it('pauses timers while hidden, and keeps reduced-motion blink visible and flow stationary',()=>{
 vi.useFakeTimers()
 const doc=new EventTarget(), motion=new EventTarget()
 doc.hidden=false;motion.matches=false
 vi.stubGlobal('document',doc)
 vi.stubGlobal('window',{matchMedia:()=>motion})
 const blink={shape:{opacity:.8},opacity:.8},flow={shape:{dashOffset:0},direction:1,offset:0}
 const state={blink:new Map([['a',blink]]),flow:new Map([['b',flow]])}
 const drawn={blinkShapes:[blink],flowShapes:[flow]}
 const animation=createSceneAnimations()
 animation.sync(state,drawn,null)
 expect(vi.getTimerCount()).toBe(2)
 vi.advanceTimersByTime(500)
 expect(blink.shape.opacity).toBeCloseTo(.16)
 doc.hidden=true;doc.dispatchEvent(new Event('visibilitychange'))
 expect(vi.getTimerCount()).toBe(0)
 const hidden=flow.offset
 vi.advanceTimersByTime(500)
 expect(flow.offset).toBe(hidden)
 motion.matches=true;motion.dispatchEvent(new Event('change'))
 doc.hidden=false;doc.dispatchEvent(new Event('visibilitychange'))
 expect(blink.shape.opacity).toBe(.8)
 expect(flow.shape.dashOffset).toBe(0)
 expect(vi.getTimerCount()).toBe(0)
 motion.matches=false;motion.dispatchEvent(new Event('change'))
 expect(vi.getTimerCount()).toBe(2)
 vi.advanceTimersByTime(120)
 expect(flow.offset).not.toBe(hidden)
 animation.sync({blink:new Map(),flow:new Map()},{blinkShapes:[],flowShapes:[]},null)
 expect(vi.getTimerCount()).toBe(0)
 motion.dispatchEvent(new Event('change'))
 expect(vi.getTimerCount()).toBe(0)
 animation.stop()
 expect(vi.getTimerCount()).toBe(0)
 motion.dispatchEvent(new Event('change'))
 expect(vi.getTimerCount()).toBe(0)
})
