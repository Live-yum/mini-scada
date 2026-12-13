import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test,vi } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick,ref} from 'vue'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/runtime/RuntimeActionPopup.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'vue-action-popup',setup(b){b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts'}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Component}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}}addEventListener(){}removeEventListener(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<15;i++){await Promise.resolve();await nextTick()}}
const contents=n=>[n.text,...n.children.map(contents)].join(' ')
const id='a'.repeat(32),version='b'.repeat(32)
const info={id,code:'T1',name:'温度',type:'float64',unit:'℃'}
const response=(status,data)=>({status,ok:status===200,json:async()=>({data})})
const probe={slug:'screen-1',version,objectId:'object / 1'}
const mountWith=async sample=>{
 globalThis.fetch=async()=>response(200,{versionId:version,point:info,sample:{pointId:id,receivedTime:'2026-12-06T00:00:00Z',...sample}})
 const host=new Node('root'),app=renderer.createApp(Component,probe)
 app.mount(host);await settle();return {host,app}
}
test('uncertain popup values are shown with the uncertain quality label',async()=>{
 const old=globalThis.fetch
 try{
  const {host,app}=await mountWith({quality:'uncertain',value:7.5})
  try{const text=contents(host);assert.match(text,/7\.5/,'uncertain 当前值显示为数值');assert.match(text,/不确定/,'保留 uncertain 质量标签')}finally{app.unmount()}
  const bad=await mountWith({quality:'bad',value:42})
  try{const text=contents(bad.host);assert.match(text,/无效/);assert.doesNotMatch(text,/42/,'bad 当前值仍显示占位')}finally{bad.app.unmount()}
  const good=await mountWith({quality:'good',value:42})
  try{const text=contents(good.host);assert.match(text,/42/);assert.match(text,/正常/)}finally{good.app.unmount()}
 }finally{globalThis.fetch=old}
})


test('an open point popup follows live samples and masks dropped or bad values',async()=>{
 const original=globalThis.fetch
 globalThis.fetch=async()=>response(200,{versionId:version,point:info,sample:{pointId:id,quality:'good',value:42}})
 const live=ref({[id]:{quality:'good',value:12.5}})
 const host=new Node('root'),app=renderer.createApp({setup:()=>()=>h(Component,{...probe,samples:live.value})})
 try{
  app.mount(host);await settle()
  assert.match(contents(host),/12\.5/)
  assert.doesNotMatch(contents(host),/42/,'one-time metadata sample must not override live data')
  live.value={[id]:{quality:'good',value:73.75}};await settle()
  assert.match(contents(host),/73\.75/)
  live.value={[id]:{quality:'bad',value:73.75}};await settle()
  assert.match(contents(host),/无效/);assert.doesNotMatch(contents(host),/73\.75/)
  live.value={};await settle()
  assert.match(contents(host),/未知/);assert.doesNotMatch(contents(host),/正常|42|73\.75/)
 }finally{app.unmount();globalThis.fetch=original}
})


test('action-only points use their authorized endpoint repeatedly and mask failures',async()=>{
 const original=globalThis.fetch
 vi.useFakeTimers()
 let value=42,quality='good',receivedTime='2026-12-06T00:00:00Z',failed=false,calls=0
 globalThis.fetch=async()=>{calls++;return failed?response(503,{}):response(200,{versionId:version,point:info,sample:{pointId:id,quality,value,receivedTime}})}
 const host=new Node('root'),app=renderer.createApp(Component,{...probe,samples:{},subscribedPointIds:[]})
 try{
  app.mount(host);await settle();assert.match(contents(host),/42/)
  value=91
  await vi.advanceTimersByTimeAsync(3000);await settle()
  assert.equal(calls,2);assert.match(contents(host),/91/);assert.doesNotMatch(contents(host),/42/)
  quality='uncertain';receivedTime='2026-02-30T00:00:00Z';value=992
  await vi.advanceTimersByTimeAsync(3000);await settle()
  assert.match(contents(host),/未知/);assert.doesNotMatch(contents(host),/992|不确定|正常|91/)
  quality='good';receivedTime='2026-12-06T00:00:00.123456789Z';value=Infinity
  await vi.advanceTimersByTimeAsync(3000);await settle()
  assert.match(contents(host),/未知/);assert.doesNotMatch(contents(host),/Infinity|正常/)
  value=0
  await vi.advanceTimersByTimeAsync(3000);await settle()
  assert.match(contents(host),/当前值 0/);assert.match(contents(host),/正常/)
  failed=true
  await vi.advanceTimersByTimeAsync(3000);await settle()
  assert.match(contents(host),/不可用/);assert.doesNotMatch(contents(host),/正常/)
 }finally{app.unmount();globalThis.fetch=original;vi.useRealTimers()}
})
