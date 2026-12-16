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
const bundle=await build({entryPoints:[resolve(root,'src/features/history/components/HistoryPointPicker.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'vue-picker',setup(b){b.onResolve({filter:/^(?:\.\.\/){3}shared\/api\/client$/},()=>({path:'api',namespace:'test'}));b.onLoad({filter:/.*/,namespace:'test'},()=>({contents:'export function request(...args){return globalThis.__historyPickerRequest(...args)}',loader:'js'}));b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Picker}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.tagName=type.toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}addEventListener(k,fn){this.listeners[k]=fn}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<10;i++){await Promise.resolve();await nextTick()}}
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')
const button=(root,label)=>nodes(root,n=>n.type==='button'&&(n.props['aria-label']===label||text(n).trim()===label))[0]
const click=(root,label)=>{const b=button(root,label);assert.ok(b,`button ${label}`);b.props.onClick()}
const input=(root,value)=>{const el=nodes(root,n=>n.type==='input')[0];el.value=value;el.listeners.input({target:el})}
const point=(id,code,archived=false)=>({id:id.repeat(32),code,name:`测点${code}`,type:'float64',archived})
const page=(items,total,n=1)=>({items,total,page:n,pageSize:20})

test('searches the whole list, selects archived points, and keeps selection on pagination',async()=>{
 const calls=[],selected=ref([]),host=new Node('root')
 globalThis.__historyPickerRequest=async(path)=>{calls.push(path);return path.includes('page=2')?page([point('b','OLD',true)],21,2):page([point('a','CURRENT')],21)}
 const app=renderer.createApp({render:()=>h(Picker,{modelValue:selected.value,'onUpdate:modelValue':value=>{selected.value=value}})})
 try{
  app.mount(host);await settle();assert.match(calls[0],/includeArchived=1/);assert.match(text(host),/CURRENT/)
  click(host,'下一页测点');await settle();assert.match(calls[1],/page=2/);assert.match(text(host),/已归档/)
  const chosenCodes=()=>nodes(host,n=>n.type==='ul'&&n.props['aria-label']==='已选测点代码')[0]
  click(host,'选择');await settle();assert.equal(selected.value[0].code,'OLD');assert.match(text(chosenCodes()),/OLD/)
  input(host,'泵%_');await settle()
  const form=nodes(host,n=>n.type==='form')[0];assert.ok(form,'native search form')
  await form.props.onSubmit({preventDefault(){}});await settle()
  assert.match(calls[2],/q=%E6%B3%B5%25_/);assert.equal(selected.value[0].code,'OLD');assert.match(text(chosenCodes()),/OLD/)
 }finally{app.unmount();delete globalThis.__historyPickerRequest}
})

test('unmount aborts pending request and ignores its late response',async()=>{
 let resolve,signal;globalThis.__historyPickerRequest=(_path,_method,_body,s)=>{signal=s;return new Promise(r=>{resolve=r})}
 const host=new Node('root'),app=renderer.createApp(Picker,{modelValue:[]})
 try{app.mount(host);await settle();assert.equal(signal.aborted,false);app.unmount();assert.equal(signal.aborted,true);resolve(page([point('a','STALE')],1));await settle();assert.doesNotMatch(text(host),/STALE/)}finally{delete globalThis.__historyPickerRequest}
})

test('errors and invalid pages cannot be mistaken for selectable results',async()=>{
 const host=new Node('root');globalThis.__historyPickerRequest=async()=>({items:[{...point('a','INVALID'),archived:'false'}],total:1,page:1,pageSize:20})
 const app=renderer.createApp(Picker,{modelValue:[]})
 try{app.mount(host);await settle();assert.match(text(host),/测点列表响应无效/);assert.doesNotMatch(text(host),/INVALID/);assert.equal(button(host,'选择'),undefined)}finally{app.unmount();delete globalThis.__historyPickerRequest}
})
