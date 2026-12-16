import { test } from 'vitest'
import assert from 'node:assert/strict'
import { createRealtimeSampleNormalizer, markRealtimeUnavailable, normalizeRealtimeSamples } from '../src/shared/realtime/realtimeQuality'

const time = '2026-12-06T00:00:00.000Z'
test('losing delivery degrades good samples and preserves last valid time without a current value', () => {
  const original = { a: { pointId:'a', quality:'good', value:false, receivedTime:time }, b: { pointId:'b', quality:'bad', value:null } }
  const offline = markRealtimeUnavailable(original)
  assert.deepEqual(offline.a, { pointId:'a', quality:'stale', value:null, receivedTime:time, lastGoodTime:time, rawQuality:'delivery_unavailable' })
  assert.equal(offline.b.quality, 'bad')
  assert.equal(original.a.quality, 'good')
  assert.equal(markRealtimeUnavailable(offline).a.lastGoodTime,time)
})
test('partial snapshots cannot turn missing or malformed samples into healthy values', () => {
  const value = normalizeRealtimeSamples([{pointId:'a',quality:'good',value:0,receivedTime:time}], ['a','b'])
  assert.equal(value.a.value, 0)
  assert.equal(value.a.quality, 'good')
  assert.equal(value.b.quality, 'unknown')
  for (const bad of [null, undefined, Number.NaN, {}, []]) {
    assert.equal(normalizeRealtimeSamples([{pointId:'a',quality:'good',value:bad,receivedTime:time}],['a']).a.quality, 'unknown')
  }
  assert.equal(normalizeRealtimeSamples([{pointId:'a',quality:'good',value:1}],['a']).a.quality, 'unknown')
  assert.equal(normalizeRealtimeSamples([{pointId:'a',quality:'alien',value:1,receivedTime:time}],['a']).a.quality, 'unknown')
  assert.equal(normalizeRealtimeSamples([{pointId:'a',quality:'stale',value:42,receivedTime:time}],['a']).a.value, null)
})
test('uncertain realtime samples keep the value and their own quality label', () => {
  const uncertain = normalizeRealtimeSamples([{pointId:'a',quality:'uncertain',value:42,receivedTime:time}], ['a'])
  assert.equal(uncertain.a.value, 42, 'uncertain 实时值保留')
  assert.equal(uncertain.a.quality, 'uncertain', 'uncertain 保持自身质量，不伪装 good')
  for (const bad of [null, undefined, Number.NaN, {}, []]) {
    const sample = normalizeRealtimeSamples([{pointId:'a',quality:'uncertain',value:bad,receivedTime:time}], ['a']).a
    assert.equal(sample.value, null, '不可显示的 uncertain 值仍掩码')
    assert.equal(sample.quality, 'unknown')
  }
  assert.equal(normalizeRealtimeSamples([{pointId:'a',quality:'uncertain',value:1}], ['a']).a.quality, 'unknown')
  for (const quality of ['bad','stale','unknown']) assert.equal(normalizeRealtimeSamples([{pointId:'a',quality,value:42,receivedTime:time}], ['a']).a.value, null, quality + ' 仍掩码')
  assert.equal(markRealtimeUnavailable({a:{pointId:'a',quality:'uncertain',value:42,receivedTime:time}}).a.value, null, '断流后不再展示旧 uncertain 值')
})
test('the exact subscription is enforced and deltas do not overwrite other samples', () => {
  const sample = {pointId:'a',quality:'good',value:1,receivedTime:time}
  assert.throws(()=>normalizeRealtimeSamples([sample,sample],['a','b']))
  assert.throws(()=>normalizeRealtimeSamples([{...sample,pointId:'c'}],['a','b']))
  assert.throws(()=>normalizeRealtimeSamples([sample],['a','a']))
  assert.deepEqual(Object.keys(normalizeRealtimeSamples([sample],['a','b'],false)),['a'])
})

test('receive and last-good timestamps must be unambiguous, valid RFC3339 calendar times', () => {
  const malformed = [
    '0', '2026-12-06', '2026-02-30T00:00:00Z', '2025-02-29T00:00:00Z',
    '2026-12-06T24:00:00Z', '2026-12-06T00:00:00+02:60', time + '\n',
  ]
  for (const receivedTime of malformed) for (const quality of ['good', 'uncertain']) {
    const sample = normalizeRealtimeSamples([{pointId:'a',quality,value:42,receivedTime,lastGoodTime:time}],['a']).a
    assert.deepEqual(sample,{pointId:'a',quality:'unknown',value:null,lastGoodTime:time,rawQuality:'invalid_received_time'})
  }
  const valid = '2028-02-29T13:15:00.123456789+05:30'
  for (const quality of ['good', 'uncertain']) {
    const sample = normalizeRealtimeSamples([{pointId:'a',quality,value:0,receivedTime:valid,lastGoodTime:'0'}],['a']).a
    assert.deepEqual(sample,{pointId:'a',quality,value:0,receivedTime:valid})
  }
  const stale = normalizeRealtimeSamples([{pointId:'a',quality:'stale',value:42,receivedTime:valid,lastGoodTime:time}],['a']).a
  assert.deepEqual(stale,{pointId:'a',quality:'stale',value:null,receivedTime:valid,lastGoodTime:time})
  assert.deepEqual(markRealtimeUnavailable({a:{pointId:'a',quality:'good',value:42,receivedTime:'0'}}).a,
    {pointId:'a',quality:'stale',value:null,receivedTime:'0',rawQuality:'delivery_unavailable'})
})


test('the published scope admits all 20,000 points; the standard path and overflow still fail closed',()=>{
 const ids=Array.from({length:20000},(_,n)=>'point-'+n)
 const frame=ids.map(pointId=>({pointId,quality:'good',value:1,receivedTime:time}))
 const bounded=createRealtimeSampleNormalizer(ids,20000)
 const decoded=bounded(frame)
 assert.equal(Object.keys(decoded).length,20000)
 assert.equal(decoded[ids.at(-1)].value,1)
 assert.throws(()=>createRealtimeSampleNormalizer([...ids,'outside'],20000))
 assert.throws(()=>normalizeRealtimeSamples([],ids))
 assert.throws(()=>bounded([...frame,{pointId:'outside',quality:'good',value:1,receivedTime:time}]))
 assert.throws(()=>bounded([{pointId:'outside',quality:'good',value:1,receivedTime:time}],false))
 ids.push('after-construction')
 assert.throws(()=>bounded([{pointId:'after-construction',quality:'good',value:1,receivedTime:time}],false))
})
