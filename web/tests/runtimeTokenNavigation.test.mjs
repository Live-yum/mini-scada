import { test } from 'vitest'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { build } from 'esbuild'
import { parse, compileScript } from '@vue/compiler-sfc'
import { createRenderer, nextTick } from 'vue'
import { vueModuleURL } from './helpers/vueModuleURL.mjs'

// Real Runtime.vue, request gates, sample validation and stream client. Only
// the visual child components are replaced; transport deliberately ignores abort.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const built=await build({entryPoints:[resolve(root,'src/features/runtime/Runtime.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'token-navigation',setup(b){
 b.onResolve({filter:/^\.\/Runtime.*\.vue$/},args=>({path:args.path,namespace:'token-child'}))
 b.onLoad({filter:/.*/,namespace:'token-child'},args=>({contents:args.path.includes('RuntimeScene')?`import {h} from 'vue';export default {props:['scene','samples','model','slug','version'],emits:['point-select'],render(){return h('div',{id:'runtime-screen'},[h('pre',{id:'runtime-samples'},JSON.stringify(this.samples)),h('span',{id:'runtime-marker'},this.scene.marker),h('button',{id:'open-popup',onClick:()=>this.$emit('point-select',{objectId:'value',pointId:'',popupAction:true})},'popup')])}}`:`import {h} from 'vue';export default {render(){return h('section',{id:'runtime-popup'},'popup')}}`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const descriptor=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(descriptor,{id:args.path,inlineTemplate:true,templateOptions:{compilerOptions:{hoistStatic:false}}}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=built.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Runtime}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.props={};this.text='';this.value='';this.tagName=type.toUpperCase();this.listeners={}}addEventListener(name,fn){(this.listeners[name]??=[]).push(fn)}removeEventListener(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,key,_old,value){n.props[key]=value}})
const nodes=n=>[n,...n.children.flatMap(nodes)]
const byID=(n,id)=>nodes(n).find(n=>n.props.id===id)
const text=n=>nodes(n).map(n=>n.text).join(' ')
const main=n=>nodes(n).find(n=>n.type==='main')
const settle=async()=>{for(let i=0;i<25;i++){await Promise.resolve();await nextTick()}}
const pointID='d'.repeat(32),firstVersion='1'.repeat(32),nextVersion='2'.repeat(32)
const firstToken='a'.repeat(64),nextToken='b'.repeat(64),pendingToken='c'.repeat(64),badToken='0'.repeat(64)
const response=(data,status=200,headers={})=>({ok:status>=200&&status<300,status,headers:{get:key=>headers[key]??null},json:async()=>data})
const sample=value=>({pointId:pointID,value,quality:'good',receivedTime:'2026-12-11T00:00:00Z'})
const values=(version,value)=>response({data:{versionId:version,items:[sample(value)]}})
const drawing=marker=>({schemaVersion:1,mode:'editable',marker,canvas:{width:800,height:600},layers:[{id:'main'}],objects:[{id:'value',type:'text',layerId:'main',transform:[1,0,0,1,20,20],geometry:{width:200,height:100,text:'—'},style:{fontSize:40},bindings:[{property:'text',op:'identity',pointIds:[pointID]}],actions:[{type:'popup',trigger:'click',pointId:pointID}]}]})

async function mount(){
 const originals={fetch:globalThis.fetch,location:globalThis.location,history:globalThis.history,window:globalThis.window,document:globalThis.document,setTimeout:globalThis.setTimeout,clearTimeout:globalThis.clearTimeout,WebSocket:globalThis.WebSocket}
 const win=new EventTarget(),doc=new EventTarget();doc.visibilityState='visible'
 globalThis.window=win;globalThis.document=doc
 globalThis.location={pathname:'/view/demo',search:'',hash:'#token='+firstToken,protocol:'http:',host:'localhost'}
 const replacements=[]
 globalThis.history={replaceState(_state,_title,url){replacements.push(url);globalThis.location.hash=''}}
 let sequence=0
 const jobs=new Map(),calls=[],sockets=[],pendingValues=[],pendingExchanges=[]
 const state={version:firstVersion,marker:'first authorization',value:42,deferValues:false}
 globalThis.setTimeout=(fn,ms)=>{const id=++sequence;jobs.set(id,{fn,ms});return id}
 globalThis.clearTimeout=id=>jobs.delete(id)
 class Socket{
  static OPEN=1;static CONNECTING=0;static CLOSED=3
  constructor(url){this.url=url;this.readyState=0;this.sent=[];this.closeCalls=[];sockets.push(this)}
  send(raw){this.sent.push(JSON.parse(raw))}close(code=1000){this.readyState=3;this.closeCalls.push(code)}
  open(){this.readyState=1;this.onopen?.()}
  message(data){this.onmessage?.({data:JSON.stringify(data)})}
 }
 globalThis.WebSocket=Socket
 globalThis.fetch=async(url,options={})=>{
  calls.push({url,options})
  if(url==='/api/v1/runtime/demo/renew')return response({data:{}},state.renewStatus??200)
  if(url==='/api/v1/runtime/demo/exchange'){
   const token=JSON.parse(options.body).token
   if(token===badToken)return response({error:{message:'测试令牌无效'}},401)
   if(token===pendingToken)return new Promise(resolve=>pendingExchanges.push({resolve,signal:options.signal}))
   assert.ok(token===firstToken||token===nextToken)
   state.version=token===firstToken?firstVersion:nextVersion
   state.marker=token===firstToken?'first authorization':'new authorization'
   state.value=token===firstToken?42:77
   return response({data:{timezone:'Asia/Shanghai'}})
  }
  if(url==='/api/v1/runtime/demo/scene')return response({data:drawing(state.marker)},200,{'X-Scene-Version':state.version,'X-System-Timezone':'Asia/Shanghai'})
  if(String(url).startsWith('/api/v1/runtime/demo/values?')){
   if(state.deferValues)return new Promise(resolve=>pendingValues.push({resolve,signal:options.signal}))
   return values(state.version,state.value)
  }
  throw Error('unexpected request '+url)
 }
 const host=new Node('root'),app=renderer.createApp(Runtime)
 app.mount(host);await settle()
 const hash=value=>{globalThis.location.hash=value;win.dispatchEvent(new Event('hashchange'))}
 const fire=ms=>{const entry=[...jobs].find(([,job])=>job.ms===ms);assert.ok(entry,`timer ${ms} exists`);jobs.delete(entry[0]);entry[1].fn()}
 const snapshot=(socket,value,version)=>{socket.open();socket.message({op:'snapshot',samples:[sample(value)],streamId:'stream-'+version,seq:1,watermark:1,version})}
 return{host,app,state,calls,sockets,pendingValues,pendingExchanges,replacements,hash,fire,snapshot,async close(){app.unmount();await settle();Object.assign(globalThis,originals)}}
}

test('same-path bad token clears the authorized scene and popup, then a new token restores only its own data',async()=>{
 const f=await mount()
 try{
  const first=f.sockets[0];f.snapshot(first,42,firstVersion);await settle()
  assert.equal(main(f.host).props['data-connection'],'live')
  assert.match(byID(f.host,'runtime-samples').text,/"value":42/)
  byID(f.host,'open-popup').props.onClick();await settle();assert.ok(byID(f.host,'runtime-popup'))
  const lateStream=first.onmessage
  f.hash('#token='+badToken);await nextTick()
  assert.equal(byID(f.host,'runtime-screen'),undefined,'old canvas is cleared before the exchange finishes')
  assert.equal(byID(f.host,'runtime-popup'),undefined)
  assert.ok(first.closeCalls.length)
  await settle();assert.match(text(f.host),/测试令牌无效/)
  assert.equal(byID(f.host,'runtime-screen'),undefined)
  f.hash('#token='+nextToken);await settle()
  const second=f.sockets.at(-1);f.snapshot(second,77,nextVersion);await settle()
  assert.equal(main(f.host).props['data-version'],nextVersion)
  assert.equal(main(f.host).props['data-connection'],'live')
  assert.equal(byID(f.host,'runtime-marker').text,'new authorization')
  lateStream({data:JSON.stringify({op:'snapshot',samples:[sample(999)],streamId:'old',seq:2,watermark:2,version:firstVersion})});await settle()
  assert.match(byID(f.host,'runtime-samples').text,/"value":77/)
  assert.doesNotMatch(text(f.host),/999|测试令牌无效/)
  assert.deepEqual(f.calls.filter(call=>call.url.endsWith('/exchange')).map(call=>JSON.parse(call.options.body).token),[firstToken,badToken,nextToken])
  assert.equal(globalThis.location.hash,'')
 }finally{await f.close()}
})

test('a pending old values request is aborted and its late success cannot overwrite the replacement authorization',async()=>{
 const f=await mount()
 try{
  assert.match(byID(f.host,'runtime-samples').text,/"value":42/)
  f.state.deferValues=true;f.fire(3000);await settle()
  assert.equal(f.pendingValues.length,1)
  const old=f.pendingValues[0]
  f.hash('#token='+badToken);await settle()
  assert.equal(old.signal.aborted,true)
  assert.equal(byID(f.host,'runtime-screen'),undefined)
  f.state.deferValues=false;f.hash('#token='+nextToken);await settle()
  assert.match(byID(f.host,'runtime-samples').text,/"value":77/)
  old.resolve(values(firstVersion,999));await settle()
  assert.equal(main(f.host).props['data-version'],nextVersion)
  assert.match(byID(f.host,'runtime-samples').text,/"value":77/)
  assert.doesNotMatch(text(f.host),/999|版本不匹配/)
 }finally{await f.close()}
})

test('malformed token links revoke the displayed state without falling back to the old cookie; superseded exchanges stay cancelled',async()=>{
 const f=await mount()
 try{
  f.hash('#token='+pendingToken);await settle()
  assert.equal(f.pendingExchanges.length,1)
  assert.equal(byID(f.host,'runtime-screen'),undefined)
  const old=f.pendingExchanges[0]
  f.hash('#token=malformed');await settle()
  assert.equal(old.signal.aborted,true)
  assert.match(text(f.host),/画面令牌格式无效/)
  assert.equal(byID(f.host,'runtime-screen'),undefined)
  old.resolve(response({data:{timezone:'Asia/Shanghai'}}));await settle()
  assert.equal(byID(f.host,'runtime-screen'),undefined)
  assert.match(text(f.host),/画面令牌格式无效/)
  assert.equal(f.calls.filter(call=>call.url.endsWith('/exchange')).length,2,'malformed links are not sent or restored via auth/me')
  f.hash('#token='+nextToken);await settle()
  assert.match(byID(f.host,'runtime-samples').text,/"value":77/)
  f.app.unmount();await settle()
  const requests=f.calls.length
  f.hash('#token='+firstToken);await settle()
  assert.equal(f.calls.length,requests,'unmounted pages must remove the hashchange listener')
 }finally{await f.close()}
})

test('an old exchange cannot erase a newer token fragment before its queued hashchange event runs',async()=>{
 const f=await mount()
 try{
  f.hash('#token='+pendingToken);await settle()
  assert.equal(f.pendingExchanges.length,1)
  // Browser URL mutation and delivery of hashchange are separate steps.
  globalThis.location.hash='#token='+nextToken
  f.pendingExchanges[0].resolve(response({data:{timezone:'Asia/Shanghai'}}));await settle()
  assert.equal(globalThis.location.hash,'#token='+nextToken,'old exchange must not strip the new credential')
  assert.equal(byID(f.host,'runtime-screen'),undefined)
  f.hash('#token='+nextToken);await settle()
  assert.equal(main(f.host).props['data-version'],nextVersion)
  assert.match(byID(f.host,'runtime-samples').text,/"value":77/)
 }finally{await f.close()}
})

test('a display renews without replaying its token or restarting its socket and stops on revocation',async()=>{
 const f=await mount()
 try{
  const first=f.sockets[0];f.snapshot(first,42,firstVersion);await settle()
  for(let hour=0;hour<25;hour++){f.fire(3600000);await settle()}
  const renewals=f.calls.filter(c=>c.url.endsWith('/renew'))
  assert.equal(renewals.length,25)
  assert.ok(renewals.every(c=>c.options.method==='POST'&&!c.options.body))
  assert.equal(f.sockets.length,1)
  assert.equal(main(f.host).props['data-connection'],'live')
  f.state.renewStatus=503;f.fire(3600000);await settle()
  f.state.renewStatus=401;f.fire(60000);await settle()
  assert.equal(byID(f.host,'runtime-screen'),undefined)
  assert.ok(first.closeCalls.length)
 }finally{await f.close()}
})
