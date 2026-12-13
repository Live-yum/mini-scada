import { test } from 'vitest'
import assert from 'node:assert/strict'
import { boundedRuntimeJSON, createRuntimeRequestGate } from '../src/features/runtime/runtimeRequests'

test('a hung response or JSON body times out and aborts the fetch', async () => {
  for (const phase of ['fetch','body']) {
    let innerSignal
    const fetcher = async (_url, options) => {
      innerSignal = options.signal
      if (phase === 'fetch') return new Promise(() => {})
      return { json: () => new Promise(() => {}) }
    }
    await assert.rejects(boundedRuntimeJSON(fetcher, '/', {}, undefined, 20), /超时/)
    assert.equal(innerSignal.aborted, true)
  }
})

test('superseded or unmounted requests abort and cannot become current again', async () => {
  const gate = createRuntimeRequestGate(), first = gate.begin()
  let finish
  const fetcher = () => new Promise(resolve => { finish = resolve })
  const pending = boundedRuntimeJSON(fetcher, '/', {}, first.signal, 1000)
  const next = gate.begin()
  await assert.rejects(pending, { name: 'AbortError' })
  finish({ json: async () => ({old: true}) })
  assert.equal(first.current(), false)
  assert.equal(next.current(), true)
  gate.cancel()
  assert.equal(next.signal.aborted, true)
  assert.equal(next.current(), false)
})

test('a successful JSON response is returned unchanged', async () => {
  const response = { ok:true, status:200, json: async () => ({data:{value:0}}) }
  assert.deepEqual(await boundedRuntimeJSON(async () => response, '/'), { response, data:{data:{value:0}} })
})
