import { test } from 'vitest'
import assert from 'node:assert/strict'
import { runtimeVisibility, runtimeVisibilityChain } from '../src/shared/scene/model/runtimeVisibility'

const binding = { property: 'visible', op: 'bool', pointIds: ['point'], params: {}, badPolicy: 'placeholder' }
test('good boolean controls visibility', () => {
  assert.deepEqual(runtimeVisibility(binding, { point: { quality: 'good', value: true } }), { visible: true, issue: '' })
  assert.deepEqual(runtimeVisibility(binding, { point: { quality: 'good', value: false } }), { visible: false, issue: '' })
})

test('ancestor visibility controls descendants and uncertain quality stays visible', () => {
  const parent = { bindings: [{ ...binding, pointIds: ['parent'] }] }
  const child = { bindings: [{ ...binding, pointIds: ['child'] }] }
  const samples = { parent: { quality: 'good', value: false }, child: { quality: 'good', value: true } }
  assert.deepEqual(runtimeVisibilityChain([child, parent], samples), { visible: false, issue: '' })
  samples.parent = { quality: 'stale', value: false }
  assert.deepEqual(runtimeVisibilityChain([child, parent], samples), { visible: true, issue: '可见性质量不可靠' })
  samples.child = { quality: 'good', value: false }
  assert.deepEqual(runtimeVisibilityChain([child, parent], samples), { visible: true, issue: '可见性质量不可靠' })
})

test('unsupported or duplicate visibility is never allowed to hide descendants', () => {
  const child = { bindings: [{ ...binding, pointIds: ['child'] }] }
  const samples = { child: { quality: 'good', value: false }, point: { quality: 'good', value: false } }
  assert.deepEqual(runtimeVisibilityChain([child, { bindings: [{ ...binding, op: 'compare' }] }], samples), { visible: true, issue: '存在未支持的绑定' })
  assert.deepEqual(runtimeVisibilityChain([child, { bindings: [binding, binding] }], samples), { visible: true, issue: '存在重复的可见性绑定' })
})
test('unreliable, missing and malformed samples never hide equipment', () => {
  for (const sample of [undefined, { quality: 'bad', value: false }, { quality: 'stale', value: false }, { quality: 'uncertain', value: false }, { quality: 'good', value: 'false' }, { quality: 'good', value: 0 }]) {
    const output = runtimeVisibility(binding, sample ? { point: sample } : {})
    assert.equal(output.visible, true)
    assert.notEqual(output.issue, '')
  }
})
test('unsupported operators and options are explicitly rejected', () => {
  for (const patch of [{ op: 'compare' }, { pointIds: ['point', 'other'] }, { params: { invert: true } }, { badPolicy: 'lastGood' }]) {
    assert.deepEqual(runtimeVisibility({ ...binding, ...patch }, { point: { quality: 'good', value: false } }), { visible: true, issue: '存在未支持的绑定' })
  }
})
test('threshold compare controls visibility with the same fail-safe', () => {
  const compare = { property: 'visible', op: 'compare', pointIds: ['point'], params: { operator: '>', value: 50 }, badPolicy: 'placeholder' }
  const good = value => ({ point: { quality: 'good', value } })
  assert.deepEqual(runtimeVisibility(compare, good(60)), { visible: true, issue: '' })
  assert.deepEqual(runtimeVisibility(compare, good(50)), { visible: false, issue: '' })
  assert.deepEqual(runtimeVisibility({ ...compare, params: { operator: '>=', value: 50 } }, good(50)), { visible: true, issue: '' })
  assert.deepEqual(runtimeVisibility({ ...compare, params: { operator: '==', value: 50 } }, good(50)), { visible: true, issue: '' })
  for (const sample of [undefined, { quality: 'bad', value: 60 }, { quality: 'stale', value: 60 }, { quality: 'good', value: '60' }, { quality: 'good', value: NaN }, { quality: 'good', value: Infinity }]) {
    const output = runtimeVisibility(compare, sample ? { point: sample } : {})
    assert.equal(output.visible, true)
    assert.notEqual(output.issue, '')
  }
  for (const patch of [{ params: {} }, { params: { operator: '>', value: '50' } }, { params: { operator: '>', value: 50, extra: 1 } }, { params: { operator: '!==', value: 50 } }, { params: { value: 50 } }, { pointIds: ['point', 'other'] }, { badPolicy: 'lastGood' }]) {
    assert.deepEqual(runtimeVisibility({ ...compare, ...patch }, good(60)), { visible: true, issue: '存在未支持的绑定' })
  }
  const parent = { bindings: [{ ...compare, pointIds: ['parent'] }] }
  const child = { bindings: [] }
  assert.deepEqual(runtimeVisibilityChain([child, parent], { parent: { quality: 'good', value: -1 } }), { visible: false, issue: '' })
  assert.deepEqual(runtimeVisibilityChain([child, parent], { parent: { quality: 'bad', value: -1 } }), { visible: true, issue: '可见性质量不可靠' })
})


test('multi-input visibility shares compiled evaluation and keeps bad input visible',()=>{
  const both={...binding,op:'all',pointIds:['point','other']}
  const good=value=>({quality:'good',value})
  assert.deepEqual(runtimeVisibility(both,{point:good(false),other:good(true)}),{visible:false,issue:''})
  assert.deepEqual(runtimeVisibility({...both,op:'any'},{point:good(false),other:good(true)}),{visible:true,issue:''})
  assert.deepEqual(runtimeVisibility(both,{point:good(false)}),{visible:true,issue:'多点可见性输入不可靠'})
  assert.deepEqual(runtimeVisibility(both,{point:good(false),other:good(1)}),{visible:true,issue:'多点可见性要求布尔值'})
  assert.deepEqual(runtimeVisibility({...both,pointIds:['point','point']},{point:good(false)}),{visible:true,issue:'存在未支持的绑定'})
})
