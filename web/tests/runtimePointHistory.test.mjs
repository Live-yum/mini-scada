import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick} from 'vue'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/runtime/RuntimePointHistory.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'vue-history',setup(b){b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts'}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:History}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}}addEventListener(){}removeEventListener(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<15;i++){await Promise.resolve();await nextTick()}}
const contents=n=>[n.text,...n.children.map(contents)].join(' ')
const point='a'.repeat(32),version='b'.repeat(32),other='c'.repeat(32),start=1700000000000,end=start+3600000
const data={versionId:version,pointId:point,startMs:start,endMs:end,truncated:false,samples:[{timeMs:start,value:42,quality:'good'},{timeMs:start+1000,value:999999,quality:'stale'}]}
const response=(status,data)=>({status,ok:status===200,json:async()=>({data})})
const props={slug:'screen-1',version,objectId:'object / 1',pointId:point,pointType:'float64'}

test('history requests only the object and masks bad/stale values',async()=>{
 const old=globalThis.fetch,calls=[],host=new Node('root')
 globalThis.fetch=async(url,options)=>{calls.push({url:String(url),options});return response(200,data)}
 const app=renderer.createApp(History,props)
 try{
  app.mount(host);await settle();const url=new URL(calls[0].url,'http://localhost')
  assert.equal(url.pathname,'/api/v1/runtime/screen-1/history');assert.deepEqual([...url.searchParams.keys()].sort(),['objectId','version']);assert.equal(url.searchParams.get('objectId'),props.objectId)
  assert.match(contents(host),/42/);assert.match(contents(host),/过期/);assert.doesNotMatch(contents(host),/999999/)
 }finally{app.unmount();globalThis.fetch=old}
})
test('uncertain history rows show the value with their own quality label',async()=>{
 const old=globalThis.fetch,host=new Node('root')
 const uncertain={...data,samples:[{timeMs:start,value:7.5,quality:'uncertain'},{timeMs:start+1000,value:999999,quality:'bad'}]}
 globalThis.fetch=async()=>response(200,uncertain)
 const app=renderer.createApp(History,props)
 try{
  app.mount(host);await settle();const text=contents(host)
  assert.match(text,/7\.5/,'uncertain 历史值显示为数值');assert.match(text,/不确定/,'保留 uncertain 质量标签')
  assert.doesNotMatch(text,/999999/,'bad 值仍显示占位')
 }finally{app.unmount();globalThis.fetch=old}
})
test('truncated results explicitly identify the earliest records in the window',async()=>{
 const old=globalThis.fetch,host=new Node('root')
 globalThis.fetch=async()=>response(200,{...data,truncated:true,samples:Array.from({length:200},(_,i)=>({timeMs:start+i,value:i,quality:'good'}))})
 const app=renderer.createApp(History,props)
 try{app.mount(host);await settle();assert.match(contents(host),/最早的 200 条/)}finally{app.unmount();globalThis.fetch=old}
})
test('mismatched responses are rejected and disposal aborts late reads',async()=>{
 const old=globalThis.fetch,host=new Node('root');globalThis.fetch=async()=>response(200,{...data,pointId:other})
 let app=renderer.createApp(History,props)
 try{app.mount(host);await settle();assert.match(contents(host),/不一致/);assert.doesNotMatch(contents(host),/999999/)}finally{app.unmount()}
 let signal,resolveRequest
 globalThis.fetch=(_url,options)=>{signal=options.signal;return new Promise(resolve=>{resolveRequest=resolve})}
 const second=new Node('root');app=renderer.createApp(History,props)
 try{app.mount(second);await settle();app.unmount();assert.equal(signal.aborted,true);resolveRequest(response(200,data));await settle();assert.doesNotMatch(contents(second),/42/)}finally{globalThis.fetch=old}
})
test('expired or invalidated scope is reported to the parent',async()=>{
 const old=globalThis.fetch
 try{for(const [status,event] of [[401,'expired'],[404,'invalidated'],[409,'invalidated']]){
  const events=[],host=new Node('root');globalThis.fetch=async()=>response(status,{})
  const app=renderer.createApp({render:()=>h(History,{...props,onExpired:()=>events.push('expired'),onInvalidated:()=>events.push('invalidated')})})
  app.mount(host);await settle();assert.deepEqual(events,[event]);app.unmount()
 }}finally{globalThis.fetch=old}
})
