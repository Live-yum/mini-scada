import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { resolve } from 'node:path'

// Input is whitelisted Default-capture metadata, not the raw Chromium log.
// Only for one direct cleartext HTTP/1.1 upgraded socket, a full-lifetime log,
// one continuous WebSocket generation, and no dropped log events.
export function alignNetlog({headers,socketBytes,links,offsetMs,pageRows,allowTrailingUndelivered=false,verifiedHTTPPrefixBytes=null}) {
 assert.ok(Number.isSafeInteger(offsetMs),'unknown NetLog time origin')
 const ids=new Set(headers.map(x=>x.source))
 assert.equal(ids.size,1,'need one WS source in a separate capture')
 const [ws]=ids
 const jobs=new Set(links.filter(x=>x.type==='HTTP_STREAM_REQUEST_BOUND_TO_JOB'&&x.source===ws).map(x=>x.dependency))
 const sockets=new Set(links.filter(x=>x.type==='SOCKET_POOL_BOUND_TO_SOCKET'&&jobs.has(x.source)).map(x=>x.dependency))
 assert.equal(sockets.size,1,'missing or ambiguous verified source chain')
 const [socket]=sockets
 let total=0,lastReadIndex=-1,lastReadTick=-1
 const reads=socketBytes.filter(r=>r.source===socket).map(r=>{
  assert.ok(Number.isSafeInteger(r.bytes)&&r.bytes>0&&r.eventIndex>lastReadIndex&&r.tickMs>=lastReadTick,'invalid socket byte stream')
  lastReadIndex=r.eventIndex;lastReadTick=r.tickMs
  const lower=total+1
  total+=r.bytes
  return {...r,lower,upper:total}
 })
 let prior=0, i=-1,hmin=0,hmax=Infinity,lastTick=-1
 const frames=headers.map(row=>{
  const n=Number(row.payload_length)
  assert.ok(Number.isSafeInteger(n)&&n>=0&&!row.masked&&!row.reserved2&&!row.reserved3&&row.tickMs>=lastTick,'unsupported WS framing')
  assert.ok([0,1,2,8,9,10].includes(row.opcode),'unsupported WS opcode')
  if(row.opcode>=8)assert.ok(row.final&&!row.reserved1&&n<=125,'invalid control frame')
  lastTick=row.tickMs
  while(reads[i+1]&&reads[i+1].eventIndex<row.eventIndex)i++
  assert.ok(i>=0,'no read before header')
  assert.ok(reads[i].tickMs<=row.tickMs,'invalid cross-source event time')
  const byteLength=n+(n<126?2:n<=65535?4:10)
  const headerEnd=prior+byteLength-n
  hmin=Math.max(hmin,reads[i].lower-headerEnd)
  hmax=Math.min(hmax,reads[i].upper-headerEnd)
  prior+=byteLength
  return {...row,payloadLength:n,wireEnd:prior}
 })
 assert.ok(hmin<=hmax,'socket bytes and frame-header ordering disagree')
 const measuredPrefixAllowedRange=[hmin,hmax]
 if(verifiedHTTPPrefixBytes!==null){
  assert.ok(Number.isSafeInteger(verifiedHTTPPrefixBytes)&&verifiedHTTPPrefixBytes>=hmin&&verifiedHTTPPrefixBytes<=hmax,
    'actual Go 101 write count disagrees with Chrome header constraints')
  hmin=hmax=verifiedHTTPPrefixBytes
 }
 const find=(pos)=>{
  let low=0,high=reads.length
  while(low<high){const mid=(low+high)>>>1;if(reads[mid].upper<pos)low=mid+1;else high=mid}
  return reads[low]
 }
 const messages=[]
 let active=null,closed=false
 for(const f of frames){
  if(f.opcode===8){closed=true;continue}
  if(f.opcode>=8)continue
  assert.ok(!closed,'data followed close')
  if(f.opcode===1||f.opcode===2){
   assert.equal(active,null,'missing continuation')
   active={opcode:f.opcode,compressed:f.reserved1,startHeaderEpochMs:f.tickMs+offsetMs,uncompressedWirePayload:f.reserved1?null:0,framePayloadBytes:0,frameCount:0}
  }else{
   assert.ok(active&&!f.reserved1,'orphan continuation')
  }
  active.frameCount++
  active.framePayloadBytes+=f.payloadLength
  if(active.uncompressedWirePayload!==null)active.uncompressedWirePayload+=f.payloadLength
  if(!f.final)continue
  const low=find(f.wireEnd+hmin), high=find(f.wireEnd+hmax)
  messages.push({...active,finalHeaderEpochMs:f.tickMs+offsetMs,
   completeReadEarliestEpochMs:low?low.tickMs+offsetMs:null,
   completeReadLatestEpochMs:high?high.tickMs+offsetMs:null,
   completeReadExact:!!low&&!!high&&low.tickMs===high.tickMs})
  active=null
 }
 assert.equal(active,null,'truncated fragmentation or missing final frame')
 assert.ok(pageRows.length>0,'no browser WS callbacks')
 if(allowTrailingUndelivered)assert.ok(pageRows.length<=messages.length,'missing initial NetLog message')
 else assert.equal(pageRows.length,messages.length,'cannot align omissions by nearest timestamp')
 const rows=pageRows.map((row,i)=>{
  assert.equal(row.ordinal??row.wireOrdinal,i+1,'missing JS ordinal')
  const m=messages[i]
  assert.equal(row.opcode??1,m.opcode,'JS/NetLog opcode mismatch')
  assert.ok(m.finalHeaderEpochMs<=(row.epoch??row.callbackEpochMs)+5,'clock mismatch or misalignment')
  if(row.uncompressedBytes!==undefined&&m.uncompressedWirePayload!==null)assert.equal(row.uncompressedBytes,m.uncompressedWirePayload,'decoded byte length differs')
  const cb=row.epoch??row.callbackEpochMs
  if(m.completeReadEarliestEpochMs!==null)assert.ok(m.completeReadEarliestEpochMs<=cb+5,'no causally possible payload read for this ordinal')
  // A loose upper bound can extend beyond callback when the HTTP prefix
  // interval crosses socket reads. Reject that row for complete-read metrics;
  // do not use the callback time itself to calibrate a read timestamp.
  const completeReadAmbiguous=m.completeReadLatestEpochMs!==null&&m.completeReadLatestEpochMs>cb+5
  return {...row,...m,completeReadAmbiguous,readToCallbackLowMs:m.completeReadLatestEpochMs===null||completeReadAmbiguous?null:Math.round((cb-m.completeReadLatestEpochMs)*100)/100,
   readToCallbackHighMs:m.completeReadEarliestEpochMs===null||completeReadAmbiguous?null:Math.round((cb-m.completeReadEarliestEpochMs)*100)/100}
 })
 return {wsSource:ws,tcpSource:socket,prefixByteRange:[hmin,hmax],measuredPrefixAllowedRange,headerCount:headers.length,expectedTextAndBinaryCount:messages.length,receivedCount:rows.length,rows}
}
if(process.argv[2]&&fileURLToPath(import.meta.url)===resolve(process.argv[1]))console.log(JSON.stringify(alignNetlog(JSON.parse(readFileSync(process.argv[2]))),null,2))
