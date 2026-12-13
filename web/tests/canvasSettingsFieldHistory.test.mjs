import {test} from 'vitest'
import assert from 'node:assert/strict'
import {applySceneHistoryModel,commitCanvasHistory,planCanvasHistory} from '../src/features/screens/editor/editorHistory'

test('canvas appearance and viewport settings keep the immutable picture records and exact undo field',()=>{
  const objects=[{id:'old-image',type:'image',geometry:{assetHash:'b'.repeat(64)}}]
  const layers=[{id:'main'}],assets=[{hash:'b'.repeat(64),kind:'image',mime:'image/png'}]
  const original={schemaVersion:1,mode:'editable',objects,layers,assets,canvas:{width:500,height:300,background:'#11335588'}}
  const updated={...original.canvas,background:'none',fit:'width'}
  const plan=planCanvasHistory(original,updated)
  assert.ok(plan.patch)
  assert.equal(plan.snapshot.objects,objects)
  assert.equal(plan.snapshot.layers,layers)
  assert.equal(plan.snapshot.assets,assets)
  assert.notEqual(plan.snapshot.canvas,updated)
  assert.deepEqual(plan.snapshot.canvas,updated)
  const stacks={undo:[],redo:[]}
  commitCanvasHistory(stacks,plan.patch)
  assert.deepEqual(stacks.undo[0].collections,{})
  assert.deepEqual(Object.keys(stacks.undo[0].fields),['canvas'])
  const restored=applySceneHistoryModel(plan.snapshot,stacks.undo[0],false)
  assert.deepEqual(restored,original)
  assert.equal(restored.objects,objects)
  const replayed=applySceneHistoryModel(restored,stacks.undo[0],true)
  assert.deepEqual(replayed,plan.snapshot)
  const noop=planCanvasHistory(restored,restored.canvas)
  assert.equal(noop.snapshot,restored)
  assert.equal(noop.patch,undefined)
})
