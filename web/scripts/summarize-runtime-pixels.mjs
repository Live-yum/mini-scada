// node web/scripts/summarize-runtime-pixels.mjs smoke.jsonl measured.jsonl
// Requires a complete, alternating independent two-bundle A/B, not a smoke run.
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'

const rows=file=>readFileSync(file,'utf8').trim().split('\n').map(line=>JSON.parse(line))
const smoke=rows(process.argv[2]),long=rows(process.argv[3])
const all=smoke.concat(long)
const keys=['previous','runtime']
const sizes=[1,50,500]
const unique=values=>new Set(values).size
assert.equal(smoke.length,12)
assert.equal(long.length,240)
assert.equal(unique(all.map(r=>r.lock)),1)
assert.equal(unique(all.map(r=>r.browser)),1)
assert.equal(unique(all.map(r=>r.bundle)),2)
for(const key of keys)assert.equal(unique(all.filter(r=>r.strategy===key).map(r=>r.bundle)),1)
for(const [rows,isSmoke] of [[smoke,true],[long,false]]){
 let cursor=0
 for(const ratio of isSmoke?[1,2]:[1]){
  for(let pair=1;pair<=(isSmoke?1:40);pair++){
   for(const changed of sizes){
    for(const strategy of pair%2?keys:keys.slice().reverse()){
     const r=rows[cursor++]
     assert.deepEqual([r.ratio,r.pair,r.changed,r.strategy,r.smoke,r.objects,r.points,r.warmup,r.rows.length],
      [ratio,pair,changed,strategy,isSmoke,5000,500,12,isSmoke?3:20])
     for(const row of r.rows){
      assert.equal(row.touched,10*changed)
      assert.ok(Number.isInteger(row.reads)&&row.reads>=1&&row.reads<=12)
      for(const field of ['modelMs','applyMs','submitMs','verifiedMs','heap'])assert.ok(Number.isFinite(row[field])&&row[field]>=0,field)
      assert.ok(row.heap>0&&row.verifiedMs>=row.submitMs)
     }
    }
   }
  }
 }
}
function stats(values){
 assert.ok(values.length&&values.every(v=>Number.isFinite(v)&&v>=0))
 values.sort((a,b)=>a-b)
 return [.5,.95,1].map(q=>Number(values[Math.ceil(q*values.length)-1].toFixed(3)))
}
console.log('environment',JSON.stringify({browser:long[0].browser,lock:long[0].lock,
 bundles:keys.map(k=>long.find(r=>r.strategy===k).bundle),quantiles:['median','p95','max']}))
for(const strategy of keys){
 const sessions=long.filter(r=>r.strategy===strategy)
 console.log('first-frame',JSON.stringify({strategy,pages:sessions.length,
  submitMs:stats(sessions.map(r=>r.coldSubmitMs)),verifiedMs:stats(sessions.map(r=>r.coldVerifiedMs))}))
 for(const changed of sizes){
  const group=sessions.filter(r=>r.changed===changed),values=group.flatMap(r=>r.rows)
  assert.equal(values.length,800)
  console.log('warm',JSON.stringify({strategy,changed,frames:values.length,
   perPairP95:group.map(r=>stats(r.rows.map(v=>v.submitMs))[1]),
   ...Object.fromEntries(['modelMs','applyMs','submitMs','verifiedMs','heap','reads'].map(k=>[k,stats(values.map(v=>v[k]))]))}))
 }
}
