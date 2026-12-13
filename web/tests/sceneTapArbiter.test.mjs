import {afterEach, expect, test, vi} from 'vitest'
import {createSceneTapArbiter, SCENE_DOUBLE_TAP_MS} from '../src/shared/scene/renderer/sceneTapArbiter'

afterEach(()=>vi.useRealTimers())

test('paired taps produce only the double action, while an isolated tap produces exactly one single',()=>{
 vi.useFakeTimers()
 const taps=createSceneTapArbiter()
 const single=vi.fn(), double=vi.fn()
 taps.tap('shape',single,double)
 vi.advanceTimersByTime(80)
 expect(single).not.toHaveBeenCalled()
 taps.tap('shape',single,double)
 vi.advanceTimersByTime(SCENE_DOUBLE_TAP_MS)
 expect(double).toHaveBeenCalledTimes(1)
 expect(single).not.toHaveBeenCalled()
 taps.tap('shape',single,double)
 vi.advanceTimersByTime(SCENE_DOUBLE_TAP_MS)
 expect(single).toHaveBeenCalledTimes(1)
 expect(double).toHaveBeenCalledTimes(1)
})

test('pending actions are independent by node and can be cancelled on pan, deletion and teardown',()=>{
 vi.useFakeTimers()
 const taps=createSceneTapArbiter()
 const a=vi.fn(), b=vi.fn(), double=vi.fn()
 taps.tap('first',a,double)
 taps.tap('second',b,double)
 taps.cancel('first')
 vi.advanceTimersByTime(SCENE_DOUBLE_TAP_MS)
 expect(a).not.toHaveBeenCalled()
 expect(b).toHaveBeenCalledTimes(1)
 taps.tap('first',a,double)
 taps.tap('second',b,double)
 taps.clear()
 vi.advanceTimersByTime(SCENE_DOUBLE_TAP_MS)
 expect(a).not.toHaveBeenCalled()
 expect(b).toHaveBeenCalledTimes(1)
 expect(double).not.toHaveBeenCalled()
})

test('a tap emitted after releasing a pan cannot start a decision timer',()=>{
 vi.useFakeTimers()
 let allowed=true
 const taps=createSceneTapArbiter(()=>allowed)
 const single=vi.fn(), double=vi.fn()
 taps.tap('shape',single,double)
 allowed=false
 taps.clear()
 taps.tap('shape',single,double)
 expect(taps.has('shape')).toBe(false)
 allowed=true
 taps.tap('shape',single,double)
 vi.advanceTimersByTime(SCENE_DOUBLE_TAP_MS)
 expect(single).toHaveBeenCalledTimes(1)
 expect(double).not.toHaveBeenCalled()
})
