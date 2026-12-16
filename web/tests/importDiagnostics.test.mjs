import { test } from 'vitest'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { build } from 'esbuild'
import { parse, compileScript } from '@vue/compiler-sfc'
import { createRenderer, h, nextTick, ref } from 'vue'
import { vueModuleURL } from './helpers/vueModuleURL.mjs'
import { diagnosticTargets, diagnosticSourceID, readImportDiagnostics } from '../src/features/screens/editor/importDiagnostics'

const digest='a'.repeat(64)
let diagnosticSequence=0
const pageOf=(items,hasMore=false,nextCursor='')=>({items,count:items.length,hasMore,nextCursor})
const shape=(id,sourceID)=>({id,type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:10,height:10},style:{},bindings:[],actions:[],sourceRef:{format:'HT',objectId:sourceID},compat:{source:{a:{'mgp.id':99}}}})
const scene={schemaVersion:1,mode:'editable',canvas:{width:100,height:100},layers:[{id:'main'}],objects:[shape('first',1),shape('second',2)],compat:{mgpImport:{sourceSha256:digest,converterVersion:'test-v1'}}}
const finding=(over={})=>({id:String(++diagnosticSequence),batchId:'batch-1',severity:'warning',code:'MGP_MODEL',message:'原动态未转换',sourceObjectId:'99',details:{sourceSha256:digest,converterVersion:'test-v1',sourcePath:'objects/2/children/1',sourceEndOffset:1234,targetObjectIds:['second'],executable:false,unconverted:{event_code:'<script>globalThis.__unexpectedDiagnosticExecution=true</script>'}},...over})

test('MGP location uses exact Scene IDs and source digest, never a numerically similar HT source ID',()=>{
 assert.deepEqual(diagnosticTargets(scene,finding()).ids,['second'])
 assert.deepEqual(diagnosticTargets(scene,finding({sourceObjectId:1})).ids,['second'])
 assert.equal(diagnosticTargets(scene,finding({details:{...finding().details,sourceSha256:'b'.repeat(64)}})).ids.length,0)
 assert.equal(diagnosticTargets({...scene,compat:{mgpImport:{sourceSha256:digest,converterVersion:'new'}}},finding({details:{...finding().details,converterVersion:'old'}})).ids.length,0)
 assert.equal(diagnosticTargets(scene,finding({details:{sourcePath:'objects/2',targetObjectIds:['first']}})).ids.length,0)
 assert.equal(diagnosticTargets(scene,finding({details:{...finding().details,targetObjectIds:[]}})).ids.length,0)
 assert.equal(diagnosticTargets(scene,finding({details:{...finding().details,targetObjectIds:['deleted']}})).ids.length,0)
 assert.equal(diagnosticTargets({...scene,objects:[...scene.objects,shape('second',3)]},finding()).ids.length,0)
 assert.equal(diagnosticTargets(scene,finding({details:{...finding().details,targetObjectIds:undefined}})).ids.length,0)
 assert.equal(diagnosticTargets(scene,finding({details:{...finding().details,targetObjectIds:'first'}})).ids.length,0)
 const many=diagnosticTargets(scene,finding({details:{...finding().details,targetObjectIds:['first','second']}}))
 assert.deepEqual(many.ids,['first','second'])
 assert.match(many.notice,/请选择|请在详情中选择/)
})

test('legacy HT source IDs require a single match and preserve zero as a valid identifier',()=>{
 const document={...scene,compat:{},objects:[shape('zero',0),shape('same-a',8),shape('same-b',8)]}
 const old={id:'1',batchId:'old',severity:'warning',code:'HT_UNSUPPORTED',message:'旧诊断',sourceObjectId:0}
 assert.equal(diagnosticSourceID(old),'0')
 assert.deepEqual(diagnosticTargets(document,old).ids,['zero'])
 const duplicate=diagnosticTargets(document,{...old,sourceObjectId:8})
 assert.equal(duplicate.ids.length,0)
 assert.match(duplicate.notice,/多个图元/)
 assert.equal(diagnosticTargets(document,{...old,sourceObjectId:9}).ids.length,0)
 assert.equal(readImportDiagnostics(pageOf([])).items.length,0)
 assert.equal(readImportDiagnostics({...pageOf([old]),count:0}),null)
 assert.equal(readImportDiagnostics(pageOf([{...old,severity:'normal'}])),null)
 assert.equal(readImportDiagnostics(pageOf([old],true,'')),null)
 assert.equal(readImportDiagnostics(pageOf([],true,'cursor')),null)
 assert.equal(readImportDiagnostics(pageOf([old],false,'cursor')),null)
 assert.equal(readImportDiagnostics(pageOf([old,old])),null)
})

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/components/editor/EditorBottomPanel.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'diagnostics-ui',setup(b){
 b.onResolve({filter:/^(?:\.\.\/)+shared\/api\/client$/},()=>({path:'api',namespace:'test'}))
 b.onResolve({filter:/SceneMinimap\.vue$/},()=>({path:'minimap',namespace:'test'}))
 b.onLoad({filter:/.*/,namespace:'test'},args=>({contents:args.path==='api'?'export function request(...args){return globalThis.__diagnosticsRequest(...args)}':'export default {render(){return null}}',loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const descriptor=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(descriptor,{id:args.path,inlineTemplate:true,templateOptions:{compilerOptions:{hoistStatic:false}}}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Panel}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const index=n.parent.children.indexOf(n);if(index>=0)n.parent.children.splice(index,1)}n.parent=p;const index=a?p.children.indexOf(a):-1;if(index<0)p.children.push(n);else p.children.splice(index,0,n)},remove(n){if(n.parent){const index=n.parent.children.indexOf(n);if(index>=0)n.parent.children.splice(index,1);n.parent=null}},patchProp(n,key,_old,value){n.props[key]=value}})
const settle=async()=>{for(let i=0;i<10;i++){await Promise.resolve();await nextTick()}}
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')
const button=(root,label)=>nodes(root,n=>n.type==='button'&&text(n).trim()===label)[0]
const rows=root=>nodes(root,n=>n.type==='li'&&n.props['data-diagnostic-index']!==undefined)
async function expand(row){const details=nodes(row,n=>n.type==='details')[0];details.props.onToggle({target:{open:true}});await settle()}

async function open(options={}){
 const state={screen:ref('screen-a'),scene:ref(options.scene??scene),events:[],calls:[]}
 globalThis.__diagnosticsRequest=async(path,method,body,signal)=>{state.calls.push({path,method,body,signal});return options.respond?options.respond(path,signal):pageOf(options.items??[finding()],options.hasMore??false,options.nextCursor??'')}
 const host=new Node('root'),app=renderer.createApp({render:()=>h(Panel,{scene:state.scene.value,screenId:state.screen.value,selectedIds:[],pending:false,activeTab:'diagnostics',collapsed:false,height:260,minimapView:{x:0,y:0,width:1,height:1},'onSelect-object':id=>state.events.push(id)})})
 app.mount(host);await settle()
 return{host,state,close(){app.unmount();delete globalThis.__diagnosticsRequest}}
}

test('production diagnostics lazily show source path, end offset and inert JSON; exact location selects the mapped object',async()=>{
 const f=await open()
 try{
  assert.equal(nodes(f.host,n=>n.type==='pre').length,0,'closed details do not allocate a large JSON view')
  assert.equal(rows(f.host).length,1)
  button(rows(f.host)[0],'定位').props.onClick();await settle()
  assert.deepEqual(f.state.events,['second'])
  await expand(rows(f.host)[0])
  const content=text(rows(f.host)[0])
  assert.match(content,/objects\/2\/children\/1/)
  assert.match(content,/源对象结束偏移（字节）/)
  assert.match(content,/1234/)
  assert.match(content,/<script>globalThis.__unexpectedDiagnosticExecution=true<\/script>/)
  assert.equal(nodes(f.host,n=>n.type==='script'||n.props.innerHTML!==undefined).length,0)
  assert.equal(globalThis.__unexpectedDiagnosticExecution,undefined)
 }finally{f.close()}
})

test('multiple targets require an explicit choice and a source mismatch has no locating action',async()=>{
 const item=finding({details:{...finding().details,targetObjectIds:['first','second']}})
 const f=await open({items:[item,finding({details:{...finding().details,sourceSha256:'b'.repeat(64)}})]})
 try{
  assert.equal(button(rows(f.host)[0],'定位'),undefined)
  await expand(rows(f.host)[0])
  const choices=nodes(rows(f.host)[0],n=>n.type==='button'&&String(n.props['aria-label']??'').startsWith('定位 '))
  assert.deepEqual(choices.map(choice=>choice.props['aria-label']),['定位 矩形 1','定位 矩形 2'])
  assert.deepEqual(f.state.events,[])
  choices[1].props.onClick();await settle();assert.deepEqual(f.state.events,['second'])
  await expand(rows(f.host)[1])
  assert.match(text(rows(f.host)[1]),/其他导入来源/)
  assert.equal(nodes(rows(f.host)[1],n=>n.type==='button').length,0)
 }finally{f.close()}
})

test('all returned diagnostics are reachable through pagination and response failure is not shown as empty success',async()=>{
 let fail=false
 const items=Array.from({length:101},(_,i)=>finding({code:'ENTRY-'+i,message:'诊断 '+i}))
 const f=await open({respond:()=>{if(fail)throw Error('连接故障');return pageOf(items)}})
 try{
  assert.equal(rows(f.host).length,25)
  for(let page=1;page<5;page++){button(f.host,'下一页诊断').props.onClick();await settle()}
  assert.equal(rows(f.host).length,1)
  assert.match(text(f.host),/ENTRY-100/)
  assert.equal(button(f.host,'下一页诊断').props.disabled,true)
  fail=true;button(f.host,'刷新').props.onClick();await settle()
  assert.match(text(f.host),/连接故障/)
  assert.equal(rows(f.host).length,0)
  assert.doesNotMatch(text(f.host),/没有导入诊断记录/)
 }finally{f.close()}
})

test('whole-source inventory is readable without invented targets and unread diagnostics are disclosed',async()=>{
 const inventory=finding({code:'MGP_SOURCE_INVENTORY',sourceObjectId:undefined,details:{sourceSha256:digest,converterVersion:'test-v1',targetObjectIds:[],sourceInventory:{recursiveObjects:4321,kinds:{rectangle:100}},capabilities:{dynamicConversionComplete:false}}})
 const f=await open({items:[inventory,...Array.from({length:199},(_,i)=>finding({code:'ENTRY-'+i}))],hasMore:true,nextCursor:'next-page'})
 try{
  assert.match(text(f.host),/已读取 200 条/)
  assert.match(text(f.host),/仍有更多记录/)
  assert.ok(button(f.host,'加载更多诊断'))
  assert.equal(button(rows(f.host)[0],'定位'),undefined)
  await expand(rows(f.host)[0])
  assert.match(text(rows(f.host)[0]),/"recursiveObjects": 4321/)
  assert.match(text(rows(f.host)[0]),/"dynamicConversionComplete": false/)
  assert.equal(nodes(rows(f.host)[0],n=>n.type==='button').length,0)
  assert.doesNotMatch(text(f.host),/静态几何均可绘制/)
 }finally{f.close()}
})

test('explicit continuation forwards an opaque cursor and reaches records beyond 200 without duplicating IDs',async()=>{
 const first=Array.from({length:200},(_,i)=>finding({code:'ENTRY-'+i}))
 const older=[finding({code:'ENTRY-200'}),finding({code:'ENTRY-201'})]
 const cursor='page 200/?'
 const f=await open({respond:path=>path.includes('&before=')?pageOf([first[199],...older]):pageOf(first,true,cursor)})
 try{
  assert.match(f.state.calls[0].path,/\/screens\/screen-a\/import-diagnostics\?limit=200$/)
  for(let page=1;page<8;page++){button(f.host,'下一页诊断').props.onClick();await settle()}
  assert.match(text(f.host),/ENTRY-199/)
  button(f.host,'加载更多诊断').props.onClick();await settle()
  assert.equal(f.state.calls[1].path,'/screens/screen-a/import-diagnostics?limit=200&before='+encodeURIComponent(cursor))
  assert.equal(rows(f.host).length,2)
  assert.match(text(f.host),/ENTRY-201/)
  assert.match(text(f.host),/已读取 202 条/)
  assert.doesNotMatch(text(f.host),/已读取 203 条/)
  assert.equal(button(f.host,'加载更多诊断'),undefined)
 }finally{f.close()}
})

test('cancelling continuation retains loaded rows and cursor; late or failed pages cannot replace them',async()=>{
 const first=Array.from({length:200},(_,i)=>finding({code:'KEEP-'+i}))
 const pending=[]
 const f=await open({respond:(path,signal)=>path.includes('&before=')?new Promise((resolve,reject)=>pending.push({path,signal,resolve,reject})):pageOf(first,true,'older-page')})
 try{
  button(f.host,'加载更多诊断').props.onClick();await settle()
  assert.match(text(f.host),/正在读取更多诊断/)
  assert.equal(rows(f.host).length,25)
  button(f.host,'取消读取').props.onClick();await settle()
  assert.equal(pending[0].signal.aborted,true)
  assert.match(text(f.host),/已取消继续读取，已加载记录保留/)
  pending[0].resolve(pageOf([finding({code:'CANCELLED-LATE'})]));await settle()
  assert.doesNotMatch(text(f.host),/CANCELLED-LATE/)
  assert.match(text(f.host),/已读取 200 条/)
  button(f.host,'加载更多诊断').props.onClick();await settle()
  assert.equal(pending[1].path,pending[0].path,'cancel does not advance the continuation cursor')
  pending[1].reject(Error('后续页连接故障'));await settle()
  assert.match(text(f.host),/后续页连接故障/)
  assert.equal(rows(f.host).length,25)
  assert.match(text(f.host),/KEEP-0/)
  button(f.host,'加载更多诊断').props.onClick();await settle()
  pending[2].resolve(pageOf([finding({code:'REPEATED-CURSOR'})],true,'older-page'));await settle()
  assert.match(text(f.host),/分页响应无效/)
  assert.doesNotMatch(text(f.host),/REPEATED-CURSOR/)
  assert.match(text(f.host),/已读取 200 条/)
  button(f.host,'加载更多诊断').props.onClick();await settle()
  pending[3].resolve(pageOf([finding({code:'READABLE-OLDER'})]));await settle()
  assert.match(text(f.host),/已读取 201 条/)
  for(let page=1;page<9;page++){button(f.host,'下一页诊断').props.onClick();await settle()}
  assert.match(text(f.host),/READABLE-OLDER/)
  assert.equal(button(f.host,'加载更多诊断'),undefined)
 }finally{f.close()}
})

test('switching drawings aborts old loading and ignores late responses; unmount cancels the current request',async()=>{
 const pending=[]
 const f=await open({respond:(path,signal)=>new Promise(resolve=>pending.push({path,signal,resolve}))})
 try{
  assert.match(text(f.host),/正在读取/)
  f.state.screen.value='screen-b';await settle()
  assert.equal(pending.length,2)
  assert.equal(pending[0].signal.aborted,true)
  pending[0].resolve(pageOf([finding({message:'旧画面的迟到响应'})]));await settle()
  assert.doesNotMatch(text(f.host),/旧画面的迟到响应/)
  pending[1].resolve(pageOf([finding({message:'新画面诊断'})]));await settle()
  assert.match(text(f.host),/新画面诊断/)
  button(f.host,'刷新').props.onClick();await settle()
  assert.equal(pending.length,3)
  f.close()
  assert.equal(pending[2].signal.aborted,true)
  pending[2].resolve(pageOf([finding({message:'卸载后的迟到响应'})]));await settle()
  assert.equal(f.host.children.length,0)
 }finally{if(globalThis.__diagnosticsRequest)f.close()}
})
