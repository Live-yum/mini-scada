// Usage: node web/scripts/summarize-leafer-runtime-frames.mjs smoke.jsonl pairs.jsonl
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {createHash} from 'node:crypto'

const read=file=>readFileSync(file,'utf8').trim().split('\n').map(row=>JSON.parse(row))
const smoke=read(process.argv[2]),pairs=read(process.argv[3])
const release=JSON.parse(readFileSync(new URL('../package.json',import.meta.url),'utf8')).dependencies['leafer-ui']
const lock=createHash('sha256').update(readFileSync(new URL('../package-lock.json',import.meta.url))).digest('hex')
const arms=['before','after'],sizes=[1,50,500],bundles=new Map()
const {browser,fixture,interval}=pairs[0]
assert.ok(interval===0||interval===100)
assert.match(fixture,/^[a-f0-9]{64}$/)
assert.match(browser,/^\d+\./)
for(const [pages,isSmoke] of [[smoke,true],[pairs,false]]){
 let cursor=0
 for(const dpr of isSmoke?[1,2]:[1]){
  for(let pair=1;pair<=(isSmoke?1:8);pair++)for(const changed of sizes){
   for(const arm of pair%2?arms:arms.slice().reverse()){
    const p=pages[cursor++]
    assert.deepEqual([p.smoke,p.dpr,p.pair,p.arm,p.changed,p.objects,p.points,p.warm,p.rows.length],
     [isSmoke,dpr,pair,arm,changed,5000,500,6,isSmoke?3:60])
    assert.equal(p.interval,interval)
    assert.deepEqual([p.browser,p.release,p.lock,p.fixture],[browser,release,lock,fixture])
    assert.ok(Number.isSafeInteger(p.retained)&&p.retained>0)
    assert.match(p.bundle,/^[a-f0-9]{64}$/)
    if(!bundles.has(arm))bundles.set(arm,p.bundle)
    else assert.equal(bundles.get(arm),p.bundle)
    for(const [i,row] of p.rows.entries()){
     assert.ok(Number.isInteger(row.frames)&&row.frames>0&&row.frames<=12)
     assert.ok(Number.isFinite(row.ms)&&row.ms>0)
     assert.ok(Number.isFinite(row.spacingMs)&&row.spacingMs>0&&row.spacingMs>=interval-3)
     assert.ok(Number.isSafeInteger(row.heap)&&row.heap>0)
     assert.equal(row.phase,i%3)
    }
   }
  }
 }
 assert.equal(cursor,pages.length)
}
assert.notEqual(bundles.get('before'),bundles.get('after'))
console.log('environment',JSON.stringify({browser,release,lock,fixture,interval,bundles:Object.fromEntries(bundles),quantiles:['median','p95','p99','max']}))
function stats(values){
 const sorted=values.slice().sort((a,b)=>a-b)
 return [.5,.95,.99,1].map(q=>Number(sorted[Math.ceil(q*sorted.length)-1].toFixed(3)))
}
function summarize(changed,arm){
 const group=pairs.filter(p=>p.changed===changed&&p.arm===arm),rows=group.flatMap(p=>p.rows)
 return {samples:rows.length,peakHeapBytes:Math.max(...rows.map(row=>row.heap)),
  retainedBytes:stats(group.map(page=>page.retained)),spacingMs:stats(rows.map(r=>r.spacingMs)),ms:stats(rows.map(r=>r.ms)),frames:stats(rows.map(r=>r.frames)),
  badMs:stats(rows.filter(r=>r.phase===1).map(r=>r.ms)),recoveryMs:stats(rows.filter(r=>r.phase===2).map(r=>r.ms)),
  pairP95:group.map(page=>stats(page.rows.map(r=>r.ms))[1])}
}
for(const changed of sizes){
 const [before,after]=arms.map(arm=>summarize(changed,arm))
 const fasterPairs=before.pairP95.filter((p,i)=>after.pairP95[i]<p).length
 const p95Ratio=Number((after.ms[1]/before.ms[1]).toFixed(4))
 console.log('runtime-frames',JSON.stringify({changed,before,after,p95Ratio,fasterPairs}))
 // Enforce the frame scheduling contract independently of VM wall-time jitter.
 assert.ok(after.frames[0]<=2&&after.frames[0]<before.frames[0],'unexpected wrapper frame')
}
