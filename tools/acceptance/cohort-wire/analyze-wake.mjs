import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {resolve} from 'node:path'
process.on('uncaughtException',e=>{const at=String(e?.stack).match(/analyze-wake[.]mjs:(\d+):/); console.error('private wake phase clocks or lineage invalid: '+(at?.[1]??'unknown'));process.exit(2)})
const dir=resolve(process.argv[2]??'')
const read=name=>JSON.parse(readFileSync(resolve(dir,name),'utf8'))
const {n,points,transport,capture:c}=read('page-0.json')
const g=read('go-write.json')
assert([33,50000,100000].includes(n)&&c.seen===points&&g.scope===points)
assert(g.omitted===0&&g.omittedTicks===0&&g.omittedCache===0&&g.failedWrites===0)
const bySeq=new Map(),marks=new Map()
let writes=[]
for(const [i,r] of g.rows.entries()){
 assert.equal(r.wireOrdinal,i+1)
 assert(r.write.startUs>0&&r.write.closeEndUs>=r.write.startUs)
 if(i)assert(writes[i-1].closeEndUs<=r.write.startUs)
 writes.push(r.write)
 if(['delta','snapshot'].includes(r.op)){
  assert(!bySeq.has(r.seq))
  bySeq.set(r.seq,r)
 }
}
const key=(slot,rev,source)=>[slot,rev,source].join('/')
for(const m of g.cacheVisibility){
 assert(m.slot>=0&&m.slot<5&&m.revision>0)
 assert(m.afterUnlockUs>=m.beforeUnlockUs&&m.beforeUnlockUs>=m.cachePutUs&&m.cachePutUs>=m.receivedUs)
 const k=key(m.slot,m.revision,m.receivedUs)
 assert(!marks.has(k))
 marks.set(k,m)
}
assert(marks.size>=120)
const period=100_000
const planned=g.ticks.map(a=>a.tickUs)
for(let i=0;i<g.ticks.length;i++){
 const t=g.ticks[i]
 assert(t.tickUs<=t.selectedUs+1000&&t.projectStartUs>=t.selectedUs&&t.projectEndUs>=t.projectStartUs&&t.compareEndUs>=t.projectEndUs)
 if(i)assert(t.selectedUs>=g.ticks[i-1].selectedUs&&t.tickUs>g.ticks[i-1].tickUs&&Math.abs((t.tickUs-g.ticks[i-1].tickUs)-Math.round((t.tickUs-g.ticks[i-1].tickUs)/period)*period)<1000)
}
const overlap=(left,right,start,end)=>Math.max(0,Math.min(right,end)-Math.max(left,start))
const sumWrite=(a,b)=>writes.reduce((v,w)=>v+overlap(a,b,w.startUs,w.closeEndUs),0)
const samples=c.pointPixels.filter(x=>c.nominalStart<=x.bucket&&x.bucket<c.nominalEnd)
const age=(x)=>x.atMs-x.ageMs
const out=[]
let omittedSnapshot=0,ambiguous=0,preProject=0,dataAfterTick=0,exact=0
for(const x of samples){
 const r=bySeq.get(x.seq)
 assert(r)
 if(r.op==='snapshot'){omittedSnapshot++;continue}
 const t=r.tick,w=r.write
 assert.equal(r.markerReceivedMs[x.marker],Math.round(age(x)))
 const m=marks.get(key(x.marker,r.markerRevisions[x.marker],r.markerReceivedUs[x.marker]))
 if(!m){ambiguous++;continue}
 if(m.beforeUnlockUs>t.projectStartUs)preProject++
 if(m.beforeUnlockUs>t.tickUs)dataAfterTick++
 // Cache availability is bracketed by the lock release. The stable lower
 // bound is t0 just before release. Upper bound is after unlock; to avoid
 // overstating waiting use this upper bound for intervals that follow.
 const origin=Math.min(m.afterUnlockUs,t.projectStartUs)
 const beforeNominal=Math.min(t.projectStartUs,Math.max(origin,t.tickUs))
 const totalWriter=sumWrite(origin,t.projectStartUs)
 const writerWithinNominal=sumWrite(origin,beforeNominal)
 const afterNominalBlock=totalWriter-writerWithinNominal
 const values={receivedToVisibleUpper:m.afterUnlockUs-m.receivedUs,visibleClockWidth:m.afterUnlockUs-m.beforeUnlockUs,
   earliestNominalUnoccupied:beforeNominal-origin-writerWithinNominal,
   previousSendOccupancy:totalWriter,
   eligibleButNotSelectedUnoccupied:t.projectStartUs-beforeNominal-afterNominalBlock,
   readyToProject:Math.max(0,t.projectStartUs-m.afterUnlockUs),
   schedulerLate:t.selectedUs-t.tickUs,
   projection:t.projectEndUs-t.projectStartUs,compare:t.compareEndUs-t.projectEndUs,
   afterCompareBeforeWrite:w.startUs-t.compareEndUs,
   jsonBeforeWriting:w.bodyStartUs-w.encodeStartUs,
   bodyOrCompress:w.bodyEndUs-w.bodyStartUs,finishWrite:w.closeEndUs-w.closeStartUs,
   wholeWrite:w.closeEndUs-w.startUs}
 assert(w.bodyCalls===1&&values.receivedToVisibleUpper>=0&&values.earliestNominalUnoccupied>=0&&values.eligibleButNotSelectedUnoccupied>=0)
 assert(values.earliestNominalUnoccupied+values.previousSendOccupancy+values.eligibleButNotSelectedUnoccupied===values.readyToProject)
 exact++
 out.push(values)
}
assert(exact>=(n===33?100:400))
function q(k){
 const vals=out.map(x=>x[k]/1000).sort((a,b)=>a-b)
 const f=p=>+vals[Math.ceil(vals.length*p)-1].toFixed(2)
 return {n:vals.length,p50:f(.5),p95:f(.95),max:f(1)}
}
const phase=Object.fromEntries(Object.keys(out[0]).map(k=>[k,q(k)]))
const neverWentBack=planned.slice(1).filter((v,i)=>v>planned[i]+1.5*period).length
console.log(JSON.stringify({n,points,transport,nTicks:g.ticks.length,emptyTicks:g.ticks.filter(x=>x.changed===0).length,
 skippedTickSpacing:neverWentBack,independentlyRendered:samples.length,exact,omittedSnapshot,ambiguous,visibleAfterProjectStarted:preProject,visibleAfterPlannedTick:dataAfterTick,phase},null,2))
