import { test, expect } from 'vitest'
import { createRuntimeSampleFrames } from '../src/features/runtime/runtimeSampleFrames.ts'

function queue() {
 const callbacks=[], published=[], canceled=[]
 const frames=createRuntimeSampleFrames(next=>published.push({...next}),callback=>{
  const n=callbacks.push(callback)-1
  return ()=>canceled.push(n)
 })
 return {frames,callbacks,published,canceled}
}

test('visual batching retains the latest validated value per point and commits one publication',()=>{
 const {frames,callbacks,published,canceled}=queue()
 frames.push({})
 frames.push({one:{value:3,quality:'good'},two:{value:4,quality:'good'}})
 frames.push({one:{value:7,quality:'bad'}})
 expect(callbacks).toHaveLength(1)
 expect(published).toHaveLength(0)
 callbacks[0]()
 expect(canceled).toEqual([0])
 expect(published).toEqual([{one:{value:7,quality:'bad'},two:{value:4,quality:'good'}}])
})

test('an invalidation can drain metadata without publishing a still-good frame',()=>{
 const {frames,callbacks,published}=queue()
 frames.push({one:{value:3,quality:'good'}})
 expect(frames.take()?.one).toEqual({value:3,quality:'good'})
 callbacks[0]()
 expect(published).toEqual([])
 expect(frames.take()).toBeNull()
})

test('an old scheduled callback cannot publish after snapshot, disconnect or a new generation',()=>{
 const {frames,callbacks,published}=queue()
 frames.push({before:'old'})
 frames.discard()
 frames.push({after:'new'})
 callbacks[0]()
 expect(published).toHaveLength(0)
 callbacks[1]()
 callbacks[1]() // Both watchdog and animation callback could have been queued.
 expect(published).toEqual([{after:'new'}])
})
