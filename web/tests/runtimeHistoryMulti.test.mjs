import { test } from 'vitest'
import assert from 'node:assert/strict'
import {normalizeMultiHistory} from '../src/features/runtime/runtimeHistoryMulti'

const VERSION = 'a'.repeat(32)
const ID1 = '1'.repeat(32), ID2 = '2'.repeat(32)
function sample(timeMs, value, quality = 'good') { return {timeMs, value, quality} }
function valid() {
  return {
    versionId: VERSION,
    startMs: 3600000,
    endMs: 7200000,
    points: [
      {point: {id: ID1, code: 'p1', name: '压力', type: 'float64', unit: 'MPa'}, samples: [sample(3600000, 1.5), sample(3600001, null, 'bad')], truncated: false},
      {point: {id: ID2, code: 'p2', name: '运行', type: 'bool', unit: ''}, samples: [sample(3600002, true)], truncated: false}
    ]
  }
}
test('normalizes a valid object-scoped multi-point history payload', () => {
  const payload = valid()
  assert.equal(normalizeMultiHistory(payload, VERSION), payload)
})
test('rejects unvalidated multi-point history payloads', () => {
  const cases = []
  cases.push(['wrong version', () => { const v = valid(); v.versionId = 'b'.repeat(32); return v }])
  cases.push(['bad window', () => { const v = valid(); v.endMs = v.startMs + 1; return v }])
  cases.push(['no points', () => { const v = valid(); v.points = []; return v }])
  cases.push(['too many points', () => { const v = valid(); v.points = Array.from({length: 6}, (_, i) => ({point: {id: String(i).padStart(32, '0'), code: 'p', name: 'n', type: 'text', unit: ''}, samples: [], truncated: false})); return v }])
  cases.push(['duplicate point', () => { const v = valid(); v.points[1].point.id = ID1; return v }])
  cases.push(['bad point type', () => { const v = valid(); v.points[0].point.type = 'int16'; return v }])
  cases.push(['truncated without full page', () => { const v = valid(); v.points[0].truncated = true; return v }])
  cases.push(['out of window sample', () => { const v = valid(); v.points[0].samples[0].timeMs = v.endMs; return v }])
  cases.push(['unsorted samples', () => { const v = valid(); v.points[0].samples = [sample(3600002, 1), sample(3600001, 2)]; return v }])
  cases.push(['bad quality', () => { const v = valid(); v.points[0].samples[0].quality = 'excellent'; return v }])
  cases.push(['non-finite value', () => { const v = valid(); v.points[0].samples[0].value = Infinity; return v }])
  cases.push(['object value', () => { const v = valid(); v.points[0].samples[0].value = {raw: 1}; return v }])
  cases.push(['too many samples', () => { const v = valid(); v.points[0].samples = Array.from({length: 201}, (_, i) => sample(3600000 + i, i)); return v }])
  for (const [name, build] of cases) {
    assert.throws(() => normalizeMultiHistory(build(), VERSION), Error, name)
  }
  assert.throws(() => normalizeMultiHistory(null, VERSION))
})
