import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {test,vi} from 'vitest'
import assert from 'node:assert/strict'
import {createHash} from 'node:crypto'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,defineComponent,h,nextTick,ref,shallowRef} from 'vue'
import {applySceneModel,applySceneModelChanges,createSceneState,drawScene} from '../src/shared/scene/renderer/sceneCanvas'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

// SceneCanvas patch API：delta 模型只重建受影响图元的 spec。
// 纯函数级用例覆盖“只读 changedIds/shapeById、不遍历 shapes”的契约以及与全量绘制
// 的节点等价性；组件级用例用 5000 图元 mock 验证只有 changed 图元被构造/更新。

class Shape{constructor(props){this.props=props||{};this.events={};this.children=[]}setTransform(matrix){this.matrix=matrix}add(item){this.children.push(item)}on(name,fn){this.events[name]=fn}}
class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}

// 画布桩：add/remove 与真实 Leafer 保持同样的子节点语义。
function target(){return {children:[],add(item){this.children.push(item)},remove(item){const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1)}}}

const POINT_FILL='a'.repeat(32),POINT_TEXT='b'.repeat(32),POINT_BLINK='c'.repeat(32),POINT_FLOW='d'.repeat(32),POINT_VIS='e'.repeat(32),POINT_VIS2='f'.repeat(32)
const HEX=n=>n.toString(16).padStart(32,'0')
const good=value=>({quality:'good',value})
const binding=(property,op,pointIds,params={})=>({property,op,pointIds,params,badPolicy:'placeholder'})
const shape=(id,type,extra={})=>({id,type,layerId:'main',transform:[1,0,0,1,0,0],geometry:type==='polyline'?{closed:false,points:[{x:0,y:0},{x:10,y:10}]}:{width:10,height:10},style:{fill:'#112233'},bindings:[],actions:[],...extra})

// 颜色/文本/闪烁/流动/静态五类图元；每个绑定测点只影响自己的图元。
const patchScene={canvas:{width:200,height:100,background:'#ffffff'},layers:[{id:'main'}],objects:[
 shape('fill','rect',{transform:[1,0,0,1,10,10],bindings:[binding('fill','enumColor',[POINT_FILL],{trueColor:'#00ff00',falseColor:'#ff0000',unknownColor:'#777777'})]}),
 shape('label','text',{transform:[1,0,0,1,0,40],geometry:{width:60,height:16,text:''},style:{fill:'#111111'},bindings:[binding('text','identity',[POINT_TEXT])]}),
 shape('blink','rect',{transform:[1,0,0,1,40,70],geometry:{width:8,height:8},style:{fill:'#334455',opacity:0.8},bindings:[binding('blink','bool',[POINT_BLINK])]}),
 shape('line','polyline',{transform:[1,0,0,1,5,80],geometry:{closed:false,points:[{x:0,y:0},{x:20,y:10}]},style:{stroke:'#123456'},bindings:[binding('flow','bool',[POINT_FLOW])]}),
 shape('static','rect',{transform:[1,0,0,1,80,10],geometry:{width:4,height:4},style:{fill:'#abcdef'}})
]}
const samplesA={[POINT_FILL]:good(true),[POINT_TEXT]:good(42),[POINT_BLINK]:good(true),[POINT_FLOW]:good(true)}

// 节点快照：类名、属性、矩阵与嵌套子节点，用于与全量绘制结果逐字段比较。
function snapshot(destination){
 return destination.children.map(item=>({name:item.constructor.name,props:{...item.props},matrix:item.matrix,children:(item.children||[]).map(child=>({name:child.constructor.name,props:{...child.props},matrix:child.matrix}))}))
}
function assertFullDrawEqual(destination,model){
 const fresh=target();drawScene(fresh,engine,model,1)
 assert.deepEqual(snapshot(destination),snapshot(fresh),'patch 结果必须与全量绘制逐字段一致')
}

// ---------------------------------------------------------------------------
// 1) delta 模型上的非枚举 patch 元数据：不污染 deepEqual/JSON，且与全量构建等价。
// ---------------------------------------------------------------------------
test('delta 模型挂非枚举 changedIds/shapeById 且与全量构建等价',()=>{
 const modelA=buildSceneModel(patchScene,samplesA,true)
 assert.ok(modelA)
 assert.equal(modelA.changedIds,undefined,'全量模型不挂 changedIds')
 assert.equal(modelA.shapeById,undefined,'全量模型不挂 shapeById')
 const samplesB={...samplesA,[POINT_FILL]:good(false)}
 const modelB=buildSceneModel(patchScene,samplesB,true,new Set([POINT_FILL]))
 assert.ok(modelB)
 // 非枚举：字段、JSON、deepEqual 都看不见。
 assert.deepEqual(Object.keys(modelB),['width','height','background','shapes','issues','truncated'])
 assert.equal(Object.getOwnPropertyDescriptor(modelB,'changedIds').enumerable,false)
 assert.equal(Object.getOwnPropertyDescriptor(modelB,'shapeById').enumerable,false)
 assert.equal(JSON.stringify(modelB),JSON.stringify(buildSceneModel({...patchScene},samplesB,true)))
 assert.deepEqual(modelB,buildSceneModel({...patchScene},samplesB,true),'delta 模型与同一文档全量构建 deepEqual')
 // patch 元数据内容：只含受影响图元，shape 与 model.shapes 中的对象同一引用。
 assert.equal(Object.getOwnPropertyDescriptor(modelB,'baseModel').enumerable,false)
 assert.equal(modelB.baseModel,modelA,'baseModel 必须是本 delta 的基准模型')
 assert.deepEqual(modelB.changedIds,['fill'])
 assert.ok(modelB.shapeById instanceof Map)
 assert.equal(modelB.shapeById.size,1)
 const fillSlot=modelB.shapes.findIndex(item=>item.id==='fill')
 assert.equal(modelB.shapeById.get('fill'),modelB.shapes[fillSlot])
 // 空变化集合仍然是 delta 模型：changedIds 为空数组而不是 undefined。
 const empty=buildSceneModel(patchScene,samplesB,true,new Set())
 assert.deepEqual(empty.changedIds,[])
 assert.equal(empty.shapeById.size,0)
 assert.deepEqual(empty,buildSceneModel({...patchScene},samplesB,true))
})

// ---------------------------------------------------------------------------
// 2) patch 更新：只更新受影响节点，未受影响节点身份与动画相位保持；
//    动画条目随 changed 增删。
// ---------------------------------------------------------------------------
test('patch 只更新受影响节点并保持动画相位，动画条目按 changed 增删',()=>{
 const modelA=buildSceneModel(patchScene,samplesA,true)
 const samplesB={...samplesA,[POINT_FILL]:good(false)}
 const modelB=buildSceneModel(patchScene,samplesB,true,new Set([POINT_FILL]))
 const live=target(),state=createSceneState()
 const drawnA=applySceneModel(live,engine,modelA,1,undefined,{},state)
 assert.equal(drawnA.blinkShapes.length,1)
 assert.equal(drawnA.flowShapes.length,1)
 const before=live.children.slice()
 const blinkEntry=drawnA.blinkShapes[0],flowEntry=drawnA.flowShapes[0]
 flowEntry.offset=12
 const drawnB=applySceneModelChanges(live,engine,modelB,1,undefined,{},state,modelB.changedIds)
 assert.equal(live.children.length,before.length,'节点数不变')
 for(let index=0;index<before.length;index++)assert.equal(live.children[index],before[index],'未受影响节点必须原样保留')
 assert.equal(live.children[0].props.fill,'#ff0000','颜色绑定更新到已有节点')
 assert.equal(drawnB.blinkShapes[0],blinkEntry,'未变化 blink 条目必须原位保留')
 assert.equal(drawnB.flowShapes[0],flowEntry,'未变化 flow 条目必须原位保留')
 assert.equal(drawnB.flowShapes[0].offset,12,'未变化 flow 偏移必须保留')
 assertFullDrawEqual(live,modelB)
 // 两个动画测点同时关闭：patch 删除条目并恢复基础属性。
 const samplesC={...samplesB,[POINT_BLINK]:good(false),[POINT_FLOW]:good(false)}
 const modelC=buildSceneModel(patchScene,samplesC,true,new Set([POINT_BLINK,POINT_FLOW]))
 assert.deepEqual(modelC.changedIds,['blink','line'],'changedIds 按图元槽位升序')
 const liveBeforeC=live.children.slice()
 const drawnC=applySceneModelChanges(live,engine,modelC,1,undefined,{},state,modelC.changedIds)
 assert.equal(drawnC.blinkShapes.length,0)
 assert.equal(drawnC.flowShapes.length,0)
 assert.equal(blinkEntry.shape.opacity,0.8,'blink 关闭后恢复基础透明度')
 assert.equal(flowEntry.shape.dashOffset,0,'flow 关闭后重置偏移')
 assert.equal(live.children.length,liveBeforeC.length,'关闭动画不删除节点')
 assertFullDrawEqual(live,modelC)
 // 再次打开：重新创建条目（offset 归零）。
 const samplesD={...samplesC,[POINT_BLINK]:good(true),[POINT_FLOW]:good(true)}
 const modelD=buildSceneModel(patchScene,samplesD,true,new Set([POINT_BLINK,POINT_FLOW]))
 const drawnD=applySceneModelChanges(live,engine,modelD,1,undefined,{},state,modelD.changedIds)
 assert.equal(drawnD.blinkShapes.length,1)
 assert.equal(drawnD.flowShapes.length,1)
 assert.equal(drawnD.flowShapes[0].offset,0)
 assertFullDrawEqual(live,modelD)
})

// ---------------------------------------------------------------------------
// 3) 可见性变化：不可见 changed id 删除节点（含动画条目），重新可见时创建。
// ---------------------------------------------------------------------------
test('changed id 不可见时删除节点，重新可见时创建',()=>{
 const visScene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[
  shape('toggle','rect',{bindings:[binding('visible','bool',[POINT_VIS]),binding('blink','bool',[POINT_BLINK])]})
 ]}
 const visible=good(true),hidden=good(false)
 const modelVisible=buildSceneModel(visScene,{[POINT_VIS]:visible,[POINT_BLINK]:visible},true)
 const live=target(),state=createSceneState()
 const drawn=applySceneModel(live,engine,modelVisible,1,undefined,{},state)
 assert.equal(live.children.length,1)
 assert.equal(drawn.blinkShapes.length,1)
 const modelHidden=buildSceneModel(visScene,{[POINT_VIS]:hidden,[POINT_BLINK]:visible},true,new Set([POINT_VIS]))
 assert.deepEqual(modelHidden.changedIds,['toggle'])
 const drawnHidden=applySceneModelChanges(live,engine,modelHidden,1,undefined,{},state,modelHidden.changedIds)
 assert.equal(live.children.length,0,'不可见 changed id 必须移除节点')
 assert.equal(drawnHidden.blinkShapes.length,0,'节点移除后动画条目必须清理')
 assertFullDrawEqual(live,modelHidden)
 const modelShown=buildSceneModel(visScene,{[POINT_VIS]:visible,[POINT_BLINK]:visible},true,new Set([POINT_VIS]))
 assert.deepEqual(modelShown.changedIds,['toggle'])
 const drawnShown=applySceneModelChanges(live,engine,modelShown,1,undefined,{},state,modelShown.changedIds)
 assert.equal(live.children.length,1,'重新可见必须创建节点')
 assert.equal(drawnShown.blinkShapes.length,1,'重新可见必须重建动画条目')
 assertFullDrawEqual(live,modelShown)
})

// ---------------------------------------------------------------------------
// 3b) F-01：patch 新建/重建的节点必须回到 model.shapes 顺序对应的层叠位置。
// 复现审核报告的三图元重叠用例：A(可见性绑定，初始隐藏)、B、C，槽位顺序 A,B,C。
// ---------------------------------------------------------------------------
test('F-01 patch 新建节点按模型顺序重排，与全量绘制层叠顺序一致',()=>{
 const visScene={canvas:{width:200,height:100},layers:[{id:'main'}],objects:[
  shape('a','rect',{transform:[1,0,0,1,0,0],geometry:{width:30,height:30},style:{fill:'#ff0000'},bindings:[binding('visible','bool',[POINT_VIS]),binding('fill','enumColor',[POINT_FILL],{trueColor:'#00ff00',falseColor:'#ff0000',unknownColor:'#777777'})]}),
  shape('b','rect',{transform:[1,0,0,1,20,5],geometry:{width:30,height:30},style:{fill:'#00ff00'}}),
  shape('c','rect',{transform:[1,0,0,1,40,10],geometry:{width:30,height:30},style:{fill:'#0000ff'},bindings:[binding('visible','bool',[POINT_VIS2])]})
 ]}
 const hidden={[POINT_VIS]:good(false),[POINT_VIS2]:good(false),[POINT_FILL]:good(true)}
 const shown={[POINT_VIS]:good(true),[POINT_VIS2]:good(true),[POINT_FILL]:good(true)}
 const modelHidden=buildSceneModel(visScene,hidden,true)
 assert.ok(modelHidden)
 const live=target(),state=createSceneState()
 applySceneModel(live,engine,modelHidden,1,undefined,{},state)
 assert.equal(live.children.length,1,'初始只有 B 可见')
 assert.deepEqual(live.children.map(item=>item.matrix.e),[20])
 // 同帧两个由不可见变可见：changedIds 只有 A、C，patch 创建节点后必须回到各自槽位。
 const modelShown=buildSceneModel(visScene,shown,true,new Set([POINT_VIS,POINT_VIS2]))
 assert.deepEqual(modelShown.changedIds,['a','c'])
 applySceneModelChanges(live,engine,modelShown,1,undefined,{},state,modelShown.changedIds)
 const fresh=target();drawScene(fresh,engine,modelShown,1)
 assert.deepEqual(snapshot(live),snapshot(fresh),'新建节点的层叠顺序必须与同模型全量绘制逐项一致')
 assert.deepEqual(live.children.map(item=>item.matrix.e),[0,20,40],'画布子节点顺序 = model.shapes 的槽位顺序')
 assert.deepEqual(state.order,['a','b','c'],'state.order 必须同步为模型顺序')
 // 纯属性更新：不移动任何子节点（节点对象与顺序都保持不变）。
 const before=live.children.slice()
 const modelColor=buildSceneModel(visScene,{...shown,[POINT_FILL]:good(false)},true,new Set([POINT_FILL]))
 assert.deepEqual(modelColor.changedIds,['a'])
 applySceneModelChanges(live,engine,modelColor,1,undefined,{},state,modelColor.changedIds)
 for(let index=0;index<before.length;index+=1)assert.equal(live.children[index],before[index],'属性更新不得移动或重建节点')
 assert.equal(live.children[0].props.fill,'#ff0000','颜色绑定更新到已有节点')
 assert.deepEqual(state.order,['a','b','c'])
 // 类型重建：B 由 rect 变 ellipse，重建后仍位于 A 与 C 之间。
 const liveRebuild=target(),rebuildState=createSceneState()
 const base=buildSceneModel(visScene,shown,true)
 applySceneModel(liveRebuild,engine,base,1,undefined,{},rebuildState)
 const ellipse={...base.shapes[1],type:'ellipse'}
 const changedTypeModel={...base,shapes:base.shapes.map(item=>item.id==='b'?ellipse:item),shapeById:new Map([['b',ellipse]])}
 applySceneModelChanges(liveRebuild,engine,changedTypeModel,1,undefined,{},rebuildState,['b'])
 const freshRebuild=target();drawScene(freshRebuild,engine,changedTypeModel,1)
 assert.deepEqual(snapshot(liveRebuild),snapshot(freshRebuild),'类型重建后的顺序必须与全量绘制一致')
 assert.ok(liveRebuild.children[1] instanceof Ellipse,'重建节点回到 B 的槽位')
 assert.deepEqual(liveRebuild.children.map(item=>item.matrix.e),[0,20,40])
 // 液位结构重建：B 变为液位矩形，shape 与内层裁切矩形必须相邻且位于槽位顺序内。
 const levelShape={...base.shapes[1],level:0.5}
 const levelModel={...base,shapes:base.shapes.map(item=>item.id==='b'?levelShape:item),shapeById:new Map([['b',levelShape]])}
 const liveLevel=target(),levelState=createSceneState()
 applySceneModel(liveLevel,engine,base,1,undefined,{},levelState)
 applySceneModelChanges(liveLevel,engine,levelModel,1,undefined,{},levelState,['b'])
 const freshLevel=target();drawScene(freshLevel,engine,levelModel,1)
 assert.deepEqual(snapshot(liveLevel),snapshot(freshLevel),'液位内层节点的顺序必须与全量绘制一致')
 assert.equal(liveLevel.children.length,4,'A、B(底图)、B(液位内层)、C')
 assert.deepEqual(liveLevel.children.map(item=>item.matrix.e),[0,20,20,40],'内层矩形紧跟其底图并保持在槽位内')
 assert.deepEqual(levelState.order,['a','b','c'])
})

test('5000-node visibility flip inserts only the changed node at its z-order slot',()=>{
 const visibilityPoint='9'.repeat(32)
 const objects=Array.from({length:5000},(_,index)=>shape('node-'+index,'rect',{
  transform:[1,0,0,1,(index%100)*2,Math.floor(index/100)*2],
  geometry:{width:1,height:1},
  ...(index===2500?{bindings:[binding('visible','bool',[visibilityPoint])]}:{})
 }))
 const scene={canvas:{width:200,height:100},layers:[{id:'main'}],objects}
 const hidden=buildSceneModel(scene,{[visibilityPoint]:good(false)},true)
 const visible=buildSceneModel(scene,{[visibilityPoint]:good(true)},true,new Set([visibilityPoint]))
 assert.deepEqual(visible.changedIds,['node-2500'])
 const live={children:[],adds:0,removes:0,addAtCalls:[],add(item){this.adds++;this.children.push(item)},remove(item){this.removes++;const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1)},addAt(item,index){this.addAtCalls.push({item,index});this.children.splice(index,0,item)}}
 const state=createSceneState()
 applySceneModel(live,engine,hidden,1,undefined,{},state)
 assert.equal(live.children.length,4999)
 const before=live.children.slice(),addedBefore=live.adds,removedBefore=live.removes
 applySceneModelChanges(live,engine,visible,1,undefined,{},state,visible.changedIds)
 assert.equal(live.children.length,5000)
 assert.equal(live.adds-addedBefore,0,'new nodes insert directly without append')
 assert.equal(live.removes-removedBefore,0,'nothing detached for an insertion')
 assert.equal(live.addAtCalls.length,1,'existing children are not detached/re-added')
 assert.equal(live.addAtCalls[0].index,2500,'new node is inserted at its original z-order slot')
 for(let index=0;index<before.length;index++){
  const oldIndex=index<2500?index:index+1
  assert.equal(live.children[oldIndex],before[index],'all pre-existing nodes retain identity and relative order')
 }
 assert.equal(live.children[2500],state.nodes.get('node-2500').shape)
 assert.deepEqual(state.order.map(key=>key),Array.from({length:5000},(_,index)=>'node-'+index))
})

// ---------------------------------------------------------------------------
// 4) 结构类变化（图元类型、图片就绪）由 patch 删除重建。
// ---------------------------------------------------------------------------
test('patch 在类型或图片就绪状态变化时删除重建节点',()=>{
 const base=buildSceneModel(patchScene,{},true)
 const live=target(),state=createSceneState()
 applySceneModel(live,engine,base,1,undefined,{},state)
 const rectNode=live.children[0],labelNode=live.children[1]
 assert.ok(rectNode instanceof Rect)
 const ellipse={...base.shapes[0],type:'ellipse'}
 const changedModel={...base,shapeById:new Map([['fill',ellipse]])}
 applySceneModelChanges(live,engine,changedModel,1,undefined,{},state,['fill'])
 // F-01：删除重建的节点必须回到模型槽位，而不是追加到画布末尾。
 assert.equal(live.children.filter(item=>item instanceof Ellipse).length,1,'类型变化必须重建节点')
 assert.ok(live.children[0] instanceof Ellipse,'重建节点必须位于模型顺序的槽位')
 assert.ok(!live.children.includes(rectNode),'旧节点必须移除')
 assert.equal(live.children[1],labelNode,'后续节点保持身份与位置')
 assert.deepEqual(state.order,base.shapes.filter(item=>item.visible).map(item=>item.id))

 const hash='a'.repeat(64)
 const imageScene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[{id:'img',type:'image',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10,assetHash:hash},style:{},bindings:[],actions:[]}]}
 const imageModel=buildSceneModel(imageScene,{},true)
 const imageTarget=target(),imageState=createSceneState()
 applySceneModel(imageTarget,engine,imageModel,1,undefined,{},imageState)
 assert.ok(imageTarget.children[0] instanceof Group,'未就绪图片为占位 Group')
 const readyModel={...imageModel,shapeById:new Map([['img',imageModel.shapes[0]]])}
 applySceneModelChanges(imageTarget,engine,readyModel,1,undefined,{[hash]:'blob:verified'},imageState,['img'])
 assert.ok(imageTarget.children[0] instanceof Image,'图片就绪后重建为 Image')
 assert.equal(imageTarget.children[0].props.url,'blob:verified')
})

// ---------------------------------------------------------------------------
// 5) patch 契约：不读 model.shapes；shapeById 缺失时安全退化为全量；缩放校验。
// ---------------------------------------------------------------------------
test('patch 不遍历 model.shapes，缺失 shapeById 时退化为全量更新',()=>{
 const modelA=buildSceneModel(patchScene,samplesA,true)
 const live=target(),state=createSceneState()
 applySceneModel(live,engine,modelA,1,undefined,{},state)
 const before=live.children.slice()
 // model.shapes 换成抛错 getter：patch 路径只允许读 shapeById。
 const trap={shapeById:new Map()}
 Object.defineProperty(trap,'shapes',{get(){throw Error('patch 不得遍历 model.shapes')}})
 const drawn=applySceneModelChanges(live,engine,trap,1,undefined,{},state,['fill'])
 assert.equal(drawn.blinkShapes.length,1)
 assert.equal(live.children.length,before.length-1,'shapeById 中缺失的 changed id 必须移除节点')
 assert.equal(live.children[0],before[1],'其余节点保持身份')
 assert.ok(!live.children.includes(before[0]))
 // 没有 shapeById 的普通模型：退化为全量 applySceneModel（安全兜底）。
 const fullModel=buildSceneModel({...patchScene},samplesB(),true)
 const fallback=target(),fallbackState=createSceneState()
 applySceneModel(fallback,engine,modelA,1,undefined,{},fallbackState)
 const drawnFallback=applySceneModelChanges(fallback,engine,fullModel,1,undefined,{},fallbackState,['fill'])
 assert.equal(drawnFallback.blinkShapes.length,1)
 assertFullDrawEqual(fallback,fullModel)
 // 缩放校验与全量 API 一致。
 assert.throws(()=>applySceneModelChanges(target(),engine,fullModel,0),/invalid canvas scale/)
 assert.throws(()=>applySceneModelChanges(target(),engine,fullModel,Number.NaN),/invalid canvas scale/)
})
function samplesB(){return {...samplesA,[POINT_FILL]:good(false),[POINT_TEXT]:good(7)}}

// ---------------------------------------------------------------------------
// 6) 重复 objectId：无法按单个 id 定位节点，delta 必须回退全量构建。
// ---------------------------------------------------------------------------
test('重复 objectId 的 delta 构建回退全量',()=>{
 const dupScene={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[
  shape('dup','rect',{bindings:[binding('fill','enumColor',[POINT_FILL],{trueColor:'#00ff00',falseColor:'#ff0000'})]}),
  shape('dup','rect',{transform:[1,0,0,1,20,0],bindings:[binding('fill','enumColor',[POINT_FILL],{trueColor:'#00ff00',falseColor:'#ff0000'})]})
 ]}
 const modelA=buildSceneModel(dupScene,{[POINT_FILL]:good(true)},true)
 assert.ok(modelA)
 assert.equal(modelA.shapes.length,2)
 const modelB=buildSceneModel(dupScene,{[POINT_FILL]:good(false)},true,new Set([POINT_FILL]))
 assert.equal(modelB.changedIds,undefined,'重复 id 时 delta 回退全量路径')
 assert.equal(modelB.shapeById,undefined)
 assert.deepEqual(modelB,buildSceneModel({...dupScene},{[POINT_FILL]:good(false)},true))
})

// ---------------------------------------------------------------------------
// 组件级：esbuild + 假 leafer-ui 挂载真实 SceneCanvas.vue。5000 图元 mock，
// 每帧只有 50 个 changed：断言只对 changed 图元构造/更新，未受影响节点
// 对象 === 保留，节点数不变，动画条目随 changed 增删。
// ---------------------------------------------------------------------------
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
// 假引擎统计构造次数，并用 Proxy 统计节点属性读写，从而证明 patch 只触碰
// changed 图元（全量更新会读写全部 5000 个节点）。
const fakeLeafer=[
 'const stats=()=>globalThis.__leaferStats||(globalThis.__leaferStats={created:0,destroyed:0,removed:0,propReads:0,propWrites:0,shapeCreated:0,touched:new Set()})',
 'class Shape{constructor(props){this.events={};this.children=[];const self=this;stats().shapeCreated++;',
 ' this.props=new Proxy(props||{},{get(target,key){const s=stats();s.propReads++;s.touched.add(self);return target[key]},set(target,key,value){const s=stats();s.propWrites++;target[key]=value;return true}})}}',
 'Shape.prototype.setTransform=function(matrix){this.matrix=matrix}',
 'Shape.prototype.add=function(item){this.children.push(item)}',
 'Shape.prototype.on=function(name,fn){this.events[name]=fn}',
 'export class Rect extends Shape{}',
 'export class Ellipse extends Shape{}',
 'export class Text extends Shape{}',
 'export class Line extends Shape{}',
 'export class Group extends Shape{}',
 'export class Image extends Shape{}',
 'export class Leafer{constructor(options){this.options=options;this.children=[];stats().created++;globalThis.__leaferLast=this}',
 ' add(item){this.children.push(item)}',
 ' addAt(item,index){this.children.splice(index,0,item)}',
 ' remove(item){const index=this.children.indexOf(item);if(index>=0)this.children.splice(index,1);stats().removed++}',
 ' destroy(){stats().destroyed++}}',
 'export const PointerEvent={TAP:"tap"}'
].join('\n')
const bundled=await build({entryPoints:[resolve(root,'src/shared/scene/renderer/SceneCanvas.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'scene-canvas-patch-test',setup(plugin){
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
 globalThis.clearInterval=id=>intervals.delete(id)
 globalThis.__leaferStats={created:0,destroyed:0,removed:0,propReads:0,propWrites:0,shapeCreated:0,touched:new Set()}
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
function resetStats(){const stats=globalThis.__leaferStats;stats.propReads=0;stats.propWrites=0;stats.removed=0;stats.destroyed=0;stats.shapeCreated=0;stats.touched=new Set();return stats}

// 5000 图元 mock：4000 个颜色绑定矩形 + 800 个文本 + 198 个静态矩形 +
// 1 个闪烁矩形（另含可见性绑定）+ 1 条流动折线。
const FILLS=4000,TEXTS=800,STATICS=198
function bigScene(){
 const objects=[],samples={}
 for(let n=0;n<FILLS;n+=1){
  objects.push({id:'r'+n,type:'rect',layerId:'main',transform:[1,0,0,1,(n%100)*10,Math.floor(n/100)*10],geometry:{width:8,height:6},style:{fill:'#112233'},bindings:[binding('fill','enumColor',[HEX(1000+n)],{trueColor:'#00ff00',falseColor:'#ff0000',unknownColor:'#777777'})],actions:[]})
  samples[HEX(1000+n)]=good(true)
 }
 for(let n=0;n<TEXTS;n+=1){
  objects.push({id:'t'+n,type:'text',layerId:'main',transform:[1,0,0,1,(n%100)*10,320+Math.floor(n/100)*10],geometry:{width:60,height:16,text:''},style:{fill:'#111111',fontSize:12},bindings:[binding('text','identity',[HEX(20000+n)])],actions:[]})
  samples[HEX(20000+n)]=good(n)
 }
 for(let n=0;n<STATICS;n+=1)objects.push({id:'s'+n,type:'rect',layerId:'main',transform:[1,0,0,1,(n%100)*10,480+Math.floor(n/100)*10],geometry:{width:6,height:4},style:{fill:'#556677'},bindings:[],actions:[]})
 objects.push({id:'blink',type:'rect',layerId:'main',transform:[1,0,0,1,0,700],geometry:{width:8,height:8},style:{fill:'#334455',opacity:0.8},bindings:[binding('blink','bool',[HEX(30000)]),binding('visible','bool',[HEX(30002)])],actions:[]})
 objects.push({id:'flow',type:'polyline',layerId:'main',transform:[1,0,0,1,20,700],geometry:{closed:false,points:[{x:0,y:0},{x:20,y:10}]},style:{stroke:'#123456'},bindings:[binding('flow','bool',[HEX(30001)])],actions:[]})
 samples[HEX(30000)]=good(false)
 samples[HEX(30001)]=good(true)
 samples[HEX(30002)]=good(true)
 return {scene:{canvas:{width:1920,height:1080,background:'#f5f5f5'},layers:[{id:'main'}],objects},samples}
}

test('组件级：5000 图元 50 changed 只 patch 受影响节点，节点身份/数量与动画正确',async()=>{
 const {scene,samples}=bigScene()
 assert.equal(scene.objects.length,5000)
 const modelA=buildSceneModel(scene,samples,true)
 assert.ok(modelA)
 assert.equal(modelA.shapes.length,5000)
 // 第一帧：49 个颜色测点 + 闪烁测点（false→true）共 50 个变化。
 const samplesB={...samples},changedB=new Set()
 for(let n=0;n<49;n+=1){samplesB[HEX(1000+n)]=good(false);changedB.add(HEX(1000+n))}
 samplesB[HEX(30000)]=good(true);changedB.add(HEX(30000))
 const modelB=buildSceneModel(scene,samplesB,true,changedB)
 assert.ok(modelB)
 assert.equal(modelB.changedIds.length,50)
 const environment=fakeEnvironment()
 try{
  const models=ref(modelA),zoom=ref(1)
  const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model:models.value,label:'patch 5000 图元',interactive:true,zoom:zoom.value})}})
  const host=new TestNode('root'),app=renderer.createApp(Host)
  app.mount(host)
  await settle(environment)
  const firstLeafer=globalThis.__leaferLast
  assert.ok(firstLeafer,'必须创建 Leafer')
  assert.equal(firstLeafer.children.length,5000,'全量首帧挂载 5000 个节点')
  assert.equal(environment.intervals.size,1,'首帧只有 flow 计时器（blink 初始关闭）')
  const before=firstLeafer.children.slice()
  const stats=resetStats()
  models.value=modelB
  await settle(environment)
  // 先固定计数，再读节点属性（测试自身的属性读取也会被 Proxy 统计）。
  const touchedAfterB=stats.touched.size,writesAfterB=stats.propWrites,readsAfterB=stats.propReads
  const createdAfterB=stats.created,destroyedAfterB=stats.destroyed,removedAfterB=stats.removed,shapeCreatedAfterB=stats.shapeCreated
  assert.equal(destroyedAfterB,0,'patch 不得销毁 Leafer')
  assert.equal(createdAfterB,1,'patch 不得重建 Leafer')
  assert.equal(removedAfterB,0,'patch 不得移除未变化节点')
  assert.equal(shapeCreatedAfterB,0,'patch 不得为已存在图元构造节点')
  assert.equal(firstLeafer.children.length,5000,'节点数不变')
  for(let index=0;index<before.length;index+=1)assert.equal(firstLeafer.children[index],before[index],'未受影响节点对象必须 === 保留')
  assert.equal(firstLeafer.children[0].props.fill,'#ff0000','changed 颜色更新到已有节点')
  assert.equal(firstLeafer.children[49].props.fill,'#00ff00','未 changed 图元属性保持')
  assert.equal(environment.intervals.size,2,'blink 打开后新增 500ms 计时器')
  assert.deepEqual(environment.creations,[120,500])
  // patch 只读写 changed 图元：全量更新会触碰全部 5000 个节点。
  assert.ok(touchedAfterB<=50,'只允许触碰 changed 图元，实际 '+touchedAfterB)
  assert.ok(touchedAfterB>=49)
  assert.ok(writesAfterB<=50,'只允许 changed 图元的属性写入，实际 '+writesAfterB)
  assert.ok(readsAfterB<1500,'spec 只对 changed 图元生成（全量需 >10000 次读取），实际 '+readsAfterB)
  // 第二帧：49 个颜色测点 + 可见性测点（blink 图元隐藏）共 50 个变化。
  const samplesC={...samplesB},changedC=new Set()
  for(let n=49;n<98;n+=1){samplesC[HEX(1000+n)]=good(false);changedC.add(HEX(1000+n))}
  samplesC[HEX(30002)]=good(false);changedC.add(HEX(30002))
  const modelC=buildSceneModel(scene,samplesC,true,changedC)
  assert.ok(modelC)
  assert.equal(modelC.changedIds.length,50)
  const beforeC=firstLeafer.children.slice()
  const statsC=resetStats()
  models.value=modelC
  await settle(environment)
  const touchedAfterC=statsC.touched.size,writesAfterC=statsC.propWrites,readsAfterC=statsC.propReads
  const removedAfterC=statsC.removed,shapeCreatedAfterC=statsC.shapeCreated,destroyedAfterC=statsC.destroyed
  assert.equal(destroyedAfterC,0)
  assert.equal(globalThis.__leaferStats.created,1)
  assert.equal(removedAfterC,1,'不可见 changed id 必须移除节点')
  assert.equal(shapeCreatedAfterC,0,'其余图元不得重建')
  assert.equal(firstLeafer.children.length,4999,'节点数按删除变化')
  assert.equal(firstLeafer.children[49].props.fill,'#ff0000','第二帧 changed 颜色更新')
  assert.equal(firstLeafer.children[98].props.fill,'#00ff00','未 changed 图元属性保持')
  assert.ok(!firstLeafer.children.includes(beforeC[4998]),'隐藏的 blink 图元节点必须移除')
  for(let index=0;index<4998;index+=1)assert.equal(firstLeafer.children[index],beforeC[index],'前 4998 个节点身份保持')
  assert.equal(firstLeafer.children[4998],beforeC[4999],'flow 图元保持身份')
  assert.equal(environment.intervals.size,1,'blink 图元隐藏后清理 500ms 计时器')
  assert.ok(touchedAfterC<=50,'只允许触碰 changed 图元，实际 '+touchedAfterC)
  assert.ok(writesAfterC<=50)
  assert.ok(readsAfterC<1500)
  // 第三帧：模拟 rAF 合并——modelD 未真正渲染，直接收到以 modelD 为基准的 modelE。
  // 基准身份不匹配时必须退化为全量更新，否则只属于 modelD 的变化会停留在旧值。
  const samplesD={...samplesC},changedD=new Set()
  for(let n=98;n<147;n+=1){samplesD[HEX(1000+n)]=good(false);changedD.add(HEX(1000+n))}
  samplesD[HEX(30000)]=good(false);changedD.add(HEX(30000))
  const modelD=buildSceneModel(scene,samplesD,true,changedD)
  assert.ok(modelD)
  const samplesE={...samplesD},changedE=new Set()
  for(let n=147;n<196;n+=1){samplesE[HEX(1000+n)]=good(false);changedE.add(HEX(1000+n))}
  samplesE[HEX(30001)]=good(false);changedE.add(HEX(30001))
  const modelE=buildSceneModel(scene,samplesE,true,changedE)
  assert.ok(modelE)
  assert.equal(modelD.baseModel,modelC,'modelD 以 modelC 为基准')
  assert.equal(modelE.baseModel,modelD,'modelE 以 modelD 为基准')
  assert.ok(!modelE.changedIds.includes('r98'),'modelE 的 changed 集合不含 modelD 独占的 r98')
  const beforeE=firstLeafer.children.slice()
  const statsE=resetStats()
  models.value=modelD
  models.value=modelE
  await settle(environment)
  const touchedE=statsE.touched.size,destroyedE=statsE.destroyed,createdE=statsE.created,shapeCreatedE=statsE.shapeCreated
  assert.equal(destroyedE,0,'基准不匹配的退化路径不销毁 Leafer')
  assert.equal(createdE,1,'基准不匹配的退化路径不重建 Leafer')
  assert.equal(shapeCreatedE,0,'全量更新复用已有节点')
  assert.ok(touchedE>1000,'基准不匹配必须全量更新所有节点，实际触碰 '+touchedE)
  assert.equal(firstLeafer.children.length,4999)
  for(let index=0;index<beforeE.length;index+=1)assert.equal(firstLeafer.children[index],beforeE[index],'全量更新保持节点身份')
  assert.equal(firstLeafer.children[98].props.fill,'#ff0000','被跳过帧的变化必须由退化全量更新补齐')
  assert.equal(firstLeafer.children[147].props.fill,'#ff0000','当前帧 changed 颜色更新')
  assert.equal(firstLeafer.children[196].props.fill,'#00ff00','未变化图元属性保持')
  assert.equal(environment.intervals.size,0,'flow 关闭后清理 120ms 计时器')
  app.unmount()
  await settle(environment)
  assert.equal(globalThis.__leaferStats.destroyed,1,'卸载销毁 Leafer')
 }finally{environment.restore()}
})

test('decoded URLs patch just their images and a coalesced sample, without waiting for later assets',async()=>{
 const environment=fakeEnvironment()
 const original={fetch:globalThis.fetch,Image:globalThis.Image,revoke:URL.revokeObjectURL}
 const revoked=[],decodes=[],calls=[]
 const png=tail=>Uint8Array.from([137,80,78,71,13,10,26,10,0,0,0,13,73,72,68,82,0,0,0,1,0,0,0,1,tail])
 const images=[png(1),png(2)].map(bytes=>({bytes,hash:createHash('sha256').update(bytes).digest('hex')})).sort((a,b)=>a.hash.localeCompare(b.hash))
 const [first,second]=images
 globalThis.fetch=async(url,options)=>{
  calls.push({url,signal:options.signal})
  const entry=images.find(item=>url.includes(item.hash))
  return new Response(entry?.bytes,{status:entry?200:404,headers:{'content-type':'image/png'}})
 }
 // Web Crypto digest completion runs off the JS thread. Wait for the mocked
 // decoder's actual notification instead of spending a fixed number of JS
 // event-loop turns (which can all elapse before the digest worker runs).
 const onDecode=new Map()
 globalThis.Image=class{set src(url){
  this.url=url
  decodes.push(this)
  onDecode.get(decodes.length)?.()
 }}
 URL.revokeObjectURL=url=>{revoked.push(url);original.revoke(url)}
 async function awaitDecode(count){
  if(decodes.length>=count)return
  let timer
  try{
   await new Promise((resolve,reject)=>{
    onDecode.set(count,resolve)
    timer=setTimeout(()=>reject(Error('asset decode '+count+' did not start within 3 seconds')),3000)
   })
  }finally{
   clearTimeout(timer)
   onDecode.delete(count)
  }
 }
 const image=(id,assetHash)=>shape(id,'image',{geometry:{width:6,height:6,assetHash}})
 const rects=Array.from({length:997},(_,n)=>shape('rect-'+n,'rect',n===0?{
  bindings:[binding('fill','enumColor',[POINT_FILL],{trueColor:'#00ff00',falseColor:'#ff0000',unknownColor:'#777777'})],
 }:{}))
 const scene={canvas:{width:100,height:80},layers:[{id:'main'}],objects:[
  image('background',first.hash),...rects,image('foreground',first.hash),image('later',second.hash),
 ]}
 const initial=buildSceneModel(scene,{[POINT_FILL]:good(true)},true)
 const model=shallowRef(initial),scope=shallowRef({kind:'runtime',key:'sample',version:'a'.repeat(32)})
 const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model:model.value,label:'asset patch',assetScope:scope.value})}})
 const host=new TestNode('root'),app=renderer.createApp(Host)
 try{
  app.mount(host)
  await settle(environment)
  await awaitDecode(1)
  const canvas=globalThis.__leaferLast,before=canvas.children.slice()
  const stats=resetStats()
  decodes[0].onload()
  await awaitDecode(2) // second image still blocked
  model.value=buildSceneModel(scene,{[POINT_FILL]:good(false)},true,new Set([POINT_FILL]))
  await settle(environment)
  assert.equal(globalThis.__leaferLast,canvas,'asset readiness retains the canvas')
  assert.equal(stats.touched.size,1,'only the coalesced sample may update an already-mounted shape')
  assert.equal(stats.shapeCreated,2,'two images reuse the same decoded URL')
  assert.equal(stats.removed,2)
  assert.equal(canvas.children[0].props.url,decodes[0].url)
  assert.equal(canvas.children[998].props.url,decodes[0].url)
  assert.equal(canvas.children[1].props.fill,'#ff0000')
  assert.equal(canvas.children[999],before[999],'pending second asset keeps its placeholder')
  for(let i=1;i<998;i++)assert.equal(canvas.children[i],before[i])
  // Failed decode changes the warning but not any verified URL.
  resetStats()
  const obsolete=decodes[1]
  obsolete.onerror()
  await new Promise(resolve=>setImmediate(resolve))
  await settle(environment)
  assert.equal(stats.touched.size,0)
  assert.equal(stats.shapeCreated,0)
  assert.deepEqual(revoked,[obsolete.url])
  // A new published version must start without the previously verified URL.
  scope.value={...scope.value,version:'b'.repeat(32)}
  await settle(environment)
  await awaitDecode(3)
  assert.equal(calls.length,3)
  assert.match(calls[2].url,/version=b{32}$/)
  assert.notEqual(globalThis.__leaferLast,canvas)
  assert.ok(revoked.includes(decodes[0].url))
  assert.equal(globalThis.__leaferLast.children[0].props.url,undefined)
 }finally{
  app.unmount()
  globalThis.fetch=original.fetch
  if(original.Image===undefined)delete globalThis.Image
  else globalThis.Image=original.Image
  URL.revokeObjectURL=original.revoke
  environment.restore()
 }
})

test('skipping a patch base reconciles both changes without recreating the canvas',async()=>{
 const scene={...patchScene}
 const first=buildSceneModel(scene,samplesA,true)
 const intermediateSamples={...samplesA,[POINT_FILL]:good(false)}
 const intermediate=buildSceneModel(scene,intermediateSamples,true,[POINT_FILL])
 const last=buildSceneModel(scene,{...intermediateSamples,[POINT_TEXT]:good(99)},true,[POINT_TEXT])
 assert.equal(last.runtimePatch.baseModel,intermediate)
 assert.deepEqual(last.runtimePatch.objectIds,['label'])
 const environment=fakeEnvironment()
 const current=shallowRef(first)
 const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model:current.value,label:'continuity'})}})
 const app=renderer.createApp(Host)
 try{
  app.mount(new TestNode('root'))
  await settle(environment)
  const canvas=globalThis.__leaferLast
  const nodes=canvas.children.slice()
  current.value=last
  await settle(environment)
  assert.equal(globalThis.__leaferLast,canvas)
  assert.equal(canvas.children[0],nodes[0])
  assert.equal(canvas.children[1],nodes[1])
  assert.equal(canvas.children[0].props.fill,'#ff0000','the skipped patch had updated this fill')
  assert.equal(canvas.children[1].props.text,'99')
 }finally{
  app.unmount()
  environment.restore()
 }
})

test('same-frame consecutive deltas materialize the latest state and touch each object only once',async()=>{
 const scene={...patchScene}
 const first=buildSceneModel(scene,samplesA,true)
 const firstDeltaSamples={...samplesA,[POINT_FILL]:good(false),[POINT_TEXT]:good(66)}
 const firstDelta=buildSceneModel(scene,firstDeltaSamples,true,[POINT_FILL,POINT_TEXT])
 const last=buildSceneModel(scene,{...firstDeltaSamples,[POINT_FILL]:{value:null,quality:'unknown'}},true,[POINT_FILL])
 const environment=fakeEnvironment()
 const current=shallowRef(first)
 const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model:current.value,label:'coalescing'})}})
 const app=renderer.createApp(Host)
 try{
  app.mount(new TestNode('root'))
  await settle(environment)
  const canvas=globalThis.__leaferLast
  const stats=resetStats()
  current.value=firstDelta
  await nextTick()
  current.value=last
  await nextTick()
  assert.equal(stats.propWrites,0,'neither model paints before the scheduled frame')
  await settle(environment)
  assert.equal(globalThis.__leaferLast,canvas)
  assert.equal(stats.touched.size,2,'only the two changed objects are consulted')
  assert.equal(stats.propWrites,2,'intermediate fill did not paint')
  assert.equal(canvas.children[0].props.fill,'#777777')
  assert.equal(canvas.children[1].props.text,'66')
 }finally{
  app.unmount()
  environment.restore()
 }
})

test('runtime tap arbitration suppresses implicit single selection on double click and cancels deleted nodes',()=>{
 vi.useFakeTimers()
 try{
  const source={...patchScene,objects:[shape('operator','rect',{
   bindings:[binding('fill','enumColor',[POINT_FILL],{trueColor:'#00ff00',falseColor:'#ff0000',unknownColor:'#777777'})],
   actions:[{type:'back',trigger:'dblclick'}],
  })]}
  const surface=target(),state=createSceneState(),seen=[]
  const dispatch=value=>seen.push(value)
  applySceneModel(surface,engine,buildSceneModel(source,samplesA,true),1,dispatch,{},state)
  const node=surface.children[0]
  node.events.tap()
  assert.deepEqual(seen,[])
  vi.advanceTimersByTime(50)
  node.events.tap()
  vi.advanceTimersByTime(350)
  assert.deepEqual(seen,[{objectId:'operator',pointId:'',backAction:true}])
  node.events.tap()
  vi.advanceTimersByTime(350)
  assert.equal(seen[1].pointId,POINT_FILL)
  node.events.tap()
  applySceneModel(surface,engine,buildSceneModel({...source,objects:[]},samplesA,true),1,dispatch,{},state)
  vi.advanceTimersByTime(1000)
  assert.equal(seen.length,2,'a removed node never delivers a queued selection')
 }finally{vi.useRealTimers()}
})

test('zoom selects the anchored raster immediately and a pure pan repaints synchronously',async()=>{
 const environment=fakeEnvironment()
 const model={...buildSceneModel(patchScene,samplesA,true),width:4000,height:3000}
 const zoom=ref(1),root=new TestNode('root')
 const viewport={fit:'none',overflow:'auto',align:'center'}
 const Host=defineComponent({setup(){return()=>h(SceneCanvas,{model,label:'zoom',zoom:zoom.value,viewport,
  onViewportChange(){
   if(zoom.value===2)Object.assign(root.children[0],{scrollLeft:3100,scrollTop:2100})
  },
 })}})
 const app=renderer.createApp(Host)
 try{
  app.mount(root)
  const surface=root.children[0]
  Object.assign(surface,{clientWidth:800,clientHeight:600})
  await settle(environment)
  zoom.value=2
  await settle(environment)
  const canvas=globalThis.__leaferLast
  const raster=canvas.options.view
  assert.equal(raster.style.left,'2944px')
  assert.equal(raster.style.top,'1920px')
  let painted
  canvas.forceRender=(_,sync)=>{if(sync)painted=[canvas.x,canvas.y]}
  surface.scrollLeft=3700
  surface.props.onScrollPassive({currentTarget:surface})
  await settle(environment)
  assert.deepEqual(painted,[-3456,-1920])
 }finally{
  app.unmount()
  environment.restore()
 }
})
