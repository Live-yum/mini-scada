import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick} from 'vue'

// Exercise the actual runtime orchestration while replacing only its canvas
// and detail presentation. The server and drawing contracts are tested apart.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const built=await build({entryPoints:[resolve(root,'src/features/runtime/Runtime.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'runtime-interaction',setup(b){
 b.onResolve({filter:/^\.\/RuntimeScene\.vue$/},()=>({path:'scene',namespace:'stub'}))
 b.onResolve({filter:/^\.\/RuntimePointDetail\.vue$/},()=>({path:'detail',namespace:'stub'}))
 b.onLoad({filter:/scene/,namespace:'stub'},()=>({contents:`import {h} from 'vue';export default {emits:['point-select'],render(){return h('button',{id:'shape',onClick:()=>this.$emit('point-select',{objectId:'shape',pointId:'${'b'.repeat(32)}',navigateTarget:'${'c'.repeat(32)}'})},'图元')}}`,loader:'js'}))
 b.onLoad({filter:/detail/,namespace:'stub'},()=>({contents:`import {h} from 'vue';export default {render(){return h('div',{id:'detail'},'测点详情')}}`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=built.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Runtime}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.style={}}addEventListener(){}removeEventListener(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const nodes=n=>[n,...n.children.flatMap(nodes)]
const settle=async()=>{for(let i=0;i<20;i++){await Promise.resolve();await nextTick()}}
const source='a'.repeat(32),point='b'.repeat(32),target='c'.repeat(32),targetVersion='d'.repeat(32)
const response=(body,status=200,headers={})=>({status,ok:status>=200&&status<300,headers:{get:k=>headers[k]??null},json:async()=>body})
function environment(deferred=false){
 const old={fetch:globalThis.fetch,window:globalThis.window,document:globalThis.document,location:globalThis.location}
 const win=new EventTarget(),doc=new EventTarget();doc.visibilityState='visible';globalThis.window=win;globalThis.document=doc
 const paths=[],calls=[];globalThis.location={pathname:'/view/source',search:'',assign:path=>paths.push(path)}
 let resolveNavigation,signal
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'shape',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:20,height:20},style:{},bindings:[{property:'visible',op:'bool',pointIds:[point]}],actions:[{type:'navigate',trigger:'click',targetScreenId:target}]}]}
 const result={versionId:source,objectId:'shape',targetScreenId:target,targetSlug:'destination',targetVersionId:targetVersion}
 globalThis.fetch=async(url,options={})=>{calls.push(String(url));if(url==='/api/v1/auth/me')return response({data:{initialized:true,authenticated:true}});if(url==='/api/v1/runtime/source/scene')return response({data:scene},200,{'X-Scene-Version':source});if(String(url).startsWith('/api/v1/runtime/source/values?'))return response({data:{versionId:source,items:[{pointId:point,quality:'good',value:true,receivedTime:'2026-12-06T00:00:00Z'}]}});if(String(url).startsWith('/api/v1/runtime/source/navigation?')){signal=options.signal;if(deferred)return new Promise(resolve=>{resolveNavigation=()=>resolve(response({data:result}))});return response({data:result})}throw Error(`unexpected ${url}`)}
 return {paths,calls,win,get signal(){return signal},finish:()=>resolveNavigation(),restore:()=>Object.assign(globalThis,old)}
}
const button=(host,label)=>nodes(host).find(n=>n.type==='button'&&n.text===label)

test('a shape with a point and navigation asks which action to take',async()=>{
 const env=environment(),host=new Node('root'),app=renderer.createApp(Runtime)
 try{app.mount(host);await settle();nodes(host).find(n=>n.props.id==='shape').props.onClick();await settle();assert.ok(button(host,'查看测点详情'));assert.ok(button(host,'跳转画面'));assert.equal(env.calls.some(x=>x.includes('/navigation?')),false);button(host,'查看测点详情').props.onClick();await settle();assert.ok(nodes(host).some(n=>n.props.id==='detail'));assert.deepEqual(env.paths,[])}finally{app.unmount();env.restore()}
})

test('navigation uses the checked target and aborts if the source goes offline',async()=>{
 const env=environment(true),host=new Node('root'),app=renderer.createApp(Runtime)
 try{app.mount(host);await settle();nodes(host).find(n=>n.props.id==='shape').props.onClick();await settle();button(host,'跳转画面').props.onClick();await settle();assert.equal(env.signal.aborted,false);env.win.dispatchEvent(new Event('offline'));await settle();assert.equal(env.signal.aborted,true);env.finish();await settle();assert.deepEqual(env.paths,[])}finally{app.unmount();env.restore()}
})

test('navigation opens only the version returned for the selected target',async()=>{
 const env=environment(),host=new Node('root'),app=renderer.createApp(Runtime)
 try{app.mount(host);await settle();nodes(host).find(n=>n.props.id==='shape').props.onClick();await settle();button(host,'跳转画面').props.onClick();await settle();assert.deepEqual(env.paths,[`/view/destination?version=${targetVersion}`])}finally{app.unmount();env.restore()}
})
