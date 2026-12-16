// Keep all six alternating pairs per scale. Reject partial captures, wrong sizes or a silent
// full-model fallback before producing any timing statistics.
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'

const rows=readFileSync(process.argv[2],'utf8').trim().split('\n').map(line=>JSON.parse(line))
assert.equal(rows.length,24)
const expected=[]
for(let round=1;round<=6;round++)for(const count of round%2?[50000,100000]:[100000,50000]){
 for(const cached of round%2?[false,true]:[true,false])expected.push([round,count,cached])
}
assert.deepEqual(rows.map(r=>[r.round,r.count,r.cached]),expected)
const fixtures = new Map([
 [50000,'bd1202f2965c09983b3119385f9067347c768884416895f30540a37d5407c244'],
 [100000,'6b692f9ecd35d6aa9965da8eb05b15aa4358221ddb27468789890ea3b3c74e10'],
])
for (const key of ['bundle', 'lock']) assert.match(rows[0][key], /^[a-f0-9]{64}$/)
const quantile=(values,p)=>[...values].sort((a,b)=>a-b)[Math.ceil(values.length*p)-1]
const stats=values=>({median:quantile(values,.5),p95:quantile(values,.95),max:Math.max(...values)})
const timing=n=>assert.ok(Number.isFinite(n)&&n>=0)
for(const key of ['bundle','lock','browser']){
 assert.ok(rows[0][key]&&rows.every(r=>r[key]===rows[0][key]),'mismatched '+key)
}
const reports=[]
for(const count of [50000,100000])for(const cached of [false,true]){
 const group=rows.filter(r=>r.count===count&&r.cached===cached)
 assert.deepEqual(group.map(r=>r.round),[1,2,3,4,5,6])
 for(const r of group){
  assert.equal(r.scope,'isolated-partitions')
  assert.equal(r.points,count/10)
  assert.equal(r.complex,count/100)
  assert.equal(r.tiles,count/10000)
  assert.equal(r.normalRetained,count)
  assert.equal(r.adapterNodes,cached?1100*r.tiles:count)
  assert.equal(r.surfaces,cached?r.tiles:0)
  assert.deepEqual(r.raster,[1200,900])
  assert.match(r.fixtureSHA256,/^[a-f0-9]{64}$/)
  assert.equal(r.fixtureSHA256,fixtures.get(count))
  assert.ok(Number.isSafeInteger(r.heapSampleMaxBytes)&&r.heapSampleMaxBytes>0)
  assert.ok(Number.isSafeInteger(r.longTaskCount)&&r.longTaskCount>=0)
  timing(r.longTaskMaxMs)
  timing(r.coldVerifiedMs);timing(r.coldSubmitMs)
  assert.ok(r.coldVerifiedMs>=r.coldSubmitMs)
  assert.deepEqual(r.runs.map(w=>w.changed),[1,50,r.points])
  for(const w of r.runs){
   assert.equal(w.rows.length,24)
   assert.equal(w.controls.length,3)
   w.controls.forEach(timing)
   for(const s of w.rows){
    timing(s.submitMs);timing(s.pixelMs)
    assert.ok(s.pixelMs>=s.submitMs&&s.pixelMs>0)
    assert.ok(Number.isInteger(s.reads)&&s.reads>=1&&s.reads<=12)
    assert.ok(Number.isInteger(s.tiles)&&s.tiles>=1&&s.tiles<=r.tiles)
    if(w.changed===1)assert.equal(s.tiles,1)
    if(w.changed===r.points)assert.equal(s.tiles,r.tiles)
    assert.equal(s.patched,w.changed)
   }
  }
 }
 const workloads=group[0].runs.map(({changed},k)=>{
  const samples=group.flatMap(r=>r.runs[k].rows)
  return {changed,n:samples.length,submit:stats(samples.map(s=>s.submitMs)),
   observedPixels:stats(samples.map(s=>s.pixelMs)),fullControls:group.flatMap(r=>r.runs[k].controls)}
 })
 reports.push({count,cached,browser:rows[0].browser,lock:rows[0].lock,bundle:rows[0].bundle,fixture:group[0].fixtureSHA256,
  cold:group.map(r=>r.coldVerifiedMs),peakHeap:Math.max(...group.map(r=>r.heapSampleMaxBytes)),
  longTasks:group.map(r=>r.longTaskCount),maxLongTaskMs:Math.max(...group.map(r=>r.longTaskMaxMs)),workloads})
}
for(const r of reports)console.log('partition-summary',JSON.stringify(r))
