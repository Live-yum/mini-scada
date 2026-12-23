import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test, vi } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick,reactive} from 'vue'

// Exercise ConnectionsView itself: only the API, router, RecordEditor and
// OpcuaBrowser are replaced. The page keeps all F-04/F-05/F-06 state logic.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const route=reactive({params:{},query:{},path:'/connections'})
function paramsOf(path){const m=/^\/connections\/([^/]+)$/.exec(path);return m?{id:decodeURIComponent(m[1])}:{}}
function applyLocation(location){
 if(typeof location==='string'){const [path]=location.split('?');route.path=path;route.params=paramsOf(path);return}
 route.path=location.path
 route.query={...(location.query||{})}
 route.params=paramsOf(location.path)
}
globalThis.__connectionsRoute=route
globalThis.__connectionsRouter={push(location){applyLocation(location);return Promise.resolve()},replace(location){applyLocation(location);return Promise.resolve()}}

const bundle=await build({entryPoints:[resolve(root,'src/features/connections/pages/ConnectionsView.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[elementPlusStub,{name:'connections-ui',setup(b){
 b.onResolve({filter:/^vue-router$/},()=>({path:'router',namespace:'stub'}))
 b.onResolve({filter:/^\.\.\/\.\.\/\.\.\/shared\/api\/client$/},()=>({path:'api',namespace:'stub'}))
 b.onResolve({filter:/^(?:\.\.\/components\/OpcuaBrowser|\.\.\/\.\.\/points\/components\/RecordEditor)\.vue$/},()=>({path:'empty',namespace:'stub'}))
 b.onLoad({filter:/.*/,namespace:'stub'},args=>({contents:args.path==='router'?`export function useRoute(){return globalThis.__connectionsRoute};export function useRouter(){return globalThis.__connectionsRouter}`:args.path==='api'?`export function request(...args){return globalThis.__connectionsRequest(...args)}`:`import {h} from 'vue';export default {render(){return h('div')}}`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"','from '+JSON.stringify(vueModuleURL()))
const {default:ConnectionsView}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'))

class Node{constructor(type){this.type=type;this.tagName=String(type).toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}get options(){return this.children.filter(c=>c.type==='option')}addEventListener(k,fn){(this.listeners[k]??=[]).push(fn)}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v;if(k==='value')n.value=v},insertStaticContent(content,parent,anchor){const n=new Node('#static');n.text=content;n.parent=parent;const i=anchor?parent.children.indexOf(anchor):-1;if(i<0)parent.children.push(n);else parent.children.splice(i,0,n);return [n,n]}})
const nodes=n=>[n,...n.children.flatMap(nodes)]
const text=n=>[n.text,...n.children.map(text)].join(' ')
const settle=async()=>{for(let i=0;i<24;i++){await Promise.resolve();await nextTick()}}
const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms))
const button=(host,label)=>nodes(host).find(n=>n.type==='button'&&text(n).trim()===label)
const buttonIncluding=(host,fragment)=>nodes(host).find(n=>n.type==='button'&&text(n).includes(fragment))
const aria=(host,name)=>nodes(host).find(n=>n.props['aria-label']===name)
function click(node){assert.ok(node,'expected button');node.props.onClick()}
function fireInput(node,value){assert.ok(node,'expected input');node.value=value;const event={target:node};if(node.props.onInput)node.props.onInput(event);for(const fn of node.listeners.input||[])fn(event)}

function resetRoute(id,query={}){route.path=id?'/connections/'+id:'/connections';route.params=id?{id}:{};route.query={...query}}
function mountView({id,query={},props={}}={}){
 resetRoute(id,query)
 const host=new Node('root')
 const app=renderer.createApp(ConnectionsView,props)
 app.component('router-link',{props:['to'],render(){return h('a',{},'测点链接')}})
 app.mount(host)
 return {host,app,close(){app.unmount();delete globalThis.__connectionsRequest}}
}

const conn=(id,name,extra={})=>({id,name,protocol:'simulator',enabled:true,state:'connected',description:'',version:1,...extra})
const point=(id,code,connectionId)=>({id,connectionId,code,name:'名称'+code,type:'float64',unit:'℃',enabled:true,version:1})
const sample=(pointId,value,quality='good')=>({pointId,value,quality,source:'simulator',receivedTime:'2026-12-10T00:00:00Z',lastGoodTime:'2026-12-10T00:00:00Z'})
const page=(items,{total=items.length,page:pageNumber=1,pageSize=50}={})=>({items,total,page:pageNumber,pageSize})
const A='a'.repeat(32),B='b'.repeat(32)

test('selecting B clears A and a late A response cannot overwrite the new selection',async()=>{
 const list=[conn(A,'连接A'),conn(B,'连接B')]
 const pointA=point('point-a','CODE-A',A),pointB=point('point-b','CODE-B',B)
 let resolveAStatus,resolveAPoints
 const calls=[]
 globalThis.__connectionsRequest=(path,_method,body)=>{
  calls.push({path,body})
  if(path.startsWith('/connections?'))return Promise.resolve(page(list,{total:2}))
  if(path==='/connections/'+A+'/status')return new Promise(resolve=>{resolveAStatus=resolve})
  if(path==='/connections/'+B+'/status')return Promise.resolve({id:B,state:'connected',pointCount:3,lastTransition:null})
  if(path.startsWith('/points?')){
   const id=new URL(path,'http://local').searchParams.get('connectionId')
   if(id===A)return new Promise(resolve=>{resolveAPoints=resolve})
   return Promise.resolve(page([pointB],{total:1}))
  }
  if(path==='/values/latest')return Promise.resolve({items:(body.pointIds||[]).map(id=>sample(id,9))})
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A})
 try{
  await settle()
  click(buttonIncluding(view.host,'连接B'));await settle()
  assert.match(text(view.host),/连接B/)
  assert.match(text(view.host),/3 个点位/)
  assert.doesNotMatch(text(view.host),/77/)
  click(button(view.host,'点位'));await settle()
  assert.match(text(view.host),/CODE-B/)
  assert.doesNotMatch(text(view.host),/CODE-A/)
  resolveAPoints(page([pointA],{total:1}))
  resolveAStatus({id:A,state:'connected',pointCount:77,lastTransition:null})
  await settle()
  assert.match(text(view.host),/CODE-B/)
  assert.doesNotMatch(text(view.host),/CODE-A/)
  assert.match(text(view.host),/共 1 个点位/)
  click(button(view.host,'基本信息'));await settle()
  assert.match(text(view.host),/3 个点位/)
  assert.doesNotMatch(text(view.host),/77/)
  click(button(view.host,'实时数据'));await settle()
  const lastValues=calls.filter(call=>call.path==='/values/latest').at(-1)
  assert.deepEqual(lastValues.body.pointIds,[pointB.id])
  assert.match(text(view.host),/正常/)
  assert.doesNotMatch(text(view.host),/CODE-A/)
 }finally{view.close()}
})

test('A→B→A fast switching ignores B and the first A response, keeping the newest A',async()=>{
 const list=[conn(A,'连接A'),conn(B,'连接B')]
 const oldA=point('old-a','CODE-OLD-A',A),newA=point('new-a','CODE-NEW-A',A),pointB=point('point-b','CODE-B',B)
 let pendingB,pendingOldA,pendingNewA,aRequests=0
 globalThis.__connectionsRequest=(path)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page(list,{total:2}))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected',pointCount:1,lastTransition:null})
  if(path==='/connections/'+B+'/status')return Promise.resolve({id:B,state:'connected',pointCount:1,lastTransition:null})
  if(path.startsWith('/points?')){
   const id=new URL(path,'http://local').searchParams.get('connectionId')
   if(id===B)return new Promise(resolve=>{pendingB=resolve})
   aRequests+=1
   return new Promise(resolve=>{if(aRequests===1)pendingOldA=resolve;else pendingNewA=resolve})
  }
  if(path==='/values/latest')return Promise.resolve({items:[]})
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A})
 try{
  await settle()
  click(buttonIncluding(view.host,'连接B'));await settle()
  click(buttonIncluding(view.host,'连接A'));await settle()
  pendingB(page([pointB],{total:1}));await settle()
  click(button(view.host,'点位'));await settle()
  assert.doesNotMatch(text(view.host),/CODE-B/)
  pendingOldA(page([oldA],{total:1}));await settle()
  assert.doesNotMatch(text(view.host),/CODE-OLD-A/)
  pendingNewA(page([newA],{total:1}));await settle()
  assert.match(text(view.host),/CODE-NEW-A/)
  assert.doesNotMatch(text(view.host),/CODE-B/)
  assert.doesNotMatch(text(view.host),/CODE-OLD-A/)
 }finally{view.close()}
})

test('failed realtime reads mark samples stale, show last update/retry, then recover',async()=>{
 const device=conn(A,'连接A')
 const p1=point('p-1','CODE-1',A),p2=point('p-2','CODE-2',A)
 let mode='ok'
 globalThis.__connectionsRequest=(path,_method,body,signal)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([device],{total:1}))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected',pointCount:2,lastTransition:null})
  if(path.startsWith('/points?'))return Promise.resolve(page([p1,p2],{total:2}))
  if(path==='/values/latest'){
   if(mode==='fail')return Promise.reject(new Error('网络中断'))
   if(mode==='hang')return new Promise((_resolve,reject)=>{signal?.addEventListener('abort',()=>reject(Object.assign(new Error('aborted'),{name:'AbortError'})))})
   const value=mode==='recovered'?99:12
   return Promise.resolve({items:(body.pointIds||[]).map(id=>sample(id,value))})
  }
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A,props:{pollIntervalMs:40,valueTimeoutMs:200}})
 try{
  await settle()
  click(button(view.host,'实时数据'));await sleep(15);await settle()
  assert.match(text(view.host),/正常/)
  mode='fail';await sleep(60);await settle()
  assert.match(text(view.host),/过期/)
  assert.match(text(view.host),/实时读取失败/)
  assert.match(text(view.host),/网络中断/)
  assert.match(text(view.host),/最后成功更新/)
  assert.doesNotMatch(text(view.host),/\s正常/)
  mode='recovered';await sleep(80);await settle()
  assert.match(text(view.host),/正常/)
  assert.doesNotMatch(text(view.host),/实时读取失败/)
  assert.match(text(view.host),/最后更新/)
  assert.match(text(view.host),/99 ℃/)
  mode='hang';await sleep(320);await settle()
  assert.match(text(view.host),/请求超时/)
  assert.match(text(view.host),/过期/)
  assert.match(text(view.host),/实时读取失败/)
 }finally{view.close()}
})

test('first realtime read failure shows an empty state instead of pretending old values are good',async()=>{
 const device=conn(A,'连接A')
 const p1=point('p-1','CODE-1',A)
 globalThis.__connectionsRequest=(path)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([device],{total:1}))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected',pointCount:1,lastTransition:null})
  if(path.startsWith('/points?'))return Promise.resolve(page([p1],{total:1}))
  if(path==='/values/latest')return Promise.reject(new Error('接口 5xx'))
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A,props:{pollIntervalMs:40,valueTimeoutMs:200}})
 try{
  await settle()
  click(button(view.host,'实时数据'));await sleep(30);await settle()
  assert.match(text(view.host),/首次读取失败/)
  assert.match(text(view.host),/实时读取失败/)
  assert.doesNotMatch(text(view.host),/\s正常/)
  assert.match(text(view.host),/未知/)
 }finally{view.close()}
})

test('connection tree pages and searches on the server, reaching the 201st connection',async()=>{
 const calls=[]
 const makeConn=index=>conn('id-'+index,'连接-'+String(index).padStart(3,'0'))
 globalThis.__connectionsRequest=path=>{
  if(!path.startsWith('/connections?'))throw Error('unexpected '+path)
  const query=new URL(path,'http://local').searchParams
  const pageNumber=Number(query.get('page')),term=query.get('q')||''
  calls.push({path,pageNumber,term})
  if(term)return Promise.resolve(page([conn('id-search','泵-连接')],{total:1,page:1}))
  const start=(pageNumber-1)*50
  const items=Array.from({length:50},(_,index)=>makeConn(start+index+1))
  return Promise.resolve(page(items,{total:201,page:pageNumber}))
 }
 const view=mountView()
 try{
  await settle()
  assert.match(text(view.host),/共 201 个/)
  assert.match(text(view.host),/第 1 \/ 5 页/)
  assert.match(text(view.host),/连接-001/)
  assert.equal(calls[0].path.includes('pageSize=50'),true)
  for(let index=0;index<4;index+=1){click(button(view.host,'下一页'));await settle()}
  assert.equal(calls.at(-1).pageNumber,5)
  assert.match(text(view.host),/第 5 \/ 5 页/)
  assert.match(text(view.host),/连接-201/)
  fireInput(aria(view.host,'搜索连接名称、分组或备注'),'泵');await sleep(320);await settle()
  assert.equal(calls.at(-1).pageNumber,1)
  assert.equal(calls.at(-1).term,'泵')
  assert.match(text(view.host),/泵-连接/)
 }finally{view.close()}
})

test('a deep link to a connection outside the tree page loads its paged points and status',async()=>{
 const deepPoint=point('deep-point','DEEP-101',A)
 const pointsRequests=[]
 globalThis.__connectionsRequest=path=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([conn('other','其他连接')],{total:1}))
  if(path==='/connections/'+A)return Promise.resolve(conn(A,'深链连接'))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected',pointCount:101,lastTransition:null})
  if(path.startsWith('/points?')){pointsRequests.push(path);return Promise.resolve(page([deepPoint],{total:101,page:2}))}
  if(path==='/values/latest')return Promise.resolve({items:[]})
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A,query:{pointsPage:'2',pointsQ:'泵'}})
 try{
  await settle()
  assert.equal(pointsRequests.length,1)
  const query=new URL(pointsRequests[0],'http://local').searchParams
  assert.equal(query.get('connectionId'),A)
  assert.equal(query.get('page'),'2')
  assert.equal(query.get('pageSize'),'50')
  assert.equal(query.get('q'),'泵')
  assert.match(text(view.host),/深链连接/)
  assert.match(text(view.host),/当前连接不在本页/)
  click(button(view.host,'点位'));await settle()
  assert.match(text(view.host),/DEEP-101/)
  assert.match(text(view.host),/第 2 \/ 3 页/)
  assert.match(text(view.host),/共 101 个点位/)
 }finally{view.close()}
})

test('realtime polling only requests the current point page and clears old samples',async()=>{
 const device=conn(A,'连接A')
 const p1=point('p-1','CODE-1',A),p2=point('p-2','CODE-2',A),p3=point('p-3','CODE-3',A)
 const valuesCalls=[]
 let resolvePage2
 globalThis.__connectionsRequest=(path,_method,body)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([device],{total:1}))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected',pointCount:101,lastTransition:null})
  if(path.startsWith('/points?')){
   const query=new URL(path,'http://local').searchParams
   return Promise.resolve(query.get('page')==='2'?page([p3],{total:101,page:2}):page([p1,p2],{total:101,page:1}))
  }
  if(path==='/values/latest'){
   valuesCalls.push([...body.pointIds])
   if(body.pointIds.includes(p3.id))return new Promise(resolve=>{resolvePage2=resolve})
   return Promise.resolve({items:[sample(p1.id,12),sample(p2.id,34),sample('foreign-point',99)]})
  }
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A,props:{pollIntervalMs:40,valueTimeoutMs:500}})
 try{
  await settle()
  click(button(view.host,'实时数据'));await sleep(15);await settle()
  assert.deepEqual(valuesCalls.at(-1),[p1.id,p2.id])
  assert.match(text(view.host),/正常/)
  click(button(view.host,'下一页点位'));await settle()
  assert.deepEqual(valuesCalls.at(-1),[p3.id])
  assert.doesNotMatch(text(view.host),/CODE-1/)
  assert.match(text(view.host),/CODE-3/)
  assert.doesNotMatch(text(view.host),/\s正常/)
  assert.match(text(view.host),/未知/)
  resolvePage2({items:[sample(p3.id,55)]});await sleep(20);await settle()
  assert.match(text(view.host),/正常/)
  assert.match(text(view.host),/55 ℃/)
 }finally{view.close()}
})
const ariaField = (host, name) => nodes(host).find(n => n.props['aria-label'] === name)
function fireChange(node, value) {
  assert.ok(node, 'expected field')
  if (typeof value === 'boolean') { node.value = value; node.checked = value } else { node.value = value }
  const event = { target: node }
  if (node.props.onChange) node.props.onChange(event)
  for (const fn of node.listeners.change || []) fn(event)
}
function selectProtocol(host, protocol) {
  const select = nodes(host).find(n => n.type === 'select')
  assert.ok(select, 'expected protocol select')
  select.value = protocol
  // The compiled v-model installs an onUpdate:modelValue handler; static option
  // nodes are hoisted, so driving that handler is the stable way to switch.
  if (select.props['onUpdate:modelValue']) {
    select.props['onUpdate:modelValue'](protocol)
    return
  }
  for (const option of select.options || []) {
    const value = option.props.value
    option.selected = String(value) === String(protocol)
    option.value = value === undefined ? text(option).trim() : value
  }
  for (const fn of select.listeners.change || []) fn({ target: select })
}

// D02: the create form refuses credential-shaped headers on plaintext HTTP and
// sends the write-only value to the backend (which seals it) only for HTTPS.
test('create HTTP connection rejects sensitive headers over plaintext and submits them over https', async () => {
  const calls = []
  globalThis.__connectionsRequest = (path, method, body) => {
    if (path.startsWith('/connections?')) return Promise.resolve(page([], { total: 0 }))
    if (method === 'POST' && path === '/connections') { calls.push({ path, method, body }); return Promise.resolve({ id: 'new-http' }) }
    throw Error('unexpected ' + path)
  }
  const view = mountView()
  try {
    await settle()
    click(button(view.host, '新建连接')); await settle()
    fireInput(ariaField(view.host, '连接名称'), 'HTTP 敏感头'); await settle()
    selectProtocol(view.host, 'http'); await settle()
    fireInput(ariaField(view.host, 'HTTP URL'), 'http://127.0.0.1/'); await settle()
    fireInput(ariaField(view.host, 'HTTP 自定义请求头'), '[{"name":"X-API-KEY","value":"id=60848b4c"}]'); await settle()
    click(button(view.host, '创建连接')); await settle()
    assert.equal(calls.length, 0, 'plaintext http submission must be blocked')
    assert.match(text(view.host), /仅允许 HTTPS/)
    fireInput(ariaField(view.host, 'HTTP URL'), 'https://127.0.0.1/'); await settle()
    click(button(view.host, '创建连接')); await settle()
    assert.equal(calls.length, 1)
    const sent = calls[0].body
    assert.equal(sent.protocol, 'http')
    assert.equal(sent.options.url, 'https://127.0.0.1/')
    assert.deepEqual(sent.options.headers, [{ name: 'X-API-KEY', value: 'id=60848b4c', secret: false }])
  } finally { view.close() }
})

// D14: the MQTT create form exposes a stable client id, keepalive and clean
// session, and submits them with the connection options.
test('create MQTT connection submits client id, keepalive and clean session', async () => {
  const calls = []
  globalThis.__connectionsRequest = (path, method, body) => {
    if (path.startsWith('/connections?')) return Promise.resolve(page([], { total: 0 }))
    if (method === 'POST' && path === '/connections') { calls.push({ path, method, body }); return Promise.resolve({ id: 'new-mqtt' }) }
    throw Error('unexpected ' + path)
  }
  const view = mountView()
  try {
    await settle()
    click(button(view.host, '新建连接')); await settle()
    fireInput(ariaField(view.host, '连接名称'), 'MQTT 稳定身份'); await settle()
    selectProtocol(view.host, 'mqtt'); await settle()
    fireInput(ariaField(view.host, 'MQTT Broker'), 'ssl://broker.example:8883'); await settle()
    fireInput(ariaField(view.host, 'MQTT Client ID'), 'stable-client-a'); await settle()
    fireInput(ariaField(view.host, 'MQTT Keepalive 秒'), '7'); await settle()
    const clean = ariaField(view.host, 'MQTT Clean Session')
    assert.equal(clean.checked, true, 'clean session defaults to true')
    fireChange(clean, false); await settle()
    click(button(view.host, '创建连接')); await settle()
    assert.equal(calls.length, 1)
    const options = calls[0].body.options
    assert.equal(options.clientId, 'stable-client-a')
    assert.equal(options.keepaliveSec, 7)
    assert.equal(options.cleanSession, false)
  } finally { view.close() }
})
test('selected realtime tab maintains one current-page value poll and supports a manual read', async () => {
 const p1=point('p-1','CODE-1',A)
 let calls=0, retire, retiredSignal
 globalThis.__connectionsRequest=(path,method,body,signal)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([conn(A,'连接A')]))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected'})
  if(path.startsWith('/points?'))return Promise.resolve(page([p1]))
  if(path==='/values/latest'){
   calls++
   assert.equal(method,'POST')
   assert.deepEqual(body.pointIds,[p1.id])
   if(calls===1){
    retiredSignal=signal
    return new Promise(resolve=>{retire=resolve})
   }
   return Promise.resolve({items:[sample(p1.id,0)]})
  }
  throw Error('unexpected '+path)
 }
 vi.useFakeTimers()
 const view=mountView({id:A,props:{pollIntervalMs:1000}})
 try{
  await settle()
  click(button(view.host,'实时数据'));await settle()
  click(button(view.host,'实时数据'));await settle()
  assert.equal(calls,1)
  click(button(view.host,'点位'));await settle()
  assert.ok(retiredSignal.aborted)
  for(let i=0;i<10;i++){
   click(button(view.host,'实时数据'));await settle()
   click(button(view.host,'点位'));await settle()
  }
  const before=calls
  await vi.advanceTimersByTimeAsync(3000)
  assert.equal(calls,before)
  click(button(view.host,'实时数据'));await settle()
  retire({items:[sample(p1.id,999)]});await settle()
  assert.match(text(view.host),/0 ℃/)
  assert.doesNotMatch(text(view.host),/999 ℃/)
  assert.match(text(view.host),/自动刷新/)
  assert.match(text(view.host),/最后更新/)
  assert.equal(route.query.channelTab,'realtime')
  await vi.advanceTimersByTimeAsync(3000);await settle()
  assert.equal(calls,before+4)
  click(button(view.host,'立即刷新'));await settle()
  assert.equal(calls,before+5)
 }finally{view.close();vi.useRealTimers()}
})

test('unmount aborts the current sample request and stops future polls', async () => {
 const p1=point('p-1','CODE-1',A)
 let calls=0, pending, finish
 globalThis.__connectionsRequest=(path,method,body,signal)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([conn(A,'连接A')]))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected'})
  if(path.startsWith('/points?'))return Promise.resolve(page([p1]))
  if(path==='/values/latest'){
   calls++
   pending=signal
   return new Promise(resolve=>{finish=resolve})
  }
  throw Error('unexpected '+path)
 }
 vi.useFakeTimers()
 try{
  const view=mountView({id:A,props:{pollIntervalMs:1000}})
  try{
   await settle()
   click(button(view.host,'实时数据'));await settle()
   assert.equal(calls,1)
   assert.equal(pending.aborted,false)
  }finally{view.close()}
  assert.equal(pending.aborted,true)
  finish({items:[sample(p1.id,99)]});await settle()
  await vi.advanceTimersByTimeAsync(3000)
  assert.equal(calls,1)
  assert.equal(vi.getTimerCount(),0)
 }finally{vi.useRealTimers()}
})

test('successful cache reads do not make disconnected or pre-reconnect samples look live', async () => {
 const p1=point('p-1','CODE-1',A), p2=point('p-2','CODE-2',A)
 let status='connected', lastTransition=null, seenAt='2026-12-10T00:00:00Z', placeholder=false
 globalThis.__connectionsRequest=(path)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([conn(A,'连接A')]))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:status,lastTransition})
  if(path.startsWith('/points?'))return Promise.resolve(page([p1,p2]))
  if(path==='/values/latest')return Promise.resolve({items:[placeholder?{pointId:p1.id,value:null,quality:'unknown'}:{...sample(p1.id,12),receivedTime:seenAt}]})
  throw Error('unexpected '+path)
 }
 vi.useFakeTimers()
 const view=mountView({id:A,props:{pollIntervalMs:1000,statusIntervalMs:1500}})
 try{
  await settle()
  click(button(view.host,'实时数据'));await settle()
  assert.match(text(view.host),/12 ℃\s+正常/)
  status='disconnected';placeholder=true
  await vi.advanceTimersByTimeAsync(2100);await settle()
  assert.match(text(view.host),/缓存值仅供参考/)
  assert.match(text(view.host),/12 ℃\s+过期/)
  assert.doesNotMatch(text(view.host),/0 ℃/)
  status='connected';lastTransition={state:status,timeMs:Date.parse('2026-12-10T00:00:01Z')}
  await vi.advanceTimersByTimeAsync(1500);await settle()
  assert.match(text(view.host),/12 ℃\s+过期/)
  seenAt='2026-12-10T00:00:02Z';placeholder=false
  await vi.advanceTimersByTimeAsync(1500);await settle()
  assert.match(text(view.host),/12 ℃\s+正常/)
 }finally{view.close();vi.useRealTimers()}
})

test('status deep link reads recorded transitions with stable event IDs and separate log presentation', async () => {
 let requests=0
 const recorded=[{id:'2',timeMs:1760000001000,state:'connected',reason:'sample_ok'},{id:'1',timeMs:1760000000000,state:'connecting',reason:'worker_started'}]
 globalThis.__connectionsRequest=(path)=>{
  if(path.startsWith('/connections?'))return Promise.resolve(page([conn(A,'连接A')]))
  if(path==='/connections/'+A+'/status')return Promise.resolve({id:A,state:'connected',pointCount:1,lastTransition:recorded[0]})
  if(path.startsWith('/points?'))return Promise.resolve(page([]))
  if(path.startsWith('/connections/'+A+'/logs?')){requests++;return Promise.resolve({items:recorded})}
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A,query:{channelTab:'status'}})
 try{
  await settle()
  assert.match(text(view.host),/当前运行状态/)
  assert.match(text(view.host),/状态变化时间线/)
  assert.match(text(view.host),/采集线程启动/)
  assert.match(text(view.host),/采样正常/)
  const ids=()=>nodes(view.host).filter(n=>n.type==='tr'&&n.props.id).map(n=>n.props.id)
  assert.deepEqual(ids(),['channel-event-2','channel-event-1'])
  click(button(view.host,'状态记录'));await settle()
  assert.equal(requests,1)
  click(button(view.host,'实时日志'));await settle()
  assert.match(text(view.host),/不是测点历史/)
  assert.doesNotMatch(text(view.host),/当前运行状态/)
  click(button(view.host,'状态记录'));await settle()
  assert.equal(route.query.channelTab,'status')
  assert.deepEqual(ids(),['channel-event-2','channel-event-1'])
 }finally{view.close()}
})

test('same-connection incoming URL owns tab, matching panel and tree/point query without re-polling realtime',async()=>{
 const calls=[]
 const qCode='RETURN-SECOND'
 globalThis.__connectionsRequest=async(path,method)=>{
  calls.push({path,method})
  if(path.startsWith('/connections?'))return page([conn(A,'连接A')])
  if(path==='/connections/'+A+'/status')return {id:A,state:'connected',pointCount:51}
  if(path.startsWith('/connections/'+A+'/logs?'))return {items:[],next:null}
  if(path.startsWith('/points?')){
   const p=new URL(path,'http://local').searchParams
   const number=Number(p.get('page'))
   return page([point('point',number===2?qCode:'ORIGINAL',A)],{total:51,page:number})
  }
  throw Error('unexpected '+path)
 }
 const view=mountView({id:A,query:{channelTab:'logs'}})
 try{
  await settle()
  assert.equal(button(view.host,'实时日志').props['aria-selected'],true)
  resetRoute(A,{channelTab:'points',pointsQ:qCode,pointsPage:'2',treeQ:'项目A'})
  await settle()
  const current=button(view.host,'点位')
  assert.equal(current.props['aria-selected'],true)
  assert.equal(current.props.tabindex,0)
  assert.equal(nodes(view.host).filter(n=>n.props.role==='tab'&&n.props.tabindex===0).length,1)
  const panel=nodes(view.host).find(n=>n.props.id===current.props['aria-controls'])
  assert.equal(panel.props.role,'tabpanel')
  assert.equal(panel.props['aria-labelledby'],current.props.id)
  assert.match(text(panel),new RegExp(qCode))
  assert.doesNotMatch(text(panel),/ORIGINAL/)
  const lastPoints=new URL(calls.filter(c=>c.path.startsWith('/points?')).at(-1).path,'http://local')
  const lastTree=new URL(calls.filter(c=>c.path.startsWith('/connections?')).at(-1).path,'http://local')
  assert.equal(lastPoints.searchParams.get('q'),qCode)
  assert.equal(lastPoints.searchParams.get('page'),'2')
  assert.equal(lastTree.searchParams.get('q'),'项目A')
  assert.ok(calls.every(c=>c.method==='GET'||c.method===undefined))
 }finally{view.close()}
})
