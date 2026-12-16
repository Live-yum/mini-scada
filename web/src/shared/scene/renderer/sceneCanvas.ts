import {readPipeFlowAppearance,type PipeFlowAppearance} from '../model/pipeFlow'
import {createSceneTapArbiter} from './sceneTapArbiter'
import { syncNodeOrder } from './nodeOrder'
// 场景画布的绘制适配层：把有界、不可执行的场景模型映射成引擎构造调用。
// 引擎类由调用方注入，因此可以在没有浏览器全局变量的测试/基准中验证精确的绘制操作。
// 任何不可信的场景对象都不会被传入 Leafer。
import { rotationMatrixAroundPivot, rotationPivot } from '../model/sceneRotation'
import { multiplyMatrix } from '../model/sceneMatrix'
import { pipeStrokes, polylineRenderOptions } from '../model/polylineStyle'
import { textHorizontalScale, textLineHeight, textTopAnchorOffset, textHorizontalAnchorOffset } from '../model/textLayout'
import { importedTextOffset, polygonFill } from '../model/importedPaint'
import { sceneReadoutFont } from '../model/sceneFont'
import { primitiveSymbol, type PrimitiveKind } from '../model/symbolRegistry'
import {paletteOnlyChange,type SceneModel,type SceneShape} from '../model/sceneModel'
import type { RuntimeObjectPatch } from '../model/runtimePatch'

// 宽松取值：非法数值回退默认值，非法字符串回退空串，颜色/字体限制在白名单内。
const num = (v: unknown, fallback = 0): number => typeof v === 'number' && Number.isFinite(v) && Math.abs(v) <= 1e7 ? v : fallback
const str = (v: unknown): string => typeof v === 'string' ? v : ''
const color = (v: unknown, fallback: string): string => {const c=str(v);return /^#(?:[a-f\d]{3}|[a-f\d]{4}|[a-f\d]{6}|[a-f\d]{8})$/i.test(c)||['none','transparent','black','white'].includes(c)?c:fallback}
const paint = (v: unknown, fallback: string): string | undefined => {const c=color(v,fallback);return c==='none'?undefined:c}

// 6 元仿射矩阵与引擎的 {a..f} 矩阵对象。
type Matrix = readonly [number, number, number, number, number, number]
export interface MatrixObject { a: number; b: number; c: number; d: number; e: number; f: number }

// 注入引擎的最小接口：构造入参保存在 props 上（测试/桩），真实 Leafer 的属性是 setter，
// 因此属性写入时优先复用 props 容器。
export interface CanvasShape {
 props?: Record<string, unknown>
 children?: CanvasShape[]
 opacity?: number
 dashOffset?: unknown
 setTransform(matrix: MatrixObject): void
 add(child: CanvasShape): void
 on(event: unknown, handler: () => void): void
 destroy?(): void
 forceUpdate?(attribute: string): void
}
interface CanvasConstructor { new (props: Record<string, unknown>): CanvasShape }
interface CanvasTarget { add(shape: CanvasShape): void; addAt?(shape: CanvasShape, index: number): void; remove(shape: CanvasShape): void }
// 引擎至少提供这些图元类；PointerEvent 只在可交互时用于点击事件名。
interface CanvasEngine {
 Rect: CanvasConstructor
 Ellipse: CanvasConstructor
 Text: CanvasConstructor
 Line: CanvasConstructor
 Group: CanvasConstructor
 Image?: CanvasConstructor
 PointerEvent?: { TAP?: unknown }
}

// 按类名取构造器（占位图元的 parts 与主图元共用同一查找路径）。
function constructorOf(engine: CanvasEngine, name: string): CanvasConstructor {
 return (engine as unknown as Record<string, CanvasConstructor>)[name]
}

// 绑定产生的旋转先绕图元配置的锚点（默认几何中心）旋转，再叠加作者矩阵（位置/缩放）。

// The shared model describes the kind; this adapter owns engine class names.
const ENGINE_CLASS = {
 rect: 'Rect', ellipse: 'Ellipse', text: 'Text', image: 'Image', polyline: 'Line', placeholder: 'Group',
} as const satisfies Record<PrimitiveKind | 'placeholder', keyof CanvasEngine>

export type PointHandler = (value: SceneClickPayload) => void

export interface SceneClickPayload { objectId: string; pointId: string; navigateTarget?: string; navigationTrigger?: 'click'|'dblclick'; backAction?: boolean; historyAction?: boolean; popupAction?: boolean }
// 双击回调在触发时由节点补上 objectId，因此 payload 类型不含 objectId。
export type SceneDblPayload = Omit<SceneClickPayload, 'objectId'>
export interface BlinkShape { shape: CanvasShape; opacity: number }
export interface FlowShape { shape: CanvasShape; offset: number; direction?: -1 | 1; appearance?:PipeFlowAppearance }
export interface SpinShape { shape: CanvasShape; base: MatrixObject; cx: number; cy:number; angle:number }
export interface SceneNode {
 source:SceneShape
 scale:number
 id: string
 type: string
 kind: string
 levelActive: boolean
 shape: CanvasShape
 inner: CanvasShape | null
 parts: Array<{ shape: CanvasShape; props: Record<string, unknown> }> | null
 matrix: MatrixObject
 innerMatrix: MatrixObject | null
 bound: boolean
 payload: SceneClickPayload | null
 dblPayload: SceneDblPayload | null
 onPoint: PointHandler | undefined
}
export interface SceneState {
 nodes: Map<string, SceneNode>
 blink: Map<string, BlinkShape>
 flow: Map<string, FlowShape>
 spin: Map<string, SpinShape>
 order: string[]
 taps: ReturnType<typeof createSceneTapArbiter<SceneNode>>
}

interface ShapeSpecPart { engineClass: string; props: Record<string, unknown> }
interface ShapeSpec {
 source:SceneShape
 scale:number
 id: string
 type: string
 kind: string
 engineClass: string
 props: Record<string, unknown>
 parts: ShapeSpecPart[] | null
 matrix: MatrixObject
 levelActive: boolean
 inner: { props: Record<string, unknown>; matrix: MatrixObject } | null
 clickable: boolean
 opacity: number
 blink: boolean
 flow: boolean
 flowDirection?: -1 | 1
 flowAppearance?:PipeFlowAppearance
 spin?: {cx:number;cy:number}
 payload: SceneClickPayload | null
 dblPayload: SceneDblPayload | null
}

export function blinkOpacity(base: number, on: boolean): number { return on ? base : base * 0.2 }
export function advanceFlow(offset: number, step=4, modulo=32): number { const size=Number.isFinite(modulo)&&modulo>0?modulo:32; const delta=Number.isFinite(step)?step:4; return ((offset+delta)%size+size)%size }

// 增量绘制状态：nodes 按 objectId 保存已挂载节点，blink/flow 按 objectId 保存动画条目。
// 动画条目在数据更新时原位合并，因此 flow 偏移与 blink 相位不会被重置。
// order 记录已挂载节点的绘制顺序（key 顺序，shape 后紧跟它的 inner）：全量绘制按
// model.shapes 顺序写入，patch 新建/重建节点后据此重排，保证两者层叠顺序一致。
export function createSceneState(interactionAllowed?:()=>boolean): SceneState { return {nodes:new Map(),blink:new Map(),flow:new Map(),spin:new Map(),order:[],taps:createSceneTapArbiter<SceneNode>(interactionAllowed)} }

// 全量绘制与增量更新共用的图元规格计算。属性只在这里定义，避免两条路径漂移。
// 规格中的 props 会原样交给引擎构造函数；更新已有节点时写入相同的键集合。
function shapeSpec(s: SceneShape, scale: number, interactive: boolean, images: Record<string, string>): ShapeSpec {
 const g=s.geometry||{},style=s.style||{},w=Math.max(0,num(g.width)),h=Math.max(0,num(g.height))
 // assetHash 由编译期校验为 64 位十六进制串；这里按字符串下标读取图片 URL。
 const symbol = primitiveSymbol(s.type)
 const needsImage = symbol?.pointerPolicy === 'verified-image'
 const imageURL = needsImage ? images[g.assetHash as string] : undefined
 const imageReady = typeof imageURL === 'string' && imageURL.startsWith('blob:')
 const actionable=!!(s.pointId||s.navigateTarget||s.backAction||s.historyAction||s.dblAction||s.popupAction)
 const clickable=interactive&&actionable&&(symbol?.pointerPolicy==='direct'||imageReady)
 const opacity=Math.max(0,Math.min(1,num(style.opacity,1)))
 let textScale=s.type==='text'?textHorizontalScale(style.textScaleX,w):1
 const fill=paint(style.fill,'none'),stroke=paint(style.stroke,'none'),strokeWidth=Math.max(0,num(style.strokeWidth))
 const levelActive=s.level!==null&&s.type==='rect'&&w>0&&h>0
 const kind = symbol && (!needsImage || imageReady) ? symbol.kind : 'placeholder'
 const engineClass = ENGINE_CLASS[kind]
 let props: Record<string, unknown>,parts: ShapeSpecPart[] | null = null,textOffsetX=0,textOffsetY=0
 if(kind==='placeholder'){
  props={opacity,hittable:false,draggable:false}
  // 未知图元与图片不可用共用占位样式，只切换文案。
  parts=[
   {engineClass:'Rect',props:{width:Math.max(16,w),height:Math.max(16,h),fill:undefined,stroke:'#cc8500',strokeWidth:1,dashPattern:[4,3],hittable:false}},
   {engineClass:'Text',props:{x:2,y:2,text:needsImage?'图片不可用':'未支持图元',fill:'#8a5700',fontSize:12,hittable:false}}
  ]
 }else if(kind==='text'){
  // 宽高仍作对齐参照。仅明确的 none 禁止软折行；缺省保持引擎的 normal，显式换行保留。
  const textAlign=style.textAlign==='center'||style.textAlign==='right'?style.textAlign:'left'
  const verticalAlign=style.textVAlign==='middle'||style.textVAlign==='bottom'?style.textVAlign:'top'
  const fontSize=Math.max(1,Math.min(512,num(style.fontSize,16)))
  textOffsetX=textHorizontalAnchorOffset(style.textAnchorInset,fontSize,textAlign)
  textOffsetY=textTopAnchorOffset(style.textLineHeight,fontSize,verticalAlign)
  const family=sceneReadoutFont(style.fontFamily,s.numericReadout === true)
  const offset=importedTextOffset(style,fontSize,family,w,h,textAlign,verticalAlign,str(g.text),textScale)
  if(offset){
   textScale=offset.scale
   if(!style.textAnchorInset)textOffsetX=offset.dx/textScale
   if(!style.textLineHeight)textOffsetY=offset.dy
  }
  props={fill:paint(style.fill,'#000'),stroke,strokeWidth,opacity,hittable:clickable,draggable:false,cursor:clickable?'pointer':undefined,text:str(g.text),fontSize,fontFamily:family,textAlign,verticalAlign,fontWeight:style.fontWeight==='bold'?'bold':undefined,italic:style.fontStyle==='italic',lineHeight:textLineHeight(style.textLineHeight,fontSize),textWrap:style.textWrap==='none'?'none':undefined,width:w/textScale,height:h}
 }else if(kind==='polyline'){
  const points=Array.isArray(g.points)&&g.points.length<=100000?g.points.map(p=>({x:num(p?.x),y:num(p?.y)})):[]
  const closed=g.closed===true,options=polylineRenderOptions(style,s.flow)
  props={fill:closed||style.fillOpenPath===true&&points.length>=3?polygonFill(fill,style):undefined,stroke,strokeWidth,opacity,hittable:clickable,draggable:false,cursor:clickable?'pointer':undefined,points,closed,dashPattern:options.dashPattern,dashOffset:options.dashOffset,startArrow:options.startArrow,endArrow:options.endArrow}
  if(style.pipeBand===true){
   parts=pipeStrokes(props).map(part=>({engineClass:'Line',props:{...part,hittable:clickable&&part.hittable}}))
   props={opacity,hittable:clickable,draggable:false,cursor:clickable?'pointer':undefined}
  }
 }else if(kind==='image'){
  props={fill,stroke,strokeWidth,opacity,hittable:clickable,draggable:false,cursor:clickable?'pointer':undefined,width:w,height:h,url:imageURL}
 }else{
  // 液位矩形只保留描边，液体由内层裁切矩形表达。
  const levelStroke=levelActive?(stroke||paint(style.fill,'#3d8bfd')):stroke
  const levelStrokeWidth=levelActive?Math.max(1,num(style.strokeWidth,1)):strokeWidth
  props={fill:levelActive?undefined:fill,stroke:levelStroke,strokeWidth:levelStrokeWidth,opacity,hittable:clickable,draggable:false,cursor:clickable?'pointer':undefined,width:w,height:h}
 }
 const [px,py]=s.spin&&kind==='polyline'?rotationPivot(s.pivot):[0,0]
 const spin=s.spin&&kind==='polyline'&&g.closed===true?{cx:w*px,cy:h*py}:undefined
 const rotation=num(s.rotation,0)
 const finalMatrix: Matrix=rotation!==0?multiplyMatrix(s.matrix,rotationMatrixAroundPivot(rotation,w,h,s.pivot)):s.matrix
 const renderMatrix: Matrix=textScale!==1||textOffsetX!==0||textOffsetY!==0?multiplyMatrix(finalMatrix,[textScale,0,0,1,textOffsetX*textScale,textOffsetY]):finalMatrix
 const matrix: MatrixObject={a:renderMatrix[0]*scale,b:renderMatrix[1]*scale,c:renderMatrix[2]*scale,d:renderMatrix[3]*scale,e:renderMatrix[4]*scale,f:renderMatrix[5]*scale}
 let inner: ShapeSpec['inner']=null
 if(levelActive){
  const level=Math.max(0,Math.min(1,num(s.level,0)))
  const innerMatrix=multiplyMatrix(finalMatrix,[1,0,0,1,0,h*(1-level)])
  inner={props:{fill:paint(style.fill,'#3d8bfd'),stroke:undefined,strokeWidth:0,opacity,hittable:false,draggable:false,width:w,height:Math.max(0,level*h)},matrix:{a:innerMatrix[0]*scale,b:innerMatrix[1]*scale,c:innerMatrix[2]*scale,d:innerMatrix[3]*scale,e:innerMatrix[4]*scale,f:innerMatrix[5]*scale}}
 }
 return {source:s,scale,id:str(s.id),type:s.type,kind:parts&&kind==='polyline'?'pipe':kind,engineClass,props,parts,matrix,levelActive,inner,clickable,opacity,blink:!!s.blink,flow:!!s.flow&&s.type==='polyline',flowDirection:s.flowDirection,flowAppearance:s.flow&&s.type==='polyline'?readPipeFlowAppearance(style):undefined,spin,payload:clickable?clickPayload(s):null,dblPayload:clickable?dblClickPayload(s):null}
}

function clickPayload(s: SceneShape): SceneClickPayload {
 return {objectId:s.id,pointId:s.pointId,...(s.navigateTarget?{navigateTarget:s.navigateTarget,...(s.dblAction?.type==='navigate'?{navigationTrigger:'click' as const}:{})}:{}),...(s.backAction?{backAction:true}:{}),...(s.historyAction?{historyAction:true}:{}),...(s.popupAction?{popupAction:true}:{})}
}
function dblClickPayload(s: SceneShape): SceneDblPayload | null {
 const action=s.dblAction
 if(!action)return null
 const pointId=action.type==='history'?action.pointId:''
 const targetScreenId=action.type==='navigate'?action.targetScreenId:''
 return {pointId,...(targetScreenId?{navigateTarget:targetScreenId,navigationTrigger:'dblclick' as const}:{}),...(action.type==='back'?{backAction:true}:{}),...(action.type==='history'?{historyAction:true}:{})}
}

const sameMatrix=(a: MatrixObject | null,b: MatrixObject | null): boolean=>!!a&&!!b&&a.a===b.a&&a.b===b.b&&a.c===b.c&&a.d===b.d&&a.e===b.e&&a.f===b.f

// 写入节点属性：测试/桩引擎把构造入参保存在 props 上，真实 Leafer 的属性是 setter，
// 因此优先复用 props 容器，否则直接赋值。只写入值发生变化的键。
function writeProps(shape: CanvasShape, props: Record<string, unknown>): void {
 const target: Record<string, unknown> = shape.props&&typeof shape.props==='object'?shape.props:shape as unknown as Record<string, unknown>
 for(const key of Object.keys(props)){if(target[key]!==props[key])target[key]=props[key]}
}

// 同一个 objectId 在一个模型里重复出现时用序号区分，避免静默丢失图元；唯一 id 保持原键。
function nodeKey(id: string, occurrence: number): string { return occurrence===0?id:`${id}\u0000${occurrence}` }

function emitSingle(node:SceneNode){
 const p=node.payload
 if(p&&(p.pointId||p.navigateTarget||p.backAction||p.historyAction||p.popupAction))node.onPoint?.(p)
}
function sameAction(a:SceneDblPayload|null,b:SceneDblPayload|null):boolean{
 return a===b||!!a&&!!b&&a.pointId===b.pointId&&a.navigateTarget===b.navigateTarget&&
  a.navigationTrigger===b.navigationTrigger&&a.backAction===b.backAction&&a.historyAction===b.historyAction&&a.popupAction===b.popupAction
}
function bindClick(engine: CanvasEngine, node: SceneNode, taps:SceneState['taps']): void {
 if(node.bound)return
 const TAP=engine.PointerEvent&&engine.PointerEvent.TAP
 if(TAP===undefined)return
 node.bound=true
 // Keep data patches on retained nodes independent of the gesture timer.
 node.shape.on(TAP,()=>{
  if(!node.onPoint||!taps.allowed())return
  if(!node.dblPayload){emitSingle(node);return}
  taps.tap(node,()=>emitSingle(node),()=>{
   if(node.dblPayload)node.onPoint?.({objectId:node.id,...node.dblPayload})
  })
 })
}

function flowTarget(node:SceneNode){
 return node.kind==='pipe'?node.parts!.at(-1)!.shape:node.shape
}

function createNode(engine: CanvasEngine, spec: ShapeSpec, onPoint: PointHandler | undefined, taps:SceneState['taps']): SceneNode {
 const node: SceneNode={source:spec.source,scale:spec.scale,id:spec.id,type:spec.type,kind:spec.kind,levelActive:spec.levelActive,shape:undefined as unknown as CanvasShape,inner:null,parts:null,matrix:spec.matrix,innerMatrix:spec.inner?spec.inner.matrix:null,bound:false,payload:spec.payload,dblPayload:spec.dblPayload,onPoint}
 if(spec.parts){
  node.shape=new (constructorOf(engine,'Group'))(spec.props)
  node.parts=(spec.parts as ShapeSpecPart[]).map(part=>{const shape=new (constructorOf(engine,part.engineClass))(part.props);node.shape.add(shape);return {shape,props:part.props}})
 }else node.shape=new (constructorOf(engine,spec.engineClass))(spec.props)
 node.shape.setTransform(spec.matrix)
 if(spec.inner){node.inner=new (constructorOf(engine,'Rect'))(spec.inner.props);node.inner.setTransform(spec.inner.matrix)}
 if(spec.clickable)bindClick(engine,node,taps)
 return node
}

function updateNode(engine: CanvasEngine, node: SceneNode, spec: ShapeSpec, onPoint: PointHandler | undefined, taps:SceneState['taps']): void {
 if(taps.has(node)&&(!onPoint||!sameAction(node.payload,spec.payload)||!sameAction(node.dblPayload,spec.dblPayload)))taps.cancel(node)
 node.source=spec.source
 node.scale=spec.scale
 node.payload=spec.payload
 node.dblPayload=spec.dblPayload
 node.onPoint=onPoint
 writeProps(node.shape,spec.props)
 if(!sameMatrix(node.matrix,spec.matrix)){node.shape.setTransform(spec.matrix);node.matrix=spec.matrix}
 if(node.parts&&spec.parts)for(let i=0;i<node.parts.length&&i<spec.parts.length;i++)writeProps(node.parts[i].shape,spec.parts[i].props)
 if(node.inner&&spec.inner){
  writeProps(node.inner,spec.inner.props)
  if(!sameMatrix(node.innerMatrix,spec.inner.matrix)){node.inner.setTransform(spec.inner.matrix);node.innerMatrix=spec.inner.matrix}
 }
 if(spec.clickable)bindClick(engine,node,taps)
}

function removeNode(target: CanvasTarget, node: SceneNode, taps:SceneState['taps']): void {
 taps.cancel(node)
 if(node.inner){target.remove(node.inner);node.inner.destroy?.()}
 target.remove(node.shape);node.shape.destroy?.()
 node.onPoint=undefined
}

// 绘制顺序：state.order 保存已挂载节点的 key 顺序（shape 与它的 inner 相邻）。
// 全量绘制按 model.shapes 顺序创建，patch 只在创建/重建节点时重排；纯属性更新
// 与纯删除都不会移动子节点（删除天然保持其余节点的相对顺序），因此增量帧不付代价。
function sceneOrder(state: SceneState): string[] { return Array.isArray(state.order) ? state.order : (state.order = []) }
function dropOrder(state: SceneState, key: string): void { const order = sceneOrder(state), index = order.indexOf(key); if (index >= 0) order.splice(index, 1) }
// 可见图元在模型中的绘制顺序，key 规则与全量 applySceneModel 完全一致（重复 id
// 用出现序号区分）。只返回 state 中已挂载的 key，因此新建节点会落到模型槽位上。
// 这个查询要读 model.shapes，只在本次 patch 真的创建/重建了节点时调用。
function modelOrder(state: SceneState, shapes: readonly SceneShape[] | undefined): string[] | null {
 if (!Array.isArray(shapes)) return null
 const order: string[] = [], occurrences = new Map<string, number>()
 for (const s of shapes) {
  if (!s.visible) continue
  const id = str(s.id), occurrence = occurrences.get(id) || 0
  occurrences.set(id, occurrence + 1)
  const key = nodeKey(id, occurrence)
  if (state.nodes.has(key)) order.push(key)
 }
 return order
}

function reorderTarget(target: CanvasTarget, state: SceneState, desired: string[]): void {
 syncNodeOrder(target, sceneOrder(state), desired, key => {
  const node=state.nodes.get(key)!
  return node.inner?[node.shape,node.inner]:[node.shape]
 })
 state.order=desired
}

function mergeSpin(state:SceneState,key:string,node:SceneNode,spec:ShapeSpec) {
 if(spec.spin){
  const item=state.spin.get(key)
  const values={shape:node.shape,base:spec.matrix,cx:spec.spin.cx,cy:spec.spin.cy}
  if(item)Object.assign(item,values)
  else state.spin.set(key,{...values,angle:0})
 }else if(state.spin.delete(key)){
  // The last animation frame changed only the node transform, not its stored
  // model matrix. Explicitly restore that base when the binding goes inactive.
  node.shape.setTransform(spec.matrix)
 }
}
// 动画条目按 objectId 原位合并：只有节点新增/删除（或结构重建）时增删条目，
// 已存在的条目保留 flow 偏移与 blink 相位。
function mergeAnimations(state: SceneState, specs: Map<string, ShapeSpec>): void {
 for(const [key,spec] of specs){
  const node=state.nodes.get(key)
  if(!node)continue
  if(spec.blink){
   const item=state.blink.get(key)
   if(item){item.shape=node.shape;item.opacity=spec.opacity}
   else state.blink.set(key,{shape:node.shape,opacity:spec.opacity})
  }else if(state.blink.delete(key))try{node.shape.opacity=spec.opacity}catch{}
  if(spec.flow){
   const item=state.flow.get(key)
   if(item){item.shape=flowTarget(node);item.direction=spec.flowDirection;item.appearance=spec.flowAppearance}
   else state.flow.set(key,{shape:flowTarget(node),offset:0,direction:spec.flowDirection,appearance:spec.flowAppearance})
  }else if(state.flow.delete(key))try{flowTarget(node).dashOffset=spec.props.dashOffset??0}catch{}
  mergeSpin(state,key,node,spec)
 }
 for(const key of state.blink.keys())if(!specs.has(key))state.blink.delete(key)
 for(const key of state.flow.keys())if(!specs.has(key))state.flow.delete(key)
 for(const key of state.spin.keys())if(!specs.has(key))state.spin.delete(key)
}

// patch 子集的动画合并：只为变化图元增删条目，未变化条目的 flow 偏移与 blink 相位
// 保持不动（全量 mergeAnimations 会遍历整个 specs；这里只遍历 changed 键）。
// 节点已不存在的 key 只清理条目，不回写已删除的 shape。
function mergeChangedAnimations(state: SceneState, keys: string[], specs: Map<string, ShapeSpec>): void {
 for(const key of keys){
  const node=state.nodes.get(key)
  if(!node){state.blink.delete(key);state.flow.delete(key);state.spin.delete(key);continue}
  const spec=specs.get(key)
  if(!spec)continue
  if(spec.blink){
   const item=state.blink.get(key)
   if(item){item.shape=node.shape;item.opacity=spec.opacity}
   else state.blink.set(key,{shape:node.shape,opacity:spec.opacity})
  }else if(state.blink.delete(key))try{node.shape.opacity=spec.opacity}catch{}
  if(spec.flow){
   const item=state.flow.get(key)
   if(item){item.shape=flowTarget(node);item.direction=spec.flowDirection;item.appearance=spec.flowAppearance}
   else state.flow.set(key,{shape:flowTarget(node),offset:0,direction:spec.flowDirection,appearance:spec.flowAppearance})
  }else if(state.flow.delete(key))try{flowTarget(node).dashOffset=spec.props.dashOffset??0}catch{}
  mergeSpin(state,key,node,spec)
 }
}

// The order snapshot is consulted only if an object needs to be inserted.
export function applyRuntimeObjectPatch(target: unknown, engine: unknown, patch: RuntimeObjectPatch, shapeOrder: () => readonly SceneShape[] | undefined, scale: number, onPoint?: PointHandler, images: Record<string, string> = {}, state: SceneState = createSceneState()): { blinkShapes: BlinkShape[]; flowShapes: FlowShape[] } {
 if(!Number.isFinite(scale)||scale<=0)throw Error('invalid canvas scale')
 const canvasTarget = target as CanvasTarget, canvasEngine = engine as CanvasEngine
 const interactive=typeof onPoint==='function',callback=interactive?onPoint:undefined
 const specs=new Map<string, ShapeSpec>(),keys: string[]=[],seen=new Set<string>()
 const createdKeys:string[]=[]
 const removedKeys=new Set<string>()
 for(const id of patch.objectIds){
  if(typeof id!=='string'||seen.has(id))continue
  seen.add(id)
  const s=patch.shapeById.get(id)
  const node=state.nodes.get(id)
  if(s?.visible&&node&&node.scale===scale&&!!node.onPoint===interactive&&paletteOnlyChange(node.source,s)){
   // The compiler proves that only opaque presentation changed. Event
   // listeners and all geometry stay on the same retained Leafer node.
   writeProps(node.shape,{fill:paint(s.style.fill,'none')})
   node.source=s
   node.onPoint=callback
   continue
  }
  keys.push(id)
  if(s&&s.visible)specs.set(id,shapeSpec(s,scale,interactive,images))
 }
 for(const key of keys){
  const spec=specs.get(key)
  const node=state.nodes.get(key)
  if(!spec){
   if(node){removeNode(canvasTarget,node,state.taps);state.nodes.delete(key);removedKeys.add(key)}
   state.blink.delete(key);state.flow.delete(key);state.spin.delete(key)
   continue
  }
  if(node&&node.type===spec.type&&node.kind===spec.kind&&node.levelActive===spec.levelActive)updateNode(canvasEngine,node,spec,callback,state.taps)
  else{
   if(node){removeNode(canvasTarget,node,state.taps);state.nodes.delete(key);removedKeys.add(key);state.blink.delete(key);state.flow.delete(key);state.spin.delete(key)}
   state.nodes.set(key,createNode(canvasEngine,spec,callback,state.taps));createdKeys.push(key)
  }
 }
 if(removedKeys.size)state.order=sceneOrder(state).filter(key=>!removedKeys.has(key))
 mergeChangedAnimations(state,keys,specs)
 if(createdKeys.length)reorderTarget(canvasTarget,state,modelOrder(state,shapeOrder())??[...sceneOrder(state),...createdKeys])
 return {blinkShapes:[...state.blink.values()],flowShapes:[...state.flow.values()]}
}

// Compatibility adapter for existing benchmark and headless call sites.
export function applySceneModelChanges(target: unknown, engine: unknown, model: SceneModel, scale: number, onPoint?: PointHandler, images: Record<string, string> = {}, state: SceneState = createSceneState(), changedIds?: string[]): { blinkShapes: BlinkShape[]; flowShapes: FlowShape[] } {
 const byId=model&&model.shapeById instanceof Map?model.shapeById:null
 if(byId===null)return applySceneModel(target,engine,model,scale,onPoint,images,state)
 return applyRuntimeObjectPatch(target,engine,{objectIds:Array.isArray(changedIds)?changedIds:[],shapeById:byId},()=>model.shapes,scale,onPoint,images,state)
}

// An unchanged, fully visible grid has no node, animation or ordering work.
// Check the entire precondition *before* touching the engine. The ordinary
// spec and update functions still own every property, transform and event.
function stableRectangleGrid(model: SceneModel, state: SceneState): boolean {
 const shapes=model.shapes,order=sceneOrder(state)
 if(shapes.length<5000||order.length!==shapes.length||state.nodes.size!==shapes.length||
    state.blink.size||state.flow.size||state.spin.size)return false
 for(let i=0;i<shapes.length;i++){
  const s=shapes[i]
  if(s.type!=='rect'||s.level!==null||s.blink||s.spin||s.flow||!s.visible||s.id!==order[i])return false
  const node=state.nodes.get(s.id)
  if(!node||node.id!==s.id||node.type!=='rect'||node.kind!=='rect'||node.levelActive)return false
 }
 return true
}

// 增量更新：按 objectId 匹配已有节点，就地更新属性；新增图元创建，删除图元 remove。
// drawScene 用一份全新 state 走同一套逻辑，因此全量与增量的图元属性完全一致。
export function applySceneModel(target: unknown, engine: unknown, model: SceneModel, scale: number, onPoint?: PointHandler, images: Record<string, string> = {}, state: SceneState = createSceneState()): { blinkShapes: BlinkShape[]; flowShapes: FlowShape[] } {
 if(!Number.isFinite(scale)||scale<=0)throw Error('invalid canvas scale')
 const canvasTarget = target as CanvasTarget, canvasEngine = engine as CanvasEngine
 const interactive=typeof onPoint==='function',callback=interactive?onPoint:undefined
 if(stableRectangleGrid(model,state)){
  for(const s of model.shapes){
   updateNode(canvasEngine,state.nodes.get(s.id)!,shapeSpec(s,scale,interactive,images),callback,state.taps)
  }
  return {blinkShapes:[],flowShapes:[]}
 }
 const specs=new Map<string, ShapeSpec>(),occurrences=new Map<string, number>()
 for(const s of model.shapes){
  if(!s.visible)continue
  const id=str(s.id),occurrence=occurrences.get(id)||0
  occurrences.set(id,occurrence+1)
  specs.set(nodeKey(id,occurrence),shapeSpec(s,scale,interactive,images))
 }
 for(const [key,node] of state.nodes)if(!specs.has(key)){removeNode(canvasTarget,node,state.taps);state.nodes.delete(key)}
 state.order=sceneOrder(state).filter(key=>state.nodes.has(key))
 for(const [key,spec] of specs){
  const node=state.nodes.get(key)
  if(node&&node.type===spec.type&&node.kind===spec.kind&&node.levelActive===spec.levelActive)updateNode(canvasEngine,node,spec,callback,state.taps)
  else{
   if(node){removeNode(canvasTarget,node,state.taps);state.nodes.delete(key);dropOrder(state,key);state.blink.delete(key);state.flow.delete(key);state.spin.delete(key)}
   state.nodes.set(key,createNode(canvasEngine,spec,callback,state.taps))
  }
 }
 mergeAnimations(state,specs)
 // 全量 apply 也维护 state.order：specs 的插入顺序就是 model.shapes 顺序，因此
 // 新建/重建节点落到末尾时按模型顺序重排，结果与全新 state 的绘制逐项一致。
 reorderTarget(canvasTarget,state,[...specs.keys()])
 return {blinkShapes:[...state.blink.values()],flowShapes:[...state.flow.values()]}
}

// drawScene 总是从空状态开始：它是纯函数式的全量绘制入口，供预览/测试使用。
export function drawScene(target: unknown, engine: unknown, model: SceneModel, scale: number, onPoint?: PointHandler, images: Record<string, string> = {}): { blinkShapes: BlinkShape[]; flowShapes: FlowShape[] } {
 return applySceneModel(target,engine,model,scale,onPoint,images,createSceneState())
}
