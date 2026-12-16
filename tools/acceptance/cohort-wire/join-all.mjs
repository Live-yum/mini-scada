import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {resolve} from 'node:path'
import {captureOnDisk,sourceChainCounts} from './netlog-safe.mjs'
process.on('uncaughtException',()=>{console.error('strict five-point join rejected its input');process.exit(2)})
import {alignNetlog} from './align-local-netlog.mjs'

const [dir,raw]=process.argv.slice(2)
assert(dir&&raw&&/^\/dev\/shm\/scada-raster-[a-zA-Z0-9]+\/netlog[.]json$/.test(raw))
const d=resolve(dir)
const load=name=>JSON.parse(readFileSync(resolve(d,name),'utf8'))
const {n,points,capture:c,transport}=load('page-0.json')
const {rows:ws,streams,wireTruncated,socketCount,clockRows}=load('page-wire.json')
const go=load('go-write.json')
assert([33,50000,100000].includes(n)); assert.equal(points,n===33?32:n/5)
assert.equal(c.observedEncoding,transport==='indexed'?'indexed-v1':n===33?'legacy':'compact-v1')
assert.equal(c.seen,points); assert.equal(go.scope,points)
assert.equal(wireTruncated,0); assert.equal(socketCount,1)
assert.deepEqual(streams,[go.streamId])
assert.equal(go.omitted,0); assert.equal(go.failedWrites,0)
assert(ws.length<=go.rows.length&&ws.length>10)
assert.equal(clockRows.length,3)
assert(Math.max(...clockRows.map(d=>Math.max(0,d.lowerEpochMs-d.wallEpochMs,d.wallEpochMs-d.upperEpochMs)))<=3)
const captured=captureOnDisk(raw,d)
assert(captured.metadata&&!captured.failureKind&&captured.report.invalidSocketReadRows===0&&captured.report.invalidLinkRows===0)
const chain=sourceChainCounts(captured.metadata)
assert(chain.wsSources===1&&chain.tcpSocketCandidates===1&&chain.selectedSocketReadsBeforeFirstWebSocketHeader>0)
const exact=alignNetlog({...captured.metadata,pageRows:ws,allowTrailingUndelivered:true,verifiedHTTPPrefixBytes:go.upgradeBytes})
assert.equal(exact.rows.length,ws.length)
const bySeq=new Map()
for(const [i,raw] of ws.entries()){
 const s=go.rows[i], net=exact.rows[i]
 assert.equal(i+1,raw.wireOrdinal); assert.equal(i+1,s.wireOrdinal)
 assert.equal(s.op,raw.op)
 if(!['delta','snapshot'].includes(s.op))continue
 assert.equal(s.seq,raw.seq)
 assert(!bySeq.has(s.seq))
 bySeq.set(s.seq,{s,net})
}
const q=(inputs)=>{
 const a=[...inputs].sort((x,y)=>x-y)
 assert(a.length&&a.every(Number.isFinite))
 const at=p=>Math.round(a[Math.ceil(a.length*p)-1]*100)/100
 return {n:a.length,p50:at(.5),p95:at(.95),max:at(1)}
}
const cohort=c.samples.filter(j=>j.bucket>=c.nominalStart&&j.bucket<c.nominalEnd).map(v=>{
 const out=v.seqs.map((seq,k)=>{
  const {s,net}=bySeq.get(seq)
  assert(net.completeReadExact&&!net.completeReadAmbiguous)
  const col=v.atMs-v.agesMs[k], callback=v.atMs-v.callbackToPixelMs[k], received=net.completeReadLatestEpochMs
  assert(Math.abs(col-s.markerReceivedMs[k])<=1.1&&callback+1.1>=net.callbackEpochMs&&col<=callback&&callback<=v.atMs)
  assert(v.atMs>=c.startsMs&&v.atMs<c.observeEndsMs&&received<=callback+5)
  return {collectorToRead:received-col,goReturnToRead:received-s.returnUs/1000,readToCallback:callback-received,
    callbackToPixel:v.atMs-callback,collectorToPixel:v.atMs-col,col,callback,received}
 })
 return {out,collectSpan:Math.max(...out.map(m=>m.col))-Math.min(...out.map(m=>m.col)),
  receiveSpan:Math.max(...out.map(m=>m.received))-Math.min(...out.map(m=>m.received)),
  callbackSpan:Math.max(...out.map(m=>m.callback))-Math.min(...out.map(m=>m.callback)),
  latestCallbackToPixel:v.atMs-Math.max(...out.map(m=>m.callback)),submitToPixel:v.submitToPixelMs,oneSeq:new Set(v.seqs).size===1}
})
assert(cohort.length>=(n===33?24:30)&&new Set(c.samples.map(x=>x.bucket)).size===c.samples.length)
const eligible=c.samples.filter(x=>c.nominalStart<=x.bucket&&x.bucket<c.nominalEnd)
const eligiblePoint=c.pointPixels.filter(x=>c.nominalStart<=x.bucket&&x.bucket<c.nominalEnd)
const pointWire=eligiblePoint.map(x=>{
  const {s,net}=bySeq.get(x.seq)
  assert(net.completeReadExact&&!net.completeReadAmbiguous)
  const collected=x.atMs-x.ageMs,callback=x.atMs-x.callbackMs
  assert(Math.abs(collected-s.markerReceivedMs[x.marker])<=1.1)
  assert(net.completeReadLatestEpochMs<=callback+5&&callback<=x.atMs)
  return {marker:x.marker,collectorToRead:net.completeReadLatestEpochMs-collected,goReturnToRead:net.completeReadLatestEpochMs-s.returnUs/1000,
    readToCallback:callback-net.completeReadLatestEpochMs,callbackToPixel:x.callbackMs,collectorToPixel:x.ageMs}
})
if(n===33)assert(pointWire.length>=120)
const nFull=c.nominalEnd-c.nominalStart, onTime=eligible.filter(x=>Math.max(...x.agesMs)<=250).length
const pointOnTime=eligiblePoint.filter(x=>x.ageMs<=250).length
const counts={nFull,nominalOnTime:onTime,nominalLate:eligible.length-onTime,nominalUnconfirmed:nFull-eligible.length,pointOnTime,pointLate:eligiblePoint.length-pointOnTime,pointUnconfirmed:5*nFull-eligiblePoint.length}
const phases=['collectorToRead','goReturnToRead','readToCallback','callbackToPixel','collectorToPixel']
const pointSlots=Array.from({length:5},(_,i)=>Object.fromEntries(phases.map(k=>[k,q(cohort.map(x=>x.out[i][k]))])))
const group=Object.fromEntries(['collectSpan','receiveSpan','callbackSpan','latestCallbackToPixel','submitToPixel'].map(k=>[k,q(cohort.map(x=>x[k]))]))
const independent=Array.from({length:5},(_,i)=>Object.fromEntries(phases.map(k=>[k,q(pointWire.filter(x=>x.marker===i).map(x=>x[k]))])))
const stageP95={frames:q(c.frameGapMs),probe:q(c.readMs)}
const observed=eligible.map(x=>Math.max(...x.agesMs))
console.log(JSON.stringify({n,points,transport,counts,groupAge:q(observed),
 pointAge:q(pointWire.map(x=>x.collectorToPixel)),onlyMatchedCohorts:cohort.length,countOneSeq:cohort.filter(x=>x.oneSeq).length,
 conditionalOnFivePointCombination:pointSlots,independent,group,stageP95,over50:c.frameGapMs.filter(x=>x>50).length,
 longestKnownPhysicalHold:Math.max(...c.holds.map(x=>x.durationMs)),longestKnownAlreadyOver250:Math.max(...c.holds.map(x=>x.staleHoldMs))},null,2))
