import { test } from 'vitest'
import assert from 'node:assert/strict'
import { historyQuery, chartValue, sampleQuality, chartSeries, normalizeHistoryResponse } from '../src/features/history/historyQuery'

const form = {pointIds:['p'],start:'2025-01-01T00:00:00Z',end:'2025-01-02T00:00:00Z',mode:'raw',aggregation:'avg',bucketMs:60000}

test('validates and snapshots query parameters before paging', () => {
  const query = historyQuery(form)
  assert.equal(query.start, '2025-01-01T00:00:00.000Z')
  assert.deepEqual(query.pointIds, ['p'])
  assert.deepEqual(historyQuery({...form, pointIds:['p','q']}).pointIds, ['p','q'])
  assert.notDeepEqual(historyQuery({...form, pointIds:['other']}), query)
  assert.notDeepEqual(historyQuery({...form, end:'2025-01-03T00:00:00Z'}), query)
  for (const patch of [{pointIds:[]},{pointIds:['']},{start:'bad'},{end:form.start},{mode:'aggregate',bucketMs:0},{mode:'aggregate',bucketMs:1.5}]) assert.throws(() => historyQuery({...form,...patch}))
})

test('boolean values use steps and invalid or unsafe values become gaps', () => {
  assert.equal(chartValue(true, 'good','bool').value, 1)
  assert.equal(chartValue(false, 'good','bool').value, 0)
  assert.equal(chartValue(false, 'bad','bool').value, null)
  assert.equal(chartValue('9007199254740991', 'good','int64').value, Number.MAX_SAFE_INTEGER)
  assert.deepEqual(chartValue('9007199254740992', 'good','int64'), {value:null,precisionLost:true})
  assert.equal(chartValue('hello', 'good','int64').value, null)
  assert.equal(chartValue('123', 'good', 'text').value, null)
  assert.equal(sampleQuality('raw', undefined), 'unknown')
  assert.equal(sampleQuality('raw', 'aggregate'), 'unknown')
  assert.equal(sampleQuality('aggregate', undefined), 'aggregate')
  assert.equal(chartValue(5, sampleQuality('raw', undefined),'float64').value, null)
  assert.equal(chartValue(5, sampleQuality('aggregate', undefined),'float64').value, 5)
  assert.equal(chartValue(true,'good','float64').value,null)
  assert.equal(chartValue(1,'good','bool').value,null)
  assert.equal(chartValue(2.5,'good','int32').value,null)
  assert.equal(chartValue(2.5,'aggregate','int32','avg').value,2.5)
  assert.equal(chartValue('2.500000000','aggregate','int64','avg').value,2.5)
  assert.equal(chartValue('9007199254740992.500000000','aggregate','int64','avg').value,null)
  assert.deepEqual(chartSeries([{timeMs:0,value:1,quality:'aggregate'},{timeMs:2000,value:2,quality:'aggregate'}], 'aggregate', 1000, 'float64').data, [[0,1],[1000,null],[2000,2]])
})

test('history response must belong to selected points and have bounded ordered type-correct samples',()=>{
  const query=historyQuery(form), id=query.pointIds[0], t='2025-01-01T01:00:00Z'
  const result={items:[{pointId:id,samples:[{time:t,value:42,quality:'good'}]}],nextCursor:''}
  assert.equal(normalizeHistoryResponse(result,query,{p:'int32'}).items[0].samples[0].value,42)
  assert.throws(()=>normalizeHistoryResponse({...result,items:[{...result.items[0],pointId:'other'}]},query,{p:'int32'}))
  assert.throws(()=>normalizeHistoryResponse({...result,items:[{pointId:id,samples:[{time:t,value:true,quality:'good'}]}]},query,{p:'int32'}))
  assert.throws(()=>normalizeHistoryResponse({...result,items:[{pointId:id,samples:[{time:t,value:1,quality:'good'},{time:t,value:2,quality:'good'}]}]},query,{p:'int32'}))
  assert.equal(normalizeHistoryResponse({...result,items:[{pointId:id,samples:[{time:t,value:42,quality:'bad'}]}]},query,{p:'int32'}).items[0].samples[0].value,null)
  const average={...query,mode:'aggregate',aggregation:'avg'}
  assert.equal(normalizeHistoryResponse({...result,items:[{pointId:id,samples:[{time:t,value:'12.500000000'}]}]},average,{p:'int64'}).items[0].samples[0].value,'12.500000000')
})

test('multi-point response returns one item per point and rejects duplicates or missing types',()=>{
  const query=historyQuery({...form, pointIds:['a','b']}), t='2025-01-01T01:00:00Z'
  const result={items:[{pointId:'a',samples:[{time:t,value:1,quality:'good'}]},{pointId:'b',samples:[{time:t,value:2,quality:'good'}]}],nextCursor:''}
  const normalized=normalizeHistoryResponse(result,query,{a:'int32',b:'int32'})
  assert.equal(normalized.items.length,2)
  assert.equal(normalized.items[0].pointId,'a')
  assert.throws(()=>normalizeHistoryResponse({...result,items:[result.items[0],result.items[0]]},query,{a:'int32',b:'int32'}))
  assert.throws(()=>normalizeHistoryResponse(result,query,{a:'int32'}))
})

test('missing raw and aggregate values are unknown and remain chart gaps',()=>{
  const raw=historyQuery(form), id=raw.pointIds[0], t='2025-01-01T01:00:00Z'
  const response=value=>({items:[{pointId:id,samples:[{time:t,...value}]}],nextCursor:''})
  for(const [query,sample] of [[raw,{value:null,quality:'good'}],[raw,{quality:'good'}],[{...raw,mode:'aggregate',aggregation:'avg'},{value:null}],[{...raw,mode:'aggregate',aggregation:'avg'},{}]]){
    const normalized=normalizeHistoryResponse(response(sample),query,{p:'float64'}).items[0].samples[0]
    assert.equal(normalized.value,null);assert.equal(normalized.quality,'unknown');assert.equal(chartValue(normalized.value,normalized.quality,'float64').value,null)
  }
  const bad=normalizeHistoryResponse(response({value:null,quality:'bad'}),raw,{p:'float64'}).items[0].samples[0]
  assert.equal(bad.quality,'bad');assert.equal(bad.value,null)
})

test('uncertain samples keep their value and quality so charts and tables can show them',()=>{
  const query=historyQuery(form), id=query.pointIds[0], t='2025-01-01T01:00:00Z'
  const response={items:[{pointId:id,samples:[{time:t,value:42,quality:'uncertain'}]}],nextCursor:''}
  const sample=normalizeHistoryResponse(response,query,{p:'float64'}).items[0].samples[0]
  assert.equal(sample.value,42,'uncertain 历史值不再被掩码')
  assert.equal(sample.quality,'uncertain','uncertain 质量标签保留，不伪装 good')
  assert.equal(chartValue(sample.value,sample.quality,'float64').value,42,'图表值非 null')
  assert.equal(chartValue(5,'uncertain','float64').value,5)
  assert.equal(chartValue(true,'uncertain','bool').value,1)
  assert.deepEqual(chartSeries([{timeMs:0,value:1,quality:'good'},{timeMs:1000,value:5,quality:'uncertain'},{timeMs:2000,value:9,quality:'stale'}],'raw',0,'float64').data,[[0,1],[1000,5],[2000,null]],'只有 bad/stale/unknown 留空')
  for(const quality of ['bad','stale','unknown'])assert.equal(chartValue(5,quality,'float64').value,null,quality+' 仍掩码')
  const missing=normalizeHistoryResponse({items:[{pointId:id,samples:[{time:t,quality:'uncertain'}]}],nextCursor:''},query,{p:'float64'}).items[0].samples[0]
  assert.equal(missing.value,null);assert.equal(missing.quality,'unknown','uncertain 无值沿后端契约折叠为 unknown')
  const average={...query,mode:'aggregate',aggregation:'avg'}
  assert.equal(normalizeHistoryResponse({items:[{pointId:id,samples:[{time:t,value:1.5}]}],nextCursor:''},average,{p:'float64'}).items[0].samples[0].value,1.5,'aggregate 行为不变')
})
