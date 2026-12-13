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
const bundle=await build({entryPoints:[resolve(root,'src/features/screens/editor/bindings/ManualBinding.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'binding-ui',setup(b){
 b.onResolve({filter:/^(?:\.\.\/)+shared\/api\/client$/},()=>({path:'api',namespace:'test'}))
 b.onLoad({filter:/.*/,namespace:'test'},()=>({contents:'export function request(...args){return globalThis.__manualRemovalRequest(...args)}',loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Manual}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.tagName=type.toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}get options(){return this.children.filter(c=>c.type==='option')}addEventListener(k,fn){this.listeners[k]=fn}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v;if(k==='value')n.value=v}})
const settle=async()=>{for(let i=0;i<15;i++){await Promise.resolve();await nextTick()}}
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')
const button=(root,label)=>nodes(root,n=>n.type==='button'&&text(n).trim()===label)[0]
function choose(node,value){for(const option of node.options)option.selected=option.value===value;node.listeners.change({target:node})}
const screenId='b'.repeat(32),pointId='a'.repeat(32),nextVersion='c'.repeat(32)
const binding={property:'text',op:'identity',pointIds:[pointId],params:{}}
const scene={objects:[{id:'label',type:'text',geometry:{},bindings:[binding]}]}

async function open(options={}){
 const state={calls:[],pointCalls:[],events:[],disabled:ref(!!options.disabled),scene:ref(options.scene||scene),confirm:options.confirm??true}
 globalThis.confirm=()=>state.confirm
 globalThis.__manualRemovalRequest=async(path,method,body,signal)=>{
  if(path.startsWith('/points?')){state.pointCalls.push({path,signal});return options.pointRespond ? options.pointRespond(path,signal) : {items:[],total:0,page:1,pageSize:100}}
  state.calls.push({path,method,body,signal});return options.respond ? options.respond(signal) : {screenId,versionId:nextVersion,screenVersion:3}
 }
 const host=new Node('root'),app=renderer.createApp({render:()=>h(Manual,{screenId,expectedVersion:2,scene:state.scene.value,disabled:state.disabled.value,onSaved:v=>state.events.push(['saved',v]),onUncertain:v=>state.events.push(['uncertain',v]),onBusyChange:v=>state.events.push(['busy',v])})})
 app.mount(host);await settle()
 return {state,host,app,close(){app.unmount();delete globalThis.__manualRemovalRequest;delete globalThis.confirm}}
}
async function chooseBinding(host){let selects=nodes(host,n=>n.type==='select');choose(selects[0],'label');await settle();selects=nodes(host,n=>n.type==='select');choose(selects[selects.length-1],'text');await settle()}

test('shows full binding before confirmation and posts only the selected saved version',async()=>{
 const fixture=await open({confirm:false})
 try{
  await chooseBinding(fixture.host)
  const preview=nodes(fixture.host,n=>n.type==='textarea'&&n.props['aria-label']==='待移除绑定内容')[0]
  assert.deepEqual(JSON.parse(preview.props.value),binding)
  button(fixture.host,'确认移除此绑定').props.onClick();await settle();assert.equal(fixture.state.calls.length,0)
  fixture.state.confirm=true;button(fixture.host,'确认移除此绑定').props.onClick();await settle()
  assert.equal(fixture.state.calls.length,1);assert.equal(fixture.state.calls[0].path,`/screens/${screenId}/bindings/remove`)
  assert.deepEqual(fixture.state.calls[0].body,{expectedVersion:2,objectId:'label',property:'text'})
  assert.deepEqual(fixture.state.events.map(x=>x[0]),['busy','saved','busy'])
 }finally{fixture.close()}
})

test('ambiguous binding and unsaved/uncertain parent state keep removal disabled',async()=>{
 const ambiguous={objects:[{...scene.objects[0],bindings:[binding,{...binding,property:'value'}]}]}
 let fixture=await open({scene:ambiguous})
 try{await chooseBinding(fixture.host);assert.match(text(fixture.host),/语义重复/);assert.equal(button(fixture.host,'确认移除此绑定').props.disabled,true);assert.equal(fixture.state.calls.length,0)}finally{fixture.close()}
 fixture=await open()
 try{await chooseBinding(fixture.host);fixture.state.disabled.value=true;await settle();assert.equal(button(fixture.host,'确认移除此绑定').props.disabled,true);button(fixture.host,'确认移除此绑定').props.onClick();await settle();assert.equal(fixture.state.calls.length,0)}finally{fixture.close()}
})

test('timeout marks removal uncertain and never reports a successful save',async()=>{
 const oldSetTimeout=globalThis.setTimeout
 globalThis.setTimeout=(fn,ms,...args)=>ms===30000?oldSetTimeout(fn,0,...args):oldSetTimeout(fn,ms,...args)
 const fixture=await open({respond:()=>new Promise(()=>{})})
 try{
  await chooseBinding(fixture.host);button(fixture.host,'确认移除此绑定').props.onClick()
  await new Promise(resolve=>oldSetTimeout(resolve,20));await settle()
  assert.match(text(fixture.host),/移除请求超时.*结果可能已提交/)
  assert.deepEqual(fixture.state.events.map(x=>x[0]),['busy','uncertain','busy']);assert.equal(fixture.state.calls[0].signal.aborted,true)
 }finally{fixture.close();globalThis.setTimeout=oldSetTimeout}
})

test('searches all active points by alias, paginates the query, and binds only the selected result',async()=>{
 const makePoint=(id,name)=>({id:id.repeat(32),name,code:`CODE-${id}`,type:'bool',connectionId:'connection',archived:false})
 const fixture=await open({pointRespond:path=>{const q=new URL(path,'http://local').searchParams,n=Number(q.get('page'));return{items:[q.get('q')?makePoint(n===1?'b':'c','同名测点'):makePoint('a','旧测点')],total:q.get('q')?101:1,page:n,pageSize:100}}})
 try{
  const selectPoint=()=>nodes(fixture.host,n=>n.type==='select').find(n=>n.options.some(o=>o.value===pointId))||nodes(fixture.host,n=>n.type==='select').find(n=>n.options.some(o=>o.value==='b'.repeat(32)||o.value==='c'.repeat(32)))
  choose(nodes(fixture.host,n=>n.type==='select')[0],'label');choose(selectPoint(),pointId);await settle()
  assert.equal(button(fixture.host,'确认添加绑定').props.disabled,false)
  const input=nodes(fixture.host,n=>n.type==='input')[0];input.value='泵%_';input.listeners.input({target:input});await settle()
  const form=nodes(fixture.host,n=>n.type==='form')[0];await form.props.onSubmit({preventDefault(){}});await settle()
  let q=new URL(fixture.state.pointCalls.at(-1).path,'http://local').searchParams
  assert.equal(q.get('q'),'泵%_');assert.equal(q.get('page'),'1');assert.equal(button(fixture.host,'确认添加绑定').props.disabled,true)
  assert.doesNotMatch(text(fixture.host),/旧测点/);assert.match(text(fixture.host),/CODE-b/)
  await button(fixture.host,'下一页测点').props.onClick();await settle();q=new URL(fixture.state.pointCalls.at(-1).path,'http://local').searchParams
  assert.equal(q.get('q'),'泵%_');assert.equal(q.get('page'),'2');assert.doesNotMatch(text(fixture.host),/CODE-b/)
  choose(selectPoint(),'c'.repeat(32));await settle();assert.equal(button(fixture.host,'确认添加绑定').props.disabled,false)
  await button(fixture.host,'确认添加绑定').props.onClick();await settle()
  assert.equal(fixture.state.calls[0].body.pointId,'c'.repeat(32));assert.equal(fixture.state.calls[0].body.objectId,'label')
 }finally{fixture.close()}
})

test('failed or malformed search clears old selectable results and never enables binding',async()=>{
 let malformed=false
 const fixture=await open({pointRespond:path=>{const q=new URL(path,'http://local').searchParams;if(!q.get('q'))return{items:[{id:pointId,name:'旧测点',code:'OLD',type:'bool',connectionId:'c',archived:false}],total:1,page:1,pageSize:100};if(malformed)return{items:[{id:pointId,name:'归档点',code:'BAD',type:'bool',connectionId:'c',archived:true}],total:1,page:1,pageSize:100};throw Error('搜索失败')}})
 try{
  const input=nodes(fixture.host,n=>n.type==='input')[0],form=nodes(fixture.host,n=>n.type==='form')[0]
  input.value='别名';input.listeners.input({target:input});await settle();await form.props.onSubmit({preventDefault(){}});await settle()
  assert.match(text(fixture.host),/搜索失败/);assert.doesNotMatch(text(fixture.host),/旧测点/);assert.equal(button(fixture.host,'确认添加绑定').props.disabled,true)
  malformed=true;await form.props.onSubmit({preventDefault(){}});await settle()
  assert.match(text(fixture.host),/测点列表响应无效/);assert.doesNotMatch(text(fixture.host),/归档点/)
  input.value='泵'.repeat(41);input.listeners.input({target:input});await settle();const calls=fixture.state.pointCalls.length
  await form.props.onSubmit({preventDefault(){}});await settle();assert.equal(fixture.state.pointCalls.length,calls);assert.match(text(fixture.host),/搜索条件不能超过 120 字节/)
 }finally{fixture.close()}
})

test('unmount aborts an in-flight point search and discards a late result',async()=>{
 let finish,signal
 const fixture=await open({pointRespond:(path,s)=>{if(!new URL(path,'http://local').searchParams.get('q'))return{items:[],total:0,page:1,pageSize:100};signal=s;return new Promise(resolve=>{finish=resolve})}})
 const input=nodes(fixture.host,n=>n.type==='input')[0],form=nodes(fixture.host,n=>n.type==='form')[0]
 input.value='别名';input.listeners.input({target:input});await settle();form.props.onSubmit({preventDefault(){}});await settle()
 assert.equal(signal.aborted,false);fixture.close();assert.equal(signal.aborted,true)
 finish({items:[{id:pointId,name:'迟到点',code:'LATE',type:'bool',connectionId:'c',archived:false}],total:1,page:1,pageSize:100});await settle()
 assert.doesNotMatch(text(fixture.host),/迟到点/);assert.equal(fixture.state.calls.length,0)
})
