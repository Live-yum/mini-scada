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
const bundle=await build({entryPoints:[resolve(root,'src/features/screens/components/ScreenVersions.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'api',setup(b){
 b.onResolve({filter:/^(?:\.\.\/){3}shared\/api\/client$/},()=>({path:'api',namespace:'stub'}))
 b.onLoad({filter:/.*/,namespace:'stub'},()=>({contents:`export const request=(...a)=>globalThis.__versionRequest(...a);export const download=(...a)=>globalThis.__versionDownload(...a)`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async a=>{const d=parse(await readFile(a.path,'utf8'),{filename:a.path}).descriptor;return {contents:compileScript(d,{id:a.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(a.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Component}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={}}}
const renderer=createRenderer({createElement:t=>new Node(t),createText(t){const n=new Node('#text');n.text=t;return n},createComment(t){const n=new Node('#comment');n.text=t;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const nodes=n=>[n,...n.children.flatMap(nodes)], text=n=>[n.text,...n.children.map(text)].join(' ')
const settle=async()=>{for(let i=0;i<12;i++){await Promise.resolve();await nextTick()}}
const version='b'.repeat(32),screen='a'.repeat(32)

test('exports the selected immutable version and rejects a malformed response',async()=>{
 const original={document:globalThis.document,create:URL.createObjectURL,revoke:URL.revokeObjectURL}
 const clicks=[];globalThis.document={createElement:()=>({click(){clicks.push({href:this.href,name:this.download})}})}
 URL.createObjectURL=()=> 'blob:test';URL.revokeObjectURL=()=>{}
 globalThis.__versionRequest=async()=>({screenVersion:1,items:[{id:version,revision:'1',createdMs:1,draft:true,published:false}],nextBefore:null})
 let malformed=false
 globalThis.__versionDownload=async(path,body)=>{assert.equal(path,`/screens/${screen}/export`);assert.deepEqual(body,{versionId:version});return new Blob(['zip'],{type:malformed?'text/plain':'application/zip'})}
 const host=new Node('root'),app=renderer.createApp(Component,{screenId:screen,expectedVersion:1,canRestore:true})
 try{
  app.mount(host);await settle()
  const button=()=>nodes(host).find(n=>n.type==='button'&&text(n).trim()==='导出 ZIP')
  button().props.onClick();await settle();assert.deepEqual(clicks,[{href:'blob:test',name:`screen-${version}.zip`}])
  malformed=true;button().props.onClick();await settle();assert.equal(clicks.length,1);assert.match(text(host),/导出响应不是有效 ZIP 文件/)
  const restore=nodes(host).find(n=>n.type==='button'&&text(n).trim()==='恢复为草稿');assert.equal(restore.props.disabled,false)
 }finally{app.unmount();globalThis.document=original.document;URL.createObjectURL=original.create;URL.revokeObjectURL=original.revoke;delete globalThis.__versionRequest;delete globalThis.__versionDownload}
})

test('unmount aborts a pending export and ignores its late response',async()=>{
 const original={document:globalThis.document,create:URL.createObjectURL,revoke:URL.revokeObjectURL}
 let clicks=0,signal,finish
 globalThis.document={createElement:()=>({click(){clicks++}})};URL.createObjectURL=()=> 'blob:test';URL.revokeObjectURL=()=>{}
 globalThis.__versionRequest=async()=>({screenVersion:1,items:[{id:version,revision:'1',createdMs:1,draft:true,published:false}],nextBefore:null})
 globalThis.__versionDownload=(_path,_body,s)=>{signal=s;return new Promise(resolve=>{finish=resolve})}
 const host=new Node('root'),app=renderer.createApp(Component,{screenId:screen,expectedVersion:1,canRestore:true})
 try{
  app.mount(host);await settle()
  nodes(host).find(n=>n.type==='button'&&text(n).trim()==='导出 ZIP').props.onClick();await settle()
  app.unmount();assert.equal(signal.aborted,true)
  finish(new Blob(['zip'],{type:'application/zip'}));await settle();assert.equal(clicks,0)
 }finally{globalThis.document=original.document;URL.createObjectURL=original.create;URL.revokeObjectURL=original.revoke;delete globalThis.__versionRequest;delete globalThis.__versionDownload}
})
