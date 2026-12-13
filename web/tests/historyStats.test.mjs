import { test } from 'vitest'
import assert from 'node:assert/strict'
import {historyStats, historyTextEvents} from '../src/features/history/historyStats'

test('raw statistics count only safe good numerical samples on this page', () => {
  const samples = [
    {timeMs:1,value:'0',quality:'good'}, {timeMs:2,value:'10',quality:'good'},
    {timeMs:3,value:'9007199254740992',quality:'good'}, {timeMs:4,value:'100',quality:'bad'},
    {timeMs:5,value:null,quality:'good'}, {timeMs:6,value:'3',quality:'aggregate'},
    {timeMs:NaN,value:'5',quality:'good'}
  ]
  const stats = historyStats(samples,'int64')
  assert.deepEqual([stats.total,stats.included,stats.excluded],[7,2,5])
  assert.deepEqual([stats.min,stats.max,stats.mean,stats.first,stats.last],[0,10,5,0,10])
  assert.equal(historyStats([], 'float64').mean,null)
})
test('nonfinite, wrong types, booleans and text are not coerced to numbers', () => {
  const rows = [{timeMs:1,value:true,quality:'good'},{timeMs:2,value:false,quality:'good'},{timeMs:3,value:0,quality:'good'},{timeMs:4,value:true,quality:'unknown'}]
  const values = historyStats(rows,'bool')
  assert.deepEqual([values.total,values.included,values.excluded,values.trueCount,values.falseCount],[4,2,2,1,1])
  assert.equal(historyStats(rows,'float64').included,1)
  assert.equal(historyStats([{timeMs:1,value:'42',quality:'good'}],'text').included,1)
  assert.equal(historyStats([{timeMs:1,value:Infinity,quality:'good'}],'float64').included,0)
})

test('text events list only good string samples and report truncation', () => {
  const samples = [
    {timeMs:1,value:'START',quality:'good'},
    {timeMs:2,value:5,quality:'good'},
    {timeMs:3,value:'STOP',quality:'bad'},
    {timeMs:4,value:'STALE',quality:'stale'},
    {timeMs:5,value:'RUN',quality:'good'},
    {timeMs:-1,value:'NEGATIVE',quality:'good'},
    {timeMs:6,value:'X'.repeat(500),quality:'good'}
  ]
  const events = historyTextEvents(samples, 2)
  assert.equal(events.total, 3)
  assert.equal(events.items.length, 2)
  assert.equal(events.truncated, true)
  assert.deepEqual(events.items.map(x => x.value), ['START', 'RUN'])
  const all = historyTextEvents(samples)
  assert.equal(all.truncated, false)
  assert.equal(all.items[2].value.length, 200)
})
test('average remains finite for opposite extreme values', () => {
  const stats = historyStats([{timeMs:1,value:1e308,quality:'good'},{timeMs:2,value:-1e308,quality:'good'}],'float64')
  assert.equal(stats.mean,0)
  const maxValues = Array.from({length:1000}, (_,i) => ({timeMs:i,value:Number.MAX_VALUE,quality:'good'}))
  assert.equal(historyStats(maxValues, 'float64').mean, Number.MAX_VALUE)
})
