import {isTuplePath} from './legacyPolyline'
import type {RuntimePatch} from './runtimePatch'
import type { ContentBounds } from './contentBounds'
import { CANVAS_MAX_SIZE, SCENE_OBJECT_LIMIT } from './sceneLimits'
import { parsePositionRanges,supportsPosition,type PositionRange } from './positionBinding'
import { createPipeFlowEvaluation } from './pipeFlow'
// 场景模型的静态编译阶段。
//
// RuntimeScene.vue 每次 samples 变化都会重建 buildSceneModel(scene, samples, true)。
// 旧的单遍实现每次调用都重新解析整份文档、重建所有父链/世界矩阵、重新校验每个图元并
// 重新分类每个绑定，尽管这些输入只取决于场景文档本身。compileScene() 把这些“每个场景
// 只做一次”的工作提升为一份可复用的纯数据结果；buildSceneModel() 之后只求值依赖样本的
// 绑定值并物化图元列表。
//
// 编译结果逐步对应旧算法，使 buildSceneModel 能逐字段复现其输出：
//   - 画布 + 图层查找（index/visible/trusted）与截断；
//   - byID 映射与每个图元精确的父链 + 组合世界矩阵；
//   - 静态校验问题（pivot/类型/图片）与 visible/opacity 输入；
//   - ownPointID / 导航 / 返回 / 历史 / 双击 / 弹窗能力；
//   - 父链支持标记与“动作已执行”分类；
//   - 每个链元素上的绑定各分类一次，生成小计划（visibility / fill / stroke /
//     rotation / level / blink / flow / opacity / text），后续构建只读样本并做算术；
//   - 最终图元顺序（layer, z, order）预计算为输出槽位；
//   - 由这些计划推导出 pointId -> 图元槽位 的反向索引，增量构建据此只重算受变化样本
//     影响的图元（它恰好覆盖计划会执行的 samples[] 读取）；
//   - buildSceneModel 负责的增量构建台账（lastModel/lastDynamic/lastSamples/
//     lastSlotIssues）：上次模型与其逐槽问题列表是下一轮增量构建的基线，每次全量
//     构建都会刷新该基线。
//
// 编译对象按引用内嵌 scene，并由 buildSceneModel 缓存在 WeakMap<scene, compiled> 中。
// compiledSceneIntact() 是信任缓存前的廉价守卫：重新检查编译消费过的结构引用
// （objects 数组/长度、逐对象身份、transform/geometry/style 引用、bindings/actions
// 数组与元素身份、canvas/图层值）。任何检测到的结构编辑都会强制重编译，因此替换
// objects/bindings/actions 的调用方与旧的纯函数行为完全一致。
//
// 不可变快照契约（审核 F-04）：编译分析不得与输入 scene 共享可变数据。
// geometry/style 容器、组合世界矩阵、pivot 数组与文本计划的参数都在编译时
// 快照（普通数据的深拷贝），因此对输入文档的就地修改不会泄漏进后续构建：构建会
// 持续返回编译时捕获的值。只有两个值有意在每次构建时从实时对象重读、因此仍可通过
// 输入修改：逐链的 visible 与 style.opacity（sceneModel.ts 与其回归测试依赖的
// 历史行为）。替换任何被跟踪的容器或元素仍会通过 compiledSceneIntact() 使编译失效；
// 希望修改被反映的调用方必须发布新的 scene 对象或替换被编辑的容器——这正是场景编辑器
// 的做法。
import { numericBindingRegistry, type NumericBindingPlan, type NumericBindingRange } from './bindingRegistry'
import { rotationPivot, rotationPivotValid } from './sceneRotation'
import {compileTransform} from './valueTransform'
import { composeWorldMatrix, validMatrix } from './sceneMatrix'
import { primitiveSymbol, PRIMITIVE_SYMBOLS } from './symbolRegistry'
import { compileVisibilityBinding, evaluateVisibilityBinding, type VisibilityPlan, type VisibilityResult } from './visibilityBinding'
export type { VisibilityPlan, VisibilityResult, VisibilityMultiPlan, VisibilityComparePlan, VisibilityBoolPlan } from './visibilityBinding'
import { compileColorBinding, evaluateColorBinding, type ColorPlan } from './colorBinding'
import { compileScalarTextBinding, type ScalarTextPlan } from './scalarTextBinding'
import {compileBooleanAnimation,compileFlowBinding,observeFlowBinding,type BooleanPlan,type FlowPlan} from './motionBinding'
export type {SignedFlowPlan,InvalidSignedFlowPlan,BooleanEvalPlan,BooleanPlan,FlowPlan} from './motionBinding'
import {compileMultiTextBinding,isMultiTextOperator,type MultiTextPlan} from './multiTextBinding'
export type { ColorPlan, ColorRange, ColorValueResult, ColorRangePlan, ColorComparePlan, ColorEnumPlan } from './colorBinding'

// ---------------------------------------------------------------------------
// 编译结果的数据结构（全部导出，供 sceneModel.ts 与等价性测试/基准复用）。
// 外部输入一律先收窄成 SceneRecord；编译计划只保存已校验的普通数据。
// ---------------------------------------------------------------------------

// 场景 JSON / 采样快照的宽松记录类型：字段由服务端与编辑器共同维护，访问具体字段前
// 先按运行时校验收窄，绝不把外部 JSON 当作可信结构。
export type SceneRecord = Record<string, unknown>
export interface SceneSample { value: unknown; quality: string }
export type SceneSamples = Record<string, SceneSample>

export type SceneMatrix6 = [number, number, number, number, number, number]

// 双击动作：导航 / 返回 / 历史（与旧实现 ownDblClickAction 返回值一一对应）。
export interface DblNavigateAction { type: 'navigate'; targetScreenId: string }
export interface DblBackAction { type: 'back' }
export interface DblHistoryAction { type: 'history'; pointId: string }
export type DblAction = DblNavigateAction | DblBackAction | DblHistoryAction

export interface ColorOverrideResult { overrides: Record<string, string> | null; issue: string }
export interface MapOverrideResult { override: number | null; issue: string }
export interface BooleanOverrideResult { value: boolean; issue: string }
// 颜色求值的中间结果：unknown 表示回退到 unknownColor（历史语义）。

export type MapRange = NumericBindingRange

// 无效计划（历史“存在未支持…绑定”分支）与各属性的有效计划。
export interface InvalidPlan { kind: 'invalid' }

export type MapEvalPlan = NumericBindingPlan
export type MapPlan = InvalidPlan | MapEvalPlan
export interface FlowPlanResult extends BooleanOverrideResult { direction?: -1 | 1 }

// 反向索引遍历时对任意属性计划的联合视图。
type AnyPlan = VisibilityPlan | ColorPlan | MapPlan | FlowPlan

// 某个属性在一条链元素上的选择结果：count>1 表示历史“重复绑定”问题，此时 plan 为 null。
export interface Selection<P> { count: number; plan: P | null }

export type TextBindingItem =
  | {kind:'text'; multi:true; plan:MultiTextPlan}
  | {kind:'text'; multi:false; plan:ScalarTextPlan; numericReadout:boolean}
export interface UnsupportedTextItem { kind: 'unsupported' }
export type TextItem = TextBindingItem | UnsupportedTextItem
export interface TextPlan { dupText: boolean; items: TextItem[] }

// 父链元素：o 保留输入对象的实时引用（历史语义：每次构建重读 visible/style.opacity），
// 其余分类结果均为编译期快照。
export interface ChainItem {
  o: SceneRecord
  trusted: boolean
  vis: Selection<VisibilityPlan> | null
  fill: Selection<ColorPlan> | null
  stroke: Selection<ColorPlan> | null
  rotation: Selection<MapPlan> | null
  level: Selection<MapPlan> | null
  blink: Selection<BooleanPlan> | null
  flow: Selection<FlowPlan> | null
  opacity: Selection<MapPlan> | null
}

export interface ColorSlots { items: Array<Selection<ColorPlan> | null>; supported: boolean }
export type PositionPlan={kind:'invalid'}|{kind:'position';id:string;ranges:PositionRange[]}
export interface DynamicPlan {
  position: PositionPlan | null
  visibility: Array<Selection<VisibilityPlan> | null> | null
  fill: ColorSlots | null
  stroke: ColorSlots | null
  rotation: Array<Selection<MapPlan> | null> | null
  level: Array<Selection<MapPlan> | null> | null
  blink: Array<Selection<BooleanPlan> | null> | null
  flow: Array<Selection<FlowPlan> | null> | null
  spin?: Selection<BooleanPlan>
  opacity: Array<Selection<MapPlan> | null> | null
  text: TextPlan | null
}

// compileChainInfo 的返回值：逐链元素计划 + 是否存在对应绑定的快速标记。
export interface CompiledChainInfo {
  info: ChainItem[]
  hasVisibility: boolean
  hasFill: boolean
  hasStroke: boolean
  hasRotation: boolean
  hasLevel: boolean
  hasBlink: boolean
  hasFlow: boolean
  hasOpacity: boolean
}

export interface LayerEntry { raw: unknown; o: SceneRecord; index: number; id: string; visible: boolean; trusted: boolean }

// 缓存守卫记录的结构引用：compiledSceneIntact() 只比较这些引用（不做深比较）。
export interface SceneGuard {
  transform: unknown
  geometry: unknown
  style: unknown
  bindings: unknown
  bindingCount: number
  bindingElems: unknown[] | null
  actions: unknown
  actionCount: number
  actionElems: unknown[] | null
}

export interface CompiledEntryBase {
  raw: unknown
  o: SceneRecord
  order: number
  warnings: readonly string[]
  slot: number
  guard: SceneGuard | null
}
export interface ExcludedEntry extends CompiledEntryBase { included: false }
interface Conversion {
 id:string
 run:ReturnType<typeof compileTransform>|null
 objectId:string
 type:string
}
// Each converted binding gets its own sample slot, even when multiple
// properties use the same point with different conversions.
function convertedBindings(object:SceneRecord, conversions:Map<string,Conversion>){
 if(!Array.isArray(object.bindings)||!object.bindings.some(b=>b?.transformScript))return object
 const bindings=object.bindings.map(b=>{
  if(!b?.transformScript||!onePoint(b))return b
  const slot='@transform/'+conversions.size
  let run:Conversion['run']=null
  try{run=compileTransform(b.transformScript)}catch{/* invalid imported scripts yield a bad sample */}
  conversions.set(slot,{id:b.pointIds[0],run,objectId:text(object.id),type:text(object.type)})
  return {...b,pointIds:[slot]}
 })
 return {...object,bindings}
}

export interface IncludedEntry extends CompiledEntryBase {
  included: true
  type: string
  id: string
  layer: LayerEntry
  z: number
  pivot: readonly [number, number]
  postIssues: readonly string[]
  geometryBase: Readonly<SceneRecord>
  styleBase: Readonly<SceneRecord>
  matrix: Readonly<SceneMatrix6>
  layout?:{fields:{key:string;id:string}[];local:SceneMatrix6;parents:SceneMatrix6[]}
  conversions?:Map<string,Conversion>
  sampleKeys?:Set<string>
  chainInfo: ChainItem[]
  ownPointId: string
  navigateId: string
  back: boolean
  history: boolean
  popup: boolean
  dbl: Readonly<DblAction> | null
  safeAncestors: boolean
  parentUnsupported: boolean
  actionUnsupported: boolean
  staticFlag: boolean
  dynamic: DynamicPlan | null
}
export type CompiledEntry = ExcludedEntry | IncludedEntry

// 物化后的图元：渲染模型的唯一输入，字段与旧实现逐字段一致。
export interface SceneShape {
  readonly numericReadout?: true
  readonly id: string
  readonly type: string
  readonly geometry: Readonly<SceneRecord>
  readonly style: Readonly<SceneRecord>
  readonly matrix: Readonly<SceneMatrix6>
  readonly z: number
  readonly order: number
  readonly layer: number
  readonly issue: string
  readonly visible: boolean
  readonly pointId: string
  readonly navigateTarget: string
  readonly backAction: boolean
  readonly historyAction: boolean
  readonly dblAction: Readonly<DblAction> | null
  readonly popupAction: boolean
  readonly rotation: number
  readonly pivot: readonly [number, number]
  readonly level: number | null
  readonly blink: boolean
  readonly flow: boolean
  readonly flowDirection?: -1 | 1
  readonly spin?: true
}

// 渲染模型。增量构建把 changedIds/shapeById/baseModel 作为“非枚举”属性挂上，
// 因此与全量构建的 deepEqual/JSON 比较保持一致。
export interface SceneModel {
  readonly contentBounds?: Readonly<ContentBounds> | null
  readonly width: number
  readonly height: number
  readonly background: string
  readonly shapes: readonly SceneShape[]
  readonly issues: readonly string[]
  readonly truncated: boolean
  readonly runtimePatch?: RuntimePatch
  readonly changedIds?: readonly string[]
  readonly shapeById?: ReadonlyMap<string, SceneShape>
  readonly baseModel?: SceneModel
  readonly assetHashes?: readonly string[]
}

// 缓存中的编译结果；增量构建台账由 buildSceneModel 维护。
export interface CompiledScene {
  scene: unknown
  canvas: SceneRecord
  width: number
  height: number
  background: string
  layersRef: readonly unknown[]
  layers: LayerEntry[]
  lookup: Map<string, LayerEntry>
  objectsRef: readonly unknown[]
  fixedObjectList: boolean
  objectsLength: number
  truncated: boolean
  entries: CompiledEntry[]
  includedEntries: IncludedEntry[]
  includedCount: number
  duplicateIds: Set<string>
  pointToSlots: Map<string, Set<number>>
  everySlotIndexed: boolean
  lastModel: SceneModel | null
  lastDynamic: boolean
  lastSamples: SceneSamples | null
  lastSlotIssues: Array<string[] | null> | null
}

// ---------------------------------------------------------------------------
// 常量
// ---------------------------------------------------------------------------
const MAX_CHAIN = 1000
const RESERVED_BINDING_PROPERTIES = new Set<string>(['x','y','width','height','visible', 'fill', 'stroke', 'blink', 'flow', 'spin', 'level', 'rotation', 'opacity', 'position'])
const COLOR_PROPERTIES: ReadonlyArray<'fill' | 'stroke'> = ['fill', 'stroke']
const EMPTY: readonly never[] = Object.freeze([])

export const POINT_TYPES = new Set<string>(PRIMITIVE_SYMBOLS.filter(symbol => symbol.pointReference).map(symbol => symbol.kind))
export const CLICK_TYPES = new Set<string>(PRIMITIVE_SYMBOLS.map(symbol => symbol.kind))

// 宽松取值工具：所有外部输入都先经过这些收窄函数，非法值回退到历史默认值。
const obj = (v: unknown): SceneRecord => v !== null && typeof v === 'object' && !Array.isArray(v) ? v as SceneRecord : {}
const text = (v: unknown): string => typeof v === 'string' ? v : ''
const number = (v: unknown, fallback = 0): number => typeof v === 'number' && Number.isFinite(v) && Math.abs(v) <= 1e7 ? v : fallback
const color = (v: unknown, fallback: string): string => {const c=text(v);return /^#(?:[a-f\d]{3}|[a-f\d]{4}|[a-f\d]{6}|[a-f\d]{8})$/i.test(c)||['none','transparent','black','white'].includes(c)?c:fallback}
const onePoint = (binding: SceneRecord): boolean => Array.isArray(binding.pointIds) && binding.pointIds.length === 1 && typeof binding.pointIds[0] === 'string' && binding.pointIds[0] !== ''
const placeholderPolicy = (binding: SceneRecord): boolean => binding.badPolicy === undefined || binding.badPolicy === 'placeholder'

// F-04 快照工具：编译结果与输入 scene 之间不允许共享可变引用，否则任何就地修改
// 都会绕过 guard（guard 只比较容器/元素引用，不做每帧深比较）直接改变后续构建。
// 保留 JSON 数据及普通对象（含 null 原型）；不向运行模型泄漏函数、访问器或类实例。
// WeakMap 保持共享子结构并防止循环数据无限递归；只冻结这里拥有的副本。
function snapshotValue(value: unknown, seen: WeakMap<object, unknown> = new WeakMap()): unknown {
 if (value === null || value === undefined || typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') return value
 if (typeof value !== 'object') return undefined
 const memo = seen.get(value)
 if (memo !== undefined) return memo
 if (Array.isArray(value)) {
  const copy = new Array(value.length)
  seen.set(value, copy)
  for (let index = 0; index < value.length; index += 1) {
   const entry = Object.getOwnPropertyDescriptor(value,index)
   if (entry && 'value' in entry) copy[index] = snapshotValue(entry.value, seen)
  }
  return Object.freeze(copy)
 }
 const prototype = Object.getPrototypeOf(value)
 if (prototype !== Object.prototype && prototype !== null) return undefined
 const copy = Object.create(prototype) as SceneRecord
 seen.set(value, copy)
 for (const key of Object.keys(value)) {
  const entry = Object.getOwnPropertyDescriptor(value,key)
  if (entry && 'value' in entry) Object.defineProperty(copy,key,{value:snapshotValue(entry.value,seen),enumerable:true})
 }
 return Object.freeze(copy)
}
const EMPTY_RECORD: Readonly<SceneRecord> = Object.freeze({})
function snapshotRecord(value: unknown): Readonly<SceneRecord> {
 const source = obj(value)
 const snapshot = snapshotValue(source)
 return snapshot === undefined ? EMPTY_RECORD : snapshot as Readonly<SceneRecord>
}
// Only used on compiler-created plan containers (never on guard/source refs).
function freezeCompiledPlan<T>(owned: T): T {
 if (owned === null || typeof owned !== 'object' || Object.isFrozen(owned)) return owned
 for (const item of Object.values(owned)) freezeCompiledPlan(item)
 return Object.freeze(owned)
}
// ---------------------------------------------------------------------------
// 点击能力：每个对象只解析一次。以下检查与旧实现逐字节一致（保留原注释便于评审）。
// ---------------------------------------------------------------------------

// 服务器只解析选中对象自身上的绑定，不解析动作或祖先。含糊/畸形的绑定绝不产生点击目标。
function ownPointID(object: SceneRecord): string {
 if(!Array.isArray(object.bindings)||!object.bindings.length)return ''
 const ids=new Set<string>()
 for(const raw of object.bindings){
  if(!raw||typeof raw!=='object'||Array.isArray(raw)||typeof raw.property!=='string'||!raw.property||typeof raw.op!=='string'||!raw.op||!Array.isArray(raw.pointIds)||!raw.pointIds.length||obj(raw.params)._unsupported===true)return ''
  for(const id of raw.pointIds){if(typeof id!=='string'||!/^[0-9a-f]{32}$/.test(id))return '';ids.add(id)}
 }
 return ids.size===1?[...ids][0]:''
}

// The same closed set is resolved from the immutable published version on
// the server. A pair may contain only one navigation target per trigger.
function readNavigationSlots(object: SceneRecord): { click?: string; dblclick?: string } | null {
 const actions=object.actions
 if(!Array.isArray(actions)||actions.length===0||actions.length>2)return null
 const slots: {click?:string;dblclick?:string}={}
 for(const action of actions){
  if(!action||typeof action!=='object'||Array.isArray(action)||Object.keys(action).length!==3||
     action.type!=='navigate'||(action.trigger!=='click'&&action.trigger!=='dblclick')||
     typeof action.targetScreenId!=='string'||!/^[0-9a-f]{32}$/.test(action.targetScreenId))return null
  const trigger=action.trigger as 'click'|'dblclick'
  if(slots[trigger])return null
  slots[trigger]=action.targetScreenId
 }
 return slots
}

// 双击动作与单击动作分开解析：服务器对每个触发器最多允许一个动作，因此绝不会扩大点击面。
function ownDblClickAction(object: SceneRecord, navigationTarget?: string): DblAction | null {
 if(navigationTarget)return {type:'navigate',targetScreenId:navigationTarget}
 if(!Array.isArray(object.actions)||object.actions.length>2)return null
 const candidates=object.actions.filter(a=>a&&typeof a==="object"&&!Array.isArray(a)&&a.trigger==="dblclick")
 if(candidates.length!==1)return null
 const action=candidates[0]
 const keys=Object.keys(action).sort().join(",")
 if(action.type==="back"){
  return keys==="trigger,type"?{type:"back"}:null
 }
 if(action.type==="history"){
  if(keys!=="pointId,trigger,type"||typeof action.pointId!=="string"||!/^[0-9a-f]{32}$/.test(action.pointId))return null
  return {type:"history",pointId:action.pointId}
 }
 return null
}

// 弹窗动作通过已发布的 action:popup 绑定解析一个测点。
function ownPopupClick(object: SceneRecord): boolean {
 if(!Array.isArray(object.actions)||object.actions.length!==1)return false
 const action=object.actions[0]
 if(!action||typeof action!=="object"||Array.isArray(action))return false
 const keys=Object.keys(action).sort().join(",")
 if(keys!==(action.trigger===undefined?"pointId,type":"pointId,trigger,type"))return false
 if(action.type!=="popup"||(action.trigger!==undefined&&action.trigger!=="click"))return false
 return typeof action.pointId==="string"&&/^[0-9a-f]{32}$/.test(action.pointId)
}

// 历史动作是第三种受支持的点击动作；服务器只通过已发布对象的绑定暴露其测点，
// 因此这里不信任任何测点 ID。
function ownHistoryClick(object: SceneRecord): boolean {
 if(!Array.isArray(object.actions)||object.actions.length!==1)return false
 const action=object.actions[0]
 if(!action||typeof action!=='object'||Array.isArray(action))return false
 const keys=Object.keys(action).sort().join(',')
 if(keys!==(action.trigger===undefined?'pointId,type':'pointId,trigger,type'))return false
 if(action.type!=='history'||(action.trigger!==undefined&&action.trigger!=='click'))return false
 return typeof action.pointId==='string'&&/^[0-9a-f]{32}$/.test(action.pointId)
}

// 返回动作是另一种受支持的点击动作。它必须是唯一一个无额外字段的惰性动作；
// 运行态执行 history.back()。
function ownBackClick(object: SceneRecord): boolean {
 if(!Array.isArray(object.actions)||object.actions.length!==1)return false
 const action=object.actions[0]
 if(!action||typeof action!=='object'||Array.isArray(action))return false
 const keys=Object.keys(action).sort().join(',')
 if(keys!==(action.trigger===undefined?'type':'trigger,type'))return false
 return action.type==='back'&&(action.trigger===undefined||action.trigger==='click')
}

// ---------------------------------------------------------------------------
// 静态绑定分类。下面每个分支都是旧 runtimeXXX 辅助函数的结构部分：参数/测点 ID
// 校验完全相同，只是把样本查找与算术移到下方的 evaluate* 函数。无效计划保留历史
// 问题文案。
// ---------------------------------------------------------------------------

const INVALID_MAP: InvalidPlan = Object.freeze({kind:'invalid'})

const planRotation = (binding: SceneRecord): MapPlan => numericBindingRegistry.rotation.compile(binding) ?? INVALID_MAP
const planLevel = (binding: SceneRecord): MapPlan => numericBindingRegistry.level.compile(binding) ?? INVALID_MAP
const planOpacity = (binding: SceneRecord): MapPlan => numericBindingRegistry.opacity.compile(binding) ?? INVALID_MAP

// 选择一条链元素上某个属性的绑定。count>1 变成历史“重复绑定”问题，1 只分类一次，
// 0 直接跳过。
// 选择某个链元素上某个属性的绑定。count>1 变成历史“重复绑定”问题，1 只分类一次，0 跳过。
function selectBindings<Plan>(bindings: SceneRecord[], property: string, classify: (binding: SceneRecord) => Plan): Selection<Plan> | null {
 let match: SceneRecord | null = null, count = 0
 for (let index = 0; index < bindings.length; index += 1) {
  const binding = bindings[index]
  if (!binding || typeof binding !== 'object' || Array.isArray(binding) || binding.property !== property) continue
  count += 1
  if (count === 1) match = binding
 }
 if (count === 0) return null
 return {count, plan: count === 1 ? classify(match as SceneRecord) : null}
}

// ---------------------------------------------------------------------------
// 编译计划的逐样本求值。这些函数复现旧 runtimeXXX 链式辅助函数的动态部分；问题
// 文案顺序与精确的失败安全分支均保持不变。
// ---------------------------------------------------------------------------

function addIssue(issues: string[] | null, issue: string): string[] {
 if (issues === null) return [issue]
 if (!issues.includes(issue)) issues.push(issue)
 return issues
}

export function evaluateVisibility(items: Array<Selection<VisibilityPlan> | null>, samples: SceneSamples): VisibilityResult {
 let hidden=false
 let issues:string[]|null=null
 for (const selected of items) {
  if (!selected) continue
  if (selected.count > 1) { issues=addIssue(issues, '存在重复的可见性绑定'); continue }
  if (selected.plan === null) continue
  const outcome=evaluateVisibilityBinding(selected.plan,samples)
  if (outcome.issue) issues=addIssue(issues,outcome.issue)
  else if (!outcome.visible) hidden=true
 }
 return {visible: issues !== null || !hidden, issue: issues === null ? '' : issues.join('、')}
}

export function evaluateColors(dynamic: DynamicPlan, samples: SceneSamples): ColorOverrideResult {
 let overrides: Record<string, string> | null = null
 let issues: string[] | null = null
 for (const property of COLOR_PROPERTIES) {
  const plan = dynamic[property]
  if (!plan) continue
  let chosen: string | null = null, unknown: string | null = null, invalid = false, found = false
  for (const selected of plan.items) {
   if (!selected) continue
   if (selected.count > 1) { found = true; invalid = true; issues = addIssue(issues, '存在重复的颜色绑定'); continue }
   found = true
   // count===1 时 plan 必然非 null；守卫只为类型收窄。
   if (selected.plan === null) continue
   const result = evaluateColorBinding(selected.plan, samples)
   if (result.issue) {
    if (result.unknown && unknown === null) unknown = result.color
    else if (!result.unknown) invalid = true
    issues = addIssue(issues, result.issue)
   } else if (chosen === null) chosen = result.color
  }
  if (!found) continue
  if (!plan.supported) { issues = addIssue(issues, '图元不支持该颜色属性'); continue }
  if (unknown !== null) { if (overrides === null) overrides = {}; overrides[property] = unknown }
  else if (!invalid && chosen !== null) { if (overrides === null) overrides = {}; overrides[property] = chosen }
 }
 return {overrides, issue: issues === null ? '' : issues.join('、')}
}

export function evaluateRotation(items: Array<Selection<MapPlan> | null>, samples: SceneSamples): MapOverrideResult { return numericBindingRegistry.rotation.evaluate(items, samples) }
export function evaluateLevel(items: Array<Selection<MapPlan> | null>, samples: SceneSamples): MapOverrideResult { return numericBindingRegistry.level.evaluate(items, samples) }
export function evaluateOpacity(items: Array<Selection<MapPlan> | null>, samples: SceneSamples): MapOverrideResult { return numericBindingRegistry.opacity.evaluate(items, samples) }

function evaluateBoolean(items: Array<Selection<BooleanPlan> | null>, samples: SceneSamples, dupText: string, invalidText: string, qualityText: string, typeText: string): BooleanOverrideResult {
 let value = false, found = false
 let issues: string[] | null = null
 for (const selected of items) {
  if (!selected) continue
  if (selected.count > 1) { found = true; issues = addIssue(issues, dupText); continue }
  found = true
  const plan = selected.plan
  if (plan === null) continue
  if (plan.kind !== 'eval') { issues = addIssue(issues, invalidText); continue }
  const sample = Object.hasOwn(samples, plan.id) ? samples[plan.id] : undefined
  if (!sample || typeof sample !== 'object' || sample.quality !== 'good') { issues = addIssue(issues, qualityText); continue }
  if (typeof sample.value !== 'boolean') { issues = addIssue(issues, typeText); continue }
  if (sample.value) value = true
 }
 if (!found) return EMPTY_BOOLEAN
 return {value, issue:issues === null ? '' : issues.join('、')}
}

export function evaluateBlink(items: Array<Selection<BooleanPlan> | null>, samples: SceneSamples): BooleanOverrideResult { return evaluateBoolean(items, samples, '存在重复的闪烁绑定', '存在未支持的闪烁绑定', '闪烁质量不可靠', '闪烁绑定要求布尔值') }
export function evaluateSpin(item:Selection<BooleanPlan>,samples:SceneSamples):BooleanOverrideResult {
 return evaluateBoolean([item],samples,'存在重复的持续旋转绑定','存在未支持的持续旋转绑定','持续旋转质量不可靠','持续旋转绑定要求布尔值')
}
export function evaluateFlow(items: Array<Selection<FlowPlan> | null>, samples: SceneSamples): FlowPlanResult {
 const evaluator = createPipeFlowEvaluation()
 for (const selected of items) {
  if (!selected) continue
  if (selected.count > 1) { evaluator.issue('存在重复的流动绑定'); continue }
  const plan = selected.plan
  if (!plan) continue
  observeFlowBinding(evaluator,plan,samples)
 }
 const result = evaluator.result()
 return {value:result.flow,...(result.direction===undefined?{}:{direction:result.direction}),issue:result.issue}
}

const EMPTY_BOOLEAN: BooleanOverrideResult = Object.freeze({value:false, issue:''})
export const EMPTY_VISIBILITY: VisibilityResult = Object.freeze({visible:true, issue:''})
export const EMPTY_COLORS: ColorOverrideResult = Object.freeze({overrides:null, issue:''})

// ---------------------------------------------------------------------------
// 编译
// ---------------------------------------------------------------------------

function resolveWorld(object: SceneRecord, byID: Map<string, SceneRecord>, lookup: Map<string, LayerEntry>, warnings: string[]): { matrix: SceneMatrix6; chain: SceneRecord[] } | null {
 if (!validMatrix(object.transform)) { warnings.push('图元变换无效'); return null }
 let parentId = text(object.parentId)
 const seen = new Set<string>([text(object.id)])
 const chain: SceneRecord[] = [object]
 while (parentId) {
  if (seen.has(parentId)) { warnings.push('图元层级无效'); return null }
  seen.add(parentId)
  const parent = byID.get(parentId)
  if (!parent) { warnings.push('图元父级缺失'); return null }
  if (!lookup.get(text(parent.layerId))?.visible) return null
  chain.push(parent)
  if (!validMatrix(parent.transform)) { warnings.push('图元变换无效'); return null }
  parentId = text(parent.parentId)
  if (seen.size > MAX_CHAIN) { warnings.push('图元层级过深'); return null }
 }
 const matrix = composeWorldMatrix(object.transform, chain.slice(1).map(parent => parent.transform))
 if (!matrix) { warnings.push('图元变换超出范围'); return null }
 return {matrix, chain}
}

function compileChainInfo(chain: SceneRecord[], lookup: Map<string, LayerEntry>): CompiledChainInfo {
 const info: ChainItem[] = new Array(chain.length)
 let hasVisibility = false, hasFill = false, hasStroke = false, hasRotation = false, hasLevel = false, hasBlink = false, hasFlow = false, hasOpacity = false
 for (let index = 0; index < chain.length; index += 1) {
  const object = chain[index]
  const bindings = Array.isArray(object.bindings) ? object.bindings : null
  // 保留输入对象的实时引用（o）是历史语义：materializeInto 每次构建都重读
  // visible 与 style.opacity（见 sceneModel.ts），其余字段一律走编译快照。
  const item: ChainItem = {
   o: object,
   trusted: !!lookup.get(text(object.layerId))?.trusted,
   vis: null, fill: null, stroke: null, rotation: null, level: null, blink: null, flow: null, opacity: null,
  }
  if (bindings) {
   item.vis = selectBindings(bindings, 'visible', compileVisibilityBinding)
   item.fill = selectBindings(bindings, 'fill', compileColorBinding)
   item.stroke = selectBindings(bindings, 'stroke', compileColorBinding)
   item.rotation = selectBindings(bindings, 'rotation', planRotation)
   item.level = selectBindings(bindings, 'level', planLevel)
   item.blink = selectBindings(bindings, 'blink', compileBooleanAnimation)
   item.flow = selectBindings(bindings, 'flow', compileFlowBinding)
   item.opacity = selectBindings(bindings, 'opacity', planOpacity)
   if (item.vis) hasVisibility = true
   if (item.fill) hasFill = true
   if (item.stroke) hasStroke = true
   if (item.rotation) hasRotation = true
   if (item.level) hasLevel = true
   if (item.blink) hasBlink = true
   if (item.flow) hasFlow = true
   if (item.opacity) hasOpacity = true
  }
  info[index] = item
 }
 return {info, hasVisibility, hasFill, hasStroke, hasRotation, hasLevel, hasBlink, hasFlow, hasOpacity}
}

function compileTextPlan(object: SceneRecord, type: string): TextPlan | null {
 const raw = object.bindings
 if (!Array.isArray(raw) || raw.length === 0) return null
 const bindings: SceneRecord[] = raw.map(obj)
 let textCount = 0
 for (const binding of bindings) if (binding.property === 'text' || binding.property === 'value') textCount += 1
 const dupText = type === 'text' && textCount > 1
 const items: TextItem[] = []
 for (const binding of bindings) {
  const property = binding.property
  if (typeof property === 'string' && RESERVED_BINDING_PROPERTIES.has(property)) continue
  if (type === 'text' && (property === 'text' || property === 'value')) {
   if (textCount === 1) {
    const captured=snapshotRecord(binding)
    if (isMultiTextOperator(captured.op)) {
     items.push({kind:'text',plan:compileMultiTextBinding(captured),multi:true})
    } else {
     items.push({kind:'text',plan:compileScalarTextBinding(captured),numericReadout:captured.op==='formatNumber',multi:false})
    }
   }
  } else items.push(UNSUPPORTED_TEXT_BINDING)
 }
 if (!dupText && items.length === 0) return null
 return {dupText, items}
}

const UNSUPPORTED_TEXT_BINDING: UnsupportedTextItem = Object.freeze({kind:'unsupported'})

function guardOf(object: unknown): SceneGuard | null {
 if (object === null || typeof object !== 'object' || Array.isArray(object)) return null
 const record = object as SceneRecord
 const bindings = record.bindings
 const actions = record.actions
 return {
  transform: record.transform,
  geometry: record.geometry,
  style: record.style,
  bindings,
  bindingCount: Array.isArray(bindings) ? bindings.length : 0,
  bindingElems: Array.isArray(bindings) && bindings.length ? bindings.slice() : null,
  actions,
  actionCount: Array.isArray(actions) ? actions.length : 0,
  actionElems: Array.isArray(actions) && actions.length ? actions.slice() : null,
 }
}

// ---------------------------------------------------------------------------
// 增量构建的反向索引：pointId -> 纳入渲染条目中“编译计划能读取该测点样本”的槽位。
//
// 索引直接由编译计划推导，而不是绑定属性白名单，因此可证明它是 buildSceneModel
// 执行的全部 samples[] 读取的超集：每次读取都经过下方创建的计划（无效计划与不支持的
// 文本条目在触碰样本前就返回），且每个这样的计划都会贡献它的测点 ID。没有绑定的条目
// 没有动态计划，因此永不进入索引。
// ---------------------------------------------------------------------------

function visitEntryPointIDs(entry: IncludedEntry, visit: (id: string) => void): void {
 for(const field of entry.layout?.fields??[])visit(field.id)
 const dynamic = entry.dynamic
 if (!dynamic) return
 const visitPlan = (plan: AnyPlan | null): void => {
  if (!plan || plan.kind === 'invalid' || plan.kind === 'invalid-signed-flow') return
  if (plan.kind === 'multi') { for (const id of plan.ids) visit(id); return }
  if (typeof plan.id === 'string' && plan.id) visit(plan.id)
 }
 const visitSelections = (selections: Array<Selection<AnyPlan> | null> | null): void => {
  if (!selections) return
  for (const selected of selections) if (selected) visitPlan(selected.plan)
 }
 visitSelections(dynamic.visibility)
 visitSelections(dynamic.rotation)
 visitSelections(dynamic.level)
 visitSelections(dynamic.blink)
 visitSelections(dynamic.flow)
 if(dynamic.spin)visitPlan(dynamic.spin.plan)
 visitSelections(dynamic.opacity)
 if(dynamic.position?.kind==='position')visit(dynamic.position.id)
 // 颜色计划即使图元类型不支持该属性也会被求值（并读取样本），因为必须报告
 // 不可靠值的问题。
 for (const colors of [dynamic.fill, dynamic.stroke]) {
  if (!colors) continue
  for (const selected of colors.items) if (selected) visitPlan(selected.plan)
 }
 const text = dynamic.text
 if (text) for (const item of text.items) {
  if (item.kind !== 'text') continue
  if (!item.multi) { if (item.plan.kind !== 'invalid') visit(item.plan.id); continue }
  if (item.plan.kind === 'multi') for (const id of item.plan.ids) visit(id)
 }
}
export function compileScene(value: unknown): CompiledScene | null {
 const scene = obj(value)
 const canvas = obj(scene.canvas)
 const width = number(canvas.width), height = number(canvas.height)
 // scene.objects 必须在读取前收窄成数组，后续按数量截断到 SCENE_OBJECT_LIMIT。
 const objects = Array.isArray(scene.objects) ? scene.objects : null
 if (width <= 0 || height <= 0 || width > CANVAS_MAX_SIZE || height > CANVAS_MAX_SIZE || objects === null) return null
 const background = color(canvas.background, '#fff')

 const layers = Array.isArray(scene.layers) ? scene.layers : EMPTY
 const lookup = new Map<string, LayerEntry>()
 const layerEntries: LayerEntry[] = new Array(layers.length)
 for (let index = 0; index < layers.length; index += 1) {
  const raw = layers[index]
  const layer = obj(raw)
  const entry: LayerEntry = {raw, o:layer, index, id:text(layer.id), visible:layer.visible !== false, trusted:layer.visible === undefined || typeof layer.visible === 'boolean'}
  layerEntries[index] = entry
  lookup.set(entry.id, entry)
 }

 const objectsLength = objects.length
 const fixedObjectList = fixedObjectLists.has(objects)
 const count = Math.min(objectsLength, SCENE_OBJECT_LIMIT)
 const byID = new Map<string, SceneRecord>()
 const raws: Array<{ raw: unknown; o: SceneRecord }> = new Array(count)
 for (let order = 0; order < count; order += 1) {
  const raw = objects[order]
  const object = obj(raw)
  raws[order] = {raw, o:object}
  byID.set(text(object.id), object)
 }

 const entries: CompiledEntry[] = new Array(count)
 const included: IncludedEntry[] = []
 for (let order = 0; order < count; order += 1) {
  const {raw, o} = raws[order]
  const type = text(o.type), id = text(o.id), layer = lookup.get(text(o.layerId))
  if (!id || !layer || !layer.visible || type === 'group') {
   entries[order] = {raw, o, order, included:false, warnings:EMPTY, slot:-1, guard:fixedObjectList ? null : guardOf(o)}
   continue
  }
  const warnings: string[] = []
  const world = resolveWorld(o, byID, lookup, warnings)
  if (!world) {
   entries[order] = {raw, o, order, included:false, warnings, slot:-1, guard:fixedObjectList ? null : guardOf(o)}
   continue
  }
  const pivot = rotationPivot(o.pivot)
  const postIssues: string[] = []
  if (o.pivot !== undefined && !rotationPivotValid(o.pivot)) postIssues.push('图元旋转中心无效')
  if (!primitiveSymbol(type)) postIssues.push('存在未支持的图元')
  if (type === 'image' && !/^[0-9a-f]{64}$/.test(text(obj(o.geometry).assetHash))) postIssues.push('图片资源无效')

  const scripted=world.chain.some(item=>Array.isArray(item.bindings)&&item.bindings.some(b=>b?.transformScript))
  const conversions=scripted?new Map<string,Conversion>():null
  const chain=conversions?world.chain.map(item=>convertedBindings(item,conversions)):world.chain
  const own=chain[0]
  const fields=Array.isArray(own.bindings)?own.bindings.filter(b=>b?.op==='identity'&&['x','y','width','height'].includes(b.property)&&onePoint(b)).map(b=>({key:b.property,id:b.pointIds[0]})):[]
  const {info, hasVisibility, hasFill, hasStroke, hasRotation, hasLevel, hasBlink, hasFlow, hasOpacity} = compileChainInfo(chain, lookup)
  // 几何/样式做深快照：编译结果不与输入 scene 共享可变容器或嵌套数组，
  // 就地修改 scene.objects[i].geometry/style 不会泄漏进后续构建（F-04）。
  const originalGeometry = snapshotRecord(o.geometry)
  // Project only the compiler's owned snapshot, once. Layout, viewport
  // bounds and the Leafer renderer must all see the same coordinates.
  const geometryBase: Readonly<SceneRecord> = type==='polyline'&&isTuplePath(originalGeometry.points)
   ? Object.freeze({...originalGeometry,points:Object.freeze(originalGeometry.points.map(([x,y])=>Object.freeze({x,y})))})
   : originalGeometry
  const styleBase = snapshotRecord(o.style)
  const fillSupported = type === 'rect' || type === 'ellipse' || type === 'text' || (type === 'polyline' && geometryBase.closed === true)
  const strokeSupported = type === 'rect' || type === 'ellipse' || type === 'polyline'

  let safeAncestors = true
  let parentUnsupported = false
  let staticFlag = false
  for (let index = 0; index < info.length; index += 1) {
   const object = info[index].o
   const bindings = object.bindings
   const actions = object.actions
   if ((Array.isArray(bindings) && bindings.length > 0) || (Array.isArray(actions) && actions.length > 0)) staticFlag = true
   if (index === 0) continue
   if (!(actions === undefined || (Array.isArray(actions) && actions.length === 0))) safeAncestors = false
   if ((Array.isArray(bindings) && bindings.some((item): boolean => !['visible','fill','stroke'].includes(text(obj(item).property)))) || (Array.isArray(actions) && actions.length > 0)) parentUnsupported = true
  }

  const navigation = readNavigationSlots(o)
  const navigateId = navigation?.click ?? ''
  const back = ownBackClick(o)
  const history = ownHistoryClick(o)
  // A popup and a trend can coexist only in distinct, validated slots.
  const popupTrend = Array.isArray(o.actions) && o.actions.length===2 &&
   o.actions.some(a=>a?.trigger==='click' && ownPopupClick({actions:[a]})) &&
   o.actions.some(a=>a?.trigger==='dblclick' && a.type==='history' && ownHistoryClick({actions:[{...a,trigger:'click'}]}))
  const popup = ownPopupClick(o) || popupTrend
  const dbl = ownDblClickAction(o, navigation?.dblclick)
  const actionUnsupported = Array.isArray(o.actions) && o.actions.length > 0 && !navigateId && !back && !history && !dbl && !popup
  const ownPosition=Array.isArray(own.bindings)?own.bindings.map(obj).filter(binding=>binding.property==='position'):[]
  let position:PositionPlan|null=null
  if(ownPosition.length){
   const binding=ownPosition[0]
   const ranges=ownPosition.length===1&&supportsPosition(type)&&binding.op==='mapRange'&&onePoint(binding)&&placeholderPolicy(binding)
    ? parsePositionRanges(binding.params) : null
   position=ranges?{kind:'position',id:(binding.pointIds as string[])[0],ranges}:{kind:'invalid'}
  }
  const textPlan = compileTextPlan(own, type)
  const spin=type==='polyline'&&geometryBase.closed===true&&Array.isArray(own.bindings)?selectBindings(own.bindings,'spin',compileBooleanAnimation):null
  const dynamic: DynamicPlan | null = (spin !== null || position !== null || textPlan !== null || hasVisibility || hasFill || hasStroke || hasRotation || hasLevel || hasBlink || hasFlow || hasOpacity) ? {
   visibility: hasVisibility ? info.map(item => item.vis) : null,
   fill: hasFill ? {items: info.map(item => item.fill), supported: fillSupported} : null,
   stroke: hasStroke ? {items: info.map(item => item.stroke), supported: strokeSupported} : null,
   rotation: hasRotation ? info.map(item => item.rotation) : null,
   level: hasLevel ? info.map(item => item.level) : null,
   blink: hasBlink ? info.map(item => item.blink) : null,
   flow: hasFlow ? info.map(item => item.flow) : null,
   ...(spin?{spin}:{}),
   opacity: hasOpacity ? info.map(item => item.opacity) : null,
   text: textPlan,
   position,
  } : null

  const entry: IncludedEntry = {
   raw, o, order, included:true, warnings, slot:-1,
   type, id, layer, z:number(o.z), pivot:Object.freeze(pivot), // rotationPivot 已返回新数组，不与输入 pivot 共享
   postIssues:Object.freeze(postIssues),
   geometryBase, styleBase,
   // composeWorldMatrix 在没有祖先时原样返回 local（即输入 transform 数组），
   // 这里始终复制一份，消除 model.matrix 与场景 transform 的别名（F-04）。
   matrix:Object.freeze(world.matrix.slice() as SceneMatrix6),
   chainInfo:info,
   ...(fields.length?{layout:{fields,local:[...o.transform as SceneMatrix6] as SceneMatrix6,parents:chain.slice(1).map(item=>[...item.transform as SceneMatrix6] as SceneMatrix6)}}:{}),
   ...(conversions?.size?{conversions,sampleKeys:new Set<string>()}:{}),
   ownPointId:ownPointID(o), navigateId, back, history, popup, dbl:dbl && Object.freeze(dbl),
   safeAncestors, parentUnsupported, actionUnsupported, staticFlag,
   dynamic:freezeCompiledPlan(dynamic),
   guard:fixedObjectList ? null : guardOf(o),
  }
  entries[order] = entry
  included.push(entry)
 }
 included.sort((a, b) => a.layer.index - b.layer.index || a.z - b.z || a.order - b.order)
 for (let slot = 0; slot < included.length; slot += 1) included[slot].slot = slot

 // 重复的图元 ID 无法被渲染器的按 ID 增量补丁寻址（每个变化 ID 只对应一个节点），
 // 因此只要某个变化图元与他人共享 ID，增量构建就回退为全量构建。这里每个编译结果
 // 只计算一次，使构建期增量仍是 O(changed)。
 const duplicateIds = new Set<string>()
 {
  const seenIds = new Set<string>()
  for (let slot = 0; slot < included.length; slot += 1) {
   const id = included[slot].id
   if (seenIds.has(id)) duplicateIds.add(id)
   else seenIds.add(id)
  }
 }

 // pointId -> 图元槽位。槽位按升序追加，因此 Set 的遍历顺序对增量构建是确定的。
 const pointToSlots = new Map<string, Set<number>>()
 let indexedSlot = -1, lastBoundSlot = -1, boundCount = 0
 const addIndexedPointID = (id: string): void => {
  let slots = pointToSlots.get(id)
  if (slots === undefined) { slots = new Set(); pointToSlots.set(id, slots) }
  slots.add(indexedSlot)
  if (lastBoundSlot !== indexedSlot) {
   lastBoundSlot = indexedSlot
   boundCount++
  }
 }
 for (let slot = 0; slot < included.length; slot += 1) {
  indexedSlot = slot
  const entry=included[slot]
  visitEntryPointIDs(entry, key=>{
   entry.sampleKeys?.add(key)
   addIndexedPointID(entry.conversions?.get(key)?.id??key)
  })
 }

 return {
  scene,
  canvas,
  width, height, background,
  layersRef:layers, layers:layerEntries, lookup,
  objectsRef:objects, objectsLength, fixedObjectList,
  truncated:objectsLength > SCENE_OBJECT_LIMIT,
  entries, includedEntries:included, includedCount:included.length,
  duplicateIds,
  pointToSlots, everySlotIndexed: boundCount === included.length,
  // 增量构建台账，由 buildSceneModel 维护；它派生自本场景，因此随编译结果一起失效。
  lastModel:null, lastDynamic:false, lastSamples:null, lastSlotIssues:null,
 }
}

// Used only on a private JSON response before publishing it to the runtime.
// These are exactly the containers whose identity the per-frame guard checks.
// No recursive walk of paths, images or other geometry. Mutable editors and
// merely shallow-frozen caller arrays never opt in. Capture the proof at
// compile time so locking an array later cannot bless a stale cached plan.
const fixedObjectLists = new WeakSet<readonly unknown[]>()
export function lockPublishedObjectList(scene: unknown): void {
 const objects=obj(scene).objects
 if(!Array.isArray(objects)||objects.length<5000||objects.length>SCENE_OBJECT_LIMIT||fixedObjectLists.has(objects))return
 for(const item of objects){
  if(!item||typeof item!=='object'||Array.isArray(item))return
 }
 for(const item of objects){
  if(Array.isArray(item.bindings))Object.freeze(item.bindings)
  if(Array.isArray(item.actions))Object.freeze(item.actions)
  if(item.style&&typeof item.style==='object')Object.freeze(item.style)
  Object.freeze(item)
 }
 Object.freeze(objects)
 fixedObjectLists.add(objects)
}

// 信任缓存前的廉价结构守卫。它能检测出会让缓存分析过期的编辑：不同的
// objects/layers 数组、被替换的对象、被替换的 transform/geometry/style 容器，以及
// 被替换或重排的 bindings/actions 元素。输入文档的“就地值修改”不会被检测（没有
// 每帧深比较）；compileScene() 快照了除实时 visible/style.opacity 重读之外的每个
// 被消费值，所以这类修改不会破坏编译快照——后续构建会保持编译时捕获的值。
export function compiledSceneIntact(compiled: CompiledScene, value: unknown): boolean {
 if (value === null || typeof value !== 'object' || Array.isArray(value) || value !== compiled.scene) return false
 const scene = value as SceneRecord
 const canvas = obj(scene.canvas)
 if (number(canvas.width) !== compiled.width || number(canvas.height) !== compiled.height || color(canvas.background, '#fff') !== compiled.background) return false
 const layers = Array.isArray(scene.layers) ? scene.layers : EMPTY
 if (layers !== compiled.layersRef || layers.length !== compiled.layers.length) return false
 for (let index = 0; index < layers.length; index += 1) {
  const cached = compiled.layers[index]
  const layer = obj(layers[index])
  if (layer !== cached.o || text(layer.id) !== cached.id || (layer.visible !== false) !== cached.visible) return false
 }
 const rawObjects = scene.objects
 if (rawObjects !== compiled.objectsRef) return false
 // compiled.objectsRef 只在 scene.objects 为数组时写入，因此这里必然为数组。
 if (!Array.isArray(rawObjects)) return false
 if (rawObjects.length !== compiled.objectsLength) return false
 if (compiled.fixedObjectList) return true
 const objects = rawObjects
 const entries = compiled.entries
 for (let index = 0; index < entries.length; index += 1) {
  const entry = entries[index]
  if (objects[index] !== entry.raw) return false
  const guard = entry.guard
  if (!guard) continue
  const object = entry.o
  if (object.transform !== guard.transform || object.geometry !== guard.geometry || object.style !== guard.style) return false
  const bindings = object.bindings
  if (bindings !== guard.bindings) return false
  if (guard.bindingCount !== 0) {
   const cachedBindings = guard.bindingElems
   if (cachedBindings === null) return false
   if (!Array.isArray(bindings) || bindings.length !== guard.bindingCount) return false
   for (let element = 0; element < guard.bindingCount; element += 1) if (bindings[element] !== cachedBindings[element]) return false
  }
  const actions = object.actions
  if (actions !== guard.actions) return false
  if (guard.actionCount !== 0) {
   const cachedActions = guard.actionElems
   if (cachedActions === null) return false
   if (!Array.isArray(actions) || actions.length !== guard.actionCount) return false
   for (let element = 0; element < guard.actionCount; element += 1) if (actions[element] !== cachedActions[element]) return false
  }
 }
 return true
}
