import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,nextTick} from 'vue'
import {createRuntimeStreamClient} from '../src/features/runtime/runtimeStreamClient'

// B03/B04 前端回归：实时推送恢复后取消挂起轮询；非法帧原子作废并标记旧值失效。
// 前半部分直接驱动纯客户端状态机，后半部分用 esbuild 打包真实 Runtime.vue。
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const built=await build({entryPoints:[resolve(root,'src/features/runtime/Runtime.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'runtime-invalid-test',setup(b){
 b.onResolve({filter:/^\.\/RuntimeScene\.vue$/},()=>({path:'scene',namespace:'runtime-invalid-test'}))
 b.onLoad({filter:/.*/,namespace:'runtime-invalid-test'},()=>({contents:`import {h} from 'vue';export default {props:['scene','samples'],render(){return h('div',{id:'runtime-samples'},JSON.stringify(this.samples))}}`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const source=await readFile(args.path,'utf8'),descriptor=parse(source,{filename:args.path}).descriptor;return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=built.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Runtime}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)

class Node {constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.value='';this.listeners={};this.tagName=type.toUpperCase()}addEventListener(name,fn){(this.listeners[name]??=[]).push(fn)}removeEventListener(){}}
const renderer=createRenderer({
 createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},
 setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},
 insert(n,parent,anchor){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=parent;const i=anchor?parent.children.indexOf(anchor):-1;if(i<0)parent.children.push(n);else parent.children.splice(i,0,n)},
 remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,key,_old,value){n.props[key]=value},
})
const settle=async()=>{for(let i=0;i<15;i++){await Promise.resolve();await nextTick()}}
const nodes=n=>[n,...n.children.flatMap(nodes)]
const rendered=host=>nodes(host).map(n=>n.text).join(' ')
const samples=host=>nodes(host).find(n=>n.props.id==='runtime-samples')?.text

// ---------------------------------------------------------------------------
// 纯客户端：页面回调（校验）抛错时必须原子作废整帧，不得推进序号/水位/状态。
// ---------------------------------------------------------------------------
const HEX='a'.repeat(32)
const pointID='p'.repeat(32)
const sample=value=>({pointId:pointID,value,quality:'good',receivedTime:'2026-12-10T00:00:00Z'})

function clientHarness(onSamples){
 let now=1000000,key=0
 const jobs=new Map(),sockets=[],states=[],invalid=[],applied=[]
 class Socket {
  static OPEN=1;static CONNECTING=0;static CLOSED=3
  constructor(){this.readyState=0;this.sent=[];this.closeCalls=[];sockets.push(this)}
  send(raw){this.sent.push(JSON.parse(raw))}
  close(code=1000){this.readyState=3;this.closeCalls.push(code)}
  open(){this.readyState=1;this.onopen?.()}
  message(data){this.onmessage?.({data:JSON.stringify(data)})}
 }
 const client=createRuntimeStreamClient({
  slug:'demo',location:{protocol:'http:',host:'localhost'},WebSocket:Socket,
  setTimeout:(fn,ms)=>{const id=++key;jobs.set(id,{fn,due:now+Math.max(0,ms)});return id},
  clearTimeout:id=>{jobs.delete(id)},
  now:()=>now,
  backoff:[1000,2000,5000],pingMs:1000,resyncMs:2000,staleMs:10000,snapshotMs:3000,watchdogMs:500,degradeAfter:3,
  onState:(state,detail)=>states.push({state,...detail}),
  onSamples:(items,meta)=>{applied.push(meta);onSamples?.(items,meta)},
  onInvalid:reason=>invalid.push(reason),
 })
 const advance=ms=>{const end=now+ms;for(let guard=0;guard<500;guard++){let first;for(const [id,job] of jobs)if(job.due<=end&&(!first||job.due<first.job.due))first={id,job};if(!first)break;now=first.job.due;jobs.delete(first.id);first.job.fn()}now=end}
 return {client,sockets,states,invalid,applied,advance}
}

test('非法快照的页面校验失败不提交序号/状态并退避重连，合法快照后恢复 live',()=>{
 let snapshots=0
 const h=clientHarness((_items,meta)=>{if(meta.kind==='snapshot'&&++snapshots===1)throw Error('页面校验失败')})
 h.client.start(HEX)
 h.sockets[0].open()
 h.sockets[0].message({op:'snapshot',samples:[sample(88)],streamId:'s1',seq:1,watermark:10,version:HEX})
 assert.equal(h.client.getSeq(),0,'校验失败不得推进 seq')
 assert.equal(h.client.getWatermark(),0,'校验失败不得推进 watermark')
 assert.notEqual(h.client.getState(),'live','校验失败不得进入 live')
 assert.equal(h.client.getState(),'retrying','校验失败必须进入重连流程')
 assert.deepEqual(h.invalid,['实时数据校验失败'])
 assert.equal(h.sockets[0].closeCalls.length,1,'失败连接必须关闭')
 h.advance(1000)
 assert.equal(h.sockets.length,2,'退避后必须重连')
 h.sockets[1].open()
 h.sockets[1].message({op:'snapshot',samples:[sample(42)],streamId:'s2',seq:7,watermark:20,version:HEX})
 assert.equal(h.client.getState(),'live','合法快照必须恢复 live')
 assert.deepEqual([h.client.getSeq(),h.client.getWatermark()],[7,20])
 assert.deepEqual(h.applied.map(meta=>meta.kind),['snapshot','snapshot'])
})

test('非法增量的页面校验失败不推进序号/水位且不进入 live，恢复后序号正确',()=>{
 const h=clientHarness((_items,meta)=>{if(meta.kind==='delta')throw Error('页面校验失败')})
 h.client.start(HEX)
 const first=h.sockets[0]
 first.open()
 first.message({op:'snapshot',samples:[sample(1)],streamId:'s1',seq:1,watermark:10,version:HEX})
 assert.equal(h.client.getState(),'live')
 first.message({op:'delta',samples:[sample(2)],seq:2,watermark:20})
 assert.equal(h.client.getSeq(),1,'失败增量不得推进 seq')
 assert.equal(h.client.getWatermark(),10,'失败增量不得推进 watermark')
 assert.equal(h.client.getState(),'retrying')
 assert.deepEqual(h.invalid,['实时数据校验失败'])
 assert.equal(first.closeCalls.length,1,'失败连接必须关闭')
 h.advance(1000)
 assert.equal(h.sockets.length,2,'退避后必须重连')
 h.sockets[1].open()
 h.sockets[1].message({op:'snapshot',samples:[sample(5)],streamId:'s9',seq:3,watermark:30,version:HEX})
 assert.equal(h.client.getState(),'live')
 assert.deepEqual([h.client.getSeq(),h.client.getWatermark()],[3,30],'恢复快照必须提交序号/水位')
})

// ---------------------------------------------------------------------------
// 页面级：真实 Runtime.vue + 假时钟/假 WebSocket/假 fetch。
// ---------------------------------------------------------------------------
function pageHarness(){
 const originals={fetch:globalThis.fetch,location:globalThis.location,window:globalThis.window,document:globalThis.document,setTimeout:globalThis.setTimeout,clearTimeout:globalThis.clearTimeout,WebSocket:globalThis.WebSocket,now:Date.now}
 let now=1000000,key=0
 const jobs=new Map(),sockets=[]
 const pendingValues=[]
 const viewPoint='c'.repeat(32)
 const state={valuesCalls:0,deferValues:false,pendingValues,pollValue:99,sceneCalls:0}
 const schedule=(fn,ms)=>{const id=++key;jobs.set(id,{fn,due:now+Math.max(0,ms)});return id}
 const unschedule=id=>{jobs.delete(id)}
 const advance=ms=>{const end=now+ms;for(let guard=0;guard<500;guard++){let first;for(const [id,job] of jobs)if(job.due<=end&&(!first||job.due<first.job.due))first={id,job};if(!first)break;now=first.job.due;jobs.delete(first.id);first.job.fn()}now=end}
 const win=new EventTarget(),doc=new EventTarget()
 doc.visibilityState='visible'
 globalThis.window=win;globalThis.document=doc
 globalThis.location={pathname:'/view/demo',search:'',hash:'',protocol:'http:',host:'localhost'}
 globalThis.setTimeout=schedule;globalThis.clearTimeout=unschedule;Date.now=()=>now
 class Socket {
  static OPEN=1;static CONNECTING=0;static CLOSED=3
  constructor(url){this.url=url;this.readyState=0;this.sent=[];this.closeCalls=[];sockets.push(this)}
  send(raw){this.sent.push(JSON.parse(raw))}
  close(code=1000){this.readyState=3;this.closeCalls.push(code)}
  open(){this.readyState=1;this.onopen?.()}
  message(data){this.onmessage?.({data:JSON.stringify(data)})}
  serverClose(code=1006){this.readyState=3;this.onclose?.({code})}
 }
 globalThis.WebSocket=Socket
 const viewSample=value=>({pointId:viewPoint,value,quality:'good',receivedTime:'2026-12-10T00:00:00Z'})
 const response=(data,status=200,headers={})=>({ok:status>=200&&status<300,status,headers:{get:key=>headers[key]??null},json:async()=>data})
 globalThis.fetch=async(url,options)=>{
  if(String(url)==='/api/v1/auth/me')return response({data:{initialized:true,authenticated:true}})
  if(String(url)==='/api/v1/settings')return response({data:{system:{settings:{timezone:'Asia/Shanghai'}}}})
  if(String(url)==='/api/v1/runtime/demo/scene'){state.sceneCalls++;return response({data:{canvas:{width:1,height:1},objects:[{bindings:[{pointIds:[viewPoint]}]}]}},200,{'X-Scene-Version':'a'.repeat(32),'X-System-Timezone':'Asia/Shanghai'})}
  if(String(url).startsWith('/api/v1/runtime/demo/values?')){
   state.valuesCalls++
   if(state.deferValues)return new Promise(resolve=>pendingValues.push({resolve,signal:options?.signal}))
   const version=new URL(String(url),'http://localhost').searchParams.get('version')
   return response({data:{versionId:version,items:[viewSample(state.pollValue)]}})
  }
  throw Error('unexpected fetch '+url)
 }
 const restore=()=>{Object.assign(globalThis,{fetch:originals.fetch,location:originals.location,window:originals.window,document:originals.document,setTimeout:originals.setTimeout,clearTimeout:originals.clearTimeout,WebSocket:originals.WebSocket});Date.now=originals.now}
 // 放行所有被延迟的轮询响应，模拟忽略 Abort 的迟到成功响应。
 const finishValues=value=>{const queued=pendingValues.splice(0);for(const item of queued)item.resolve(response({data:{versionId:'a'.repeat(32),items:[viewSample(value)]}}))}
 return {state,sockets,pendingValues,advance,restore,finishValues,viewPoint,viewSample,pending:()=>jobs.size}
}

async function mountRuntime(){
 const host=new Node('root'),app=renderer.createApp(Runtime)
 app.mount(host)
 await settle()
 return {host,app}
}

test('B03：实时推送恢复后取消挂起轮询，晚到的 HTTP 结果不得覆盖快照',async()=>{
 const h=pageHarness()
 const {host,app}=await mountRuntime()
 try{
  const first=h.sockets[0]
  first.open()
  first.message({op:'snapshot',samples:[h.viewSample(88)],streamId:'s1',seq:1,watermark:10,version:'a'.repeat(32)})
  await settle()
  assert.match(samples(host),/"value":88/)
  assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live')
  // 断流：页面标记失效并启动 3 秒有界轮询兜底
  first.serverClose(1006)
  await settle()
  h.state.deferValues=true
  h.advance(1000)
  await settle()
  h.advance(2000)
  await settle()
  assert.equal(h.state.pendingValues.length,1,'兜底轮询应处于挂起状态')
  const pending=h.state.pendingValues[0]
  // 实时推送先恢复：权威快照必须取消挂起轮询
  const second=h.sockets[1]
  second.open()
  second.message({op:'snapshot',samples:[h.viewSample(88)],streamId:'s2',seq:1,watermark:20,version:'a'.repeat(32)})
  await settle()
  assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live')
  assert.equal(pending.signal.aborted,true,'进入 live 后必须取消挂起的轮询请求')
  // 迟到但成功的 HTTP 响应不得覆盖实时快照，也不得产生错误提示
  h.finishValues(99)
  await settle()
  assert.match(samples(host),/"value":88/,'晚到的轮询结果不得覆盖实时推送快照')
  assert.doesNotMatch(samples(host),/99/)
  assert.doesNotMatch(rendered(host),/实时数据读取失败/)
  const calls=h.state.valuesCalls
  h.advance(3000)
  await settle()
  assert.equal(h.state.valuesCalls,calls,'live 期间不得重新启动 3 秒轮询')
 }finally{app.unmount();h.restore()}
})

test('B04：非法增量后旧值标记为 stale 且提示可见，合法快照恢复后重新 good',async()=>{
 const h=pageHarness()
 const {host,app}=await mountRuntime()
 try{
  const first=h.sockets[0]
  first.open()
  first.message({op:'snapshot',samples:[h.viewSample(88)],streamId:'s1',seq:1,watermark:10,version:'a'.repeat(32)})
  await settle()
  assert.match(samples(host),/"value":88/)
  assert.match(samples(host),/"quality":"good"/)
  // 重复 pointId 的增量帧：页面整帧校验失败
  first.message({op:'delta',samples:[h.viewSample(99),h.viewSample(99)],seq:2,watermark:20})
  await settle()
  assert.doesNotMatch(samples(host),/"value":88/,'非法帧后不得继续展示旧 good 值')
  assert.doesNotMatch(samples(host),/"quality":"good"/)
  assert.match(samples(host),/"quality":"stale"/,'旧值必须标记为 stale')
  assert.match(samples(host),/lastGoodTime/,'失效标记必须保留 lastGoodTime')
  assert.match(rendered(host),/重连中|陈旧|实时数据无效/,'失效提示必须可见')
  assert.ok(first.closeCalls.length>=1,'失败连接必须关闭')
  // 退避重连后的合法快照必须恢复展示
  h.advance(1000)
  await settle()
  assert.equal(h.sockets.length,2,'失败后必须重连')
  const second=h.sockets[1]
  second.open()
  second.message({op:'snapshot',samples:[h.viewSample(42)],streamId:'s2',seq:1,watermark:30,version:'a'.repeat(32)})
  await settle()
  assert.match(samples(host),/"value":42/)
  assert.match(samples(host),/"quality":"good"/)
  assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live')
  assert.doesNotMatch(rendered(host),/已标记为陈旧|实时数据无效/)
 }finally{app.unmount();h.restore()}
})

test('unrecognized and malformed control frames do not keep old good values live',()=>{
 const h=clientHarness()
 h.client.start(HEX)
 const ws=h.sockets[0]
 ws.open()
 ws.message({op:'snapshot',samples:[sample(42)],streamId:'active',seq:1,watermark:10,version:HEX})
 assert.equal(h.client.getState(),'live')
 h.advance(9500)
 ws.message({op:'future-metadata',diagnostic:'not a snapshot'})
 ws.message({op:'heartbeat',seq:'1',watermark:99})
 ws.message({op:'pong',seq:2,requestId:'runtime-1',watermark:200})
 h.advance(1100)
 assert.notEqual(h.client.getState(),'live','invalid control frames must not keep old readings live')
 assert.equal(h.client.getWatermark(),10)
 assert.match(h.invalid[0],/陈旧/)
 assert.equal(ws.closeCalls.length,1)
})

test('valid control frames retain liveness without changing the confirmed sample sequence',()=>{
 const h=clientHarness()
 h.client.start(HEX)
 const ws=h.sockets[0]
 ws.open()
 ws.message({op:'snapshot',samples:[sample(42)],streamId:'active',seq:1,watermark:10,version:HEX})
 h.advance(9000)
 ws.message({op:'heartbeat',seq:1,watermark:20,time:'2026-12-10T00:00:11Z'})
 h.advance(2000)
 assert.equal(h.client.getState(),'live')
 assert.deepEqual([h.client.getSeq(),h.client.getWatermark()],[1,20])
 h.advance(7000)
 ws.message({op:'pong',seq:1,requestId:'runtime-1',watermark:25})
 h.advance(2000)
 assert.equal(h.client.getState(),'live')
 assert.deepEqual([h.client.getSeq(),h.client.getWatermark()],[1,25])
 h.client.stop()
})

test.each([
 ['重复快照',{op:'snapshot',streamId:'s1',seq:1,watermark:20,version:HEX}],
 ['切换流的快照',{op:'snapshot',streamId:'other',seq:2,watermark:20,version:HEX}],
 ['时标类型错误',{op:'snapshot',streamId:'s1',seq:2,watermark:'20',version:HEX}],
 ['版本类型错误',{op:'snapshot',streamId:'s1',seq:2,watermark:20,version:42}],
 ['增量流标识类型错误',{op:'delta',streamId:42,seq:2,watermark:20}],
 ['增量时标不合法',{op:'delta',seq:2,watermark:-1}],
 ['增量版本不符',{op:'delta',seq:2,watermark:20,version:'b'.repeat(32)}],
])('%s 不推进实时画面，重连后重新建立快照', (_label,frame)=>{
 const h=clientHarness()
 h.client.start(HEX)
 const first=h.sockets[0]
 first.open()
 first.message({op:'snapshot',samples:[sample(42)],streamId:'s1',seq:1,watermark:10,version:HEX})
 first.message({...frame,samples:[sample(99)]})
 assert.equal(h.applied.length,1)
 assert.deepEqual([h.client.getSeq(),h.client.getWatermark()],[1,10])
 assert.equal(h.client.getState(),'retrying')
 assert.equal(h.invalid.length,1)
 h.advance(1000)
 const second=h.sockets[1]
 second.open()
 second.message({op:'snapshot',samples:[sample(55)],streamId:'s2',seq:1,watermark:30,version:HEX})
 assert.equal(h.client.getState(),'live')
 assert.deepEqual([h.applied.length,h.client.getSeq(),h.client.getWatermark()],[2,1,30])
})

// Omission remains compatible; a later authoritative snapshot may bridge a
// gap on the same socket, but cannot regress or switch its stream identity.
test('legacy omissions and a forward resync snapshot remain compatible',()=>{
 const h=clientHarness()
 h.client.start(HEX)
 const ws=h.sockets[0]
 ws.open()
 ws.message({op:'snapshot',samples:[sample(42)],streamId:'s1',seq:1})
 ws.message({op:'delta',seq:2,samples:[sample(55)]})
 ws.message({op:'snapshot',samples:[sample(60)],streamId:'s1',seq:5,version:HEX,watermark:0})
 assert.deepEqual(h.applied.map(frame=>frame.seq),[1,2,5])
 assert.equal(h.client.getState(),'live')
 assert.equal(h.invalid.length,0)
})
