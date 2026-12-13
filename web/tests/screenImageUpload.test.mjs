import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {File} from 'node:buffer'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick,ref} from 'vue'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/screens/components/ScreenImageUpload.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'vue-component',setup(b){b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Component}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<12;i++){await Promise.resolve();await nextTick()}}
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')
const click=(root,label)=>{const button=nodes(root,n=>n.type==='button'&&text(n).trim()===label)[0];assert.ok(button);button.props.onClick()}
const pick=(root,file)=>{const input=nodes(root,n=>n.type==='input')[0];assert.ok(input);input.props.onChange({target:{files:[file]}})}
const response=(status,data)=>({ok:status===200,status,json:async()=>data})
const id='a'.repeat(32),other='b'.repeat(32),hash='c'.repeat(64)
const image=new File([new Uint8Array([1,2,3])],'sample.png',{type:'image/png'})
const meta={hash,mime:'image/png',size:3,width:100,height:80}

test('successful upload provides both asset and object references without saving or publishing',async()=>{
 const old=globalThis.fetch,calls=[];globalThis.fetch=async(url,options)=>{calls.push({url,options});return response(200,{data:meta})}
 const host=new Node('root'),app=renderer.createApp(Component,{screenId:id})
 try{
  app.mount(host);pick(host,image);await settle();click(host,'上传图片');await settle()
  assert.equal(calls.length,1);assert.equal(calls[0].url,`/api/v1/screens/${id}/assets`);assert.equal(calls[0].options.method,'POST');assert.equal(calls[0].options.body.get('file').size,3)
  assert.match(text(host),/图片已上传/);assert.match(text(host),/保存草稿/);assert.match(text(host),new RegExp(hash))
  const value=nodes(host,n=>n.type==='textarea')[0].props.value, reference=JSON.parse(value)
  assert.deepEqual(reference.assets,[{hash,mime:'image/png',kind:'image'}]);assert.equal(reference.objects[0].geometry.assetHash,hash);assert.equal(reference.objects[0].type,'image')
 }finally{app.unmount();globalThis.fetch=old}
})

test('invalid files and malformed or failed responses are shown without a reference',async()=>{
 const old=globalThis.fetch;let calls=0
 globalThis.fetch=async()=>{calls++;return response(400,{error:{message:'图片验证失败'}})}
 const host=new Node('root'),app=renderer.createApp(Component,{screenId:id})
 try{
  app.mount(host);pick(host,new File(['bad'],'evil.svg',{type:'image/svg+xml'}));await settle();click(host,'上传图片');await settle();assert.equal(calls,0);assert.match(text(host),/PNG 或 JPEG/)
  pick(host,image);await settle();click(host,'上传图片');await settle();assert.equal(calls,1);assert.match(text(host),/图片验证失败/);assert.equal(nodes(host,n=>n.type==='textarea').length,0)
  globalThis.fetch=async()=>response(200,{data:{...meta,hash:'not-a-hash'}});click(host,'上传图片');await settle();assert.match(text(host),/上传响应无效/);assert.equal(nodes(host,n=>n.type==='textarea').length,0)
 }finally{app.unmount();globalThis.fetch=old}
})

test('switching screens aborts the old upload and ignores a late response',async()=>{
 const old=globalThis.fetch;let finish,signal
 globalThis.fetch=(_url,options)=>{signal=options.signal;return new Promise(resolve=>{finish=resolve})}
 const current=ref(id),host=new Node('root'),app=renderer.createApp({render:()=>h(Component,{screenId:current.value})})
 try{
  app.mount(host);pick(host,image);await settle();click(host,'上传图片');await settle();assert.equal(signal.aborted,false)
  current.value=other;await settle();assert.equal(signal.aborted,true)
  finish(response(200,{data:meta}));await settle();assert.doesNotMatch(text(host),new RegExp(hash));assert.equal(nodes(host,n=>n.type==='textarea').length,0)
  let path;globalThis.fetch=async(url)=>{path=url;return response(200,{data:meta})};pick(host,image);await settle();click(host,'上传图片');await settle();assert.equal(path,`/api/v1/screens/${other}/assets`);assert.match(text(host),new RegExp(hash))
 }finally{app.unmount();globalThis.fetch=old}
})
