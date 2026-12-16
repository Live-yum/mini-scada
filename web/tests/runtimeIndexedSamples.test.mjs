import {test} from 'vitest'
import assert from 'node:assert/strict'
import {createRealtimeSampleNormalizer,RUNTIME_INDEXED_ENCODING} from '../src/shared/realtime/realtimeQuality'
import {createRuntimeStreamClient} from '../src/features/runtime/runtimeStreamClient'
const P='a'.repeat(32),Q='b'.repeat(32),OUT='c'.repeat(32)
const decode=createRealtimeSampleNormalizer([Q,P],20000)
const iso='2026-12-16T00:00:00'
const base=Date.parse(iso+'Z')/1000
const frame=(full,overrides={})=>[{b:base,i:[0,1],v:[12,42],t:[123456789,1000000000],m:[['good','simulator','','connected']],...(full?{r:[P,Q]}:{}),...overrides}]
test('indexed UTC nanoseconds and row metadata project exactly like the old source',()=>{
 const data=frame(true,{a:[1,0],m:[['stale','simulator','lost','offline'],['good','simulator','','connected']],
  l:[{i:1,t:iso+'+01:00'}],s:[{i:0,t:iso+'Z'}]})
 const expected=decode([
  {i:P,v:12,q:'good',s:'simulator',t:iso+'.123456789Z',g:true},
  {i:Q,v:42,q:'stale',s:'simulator',r:'lost',t:'2026-12-16T00:00:01Z',l:iso+'+01:00'},
 ],true,'compact-v1')
 assert.deepEqual(decode(data,true,RUNTIME_INDEXED_ENCODING),expected)
 const absent=decode(frame(false,{l:[{i:0,t:null}]}),false,RUNTIME_INDEXED_ENCODING)
 assert.equal(absent[P].lastGoodTime,undefined)
 const backward=decode(frame(false,{t:[-1,0]}),false,RUNTIME_INDEXED_ENCODING)
 assert.equal(backward[P].receivedTime,'2026-12-15T23:59:59.999999999Z')
})
test('indexed wire refuses unauthorized or unstable roster, duplicate slots, invalid and mixed sources atomically',()=>{
 for(const raw of [
  frame(true,{r:[P,OUT]}),frame(true,{r:[Q,P]}),frame(false,{i:[0,0]}),
  frame(false,{i:[0,2]}),frame(false,{t:[NaN,0]}),frame(false,{t:[Number.MAX_SAFE_INTEGER,0]}),
  frame(false,{l:[{i:0,t:'invalid'}]}),frame(false,{s:[{i:0,t:null}]}),
  frame(false,{o:[{pointId:OUT,quality:'unknown'}]}),
  frame(false,{i:[0],v:[1],t:[0],o:[{pointId:P,quality:'unknown'}]}),
 ])assert.throws(()=>decode(raw,Object.hasOwn(raw[0],'r'),RUNTIME_INDEXED_ENCODING))
 assert.throws(()=>decode(frame(false,{r:[P,Q]}),false,RUNTIME_INDEXED_ENCODING))
 assert.throws(()=>decode(frame(false),true,RUNTIME_INDEXED_ENCODING))
})
test('explicit indexed negotiation keeps old compatibility and requires a new good snapshot after invalid data',()=>{
 const sockets=[],tasks=new Map(),invalid=[]
 let last,requested
 class Socket{
  constructor(url){this.readyState=1;sockets.push(this);requested=url}
  send(){}
  close(){this.readyState=3}
  msg(x){this.onmessage({data:JSON.stringify(x)})}
 }
 const c=createRuntimeStreamClient({slug:'dense',location:{protocol:'http:',host:'localhost'},WebSocket:Socket,
  acceptCompactSamples:true,acceptIndexedSamples:true,now:()=>0,backoff:[1000],
  setTimeout:(fn,delay)=>{tasks.set(fn,delay);return fn},clearTimeout:id=>tasks.delete(id),
  onSamples:(samples,meta)=>{last=decode(samples,meta.kind==='snapshot',meta.sampleEncoding)},onInvalid:x=>invalid.push(x)})
 c.start('d'.repeat(32));assert.equal(requested.endsWith('&samples=indexed-v1'),true)
 sockets[0].msg({op:'snapshot',streamId:'one',seq:1,sampleEncoding:RUNTIME_INDEXED_ENCODING,samples:frame(true)})
 assert.equal(last[P].value,12);assert.equal(c.getSeq(),1)
 sockets[0].msg({op:'delta',seq:2,sampleEncoding:RUNTIME_INDEXED_ENCODING,samples:frame(false,{i:[1,1]})})
 assert.equal(c.getSeq(),1);assert.equal(c.getState(),'retrying');assert.equal(sockets[0].readyState,3);assert.equal(invalid.length,1)
 const retry=Array.from(tasks).find(([,ms])=>ms===1000)?.[0];assert.ok(retry);retry()
 sockets[1].msg({op:'snapshot',streamId:'new-legacy',seq:1,samples:[{pointId:P,value:9,quality:'good',receivedTime:iso+'Z'}]})
 assert.equal(last[P].value,9);assert.equal(last[Q].quality,'unknown');assert.equal(c.getState(),'live')
 c.stop()
})
