import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test, vi } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick} from 'vue'
import {NAV_SECTIONS,resolveNav} from '../src/app/navigation.ts'
import {
  DEVICES_PAGE_SIZE, DEVICE_POINTS_PAGE_SIZE,
  devicesQuery, devicePointsQuery, validateSearchTerm,
  pageInfo, findDevice, deviceSummary,
} from '../src/features/devices/devicesView.ts'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')

// ---------------------------------------------------------------------------
// 设备视图挂在“物联网 → 设备互联”下；设备是测点标签聚合，不是独立实体。
// ---------------------------------------------------------------------------
test('物联网按设备互联和数据管理分组，旧直链仍解析到正确菜单', async () => {
  const access=NAV_SECTIONS.find(section=>section.key==='access')
  assert.equal(access.label,'物联网')
  assert.equal(resolveNav('/connections/abc?tab=points').item.label,'设备接入')
  assert.equal(resolveNav('/connections/abc').item.group,'设备互联')
  for(const path of ['/realtime','/history']){
    assert.equal(resolveNav(path).section,access)
    assert.equal(resolveNav(path).item.group,'数据管理')
  }
  const devices=access.items.find(item=>item.key==='devices')
  assert.ok(devices, 'expected devices nav item')
  assert.equal(devices.label,'设备视图')
  assert.equal(devices.route,'/devices')
  assert.match(devices.hint||'',/设备标签/)
  const match=resolveNav('/devices')
  assert.equal(match.section.key,'access')
  assert.equal(match.item.key,'devices')
  assert.equal(resolveNav('/points').item.key,'points')
  const routerSource=await readFile(resolve(root,'src/app/router.ts'),'utf8')
  assert.match(routerSource,/'\/devices'/)
  assert.match(routerSource,/features\/devices\/pages\/DevicesView\.vue/)
})

// ---------------------------------------------------------------------------
// 纯函数：查询串、搜索校验、过滤、排序、分页。
// ---------------------------------------------------------------------------
test('device label and device point queries carry exact server parameters', () => {
  assert.equal(devicesQuery(), '/points/device-labels?page=1&pageSize='+DEVICES_PAGE_SIZE)
  const search=new URL(devicesQuery({q:' 泵站 ',page:2,pageSize:DEVICES_PAGE_SIZE}),'http://local')
  assert.equal(search.pathname,'/points/device-labels')
  assert.equal(search.searchParams.get('q'),'泵站')
  assert.equal(search.searchParams.get('page'),'2')
  assert.equal(search.searchParams.get('pageSize'),String(DEVICES_PAGE_SIZE))
  assert.equal(search.searchParams.getAll('q').length,1)
  assert.equal(new URL(devicesQuery({sort:'points'}),'http://local').searchParams.get('sort'),'points')

  const points=new URL(devicePointsQuery('泵站 A',{page:3,pageSize:DEVICE_POINTS_PAGE_SIZE}),'http://local')
  assert.equal(points.pathname,'/points')
  assert.equal(points.searchParams.get('deviceLabel'),'泵站 A')
  assert.equal(points.searchParams.get('page'),'3')
  assert.equal(points.searchParams.get('pageSize'),String(DEVICE_POINTS_PAGE_SIZE))
  const unset=new URL(devicePointsQuery(''),'http://local')
  assert.equal(unset.searchParams.has('deviceLabel'),true,'empty label must still be an exact filter')
  assert.equal(unset.searchParams.get('deviceLabel'),'')
})

test('search terms are trimmed and limited to 120 bytes like the server', () => {
  assert.deepEqual(validateSearchTerm('  泵站 '),{ok:true,term:'泵站',error:''})
  assert.equal(validateSearchTerm('a'.repeat(120)).ok,true)
  const tooLong=validateSearchTerm('中'.repeat(41))
  assert.equal(tooLong.ok,false)
  assert.match(tooLong.error,/120 字节/)
})

test('pagination clamps deep pages and reports boundaries for the device list', () => {
  assert.deepEqual(pageInfo(120,1,50),{page:1,pageSize:50,total:120,pageCount:3,hasPrev:false,hasNext:true,from:1,to:50})
  const last=pageInfo(120,3,50)
  assert.equal(last.from,101)
  assert.equal(last.to,120)
  assert.equal(last.hasNext,false)
  assert.equal(pageInfo(0,1,50).pageCount,1)
  assert.equal(pageInfo(0,1,50).from,0)
  assert.equal(pageInfo(120,99,50).page,3)
  const items=Array.from({length:251},(_,index)=>({label:'设备'+String(index+1).padStart(3,'0'),count:index}))
  assert.equal(findDevice(items,'设备050').label,'设备050')
  assert.equal(findDevice(items,''),null)
  assert.equal(deviceSummary({label:'泵站 A',count:2,connectionCount:1,lastUpdatedMs:1}),'2 个测点 · 1 个连接')
})

// ---------------------------------------------------------------------------
// 组件渲染：只替换 API client（真实 DevicesView 状态与模板）。
// ---------------------------------------------------------------------------
class Node{
  constructor(type){this.type=type;this.tagName=String(type).toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}
  get options(){return this.children.filter(child=>child.type==='option')}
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
const buttonIncluding=(host,fragment)=>nodes(host).find(node=>node.type==='button'&&text(node).includes(fragment))
const button=(host,label)=>nodes(host).find(node=>node.type==='button'&&text(node).trim()===label)
const ariaField=(host,name)=>nodes(host).find(node=>node.props['aria-label']===name)
const linkIncluding=(host,fragment)=>nodes(host).find(node=>node.type==='a'&&text(node).includes(fragment))
function click(node){assert.ok(node,'expected clickable node');node.props.onClick()}
function fireInput(node,value){assert.ok(node,'expected input');node.value=value;const event={target:node};if(node.props.onInput)node.props.onInput(event);for(const handler of node.listeners.input||[])handler(event)}
const page=(items,{total=items.length,pageNumber=1,pageSize=50}={})=>({items,total,page:pageNumber,pageSize})
const conn=(id,name)=>({id,name,protocol:'simulator',enabled:true,state:'connected',description:'',version:1})

async function mountDevicesView(){
  const bundle=await build({entryPoints:[resolve(root,'src/features/devices/pages/DevicesView.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'devices-ui',setup(builder){
    builder.onResolve({filter:/api\/client$/},()=>({path:'api',namespace:'stub'}))
    builder.onLoad({filter:/.*/,namespace:'stub'},()=>({contents:'export function request(...args){return globalThis.__devicesRequest(...args)}',loader:'js'}))
    builder.onLoad({filter:/\.vue$/},async args=>{const descriptor=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
  }}]})
  const code=bundle.outputFiles[0].text.replaceAll('from "vue"','from '+JSON.stringify(vueModuleURL()))
  const {default:DevicesView}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'))
  const host=new Node('root')
  const app=renderer.createApp(DevicesView)
  app.component('router-link',{props:['to'],setup(_props,{slots}){return ()=>h('a',{},slots.default?slots.default():'')}})
  app.mount(host)
  return {host,app,close(){app.unmount();delete globalThis.__devicesRequest}}
}

const labels=[{label:'泵站A',count:2,connectionCount:1,lastUpdatedMs:1700000000000},{label:'泵站B',count:3,connectionCount:2,lastUpdatedMs:1700000001000}]
const point=(id,code,name,label)=>({id,connectionId:'c1',code,name,type:'float64',unit:'℃',enabled:true,version:1,deviceLabel:label})
const pointA1=point('p1','PT-001','入口温度','泵站A'),pointA2=point('p2','PT-002','出口温度','泵站A')

test('device page renders the aggregated list and the selected device points from the API', async () => {
  const calls=[]
  globalThis.__devicesRequest=path=>{
    calls.push(path)
    if(path.startsWith('/connections?'))return Promise.resolve(page([conn('c1','连接A')],{total:1}))
    if(path.startsWith('/points/device-labels?'))return Promise.resolve(page(labels,{total:2,pageSize:DEVICES_PAGE_SIZE}))
    if(path.startsWith('/points?')){
      const label=new URL(path,'http://local').searchParams.get('deviceLabel')
      return Promise.resolve(page(label==='泵站A'?[pointA1,pointA2]:[],{total:label==='泵站A'?2:0}))
    }
    throw Error('unexpected '+path)
  }
  const view=await mountDevicesView()
  try{
    await settle()
    const rendered=text(view.host)
    assert.match(rendered,/泵站A/)
    assert.match(rendered,/泵站B/)
    assert.match(rendered,/共 2 个/)
    assert.match(rendered,/2 个测点 · 1 个连接/)
    const labelsCall=calls.find(path=>path.startsWith('/points/device-labels?'))
    assert.ok(labelsCall,'expected device label request')
    assert.equal(new URL(labelsCall,'http://local').searchParams.get('pageSize'),String(DEVICES_PAGE_SIZE))
    assert.ok(linkIncluding(view.host,'在测点管理中维护标签'),'expected the canonical label maintenance entry')

    click(buttonIncluding(view.host,'泵站A'))
    await settle()
    const pointsCall=calls.filter(path=>path.startsWith('/points?')).at(-1)
    assert.ok(pointsCall,'expected device points request')
    const query=new URL(pointsCall,'http://local').searchParams
    assert.equal(query.get('deviceLabel'),'泵站A')
    assert.equal(query.get('page'),'1')
    assert.equal(query.get('pageSize'),String(DEVICE_POINTS_PAGE_SIZE))
    assert.equal(nodes(view.host).filter(node=>node.type==='a'&&text(node).includes('维护')).length,1)
    const detail=text(view.host)
    assert.match(detail,/PT-001/)
    assert.match(detail,/入口温度/)
    assert.match(detail,/连接A/)
    assert.match(detail,/float64/)
    assert.match(detail,/℃/)
    assert.match(detail,/启用/)
    assert.match(detail,/共 2 个测点/)

    click(button(view.host,'设备标签说明'))
    await settle()
    const explained=text(view.host)
    assert.match(explained,/按未归档测点的 device_label 聚合/)
    assert.match(explained,/留空会清除标签/)

    const beforeRefresh=calls.length
    click(button(view.host,'刷新'))
    await settle()
    assert.ok(calls.length>beforeRefresh,'refresh reloads devices')
    assert.doesNotMatch(text(view.host),/已刷新设备与测点/)
  }finally{view.close()}
})

test('device list requests server pages and restarts from page one for search', async () => {
  const many=Array.from({length:251},(_,index)=>({label:'设备'+String(index+1).padStart(3,'0'),count:index+1,connectionCount:1,lastUpdatedMs:1700000000000}))
  const calls=[]
  globalThis.__devicesRequest=path=>{
    calls.push(path)
    if(path.startsWith('/connections?'))return Promise.resolve(page([],{total:0}))
    if(path.startsWith('/points/device-labels?')){
      const params=new URL(path,'http://local').searchParams
      const term=params.get('q')||''
      const current=Number(params.get('page'))
      const size=Number(params.get('pageSize'))
      const matched=term?many.filter(item=>item.label.includes(term)):many
      return Promise.resolve(page(matched.slice((current-1)*size,current*size),{total:matched.length,page:current,pageSize:size}))
    }
    throw Error('unexpected '+path)
  }
  const view=await mountDevicesView()
  try{
    await settle()
    assert.match(text(view.host),/1 \/ 6/)
    assert.match(text(view.host),/设备001/)
    assert.doesNotMatch(text(view.host),/设备051/)
    click(ariaField(view.host,'下一页'))
    await settle()
    assert.match(text(view.host),/2 \/ 6/)
    assert.match(text(view.host),/设备051/)
    assert.doesNotMatch(text(view.host),/设备001/)

    fireInput(ariaField(view.host,'搜索设备标签'),'设备12')
    await sleep(320)
    await settle()
    const lastLabels=calls.filter(path=>path.startsWith('/points/device-labels?')).at(-1)
    assert.equal(new URL(lastLabels,'http://local').searchParams.get('q'),'设备12')
    assert.match(text(view.host),/设备120/)
    assert.match(text(view.host),/1 \/ 1/)
    assert.doesNotMatch(text(view.host),/设备001/)
  }finally{view.close()}
})

test('empty device aggregation shows empty states instead of a fake selection', async () => {
  globalThis.__devicesRequest=path=>{
    if(path.startsWith('/connections?'))return Promise.resolve(page([],{total:0}))
    if(path.startsWith('/points/device-labels?'))return Promise.resolve(page([],{total:0}))
    throw Error('unexpected '+path)
  }
  const view=await mountDevicesView()
  try{
    await settle()
    const rendered=text(view.host)
    assert.match(rendered,/暂无设备，请先设置设备标签/)
    assert.match(rendered,/暂无设备：请先在测点管理中为测点设置设备标签/)
    assert.doesNotMatch(rendered,/PT-001/)
  }finally{view.close()}
})

test('device and point read failures surface an error with retry', async () => {
  let devicesFail=true,pointsFail=true
  globalThis.__devicesRequest=path=>{
    if(path.startsWith('/connections?'))return Promise.resolve(page([conn('c1','连接A')],{total:1}))
    if(path.startsWith('/points/device-labels?'))return devicesFail?Promise.reject(new Error('聚合查询失败')):Promise.resolve(page(labels,{total:2,pageSize:DEVICES_PAGE_SIZE}))
    if(path.startsWith('/points?'))return pointsFail?Promise.reject(new Error('测点查询失败')):Promise.resolve(page([pointA1],{total:1}))
    throw Error('unexpected '+path)
  }
  const view=await mountDevicesView()
  try{
    await settle()
    assert.match(text(view.host),/设备列表读取失败：聚合查询失败/)
    click(buttonIncluding(view.host,'重试'))
    await settle()
    // 仍在失败分支：错误保留，可再次重试。
    assert.match(text(view.host),/设备列表读取失败/)
    devicesFail=false
    click(buttonIncluding(view.host,'重试'))
    await settle()
    assert.match(text(view.host),/泵站A/)

    click(buttonIncluding(view.host,'泵站A'))
    await settle()
    assert.match(text(view.host),/测点读取失败：测点查询失败/)
    pointsFail=false
    click(buttonIncluding(view.host,'重试'))
    await settle()
    assert.match(text(view.host),/PT-001/)
    assert.doesNotMatch(text(view.host),/测点读取失败/)
  }finally{view.close()}
})

test('device paging cannot race the search timer even when both totals are 251',async()=>{
  const queries=[]
  let release
  globalThis.__devicesRequest=path=>{
    if(path.startsWith('/connections?'))return Promise.resolve(page([]))
    const q=new URL(path,'http://local').searchParams
    queries.push([q.get('q'),q.get('page')])
    if(q.get('q')==='设备' && q.get('page')==='1'){
      return new Promise(resolve=>{release=()=>resolve(page(labels,{total:251}))})
    }
    return Promise.resolve(page(labels,{total:251}))
  }
  const view=await mountDevicesView()
  try{
    await settle()
    vi.useFakeTimers()
    const next=()=>ariaField(view.host,'下一页')
    assert.equal(next().props.disabled,false)
    fireInput(ariaField(view.host,'搜索设备标签'),'设')
    fireInput(ariaField(view.host,'搜索设备标签'),'设备')
    await settle()
    assert.equal(next().props.disabled,true)
    click(next()) // direct synthetic event: the handler must guard the same transition
    await vi.advanceTimersByTimeAsync(249)
    assert.deepEqual(queries,[[null,'1']])
    await vi.advanceTimersByTimeAsync(1)
    await settle()
    assert.equal(next().props.disabled,true)
    assert.deepEqual(queries,[[null,'1'],['设备','1']])
    release()
    await settle()
    assert.equal(next().props.disabled,false)
    click(next())
    await settle()
    await vi.advanceTimersByTimeAsync(500)
    await settle()
    assert.deepEqual(queries,[[null,'1'],['设备','1'],['设备','2']])
    assert.match(text(view.host),/2 \/ 6/)
    fireInput(ariaField(view.host,'搜索设备标签'),'测'.repeat(41))
    await vi.advanceTimersByTimeAsync(250)
    await settle()
    assert.match(text(view.host),/120 字节/)
    assert.equal(next().props.disabled,false)
    assert.equal(queries.length,3)
  }finally{vi.useRealTimers();view.close()}
})

test('device point failures do not relabel the last successful page and retry the exact requested page', async () => {
  const scopes=[]
  let retries=0
  globalThis.__devicesRequest=async path=>{
    if(path.startsWith('/connections?'))return page([])
    if(path.startsWith('/points/device-labels?'))return page([{...labels[0],count:51}])
    const query=new URL(path,'http://local').searchParams
    const number=Number(query.get('page'))
    scopes.push([query.get('deviceLabel'),number])
    if(number===2 && !retries++)throw Error('模拟第二页失败')
    return page(number===1?[pointA1]:[pointA2],{total:51,pageNumber:number})
  }
  const view=await mountDevicesView()
  try{
    await settle()
    click(buttonIncluding(view.host,'泵站A'));await settle()
    assert.match(text(view.host),/PT-001/)
    click(button(view.host,'下一页测点'));await settle()
    assert.match(text(view.host),/第 2 页测点读取失败/)
    assert.match(text(view.host),/仍显示第 1 页/)
    assert.match(text(view.host),/PT-001/)
    assert.doesNotMatch(text(view.host),/PT-002/)
    assert.equal(button(view.host,'下一页测点').props.disabled,true)
    click(button(view.host,'重试'));await settle()
    assert.match(text(view.host),/PT-002/)
    assert.doesNotMatch(text(view.host),/PT-001/)
    assert.deepEqual(scopes,[['泵站A',1],['泵站A',2],['泵站A',2]])
  }finally{view.close()}
})
