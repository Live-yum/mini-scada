import { test } from 'vitest'
import assert from 'node:assert/strict'
import {createHash} from 'node:crypto'
import {assetURL,createImageAssets} from '../src/shared/scene/assets/imageAssets'
const png=(width=1,height=1,tail=0)=>Uint8Array.from([137,80,78,71,13,10,26,10,0,0,0,13,73,72,68,82,width>>>24,(width>>>16)&255,(width>>>8)&255,width&255,height>>>24,(height>>>16)&255,(height>>>8)&255,height&255,tail])
const bytes=png()
const hash=createHash('sha256').update(bytes).digest('hex'), version='a'.repeat(32), scope={kind:'draft',key:'b'.repeat(32),version}
const digest=data=>createHash('sha256').update(data).digest()
const response=(data=bytes,type='image/png',headers={})=>new Response(data,{status:200,headers:{'content-type':type,...headers}})
const manager=(fetcher,changes,extra={})=>createImageAssets((urls,missing)=>changes.push({urls,missing}),{fetcher,digest,createURL:()=> 'blob:ok',revokeURL:()=>{},decode:async()=>{},...extra})
test('URLs require a validated scope, version and content hash',()=>{
 assert.equal(assetURL(scope,hash),`/api/v1/screens/${scope.key}/assets/${hash}?version=${version}`)
 assert.equal(assetURL({kind:'runtime',key:'pump-1',version},hash),`/api/v1/runtime/pump-1/assets/${hash}?version=${version}`)
 assert.equal(assetURL({kind:'stage',key:scope.key,version},hash),`/api/v1/imports/${version}/screens/${scope.key}/assets/${hash}`)
 for(const bad of [{...scope,key:'https://example.com'}, {...scope,version:''},{kind:'runtime',key:'../evil',version}])assert.equal(assetURL(bad,hash),'')
 for(const bad of [{kind:'stage',key:'../screens/x',version},{kind:'stage',key:scope.key,version:'../batch'},{kind:'stage',key:scope.key.toUpperCase(),version},{kind:'stage',key:scope.key,version:version+'?x=1'},{kind:'stage',key:scope.key,version:'C'.repeat(32)}])assert.equal(assetURL(bad,hash),'')
 assert.equal(assetURL(scope,'https://example.com/a.png'),'')
})
test('only verified, bounded images become object URLs',async()=>{
 const changes=[], calls=[], revoked=[];const assets=manager(async(url,options)=>{calls.push([url,options]);return response()},changes,{revokeURL:url=>revoked.push(url)})
 await assets.start(scope,[hash]);assert.equal(changes.at(-1).urls[hash],'blob:ok');assert.equal(changes.at(-1).missing,false);assert.equal(calls[0][1].redirect,'error');assets.clear();assert.deepEqual(revoked,['blob:ok'])
 for(const reply of [response(bytes,'image/svg+xml'),response(bytes,'image/png',{'content-length':String(51*1024*1024)}),response(Uint8Array.from([1,2,3])),response(Uint8Array.from([...bytes,4]))]){const c=[];await manager(async()=>reply,c).start(scope,[hash]);assert.equal(c.at(-1).missing,true);assert.deepEqual(c.at(-1).urls,{})}
 let fetched=false;const c=[];await manager(async()=>{fetched=true;return response()},c).start(scope,['https://example.com/a.png']);assert.equal(fetched,false);assert.equal(c.at(-1).missing,true)
})
test('a late response from an obsolete version is discarded and its request aborted',async()=>{
 let resolveOld, oldSignal;const changes=[],revoked=[]
 const assets=manager((url,{signal})=>{if(url.includes(version)){oldSignal=signal;return new Promise(r=>{resolveOld=r})}return Promise.resolve(response())},changes,{revokeURL:url=>revoked.push(url)})
 const old=assets.start(scope,[hash]);const next=assets.start({...scope,version:'c'.repeat(32)},[hash]);await next;assert.equal(oldSignal.aborted,true);const before=changes.length;resolveOld(response());await old;assert.equal(changes.length,before);assert.equal(changes.at(-1).urls[hash],'blob:ok')
})
test('switching staged batch or screen aborts the old request and ignores late results',async()=>{
 const oldBatch='a'.repeat(32),newBatch='c'.repeat(32),screen='b'.repeat(32),otherScreen='d'.repeat(32)
 for(const next of [{kind:'stage',key:screen,version:newBatch},{kind:'stage',key:otherScreen,version:oldBatch}]){
  let resolveOld,oldSignal;const changes=[],calls=[]
  const assets=manager((url,{signal})=>{calls.push(url);if(calls.length===1){oldSignal=signal;return new Promise(resolve=>{resolveOld=resolve})}return Promise.resolve(response())},changes)
  const old=assets.start({kind:'stage',key:screen,version:oldBatch},[hash]);await assets.start(next,[hash])
  assert.equal(oldSignal.aborted,true);assert.equal(calls[1],assetURL(next,hash));const count=changes.length
  resolveOld(response());await old;assert.equal(changes.length,count);assert.equal(changes.at(-1).urls[hash],'blob:ok')
 }
})
test('version change while decoding revokes the obsolete object URL',async()=>{
 let finish;const changes=[],revoked=[];let count=0
 const assets=manager(async()=>response(),changes,{createURL:()=>`blob:${++count}`,revokeURL:url=>revoked.push(url),decode:url=>url==='blob:1'?new Promise(r=>{finish=r}):Promise.resolve()})
 const old=assets.start(scope,[hash]);while(!finish)await new Promise(r=>setImmediate(r));await assets.start({...scope,version:'c'.repeat(32)},[hash]);finish();await old
 assert.deepEqual(revoked,['blob:1']);assert.equal(changes.at(-1).urls[hash],'blob:2')
})
test('PNG and JPEG dimensions are checked before decoding with a shared pixel budget',async()=>{
 const jpeg=Uint8Array.from([255,216,255,224,0,4,0,0,255,192,0,11,8,0,2,0,3,1,1,17,0,255,217])
 const images=[png(4000,4000,1),png(4000,4000,2),png(1,1,3),png(4001,4000,4),jpeg]
 const hashes=images.map(image=>createHash('sha256').update(image).digest('hex')), decoded=[]
 const changes=[],assets=manager(async url=>{const index=hashes.findIndex(h=>url.includes(h));return response(images[index],index===4?'image/jpeg':'image/png')},changes,{createURL:()=>`blob:${decoded.length}`,decode:async url=>{decoded.push(url)}})
 await assets.start(scope,hashes)
 assert.equal(decoded.length,2);assert.equal(Object.keys(changes.at(-1).urls).length,2);assert.equal(changes.at(-1).missing,true)
 const jpegChanges=[];await manager(async()=>response(jpeg,'image/jpeg'),jpegChanges).start(scope,[hashes[4]])
 assert.equal(jpegChanges.at(-1).missing,false)
 for(const malformed of [png(0,1),png(16000001,1),Uint8Array.from([255,216,255,192,0,7,8,0,1,0,1]),Uint8Array.from([137,80,78,71,13,10,26,10])]){
  const invalidHash=createHash('sha256').update(malformed).digest('hex'), result=[]
  await manager(async()=>response(malformed,malformed[0]===255?'image/jpeg':'image/png'),result,{decode:()=>{throw Error('must not decode')}}).start(scope,[invalidHash])
  assert.equal(result.at(-1).missing,true);assert.deepEqual(result.at(-1).urls,{})
 }
})
test('fetch and body deadlines abort stalled images and allow later images to load',async()=>{
 const other=png(1,1,1),otherHash=createHash('sha256').update(other).digest('hex')
 for(const stallBody of [false,true]){
  let signal, canceled=false;const changes=[]
  const assets=manager((url,options)=>{
   if(url.includes(otherHash))return Promise.resolve(response(other))
   signal=options.signal
   if(!stallBody)return new Promise(()=>{})
   return Promise.resolve(new Response(new ReadableStream({start(controller){controller.enqueue(bytes)},cancel(){canceled=true}}),{headers:{'content-type':'image/png'}}))
  },changes,{timeoutMs:20})
  await assets.start(scope,[hash,otherHash])
  assert.equal(signal.aborted,true);assert.equal(changes.at(-1).urls[otherHash],'blob:ok');assert.equal(changes.at(-1).missing,true)
  if(stallBody)assert.equal(canceled,true)
 }
})
test('changing versions aborts a stalled body and revokes a stalled decode URL',async()=>{
 let decoding=false,revoked=[],signal;const changes=[]
 const assets=manager((url,options)=>{signal=options.signal;return Promise.resolve(response())},changes,{timeoutMs:1000,revokeURL:url=>revoked.push(url),decode:()=>{decoding=true;return new Promise(()=>{})}})
 const pending=assets.start(scope,[hash]);while(!decoding)await new Promise(r=>setImmediate(r))
 await assets.start({...scope,version:'c'.repeat(32)},[]);await pending
 assert.equal(signal.aborted,true);assert.deepEqual(revoked,['blob:ok']);assert.deepEqual(changes.at(-1).urls,{})
})

test('reuse verified images only within the same scope, revoke removed entries exactly once',async()=>{
 let requests=0,decoded=0
 const revoked=[],changes=[]
 const second=png(2,2),other=digest(second).toString('hex')
 const assets=manager(async path=>{requests++;return response(path.includes(other)?second:bytes)},changes,{
  createURL:()=> 'blob:'+ ++decoded,revokeURL:url=>revoked.push(url)
 })
 await assets.start(scope,[hash])
 await assets.start(scope,[hash,other,hash])
 assert.equal(requests,2)
 assert.equal(changes.at(-1).urls[hash],'blob:1')
 assert.equal(changes.at(-1).urls[other],'blob:2')
 await assets.start(scope,[other])
 assert.deepEqual(revoked,['blob:1'])
 await assets.start({...scope,version:'c'.repeat(32)},[other])
 assert.equal(requests,3)
 assert.equal(changes.at(-1).urls[other],'blob:3')
 assets.clear();assets.clear()
 assert.deepEqual(revoked,['blob:1','blob:2','blob:3'])
})

test('unavailable integrity capability avoids downloading unauthorized-to-render images',async()=>{
 const original=Object.getOwnPropertyDescriptor(globalThis,'crypto')
 const notifications=[]
 let calls=0,created=0
 Object.defineProperty(globalThis,'crypto',{configurable:true,value:{}})
 try{
  const assets=createImageAssets((urls,missing,reason)=>notifications.push({urls,missing,reason}),{
   fetcher:async()=>{calls++;return response()},
   createURL:()=>{created++;return 'blob:never'},
  })
  await assets.start(scope,[])
  assert.deepEqual(notifications.at(-1),{urls:{},missing:false,reason:undefined})
  await assets.start(scope,[hash])
  assert.equal(calls,0)
  assert.equal(created,0)
  assert.deepEqual(notifications.at(-1),{urls:{},missing:true,reason:'digest-unavailable'})
  assets.clear()
 }finally{
  if(original)Object.defineProperty(globalThis,'crypto',original)
  else delete globalThis.crypto
 }
})
