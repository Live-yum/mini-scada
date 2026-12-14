import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,defineComponent,h,nextTick,ref,shallowRef} from 'vue'

// F-03: the runtime page must build the shared scene model once per samples snapshot
// and share it between the drawing component and the selection/navigation guards.
// The canvas and the point detail are stubbed; buildSceneModel is wrapped by a spy
// so the number of model builds per frame is observable.
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const sceneModelPath=resolve(root,'src/shared/scene/model/sceneModel.ts')
const point='b'.repeat(32),navigateTarget='c'.repeat(32),version='a'.repeat(32),nextVersion='d'.repeat(32)

const built=await build({entryPoints:[resolve(root,'src/features/runtime/Runtime.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'runtime-model-sharing',setup(b){
 b.onResolve({filter:/^\.\/RuntimeScene\.vue$/},()=>({path:'scene',namespace:'sharing'}))
 b.onResolve({filter:/^\.\/RuntimePointDetail\.vue$/},()=>({path:'detail',namespace:'sharing'}))
 b.onResolve({filter:/^\.\/RuntimeActionPopup\.vue$/},()=>({path:'popup',namespace:'sharing'}))
 b.onResolve({filter:/^\.\/RuntimeMultiHistory\.vue$/},()=>({path:'history',namespace:'sharing'}))
 // Spy wrapper: count every buildSceneModel call while re-exporting the real module.
 b.onResolve({filter:/sceneModel$/},args=>args.namespace==='sharing-spy'?{path:sceneModelPath,namespace:'sharing-real'}:{path:'sceneModel-spy',namespace:'sharing-spy'})
 b.onLoad({filter:/.*/,namespace:'sharing'},args=>args.path==='scene'
  ?{contents:"import {h} from 'vue';export default {props:['scene','samples','slug','version','model'],emits:['point-select'],render(){globalThis.__runtimeSceneModel=this.model;return h('div',[h('button',{id:'shape',onClick:()=>this.$emit('point-select',{objectId:'shape',pointId:"+JSON.stringify(point)+",navigateTarget:"+JSON.stringify(navigateTarget)+"})},'图元'),...['popup','history'].map(action=>h('button',{id:action+'-trigger',onClick:()=>this.$emit('point-select',{objectId:'shape',pointId:'',[action+'Action']:true})},action))])}}",loader:'js'}
  :{contents:"import {h} from 'vue';export default {props:['objectId','pointId'],render(){return h('div',{id:"+JSON.stringify(args.path)+"},'已打开图元操作')}}",loader:'js'})
 b.onLoad({filter:/.*/,namespace:'sharing-spy'},()=>({contents:"import {buildSceneModel as realBuildSceneModel} from './sceneModel'\nexport * from './sceneModel'\nexport function buildSceneModel(...args){globalThis.__sceneBuilds=(globalThis.__sceneBuilds||0)+1;return realBuildSceneModel(...args)}\n",loader:'js',resolveDir:root}))
 b.onLoad({filter:/.*/,namespace:'sharing-real'},async()=>({contents:await readFile(sceneModelPath,'utf8'),loader:'ts',resolveDir:dirname(sceneModelPath)}))
 b.onLoad({filter:/\.vue$/},async args=>{const source=await readFile(args.path,'utf8'),descriptor=parse(source,{filename:args.path}).descriptor;return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=built.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Runtime}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'))

class Node{constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.value='';this.listeners={};this.style={};this.tagName=type.toUpperCase()}addEventListener(name,fn){(this.listeners[name]??=[]).push(fn)}removeEventListener(){}}
const renderer=createRenderer({
 createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},
 setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},
 insert(n,parent,anchor){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=parent;const i=anchor?parent.children.indexOf(anchor):-1;if(i<0)parent.children.push(n);else parent.children.splice(i,0,n)},
 remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,key,_old,value){n.props[key]=value},
})
const settle=async()=>{for(let i=0;i<20;i++){await Promise.resolve();await nextTick()}}
function nodes(n){return [n,...n.children.flatMap(nodes)]}
const byLabel=(host,label)=>nodes(host).find(n=>n.type==='button'&&n.text===label)
const rendered=host=>nodes(host).map(n=>n.text).join(' ')

const sample=value=>({pointId:point,value,quality:'good',receivedTime:'2026-12-10T00:00:00Z'})
const response=(data,status=200,headers={})=>({status,ok:status>=200&&status<300,headers:{get:key=>headers[key]??null},json:async()=>data})

// Minimal published-screen stream + polling harness (fake socket and clock).
function harness(action='navigate',grouped=false){
 const originals={fetch:globalThis.fetch,window:globalThis.window,document:globalThis.document,location:globalThis.location,setTimeout:globalThis.setTimeout,clearTimeout:globalThis.clearTimeout,WebSocket:globalThis.WebSocket,now:Date.now}
 let now=1000000,sequence=0
 const jobs=new Map(),sockets=[],assigned=[]
 const schedule=(fn,ms)=>{const id=++sequence;jobs.set(id,{fn,due:now+Math.max(0,ms)});return id}
 const unschedule=id=>jobs.delete(id)
 const advance=ms=>{
  const end=now+ms
  for(let guard=0;guard<500;guard++){
   let first
   for(const [id,job] of jobs)if(job.due<=end&&(!first||job.due<first.job.due))first={id,job}
   if(!first)break
   now=first.job.due;jobs.delete(first.id);first.job.fn()
  }
  now=end
 }
 const win=new EventTarget(),doc=new EventTarget();doc.visibilityState='visible'
 globalThis.window=win;globalThis.document=doc
 globalThis.location={pathname:'/view/demo',search:'',hash:'',protocol:'http:',host:'localhost',assign:path=>assigned.push(path)}
 globalThis.setTimeout=schedule;globalThis.clearTimeout=unschedule;Date.now=()=>now
 globalThis.__sceneBuilds=0;globalThis.__runtimeSceneModel=undefined
 const state={sceneCalls:0,valuesCalls:0,visible:true,navigationPending:false,navigationSignal:null}
 let finishNavigation=null
 class Socket{
  static OPEN=1;static CONNECTING=0;static CLOSED=3
  constructor(url){this.url=url;this.readyState=0;this.sent=[];this.closeCalls=[];sockets.push(this)}
  send(raw){this.sent.push(JSON.parse(raw))}
  close(code=1000){this.readyState=3;this.closeCalls.push(code)}
  open(){this.readyState=1;this.onopen?.()}
  message(data){this.onmessage?.({data:JSON.stringify(data)})}
  serverClose(code=1006){this.readyState=3;this.onclose?.({code})}
 }
 globalThis.WebSocket=Socket
 const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'shape',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:20,height:20},style:{fill:'#123456'},bindings:[{property:'visible',op:'bool',pointIds:[point]}],actions:[{type:'navigate',trigger:'click',targetScreenId:navigateTarget}]}]}
 if(action!=='navigate')scene.objects[0].actions=[{type:action,trigger:'click',pointId:point}]
 if(grouped){
  const child=scene.objects[0]
  scene.objects.unshift({id:'parent',type:'group',layerId:'main',transform:[1,0,0,1,0,0],geometry:{},style:{},bindings:child.bindings,actions:[]})
  child.parentId='parent';child.bindings=[]
 }
 globalThis.fetch=async (url,options={})=>{
  if(String(url)==='/api/v1/auth/me')return response({data:{initialized:true,authenticated:true}})
  if(String(url)==='/api/v1/settings')return response({data:{system:{settings:{timezone:'Asia/Shanghai'}}}})
  if(String(url)==='/api/v1/runtime/demo/scene'){state.sceneCalls+=1;return response({data:scene},200,{'X-Scene-Version':state.sceneCalls===1?version:nextVersion,'X-System-Timezone':'Asia/Shanghai'})}
  if(String(url).startsWith('/api/v1/runtime/demo/values?')){state.valuesCalls+=1;return response({data:{versionId:version,items:[sample(state.visible)]}})}
  if(String(url).startsWith('/api/v1/runtime/demo/navigation?')){
   state.navigationSignal=options.signal
   const payload={data:{versionId:version,objectId:'shape',targetScreenId:navigateTarget,targetSlug:'destination',targetVersionId:version}}
   if(state.navigationPending)return new Promise(resolve=>{finishNavigation=()=>resolve(response(payload))})
   return response(payload)
  }
  throw Error('unexpected request '+url)
 }
 return {state,win,advance,sockets,assigned,pending:()=>jobs.size,finishNavigation:()=>finishNavigation&&finishNavigation(),restore(){Object.assign(globalThis,{fetch:originals.fetch,window:originals.window,document:originals.document,location:originals.location,setTimeout:originals.setTimeout,clearTimeout:originals.clearTimeout,WebSocket:originals.WebSocket});Date.now=originals.now;delete globalThis.__sceneBuilds;delete globalThis.__runtimeSceneModel}}
}
async function mount(){
 const host=new Node('root'),app=renderer.createApp(Runtime)
 app.mount(host);await settle()
 return {host,app}
}
// Every test starts from an open stream with a fresh good snapshot of "visible".
async function live(h){
 const socket=h.sockets[0]
 assert.ok(socket,'stream socket must exist')
 socket.open()
 socket.message({op:'snapshot',samples:[sample(true)],streamId:'s1',seq:1,watermark:10,version})
 await settle()
 return socket
}

test('samples 变化时共享模型只构建一次，且保持 delta 基线（F-03）',async()=>{
 const h=harness(),{host,app}=await mount()
 try{
  const socket=await live(h)
  // 打开测点详情/跳转确认后，校验路径不得各自重建模型。
  nodes(host).find(n=>n.props.id==='shape').props.onClick()
  await settle()
  assert.ok(byLabel(host,'查看测点详情'),'图元同时关联测点和跳转时必须弹出选择对话框')
  const previous=globalThis.__runtimeSceneModel
  assert.ok(previous,'运行时必须把共享模型传给绘制组件')
  const before=globalThis.__sceneBuilds
  socket.message({op:'delta',samples:[sample(true)],seq:2,watermark:11})
  await settle()
  assert.equal(globalThis.__sceneBuilds-before,1,'有测点详情/跳转确认时 samples 变化只允许构建一次模型')
  const model=globalThis.__runtimeSceneModel
  assert.ok(model,'绘制组件必须收到共享模型')
  assert.equal(model.baseModel,previous,'共享模型必须以上次渲染模型为 delta 基准（校验不得重置基线）')
  assert.deepEqual(model.changedIds,['shape'],'只有受影响的图元进入 patch 集合')
  assert.ok(byLabel(host,'查看测点详情'),'可见性未变化时选择对话框保留')
  assert.equal(h.state.valuesCalls,1,'实时推送期间不得回退到 HTTP 轮询')
 }finally{app.unmount();h.restore()}
})

test('可见性变化时共享模型清除选中详情与跳转确认，且只构建一次',async()=>{
 const h=harness(),{host,app}=await mount()
 try{
  const socket=await live(h)
  nodes(host).find(n=>n.props.id==='shape').props.onClick()
  await settle()
  byLabel(host,'查看测点详情').props.onClick()
  await settle()
  assert.ok(nodes(host).some(n=>n.props.id==='detail'),'选中详情必须打开')
  const before=globalThis.__sceneBuilds
  socket.message({op:'delta',samples:[sample(false)],seq:2,watermark:11})
  await settle()
  assert.equal(globalThis.__sceneBuilds-before,1,'可见性变化只允许构建一次模型')
  assert.equal(nodes(host).some(n=>n.props.id==='detail'),false,'图元不可见后必须清除选中详情')
  assert.deepEqual(globalThis.__runtimeSceneModel.shapes.find(item=>item.id==='shape').visible,false,'共享模型必须反映不可见状态')
  assert.equal(byLabel(host,'查看测点详情'),undefined,'图元不可见后必须清除跳转确认')
 }finally{app.unmount();h.restore()}
})

test('跳转确认期间可见性变化会取消挂起的跳转',async()=>{
 const h=harness(),{host,app}=await mount()
 try{
  const socket=await live(h)
  h.state.navigationPending=true
  nodes(host).find(n=>n.props.id==='shape').props.onClick()
  await settle()
  byLabel(host,'跳转画面').props.onClick()
  await settle()
  assert.equal(h.state.navigationSignal.aborted,false)
  const before=globalThis.__sceneBuilds
  socket.message({op:'delta',samples:[sample(false)],seq:2,watermark:11})
  await settle()
  assert.equal(globalThis.__sceneBuilds-before,1)
  assert.match(rendered(host),/图元状态已变化，跳转已取消/)
  assert.equal(h.state.navigationSignal.aborted,true,'可见性变化必须中止挂起的跳转请求')
  h.finishNavigation();await settle()
  assert.deepEqual(h.assigned,[],'被取消的跳转不得修改页面地址')
 }finally{app.unmount();h.restore()}
})

test('发布版本/绑定变化后清除选中详情与跳转确认',async()=>{
 const h=harness(),{host,app}=await mount()
 try{
  const socket=await live(h)
  nodes(host).find(n=>n.props.id==='shape').props.onClick()
  await settle()
  byLabel(host,'查看测点详情').props.onClick()
  await settle()
  assert.ok(nodes(host).some(n=>n.props.id==='detail'),'选中详情必须打开')
  socket.message({op:'version-changed',code:'SCENE_CHANGED',version})
  await settle()
  assert.equal(h.state.sceneCalls,2,'发布版本变化必须重新加载画面')
  assert.equal(nodes(host).some(n=>n.props.id==='detail'),false,'重新加载后旧绑定上的选中详情必须清除')
  assert.equal(byLabel(host,'查看测点详情'),undefined,'重新加载后跳转确认必须清除')
  assert.equal(nodes(host).find(n=>n.type==='main')?.props['data-version'],'d'.repeat(32),'新发布版本必须渲染')
 }finally{app.unmount();h.restore()}
})

for(const action of ['popup','history'])for(const grouped of [false,true]){
 test(`${action} 操作在${grouped?'父组合':'图元'}动态隐藏时关闭，且不可重新打开`,async()=>{
  const h=harness(action,grouped),{host,app}=await mount()
  try{
   const socket=await live(h)
   const trigger=()=>nodes(host).find(n=>n.props.id===action+'-trigger').props.onClick()
   trigger();await settle()
   assert.ok(nodes(host).some(n=>n.props.id===action),'可见图元的操作应打开')
   const before=globalThis.__sceneBuilds
   socket.message({op:'delta',samples:[sample(false)],seq:2,watermark:11});await settle()
   assert.equal(globalThis.__sceneBuilds-before,1,'操作关闭应复用本次共享模型')
   assert.equal(nodes(host).some(n=>n.props.id===action),false,'隐藏图元不能保留旧操作窗口')
   trigger();await settle()
   assert.equal(nodes(host).some(n=>n.props.id===action),false,'旧的命中回调不能绕过可见性检查')
  }finally{app.unmount();h.restore()}
 })
}

// ---------------------------------------------------------------------------
// RuntimeScene 独立使用（没有 model prop）时必须保留组件内增量构建逻辑，
// 这样其它复用场景/既有测试仍可只传 scene/samples。
// ---------------------------------------------------------------------------
const standaloneBuilt=await build({entryPoints:[resolve(root,'src/features/runtime/RuntimeScene.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'runtime-scene-standalone',setup(b){
 b.onResolve({filter:/SceneCanvas\.vue$/},()=>({path:'scene-canvas',namespace:'standalone'}))
 b.onLoad({filter:/.*/,namespace:'standalone'},()=>({contents:"import {h} from 'vue';export default {props:['model'],emits:['point-select'],methods:{cancelInteractions(){globalThis.__gestureCancels?.()}},render(){globalThis.__standaloneModels=globalThis.__standaloneModels||[];globalThis.__standaloneModels.push(this.model);return h('div',{id:'canvas'})}}",loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const source=await readFile(args.path,'utf8'),descriptor=parse(source,{filename:args.path}).descriptor;return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const standaloneCode=standaloneBuilt.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:RuntimeScene}=await import('data:text/javascript;base64,'+Buffer.from(standaloneCode).toString('base64'))

test('RuntimeScene 未收到 model 时保留组件内增量构建（兼容独立使用）',async()=>{
 const original={document:globalThis.document,models:globalThis.__standaloneModels}
 globalThis.document={hidden:false,fullscreenElement:null,addEventListener(){},removeEventListener(){}}
 globalThis.__standaloneModels=[]
 try{
  const scene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'a',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{fill:'#123456'},bindings:[{property:'visible',op:'bool',pointIds:[point]}],actions:[]}]}
  let beforeScans=0, afterScans=0
  const countedSamples=(value,count)=>new Proxy({[point]:sample(value)},{
   ownKeys(target){count();return Reflect.ownKeys(target)}
  })
  const sceneRef=ref(scene),samplesRef=shallowRef(countedSamples(true,()=>beforeScans++))
  const Host=defineComponent({setup(){return()=>h(RuntimeScene,{scene:sceneRef.value,samples:samplesRef.value,slug:'demo',version})}})
  const host=new Node('root'),app=renderer.createApp(Host)
  app.mount(host);await settle()
  const models=globalThis.__standaloneModels
  assert.ok(models.length>=1,'独立使用必须构建模型')
  const first=models[models.length-1]
  assert.equal(first.shapes.length,1)
  beforeScans=0
  samplesRef.value=countedSamples(false,()=>afterScans++)
  await settle()
  const next=globalThis.__standaloneModels[globalThis.__standaloneModels.length-1]
  assert.equal(next.shapes[0].visible,false,'样本变化必须走组件内增量构建')
  assert.equal(next.baseModel,first,'组件内构建必须以上次模型为 delta 基准')
  assert.deepEqual([beforeScans,afterScans],[1,1],'每张样本表只由模型构建器枚举一次')
 }finally{
  if(original.document===undefined)delete globalThis.document;else globalThis.document=original.document
  if(original.models===undefined)delete globalThis.__standaloneModels;else globalThis.__standaloneModels=original.models
 }
})

for(const overflow of ['hidden','auto'])test(`RuntimeScene ${overflow} 单指遵循裁切/滚动配置且双指仍可缩放`,async()=>{
 const original=globalThis.__standaloneModels, originalCancels=globalThis.__gestureCancels
 let cancelled=0
 globalThis.__gestureCancels=()=>{cancelled++}
 const sceneRef=ref({canvas:{width:800,height:600,fit:'cover',align:'center',overflow},layers:[{id:'main'}],objects:[]})
 const Host=defineComponent({setup(){return()=>h(RuntimeScene,{scene:sceneRef.value,samples:{},slug:'gestures',version})}})
 const host=new Node('root'),app=renderer.createApp(Host)
 try{
  app.mount(host);await settle()
  const viewer=nodes(host).find(node=>node.props.class==='viewer')
  const surface={scrollLeft:0,scrollTop:0}
  viewer.querySelector=selector=>selector==='.scene-wrap'?surface:null
  const event=coordinates=>({touches:coordinates.map(([clientX,clientY])=>({clientX,clientY})),cancelable:true,preventDefault(){this.prevented=true}})
  viewer.props.onTouchstart(event([[300,300]]))
  viewer.props.onTouchmove(event([[150,200]]))
  viewer.props.onTouchend(event([]))
  assert.deepEqual(surface,overflow==='hidden'?{scrollLeft:0,scrollTop:0}:{scrollLeft:150,scrollTop:100},'hidden must not be programmatically panned; auto must still pan')
  assert.equal(cancelled,overflow==='hidden'?0:1,'only an actual drag cancels pending taps')
  const afterDrag={...surface}, beforePinch=cancelled
  viewer.props.onTouchstart(event([[100,300],[200,300]]))
  assert.equal(cancelled,beforePinch+1,'pinch cancels pending taps in both overflow modes')
  const pinch=event([[50,300],[250,300]])
  viewer.props.onTouchmove(pinch);await settle()
  assert.equal(nodes(host).find(node=>node.props.class==='runtime-scene').props['data-zoom'],2)
  assert.equal(pinch.prevented,true,'two-finger gesture remains handled by the viewer')
  assert.deepEqual(surface,afterDrag,'pinch does not introduce scrolling')
  // Lifting one finger must not bypass hidden through the touchend path.
  viewer.props.onTouchend(event([[250,300]]))
  viewer.props.onTouchmove(event([[150,250]]))
  assert.deepEqual(surface,overflow==='hidden'?{scrollLeft:0,scrollTop:0}:{scrollLeft:250,scrollTop:150})
  viewer.props.onTouchend(event([]))
  if(overflow==='auto'){
   viewer.props.onTouchstart(event([[300,300]]))
   const before={...surface}
   sceneRef.value={...sceneRef.value,canvas:{...sceneRef.value.canvas,overflow:'hidden'}}
   await settle()
   viewer.props.onTouchmove(event([[100,100]]))
   assert.deepEqual(surface,before,'a stale active drag cannot override newly applied clipping')
  }
 }finally{
  app.unmount()
  if(original===undefined)delete globalThis.__standaloneModels;else globalThis.__standaloneModels=original
  if(originalCancels===undefined)delete globalThis.__gestureCancels;else globalThis.__gestureCancels=originalCancels
 }
})



test('click before the scheduled visual frame cannot open a freshly hidden shape',async()=>{
 const h=harness(),{host,app}=await mount()
 try{
  const socket=await live(h)
  const visibleNode=nodes(host).find(n=>n.props.id==='shape')
  assert.ok(visibleNode)
  socket.message({op:'delta',samples:[sample(false)],seq:2,watermark:11})
  // The old node is still on screen, but the click must validate against the
  // latest accepted samples without waiting for the animation callback.
  visibleNode.props.onClick()
  await settle()
  assert.equal(globalThis.__runtimeSceneModel.shapes.find(item=>item.id==='shape').visible,false)
  assert.equal(byLabel(host,'查看测点详情'),undefined)
  assert.deepEqual(h.assigned,[])
 }finally{app.unmount();h.restore()}
})

test('RuntimeScene accepts ordinary vertical wheel zoom and preserves horizontal scrolling',async()=>{
 const env={window:globalThis.window,requestAnimationFrame:globalThis.requestAnimationFrame,cancelAnimationFrame:globalThis.cancelAnimationFrame}
 const scene={canvas:{width:800,height:600,overflow:'auto'},layers:[{id:'main'}],objects:[]}
 const host=new Node('root'),app=renderer.createApp(RuntimeScene,{scene,samples:{},slug:'wheel',version})
 let frame
 try{
  app.mount(host);await settle()
  globalThis.window={}
  globalThis.requestAnimationFrame=fn=>{frame=fn;return 1}
  globalThis.cancelAnimationFrame=()=>{frame=undefined}
  const viewer=nodes(host).find(node=>node.props.class==='viewer')
  viewer.querySelector=()=>null
  const zoom=()=>nodes(host).find(node=>node.props.class==='runtime-scene').props['data-zoom']
  const event={deltaY:-100,deltaMode:0,clientX:200,clientY:300,cancelable:true,preventDefault(){this.prevented=true}}
  viewer.props.onWheel({...event,deltaX:150,preventDefault(){assert.fail()}})
  assert.equal(event.prevented,undefined)
  assert.equal(frame,undefined)
  viewer.props.onWheel(event)
  assert.equal(event.prevented,true)
  frame(performance.now()+20);await nextTick()
  assert.ok(zoom()>1&&zoom()<1.04564)
  frame(performance.now()+100);await nextTick()
  assert.equal(zoom(),1.045639553)
  event.ctrlKey=true
  event.deltaY=100
  viewer.props.onWheel(event)
  frame(performance.now()+100);await nextTick()
  assert.equal(zoom(),1)
 }finally{
  app.unmount()
  for(const [key,value] of Object.entries(env))if(value===undefined)delete globalThis[key];else globalThis[key]=value
 }
})

test('panning continues beyond every native edge and reverses without a jump',async()=>{
 const scene={canvas:{width:800,height:600,overflow:'auto'},layers:[{id:'main'}],objects:[]}
 const host=new Node('root'),app=renderer.createApp(RuntimeScene,{scene,samples:{},slug:'free-pan',version})
 try{
  app.mount(host);await settle()
  const viewer=nodes(host).find(node=>node.props.class==='viewer')
  const canvas=nodes(host).find(node=>node.props.id==='canvas')
  let left=0,top=0
  const surface={
   get scrollLeft(){return left},set scrollLeft(v){left=Math.max(0,Math.min(100,v))},
   get scrollTop(){return top},set scrollTop(v){top=Math.max(0,Math.min(80,v))},
  }
  viewer.querySelector=()=>surface
  const touch=(clientX,clientY)=>({touches:[{clientX,clientY}]})
  const drag=async(dx,dy)=>{
   viewer.props.onTouchstart(touch(0,0))
   viewer.props.onTouchmove(touch(dx,dy))
   viewer.props.onTouchend({touches:[]})
   await nextTick()
   const [x,y]=canvas.props.style.translate.split(' ').map(parseFloat)
   return [x-left,y-top]
  }
  assert.deepEqual(await drag(1500,900),[1500,900])
  assert.deepEqual(await drag(-3000,-1800),[-1500,-900])
  assert.deepEqual(await drag(1450,860),[-50,-40])
  assert.deepEqual(await drag(50,40),[0,0])
 }finally{app.unmount()}
})
