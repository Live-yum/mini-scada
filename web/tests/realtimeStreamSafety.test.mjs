import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,nextTick} from 'vue'
import {
  createRuntimeStreamClient, runtimeStreamURL,
  RUNTIME_STREAM_BACKOFF_MS, RUNTIME_STREAM_PING_MS, RUNTIME_STREAM_RESYNC_MS,
  RUNTIME_STREAM_STALE_MS, RUNTIME_STREAM_SNAPSHOT_MS, RUNTIME_STREAM_WATCHDOG_MS, RUNTIME_STREAM_DEGRADE_AFTER,
} from '../src/features/runtime/runtimeStreamClient'

// Mount the real App with controlled transport and time, without adding a DOM
// dependency. In particular the mock deliberately allows late socket frames.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const stubs={
  'test-api':`export function request(...args){return globalThis.__streamRequest(...args)};export function setCsrf(){}`,
  pagination:`import {h} from 'vue';export const ElPagination={props:['currentPage','disabled'],render(){return h('div',[-1,1].map(delta=>h('button',{disabled:this.disabled,onClick:()=>this.$attrs['onUpdate:currentPage'](this.currentPage+delta)},delta<0?'上一页':'下一页')))}}`,
}
const built=await build({entryPoints:[resolve(root,'src/features/realtime/pages/RealtimeView.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'stream-test',setup(b){
 b.onResolve({filter:/^element-plus\/es\/components\/pagination\/index$/},()=>({path:'pagination',namespace:'stub'}))
 b.onResolve({filter:/^(?:\.\.\/){3}shared\/api\/client$/},()=>({path:'test-api',namespace:'stub'}))
 b.onLoad({filter:/.*/,namespace:'stub'},args=>({contents:stubs[args.path],loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const source=await readFile(args.path,'utf8'),d=parse(source,{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts'}})
}},elementPlusStub]})
const code=built.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:App}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)

class Node {get options(){return this.children.filter(n=>n.type==='option')}constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.style={};this.listeners={};this.tagName=type.toUpperCase()}addEventListener(name,fn){(this.listeners[name]??=[]).push(fn)}removeEventListener(){}}
const renderer=createRenderer({
 createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},
 setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},
 insert(n,parent,anchor){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=parent;const i=anchor?parent.children.indexOf(anchor):-1;if(i<0)parent.children.push(n);else parent.children.splice(i,0,n)},
 remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,key,_old,value){n.props[key]=value},
})
const settle=async()=>{for(let i=0;i<15;i++){await Promise.resolve();await nextTick()}}
function content(n){return [n.text,...n.children.map(content)].join(' ')}

test('retired or timed-out streams cannot restore stale good values',async()=>{
 const original={setTimeout:globalThis.setTimeout,clearTimeout:globalThis.clearTimeout,setInterval:globalThis.setInterval,clearInterval:globalThis.clearInterval,now:Date.now,WebSocket:globalThis.WebSocket,location:globalThis.location,request:globalThis.__streamRequest}
 let now=1000000,next=0;const jobs=new Map(),sockets=[]
 const add=(fn,delay,interval)=>{const id=++next;jobs.set(id,{fn,due:now+delay,interval});return id}
 globalThis.setTimeout=(fn,delay)=>add(fn,delay,0);globalThis.setInterval=(fn,delay)=>add(fn,delay,delay)
 globalThis.clearTimeout=globalThis.clearInterval=id=>jobs.delete(id);Date.now=()=>now
 globalThis.location={protocol:'http:',host:'localhost'}
 class Socket {static CONNECTING=0;static OPEN=1;static CLOSED=3;constructor(){this.readyState=0;this.sent=[];sockets.push(this)}send(x){this.sent.push(JSON.parse(x))}close(){this.readyState=3}open(){this.readyState=1;this.onopen?.()}message(data){this.onmessage?.({data:JSON.stringify(data)})}}
 globalThis.WebSocket=Socket
 const sample=value=>({pointId:'point',value,quality:'good',receivedTime:'2026-12-06T00:00:00Z'})
 let deferLatest=false,resolveLatest
 globalThis.__streamRequest=async(path)=>{
  if(path==='/auth/me')return{initialized:true,authenticated:true,username:'test'}
  if(path==='/auth/csrf')return{csrfToken:'test'}
  if(path==='/overview')return{}
  if(path.startsWith('/connections?'))return{items:[],total:0}
  if(path.startsWith('/points?'))return{items:[{id:'point',code:'p',name:'point',connectionId:'c',type:'float64',unit:'',enabled:true,version:1}],total:1}
  if(path==='/values/latest'){if(deferLatest)return new Promise(resolve=>{resolveLatest=resolve});return{items:[sample(42)]}}
  throw Error(`unexpected request ${path}`)
 }
 const host=new Node('root'),app=renderer.createApp(App)
 app.component('router-link',{render(){return null}})
 async function advance(ms){const end=now+ms;while(true){let first;for(const [id,job] of jobs){if(job.due<=end&&(!first||job.due<first.job.due))first={id,job}}if(!first)break;now=first.job.due;if(first.job.interval)first.job.due+=first.job.interval;else jobs.delete(first.id);first.job.fn();await settle()}now=end;await settle()}
 try{
  app.mount(host);await settle();assert.equal(sockets.length,1)
  const first=sockets[0];first.open();first.message({op:'snapshot',seq:1,streamId:'s1',requestId:'console',samples:[sample(42)]});await settle();assert.match(content(host),/正常/)
  deferLatest=true;first.message({op:'delta',seq:3,streamId:'s1',samples:[sample(44)]});await settle();assert.match(content(host),/过期/);assert.doesNotMatch(content(host),/正常/)
  first.message({op:'delta',seq:2,streamId:'s1',samples:[sample(99)]});await settle();assert.match(content(host),/过期/);assert.doesNotMatch(content(host),/99/)
  await advance(3000);assert.equal(sockets.length,2);const second=sockets[1];second.open();second.message({op:'snapshot',seq:1,streamId:'s2',requestId:'console',samples:[sample(88)]});await settle();assert.match(content(host),/88/);assert.match(content(host),/正常/)
  resolveLatest({items:[sample(42)]});await settle();assert.match(content(host),/88/);assert.doesNotMatch(content(host),/42/)
  second.message({op:'snapshot',seq:1,streamId:'s2',requestId:'console',samples:[sample(1)]});await settle();assert.match(content(host),/过期/);assert.doesNotMatch(content(host),/正常/)
  await advance(3000);const third=sockets[2];third.open();third.message({op:'snapshot',seq:1,streamId:'s3',requestId:'console',samples:[sample(77)]});await settle();assert.match(content(host),/正常/)
  await advance(12000);assert.match(content(host),/过期/);third.message({op:'delta',seq:2,streamId:'s3',samples:[sample(55)]});await settle();assert.doesNotMatch(content(host),/55/)
  app.unmount();const count=sockets.length;await advance(30000);assert.equal(sockets.length,count,'unmounted app must not reconnect')
 }finally{
  try{app.unmount()}catch{};Object.assign(globalThis,{setTimeout:original.setTimeout,clearTimeout:original.clearTimeout,setInterval:original.setInterval,clearInterval:original.clearInterval,WebSocket:original.WebSocket,location:original.location,__streamRequest:original.request});Date.now=original.now
 }
})

test('point search requests the full list, resets pagination, and subscribes to returned points',async()=>{
 const old={WebSocket:globalThis.WebSocket,location:globalThis.location,request:globalThis.__streamRequest}
 const calls=[],sockets=[],host=new Node('root')
 globalThis.location={protocol:'http:',host:'localhost'}
 class Socket{static OPEN=1;constructor(){this.readyState=0;this.sent=[];sockets.push(this)}send(data){this.sent.push(JSON.parse(data))}close(){this.readyState=3}open(){this.readyState=1;this.onopen?.()}}
 globalThis.WebSocket=Socket
 const point=(id,code)=>({id,code,name:`测点 ${code}`,connectionId:'c',type:'float64',unit:'',enabled:true,version:1})
 globalThis.__streamRequest=async(path,_method,body,signal)=>{
  calls.push({path,body})
  if(path==='/auth/me')return{initialized:true,authenticated:true,username:'test'}
  if(path==='/auth/csrf')return{csrfToken:'test'}
  if(path==='/overview')return{}
  if(path.startsWith('/connections?'))return{items:[],total:0}
  if(path.startsWith('/points?')){const q=new URL(path,'http://localhost').searchParams;return q.get('q')?{items:[point('matched','B')],total:1}:{items:[point(q.get('page')==='2'?'second':'first',q.get('page')==='2'?'B':'A')],total:21}}
  if(path==='/values/latest')return{items:body.pointIds.map(pointId=>({pointId,value:1,quality:'good',receivedTime:'2026-12-06T00:00:00Z'}))}
  throw Error(`unexpected ${path}`)
 }
 const app=renderer.createApp(App);app.component('router-link',{render(){return null}})
 const nodes=n=>[n,...n.children.flatMap(nodes)]
 try{
  app.mount(host);await settle()
  const next=nodes(host).find(n=>n.type==='button'&&content(n).trim()==='下一页')
  assert.ok(next);await next.props.onClick();await settle()
  assert.match(calls.filter(c=>c.path.startsWith('/points?')).at(-1).path,/page=2/)
  const input=nodes(host).find(n=>n.type==='input'&&n.props['aria-label']==='搜索测点代码、名称或别名')
  assert.ok(input);input.value='泵%_';for(const fn of input.listeners.input)fn({target:input});await settle()
  const form=nodes(host).find(n=>n.type==='form'&&n.children.includes(input));assert.ok(form)
  await form.props.onSubmit({preventDefault(){}});await settle()
  const query=new URL(calls.filter(c=>c.path.startsWith('/points?')).at(-1).path,'http://localhost').searchParams
  assert.equal(query.get('page'),'1');assert.equal(query.get('q'),'泵%_')
  assert.match(content(host),/测点 B/);assert.doesNotMatch(content(host),/测点 A/)
  assert.deepEqual(calls.filter(c=>c.path==='/values/latest').at(-1).body.pointIds,['matched'])
  sockets.at(-1).open();assert.deepEqual(sockets.at(-1).sent[0].pointIds,['matched'])
  const before=calls.length;input.value='泵'.repeat(41);for(const fn of input.listeners.input)fn({target:input});await settle()
  await form.props.onSubmit({preventDefault(){}});await settle();assert.equal(calls.length,before);assert.match(content(host),/搜索条件不能超过 120 字节/)
 }finally{app.unmount();globalThis.WebSocket=old.WebSocket;globalThis.location=old.location;globalThis.__streamRequest=old.request}
})

test('page failures and late page responses never expose or subscribe to the wrong points',async()=>{
 const old={WebSocket:globalThis.WebSocket,location:globalThis.location,request:globalThis.__streamRequest}
 const sockets=[],pending=[],host=new Node('root')
 globalThis.location={protocol:'http:',host:'localhost'}
 class Socket{static OPEN=1;constructor(){this.readyState=0;this.sent=[];sockets.push(this)}send(data){this.sent.push(JSON.parse(data))}close(){this.readyState=3}open(){this.readyState=1;this.onopen?.()}}
 globalThis.WebSocket=Socket
 const point=(id,name)=>({id,code:id,name,connectionId:'c',type:'float64',unit:'',enabled:true,version:1})
 globalThis.__streamRequest=async(path,_method,body,signal)=>{
  if(path==='/auth/me')return{initialized:true,authenticated:true,username:'test'}
  if(path==='/auth/csrf')return{csrfToken:'test'}
  if(path==='/overview')return{}
  if(path.startsWith('/connections?'))return{items:[],total:0}
  if(path.startsWith('/points?')){const q=new URL(path,'http://localhost').searchParams;if(q.get('q'))return{items:[point('matched','匹配')],total:1};if(q.get('page')==='2')return new Promise((resolve,reject)=>pending.push({resolve,reject,signal}));return{items:[point('first','第一页')],total:21}}
  if(path==='/values/latest')return{items:body.pointIds.map(pointId=>({pointId,value:1,quality:'good',receivedTime:'2026-12-06T00:00:00Z'}))}
  throw Error(`unexpected ${path}`)
 }
 const app=renderer.createApp(App);app.component('router-link',{render(){return null}})
 const nodes=n=>[n,...n.children.flatMap(nodes)]
 const button=label=>nodes(host).find(n=>n.type==='button'&&content(n).trim()===label)
 try{
  app.mount(host);await settle();assert.match(content(host),/第一页/)
  const firstSocket=sockets.at(-1);firstSocket.open()
  const failing=button('下一页').props.onClick();await settle()
  assert.equal(firstSocket.readyState,3);assert.doesNotMatch(content(host),/第一页/);assert.match(content(host),/正在读取/)
  pending.shift().reject(Error('分页失败'));await failing;await settle()
  assert.doesNotMatch(content(host),/第一页/);assert.match(content(host),/读取失败/);assert.match(content(host),/分页失败/);assert.match(content(host),/离线/)
  assert.equal(sockets.length,1,'failed target page must not resubscribe to previous points')
  await button('上一页').props.onClick();await settle();assert.match(content(host),/第一页/)
  const oldPage=button('下一页').props.onClick();await settle();assert.doesNotMatch(content(host),/第一页/)
  const input=nodes(host).find(n=>n.type==='input'&&n.props['aria-label']==='搜索测点代码、名称或别名')
  input.value='别名';for(const fn of input.listeners.input)fn({target:input});await settle()
  const form=nodes(host).find(n=>n.type==='form'&&n.children.includes(input))
  await form.props.onSubmit({preventDefault(){}});await settle();assert.match(content(host),/匹配/);assert.equal(pending[0].signal.aborted,true)
  const current=sockets.at(-1);current.open();assert.deepEqual(current.sent[0].pointIds,['matched'])
  const count=sockets.length;pending.shift().resolve({items:[point('late','旧分页结果')],total:21});await oldPage;await settle()
  assert.match(content(host),/匹配/);assert.doesNotMatch(content(host),/旧分页结果/);assert.equal(sockets.length,count)
 }finally{app.unmount();globalThis.WebSocket=old.WebSocket;globalThis.location=old.location;globalThis.__streamRequest=old.request}
})

test('empty point lists have no subscription and can recover after a failed refresh',async()=>{
 const old={WebSocket:globalThis.WebSocket,location:globalThis.location,request:globalThis.__streamRequest}
 const host=new Node('root');let fail=false,sockets=0
 globalThis.location={protocol:'http:',host:'localhost'}
 globalThis.WebSocket=class{constructor(){sockets++;throw Error('unexpected subscription')}}
 globalThis.__streamRequest=async(path)=>{
  if(path.startsWith('/points?')){if(fail)throw Error('测点服务不可用');return{items:[],total:0}}
  if(path.startsWith('/connections?'))return{items:[],total:0}
  if(path.startsWith('/devices?')||path.startsWith('/point-devices?'))return{items:[],total:0}
  throw Error(`unexpected ${path}`)
 }
 const app=renderer.createApp(App);app.component('router-link',{render(){return null}})
 const nodes=n=>[n,...n.children.flatMap(nodes)]
 const refresh=()=>nodes(host).find(n=>n.type==='button'&&content(n).trim()==='刷新'&&!n.props['aria-label'])
 try{
  app.mount(host);await settle();assert.match(content(host),/暂无测点/);assert.match(content(host),/暂无订阅/);assert.doesNotMatch(content(host),/连接中/)
  fail=true;await refresh().props.onClick();await settle();assert.match(content(host),/读取失败/);assert.match(content(host),/离线/);assert.doesNotMatch(content(host),/暂无订阅/)
  fail=false;await refresh().props.onClick();await settle();assert.match(content(host),/暂无测点/);assert.match(content(host),/暂无订阅/);assert.doesNotMatch(content(host),/离线/);assert.equal(sockets,0)
 }finally{app.unmount();globalThis.WebSocket=old.WebSocket;globalThis.location=old.location;globalThis.__streamRequest=old.request}
})

test('failed polling after a stream failure shows offline and recovers on a new snapshot',async()=>{
 const old={WebSocket:globalThis.WebSocket,location:globalThis.location,request:globalThis.__streamRequest}
 const host=new Node('root'),sockets=[];let failPoll=false
 globalThis.location={protocol:'http:',host:'localhost'}
 class Socket{static OPEN=1;constructor(){this.readyState=0;sockets.push(this)}send(){}close(){this.readyState=3}open(){this.readyState=1;this.onopen?.()}message(data){this.onmessage?.({data:JSON.stringify(data)})}}
 globalThis.WebSocket=Socket
 const sample={pointId:'p',value:42,quality:'good',receivedTime:'2026-12-06T00:00:00Z'}
 globalThis.__streamRequest=async(path)=>{
  if(path.startsWith('/points?'))return{items:[{id:'p',code:'P',name:'压力',connectionId:'c',type:'float64',unit:'',enabled:true,version:1}],total:1}
  if(path.startsWith('/connections?'))return{items:[],total:0}
  if(path==='/values/latest'){if(failPoll)throw Error('轮询不可用');return{items:[sample]}}
  throw Error(`unexpected ${path}`)
 }
 const app=renderer.createApp(App);app.component('router-link',{render(){return null}})
 const nodes=n=>[n,...n.children.flatMap(nodes)]
 try{
  app.mount(host);await settle();const first=sockets[0];first.open();first.message({op:'snapshot',seq:1,streamId:'first',requestId:'console',samples:[sample]});await settle()
  assert.match(content(host),/推送中/);assert.match(content(host),/正常/)
  failPoll=true;first.onerror();await settle();assert.match(content(host),/离线/);assert.match(content(host),/过期/);assert.doesNotMatch(content(host),/轮询回退|正常/)
  failPoll=false;const refresh=nodes(host).find(n=>n.type==='button'&&content(n).trim()==='刷新'&&!n.props['aria-label'])
  await refresh.props.onClick();await settle();const second=sockets.at(-1);assert.notEqual(second,first);second.open();second.message({op:'snapshot',seq:1,streamId:'second',requestId:'console',samples:[sample]});await settle()
  assert.match(content(host),/推送中/);assert.match(content(host),/正常/);assert.doesNotMatch(content(host),/离线/)
 }finally{app.unmount();globalThis.WebSocket=old.WebSocket;globalThis.location=old.location;globalThis.__streamRequest=old.request}
})

test('a timed-out page request fails visibly and releases the list controls',async()=>{
 const old={WebSocket:globalThis.WebSocket,location:globalThis.location,request:globalThis.__streamRequest,setTimeout:globalThis.setTimeout,clearTimeout:globalThis.clearTimeout}
 const deadlines=new Map(),host=new Node('root');let pageSignal
 globalThis.setTimeout=(fn,ms,...args)=>{if(ms!==10000)return old.setTimeout(fn,ms,...args);const id=Symbol();deadlines.set(id,()=>fn(...args));return id}
 globalThis.clearTimeout=id=>{if(!deadlines.delete(id))old.clearTimeout(id)}
 globalThis.location={protocol:'http:',host:'localhost'}
 class Socket{static OPEN=1;constructor(){this.readyState=0}close(){this.readyState=3}}
 globalThis.WebSocket=Socket
 globalThis.__streamRequest=async(path,_method,body,signal)=>{
  if(path==='/auth/me')return{initialized:true,authenticated:true,username:'test'}
  if(path==='/auth/csrf')return{csrfToken:'test'}
  if(path==='/overview')return{}
  if(path.startsWith('/connections?'))return{items:[],total:0}
  if(path.startsWith('/points?')){if(path.includes('page=2')){pageSignal=signal;return new Promise((_,reject)=>signal.addEventListener('abort',()=>reject(Error('aborted')),{once:true}))}return{items:[{id:'first',code:'A',name:'旧点',connectionId:'c',type:'float64',unit:'',enabled:true,version:1}],total:21}}
  if(path==='/values/latest')return{items:body.pointIds.map(pointId=>({pointId,value:1,quality:'good',receivedTime:'2026-12-06T00:00:00Z'}))}
  throw Error(`unexpected ${path}`)
 }
 const app=renderer.createApp(App);app.component('router-link',{render(){return null}})
 const nodes=n=>[n,...n.children.flatMap(nodes)]
 const button=label=>nodes(host).find(n=>n.type==='button'&&content(n).trim()===label)
 try{
  app.mount(host);await settle()
  const changing=button('下一页').props.onClick();await settle();assert.match(content(host),/正在读取/)
  assert.equal(deadlines.size,1);[...deadlines.values()][0]();await changing;await settle()
  assert.equal(pageSignal.aborted,true);assert.match(content(host),/刷新超时或已取消/);assert.match(content(host),/读取失败/)
  assert.doesNotMatch(content(host),/旧点/);assert.equal(button('上一页').props.disabled,false)
 }finally{app.unmount();globalThis.WebSocket=old.WebSocket;globalThis.location=old.location;globalThis.__streamRequest=old.request;globalThis.setTimeout=old.setTimeout;globalThis.clearTimeout=old.clearTimeout}
})


// ---------------------------------------------------------------------------
// D10 runtime stream client (pure module). The published-screen stream is a
// fixed binding set: no subscribe commands are possible; snapshot/delta carry
// seq/watermark, gaps force a full resync, and a revoked session must stop the
// client instead of polling as an authenticated user.
// ---------------------------------------------------------------------------

const hexVersion = 'a'.repeat(32)
const streamSample = (pointId, value) => ({pointId, value, quality: 'good', receivedTime: '2026-12-10T00:00:00Z'})

async function pollMicrotasks () {
  for (let i = 0; i < 8; i++) await Promise.resolve()
}

function fakeClock () {
  let now = 1000000, seq = 0
  const jobs = new Map()
  return {
    now: () => now,
    setTimeout: (fn, ms) => { const id = ++seq; jobs.set(id, {fn, due: now + Math.max(0, ms)}); return id },
    clearTimeout: id => { jobs.delete(id) },
    pending: () => [...jobs.values()].map(job => job.due - now).sort((a, b) => a - b),
    advance (ms) {
      const end = now + ms
      for (let guard = 0; guard < 1000; guard++) {
        let first
        for (const [id, job] of jobs) if (job.due <= end && (!first || job.due < first.job.due)) first = {id, job}
        if (!first) break
        now = first.job.due
        jobs.delete(first.id)
        first.job.fn()
      }
      now = end
      return jobs.size
    },
  }
}

function fakeSocketClass (sockets) {
  return class FakeSocket {
    static OPEN = 1
    static CONNECTING = 0
    static CLOSED = 3
    constructor (url) { this.url = url; this.readyState = 0; this.sent = []; this.closeCalls = []; sockets.push(this) }
    send (raw) { this.sent.push(JSON.parse(raw)) }
    close (code = 1000) { this.readyState = 3; this.closeCalls.push(code) }
    open () { this.readyState = 1; this.onopen?.() }
    message (data) { this.onmessage?.({data: typeof data === 'string' ? data : JSON.stringify(data)}) }
    closeEvent (code = 1006) { this.readyState = 3; this.onclose?.({code}) }
  }
}

function streamHarness (overrides = {}) {
  const clock = fakeClock(), sockets = [], events = {state: [], samples: [], invalid: [], version: [], unauthorized: []}
  const probes = []
  const ctor = overrides.ctor ?? fakeSocketClass(sockets)
  const timings = {backoff: [1000, 2000, 5000], pingMs: 1000, resyncMs: 2000, staleMs: 10000, snapshotMs: 3000, watchdogMs: 500}
  const client = createRuntimeStreamClient({
    slug: 'demo',
    location: {protocol: 'http:', host: 'localhost:8080'},
    WebSocket: ctor,
    setTimeout: clock.setTimeout,
    clearTimeout: clock.clearTimeout,
    now: clock.now,
    backoff: timings.backoff,
    pingMs: timings.pingMs,
    resyncMs: timings.resyncMs,
    staleMs: timings.staleMs,
    snapshotMs: timings.snapshotMs,
    watchdogMs: timings.watchdogMs,
    degradeAfter: 3,
    probe: async version => { probes.push(version); return overrides.probe ? overrides.probe(version) : {status: 200} },
    onState: (state, detail) => events.state.push({state, ...detail}),
    onSamples: (samples, meta) => events.samples.push({samples, ...meta}),
    onInvalid: reason => events.invalid.push(reason),
    onVersionChanged: detail => events.version.push(detail),
    onUnauthorized: detail => events.unauthorized.push(detail),
  })
  return {clock, client, sockets, events, probes, timings}
}

test('runtime stream URL is same-origin wss/ws and refuses invalid versions', () => {
  assert.equal(
    runtimeStreamURL({protocol: 'https:', host: 'scada.example'}, 'demo', hexVersion),
    'wss://scada.example/api/v1/runtime/demo/stream?version=' + hexVersion,
  )
  assert.match(runtimeStreamURL({protocol: 'http:', host: 'localhost:8080'}, 'demo', hexVersion), /^ws:\/\/localhost:8080\/api\/v1\/runtime\/demo\/stream\?version=/)
  assert.equal(runtimeStreamURL({protocol: 'http:', host: ''}, 'demo', hexVersion), '')
  assert.equal(runtimeStreamURL({protocol: 'http:', host: 'h'}, 'demo', 'stale'), '')
  assert.equal(runtimeStreamURL({protocol: 'http:', host: 'h'}, '../admin', hexVersion), '')
  assert.deepEqual([...RUNTIME_STREAM_BACKOFF_MS], [1000, 2000, 5000, 10000, 15000])
  assert.ok(RUNTIME_STREAM_STALE_MS > RUNTIME_STREAM_WATCHDOG_MS)
})

test('snapshot/delta sequence, heartbeat watermark, resync and stop', () => {
  const h = streamHarness()
  h.client.start(hexVersion)
  assert.equal(h.sockets.length, 1)
  assert.ok(h.sockets[0].url.endsWith('version=' + hexVersion))
  assert.equal(h.client.getState(), 'connecting')
  const ws = h.sockets[0]
  ws.open()
  ws.message({op: 'snapshot', samples: [streamSample('p1', 42)], streamId: 's1', seq: 1, watermark: 100, version: hexVersion})
  assert.equal(h.client.getState(), 'live')
  assert.deepEqual(h.events.samples.at(-1), {samples: [streamSample('p1', 42)], kind: 'snapshot', seq: 1, watermark: 100, streamId: 's1'})
  ws.message({op: 'heartbeat', seq: 1, watermark: 120, time: '2026-12-10T00:00:01Z'})
  assert.equal(h.client.getWatermark(), 120)
  ws.message({op: 'delta', samples: [streamSample('p1', 43)], seq: 2, watermark: 130})
  assert.equal(h.events.samples.at(-1).kind, 'delta')
  assert.deepEqual([h.client.getSeq(), h.client.getWatermark()], [2, 130])
  // A gap in seq must drop the delta state and force a fresh snapshot.
  ws.message({op: 'delta', samples: [streamSample('p1', 44)], seq: 4, watermark: 140})
  assert.equal(h.events.samples.at(-1).seq, 2, 'gap delta must not be applied')
  assert.equal(h.events.invalid.length, 1)
  assert.equal(ws.closeCalls.length, 1)
  assert.equal(h.client.getState(), 'retrying')
  // Backoff reconnect, then a new full snapshot from a new stream id.
  h.clock.advance(h.timings.backoff[0])
  assert.equal(h.sockets.length, 2)
  const second = h.sockets[1]
  second.open()
  second.message({op: 'snapshot', samples: [streamSample('p1', 50)], streamId: 's2', seq: 1, watermark: 150, version: hexVersion})
  assert.equal(h.client.getState(), 'live')
  // A periodic resync asks for a fresh authoritative snapshot without an HTTP
  // poll, so values that went unknown are reconciled instead of staying good.
  h.clock.advance(h.timings.resyncMs)
  second.message({op: 'heartbeat', seq: 1, watermark: 150, time: '2026-12-10T00:00:02Z'})
  assert.ok(second.sent.some(message => message.op === 'resync'))
  assert.ok(second.sent.some(message => message.op === 'ping'))
  second.message({op: 'snapshot', samples: [streamSample('p1', 60)], streamId: 's2', seq: 9, watermark: 160, version: hexVersion})
  assert.deepEqual([h.events.samples.at(-1).kind, h.events.samples.at(-1).seq], ['snapshot', 9])
  // stop() closes the socket and clears every timer: unmount must not reconnect.
  h.client.stop()
  assert.equal(second.closeCalls.length, 1)
  assert.equal(h.clock.pending().length, 0)
  h.clock.advance(120000)
  assert.equal(h.sockets.length, 2)
})

test('missing snapshot and slow consumer are marked stale and retried', () => {
  const h = streamHarness()
  h.client.start(hexVersion)
  h.sockets[0].open()
  // No snapshot within the snapshot deadline: stale, not silently "live".
  h.clock.advance(h.timings.snapshotMs)
  assert.equal(h.events.invalid.length, 1)
  assert.equal(h.client.getState(), 'retrying')
  assert.match(h.events.invalid[0], /超时|陈旧/)
  h.clock.advance(h.timings.backoff[0])
  assert.equal(h.sockets.length, 2)
  const live = h.sockets[1]
  live.open()
  live.message({op: 'snapshot', samples: [streamSample('p1', 42)], streamId: 's2', seq: 1, watermark: 1, version: hexVersion})
  assert.equal(h.client.getState(), 'live')
  // A live connection that stops sending anything (slow consumer / half-open)
  // must be retired before it can keep showing old good values as current.
  h.clock.advance(h.timings.staleMs + h.timings.watchdogMs * 2)
  assert.ok(h.events.invalid.length >= 2)
  assert.equal(live.closeCalls.length, 1)
  assert.notEqual(h.client.getState(), 'live')
})

test('retired socket frames are ignored after reconnect', async () => {
  const h = streamHarness()
  h.client.start(hexVersion)
  const first = h.sockets[0]
  first.open()
  first.message({op: 'snapshot', samples: [streamSample('p1', 1)], streamId: 's1', seq: 1, watermark: 1, version: hexVersion})
  first.closeEvent(1006)
  await pollMicrotasks()
  h.clock.advance(h.timings.backoff[0])
  const second = h.sockets[1]
  second.open()
  second.message({op: 'snapshot', samples: [streamSample('p1', 2)], streamId: 's2', seq: 1, watermark: 2, version: hexVersion})
  assert.equal(h.client.getState(), 'live')
  const applied = h.events.samples.length
  first.message({op: 'delta', samples: [streamSample('p1', 99)], seq: 2, watermark: 3})
  assert.equal(h.events.samples.length, applied, 'frames from a retired socket must never revive values')
})

test('revoked session and published-version change stop the stream', async () => {
  // Revocation: the server closes the socket; an HTTP probe reveals the 401.
  const revoked = streamHarness({probe: () => ({status: 401})})
  revoked.client.start(hexVersion)
  revoked.sockets[0].open()
  revoked.sockets[0].message({op: 'snapshot', samples: [], streamId: 's1', seq: 1, watermark: 0, version: hexVersion})
  revoked.sockets[0].closeEvent(1006)
  await pollMicrotasks()
  assert.equal(revoked.events.unauthorized.length, 1)
  assert.equal(revoked.client.getState(), 'unauthorized')
  assert.equal(revoked.clock.pending().length, 0, 'a revoked session must not reconnect')
  revoked.clock.advance(60000)
  assert.equal(revoked.sockets.length, 1)

  // Republish: close code 4001 and/or a version-changed frame must stop and
  // let the page reload the new scene instead of mixing versions.
  for (const trigger of ['close', 'frame']) {
    const h = streamHarness()
    h.client.start(hexVersion)
    const ws = h.sockets[0]
    ws.open()
    ws.message({op: 'snapshot', samples: [], streamId: 's1', seq: 1, watermark: 0, version: hexVersion})
    if (trigger === 'close') ws.closeEvent(4001)
    else { ws.message({op: 'version-changed', code: 'SCENE_CHANGED', version: hexVersion}); ws.closeEvent(4001) }
    await pollMicrotasks()
    assert.equal(h.events.version.length, 1, trigger)
    assert.equal(h.client.getState(), 'versionChanged', trigger)
    assert.equal(h.clock.pending().length, 0, trigger + ': version change must not reconnect the old version')
    h.clock.advance(60000)
    assert.equal(h.sockets.length, 1, trigger)
  }
})

test('WebSocket failure degrades to bounded polling and recovers', () => {
  let failures = 0
  const sockets = []
  const h = streamHarness({
    ctor: function FlakySocket (url) {
      if (failures < RUNTIME_STREAM_DEGRADE_AFTER) { failures++; throw Error('no websocket') }
      return new (fakeSocketClass(sockets))(url)
    },
  })
  h.client.start(hexVersion)
  assert.equal(h.client.getState(), 'retrying')
  h.clock.advance(h.timings.backoff[0])
  h.clock.advance(h.timings.backoff[1])
  assert.equal(h.client.getState(), 'degraded')
  assert.ok(h.events.state.some(entry => entry.state === 'degraded'))
  // Degraded still retries at a bounded interval; a working transport recovers.
  h.clock.advance(h.timings.backoff.at(-1))
  assert.equal(sockets.length, 1)
  sockets[0].open()
  sockets[0].message({op: 'snapshot', samples: [streamSample('p1', 1)], streamId: 's9', seq: 1, watermark: 1, version: hexVersion})
  assert.equal(h.client.getState(), 'live')
})
