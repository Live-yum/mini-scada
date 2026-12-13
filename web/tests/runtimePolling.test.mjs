import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse, compileScript} from '@vue/compiler-sfc'
import {createRenderer, nextTick} from 'vue'

// Exercise the real polling component with a fake transport and clock. The
// visual renderer is a stub so this test does not require a browser canvas.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const built=await build({entryPoints:[resolve(root,'src/features/runtime/Runtime.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'runtime-test',setup(b){
 b.onResolve({filter:/^\.\/RuntimeScene\.vue$/},()=>({path:'scene',namespace:'runtime-test'}))
 b.onLoad({filter:/.*/,namespace:'runtime-test'},()=>({contents:`import {h} from 'vue';export default {props:['scene','samples'],render(){return h('div',{id:'runtime-samples'},JSON.stringify(this.samples))}}`,loader:'js'}))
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
const settle=async()=>{for(let i=0;i<12;i++){await Promise.resolve();await nextTick()}}
function nodes(n){return [n,...n.children.flatMap(nodes)]}
function samples(host){return nodes(host).find(n=>n.props.id==='runtime-samples')?.text}
function rendered(host){return nodes(host).map(n=>n.text).join(' ')}
function response(data,status=200,headers={}) {return {ok:status>=200&&status<300,status,headers:{get:key=>headers[key]??null},json:async()=>data}}

function setup(secondStatus,fixtureOptions={}) {
 const originals={fetch:globalThis.fetch,location:globalThis.location,window:globalThis.window,document:globalThis.document,setTimeout:globalThis.setTimeout,clearTimeout:globalThis.clearTimeout}
 let seq=0,valuesCalls=0,finish,signal
 const timers=new Map()
 const pointID='b'.repeat(32),win=new EventTarget(),doc=new EventTarget()
 doc.visibilityState='visible';globalThis.window=win;globalThis.document=doc
 globalThis.location={pathname:'/view/demo'}
 globalThis.setTimeout=(fn,ms)=>{const id=++seq;timers.set(id,{fn,ms});return id}
 globalThis.clearTimeout=id=>timers.delete(id)
 globalThis.fetch=async (url,options)=>{
  if(url==='/api/v1/auth/me')return response({data:{initialized:true,authenticated:fixtureOptions.admin!==false}})
  if(url==='/api/v1/runtime/demo/scene')return fixtureOptions.sceneStatus?response({error:{message:'synthetic scene outage'}},fixtureOptions.sceneStatus):response({data:fixtureOptions.scene??{canvas:{width:1,height:1},objects:[{bindings:[{pointIds:[pointID]}]}]}},200,{'X-Scene-Version':'a'.repeat(32)})
  if(url.startsWith('/api/v1/runtime/demo/values?')){
   valuesCalls++
   if(valuesCalls===1)return response({data:{versionId:'a'.repeat(32),items:[{pointId:pointID,quality:'good',value:42,receivedTime:'2026-12-06T00:00:00Z'}]}})
   if(secondStatus)return response({error:{message:'unavailable'}},secondStatus)
   signal=options.signal
   return new Promise(resolve=>{finish=resolve}) // deliberately ignores abort
  }
  throw Error(`unexpected fetch ${url}`)
 }
 const fire=ms=>{const entry=[...timers.entries()].find(([,value])=>value.ms===ms);assert.ok(entry,`timer ${ms} exists`);timers.delete(entry[0]);entry[1].fn()}
 const restore=()=>{Object.assign(globalThis,originals)}
 return {timers,fire,restore,get signal(){return signal},finish:()=>finish(response({data:{versionId:'a'.repeat(32),items:[{pointId:pointID,quality:'good',value:99,receivedTime:'2026-12-06T00:00:00Z'}]}}))}
}

test('runtime clears prior good data on a hung request and ignores late completion',async()=>{
 const fake=setup(),host=new Node('root'),app=renderer.createApp(Runtime)
 try{
  app.mount(host);await settle();assert.match(samples(host),/"value":42/)
  fake.fire(3000);await settle();assert.equal(fake.signal.aborted,false)
  fake.fire(10000);await settle();assert.equal(fake.signal.aborted,true);assert.equal(samples(host),'{}');assert.match(rendered(host),/运行画面请求超时/)
  fake.finish();await settle();assert.equal(samples(host),'{}','late response must not revive good data')
 }finally{app.unmount();fake.restore()}
})

test('unmount aborts outstanding request and no retry survives',async()=>{
 const fake=setup(),host=new Node('root'),app=renderer.createApp(Runtime)
 try{
  app.mount(host);await settle();fake.fire(3000);await settle();assert.equal(fake.signal.aborted,false)
  app.unmount();await settle();assert.equal(fake.signal.aborted,true);assert.equal(fake.timers.size,0)
  fake.finish();await settle();assert.equal(fake.timers.size,0,'late completion must not schedule another poll')
 }finally{fake.restore()}
})

test('expired session removes the published scene and asks for login',async()=>{
 const fake=setup(401),host=new Node('root'),app=renderer.createApp(Runtime)
 try{
  app.mount(host);await settle();assert.match(samples(host),/"value":42/)
  fake.fire(3000);await settle()
  assert.equal(samples(host),undefined,'expired session must not leave the scene visible')
  assert.match(rendered(host),/画面访问验证/)
  assert.match(rendered(host),/会话已失效/)
  assert.equal(fake.timers.size,0,'expired session must not continue polling')
 }finally{app.unmount();fake.restore()}
})

// ---------------------------------------------------------------------------
// D10: the runtime page prefers the authorized published-screen stream and
// keeps the bounded HTTP poll only as a visibly marked fallback.
// ---------------------------------------------------------------------------

const streamPoint = 'c'.repeat(32)
function streamResponse (data, status = 200, headers = {}) {
  return { ok: status >= 200 && status < 300, status, headers: { get: key => headers[key] ?? null }, json: async () => data }
}
function streamSample (value, quality = 'good') {
  return { pointId: streamPoint, value, quality, receivedTime: '2026-12-10T00:00:00Z' }
}
function streamHarness (options = {}) {
  const originals = {
    fetch: globalThis.fetch, location: globalThis.location, window: globalThis.window,
    document: globalThis.document, setTimeout: globalThis.setTimeout, clearTimeout: globalThis.clearTimeout,
    WebSocket: globalThis.WebSocket, now: Date.now,
  }
  let now = 1000000, sequence = 0
  const jobs = new Map(), sockets = []
  const schedule = (fn, ms) => { const id = ++sequence; jobs.set(id, { fn, due: now + Math.max(0, ms) }); return id }
  const unschedule = id => { jobs.delete(id) }
  const advance = ms => {
    const end = now + ms
    for (let guard = 0; guard < 500; guard++) {
      let first
      for (const [id, job] of jobs) if (job.due <= end && (!first || job.due < first.job.due)) first = { id, job }
      if (!first) break
      now = first.job.due
      jobs.delete(first.id)
      first.job.fn()
    }
    now = end
  }
  const state = {
    sockets, calls: [], sceneCalls: 0, valuesCalls: 0,
    sceneVersion: options.sceneVersion ?? 'a'.repeat(32),
    nextSceneVersion: options.nextSceneVersion ?? 'a'.repeat(32),
    valuesStatus: 200, pollValue: 42,
  }
  const win = new EventTarget(), doc = new EventTarget()
  doc.visibilityState = 'visible'
  globalThis.window = win
  globalThis.document = doc
  globalThis.location = { pathname: '/view/demo', search: '', hash: '', protocol: 'http:', host: 'localhost' }
  globalThis.setTimeout = schedule
  globalThis.clearTimeout = unschedule
  Date.now = () => now
  class Socket {
    static OPEN = 1
    static CONNECTING = 0
    static CLOSED = 3
    constructor (url) { this.url = url; this.readyState = 0; this.sent = []; this.closeCalls = []; sockets.push(this) }
    send (raw) { this.sent.push(JSON.parse(raw)) }
    close (code = 1000) { this.readyState = 3; this.closeCalls.push(code) }
    open () { this.readyState = 1; this.onopen?.() }
    message (data) { this.onmessage?.({ data: JSON.stringify(data) }) }
    serverClose (code = 1006) { this.readyState = 3; this.onclose?.({ code }) }
  }
  if (options.webSocket === false) delete globalThis.WebSocket
  else globalThis.WebSocket = Socket
  globalThis.fetch = async (url) => {
    state.calls.push(String(url))
    if (String(url) === '/api/v1/auth/me') return streamResponse({ data: { initialized: true, authenticated: true } })
    if (String(url) === '/api/v1/settings') return streamResponse({ data: { system: { settings: { timezone: 'Asia/Shanghai' } } } })
    if (String(url) === '/api/v1/runtime/demo/scene') {
      state.sceneCalls++
      const version = state.sceneCalls === 1 ? state.sceneVersion : state.nextSceneVersion
      return streamResponse({ data: { canvas: { width: 1, height: 1 }, objects: [{ bindings: [{ pointIds: [streamPoint] }] }] } }, 200, { 'X-Scene-Version': version, 'X-System-Timezone': 'Asia/Shanghai' })
    }
    if (String(url).startsWith('/api/v1/runtime/demo/values?')) {
      state.valuesCalls++
      if (state.valuesStatus !== 200) return streamResponse({ error: { message: 'unavailable' } }, state.valuesStatus)
      const version = new URL(String(url), 'http://localhost').searchParams.get('version')
      return streamResponse({ data: { versionId: version, items: [streamSample(state.pollValue)] } })
    }
    throw Error('unexpected fetch ' + url)
  }
  const restore = () => {
    Object.assign(globalThis, {
      fetch: originals.fetch, location: originals.location, window: originals.window, document: originals.document,
      setTimeout: originals.setTimeout, clearTimeout: originals.clearTimeout, WebSocket: originals.WebSocket,
    })
    Date.now = originals.now
  }
  return { state, windows: win, advance, restore, pending: () => jobs.size, sockets }
}

async function mountRuntime (harness) {
  const host = new Node('root')
  const app = renderer.createApp(Runtime)
  app.mount(host)
  await settle()
  return { host, app }
}

test('runtime streams snapshot/delta and stops HTTP polling while live', async () => {
  const h = streamHarness()
  const { host, app } = await mountRuntime(h)
  try {
    assert.equal(h.sockets.length, 1)
    assert.match(h.sockets[0].url, /\/api\/v1\/runtime\/demo\/stream\?version=a{32}$/)
    const socket = h.sockets[0]
    socket.open()
    socket.message({ op: 'snapshot', samples: [streamSample(42)], streamId: 's1', seq: 1, watermark: 10, version: 'a'.repeat(32) })
    await settle()
    assert.match(samples(host), /"value":42/)
    assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live')
    const calls = h.state.valuesCalls
    h.advance(9000)
    await settle()
    assert.equal(h.state.valuesCalls, calls, 'a live stream must stop the HTTP poll')
    socket.message({ op: 'delta', samples: [streamSample(40)], seq: 2, watermark: 11 })
    socket.message({ op: 'delta', samples: [streamSample(43)], seq: 3, watermark: 12 })
    await settle()
    assert.match(samples(host), /"value":42/, 'idle projection is batched, not pushed on every message')
    h.advance(16)
    await settle()
    assert.match(samples(host), /"value":43/)
    assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live')
    // A non-good quality from the stream is retained (never coerced to good).
    socket.message({ op: 'delta', samples: [streamSample(44, 'bad')], seq: 4, watermark: 13 })
    h.advance(16)
    await settle()
    assert.match(samples(host), /"quality":"bad"/)
  } finally { app.unmount(); h.restore() }
})

test('a dropped stream marks values stale and falls back to visibly marked polling', async () => {
  const h = streamHarness()
  const { host, app } = await mountRuntime(h)
  try {
    const socket = h.sockets[0]
    socket.open()
    socket.message({ op: 'snapshot', samples: [streamSample(42)], streamId: 's1', seq: 1, watermark: 10, version: 'a'.repeat(32) })
    await settle()
    assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live')
    h.state.pollValue = 77
    socket.serverClose(1006)
    await settle()
    assert.doesNotMatch(samples(host), /"value":42/, 'a dropped stream must not keep presenting old good values')
    assert.match(samples(host), /"quality":"stale"/, 'the old good value must be marked stale')
    assert.match(samples(host), /lastGoodTime/, 'the invalidation marker keeps lastGoodTime')
    assert.match(rendered(host), /陈旧|重连/)
    h.advance(1000)
    await settle()
    assert.equal(h.sockets.length, 2, 'the stream reconnects with backoff')
    assert.match(rendered(host), /HTTP/)
    h.advance(3000)
    await settle()
    assert.match(samples(host), /"value":77/, 'bounded polling keeps fresh values visible during reconnect')
    const second = h.sockets[1]
    second.open()
    second.message({ op: 'snapshot', samples: [streamSample(88)], streamId: 's2', seq: 1, watermark: 20, version: 'a'.repeat(32) })
    await settle()
    assert.match(samples(host), /"value":88/)
    assert.doesNotMatch(rendered(host), /已标记为陈旧/)
  } finally { app.unmount(); h.restore() }
})

test('missing WebSocket support degrades to bounded polling, marked in the UI', async () => {
  const h = streamHarness({ webSocket: false })
  const { host, app } = await mountRuntime(h)
  try {
    assert.equal(h.state.valuesCalls, 1, 'initial values still load over HTTP')
    assert.match(rendered(host), /已降级为有界 3 秒 HTTP 轮询/)
    h.state.pollValue = 55
    h.advance(3000)
    await settle()
    assert.equal(h.state.valuesCalls, 2)
    assert.match(samples(host), /"value":55/)
    app.unmount()
    assert.equal(h.pending(), 0, 'unmount clears fallback poll timers')
  } finally { h.restore() }
})

test('a published-version change stops the old stream and reloads the new scene', async () => {
  const h = streamHarness({ nextSceneVersion: 'b'.repeat(32) })
  const { host, app } = await mountRuntime(h)
  try {
    const socket = h.sockets[0]
    socket.open()
    socket.message({ op: 'snapshot', samples: [streamSample(42)], streamId: 's1', seq: 1, watermark: 10, version: 'a'.repeat(32) })
    await settle()
    socket.message({ op: 'version-changed', code: 'SCENE_CHANGED', version: 'a'.repeat(32) })
    await settle()
    assert.equal(h.state.sceneCalls, 2, 'the new published scene must be reloaded')
    assert.ok(socket.closeCalls.length >= 1, 'the old version stream must be closed')
    assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-version'],'b'.repeat(32),'the new published scene is active')
    assert.notEqual(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live','the old version must not stay live')
    assert.equal(h.sockets.length, 2)
    assert.match(h.sockets[1].url, /version=b{32}$/)
    const next = h.sockets[1]
    next.open()
    next.message({ op: 'snapshot', samples: [streamSample(99)], streamId: 's9', seq: 1, watermark: 30, version: 'b'.repeat(32) })
    await settle()
    assert.match(samples(host), /"value":99/)
    assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-connection'],'live')
  } finally { app.unmount(); h.restore() }
})

test('a revoked view session stops the stream and asks for login', async () => {
  const h = streamHarness()
  const { host, app } = await mountRuntime(h)
  try {
    const socket = h.sockets[0]
    socket.open()
    socket.message({ op: 'snapshot', samples: [streamSample(42)], streamId: 's1', seq: 1, watermark: 10, version: 'a'.repeat(32) })
    await settle()
    h.state.valuesStatus = 401
    socket.serverClose(1006)
    await settle()
    assert.match(rendered(host), /画面访问验证/)
    assert.match(rendered(host), /会话已失效/)
    assert.equal(h.pending(), 0, 'a revoked session must not keep polling or reconnecting')
    h.advance(60000)
    await settle()
    assert.equal(h.sockets.length, 1, 'a revoked session must not reconnect')
  } finally { app.unmount(); h.restore() }
})

test('unmount closes the stream socket and clears every timer', async () => {
  const h = streamHarness()
  const { host, app } = await mountRuntime(h)
  try {
    const socket = h.sockets[0]
    socket.open()
    socket.message({ op: 'snapshot', samples: [streamSample(42)], streamId: 's1', seq: 1, watermark: 10, version: 'a'.repeat(32) })
    await settle()
    const count = h.sockets.length
    app.unmount()
    await settle()
    assert.ok(socket.closeCalls.length >= 1)
    assert.equal(h.pending(), 0, 'unmount must clear stream and poll timers')
    h.advance(60000)
    assert.equal(h.sockets.length, count, 'unmount must not reconnect')
  } finally { h.restore() }
})

test('malformed scene responses stay outside reactive rendering and show a fault',async()=>{
 const fake=setup(undefined,{scene:{canvas:{width:100,height:100},objects:'invalid'}}),host=new Node('root'),app=renderer.createApp(Runtime)
 try{app.mount(host);await settle();assert.equal(samples(host),undefined);assert.match(rendered(host),/画面对象无效/)}finally{app.unmount();fake.restore()}
})

test('a restored view session reports scene outages instead of silently showing only login',async()=>{
 const fake=setup(undefined,{admin:false,sceneStatus:503}),host=new Node('root'),app=renderer.createApp(Runtime)
 try{app.mount(host);await settle();assert.equal(samples(host),undefined);assert.match(rendered(host),/synthetic scene outage/)}finally{app.unmount();fake.restore()}
})

test('forbidden polling clears scene and timers just like an expired session',async()=>{
 const fake=setup(403),host=new Node('root'),app=renderer.createApp(Runtime)
 try{app.mount(host);await settle();fake.fire(3000);await settle();assert.equal(samples(host),undefined);assert.match(rendered(host),/画面访问验证/);assert.equal(fake.timers.size,0)}finally{app.unmount();fake.restore()}
})
