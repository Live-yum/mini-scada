import {elementPlusStub} from './helpers/elementPlusStub.mjs'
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
const fake={
 'echarts/core':'export function use(){} export function init(){return {setOption(option){globalThis.__historyChart=option},resize(){},dispose(){}}}',
 'echarts/charts':'export const LineChart={}',
 'echarts/components':'export const GridComponent={},TooltipComponent={},DataZoomComponent={},LegendComponent={},AxisPointerComponent={}',
 'echarts/renderers':'export const CanvasRenderer={}',
 'api':'export class ApiError extends Error{} export function request(...args){return globalThis.__historyQueryRequest(...args)} export function download(){throw Error("unexpected download")}',
 'picker':`import {h} from 'vue';export default {props:['modelValue','disabled'],emits:['update:modelValue'],render(){return h('button',{type:'button',onClick:()=>this.$emit('update:modelValue',[globalThis.__historySelectedPoint||{id:'a'.repeat(32),code:'OLD',name:'旧测点',type:'float64',archived:true}])},'选择归档测点')}}`,
 'groups':`export default {render(){return null}}`,
}
const bundle=await build({entryPoints:[resolve(root,'src/features/history/components/History.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[elementPlusStub,{name:'history-test',setup(b){b.onResolve({filter:/^echarts\//},args=>({path:args.path,namespace:'test'}));b.onResolve({filter:/^\.\.\/\.\.\/\.\.\/shared\/api\/client$/},()=>({path:'api',namespace:'test'}));b.onResolve({filter:/^\.\/HistoryPointPicker\.vue$/},()=>({path:'picker',namespace:'test'}));b.onResolve({filter:/^\.\/TrendGroupList\.vue$/},()=>({path:'groups',namespace:'test'}));b.onLoad({filter:/.*/,namespace:'test'},args=>({contents:fake[args.path],loader:'js'}));b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:History}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.tagName=type.toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}get options(){return this.children.filter(c=>c.type==='option')}addEventListener(k,fn){this.listeners[k]=fn}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<12;i++){await Promise.resolve();await nextTick()}}
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')

test('selected archived point reaches history API and is labelled in results',async()=>{
 const calls=[],host=new Node('root');globalThis.__historyQueryRequest=async(path,method,body)=>{calls.push({path,method,body});return {items:[{pointId:'a'.repeat(32),samples:[]}],nextCursor:''}}
 const app=renderer.createApp(History)
 try{
  app.mount(host);await settle()
  const choose=nodes(host,n=>n.type==='button'&&text(n)==='选择归档测点')[0];choose.props.onClick();await settle()
  const fields=nodes(host,n=>n.type==='input'&&n.props.type==='datetime-local');assert.equal(fields.length,2)
  for(const [el,value] of fields.map((el,i)=>[el,i?'2026-12-02T00:00':'2026-12-01T00:00'])){el.value=value;el.listeners.input({target:el})}
  await settle();const form=nodes(host,n=>n.type==='form')[0];form.props.onSubmit({preventDefault(){}});await settle()
  assert.equal(calls.length,1);assert.equal(calls[0].path,'/values/history');assert.deepEqual(calls[0].body.pointIds,['a'.repeat(32)]);assert.match(text(host),/OLD/)
 }finally{app.unmount();delete globalThis.__historyQueryRequest}
})

test('pending query prevents duplicate submissions and a late selection; unmount aborts it',async()=>{
 let finish,signal;const calls=[],host=new Node('root')
 globalThis.__historyQueryRequest=(path,method,body,s)=>{calls.push({path,method,body});signal=s;return new Promise(resolve=>{finish=resolve})}
 const app=renderer.createApp(History)
 try{
  app.mount(host);await settle()
  const choose=nodes(host,n=>n.type==='button'&&text(n)==='选择归档测点')[0];choose.props.onClick();await settle()
  const fields=nodes(host,n=>n.type==='input'&&n.props.type==='datetime-local')
  for(const [el,value] of fields.map((el,i)=>[el,i?'2026-12-02T00:00':'2026-12-01T00:00'])){el.value=value;el.listeners.input({target:el})}
  await settle();const form=nodes(host,n=>n.type==='form')[0],event={preventDefault(){}}
  form.props.onSubmit(event);form.props.onSubmit(event)
  globalThis.__historySelectedPoint={id:'b'.repeat(32),code:'NEW',name:'新测点',type:'bool',archived:false};choose.props.onClick()
  await settle();assert.equal(calls.length,1);assert.deepEqual(calls[0].body.pointIds,['a'.repeat(32)])
  finish({items:[{pointId:'a'.repeat(32),samples:[{time:'2026-12-01T01:00:00Z',value:7,quality:'good'}]}],nextCursor:''});await settle()
  assert.match(text(host),/OLD/);assert.doesNotMatch(text(host),/NEW/)
  form.props.onSubmit(event);await settle();assert.equal(signal.aborted,false);app.unmount();assert.equal(signal.aborted,true);finish({items:[{pointId:'a'.repeat(32),samples:[]}],nextCursor:''});await settle()
 }finally{delete globalThis.__historyQueryRequest;delete globalThis.__historySelectedPoint}
})

test('old history results retain their original point metadata after a new selection and a failed query',async()=>{
 const host=new Node('root');let fail=false
 globalThis.__historyQueryRequest=async()=>{if(fail)throw Error('历史库不可用');return {items:[{pointId:'a'.repeat(32),samples:[{time:'2026-12-01T01:00:00Z',value:7,quality:'good'}]}],nextCursor:'cursor'}}
 const app=renderer.createApp(History)
 const assertOldChart=()=>{
  const chart=globalThis.__historyChart, series=chart.series[0]
  assert.equal(series.id,'a'.repeat(32))
  assert.match(chart.tooltip.formatter([{seriesId:series.id,value:[Date.UTC(2026,11,1,1),7]}]), /<strong>OLD<\/strong>/)
 }
 try{
  app.mount(host);await settle()
  const choose=nodes(host,n=>n.type==='button'&&text(n)==='选择归档测点')[0];choose.props.onClick();await settle()
  const fields=nodes(host,n=>n.type==='input'&&n.props.type==='datetime-local')
  for(const [el,value] of fields.map((el,i)=>[el,i?'2026-12-02T00:00':'2026-12-01T00:00'])){el.value=value;el.listeners.input({target:el})}
  await settle();const form=nodes(host,n=>n.type==='form')[0];form.props.onSubmit({preventDefault(){}});await settle()
  assertOldChart()
  const next=nodes(host,n=>n.type==='button'&&text(n).trim()==='下一页')[0]
  assert.equal(next.props.disabled,false)
  // Even with the same point ID, a changed type makes the old cursor unsafe.
  globalThis.__historySelectedPoint={id:'a'.repeat(32),code:'OLD',name:'旧测点',type:'bool',archived:true};choose.props.onClick();await settle()
  assert.equal(next.props.disabled,true)
  globalThis.__historySelectedPoint={id:'b'.repeat(32),code:'NEW',name:'新测点',type:'bool',archived:false};choose.props.onClick();await settle()
  nodes(host,n=>n.type==='button'&&text(n).trim()==='当前页统计')[0].props.onClick();await settle()
  const entries=()=>nodes(host,n=>n.props.class==='stats-entry').map(text)
  assert.equal(entries().length,1);assert.match(entries()[0],/OLD/);assert.doesNotMatch(entries()[0],/NEW/)
  assert.equal(next.props.disabled,true)
  fail=true;form.props.onSubmit({preventDefault(){}});await settle()
  assert.match(text(host),/历史库不可用/);assert.match(entries()[0],/OLD/);assert.doesNotMatch(entries()[0],/NEW/)
  nodes(host,n=>n.type==='button'&&text(n).trim()==='趋势曲线')[0].props.onClick();await settle()
  assertOldChart()
 }finally{app.unmount();delete globalThis.__historyQueryRequest;delete globalThis.__historySelectedPoint;delete globalThis.__historyChart}
})
