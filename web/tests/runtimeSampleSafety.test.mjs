import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,nextTick} from 'vue'

// Mount the production runtime with its real request gate and quality handling.
// The visual canvas is replaced by a prop observer; no browser or network is used.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const built=await build({entryPoints:[resolve(root,'src/features/runtime/Runtime.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'runtime-sample-test',setup(b){
 b.onResolve({filter:/^\.\/RuntimeScene\.vue$/},()=>({path:'scene',namespace:'stub'}))
 b.onLoad({filter:/.*/,namespace:'stub'},()=>({contents:`export default {props:['scene','samples'],render(){globalThis.__runtimeTestSamples=this.samples;return null}}`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const source=await readFile(args.path,'utf8'),d=parse(source,{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts'}})
}}]})
const code=built.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Runtime}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node {constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}} addEventListener(){} removeEventListener(){}}
const renderer=createRenderer({
 createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},
 setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},
 insert(n,parent,anchor){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=parent;const i=anchor?parent.children.indexOf(anchor):-1;if(i<0)parent.children.push(n);else parent.children.splice(i,0,n)},
 remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,key,_old,value){n.props[key]=value},
})
const settle=async()=>{for(let i=0;i<20;i++){await Promise.resolve();await nextTick()}}

test('runtime accepts only bound, well-formed samples and clears them on reconnect',async()=>{
 const original={window:globalThis.window,document:globalThis.document,location:globalThis.location,fetch:globalThis.fetch,samples:globalThis.__runtimeTestSamples,now:Date.now,parse:Date.parse}
 let clock=1_000_000;Date.now=()=>clock
 const win=new EventTarget(),doc=new EventTarget();doc.visibilityState='visible';globalThis.window=win;globalThis.document=doc;globalThis.location={pathname:'/view/test'}
 const id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',version='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',other='cccccccccccccccccccccccccccccccc'
 const scene={schemaVersion:1,canvas:{width:100,height:100},objects:[{bindings:[{pointIds:[id]}]}]}
 const good={pointId:id,value:false,quality:'good',receivedTime:'2028-02-29T13:15:00.123456789+05:30'}
 let receiptParses=0
 Date.parse=value=>{if(value===good.receivedTime)receiptParses++;return original.parse(value)}
 const response=(status,data)=>({status,ok:status===200,headers:{get:key=>key==='X-Scene-Version'?version:null},json:async()=>data})
 let nextItems=[good],pending=false,resolveValues
 globalThis.fetch=async(url)=>{
  if(url==='/api/v1/auth/me')return response(200,{data:{initialized:true,authenticated:true}})
  if(url.endsWith('/scene'))return response(200,{data:scene})
  if(url.includes('/values?')){if(pending)return new Promise(resolve=>{resolveValues=resolve});return response(200,{data:{versionId:version,items:nextItems}})}
  throw Error(`unexpected request ${url}`)
 }
 const host=new Node('root'),app=renderer.createApp(Runtime)
 try{
  app.mount(host);await settle()
  assert.deepEqual(globalThis.__runtimeTestSamples[id],good)
  assert.equal(receiptParses,1,'the normalized receipt does not need to be parsed again in the runtime')
  nextItems=[{...good,receivedTime:'invalid'}];win.dispatchEvent(new Event('focus'));await settle()
  assert.deepEqual(globalThis.__runtimeTestSamples[id],{pointId:id,quality:'unknown',value:null,rawQuality:'invalid_received_time'})
  for(const receivedTime of ['0','2026-02-30T00:00:00Z','2026-12-06','2026-12-06T25:00:00Z']){nextItems=[{...good,receivedTime}];win.dispatchEvent(new Event('focus'));await settle();assert.equal(globalThis.__runtimeTestSamples[id].quality,'unknown')}
  nextItems=[{...good,quality:'alien'}];win.dispatchEvent(new Event('focus'));await settle();assert.equal(globalThis.__runtimeTestSamples[id].quality,'unknown')
  nextItems=[{...good,pointId:other}];win.dispatchEvent(new Event('focus'));await settle();assert.deepEqual(globalThis.__runtimeTestSamples,{})
  nextItems=[good,good];win.dispatchEvent(new Event('focus'));await settle();assert.deepEqual(globalThis.__runtimeTestSamples,{})
  nextItems=[good];win.dispatchEvent(new Event('focus'));await settle();assert.equal(globalThis.__runtimeTestSamples[id].quality,'good')
  pending=true;win.dispatchEvent(new Event('focus'));await settle();clock+=10001;resolveValues(response(200,{data:{versionId:version,items:[good]}}));await settle();assert.deepEqual(globalThis.__runtimeTestSamples,{})
  pending=false;win.dispatchEvent(new Event('focus'));await settle();assert.equal(globalThis.__runtimeTestSamples[id].quality,'good')
  pending=true;win.dispatchEvent(new Event('focus'));await settle();assert.deepEqual(globalThis.__runtimeTestSamples,{})
  win.dispatchEvent(new Event('offline'));await settle();resolveValues(response(200,{data:{versionId:version,items:[good]}}));await settle();assert.deepEqual(globalThis.__runtimeTestSamples,{})
  pending=false;win.dispatchEvent(new Event('online'));await settle();assert.equal(globalThis.__runtimeTestSamples[id].quality,'good')
 }finally{app.unmount();Date.now=original.now;Date.parse=original.parse;Object.assign(globalThis,{window:original.window,document:original.document,location:original.location,fetch:original.fetch,__runtimeTestSamples:original.samples})}
})
