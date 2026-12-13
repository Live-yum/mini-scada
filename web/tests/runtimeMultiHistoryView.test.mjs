import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,nextTick} from 'vue'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/runtime/RuntimeMultiHistory.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'vue-multi-history',setup(b){b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts'}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Component}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}}addEventListener(){}removeEventListener(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<15;i++){await Promise.resolve();await nextTick()}}
const contents=n=>[n.text,...n.children.map(contents)].join(' ')
const version='b'.repeat(32),pointId='a'.repeat(32),start=1700000000000,end=start+3600000
const info={id:pointId,code:'T1',name:'温度',type:'float64',unit:'℃'}
const response=(status,data)=>({status,ok:status===200,json:async()=>({data})})
const payload=samples=>({versionId:version,startMs:start,endMs:end,points:[{point:info,samples,truncated:false}]})
test('uncertain multi-history rows show the value with their own quality label',async()=>{
 const old=globalThis.fetch,host=new Node('root')
 globalThis.fetch=async()=>response(200,payload([{timeMs:start,value:7.5,quality:'uncertain'},{timeMs:start+1,value:999999,quality:'bad'}]))
 const app=renderer.createApp(Component,{slug:'screen-1',version,objectId:'object / 1'})
 try{
  app.mount(host);await settle();const text=contents(host)
  assert.match(text,/7\.5/,'uncertain 历史值显示为数值');assert.match(text,/不确定/,'保留 uncertain 质量标签')
  assert.doesNotMatch(text,/999999/,'bad 历史值仍显示占位')
 }finally{app.unmount();globalThis.fetch=old}
})
