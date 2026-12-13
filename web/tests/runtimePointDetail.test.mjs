import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick,ref} from 'vue'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/runtime/RuntimePointDetail.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'vue-detail',setup(b){b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts'}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Detail}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}}focus(){}addEventListener(){}removeEventListener(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<15;i++){await Promise.resolve();await nextTick()}}
const contents=n=>[n.text,...n.children.map(contents)].join(' ')
const id='a'.repeat(32),version='b'.repeat(32),other='c'.repeat(32)
const info={id,code:'T1',name:'温度',type:'float64',unit:'℃'}
const response=(status,data)=>({status,ok:status===200,json:async()=>({data})})
const sample={pointId:id,quality:'good',value:42,receivedTime:'2026-12-06T00:00:00Z'}

test('detail requests only the scene object and renders live quality safely',async()=>{
 const oldFetch=globalThis.fetch,calls=[]
 globalThis.fetch=async(url,options)=>{calls.push({url:String(url),options});return response(200,{versionId:version,point:info,sample})}
 const live=ref(sample),host=new Node('root'),app=renderer.createApp({render:()=>h(Detail,{slug:'test',version,objectId:'object / 1',pointId:id,sample:live.value})})
 try{
  app.mount(host);await settle()
  const request=new URL(calls[0].url,'http://localhost')
  assert.equal(request.pathname,'/api/v1/runtime/test/point')
  assert.deepEqual([...request.searchParams.keys()].sort(),['objectId','version'])
  assert.equal(request.searchParams.get('objectId'),'object / 1');assert.equal(request.searchParams.get('version'),version)
  assert.match(contents(host),/温度/);assert.match(contents(host),/42/);assert.match(contents(host),/℃/);assert.match(contents(host),/正常/)
  live.value={...sample,quality:'uncertain',value:7.5};await settle()
  assert.match(contents(host),/7\.5/,'uncertain value is displayable');assert.match(contents(host),/不确定/,'uncertain keeps its own quality label')
  live.value={...sample,quality:'bad',value:42};await settle()
  assert.match(contents(host),/无效/);assert.doesNotMatch(contents(host),/42/,'non-good value cannot remain visible')
 }finally{app.unmount();globalThis.fetch=oldFetch}
})
test('mismatched response is rejected, and close aborts late requests',async()=>{
 const oldFetch=globalThis.fetch,host=new Node('root')
 globalThis.fetch=async()=>response(200,{versionId:version,point:{...info,id:other},sample})
 let app=renderer.createApp(Detail,{slug:'test',version,objectId:'x',pointId:id,sample})
 try{app.mount(host);await settle();assert.match(contents(host),/不一致/);assert.doesNotMatch(contents(host),/温度/)}finally{app.unmount()}
 let signal,resolveRequest
 globalThis.fetch=(_url,options)=>{signal=options.signal;return new Promise(resolve=>{resolveRequest=resolve})}
 const host2=new Node('root');app=renderer.createApp(Detail,{slug:'test',version,objectId:'x',pointId:id,sample})
 try{app.mount(host2);await settle();assert.equal(signal.aborted,false);app.unmount();assert.equal(signal.aborted,true);resolveRequest(response(200,{versionId:version,point:info,sample}));await settle();assert.doesNotMatch(contents(host2),/温度/)}finally{globalThis.fetch=oldFetch}
})
test('expired session and version conflicts are surfaced to the parent',async()=>{
 const oldFetch=globalThis.fetch
 try{for(const [status,event] of [[401,'expired'],[409,'invalidated']]){
  const events=[],host=new Node('root');globalThis.fetch=async()=>response(status,{})
  const app=renderer.createApp({render:()=>h(Detail,{slug:'test',version,objectId:'x',pointId:id,sample,onExpired:()=>events.push('expired'),onInvalidated:()=>events.push('invalidated')})})
  app.mount(host);await settle();assert.deepEqual(events,[event]);app.unmount()
 }}finally{globalThis.fetch=oldFetch}
})
