import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,defineComponent,h,nextTick,ref} from 'vue'
import {applySceneModel,createSceneState,drawScene} from '../src/shared/scene/renderer/sceneCanvas'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

// 纯函数级 + 组件级增量渲染测试：数据更新只更新已有节点，不销毁 Leafer、不重启动画计时器。

class Shape{
 constructor(props){this.props=props||{};this.events={};this.children=[]}
 setTransform(matrix){this.matrix=matrix}
 add(item){this.children.push(item)}
 on(name,fn){this.events[name]=fn}
}
class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}

// 画布桩：add/remove 与真实 Leafer 保持同样的子节点语义。
function target(){return {children:[],add(item){this.children.push(item)},remove(item){const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1)}}}

const POINT_A='a'.repeat(32),POINT_B='b'.repeat(32),POINT_C='c'.repeat(32),POINT_D='d'.repeat(32)
const good=value=>({quality:'good',value})
const sceneModel=(...shapes)=>({width:200,height:100,background:'#fff',shapes,issues:[],truncated:false})
const shape=(id,type,extra={})=>({id,type,geometry:{},style:{},matrix:[1,0,0,1,0,0],z:0,order:0,layer:0,visible:true,pointId:'',navigateTarget:'',backAction:false,historyAction:false,dblAction:null,popupAction:false,rotation:0,pivot:[0.5,0.5],level:null,blink:false,flow:false,...extra})
const point=(property,op,ids,params,extra={})=>({property,op,pointIds:ids,params,badPolicy:'placeholder',...extra})

// 同一模型全量绘制后的节点快照：类名、属性、矩阵与嵌套占位子节点。
function snapshot(destination){
 return destination.children.map(item=>({name:item.constructor.name,props:item.props,matrix:item.matrix,children:(item.children||[]).map(child=>({name:child.constructor.name,props:child.props,matrix:child.matrix}))}))
}

// 真实 buildSceneModel 产物：颜色/文本/闪烁/流动/液位随样本变化，另有图片与未知图元占位。
const runtimeScene={
 canvas:{width:200,height:100,background:'#ffffff'},
 layers:[{id:'main'}],
 objects:[
  {id:'fill',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:20,height:10},style:{fill:'#112233',stroke:'#445566',strokeWidth:2},bindings:[point('fill','rangeColor',[POINT_A],{ranges:[{min:0,max:50,color:'#ff0000'},{min:50,max:100,color:'#00ff00'}],defaultColor:'#123456',unknownColor:'#777777'})],actions:[]},
  {id:'label',type:'text',layerId:'main',transform:[1,0,0,1,0,40],geometry:{width:60,height:16},style:{fill:'#111111'},bindings:[point('text','identity',[POINT_B],{})],actions:[]},
  {id:'line',type:'polyline',layerId:'main',transform:[1,0,0,1,5,70],geometry:{closed:false,points:[{x:0,y:0},{x:20,y:10}]},style:{stroke:'#123456'},bindings:[point('flow','bool',[POINT_C],{})],actions:[]},
  {id:'level',type:'rect',layerId:'main',transform:[1,0,0,1,100,50],geometry:{width:10,height:20},style:{fill:'#123456',stroke:'#abcdef',strokeWidth:2},bindings:[point('level','mapRange',[POINT_D],{ranges:[{min:0,max:50,level:0.25},{min:50,max:100,level:0.75}],defaultLevel:0,unknownLevel:0.5})],actions:[]},
  {id:'blink',type:'rect',layerId:'main',transform:[1,0,0,1,40,70],geometry:{width:8,height:8},style:{fill:'#334455',opacity:0.8},bindings:[point('blink','bool',[POINT_C],{})],actions:[]},
  {id:'image',type:'image',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings:[],actions:[]},
  {id:'star',type:'star',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings:[],actions:[]}
 ]
}
const samplesA={[POINT_A]:good(10),[POINT_B]:good(42),[POINT_C]:good(true),[POINT_D]:good(25)}
const samplesB={[POINT_A]:good(60),[POINT_B]:good(99),[POINT_C]:good(true),[POINT_D]:good(60)}

test('数据更新增量更新与全量重绘的节点属性一致且节点身份保持',()=>{
 const modelA=buildSceneModel(runtimeScene,samplesA,true),modelB=buildSceneModel(runtimeScene,samplesB,true)
 assert.ok(modelA&&modelB)
 const fullTarget=target();drawScene(fullTarget,engine,modelB,1)
 const live=target(),state=createSceneState()
 applySceneModel(live,engine,modelA,1,undefined,{},state)
 const before=live.children.slice()
 applySceneModel(live,engine,modelB,1,undefined,{},state)
 assert.equal(live.children.length,fullTarget.children.length)
 for(let index=0;index<before.length;index++)assert.equal(live.children[index],before[index],'已有节点必须复用而不重建')
 assert.deepEqual(snapshot(live),snapshot(fullTarget))
 assert.equal(state.nodes.size,7)
 assert.equal(live.children[0].props.fill,'#00ff00','颜色绑定更新到已有节点')
 assert.equal(live.children[1].props.text,'99','文本绑定更新到已有节点')
})

test('增量绘制按可见集合新增、删除与不可见切换',()=>{
 const live=target(),state=createSceneState()
 const firstA=shape('a','rect',{geometry:{width:10,height:10},style:{fill:'#111111'}})
 applySceneModel(live,engine,sceneModel(firstA,shape('b','ellipse',{geometry:{width:10,height:10}})),1,undefined,{},state)
 const kept=live.children[0],removed=live.children[1]
 applySceneModel(live,engine,sceneModel(firstA,shape('c','rect',{geometry:{width:10,height:10}})),1,undefined,{},state)
 assert.equal(live.children.length,2)
 assert.equal(live.children[0],kept,'未变化图元必须保持身份')
 assert.ok(live.children[1] instanceof Rect)
 assert.ok(!live.children.includes(removed),'删除的图元必须从画布移除')
 assert.equal(state.nodes.size,2)
 applySceneModel(live,engine,sceneModel(shape('a','rect',{geometry:{width:10,height:10},visible:false}),shape('c','rect',{geometry:{width:10,height:10}})),1,undefined,{},state)
 assert.equal(live.children.length,1,'不可见图元不得挂节点')
 assert.equal(state.nodes.size,1)
 applySceneModel(live,engine,sceneModel(firstA,shape('c','rect',{geometry:{width:10,height:10}})),1,undefined,{},state)
 assert.equal(live.children.length,2,'重新可见的图元按新增处理')
})

test('图元类型变化时删除并重建节点',()=>{
 const live=target(),state=createSceneState()
 applySceneModel(live,engine,sceneModel(shape('x','rect',{geometry:{width:10,height:10}})),1,undefined,{},state)
 const rect=live.children[0]
 assert.ok(rect instanceof Rect)
 applySceneModel(live,engine,sceneModel(shape('x','ellipse',{geometry:{width:10,height:10}})),1,undefined,{},state)
 assert.ok(live.children[0] instanceof Ellipse)
 assert.notEqual(live.children[0],rect)
 assert.equal(state.nodes.size,1)
})

test('液位内层矩形随数据更新同步高度与裁切',()=>{
 const levelShape=value=>shape('lv','rect',{geometry:{width:10,height:20},style:{fill:'#123456',stroke:'#abcdef',strokeWidth:2},matrix:[1,0,0,1,100,50],level:value})
 const live=target(),state=createSceneState()
 applySceneModel(live,engine,sceneModel(levelShape(0.25)),1,undefined,{},state)
 const base=live.children[0],inner=live.children[1]
 assert.equal(base.props.fill,undefined,'液位底图只保留描边')
 assert.equal(base.props.stroke,'#abcdef')
 assert.equal(inner.props.height,5)
 assert.equal(inner.matrix.f,65)
 applySceneModel(live,engine,sceneModel(levelShape(0.75)),1,undefined,{},state)
 assert.equal(live.children[0],base)
 assert.equal(live.children[1],inner,'液位内层矩形必须复用')
 assert.equal(inner.props.height,15)
 assert.equal(inner.matrix.f,55)
 assert.equal(state.nodes.size,1)
})

test('图片就绪与 url 变化增量更新且未知图元占位保持',()=>{
 const hash='a'.repeat(64)
 const imageShape=()=>shape('img','image',{geometry:{width:10,height:10,assetHash:hash}})
 const live=target(),state=createSceneState()
 applySceneModel(live,engine,sceneModel(imageShape()),1,undefined,{},state)
 assert.ok(live.children[0] instanceof Group)
 assert.equal(live.children[0].children[1].props.text,'图片不可用')
 applySceneModel(live,engine,sceneModel(imageShape()),1,undefined,{[hash]:'blob:first'},state)
 const image=live.children[0]
 assert.ok(image instanceof Image)
 assert.equal(image.props.url,'blob:first')
 applySceneModel(live,engine,sceneModel(imageShape()),1,undefined,{[hash]:'blob:second'},state)
 assert.equal(live.children[0],image,'图片 url 变化不应重建节点')
 assert.equal(image.props.url,'blob:second')
 const unknown=target(),unknownState=createSceneState()
 applySceneModel(unknown,engine,sceneModel(shape('u','star',{geometry:{width:4,height:4}})),1,undefined,{},unknownState)
 assert.ok(unknown.children[0] instanceof Group)
 assert.equal(unknown.children[0].children[1].props.text,'未支持图元')
})

test('点击回调 payload 增量更新且监听器只绑定一次',()=>{
 let bindings=0
 class CountingRect extends Shape{on(name,fn){bindings++;super.on(name,fn)}}
 const countingEngine={...engine,Rect:CountingRect}
 const leaf=(pointId,navigateTarget='')=>shape('leaf','rect',{geometry:{width:10,height:10},pointId,navigateTarget})
 const live=target(),state=createSceneState(),calls=[]
 const click=value=>calls.push(value)
 applySceneModel(live,countingEngine,sceneModel(leaf(POINT_A)),1,click,{},state)
 assert.equal(bindings,1)
 const node=live.children[0]
 node.events.tap()
 assert.deepEqual(calls,[{objectId:'leaf',pointId:POINT_A}])
 applySceneModel(live,countingEngine,sceneModel(leaf(POINT_B,POINT_C)),1,click,{},state)
 assert.equal(live.children[0],node)
 assert.equal(bindings,1,'数据更新不得重复绑定监听器')
 node.events.tap()
 assert.deepEqual(calls,[{objectId:'leaf',pointId:POINT_A},{objectId:'leaf',pointId:POINT_B,navigateTarget:POINT_C}])
 applySceneModel(live,countingEngine,sceneModel(shape('leaf','rect',{geometry:{width:10,height:10}})),1,click,{},state)
 assert.equal(node.props.hittable,false)
 node.events.tap()
 assert.equal(calls.length,2,'不可点击时不得触发回调')
 applySceneModel(live,countingEngine,sceneModel(leaf(POINT_B)),1,click,{},state)
 node.events.tap()
 assert.deepEqual(calls[2],{objectId:'leaf',pointId:POINT_B})
 assert.equal(bindings,1)
})

test('blink/flow 条目按 objectId 原位合并并保留偏移与相位',()=>{
 const modelA=buildSceneModel(runtimeScene,samplesA,true),modelB=buildSceneModel(runtimeScene,samplesB,true)
 const live=target(),state=createSceneState()
 const drawnA=applySceneModel(live,engine,modelA,1,undefined,{},state)
 assert.equal(drawnA.blinkShapes.length,1)
 assert.equal(drawnA.flowShapes.length,1)
 const blinkEntry=drawnA.blinkShapes[0],flowEntry=drawnA.flowShapes[0]
 flowEntry.offset=12
 const drawnB=applySceneModel(live,engine,modelB,1,undefined,{},state)
 assert.equal(drawnB.blinkShapes[0],blinkEntry,'blink 条目必须原位合并')
 assert.equal(drawnB.flowShapes[0],flowEntry,'flow 条目必须原位合并')
 assert.equal(drawnB.flowShapes[0].offset,12,'数据更新必须保留 flow 偏移')
 assert.equal(drawnB.flowShapes[0].shape,flowEntry.shape)
 const offModel=buildSceneModel(runtimeScene,{...samplesB,[POINT_C]:good(false)},true)
 const drawnOff=applySceneModel(live,engine,offModel,1,undefined,{},state)
 assert.equal(drawnOff.blinkShapes.length,0)
 assert.equal(drawnOff.flowShapes.length,0)
 assert.equal(blinkEntry.shape.opacity,0.8,'blink 关闭后恢复基础透明度')
 assert.equal(flowEntry.shape.dashOffset,0,'flow 关闭后重置偏移')
 assert.equal(state.blink.size,0)
 assert.equal(state.flow.size,0)
})

test('增量 API 与全量 API 一致校验画布缩放',()=>{
 assert.throws(()=>applySceneModel(target(),engine,sceneModel(),0),/invalid canvas scale/)
 assert.throws(()=>drawScene(target(),engine,sceneModel(),Number.NaN),/invalid canvas scale/)
})

// ---------------------------------------------------------------------------
// 组件级：esbuild + 假 leafer-ui 挂载真实 SceneCanvas.vue，断言数据更新不销毁
// Leafer、不重建动画计时器且节点身份保持。
// ---------------------------------------------------------------------------
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const fakeLeafer=[
 'const stats=()=>globalThis.__leaferStats||(globalThis.__leaferStats={created:0,destroyed:0,removed:0})',
 'class Shape{constructor(props){this.props=props||{};this.events={};this.children=[];for(const key of ["opacity","dashOffset"])Object.defineProperty(this,key,{get:()=>this.props[key],set:value=>{this.props[key]=value}})}',
 ' setTransform(matrix){this.matrix=matrix}',
 ' add(item){this.children.push(item)}',
 ' on(name,fn){this.events[name]=fn}}',
 'export class Rect extends Shape{}',
 'export class Ellipse extends Shape{}',
 'export class Text extends Shape{}',
 'export class Line extends Shape{}',
 'export class Group extends Shape{}',
 'export class Image extends Shape{}',
 'export class Leafer{constructor(options){this.options=options;this.children=[];stats().created++;globalThis.__leaferLast=this}',
 ' add(item){this.children.push(item)}',
 ' remove(item){const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1);stats().removed++}',
 ' destroy(){stats().destroyed++}}',
 'export const PointerEvent={TAP:"tap"}'
].join('\n')
const bundled=await build({entryPoints:[resolve(root,'src/shared/scene/renderer/SceneCanvas.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'scene-canvas-test',setup(plugin){
 plugin.onResolve({filter:/^leafer-ui$/},()=>({path:'leafer-ui',namespace:'fake-leafer'}))
 plugin.onLoad({filter:/.*/,namespace:'fake-leafer'},()=>({contents:fakeLeafer,loader:'js'}))
 plugin.onLoad({filter:/\.vue$/},async args=>{const source=await readFile(args.path,'utf8'),descriptor=parse(source,{filename:args.path}).descriptor;return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const sceneCanvasCode=bundled.outputFiles[0].text.replaceAll('"vue"',JSON.stringify(vueModuleURL()))
const {default:SceneCanvas}=await import('data:text/javascript;base64,'+Buffer.from(sceneCanvasCode).toString('base64'))

class TestNode{
 constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.listeners={};this.style={};this.tagName=type.toUpperCase()}
 addEventListener(name,fn){(this.listeners[name]??=[]).push(fn)}
 removeEventListener(){}
 get parentElement(){return this.parent}
}
const renderer=createRenderer({
 createElement:type=>new TestNode(type),
 createText(text){const node=new TestNode('#text');node.text=text;return node},
 createComment(text){const node=new TestNode('#comment');node.text=text;return node},
 setText(node,text){node.text=text},
 setElementText(node,text){node.text=text;node.children=[]},
 parentNode:node=>node.parent,
 nextSibling(node){if(!node.parent)return null;const siblings=node.parent.children;return siblings[siblings.indexOf(node)+1]||null},
 insert(node,parent,anchor){if(node.parent){const index=node.parent.children.indexOf(node);if(index>=0)node.parent.children.splice(index,1)}node.parent=parent;const index=anchor?parent.children.indexOf(anchor):-1;if(index<0)parent.children.push(node);else parent.children.splice(index,0,node)},
 remove(node){if(node.parent){const index=node.parent.children.indexOf(node);if(index>=0)node.parent.children.splice(index,1);node.parent=null}},
 patchProp(node,key,_old,value){node.props[key]=value},
})
// 组件测试环境：伪造动画帧/尺寸观察器，计时器只记录不执行。
function fakeEnvironment(){
 const original={window:globalThis.window,document:globalThis.document,ResizeObserver:globalThis.ResizeObserver,requestAnimationFrame:globalThis.requestAnimationFrame,cancelAnimationFrame:globalThis.cancelAnimationFrame,setInterval:globalThis.setInterval,clearInterval:globalThis.clearInterval}
 globalThis.window={addEventListener(){},removeEventListener(){}}
 globalThis.document={hidden:false}
 globalThis.ResizeObserver=class{constructor(callback){this.callback=callback}observe(){}disconnect(){}}
 let sequence=0
 const frames=new Map(),intervals=new Map(),creations=[]
 globalThis.requestAnimationFrame=callback=>{const id=++sequence;frames.set(id,callback);return id}
 globalThis.cancelAnimationFrame=id=>{frames.delete(id)}
 globalThis.setInterval=(callback,delay)=>{const id=++sequence;intervals.set(id,{callback,delay});creations.push(delay);return id}
 globalThis.clearInterval=id=>{intervals.delete(id)}
 globalThis.__leaferStats={created:0,destroyed:0,removed:0}
 globalThis.__leaferLast=undefined
 return {frames,intervals,creations,restore(){for(const key of Object.keys(original)){if(original[key]===undefined)delete globalThis[key];else globalThis[key]=original[key]}}}
}
async function settle(environment){
 for(let round=0;round<16;round++){
  await Promise.resolve();await nextTick()
  const pending=[...environment.frames.entries()];environment.frames.clear()
  for(const [,callback] of pending)callback()
  await Promise.resolve();await nextTick()
 }
}
// 组件测试画面：颜色/文本随数据变化，另含闪烁矩形与流动折线（各一个动画计时器）。
const componentScene={
 canvas:{width:200,height:100,background:'#ffffff'},
 layers:[{id:'main'}],
 objects:[
  {id:'fill',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:20,height:10},style:{fill:'#112233'},bindings:[point('fill','rangeColor',[POINT_A],{ranges:[{min:0,max:50,color:'#ff0000'},{min:50,max:100,color:'#00ff00'}],defaultColor:'#123456',unknownColor:'#777777'})],actions:[]},
  {id:'label',type:'text',layerId:'main',transform:[1,0,0,1,0,40],geometry:{width:60,height:16},style:{fill:'#111111'},bindings:[point('text','identity',[POINT_B],{})],actions:[]},
  {id:'blink',type:'rect',layerId:'main',transform:[1,0,0,1,40,70],geometry:{width:8,height:8},style:{fill:'#334455',opacity:0.8},bindings:[point('blink','bool',[POINT_C],{})],actions:[]},
  {id:'line',type:'polyline',layerId:'main',transform:[1,0,0,1,5,80],geometry:{closed:false,points:[{x:0,y:0},{x:20,y:10}]},style:{stroke:'#123456'},bindings:[point('flow','bool',[POINT_C],{})],actions:[]}
 ]
}

for(const delta of [false,true])test(`组件级：${delta?'delta':'全量'}高频同值样本保留实际动画相位，坏品质停止动画`,async()=>{
 const environment=fakeEnvironment()
 let app
 try{
  let scene=structuredClone(componentScene),samples={...samplesA}
  const models=ref(buildSceneModel(scene,samples,true))
  const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model:models.value,label:'动画相位回归'})}})
  app=renderer.createApp(Host);app.mount(new TestNode('root'))
  await settle(environment)
  const leaf=globalThis.__leaferLast,blink=leaf.children[2],flow=leaf.children[3]
  const tick=delay=>{
   const matching=[...environment.intervals.values()].filter(timer=>timer.delay===delay)
   assert.equal(matching.length,1)
   matching[0].callback()
  }
  tick(500);tick(120);tick(120);tick(120)
  assert.equal(blink.opacity,0.8*0.2)
  assert.equal(flow.dashOffset,12)
  // A 100 ms collector frame can replace the sample even when value/quality stay
  // true/good. These five frames occur before the next 500 ms blink tick.
  for(let frame=1;frame<=5;frame++){
   samples={...samples,[POINT_C]:{...good(true),timestamp:frame*100}}
   const model=buildSceneModel(scene,samples,true,...(delta?[new Set([POINT_C])]:[]))
   if(delta)assert.deepEqual(model.changedIds,['blink','line'])
   models.value=model
   await settle(environment)
   assert.equal(blink.opacity,0.8*0.2,`frame ${frame} must remain in the dim half-cycle`)
   assert.equal(flow.dashOffset,12,`frame ${frame} must retain the drawn dash offset`)
   assert.equal(globalThis.__leaferLast,leaf)
   assert.deepEqual(environment.creations,[500,120],'data refresh must not restart timers')
  }
  // A genuine base-opacity edit takes effect while preserving the active phase.
  scene=structuredClone(scene);scene.objects[2].style.opacity=0.6
  models.value=buildSceneModel(scene,samples,true)
  await settle(environment)
  assert.equal(blink.opacity,0.6*0.2)
  assert.equal(flow.dashOffset,12)
  tick(500);tick(120)
  assert.equal(blink.opacity,0.6)
  assert.equal(flow.dashOffset,16)
  samples={...samples,[POINT_C]:{quality:'bad',value:true,timestamp:600}}
  models.value=buildSceneModel(scene,samples,true,...(delta?[new Set([POINT_C])]:[]))
  await settle(environment)
  assert.equal(environment.intervals.size,0,'bad quality cannot continue a healthy animation')
  assert.equal(blink.opacity,0.6)
  assert.equal(flow.dashOffset,0)
  samples={...samples,[POINT_C]:{...good(true),timestamp:700}}
  models.value=buildSceneModel(scene,samples,true,...(delta?[new Set([POINT_C])]:[]))
  await settle(environment)
  assert.equal(blink.opacity,0.6,'recovery starts a fresh visible half-cycle')
  assert.equal(flow.dashOffset,0)
  tick(500);tick(120)
  assert.equal(blink.opacity,0.6*0.2)
  assert.equal(flow.dashOffset,4)
  app.unmount();app=undefined
  await settle(environment)
  assert.equal(environment.intervals.size,0)
 }finally{app?.unmount();environment.restore()}
})

test('组件级：数据更新不销毁 Leafer、不重启动画计时器且节点身份保持',async()=>{
 const environment=fakeEnvironment()
 try{
  const modelA=buildSceneModel(componentScene,samplesA,true),modelB=buildSceneModel(componentScene,samplesB,true)
  assert.ok(modelA&&modelB)
  const models=ref(modelA),zoom=ref(1)
  const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model:models.value,label:'增量测试画面',interactive:true,zoom:zoom.value})}})
  const host=new TestNode('root'),app=renderer.createApp(Host)
  app.mount(host)
  await settle(environment)
  const firstLeafer=globalThis.__leaferLast
  assert.ok(firstLeafer,'必须创建 Leafer')
  assert.equal(globalThis.__leaferStats.created,1)
  assert.equal(globalThis.__leaferStats.destroyed,0)
  assert.equal(firstLeafer.children.length,4)
  assert.equal(environment.intervals.size,2,'blink 与 flow 计时器各创建一次')
  assert.deepEqual(environment.creations,[500,120])
  const shapes=firstLeafer.children.slice()
  models.value=modelB
  await settle(environment)
  assert.equal(globalThis.__leaferStats.created,1,'数据更新不得重建 Leafer')
  assert.equal(globalThis.__leaferStats.destroyed,0,'数据更新不得销毁 Leafer')
  assert.equal(environment.intervals.size,2,'数据更新不得重启动画计时器')
  assert.deepEqual(environment.creations,[500,120])
  assert.equal(globalThis.__leaferLast,firstLeafer)
  assert.equal(firstLeafer.children.length,4)
  for(let index=0;index<shapes.length;index++)assert.equal(firstLeafer.children[index],shapes[index],'节点身份必须保持')
  assert.equal(firstLeafer.children[0].props.fill,'#00ff00','颜色绑定更新到已有节点')
  assert.equal(firstLeafer.children[1].props.text,'99','文本绑定更新到已有节点')
  // 模拟 10Hz 连续数据更新：反复切换同一场景的两个样本快照。
  for(let round=0;round<6;round++){
   models.value=round%2===0?modelA:modelB
   await settle(environment)
   assert.equal(globalThis.__leaferStats.destroyed,0,'连续数据更新不得销毁 Leafer')
   assert.equal(globalThis.__leaferStats.created,1,'连续数据更新不得重建 Leafer')
   assert.equal(environment.creations.length,2,'连续数据更新不得重启动画计时器')
   assert.equal(firstLeafer.children[0].props.fill,round%2===0?'#ff0000':'#00ff00','颜色绑定逐帧更新')
   for(let index=0;index<shapes.length;index++)assert.equal(firstLeafer.children[index],shapes[index],'逐帧更新必须保持节点身份')
  }
  // F-08：缩放/尺寸变化默认先做 CSS 位图预览；本用例的假 Leafer 不在 view 下创建
  // canvas，因此按设计安全回退为“立即完整重建”（预览与 120ms 稳定重建细节见
  // sceneCanvasZoom.test.mjs）。无论走哪条路径，动画计时器都复用、不重启。
  zoom.value=2
  await settle(environment)
  assert.equal(globalThis.__leaferStats.destroyed,1,'缩放变化必须全量重建 Leafer')
  assert.equal(globalThis.__leaferStats.created,2)
  assert.equal(environment.creations.length,2,'全量重建复用已有动画计时器')
  const zoomedLeafer=globalThis.__leaferLast
  assert.notEqual(zoomedLeafer,firstLeafer)
  assert.equal(zoomedLeafer.children.length,4)
  const zoomedShapes=zoomedLeafer.children.slice()
  models.value=modelA
  await settle(environment)
  assert.equal(globalThis.__leaferStats.destroyed,1,'全量重建后的数据更新仍走增量')
  assert.equal(globalThis.__leaferStats.created,2)
  for(let index=0;index<zoomedShapes.length;index++)assert.equal(zoomedLeafer.children[index],zoomedShapes[index])
  assert.equal(zoomedLeafer.children[0].props.fill,'#ff0000')
  app.unmount()
  await settle(environment)
  assert.equal(globalThis.__leaferStats.destroyed,2,'卸载销毁 Leafer')
  assert.equal(environment.intervals.size,0,'卸载清理动画计时器')
 }finally{environment.restore()}
})

for(const runtime of [true,false])test(`组件级：${runtime?'运行样本交给引擎不多等一帧':'预览保留帧合并'}，切版本或卸载不再触碰旧节点`,async()=>{
 const environment=fakeEnvironment()
 let app
 try{
  const scene=structuredClone(componentScene)
  const model=ref(buildSceneModel(scene,samplesA,true))
  const scope=ref(runtime?{kind:'runtime',key:'synthetic',version:'v1'}:undefined)
  app=renderer.createApp({render:()=>h(SceneCanvas,{model:model.value,label:'帧边界',assetScope:scope.value})})
  app.mount(new TestNode('root'))
  await settle(environment)
  const original=globalThis.__leaferLast,rect=original.children[0]
  assert.equal(rect.props.fill,'#ff0000')
  assert.equal(environment.frames.size,0)
  model.value=buildSceneModel(scene,samplesB,true)
  model.value=buildSceneModel(scene,{...samplesB,[POINT_A]:{quality:'bad',value:null}},true)
  await nextTick();await nextTick()
  assert.equal(environment.frames.size,runtime?0:1)
  assert.equal(rect.props.fill,runtime?'#777777':'#ff0000')
  await settle(environment)
  assert.equal(rect.props.fill,'#777777')
  assert.equal(globalThis.__leaferLast,original)
  model.value=buildSceneModel(scene,samplesB,true)
  if(runtime)scope.value={...scope.value,version:'v2'}
  await nextTick();await nextTick()
  assert.equal(rect.props.fill,'#777777','等待中的帧或已失效的视图不能提前写入')
  assert.equal(environment.frames.size,1)
  await settle(environment)
  assert.equal(globalThis.__leaferLast.children[0].props.fill,'#00ff00')
  assert.equal(globalThis.__leaferStats.created,runtime?2:1)
  const last=globalThis.__leaferLast.children[0]
  model.value=buildSceneModel(scene,samplesA,true)
  await nextTick()
  app.unmount();app=undefined
  await settle(environment)
  assert.equal(last.props.fill,'#00ff00')
  assert.equal(environment.frames.size,0)
  assert.equal(environment.intervals.size,0)
  assert.equal(globalThis.__leaferStats.destroyed,globalThis.__leaferStats.created)
 }finally{app?.unmount();environment.restore()}
})
