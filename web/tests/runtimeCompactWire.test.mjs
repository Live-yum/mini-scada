import {test} from 'vitest'
import assert from 'node:assert/strict'
import {createRuntimeStreamClient,runtimeStreamURL} from '../src/features/runtime/runtimeStreamClient'
import {createRealtimeSampleNormalizer} from '../src/shared/realtime/realtimeQuality'
const time='2026-12-06T00:00:00.123456789Z'
const id='c'.repeat(32),version='a'.repeat(32)
const tuple={i:id,v:42,q:'good',t:time,s:'simulator',c:'connected',g:true}
const legacy={pointId:id,value:42,quality:'good',receivedTime:time,lastGoodTime:time,source:'simulator'}
test('compact projection is equivalent, scoped, and preserves quality failures',()=>{
 const validate=createRealtimeSampleNormalizer([id,'other'],20_000)
 assert.deepEqual(validate([tuple],true,'compact-v1'),validate([legacy]))
 assert.deepEqual(validate([{pointId:'other',value:null,quality:'unknown'},tuple],true,'compact-v1'),validate([{pointId:'other',value:null,quality:'unknown'},legacy]))
 assert.throws(()=>validate([tuple]))
 assert.throws(()=>validate([{...tuple,g:false}],true,'compact-v1'))
 assert.throws(()=>validate([[...'n']],true,'compact-v1'))
 assert.throws(()=>validate([{...tuple,i:'outside'}],true,'compact-v1'))
 assert.throws(()=>validate([tuple,legacy],true,'compact-v1'))
 const stale={i:id,v:9,q:'stale',t:time,s:'opcua',c:'disconnected',r:'offline',g:true}
 assert.equal(validate([stale],false,'compact-v1')[id].value,null)
 assert.equal(validate([stale],false,'compact-v1')[id].quality,'stale')
 assert.equal(validate([stale],false,'compact-v1')[id].lastGoodTime,time)
 const wrong={...tuple,t:'2026-02-30T00:00:00Z'}
 assert.equal(validate([wrong],false,'compact-v1')[id].quality,'unknown')
})
function session(compact){
 const sockets=[],frames=[],invalid=[]
 let count=0
 class Socket{
  constructor(url){this.url=url;sockets.push(this)}
  send(){}
  close(){this.closed=true}
  read(message){this.onmessage?.({data:JSON.stringify(message)})}
 }
 const client=createRuntimeStreamClient({slug:'scope',location:{protocol:'https:',host:'example.test'},
  WebSocket:Socket,acceptCompactSamples:compact,
  setTimeout(){return ++count},clearTimeout(){},now:()=>1000,
  onSamples:(samples,meta)=>frames.push({samples,meta}),onInvalid:reason=>invalid.push(reason)})
 client.start(version)
 return {client,socket:sockets[0],frames,invalid}
}
test('negotiation falls back to legacy and rejects a format change within a live stream',()=>{
 const snapshot={op:'snapshot',version,seq:1,watermark:1,streamId:'new',samples:[tuple],sampleEncoding:'compact-v1'}
 const a=session(true)
 assert.match(a.socket.url,/&samples=compact-v1$/)
 a.socket.read(snapshot)
 assert.equal(a.client.getState(),'live')
 assert.equal(a.frames[0].meta.sampleEncoding,'compact-v1')
 a.socket.read({op:'delta',seq:2,watermark:2,samples:[legacy]})
 assert.equal(a.frames.length,1)
 assert.equal(a.invalid.length,1)
 const b=session(true)
 const legacySnapshot={...snapshot,sampleEncoding:undefined,samples:[legacy]}
 b.socket.read(legacySnapshot)
 assert.equal(b.client.getState(),'live')
 b.socket.read({op:'delta',seq:2,watermark:3,samples:[legacy]})
 assert.equal(b.frames.length,2)
 assert.equal(b.frames[1].meta.sampleEncoding,undefined)
 const c=session(false)
 assert.equal(c.socket.url,runtimeStreamURL({protocol:'https:',host:'example.test'},'scope',version))
 c.socket.read(snapshot)
 assert.equal(c.frames.length,0);assert.equal(c.invalid.length,1)
 a.client.stop();b.client.stop();c.client.stop()
})
