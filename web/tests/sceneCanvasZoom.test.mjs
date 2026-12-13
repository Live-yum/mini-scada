import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {test} from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,defineComponent,h,nextTick,ref} from 'vue'
import {drawScene} from '../src/shared/scene/renderer/sceneCanvas'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {clampZoom} from '../src/shared/scene/model/sceneViewport'

// F-08 组件级用例：缩放预览使用 Leafer 原生 viewport transform + resize，不再对 canvas DOM 做 CSS transform。
// 覆盖：缩放期间引擎矩阵与命中坐标同步、稳定后清晰重绘、数据变化/回退/卸载清理、无原生 resize 时安全回退。

const POINT_A='a'.repeat(32),POINT_B='b'.repeat(32),POINT_C='c'.repeat(32),POINT_D='d'.repeat(32)
const good=value=>({quality:'good',value})
const point=(property,op,ids,params={})=>({property,op,pointIds:ids,params,badPolicy:'placeholder'})

// 颜色/文本/闪烁/流动四类图元：既有数据绑定与动画计时器，也与全量绘制做结构比较。
const zoomScene={canvas:{width:200,height:100,background:'#ffffff'},layers:[{id:'main'}],objects:[
 {id:'fill',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:20,height:10},style:{fill:'#112233'},bindings:[point('fill','enumColor',[POINT_A],{trueColor:'#00ff00',falseColor:'#ff0000',unknownColor:'#777777'})],actions:[]},
 {id:'label',type:'text',layerId:'main',transform:[1,0,0,1,0,40],geometry:{width:60,height:16,text:''},style:{fill:'#111111'},bindings:[point('text','identity',[POINT_B])],actions:[]},
 {id:'blink',type:'rect',layerId:'main',transform:[1,0,0,1,40,70],geometry:{width:8,height:8},style:{fill:'#334455',opacity:0.8},bindings:[point('blink','bool',[POINT_C])],actions:[]},
 {id:'line',type:'polyline',layerId:'main',transform:[1,0,0,1,5,80],geometry:{closed:false,points:[{x:0,y:0},{x:20,y:10}]},style:{stroke:'#123456'},bindings:[point('flow','bool',[POINT_D])],actions:[]}
]}
const samplesA={[POINT_A]:good(true),[POINT_B]:good(42),[POINT_C]:good(true),[POINT_D]:good(true)}
const samplesB={[POINT_A]:good(false),[POINT_B]:good(99),[POINT_C]:good(true),[POINT_D]:good(true)}

// 与 SceneCanvas.render 相同的 scale 推导：测试宿主 TestNode 没有 clientWidth，回退 800。
function expectedScale(model,zoom){return Math.min(800/model.width,600/model.height,1)*clampZoom(Number(zoom))}

// 画布快照：类名、属性、矩阵与嵌套子节点，用于和全量绘制逐字段比较。
function snapshot(children){return children.map(item=>({name:item.constructor.name,props:item.props,matrix:item.matrix,children:(item.children||[]).map(child=>({name:child.constructor.name,props:child.props,matrix:child.matrix}))}))}
class Shape{constructor(props){this.props=props||{};this.events={};this.children=[]}setTransform(matrix){this.matrix=matrix}add(item){this.children.push(item)}on(name,fn){this.events[name]=fn}}
class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}
function drawTarget(){return {children:[],add(item){this.children.push(item)},remove(item){const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1)}}}
// 与“直接按最终 scale 全量重建”比较：interactive 与组件一致（可点击图元属性相同）。
function assertFullDrawEqual(children,model,scale){
 const fresh=drawTarget()
 drawScene(fresh,engine,model,scale,()=>{})
 assert.deepEqual(snapshot(children),snapshot(fresh.children),'重建后的画布必须与直接按最终 scale 全量绘制逐项一致')
}

// 假 leafer-ui：Leafer 在 view 下创建 canvas，并模拟 2.3.x 原生视口 scaleX/scaleY/resize。统计创建/销毁/重置次数。
const fakeLeafer=[
 'const stats=()=>globalThis.__leaferStats||(globalThis.__leaferStats={created:0,destroyed:0,removed:0,shapeCreated:0,resized:0,forced:0})',
 'class Shape{constructor(props){this.props=props||{};this.events={};this.children=[];stats().shapeCreated++}',
 ' setTransform(matrix){this.matrix=matrix}',
 ' add(item){this.children.push(item)}',
 ' on(name,fn){this.events[name]=fn}}',
 'export class Rect extends Shape{}',
 'export class Ellipse extends Shape{}',
 'export class Text extends Shape{}',
 'export class Line extends Shape{}',
 'export class Group extends Shape{}',
 'export class Image extends Shape{}',
 'export class Leafer{constructor(options){this.options=options;this.children=[];stats().created++;globalThis.__leaferLast=this;if(!globalThis.__leaferNoResize)this.resize=size=>{this.options.width=size.width;this.options.height=size.height;stats().resized++}',
 ' if(options.view&&!globalThis.__leaferNoCanvas){const canvas=globalThis.document.createElement("canvas");canvas.tagName="CANVAS";this.canvas=canvas;if(typeof options.view.appendChild==="function")options.view.appendChild(canvas);else(options.view.children||(options.view.children=[])).push(canvas)}}',
 ' add(item){this.children.push(item)}',
 ' forceRender(bounds,sync){if(sync)stats().forced++}',
 ' remove(item){const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1);stats().removed++}',
 ' destroy(){stats().destroyed++;const canvas=this.canvas,view=this.options.view;if(canvas&&view&&view.children){const index=view.children.indexOf(canvas);if(index>=0)view.children.splice(index,1)}this.canvas=undefined}}',
 'export const PointerEvent={TAP:"tap"}'
].join('\n')
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundled=await build({entryPoints:[resolve(root,'src/shared/scene/renderer/SceneCanvas.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'scene-canvas-zoom-test',setup(plugin){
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
 appendChild(node){node.parent=this;this.children.push(node);return node}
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
// 组件测试环境：伪造动画帧/尺寸观察器/稳定计时器，计时器只记录由测试手动触发。
function fakeEnvironment(){
 const original={window:globalThis.window,document:globalThis.document,ResizeObserver:globalThis.ResizeObserver,requestAnimationFrame:globalThis.requestAnimationFrame,cancelAnimationFrame:globalThis.cancelAnimationFrame,setInterval:globalThis.setInterval,clearInterval:globalThis.clearInterval,setTimeout:globalThis.setTimeout,clearTimeout:globalThis.clearTimeout,__leaferNoResize:globalThis.__leaferNoResize}
 globalThis.window={addEventListener(){},removeEventListener(){}}
 globalThis.document={hidden:false,createElement:type=>new TestNode(type)}
 globalThis.ResizeObserver=class{constructor(callback){this.callback=callback}observe(){}disconnect(){}}
 let sequence=0
 const frames=new Map(),intervals=new Map(),timeouts=new Map(),creations=[]
 globalThis.requestAnimationFrame=callback=>{const id=++sequence;frames.set(id,callback);return id}
 globalThis.cancelAnimationFrame=id=>frames.delete(id)
 globalThis.setInterval=(callback,delay)=>{const id=++sequence;intervals.set(id,{callback,delay});creations.push(delay);return id}
 globalThis.clearInterval=id=>intervals.delete(id)
 globalThis.setTimeout=(callback,delay)=>{const id=++sequence;timeouts.set(id,{callback,delay});return id}
 globalThis.clearTimeout=id=>timeouts.delete(id)
 globalThis.__leaferNoResize=false
 globalThis.__leaferStats={created:0,destroyed:0,removed:0,shapeCreated:0,resized:0,forced:0}
 globalThis.__leaferLast=undefined
 return {frames,intervals,timeouts,creations,restore(){for(const key of Object.keys(original)){if(original[key]===undefined)delete globalThis[key];else globalThis[key]=original[key]}}}
}
async function settle(environment){
 for(let round=0;round<16;round+=1){
  await Promise.resolve();await nextTick()
  const pending=[...environment.frames.entries()];environment.frames.clear()
  for(const [,callback] of pending)callback()
  await Promise.resolve();await nextTick()
 }
}
// 手动触发全部待执行的 setTimeout（预览稳定重建），随后用 settle 排空 rAF。
async function fireTimeouts(environment){
 const pending=[...environment.timeouts.entries()];environment.timeouts.clear()
 for(const [,timer] of pending)timer.callback()
 await settle(environment)
}
function mountCanvas({model,zoom,viewport}){
 const models=ref(model),zoomRef=ref(zoom)
 const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model:models.value,label:'F-08 缩放预览',interactive:true,zoom:zoomRef.value,viewport})}})
 const hostNode=new TestNode('root'),app=renderer.createApp(Host)
 app.mount(hostNode)
 return {models,zoom:zoomRef,hostNode,app}
}
function findHost(node){
 if(node.props&&node.props.class==='canvas')return node
 for(const child of node.children||[]){const found=findHost(child);if(found)return found}
 return null
}
function canvasOf(host){return host.children[0].children.find(child=>child.tagName==='CANVAS')}
// Compare effective matrices (node transform × viewport) with a fresh draw.
function checkViewport(leaf,model,scale){
 const nodes=leaf.children.map(shape=>{
  const matrix=Object.fromEntries(Object.entries(shape.matrix).map(([key,value])=>[key,value*leaf.scaleX]))
  return Object.assign(Object.create(Object.getPrototypeOf(shape)),shape,{matrix})
 })
 assertFullDrawEqual(nodes,model,scale)
}
for(const [start,steps] of [[1,[1.25,1.5,2,2.5]],[2,[1.5,1,0.8]],[1,[2,1]]]){
 test('连续缩放和回退共享同一画布、拾取矩阵及动画时钟 '+steps.join('/'),async()=>{
  const environment=fakeEnvironment()
  try{
   const model=buildSceneModel(zoomScene,samplesA,true)
   const mounted=mountCanvas({model,zoom:start})
   await settle(environment)
   const first=globalThis.__leaferLast,stats=globalThis.__leaferStats
   const original=[...first.children],host=findHost(mounted.hostNode),canvas=canvasOf(host)
   assert.ok(canvas);assert.equal(original.length,4)
   for(const next of steps){
    mounted.zoom.value=next
    await settle(environment)
    assert.equal(globalThis.__leaferLast,first)
    assert.equal(first.scaleX,next/start)
    assert.equal(first.scaleY,next/start)
    assert.equal(canvasOf(host),canvas)
    assert.equal(canvas.style.transform,undefined)
    assert.equal(first.options.width,Math.ceil(model.width*next))
    assert.equal(first.options.height,Math.ceil(model.height*next))
    assert.equal(host.style.width,first.options.width+'px')
    assert.equal(host.style.height,first.options.height+'px')
    original.forEach((shape,index)=>assert.equal(first.children[index],shape))
    assert.equal(stats.removed,0)
    assert.equal(stats.shapeCreated,4)
    assert.equal(stats.created,1);assert.equal(stats.destroyed,0)
    assert.deepEqual(environment.creations,[500,120])
    assert.equal(environment.timeouts.size,0)
    checkViewport(first,model,expectedScale(model,next))
   }
   mounted.app.unmount()
   await settle(environment)
   assert.equal(stats.destroyed,1);assert.equal(environment.intervals.size,0)
  }finally{environment.restore()}
 })
}
test('缩放中数据更新沿用原节点，按当前视口显示',async()=>{
 const environment=fakeEnvironment()
 try{
  const model=buildSceneModel(zoomScene,samplesA,true),next=buildSceneModel(zoomScene,samplesB,true)
  const mounted=mountCanvas({model,zoom:1})
  await settle(environment)
  const first=globalThis.__leaferLast,original=[...first.children]
  mounted.zoom.value=2
  mounted.models.value=next
  await settle(environment)
  assert.equal(first.scaleX,2)
  assert.equal(first.children[0].props.fill,'#ff0000')
  assert.equal(first.children[1].props.text,'99')
  original.forEach((shape,index)=>assert.equal(first.children[index],shape))
  checkViewport(first,next,expectedScale(next,2))
  mounted.app.unmount()
 }finally{environment.restore()}
})

test('组件级：引擎不支持原生 resize 时缩放安全回退完整重建',async()=>{
 const environment=fakeEnvironment()
 try{
  globalThis.__leaferNoResize=true
  const model=buildSceneModel(zoomScene,samplesA,true)
  assert.ok(model)
  const mounted=mountCanvas({model,zoom:1})
  await settle(environment)
  const stats=globalThis.__leaferStats
  assert.equal(stats.created,1)
  const host=findHost(mounted.hostNode)
  mounted.zoom.value=2
  await settle(environment)
  assert.equal(stats.destroyed,1,'无 resize API 时必须回退完整重建（销毁）')
  assert.equal(stats.created,2,'无 resize API 时回退完整重建（重建）')
  assert.equal(environment.timeouts.size,0,'回退路径不创建预览计时器')
  const rebuilt=globalThis.__leaferLast
  assertFullDrawEqual(rebuilt.children,model,expectedScale(model,2))
  mounted.app.unmount()
  await settle(environment)
 }finally{environment.restore()}
})

// ---------------------------------------------------------------------------
// 6) 预览中卸载：清理稳定计时器与引擎视口变换，销毁 Leafer。
// ---------------------------------------------------------------------------
test('组件级：运行态适配缩放保留原生视口，不残留旧位图',async()=>{
 const environment=fakeEnvironment()
 try{
  const model=buildSceneModel(zoomScene,samplesA,true)
  assert.ok(model)
  const mounted=mountCanvas({model,zoom:1,viewport:{fit:'contain',align:'center',overflow:'auto'}})
  const host=findHost(mounted.hostNode)
  host.parentElement.offsetWidth=400;host.parentElement.offsetHeight=250
  await settle(environment)
  const stats=globalThis.__leaferStats, canvas=canvasOf(host)
  assert.ok(canvas)
  mounted.zoom.value=2
  await settle(environment)
  assert.equal(stats.created,1,'缩放预览不得重建 Leafer')
  assert.equal(stats.destroyed,0,'缩放预览不得销毁 Leafer')
  assert.ok(stats.resized>0,'预览必须调整 Leafer backing store')
  assert.equal(environment.timeouts.size,0,'不需要延迟重建')
  await fireTimeouts(environment)
  assert.equal(stats.created,1,'稳定后保留视口')
  assert.equal(stats.destroyed,0,'保留原有画布')
  assert.ok(stats.resized>0,'稳定前预览已同步 resize')
  assert.equal(canvasOf(host),canvas,'画布节点不变')
  assert.equal(canvas.style.transform,undefined,'canvas DOM 不使用 CSS transform')
  assert.equal(host.style.width,'800px')
  // 实时值更新走增量 patch，不重建。
  mounted.models.value=buildSceneModel(zoomScene,samplesB,true)
  await settle(environment)
  assert.equal(stats.created,1,'实时值更新不重建 Leafer')
  assert.equal(stats.destroyed,0,'实时值更新不销毁 Leafer')
  assert.equal(globalThis.__leaferLast.children[1].props.text,'99')
  assert.equal(host.style.width,'800px')
  mounted.app.unmount()
  await settle(environment)
 }finally{environment.restore()}
})
