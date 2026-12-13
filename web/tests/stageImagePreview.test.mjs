import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,nextTick} from 'vue'

// Exercise the import page itself; only the canvas and API are replaced.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/screens/pages/Screens.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[elementPlusStub,{name:'staged-preview',setup(b){
 b.onResolve({filter:/^vue-router$/},()=>({path:'router',namespace:'stub'}))
 b.onResolve({filter:/^(?:\.\.\/)+(?:shared\/)?api\/client$/},()=>({path:'api',namespace:'stub'}))
 b.onResolve({filter:/shared\/scene\/renderer\/ScenePreview\.vue$/},()=>({path:'preview',namespace:'stub'}))
 b.onResolve({filter:/^\.\.\/\.\.\/features\/(?:screens\/(?:editor\/components\/(?:SceneEditor|SceneNavigationEditor|SceneImageInserter)|components\/(?:ScreenVersions|ScreenImageUpload))|imports\/components\/(?:ImportCandidates|ManualBinding))\.vue$/},()=>({path:'empty',namespace:'stub'}))
 b.onLoad({filter:/.*/,namespace:'stub'},args=>({contents:args.path==='router'?`export function useRouter(){return {beforeEach(){return ()=>{}}}}`:args.path==='api'?`export function request(...args){return globalThis.__stageRequest(...args)}; export function upload(...args){return globalThis.__stageUpload(...args)}`:args.path==='preview'?`import {h} from 'vue';export default {props:['scene','assetScope'],render(){return h('div',{id:'stage-preview','data-scope':JSON.stringify(this.assetScope),'data-scene':JSON.stringify(this.scene)})}}`:`export default {render(){return null}}`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Screens}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.tagName=type.toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}get options(){return this.children.filter(c=>c.type==='option')}addEventListener(k,fn){(this.listeners[k]??=[]).push(fn)}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v;if(k==='value')n.value=v}})
const nodes=n=>[n,...n.children.flatMap(nodes)]
const text=n=>[n.text,...n.children.map(text)].join(' ')
const settle=async()=>{for(let i=0;i<16;i++){await Promise.resolve();await nextTick()}}
const button=(host,label)=>nodes(host).find(n=>n.type==='button'&&text(n).trim()===label)
const batchA='a'.repeat(32),batchB='b'.repeat(32),screen='c'.repeat(32)
const response=id=>({id,version:1,diagnostics:[],screens:[{id:screen,sourcePath:'one.json',name:'one',objectCount:1,diagnostics:[],scene:{canvas:{width:10,height:10},objects:[]}}]})

test('a staged preview is bound to its batch and screen, including after switching batches',async()=>{
 const old={window:globalThis.window,document:globalThis.document,confirm:globalThis.confirm}
 globalThis.window={addEventListener(){},removeEventListener(){}};globalThis.document={};globalThis.confirm=()=>true
 let uploads=0
 globalThis.__stageRequest=async path=>path==='/screens'||path.startsWith('/screens?')?{items:[],total:0,page:1,pageSize:200}:path==='/screens/folders'?{items:[],total:0}:path==='/imports'?{items:[]}:Promise.reject(Error(`unexpected ${path}`))
 globalThis.__stageUpload=async path=>{assert.equal(path,'/imports/stage');return response(++uploads===1?batchA:batchB)}
 const host=new Node('root'),app=renderer.createApp(Screens)
 try{
  app.mount(host);await settle()
  const file=nodes(host).find(n=>n.type==='input'&&n.props.type==='file')
  for(const batch of [batchA,batchB]){
   file.props.onChange({target:{files:[new File(['x'],'one.json')]}});await settle()
   button(host,'准备导入').props.onClick();await settle()
   const preview=nodes(host).find(n=>n.props.id==='stage-preview')
   assert.deepEqual(JSON.parse(preview.props['data-scope']),{kind:'stage',key:screen,version:batch})
  }
  assert.doesNotMatch(text(host),/恢复的暂存批次目前只显示诊断/)
 }finally{app.unmount();Object.assign(globalThis,old);delete globalThis.__stageRequest;delete globalThis.__stageUpload}
})

test('restored previews load on demand and ignore the previous batch response',async()=>{
 const old={window:globalThis.window,document:globalThis.document,confirm:globalThis.confirm}
 globalThis.window={addEventListener(){},removeEventListener(){}};globalThis.document={};globalThis.confirm=()=>true
 const pending=[]
 globalThis.__stageRequest=(path,_method,_body,signal)=>{
  if(path==='/screens'||path.startsWith('/screens?'))return Promise.resolve({items:[],total:0,page:1,pageSize:200})
  if(path==='/screens/folders')return Promise.resolve({items:[],total:0})
  if(path==='/imports')return Promise.resolve({items:[{id:batchA,kind:'HT',createdMs:1},{id:batchB,kind:'HT',createdMs:2}]})
  if(path===`/imports/${batchA}`||path===`/imports/${batchB}`){const data=response(path.endsWith(batchA)?batchA:batchB);delete data.screens[0].scene;return Promise.resolve(data)}
  if(path.endsWith('/scene'))return new Promise(resolve=>pending.push({path,signal,resolve}))
  return Promise.reject(Error(`unexpected ${path}`))
 }
 globalThis.__stageUpload=async()=>{throw Error('unexpected upload')}
 const host=new Node('root'),app=renderer.createApp(Screens)
 try{
  app.mount(host);await settle()
  const choose=id=>{const b=nodes(host).find(n=>n.type==='button'&&text(n).includes(id.slice(0,8)));assert.ok(b);b.props.onClick()}
  const open=()=>{const d=nodes(host).find(n=>n.type==='details'&&text(n).includes('查看静态预览'));assert.ok(d);d.props.onToggle({currentTarget:{open:true}})}
  choose(batchA);await settle();assert.equal(pending.length,0);open();await settle()
  assert.equal(pending.length,1);assert.equal(pending[0].path,`/imports/${batchA}/screens/${screen}/scene`)
  choose(batchB);await settle();assert.equal(pending[0].signal.aborted,true)
  open();await settle();assert.equal(pending.length,2)
  pending[1].resolve({scene:{marker:'new'}});await settle()
  let preview=nodes(host).find(n=>n.props.id==='stage-preview')
  assert.deepEqual(JSON.parse(preview.props['data-scope']),{kind:'stage',key:screen,version:batchB})
  pending[0].resolve({scene:{marker:'old'}});await settle()
  preview=nodes(host).find(n=>n.props.id==='stage-preview')
  assert.deepEqual(JSON.parse(preview.props['data-scope']),{kind:'stage',key:screen,version:batchB})
  assert.deepEqual(JSON.parse(preview.props['data-scene']),{marker:'new'})
  let details=nodes(host).find(n=>n.type==='details'&&text(n).includes('查看静态预览'))
  details.props.onToggle({currentTarget:{open:false}});await settle();open();await settle()
  assert.equal(pending.length,3)
  details=nodes(host).find(n=>n.type==='details'&&text(n).includes('查看静态预览'))
  details.props.onToggle({currentTarget:{open:false}});await settle();assert.equal(pending[2].signal.aborted,true)
  pending[2].resolve({scene:{marker:'closed'}});await settle()
  assert.equal(nodes(host).some(n=>n.props.id==='stage-preview'),false)
 }finally{app.unmount();Object.assign(globalThis,old);delete globalThis.__stageRequest;delete globalThis.__stageUpload}
})
