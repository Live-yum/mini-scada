import {test,vi} from 'vitest'
import assert from 'node:assert/strict'
import {createSceneMotionPolicy} from '../src/shared/scene/renderer/sceneMotionPolicy'

test('active subscribers share the observers and last release cleans up',()=>{
 const doc=new EventTarget(),media=new EventTarget()
 doc.hidden=false
 media.matches=false
 const add=vi.spyOn(doc,'addEventListener'),remove=vi.spyOn(doc,'removeEventListener')
 const addMedia=vi.spyOn(media,'addEventListener'),removeMedia=vi.spyOn(media,'removeEventListener')
 vi.stubGlobal('document',doc)
 vi.stubGlobal('window',{matchMedia:()=>media})
 try{
  const motion=createSceneMotionPolicy()
  let signals=0
  const notify=()=>{signals++}
  const a=motion.subscribe(notify),b=motion.subscribe(notify)
  assert.deepEqual([add.mock.calls.length,addMedia.mock.calls.length],[1,1])
  doc.hidden=true
  doc.dispatchEvent(new Event('visibilitychange'))
  assert.equal(signals,2)
  assert.equal(motion.hidden,true)
  a();a()
  assert.equal(remove.mock.calls.length,0)
  media.matches=true
  media.dispatchEvent(new Event('change'))
  assert.equal(signals,3)
  assert.equal(motion.reduced,true)
  b()
  assert.deepEqual([remove.mock.calls.length,removeMedia.mock.calls.length],[1,1])
  assert.equal(motion.hidden,false)
 }finally{vi.unstubAllGlobals()}
})
