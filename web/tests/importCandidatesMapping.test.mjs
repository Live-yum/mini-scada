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
const bundle=await build({entryPoints:[resolve(root,'src/features/screens/editor/bindings/ImportCandidates.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'api',setup(b){
 b.onResolve({filter:/^(?:\.\.\/)+shared\/api\/client$/},()=>({path:'api',namespace:'stub'}))
 b.onLoad({filter:/.*/,namespace:'stub'},()=>({contents:`export const request=(...a)=>globalThis.__candidateRequest(...a)`,loader:'js'}))
 b.onLoad({filter:/\.vue$/},async a=>{const d=parse(await readFile(a.path,'utf8'),{filename:a.path}).descriptor;return {contents:compileScript(d,{id:a.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(a.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Component}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.tagName=type.toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}get options(){return this.children.filter(c=>c.type==='option')}addEventListener(k,fn){this.listeners[k]=fn}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:t=>new Node(t),createText(t){const n=new Node('#text');n.text=t;return n},createComment(t){const n=new Node('#comment');n.text=t;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v;if(k==='value')n.value=v}})
const nodes=n=>[n,...n.children.flatMap(nodes)], text=n=>[n.text,...n.children.map(text)].join(' ')
const settle=async()=>{for(let i=0;i<18;i++){await Promise.resolve();await nextTick()}}
const button=(host,label)=>nodes(host).find(n=>n.type==='button'&&text(n).trim()===label)
const choose=(node,value)=>{for(const o of node.options)o.selected=o.value===value;node.listeners.change({target:node})}
const batch='a'.repeat(32),screen='b'.repeat(32),candidate='c'.repeat(32),point='d'.repeat(32)

test('requires explicit selections, confirms and revokes the selected mapping with batch versions',async()=>{
 const version=ref(1),events=[],writes=[]
 globalThis.__candidateRequest=async(path,method,body)=>{
  if(path.endsWith('/scene'))return {scene:{mode:'editable',layers:[{id:'main'}],objects:[{id:'label',type:'text',layerId:'main'}]}}
  if(path.includes('/candidates?'))return {version:1,items:[{id:candidate,name:'温度',objectId:'source',source:'test',confidence:'low',x:null,y:null,mapping:null}],more:false}
  if(path.startsWith('/connections?'))return {items:[],total:0,page:1,pageSize:100}
  if(path.includes('/matches?'))return {items:[],total:0,truncated:false}
  if(path.startsWith('/points?'))return {items:[{id:point,code:'T',name:'温度',type:'float64',archived:false}],total:1,page:1,pageSize:20}
  if(path.endsWith('/mappings')){writes.push(body);return {version:body.expectedVersion+1,candidateId:candidate,mapping:body.action==='confirm'?{objectId:body.objectId,property:body.property,pointId:body.pointId}:null}}
  throw Error(`unexpected ${path}`)
 }
 const host=new Node('root'),app=renderer.createApp({render:()=>h(Component,{batchId:batch,screenId:screen,version:version.value,disabled:false,onVersionChange:v=>{events.push(v);version.value=v.version}})})
 try{
  app.mount(host);await settle();nodes(host).find(n=>n.type==='details').props.onToggle({currentTarget:{open:true}});await settle()
  button(host,'查询匹配并配置').props.onClick();await settle()
  assert.equal(button(host,'确认映射').props.disabled,true);assert.equal(writes.length,0)
  const selectWith=value=>nodes(host).find(n=>n.type==='select'&&n.options.some(o=>o.value===value))
  choose(selectWith('text'),'text');await settle();choose(selectWith('label'),'label');await settle();choose(selectWith(point),point);await settle()
  const filter=nodes(host).find(n=>n.type==='input'&&String(n.props.maxlength)==='256')
  filter.value='no-such-object';filter.listeners.input({target:filter});await settle()
  assert.equal(button(host,'确认映射').props.disabled,true)
  await button(host,'确认映射').props.onClick();assert.equal(writes.length,0)
  filter.value='';filter.listeners.input({target:filter});await settle()
  assert.equal(button(host,'确认映射').props.disabled,true)
  choose(selectWith('label'),'label');await settle()
  assert.equal(button(host,'确认映射').props.disabled,false);await button(host,'确认映射').props.onClick();await settle()
  assert.deepEqual(writes[0],{expectedVersion:1,candidateId:candidate,action:'confirm',objectId:'label',property:'text',pointId:point});assert.equal(events[0].version,2)
  await button(host,'撤销映射').props.onClick();await settle();assert.deepEqual(writes[1],{expectedVersion:2,candidateId:candidate,action:'revoke'});assert.equal(events[1].version,3)
 }finally{app.unmount();delete globalThis.__candidateRequest}
})

test('an uncertain mapping response locks subsequent changes and reports the batch',async()=>{
 const events=[],writes=[]
 globalThis.__candidateRequest=async(path,method,body)=>{
  if(path.endsWith('/scene'))return {scene:{mode:'editable',layers:[{id:'main'}],objects:[{id:'label',type:'text',layerId:'main'}]}}
  if(path.includes('/candidates?'))return {version:1,items:[{id:candidate,name:'温度',objectId:'source',source:'test',confidence:'low',x:null,y:null,mapping:null}],more:false}
  if(path.startsWith('/connections?'))return {items:[],total:0,page:1,pageSize:100}
  if(path.includes('/matches?'))return {items:[],total:0,truncated:false}
  if(path.startsWith('/points?'))return {items:[{id:point,code:'T',name:'温度',type:'float64',archived:false}],total:1,page:1,pageSize:20}
  if(path.endsWith('/mappings')){writes.push(body);throw Error('网络中断')}
  throw Error(`unexpected ${path}`)
 }
 const host=new Node('root'),app=renderer.createApp({render:()=>h(Component,{batchId:batch,screenId:screen,version:1,disabled:false,onUncertain:v=>events.push(v)})})
 try{
  app.mount(host);await settle();nodes(host).find(n=>n.type==='details').props.onToggle({currentTarget:{open:true}});await settle()
  button(host,'查询匹配并配置').props.onClick();await settle()
  const selectWith=value=>nodes(host).find(n=>n.type==='select'&&n.options.some(o=>o.value===value))
  choose(selectWith('text'),'text');await settle();choose(selectWith('label'),'label');await settle();choose(selectWith(point),point);await settle()
  await button(host,'确认映射').props.onClick();await settle()
  assert.equal(writes.length,1);assert.deepEqual(events,[batch]);assert.match(text(host),/重新恢复暂存批次/);assert.equal(button(host,'确认映射').props.disabled,true)
 }finally{app.unmount();delete globalThis.__candidateRequest}
})

test('a failed point search removes old selectable results',async()=>{
 globalThis.__candidateRequest=async(path)=>{
  if(path.endsWith('/scene'))return {scene:{mode:'editable',layers:[{id:'main'}],objects:[{id:'label',type:'text',layerId:'main'}]}}
  if(path.includes('/candidates?'))return {version:1,items:[{id:candidate,name:'温度',objectId:'source',source:'test',confidence:'low',x:null,y:null,mapping:null}],more:false}
  if(path.startsWith('/connections?'))return {items:[],total:0,page:1,pageSize:100}
  if(path.includes('/matches?'))return {items:[],total:0,truncated:false}
  if(path.startsWith('/points?')){if(path.includes('q=' )&&!path.endsWith('q='))throw Error('搜索失败');return {items:[{id:point,code:'OLD',name:'旧测点',type:'float64',archived:false}],total:1,page:1,pageSize:20}}
  throw Error(`unexpected ${path}`)
 }
 const host=new Node('root'),app=renderer.createApp(Component,{batchId:batch,screenId:screen,version:1,disabled:false})
 try{
  app.mount(host);await settle();nodes(host).find(n=>n.type==='details').props.onToggle({currentTarget:{open:true}});await settle()
  button(host,'查询匹配并配置').props.onClick();await settle()
  const prop=nodes(host).find(n=>n.type==='select'&&n.options.some(o=>o.value==='text'));choose(prop,'text');await settle();assert.match(text(host),/旧测点/)
  const label=nodes(host).find(n=>n.type==='label'&&text(n).includes('搜索测点代码'))
  const input=nodes(label).find(n=>n.type==='input');input.value='失败';input.listeners.input({target:input});await settle()
  await button(host,'搜索测点').props.onClick();await settle();assert.match(text(host),/搜索失败/);assert.doesNotMatch(text(host),/旧测点/)
 }finally{app.unmount();delete globalThis.__candidateRequest}
})

// ---------- D08: bounded candidate pages, preview sync and stable selection ----------
const candidateHex = index => index.toString(16).padStart(32, '0')
const candidateItems = (offset, total, pageSize = 100) => Array.from({length: Math.max(0, Math.min(pageSize, total - offset))}, (_, index) => {
  const item = offset + index
  return {id: candidateHex(item), name: '候选' + item, objectId: 'obj' + item, source: 'test', confidence: 'low', x: item, y: null, mapping: null}
})

test('D08: 201 candidates load in bounded pages, the scope/total is visible and selection survives paging', async () => {
  const version = ref(1), pages = [], selections = [], writes = [], selected = ref([])
  const total = 201
  globalThis.__candidateRequest = async (path, method, body) => {
    if (path.endsWith('/scene')) return {scene: {mode: 'editable', layers: [{id: 'main'}], objects: [{id: 'label', type: 'text', layerId: 'main'}]}}
    if (path.includes('/candidates?')) {
      const offset = Number((path.match(/offset=(\d+)/) || [])[1] || 0)
      const items = candidateItems(offset, total)
      return {version: 1, items, more: offset + items.length < total, offset}
    }
    if (path.startsWith('/connections?')) return {items: [], total: 0, page: 1, pageSize: 100}
    if (path.startsWith('/points?')) return {items: [{id: point, code: 'T', name: '温度', type: 'float64', archived: false}], total: 1, page: 1, pageSize: 20}
    if (path.includes('/matches?')) return {items: [], total: 0, truncated: false}
    if (path.endsWith('/mappings/batch')) { writes.push(body); return {version: body.expectedVersion + 1, results: body.actions.map(action => ({candidateId: action.candidateId, action: action.action}))} }
    throw Error('unexpected ' + path)
  }
  const host = new Node('root')
  const app = renderer.createApp({render: () => h(Component, {batchId: batch, screenId: screen, version: version.value, disabled: false, candidateTotal: total, selectedCandidateIds: selected.value, onCandidatesPage: value => pages.push(value), onSelectionChange: value => { selections.push(value); selected.value = value }})})
  try {
    app.mount(host); await settle()
    nodes(host).find(n => n.type === 'details').props.onToggle({currentTarget: {open: true}}); await settle()
    assert.equal(pages.length, 1)
    assert.deepEqual({offset: pages[0].offset, count: pages[0].items.length, more: pages[0].more, total: pages[0].total}, {offset: 0, count: 100, more: true, total: 201})
    assert.match(text(host), /第 1 页/)
    assert.match(text(host), /共 201 条/)
    assert.match(text(host), /还有更多/)
    await button(host, '全选本页待确认（100）').props.onClick(); await settle()
    assert.equal(selections.at(-1).length, 100)
    assert.match(text(host), /已选 100 条/)
    await button(host, '下一页候选').props.onClick(); await settle()
    assert.equal(pages.at(-1).offset, 100)
    assert.equal(pages.at(-1).items.length, 100)
    assert.match(text(host), /第 2 页/)
    assert.match(text(host), /其他页还有 100 条/)
    await button(host, '全选本页待确认（100）').props.onClick(); await settle()
    assert.equal(selections.at(-1).length, 200, '翻页后第一页选择仍保留')
    await button(host, '下一页候选').props.onClick(); await settle()
    assert.equal(pages.at(-1).offset, 200)
    assert.equal(pages.at(-1).items.length, 1)
    assert.equal(pages.at(-1).more, false)
    assert.match(text(host), /第 3 页/)
    assert.doesNotMatch(text(host), /还有更多/)
    await button(host, '全选本页待确认（1）').props.onClick(); await settle()
    assert.equal(selections.at(-1).length, 201)
    await button(host, '查询匹配并配置').props.onClick(); await settle()
    assert.match(text(host), /批量确认本页所选（1）/)
    const selectWith = value => nodes(host).find(n => n.type === 'select' && n.options.some(option => option.value === value))
    choose(selectWith('text'), 'text'); await settle()
    choose(selectWith('label'), 'label'); await settle()
    choose(selectWith(point), point); await settle()
    await button(host, '批量确认本页所选（1）').props.onClick(); await settle()
    assert.equal(writes.length, 1)
    assert.equal(writes[0].actions.length, 1, '批量确认只提交当前页所选')
    assert.equal(writes[0].actions[0].candidateId, candidateHex(200))
    assert.equal(selections.at(-1).length, 0, '确认后清空选集')
  } finally {
    app.unmount()
    delete globalThis.__candidateRequest
  }
})

test('D08: a failed candidate page keeps old selection and can be retried without losing cross-page ids', async () => {
  const selected = ref([])
  let failOnce = true
  globalThis.__candidateRequest = async path => {
    if (path.endsWith('/scene')) return {scene: {mode: 'editable', layers: [{id: 'main'}], objects: [{id: 'label', type: 'text', layerId: 'main'}]}}
    if (path.includes('/candidates?')) {
      if (failOnce) { failOnce = false; throw Error('网络中断') }
      const offset = Number((path.match(/offset=(\d+)/) || [])[1] || 0)
      return {version: 1, items: [{id: candidateHex(offset), name: '候选' + offset, objectId: 'obj', source: 'test', confidence: 'low', x: null, y: null, mapping: null}], more: false, offset}
    }
    if (path.startsWith('/connections?')) return {items: [], total: 0, page: 1, pageSize: 100}
    throw Error('unexpected ' + path)
  }
  const host = new Node('root')
  const app = renderer.createApp({render: () => h(Component, {batchId: batch, screenId: screen, version: 1, disabled: false, selectedCandidateIds: selected.value, onSelectionChange: value => { selected.value = value }})})
  try {
    app.mount(host); await settle()
    nodes(host).find(n => n.type === 'details').props.onToggle({currentTarget: {open: true}}); await settle()
    assert.match(text(host), /网络中断/)
    await button(host, '重试本页候选').props.onClick(); await settle()
    assert.match(text(host), /第 1 页/)
    assert.doesNotMatch(text(host), /网络中断/)
    selected.value = [candidateHex(0), candidateHex(99)]
    await settle()
    assert.match(text(host), /已选 2 条/)
    assert.match(text(host), /其他页还有 1 条/)
    const checkbox = nodes(host).find(n => n.type === 'input' && n.props.type === 'checkbox' && String(n.props['aria-label'] || '').startsWith('选择候选'))
    assert.ok(checkbox, '候选复选框存在')
    assert.equal(checkbox.props.checked, true, '本页已选候选保持勾选')
  } finally {
    app.unmount()
    delete globalThis.__candidateRequest
  }
})

// ---------- D08: shared candidate scope/selection plumbing in useScreensStage ----------
const stageModuleBundle = await build({
  entryPoints: [resolve(root, 'src/features/screens/useScreensStage.ts')], bundle: true, write: false, format: 'esm', platform: 'node', external: ['vue'], logLevel: 'silent',
  plugins: [{name: 'stage-api', setup(b) {
    b.onResolve({filter: /^\.\.\/\.\.\/shared\/api\/client$/}, () => ({path: 'test-api', namespace: 'stage-virtual'}))
    b.onLoad({filter: /.*/, namespace: 'stage-virtual'}, () => ({contents: 'export function request(){throw Error("unexpected request")} export function upload(){throw Error("unexpected upload")}', loader: 'js'}))
  }}],
})
const stageModuleCode = stageModuleBundle.outputFiles[0].text.replaceAll('from "vue"', 'from ' + JSON.stringify(vueModuleURL()))
const {useScreensStage} = await import('data:text/javascript;base64,' + Buffer.from(stageModuleCode).toString('base64'))

test('D08: candidate page scope, bounded markers and marquee selection merge by stable id', async () => {
  let flow
  const errorRef = ref('')
  const Harness = {setup() {
    flow = useScreensStage({busy: ref(false), execute: async fn => { await fn() }, load: async () => {}, loadPending: async () => {}, notice: ref(''), error: errorRef})
    return () => null
  }}
  const app = renderer.createApp(Harness)
  app.mount(new Node('root'))
  try {
    flow.stage = {id: batch, version: 1, diagnostics: [], screens: [{id: screen, name: '画面', slug: 'import-1', include: true, conflict: 'fail'}]}
    const ids = (start, count) => Array.from({length: count}, (_, index) => ({id: candidateHex(start + index), x: start + index, y: null}))
    flow.onStageCandidatePage(screen, {offset: 0, items: ids(0, 100), more: true, version: 1, total: 201})
    assert.equal(flow.stageCandidateScopes[screen].page, 1)
    assert.equal(flow.stageCandidateScopes[screen].items.length, 100, '预览只持有有界的一页')
    assert.match(flow.stageCandidateScopes[screen].text, /第 1 页/)
    assert.match(flow.stageCandidateScopes[screen].text, /共 201 条/)
    flow.onStageCandidatePage(screen, {offset: 100, items: ids(100, 100), more: true, version: 1, total: 201})
    assert.equal(flow.stageCandidateScopes[screen].page, 2, '列表翻页与预览标注同步')
    assert.match(flow.stageCandidateScopes[screen].text, /第 2 页/)
    flow.onStageCandidateSelection(screen, ids(0, 100).map(item => item.id))
    flow.onMarqueeSelect(screen, [candidateHex(150)])
    assert.equal(flow.stageCandidateIds[screen].length, 101, '框选当前页时保留其他页已选候选')
    assert.ok(flow.stageCandidateIds[screen].includes(candidateHex(0)))
    assert.ok(flow.stageCandidateIds[screen].includes(candidateHex(150)))
    flow.onStageCandidateSelection(screen, [candidateHex(150)])
    assert.deepEqual(flow.stageCandidateIds[screen], [candidateHex(150)], '列表全量选集覆盖预览页选集')
    flow.stageUncertain = false
    errorRef.value = ''
    flow.onStageCandidatePage(screen, {offset: 0, items: [], more: false, version: 2, total: 1})
    assert.equal(flow.stageUncertain, true, '并发批次版本变化会让候选范围失效')
    assert.match(errorRef.value, /候选页响应无效/)
    assert.equal(flow.stageCandidateScopes[screen], undefined)
  } finally {
    app.unmount()
  }
})
