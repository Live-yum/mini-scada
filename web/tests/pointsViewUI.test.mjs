import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test, vi } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick} from 'vue'

// 直接挂载 PointsView（只替换 API client 与 RecordEditor 抽屉组件），覆盖设备列、
// 设备筛选 query、批量设备标签 payload 与新建测点的 deviceLabel 提交。
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')

class Node{
  constructor(type){this.type=type;this.tagName=String(type).toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}
  get options(){return this.children.filter(child=>child.type==='option')}
  getRootNode(){return this.parent?.getRootNode()||this}
  addEventListener(key,handler){(this.listeners[key]??=[]).push(handler)}
  removeEventListener(){}
  setAttribute(){}
  removeAttribute(){}
}
const renderer=createRenderer({
  createElement:type=>new Node(type),
  createText(text){const node=new Node('#text');node.text=text;return node},
  createComment(text){const node=new Node('#comment');node.text=text;return node},
  setText(node,value){node.text=value},
  setElementText(node,value){node.text=value;node.children=[]},
  parentNode:node=>node.parent,
  nextSibling(node){if(!node.parent)return null;const siblings=node.parent.children;return siblings[siblings.indexOf(node)+1]||null},
  insert(node,parent,anchor){if(node.parent){const index=node.parent.children.indexOf(node);if(index>=0)node.parent.children.splice(index,1)}node.parent=parent;const index=anchor?parent.children.indexOf(anchor):-1;if(index<0)parent.children.push(node);else parent.children.splice(index,0,node)},
  remove(node){if(node.parent){const index=node.parent.children.indexOf(node);if(index>=0)node.parent.children.splice(index,1);node.parent=null}},
  patchProp(node,key,_old,value){node.props[key]=value;if(key==='value')node.value=value},
  insertStaticContent(content,parent,anchor){const node=new Node('#static');node.text=content;node.parent=parent;const index=anchor?parent.children.indexOf(anchor):-1;if(index<0)parent.children.push(node);else parent.children.splice(index,0,node);return [node,node]},
})
const nodes=node=>[node,...node.children.flatMap(nodes)]
const text=node=>[node.text,...node.children.map(text)].join(' ')
const settle=async()=>{for(let index=0;index<24;index+=1){await Promise.resolve();await nextTick()}}
const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms))
const button=(host,label)=>nodes(host).find(node=>node.type==='button'&&text(node).trim()===label)
const buttonIncluding=(host,fragment)=>nodes(host).find(node=>node.type==='button'&&text(node).includes(fragment))
const ariaField=(host,name)=>nodes(host).find(node=>node.props['aria-label']===name)
function click(node){assert.ok(node,'expected clickable node');node.props.onClick()}
function fireInput(node,value){assert.ok(node,'expected input');node.value=value;const event={target:node};if(node.props.onInput)node.props.onInput(event);for(const handler of node.listeners.input||[])handler(event)}
function fireChange(node,value){assert.ok(node,'expected field');node.checked=value;node.value=value;const event={target:node};if(node.props.onChange)node.props.onChange(event);for(const handler of node.listeners.change||[])handler(event)}
function setSelect(node,value){assert.ok(node,'expected select');node.value=value;const event={target:node};if(node.props['onUpdate:modelValue']){node.props['onUpdate:modelValue'](value);return}for(const handler of node.listeners.change||[])handler(event)}
const page=(items,{total=items.length,pageNumber=1,pageSize=50}={})=>({items,total,page:pageNumber,pageSize})
const conn=(id,name)=>({id,name,protocol:'simulator',enabled:true,state:'connected',description:'',version:1})
const point=(id,code,name,deviceLabel,extra={})=>({id,connectionId:'c1',code,name,type:'float64',unit:'℃',enabled:true,version:2,deviceLabel,...extra})
const labels=[{label:'泵站A',count:2,connectionCount:1,lastUpdatedMs:1700000000000},{label:'泵站B',count:1,connectionCount:1,lastUpdatedMs:1700000001000}]
const p1=point('p1','PT-001','入口温度','泵站A'),p2=point('p2','PT-002','出口温度','泵站A'),p3=point('p3','PT-003','无标签测点',undefined,{version:3})

async function mountPointsView(){
  const bundle=await build({entryPoints:[resolve(root,'src/features/points/pages/PointsView.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'points-ui',setup(builder){
    builder.onResolve({filter:/api\/client$/},()=>({path:'api',namespace:'stub'}))
    builder.onResolve({filter:/^vue-router$/},()=>({path:'router',namespace:'stub'}))
    builder.onResolve({filter:/RecordEditor\.vue$/},()=>({path:'empty',namespace:'stub'}))
    builder.onLoad({filter:/.*/,namespace:'stub'},args=>({contents:args.path==='api'?'export class ApiError extends Error{}; export function request(...args){return globalThis.__pointsRequest(...args)}':args.path==='router'?'export const useRoute=()=>({query:{}}), useRouter=()=>({replace(){}}), onBeforeRouteLeave=()=>{}, onBeforeRouteUpdate=()=>{}':"import {h} from 'vue';export default {render(){return h('div')}}",loader:'js'}))
    builder.onLoad({filter:/\.vue$/},async args=>{const descriptor=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
  }}]})
  const code=bundle.outputFiles[0].text.replaceAll('from "vue"','from '+JSON.stringify(vueModuleURL()))
  const {default:PointsView}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'))
  const host=new Node('root')
  const app=renderer.createApp(PointsView)
  app.component('router-link',{props:['to'],setup(_props,{slots}){return ()=>h('a',{},slots.default?slots.default():'')}})
  app.mount(host)
  return {host,app,close(){app.unmount();delete globalThis.__pointsRequest}}
}
function pointsQuery(path){return new URL(path,'http://local').searchParams}

test('points table shows the device column and filters by exact device label including unset', async () => {
  const requests=[]
  globalThis.__pointsRequest=(path,method)=>{
    requests.push({path,method})
    if(path.startsWith('/connections?'))return Promise.resolve(page([conn('c1','连接A')],{total:1}))
    if(path.startsWith('/points/device-labels?'))return Promise.resolve(page(labels,{total:2,pageSize:200}))
    if(path.startsWith('/points?')){
      const query=pointsQuery(path)
      if(query.has('deviceLabel')){
        const label=query.get('deviceLabel')
        return Promise.resolve(page(label?[p1]:[p3],{total:1,page:1,pageSize:20}))
      }
      return Promise.resolve(page([p1,p2,p3],{total:3,page:1,pageSize:20}))
    }
    throw Error('unexpected '+path)
  }
  const view=await mountPointsView()
  try{
    await settle()
    assert.match(text(view.host),/设备/)
    assert.match(text(view.host),/PT-001/)
    assert.match(text(view.host),/泵站A/)
    assert.match(text(view.host),/泵站B/)
    const labelsCall=requests.find(item=>item.path.startsWith('/points/device-labels?'))
    assert.ok(labelsCall,'expected device label options request')
    const initialPoints=requests.find(item=>item.path.startsWith('/points?')&&!item.path.includes('deviceLabel'))
    assert.ok(initialPoints,'initial list must not send a deviceLabel filter')

    setSelect(ariaField(view.host,'按设备筛选'),'泵站A')
    await sleep(260)
    await settle()
    const filtered=requests.filter(item=>item.path.startsWith('/points?')).at(-1)
    assert.equal(pointsQuery(filtered.path).get('deviceLabel'),'泵站A')
    assert.equal(pointsQuery(filtered.path).get('page'),'1')
    assert.match(text(view.host),/PT-001/)
    assert.doesNotMatch(text(view.host),/PT-003/)

    setSelect(ariaField(view.host,'按设备筛选'),'__unset__')
    await sleep(260)
    await settle()
    const unset=requests.filter(item=>item.path.startsWith('/points?')).at(-1)
    assert.equal(pointsQuery(unset.path).has('deviceLabel'),true)
    assert.equal(pointsQuery(unset.path).get('deviceLabel'),'')
    assert.match(text(view.host),/PT-003/)

    setSelect(ariaField(view.host,'按设备筛选'),'')
    await sleep(260)
    await settle()
    const all=requests.filter(item=>item.path.startsWith('/points?')).at(-1)
    assert.equal(pointsQuery(all.path).has('deviceLabel'),false)
  }finally{view.close()}
})

test('batch toolbar submits point ids/versions with deviceLabel and supports clearing it', async () => {
  const batches=[]
  let labelsRequests=0
  globalThis.__pointsRequest=(path,method,body)=>{
    if(path.startsWith('/connections?'))return Promise.resolve(page([conn('c1','连接A')],{total:1}))
    if(path.startsWith('/points/device-labels?')){labelsRequests+=1;return Promise.resolve(page(labels,{total:2,pageSize:200}))}
    if(path==='/points/batch'&&method==='POST'){batches.push(body);return Promise.resolve({updated:body.points.length})}
    if(path.startsWith('/points?'))return Promise.resolve(page([p1,p2],{total:2,page:1,pageSize:20}))
    throw Error('unexpected '+method+' '+path)
  }
  const previousConfirm=globalThis.confirm
  globalThis.confirm=()=>true
  const view=await mountPointsView()
  try{
    await settle()
    const checkboxes=()=>nodes(view.host).filter(node=>node.type==='input'&&node.props.type==='checkbox'&&String(node.props['aria-label']||'').startsWith('选择测点'))
    fireChange(checkboxes()[0],true)
    await settle()
    assert.match(text(view.host),/已选 1 个/)
    fireInput(ariaField(view.host,'批量设备标签'),'泵站B')
    click(button(view.host,'设置设备标签'))
    await settle()
    assert.equal(batches.length,1)
    assert.deepEqual(batches[0].points,[{id:'p1',version:2}])
    assert.equal(batches[0].deviceLabel,'泵站B')
    assert.match(text(view.host),/已选 0 个/)
    assert.ok(labelsRequests>=2,'batch label change reloads the device label options')
    assert.doesNotMatch(text(view.host),/已提交批量修改/)

    fireChange(checkboxes()[0],true)
    await settle()
    fireInput(ariaField(view.host,'批量设备标签'),'')
    click(button(view.host,'设置设备标签'))
    await settle()
    assert.equal(batches.length,2)
    assert.equal(batches[1].deviceLabel,'','blank input clears the device label')
  }finally{
    view.close()
    if(previousConfirm===undefined)delete globalThis.confirm;else globalThis.confirm=previousConfirm
  }
})

test('create point dialog submits deviceLabel through its native form', async () => {
  // Vue's native input directive checks the DOM root classes when patching values.
  vi.stubGlobal('Document',class {})
  vi.stubGlobal('ShadowRoot',class {})
  const creates=[]
  globalThis.__pointsRequest=(path,method,body)=>{
    if(path.startsWith('/connections?'))return Promise.resolve(page([conn('c1','连接A')],{total:1}))
    if(path.startsWith('/points/device-labels?'))return Promise.resolve(page(labels,{total:2,pageSize:200}))
    if(path==='/points'&&method==='POST'){creates.push(body);return Promise.resolve({id:'new-point'})}
    if(path.startsWith('/points?'))return Promise.resolve(page([p1,p2],{total:2,page:1,pageSize:20}))
    throw Error('unexpected '+method+' '+path)
  }
  const view=await mountPointsView()
  try{
    await settle()
    click(button(view.host,'新增测点'))
    await settle()
    const modal=nodes(view.host).find(node=>node.type==='dialog'&&node.props['aria-label']==='新增测点')
    assert.ok(modal,'expected labeled create dialog')
    const form=nodes(modal).find(node=>node.type==='form')
    assert.ok(form,'expected native create form')
    const field=(fragment)=>{
      const label=nodes(form).find(node=>node.type==='label'&&text(node).includes(fragment))
      assert.ok(label,'expected label '+fragment)
      return nodes(label).find(node=>node.type==='input'||node.type==='select')
    }
    setSelect(field('连接'),'c1')
    await settle()
    fireInput(field('测点代码'),'PT-NEW')
    fireInput(field('测点名称'),'新测点')
    fireInput(field('设备标签'),'TI-100')
    await settle()
    assert.equal(button(form,'创建测点')?.props.type,'submit')
    await form.props.onSubmit({preventDefault(){}})
    await settle()
    assert.equal(creates.length,1)
    assert.equal(creates[0].code,'PT-NEW')
    assert.equal(creates[0].name,'新测点')
    assert.equal(creates[0].connectionId,'c1')
    assert.equal(creates[0].deviceLabel,'TI-100')
    assert.ok(String(creates[0].source?.kind)==='constant','simulator source is built as before')
  }finally{view.close();vi.unstubAllGlobals()}
})

test('changing the device scope aborts the old page and rejects a late result even if the API ignores abort',async()=>{
  let resolveA, signalA
  const other=point('p4','PT-004','二号泵点位','泵站B')
  globalThis.__pointsRequest=(path,_method,_body,signal)=>{
    if(path.startsWith('/connections?'))return Promise.resolve(page([conn('c1','连接A')]))
    if(path.startsWith('/points/device-labels?'))return Promise.resolve(page(labels))
    if(path.startsWith('/points?')){
      const label=pointsQuery(path).get('deviceLabel')
      if(label==='泵站A')return new Promise(resolve=>{resolveA=resolve;signalA=signal})
      return Promise.resolve(page(label==='泵站B'?[other]:[p1,p2]))
    }
    throw Error('unexpected '+path)
  }
  const view=await mountPointsView()
  try{
    await settle()
    const field=()=>ariaField(view.host,'按设备筛选')
    setSelect(field(),'泵站A');await sleep(240);await settle()
    assert.equal(typeof resolveA,'function')
    setSelect(field(),'泵站B')
    assert.equal(signalA.aborted,true)
    await sleep(240);await settle()
    assert.match(text(view.host),/PT-004/)
    resolveA(page([p1,p2]));await settle()
    assert.match(text(view.host),/PT-004/)
    assert.doesNotMatch(text(view.host),/PT-001|PT-002/)
  }finally{view.close()}
})


test('failed next page never shows stale rows or total, retry keeps page, archive clamps back once', async () => {
  const reads=[]
  let added=true,failNext=true
  globalThis.__pointsRequest=(path,method,body)=>{
    if(path.startsWith('/connections?'))return Promise.resolve(page([conn('c1','连接A')]))
    if(path.startsWith('/points/device-labels?'))return Promise.resolve(page(labels))
    if(path==='/points/p3'&&method==='DELETE'){
      assert.deepEqual(body,{expectedVersion:3});added=false;return Promise.resolve({})
    }
    if(path.startsWith('/points?')){
      const n=Number(pointsQuery(path).get('page'));reads.push(n)
      if(n===2&&failNext){failNext=false;return Promise.reject(Error('暂不可用'))}
      return Promise.resolve(page(n===1?[p1,p2]:added?[p3]:[],{total:added?21:20,pageNumber:n,pageSize:20}))
    }
    throw Error(path)
  }
  const previousConfirm=globalThis.confirm;globalThis.confirm=()=>true
  const view=await mountPointsView()
  try{
    await settle()
    assert.match(text(view.host),/第 1 \/ 2 页 · 共 21 条/)
    click(button(view.host,'下一页'));await settle()
    assert.match(text(view.host),/第 2 页读取失败/)
    assert.match(text(view.host),/暂不可用/)
    assert.doesNotMatch(text(view.host),/PT-001|共 21 条/)
    assert.equal(button(view.host,'下一页').props.disabled,true)
    click(button(view.host,'重试'));await settle()
    assert.match(text(view.host),/第 2 \/ 2 页 · 共 21 条/)
    assert.match(text(view.host),/PT-003/)
    click(button(view.host,'归档'));await settle()
    assert.match(text(view.host),/第 1 \/ 1 页 · 共 20 条/)
    assert.doesNotMatch(text(view.host),/PT-003/)
    assert.deepEqual(reads,[1,2,2,2,1])
  }finally{
    view.close()
    if(previousConfirm===undefined)delete globalThis.confirm;else globalThis.confirm=previousConfirm
  }
})
