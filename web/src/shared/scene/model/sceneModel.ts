// 两个渲染器的唯一输入就是这个有界、不可执行的模型。静态模式从不求值绑定或动作。
//
// 场景文档本身由 compileScene() 解析/校验/组合一次并缓存在 WeakMap 中；每次构建只在
// 编译计划上求值依赖样本的绑定值并物化图元对象。已编译布局与缓存守卫见
// compileScene.ts。
//
// 增量构建：buildSceneModel 接受可选的第四个参数——样本发生变化的 pointId 集合。
// compileScene 由编译计划推导出 pointId -> 图元槽位 的反向索引，因此增量构建只重算
// 受影响的条目，其余 shape 对象全部复用（同一对象引用）。上次模型、dynamic 标记与
// samples 对象保存在编译结果上作为增量基线；每次全量构建都会刷新它们，因此下一轮
// 增量从当前数据开始。
//
// 等价契约：增量构建与同场景同样本的全量构建逐字段一致（shapes、顺序、issues 文本/
// 顺序、truncated）。因此调用方必须把 samples 当作不可变快照：值对象引用变化表示该
// 测点可能变了，变化集合必须覆盖新增、删除或替换的 pointId。作为安全网，增量还会
// 重算任何与基线样本引用不同的测点。
//
// 场景快照契约（审核 F-04）：编译结果是对发布文档的不可变快照。
// geometry/style/matrix/pivot/文本绑定在 compileScene() 中深拷贝，因此调用方就地
// 修改同一个 scene 对象不会影响后续构建（输出保持编译时快照值）；只有传入新的 scene
// 对象或替换受 guard 跟踪的容器/元素才会重新编译并反映修改。
// SceneModel 只暴露冻结的输出；深层编译快照可安全复用，不在每帧重新复制。
// 历史例外：每帧仍从实时链对象重读 visible 与 style.opacity，即就地修改这两项会被
// 观察到（既有回归测试依赖该行为）。
//
// 增量模型还会携带渲染器需要的补丁输入：本次构建重新物化的图元 ID（changedIds）、
// 它们的新 shape（shapeById）以及增量所基于的基线模型（baseModel），均以“非枚举”
// 属性挂载。因此模型仍与全量构建逐字段相等（deepEqual/JSON 只能看到可枚举字段），
// 同时 SceneCanvas 可以只为这些 shape 重新生成节点规格，而不是全部——前提是它渲染的
// 正是 baseModel，否则必须走全量。全量构建不挂载这些属性。
// 补丁只索引变化的图元；有命中的增量仍会复制形状快照的引用数组。
// 同一 objectId 重复出现的场景无法用单个 id 键控节点，会回退为全量构建。
import { evaluateColorBinding } from './colorBinding'
import {
 CLICK_TYPES, EMPTY_COLORS, EMPTY_VISIBILITY, POINT_TYPES,
 compiledSceneIntact, compileScene,
 evaluateBlink, evaluateColors, evaluateFlow, evaluateLevel, evaluateOpacity,
 evaluateRotation, evaluateSpin, evaluateVisibility,
} from './compileScene'
import {contentBounds, type ContentBounds} from './contentBounds'
import {createRuntimePatch} from './runtimePatch'
import {composeWorldMatrix} from './sceneMatrix'
import {evaluateMultiTextBinding} from './multiTextBinding'
import {evaluateScalarTextBinding} from './scalarTextBinding'
import type {
 BooleanOverrideResult, FlowPlanResult, ColorOverrideResult, CompiledScene, DynamicPlan, IncludedEntry,
 MapOverrideResult, SceneModel, SceneRecord, SceneSamples, SceneShape, VisibilityResult,
} from './compileScene'

// 对外沿用旧声明文件里的类型出口：运行时/编辑器/渲染器从 sceneModel 导入这些类型。
export type { SceneModel, SceneSamples, SceneShape } from './compileScene'
// 旧声明文件还导出了矩阵类型别名 SceneMatrix，保留导出以免外部类型引用断裂。
export type { SceneMatrix6 as SceneMatrix } from './compileScene'

// 宽松取值：非法容器回退为空对象，非法数值回退为默认值（历史行为）。
const obj = (v: unknown): SceneRecord => v !== null && typeof v === 'object' && !Array.isArray(v) ? v as SceneRecord : {}
const number = (v: unknown, fallback = 0): number => typeof v === 'number' && Number.isFinite(v) && Math.abs(v) <= 1e7 ? v : fallback

const cache = new WeakMap<object, CompiledScene>()
// A fill series never changes geometry, rules, visibility, opacity, or hit
// behavior. The unforgeable identity survives coalesced renderer patches
// without keeping previous model snapshots alive.
// Limit retained variants to four per stable geometry. If a palette cycles
// (e.g. alarm status or repeated ranges), reuse frozen projections instead of
// allocating a shape and style on every update. A quality/geometry change
// takes the normal path and leaves this cache behind.
type FillSeries={variants:[SceneShape,SceneShape?,SceneShape?,SceneShape?];next:number}
const fillSeries=new WeakMap<SceneShape,FillSeries>()
export function paletteOnlyChange(previous:SceneShape,next:SceneShape):boolean{
 const series=fillSeries.get(previous)
 return series!==undefined&&series===fillSeries.get(next)
}
function changeOnlyFill(entry:IncludedEntry,old:SceneShape,samples:SceneSamples):SceneShape|null{
 const plan=entry.dynamic
 if(entry.guard!==null||entry.layout||entry.conversions||entry.chainInfo.length!==1||
   (entry.type!=='rect'&&entry.type!=='ellipse')||old.issue||!plan?.fill?.supported||
   plan.stroke||plan.visibility||plan.position||plan.rotation||plan.level||plan.blink||
   plan.flow||plan.spin||plan.opacity||plan.text)return null
 const selection=plan.fill.items[0]
 if(plan.fill.items.length!==1||selection?.count!==1||!selection.plan)return null
 const color=evaluateColorBinding(selection.plan,samples)
 if(color.issue||typeof color.color!=='string')return null
 if(old.style.fill===color.color)return old
 let series=fillSeries.get(old)
 if(series){
  for(const cached of series.variants)if(cached?.style.fill===color.color)return cached
 }else{
  series={variants:[old,undefined,undefined,undefined],next:1}
  fillSeries.set(old,series)
 }
 const shape=Object.freeze({...old,style:Object.freeze({...old.style,fill:color.color})})
 series.variants[series.next]=shape
 series.next=(series.next+1)&3
 fillSeries.set(shape,series)
 return shape
}
// Share the immutable layout across live sample snapshots without retaining
// prior models. Build the bounds table only when the viewer actually pans.
const layouts = new WeakMap<SceneModel, CompiledScene>()
type SlotBounds={coords:Float64Array; slots?:Uint32Array}
const boundsTables = new WeakMap<CompiledScene, SlotBounds>()
const nativeOnlyTables = new WeakMap<CompiledScene, WeakMap<ReadonlySet<string>,SlotBounds>>()

// Only the private, validated published snapshot owns this immutable layout.
// Static previews and editable scenes never opt into runtime batching.
export function fixedRuntimeEntries(model:SceneModel):readonly IncludedEntry[]|null{
 const layout=layouts.get(model)
 return layout?.fixedObjectList&&!layout.duplicateIds.size?layout.includedEntries:null
}
function buildSlotBounds(layout:CompiledScene,excluded?:ReadonlySet<string>):SlotBounds{
 // The retained vector layer already has its own native tile bounds. Do not
 // recalculate the 4 model-space bounds for each of its individual paths or
 // scan them on each pan. Maintain the original slot order for stacking.
 const slots=excluded?Uint32Array.from(layout.includedEntries.filter(entry=>!excluded.has(entry.id)),entry=>entry.slot):undefined
 const coords=new Float64Array((slots?.length??layout.includedCount)*4)
 for(let j=0;j<coords.length/4;j++){
  const entry=layout.includedEntries[slots?slots[j]:j],i=j*4
  // Unknown live layout/text bounds still need to be kept mounted.
  const box=entry.layout|| (entry.type==='text'&&(!entry.geometryBase.width||!entry.geometryBase.height))
   ?null:contentBounds([entry])
  if(!box){coords[i]=NaN;continue}
  coords[i]=box.x
  coords[i+1]=box.y
  coords[i+2]=box.x+box.width
  coords[i+3]=box.y+box.height
 }
 return {coords,slots}
}
function querySlotBounds(layout:CompiledScene,table:SlotBounds,view:ContentBounds,skip?:ReadonlySet<string>){
 const {coords,slots}=table
 const result=new Map<string,number>()
 const right=view.x+view.width,bottom=view.y+view.height
 for(let i=0;i<coords.length;i+=4){
  if(!Number.isNaN(coords[i])&&(coords[i]>right||coords[i+1]>bottom||coords[i+2]<view.x||coords[i+3]<view.y))continue
  const slot=slots?slots[i/4]:i/4,id=layout.includedEntries[slot].id
  if(!skip?.has(id))result.set(id,slot)
 }
 return result
}
export function viewportSlots(model: SceneModel, view: ContentBounds, skip?:ReadonlySet<string>): Map<string,number> | null {
 const layout=layouts.get(model)
 if(!layout || layout.duplicateIds.size)return null
 let table=boundsTables.get(layout)
 if(!table){table=buildSlotBounds(layout);boundsTables.set(layout,table)}
 return querySlotBounds(layout,table,view,skip)
}
export function nativeRuntimeViewportSlots(model:SceneModel,view:ContentBounds,lockedVectorIDs:ReadonlySet<string>){
 const layout=layouts.get(model)
 if(!layout?.fixedObjectList||layout.duplicateIds.size)return viewportSlots(model,view,lockedVectorIDs)
 let lookup=nativeOnlyTables.get(layout)
 if(!lookup){lookup=new WeakMap();nativeOnlyTables.set(layout,lookup)}
 // lockedVectorIDs belongs to a private immutable vector plan and is reused
 // across samples. Other callers with editable skip sets use viewportSlots.
 let table=lookup.get(lockedVectorIDs)
 if(!table){table=buildSlotBounds(layout,lockedVectorIDs);lookup.set(lockedVectorIDs,table)}
 return querySlotBounds(layout,table,view)
}

const frames = new WeakMap<CompiledScene, Readonly<ContentBounds> | null>()
const assetInventories = new WeakMap<CompiledScene, readonly string[]>()

function attachAssetInventory(model: SceneModel, compiled: CompiledScene): SceneModel {
 let hashes = assetInventories.get(compiled)
 if (!hashes) {
  const unique = new Set<string>()
  for (const entry of compiled.includedEntries) {
   if (entry.type === 'image') {
    const hash = entry.geometryBase.assetHash
    unique.add(typeof hash === 'string' ? hash : '')
   }
  }
  hashes = Object.freeze([...unique].sort())
  assetInventories.set(compiled, hashes)
 }
 layouts.set(model,compiled)
 Object.defineProperty(model, 'contentBounds', {get(){
  if (!frames.has(compiled)) {
   const frame=contentBounds(compiled.includedEntries)
   frames.set(compiled,frame && Object.freeze(frame))
  }
  return frames.get(compiled)
 }})
 Object.defineProperty(model, 'assetHashes', {value: hashes, enumerable: false})
 return model
}

function addIssue(issues: string[] | null, issue: string): string[] {
 if (issues === null) return [issue]
 if (!issues.includes(issue)) issues.push(issue)
 return issues
}

// 按值对象引用比较两个样本映射。运行态样本是不可变快照（一帧只替换它携带的测点的
// 值对象，其余按引用保留），因此引用变化表示该测点可能变了，未变化的仍然有效。
// RuntimeScene.vue 用它推导增量构建的变化 ID，增量路径也用它做基线安全网。
export function changedSamplePointIDs(previous: SceneSamples | null | undefined, next: SceneSamples | null | undefined): Set<string> {
 const changed = new Set<string>()
 if (previous === next) return changed
 const before = previous !== null && previous !== undefined && typeof previous === 'object' && !Array.isArray(previous) ? previous : null
 const after = next !== null && next !== undefined && typeof next === 'object' && !Array.isArray(next) ? next : null
 if (before !== null) {
  for (const id of Object.keys(before)) {
   if (after === null || !Object.hasOwn(after, id) || after[id] !== before[id]) changed.add(id)
  }
 }
 if (after !== null) {
  for (const id of Object.keys(after)) {
   if (before === null || !Object.hasOwn(before, id)) changed.add(id)
  }
 }
 return changed
}

// 写入图元并返回按插入顺序排列的问题。增量构建可以独立复用未变的问题快照。
function materializeInto(entry: IncludedEntry, samples: SceneSamples, dynamic: boolean, shapes: SceneShape[], warnings: Set<string> | null): string[] | null {
 const type = entry.type, id = entry.id, layer = entry.layer
 let visible = true, effectiveOpacity = 1, visibilityTrusted = layer.trusted
 let issues: string[] | null = null
 const chainInfo = entry.chainInfo
 // 仅 visible 与 style.opacity 从实时链对象重读（历史语义：就地修改这两项会被观察到，
 // 既有回归测试依赖）。其余 geometry/style 值来自编译时深快照（F-04），就地修改输入
 // 文档不会泄漏进模型。
 for (let index = 0; index < chainInfo.length; index += 1) {
  const info = chainInfo[index], item = info.o
  if ((item.visible !== undefined && typeof item.visible !== 'boolean') || !info.trusted) { visibilityTrusted = false; issues = addIssue(issues, '图元可见性无效') }
  if (item.visible === false) visible = false
  const opacity = obj(item.style).opacity
  if (opacity === undefined) continue
  if (typeof opacity !== 'number' || !Number.isFinite(opacity)) { issues = addIssue(issues, '图元透明度无效'); visibilityTrusted = false; continue }
  if (opacity < 0 || opacity > 1) { issues = addIssue(issues, '图元透明度无效'); visibilityTrusted = false }
  effectiveOpacity *= Math.max(0, Math.min(1, opacity))
 }
 // A locked, ordinary runtime rectangle without a layout/text writer can
 // share the compiler's deeply frozen geometry. Mutable/editor callers keep
 // their historical per-shape copy, including nonstandard prototypes.
 const sharedGeometry = entry.guard===null && type==='rect' && !entry.layout && !entry.dynamic?.text &&
  Object.getPrototypeOf(entry.geometryBase)===Object.prototype
 const geometry: SceneRecord = sharedGeometry ? entry.geometryBase : {...entry.geometryBase}
 const style = {...entry.styleBase}
 style.opacity = effectiveOpacity
 const postIssues = entry.postIssues
 for (let index = 0; index < postIssues.length; index += 1) issues = addIssue(issues, postIssues[index])
 let matrix=entry.matrix
 let numericReadout = false
 let rotationDegrees = 0, levelValue: number | null = null, blinkValue = false, flowValue = false, spinValue = false
 let flowDirection: -1 | 1 | undefined
 if (dynamic) {
  if(entry.conversions && entry.sampleKeys){
   const local:SceneSamples=Object.create(null)
   for(const key of entry.sampleKeys){
    const conversion=entry.conversions.get(key)
    const source=conversion?.id??key
    if(!Object.hasOwn(samples,source))continue
    const reading=samples[source]
    if(!conversion){local[key]=reading;continue}
    try{
     if(!conversion.run)throw Error()
     local[key]={...reading,value:conversion.run(reading,source,conversion.objectId,conversion.type)}
    }catch{
     local[key]={value:null,quality:'bad'}
     issues=addIssue(issues,'测点转换失败')
    }
   }
   samples=local
  }
  if(entry.layout){
   const local=entry.layout.local.slice()
   for(const {key,id} of entry.layout.fields){
    const reading=Object.hasOwn(samples,id)?samples[id]:undefined
    const v=reading?.value
    const coord=key==='x'||key==='y'
    if(reading?.quality!=='good'||typeof v!=='number'||!Number.isFinite(v)||(coord?Math.abs(v)>1e7:v<1||v>65536)){
     issues=addIssue(issues,'布局绑定值无效')
     continue
    }
    if(coord)local[key==='x'?4:5]=v
    else geometry[key]=v
   }
   matrix=composeWorldMatrix(local,entry.layout.parents)??matrix
  }
  const plan = entry.dynamic
  let visibility: VisibilityResult = EMPTY_VISIBILITY, colors: ColorOverrideResult = EMPTY_COLORS
  let rotation: MapOverrideResult | null = null, level: MapOverrideResult | null = null
  let blink: BooleanOverrideResult | null = null, flow: FlowPlanResult | null = null
  let opacity: MapOverrideResult | null = null
  let spin: BooleanOverrideResult|null=null
  if (plan) {
   if (plan.visibility) visibility = evaluateVisibility(plan.visibility, samples)
   if (plan.fill || plan.stroke) colors = evaluateColors(plan, samples)
   if (plan.rotation) rotation = evaluateRotation(plan.rotation, samples)
   if (plan.level) level = evaluateLevel(plan.level, samples)
   if (plan.blink) blink = evaluateBlink(plan.blink, samples)
   if (plan.flow) flow = evaluateFlow(plan.flow, samples)
   if (plan.spin) spin=evaluateSpin(plan.spin,samples)
   if (plan.opacity) opacity = evaluateOpacity(plan.opacity, samples)
   if(plan.position?.kind==='invalid') issues=addIssue(issues,'存在未支持的位置绑定')
   if(plan.position?.kind==='position'){
    const sample=Object.hasOwn(samples,plan.position.id)?samples[plan.position.id]:undefined
    const value=sample?.value
    if(sample?.quality!=='good'||typeof value!=='number'||!Number.isFinite(value))issues=addIssue(issues,'位置质量不可靠')
    else {
     const range=plan.position.ranges.find(r=>value>=r.min&&value<r.max)
     if(range&&(range.dx||range.dy)){
      const x=matrix[4]+range.dx,y=matrix[5]+range.dy
      if(Math.abs(x)<=10000000&&Math.abs(y)<=10000000)matrix=[matrix[0],matrix[1],matrix[2],matrix[3],x,y]
      else issues=addIssue(issues,'位置超出画布坐标范围')
     }
    }
   }
  }
  visible = visible && visibility.visible
  visibilityTrusted = visibilityTrusted && !visibility.issue
  if (colors.overrides) Object.assign(style, colors.overrides)
  if (level !== null && level.override !== null) { if (type === 'rect') levelValue = level.override; else issues = addIssue(issues, '图元不支持液位绑定') }
  if (rotation !== null && rotation.override !== null) rotationDegrees = rotation.override
  if (opacity !== null && opacity.override !== null) style.opacity = Math.max(0, Math.min(1, effectiveOpacity * opacity.override))
  if (blink !== null && blink.value) blinkValue = true
  if (flow !== null && flow.value) { flowValue = true; flowDirection = flow.direction }
  if(spin?.value)spinValue=true
  // 历史顺序：可见性、颜色、透明度、旋转、液位、闪烁、流动。
  for (const report of [visibility.issue, colors.issue, opacity && opacity.issue, rotation && rotation.issue, level && level.issue, blink && blink.issue, flow && flow.issue, spin&&spin.issue]) {
   if (!report) continue
   for (const issue of report.split('、')) issues = addIssue(issues, issue)
  }
  const textPlan = plan && plan.text
  if (textPlan) {
   if (textPlan.dupText) { geometry.text = '—'; issues = addIssue(issues, '存在重复的文本绑定') }
   for (const item of textPlan.items) {
    if (item.kind === 'unsupported') { issues = addIssue(issues, '存在未支持的绑定'); continue }
    const result = item.multi ? evaluateMultiTextBinding(item.plan, samples) : evaluateScalarTextBinding(item.plan, samples)
    geometry.text = result.text
    numericReadout = !item.multi && item.numericReadout
    if (result.issue) issues = addIssue(issues, result.issue)
   }
  }
  if (entry.actionUnsupported) issues = addIssue(issues, '动作未执行')
  if (entry.parentUnsupported) issues = addIssue(issues, '父级存在未支持的绑定或动作')
 } else if (entry.staticFlag) {
  issues = addIssue(issues, '静态预览不执行绑定或动作')
 }
 const issueText = issues === null ? '' : issues.join('、')
 const activeOpacity = number(style.opacity, 1)
 const pointId = dynamic && visible && POINT_TYPES.has(type) && activeOpacity > 0 ? entry.ownPointId : ''
 const clickable = dynamic && visible && visibilityTrusted && entry.safeAncestors && CLICK_TYPES.has(type) && activeOpacity > 0
 const navigateTarget = clickable ? entry.navigateId : ''
 const backAction = clickable ? entry.back : false
 const historyAction = clickable ? entry.history : false
 const popupAction = clickable ? entry.popup : false
 const dblAction = clickable ? entry.dbl : null
 const shape: SceneShape = {id,type,geometry:Object.freeze(geometry),style:Object.freeze(style),matrix:Object.freeze(matrix),z:entry.z,order:entry.order,layer:layer.index,issue:issueText,visible,pointId,navigateTarget,backAction,historyAction,dblAction,popupAction,rotation:rotationDegrees,pivot:entry.pivot,level:levelValue,blink:blinkValue,flow:flowValue,...(spinValue?{spin:true as const}:{}),...(flowDirection===undefined?{}:{flowDirection})}
 if(numericReadout)Object.defineProperty(shape,'numericReadout',{value:true})
 shapes[entry.slot] = Object.freeze(shape)
 if (warnings !== null && issues !== null) for (let index = 0; index < issues.length; index += 1) warnings.add(issues[index])
 return issues
}

// 重放全量构建的历史告警顺序：按文档顺序遍历条目，先世界告警，再（对纳入渲染的条目）
// 其求值问题列表。增量构建把同样的逐槽列表送回来，因此结果 issues 数组与全量构建一致。
function collectIssues(compiled: CompiledScene, slotIssues: Array<string[] | null>): Set<string> {
 const warnings = new Set<string>()
 const entries = compiled.entries
 for (let position = 0; position < entries.length; position += 1) {
  const entry = entries[position]
  const worldWarnings = entry.warnings
  for (let index = 0; index < worldWarnings.length; index += 1) warnings.add(worldWarnings[index])
  if (!entry.included) continue
  const issues = slotIssues[entry.slot]
  if (issues === null) continue
  for (let index = 0; index < issues.length; index += 1) warnings.add(issues[index])
 }
 return warnings
}

function sameIssues(before: string[] | null, after: string[] | null): boolean {
 if (before === after) return true
 if (before === null || after === null || before.length !== after.length) return false
 return before.every((issue, index) => issue === after[index])
}

function sealModel(model: SceneModel): SceneModel {
 Object.freeze(model.shapes)
 Object.freeze(model.issues)
 return Object.freeze(model)
}

function rememberBuild(compiled: CompiledScene, model: SceneModel, dynamic: boolean, slotIssues: Array<string[] | null>, samples: SceneSamples): void {
 compiled.lastModel = model
 compiled.lastDynamic = dynamic
 compiled.lastSlotIssues = slotIssues
 compiled.lastSamples = samples
}

function buildModel(compiled: CompiledScene, samples: SceneSamples, dynamic: boolean): SceneModel {
 const shapes: SceneShape[] = new Array(compiled.includedCount)
 const slotIssues: Array<string[] | null> = new Array(compiled.includedCount)
 const warnings = new Set<string>()
 const entries = compiled.entries
 for (let position = 0; position < entries.length; position += 1) {
  const entry = entries[position]
  const worldWarnings = entry.warnings
  for (let index = 0; index < worldWarnings.length; index += 1) warnings.add(worldWarnings[index])
  if (!entry.included) continue
  slotIssues[entry.slot] = materializeInto(entry, samples, dynamic, shapes, warnings)
 }
 const model = sealModel(attachAssetInventory({width:compiled.width,height:compiled.height,background:compiled.background,shapes,issues:[...warnings],truncated:compiled.truncated}, compiled))
 rememberBuild(compiled, model, dynamic, slotIssues, samples)
 return model
}

// 编译计划可能读取变化测点样本的槽位。
function affectedSlots(compiled: CompiledScene, samples: SceneSamples, changedPointIDs: Iterable<string> | string | null | undefined): Set<number> | null {
 const slots = new Set<number>()
 const index = compiled.pointToSlots
 if (index.size === 0) return slots
 const changed = changedSamplePointIDs(compiled.lastSamples, samples)
 // Only use full reconciliation for automatic projection when all slots
 // are known dirty. This skips the slot union and secondary patch index.
 // A static shape or one unchanged source keeps the normal delta path.
 if (changedPointIDs === COMPARE_RUNTIME_SAMPLES && compiled.includedCount >= 5000 &&
     compiled.everySlotIndexed && changed.size >= index.size) {
  let allChanged = true
  for (const id of index.keys()) {
   if (!changed.has(id)) { allChanged = false; break }
  }
  if (allChanged) return null
 }
 if (typeof changedPointIDs === 'string') {
  if (changedPointIDs) changed.add(changedPointIDs)
 } else if (changedPointIDs !== null && changedPointIDs !== undefined && typeof changedPointIDs[Symbol.iterator] === 'function') {
  for (const id of changedPointIDs) if (typeof id === 'string' && id) changed.add(id)
 }
 for (const id of changed) {
  const mapped = index.get(id)
  if (mapped === undefined) continue
  for (const slot of mapped) slots.add(slot)
 }
 return slots
}

// 统一补丁由 runtimePatch 持有。保留旧的非枚举读取字段兼容现有内部工具，
// 渲染器不再依赖在图纸快照上拼装临时的 patch model。
function attachChangedShapes(model: SceneModel, shapes: readonly SceneShape[], affected: Set<number>, baseModel: SceneModel): SceneModel {
 const slots = affected.size > 1 ? [...affected].sort((a, b) => a - b) : affected
 const patch=createRuntimePatch(baseModel, shapes, slots)
 Object.defineProperties(model, {
  runtimePatch:{value:patch},
  changedIds:{value:patch.objectIds},
  shapeById:{value:patch.shapeById},
  baseModel:{get:()=>patch.baseModel},
 })
 return model
}

function buildModelDelta(compiled: CompiledScene, samples: SceneSamples, changedPointIDs: Iterable<string> | string | null | undefined): SceneModel | null {
 const previous = compiled.lastModel
 if (previous === null) return null
 const previousIssues = compiled.lastSlotIssues
 if (previousIssues === null) return null
 const affected = affectedSlots(compiled, samples, changedPointIDs)
 if (affected === null) return null
 let shapes = previous.shapes
 let slotIssues = previousIssues
 if (affected.size > 0) {
  const includedEntries = compiled.includedEntries
  const duplicateIds = compiled.duplicateIds
  if (duplicateIds.size > 0) {
   // 共享 ID 的变化 shape 无法按 id 打补丁；不分配增量数组，直接回退全量路径。
   for (const slot of affected) if (duplicateIds.has(includedEntries[slot].id)) return null
  }
  const nextShapes = previous.shapes.slice()
  for (const slot of affected) {
   const entry=includedEntries[slot],old=previous.shapes[slot]
   const palette=changeOnlyFill(entry,old,samples)
   if(palette){
    nextShapes[slot]=palette
    if(palette===old)affected.delete(slot)
    continue
   }
   const nextIssues = materializeInto(entry, samples, true, nextShapes, null)
   if (sameIssues(previousIssues[slot], nextIssues)) continue
   if (slotIssues === previousIssues) slotIssues = previousIssues.slice()
   slotIssues[slot] = nextIssues
  }
  if(affected.size)shapes = nextShapes
 }
 const issues = slotIssues === previousIssues ? previous.issues : [...collectIssues(compiled, slotIssues)]
 const model = sealModel(attachChangedShapes(attachAssetInventory({
  width:compiled.width,height:compiled.height,background:compiled.background,shapes,issues,truncated:compiled.truncated,
 }, compiled), shapes, affected, previous))
 rememberBuild(compiled, model, true, slotIssues, samples)
 return model
}

// Empty explicit hints select the incremental path while keeping the compiled
// baseline comparison authoritative. Runtime callers already use immutable
// snapshots and don't need to precompute the same changed IDs themselves.
export const COMPARE_RUNTIME_SAMPLES: readonly string[] = Object.freeze([])

export function buildSceneModel(value: unknown, samples: SceneSamples = {}, dynamic = true, changedPointIDs?: Iterable<string> | string | null): SceneModel | null {
 const scene = obj(value)
 let compiled = scene === value ? cache.get(value as object) : undefined
 if (!compiled || !compiledSceneIntact(compiled, value)) {
  const fresh = compileScene(value)
  if (fresh === null) return null
  compiled = fresh
  if (scene === value) cache.set(value as object, compiled)
 }
 // 增量需要基线与相同的模型模式；其他情况（首次构建、结构变化/缓存未命中、静态模式）
 // 都是全量构建，同时刷新下一轮增量的基线。
 const incremental = dynamic && compiled.lastModel !== null && compiled.lastDynamic && changedPointIDs !== undefined && changedPointIDs !== null
 if (incremental) {
  const delta = buildModelDelta(compiled, samples, changedPointIDs)
  // null 表示该增量无法用按 id 补丁的 API 寻址（变化 shape 与他者共享 objectId）。
  if (delta !== null) return delta
 }
 return buildModel(compiled, samples, dynamic)
}

// 暴露给等价性测试/基准：等价于用同一个 scene 连续调用 buildSceneModel 两次，
// 即从缓存中取出已编译结果。
export function compiledScene(value: unknown): CompiledScene | null {
 const scene = obj(value)
 if (scene !== value) return null
 return cache.get(value as object) || null
}
