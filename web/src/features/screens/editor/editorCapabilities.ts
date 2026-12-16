import {isTuplePath} from '../../../shared/scene/model/legacyPolyline'
import { PRIMITIVE_SYMBOLS } from '../../../shared/scene/model/symbolRegistry'
// 场景编辑器能力模型：可显示 / 可选择 / 可编辑是三个独立层级。
// 可显示只要求结构、图层与变换合法，因此带绑定、动作、旋转父组或锁定图层的
// 对象仍会被绘制；可编辑取决于操作所需的坐标和锁定状态。
// 全部为纯函数：不依赖 Vue、DOM 或 Leafer，Node 测试可用与组件相同的规则。
import { rotationDegrees } from './editorOperations'
import { composeWorldMatrix, projectScenePoint, sceneLocalDelta, validMatrix } from '../../../shared/scene/model/sceneMatrix'
import type { SceneMatrix6 } from '../../../shared/scene/model/sceneMatrix'
import type { SceneRecord } from './editorSceneModel'

const isRecord = (value: unknown): value is SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value)
const obj = (value: unknown): SceneRecord => isRecord(value) ? value : {}
const finite = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value)
const bounded = (value: unknown): boolean => finite(value) && Math.abs(value) <= 1e7
const num = (value: unknown, fallback = 0): number => finite(value) && Math.abs(value) <= 1e5 ? value : fallback
const round = (v: number): number => { const r = Math.round(v * 1e6) / 1e6; return Object.is(r, -0) ? 0 : r }
const assetHash = /^[0-9a-f]{64}$/

export const DRAWABLE_TYPES: string[] = PRIMITIVE_SYMBOLS.map(symbol => symbol.kind)

// matrixOf 保持历史的有界 6 数值契约，但把校验委托给共享矩阵模块，
// 使编辑器与运行态接受同一份数据。
const matrixOf = (value: unknown): SceneMatrix6 | null => validMatrix(value) ? value : null

function validPoints(points: unknown): boolean {
  if (!Array.isArray(points) || points.length < 2 || points.length > 1000) return false
  return isTuplePath(points) || points.every(point => isRecord(point) && bounded(point.x) && bounded(point.y))
}
function validImageGeometry(geometry: SceneRecord): boolean {
  if (!assetHash.test(String(geometry.assetHash ?? ''))) return false
  const width = geometry.width, height = geometry.height
  return finite(width) && finite(height) && width > 0 && height > 0 && width <= 100000 && height <= 100000 && width * height <= 16000000
}

// 图层辅助函数。displayableLayer 忽略编辑器锁定，因此锁定的底图仍会渲染；
// editableLayer 是原有的写入目标规则。
export function displayableLayer(layer: unknown): boolean {
  const l = obj(layer)
  return typeof l.id === 'string' && !!l.id && l.visible !== false
}
export function editableLayer(layer: unknown): boolean {
  const l = obj(layer)
  return displayableLayer(l) && l.locked !== true
}

// Index topology separately from mutable style, geometry, and transform. Callers
// that own a reactive scene may cache this index until its topology changes.
interface SceneLookup {
  scene: unknown
  layers: Map<string, SceneRecord>
  objects: Map<string, SceneRecord>
  duplicateIds: boolean
  parents: Set<unknown>
  children: Map<string, SceneRecord[]>
  order: Map<SceneRecord, number>
  polylines: readonly SceneRecord[]
}
let activeLookup: SceneLookup | undefined
export function createEditorSceneLookup(scene: unknown, indexPolylines = false): SceneLookup | undefined {
  if (!isRecord(scene)) return undefined
  let duplicateIds = false
  const layers = new Map<string, SceneRecord>()
  const objects = new Map<string, SceneRecord>()
  const parents = new Set<unknown>()
  const children = new Map<string, SceneRecord[]>()
  const order = new Map<SceneRecord, number>()
  const polylines: SceneRecord[] = []
  for (const layer of Array.isArray(scene.layers) ? scene.layers as unknown[] : []) {
    if (isRecord(layer) && typeof layer.id === 'string' && !layers.has(layer.id)) layers.set(layer.id, layer)
  }
  for (const item of Array.isArray(scene.objects) ? scene.objects as unknown[] : []) {
    if (!isRecord(item)) continue
    order.set(item, order.size)
    if (indexPolylines && item.type === 'polyline') polylines.push(item)
    if (typeof item.id === 'string') {
      if (objects.has(item.id)) duplicateIds = true
      else objects.set(item.id, item)
    }
    parents.add(item.parentId)
    if (typeof item.parentId === 'string' && item.parentId) {
      const siblings = children.get(item.parentId)
      if (siblings) siblings.push(item)
      else children.set(item.parentId, [item])
    }
  }
  return { scene, layers, objects, duplicateIds, parents, children, order, polylines }
}

export function withEditorSceneLookup<T>(scene: unknown, read: () => T, cached?: SceneLookup): T {
  if (activeLookup?.scene === scene || !isRecord(scene)) return read()
  const previous = activeLookup
  activeLookup = cached?.scene === scene ? cached : createEditorSceneLookup(scene)
  try { return read() } finally { activeLookup = previous }
}

// Retrieve only requested objects, preserving the document's order. Malformed
// duplicate IDs keep the legacy scan semantics rather than silently collapsing.
export function editorObjectsByIds(scene: unknown, ids: Iterable<string>): SceneRecord[] {
  const lookup = activeLookup
  if (!lookup || lookup.scene !== scene || lookup.duplicateIds) {
    const wanted = new Set(ids)
    if (!wanted.size) return []
    const objects = obj(scene).objects
    return Array.isArray(objects) ? objects.filter(item => isRecord(item) && typeof item.id === 'string' && wanted.has(item.id)) as SceneRecord[] : []
  }
  // The single-object inspector passes an array. Do not allocate a Set,
  // an intermediate list or a sort callback for that common case.
  if (Array.isArray(ids) && ids.length === 1) {
    const item = lookup.objects.get(ids[0])
    return item ? [item] : []
  }
  const result: SceneRecord[] = []
  let previous = -1, ordered = true
  for (const id of new Set(ids)) {
    const item = lookup.objects.get(id)
    if (!item) continue
    if (ordered) {
      const position = lookup.order.get(item) ?? 0
      ordered = position >= previous
      previous = position
    }
    result.push(item)
  }
  // Box selection and Select All are commonly already in document order.
  // Unordered input still uses the document's index, never z-order.
  return ordered ? result : result.sort((a,b)=>(lookup.order.get(a) ?? 0)-(lookup.order.get(b) ?? 0))
}

// Called only within a lookup scope. Follow explicit child edges, then retain
// the same document ordering and ancestry validation as the previous scan.
// Malformed cycles and duplicate references cannot make the traversal loop.
function groupDescendants(scene: unknown, group: SceneRecord): SceneRecord[] {
  const lookup = activeLookup
  if (!lookup || lookup.scene !== scene || typeof group.id !== 'string') return []
  const queue = [...(lookup.children.get(group.id) ?? [])], seen = new Set<SceneRecord>([group]), result: SceneRecord[] = []
  for (let index = 0; index < queue.length; index++) {
    const item = queue[index]
    if (seen.has(item)) continue
    seen.add(item)
    const ancestry = parentChain(scene,item)
    if (!ancestry.ok || !ancestry.chain.some(parent => parent.id === group.id)) continue
    result.push(item)
    if (typeof item.id === 'string') for (const child of lookup.children.get(item.id) ?? []) queue.push(child)
  }
  return result.sort((a,b)=>(lookup.order.get(a) ?? 0)-(lookup.order.get(b) ?? 0))
}

export function objectLayer(scene: unknown, object: unknown): SceneRecord | null {
  const s = obj(scene), o = obj(object)
  if (!Array.isArray(s.layers) || typeof o.layerId !== 'string') return null
  if (activeLookup && activeLookup.scene === s) return activeLookup.layers.get(o.layerId) ?? null
  return (s.layers as unknown[]).find(layer => isRecord(layer) && layer.id === o.layerId) as SceneRecord | undefined || null
}

// parentChain 从直接父组向上遍历。ok=false 表示层级无法解析
// （父组缺失、变换非法或存在循环）。
export function parentChain(scene: unknown, object: unknown): { chain: SceneRecord[]; ok: boolean; reason: string } {
  const s = obj(scene), o = obj(object)
  const chain: SceneRecord[] = []
  if (!Array.isArray(s.objects)) return { chain, ok: false, reason: '图元列表无效' }
  let parentId: unknown = o.parentId
  const seen = new Set<string>([String(o.id ?? '')])
  while (typeof parentId === 'string' && parentId) {
    if (seen.has(parentId)) return { chain, ok: false, reason: '父组层级存在循环' }
    const parent = activeLookup && activeLookup.scene === s
      ? activeLookup.objects.get(parentId)
      : (s.objects as unknown[]).find(value => isRecord(value) && value.id === parentId)
    if (!isRecord(parent)) return { chain, ok: false, reason: '父组图元缺失' }
    if (!matrixOf(parent.transform)) return { chain, ok: false, reason: '父组变换无效' }
    if (!objectLayer(s, parent)) return { chain, ok: false, reason: '父组图层缺失' }
    chain.push(parent)
    seen.add(parentId)
    parentId = parent.parentId
  }
  return { chain, ok: true, reason: '' }
}

// 组合对象是组织结构容器：会出现在列表中且可选择，但从不作为图形绘制
// （其几何为空，子对象保留各自坐标）。
export function objectContainer(scene: unknown, object: unknown): boolean {
  if (!isRecord(object)) return false
  const o = object
  if (o.type !== 'group' || typeof o.id !== 'string' || !o.id) return false
  if (!matrixOf(o.transform)) return false
  if (!objectLayer(scene, o)) return false
  return parentChain(scene, o).ok
}

// 可显示：结构、类型、图层与变换合法到足以绘制。
// 绑定/动作/锁定/父组旋转/样式扩展都不会阻止绘制。
export function objectDisplayable(scene: unknown, object: unknown): boolean {
  if (!isRecord(object)) return false
  const o = object
  if (typeof o.id !== 'string' || !o.id) return false
  if (!DRAWABLE_TYPES.includes(String(o.type))) return false
  if (!isRecord(o.geometry) || !isRecord(o.style)) return false
  if (!matrixOf(o.transform)) return false
  const layer = objectLayer(scene, o)
  if (!layer || layer.visible === false) return false
  const parents = parentChain(scene, o)
  if (!parents.ok) return false
  for (const parent of parents.chain) {
    const parentLayer = objectLayer(scene, parent)
    if (!parentLayer || parentLayer.visible === false) return false
  }
  if (o.type === 'polyline' && !validPoints(o.geometry.points)) return false
  if (o.type === 'image' && !validImageGeometry(o.geometry)) return false
  return true
}

// 可选择：画布绘制出的任何对象都可点击、框选，并与图层/列表面板同步。
// 锁定对象仍可选择。
export function objectSelectable(scene: unknown, object: unknown): boolean {
  return objectDisplayable(scene, object) && objectLayer(scene,object)?.selectable!==false
}

// Imported MGP groups are source objects, not independent business objects
// represented by each internal shape. Canvas clicks select the outermost
// source group; the object list can still explicitly select a child.
export function mgpCanvasSelectionTarget(scene: unknown, object: unknown): SceneRecord | null {
  if (!isRecord(object)) return null
  const parents = parentChain(scene, object)
  if (!parents.ok) return null
  return [...parents.chain].reverse().find(parent => isMGPGroup(parent)) ?? object
}

function isMGPGroup(object: unknown): boolean {
  const o = obj(object), source = obj(obj(o.compat).source), attributes = obj(source.a)
  return o.type === 'group' && attributes['mgp.type'] === 33
}

// Group movement is all-or-nothing. Descendant positions may be translated
// only when every node is safe in the existing canvas coordinate system.
export function mgpGroupMoveMembers(scene: unknown, group: unknown): SceneRecord[] | null {
  if (!isRecord(group) || !isMGPGroup(group) || !objectContainer(scene, group)) return null
  const s = obj(scene)
  if (!Array.isArray(s.objects)) return null
  return withEditorSceneLookup(scene, () => {
    const members: SceneRecord[] = []
    for (const raw of groupDescendants(scene,group)) {
      if (raw.type === 'group') {
        if (!objectContainer(scene, raw) || raw.locked === true || !editableLayer(objectLayer(scene, raw)) || !matrixOf(raw.transform)?.every((value, i) => value === IDENTITY[i]) || (Array.isArray(raw.bindings) && raw.bindings.length > 0) || (Array.isArray(raw.actions) && raw.actions.length > 0)) return null
      } else {
        if (!objectEditable(scene, raw)) return null
        members.push(raw)
      }
    }
    if (group.locked === true || !editableLayer(objectLayer(scene, group)) || !matrixOf(group.transform)?.every((value, i) => value === IDENTITY[i]) || (Array.isArray(group.bindings) && group.bindings.length > 0) || (Array.isArray(group.actions) && group.actions.length > 0)) return null
    return members.length ? members : null
  })
}

// Author-created groups can be edited as atomic trees without flattening
// their descendants. World-coordinate changes for transformed parents are a
// separate operation; until then, refuse nonidentity or protected members.
export function editableGroupSubtree(scene: unknown, root:unknown):SceneRecord[]|null {
  if (!isRecord(root) || root.type !== 'group' || isMGPGroup(root)) return null
  return withEditorSceneLookup(scene,()=>{
    const lookup=activeLookup
    if(!lookup||lookup.scene!==scene||lookup.duplicateIds)return null
    const stack=[root], result:SceneRecord[]=[], seen=new Set<string>()
    for(let index=0;index<stack.length;index++){
      const item=stack[index]
      if(typeof item.id!=='string'||!item.id||item.layerId!==root.layerId||seen.has(item.id)||lookup.objects.get(item.id)!==item)return null
      seen.add(item.id)
      const children=lookup.children.get(item.id)??[]
      if(item.type==='group'){
        const parents=parentChain(scene,item)
        if(!objectContainer(scene,item)||isMGPGroup(item)||!parents.ok||!canUseCanvasCoordinates(scene,parents.chain)||
          item.locked===true||!editableLayer(objectLayer(scene,item))||!matrixOf(item.transform)?.every((n,i)=>n===IDENTITY[i])||
          ['actions','bindings'].some(key=>item[key]!=null&&(!Array.isArray(item[key])||(item[key] as unknown[]).length>0)))return null
      }else if(children.length||!objectEditable(scene,item))return null
      result.push(item)
      for(const child of children)stack.push(child)
    }
    return result.length>1?result.sort((a,b)=>(lookup.order.get(a)??0)-(lookup.order.get(b)??0)):null
  })
}

// Deletion is an atomic structural operation. Include a supported source
// group's complete imported subtree, and reject the entire selection if any
// selected object cannot safely be removed. Never orphan a child object.
export function deletableSelectionIDs(scene: unknown, ids: string[]): string[] | null {
  const s = obj(scene)
  if (!Array.isArray(s.objects) || !Array.isArray(ids) || ids.length === 0) return null
  return withEditorSceneLookup(scene, () => {
    const lookup = activeLookup
    if (!lookup || lookup.scene !== scene) return null
    const result = new Set<string>()
    for (const id of new Set(ids)) {
      const object = lookup.objects.get(id)
      if (!object) return null
      if (object.type === 'group') {
        const subtree=isMGPGroup(object)
          ?(mgpGroupMoveMembers(scene,object)?[object,...groupDescendants(scene,object)]:null)
          :editableGroupSubtree(scene,object)
        if(!subtree)return null
        for (const child of subtree) {
          if (typeof child.id !== 'string' || !child.id || lookup.objects.get(child.id) !== child) return null
          result.add(child.id)
        }
      } else {
        if (!objectEditable(scene,object) || hasChildren(scene,id)) return null
        result.add(id)
      }
    }
    return result.size ? [...result] : null
  })
}

// Use an evidenced source rectangle only while every imported descendant is
// unchanged except for one common translation. Individual edits fall back to
// the live rendered bounds instead of leaving a stale selection rectangle.
function originalGroupBounds(scene: unknown, group: SceneRecord, descendants: SceneRecord[]): { x: number; y: number; width: number; height: number; rotation: number } | null {
  const symbol = obj(obj(group.compat).mgpSymbol), bounds = obj(symbol.sourceBounds), baseline = symbol.boundsBaseline
  if (group.visible === false || !displayableLayer(objectLayer(scene, group)) || parentChain(scene,group).chain.some(parent => parent.visible === false || !displayableLayer(objectLayer(scene,parent)))) return null
  if (!Array.isArray(baseline) || baseline.length !== descendants.length + 1) return null
  if (![bounds.x,bounds.y,bounds.width,bounds.height].every(bounded) || Number(bounds.width) <= 0 || Number(bounds.height) <= 0) return null
  const matrix = objectWorldMatrix(scene, group)
  if (!matrix?.every((value, index) => value === IDENTITY[index])) return null
  const current = new Map([group,...descendants].map(item => [item.id,item]))
  const seen = new Set<unknown>()
  let dx: number | undefined, dy: number | undefined
  for (const raw of baseline as unknown[]) {
    if (!isRecord(raw) || seen.has(raw.id)) return null
    seen.add(raw.id)
    const item = current.get(raw.id)
    if (!item) return null
    for (const field of ['id','type','parentId','layerId','geometry','style','visible']) {
      if (JSON.stringify(item[field] ?? null) !== JSON.stringify(raw[field] ?? null)) return null
    }
    const before = matrixOf(raw.transform), after = matrixOf(item.transform)
    if (!before || !after || before.slice(0,4).some((value,index) => value !== after[index])) return null
    const shiftX = after[4]-before[4], shiftY = after[5]-before[5]
    if (item.type === 'group') { if (shiftX !== 0 || shiftY !== 0) return null; continue }
    if (dx === undefined) { dx = shiftX; dy = shiftY }
    else if (Math.abs(shiftX-dx) > 0.0001 || Math.abs(shiftY-dy!) > 0.0001) return null
  }
  if (dx === undefined || dy === undefined) return null
  return { x: Number(bounds.x)+dx, y: Number(bounds.y)+dy, width: Number(bounds.width), height: Number(bounds.height), rotation: 0 }
}

// If source bounds are unavailable or no longer match the imported structure,
// calculate an axis-aligned box from the currently rendered descendants.
export function mgpGroupDisplayBox(scene: unknown, group: unknown): { x: number; y: number; width: number; height: number; rotation: number } | null {
  if (!isRecord(group) || !isMGPGroup(group) || !objectContainer(scene, group)) return null
  const s = obj(scene)
  if (!Array.isArray(s.objects)) return null
  return withEditorSceneLookup(scene, () => {
    const descendants: SceneRecord[] = []
    let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity
    for (const raw of groupDescendants(scene,group)) {
      const ancestry = parentChain(scene, raw)
      descendants.push(raw)
      if (raw.visible === false || !objectDisplayable(scene, raw) || ancestry.chain.some(parent => parent.visible === false)) continue
      const box = objectDisplayBox(scene, raw)
      if (!box) continue
      const angle = box.rotation * Math.PI / 180, c = Math.abs(Math.cos(angle)), si = Math.abs(Math.sin(angle))
      const w = box.width * c + box.height * si, h = box.width * si + box.height * c
      const cx = box.x + box.width / 2, cy = box.y + box.height / 2
      minX = Math.min(minX, cx - w / 2); minY = Math.min(minY, cy - h / 2)
      maxX = Math.max(maxX, cx + w / 2); maxY = Math.max(maxY, cy + h / 2)
    }
    const source = originalGroupBounds(scene, group, descendants)
    if (source) return source
    return Number.isFinite(minX) ? { x: minX, y: minY, width: maxX - minX, height: maxY - minY, rotation: 0 } : null
  })
}

export function objectInspectable(scene: unknown, object: unknown): boolean {
  return objectDisplayable(scene, object) || objectContainer(scene, object)
}

// 父链顺序很关键：parentChain 返回直接父组在前，因此共享组合器按该顺序
// 左乘祖先（root * ... * parent * local）。运行态场景模型使用同一辅助函数。
export function objectWorldMatrix(scene: unknown, object: unknown): SceneMatrix6 | null {
  if (!isRecord(object)) return null
  const local = matrixOf(object.transform)
  if (!local) return null
  const parents = parentChain(scene, object)
  if (!parents.ok) return null
  return composeWorldMatrix(local, parents.chain.map(parent => parent.transform))
}

// objectDisplayBox 镜像绘制循环，使选中轮廓绝不会与渲染图形错位，
// 包括旋转父组中的子对象。
export function objectDisplayBox(scene: unknown, object: unknown): { x: number; y: number; width: number; height: number; rotation: number } | null {
  if (!objectDisplayable(scene, object)) return null
  const o = obj(object), geometry = obj(o.geometry), matrix = objectWorldMatrix(scene, o)
  if (!matrix) return null
  // HT stores point coordinates in the polyline's frame, whose origin is
  // frequently the entire drawing origin rather than the path's upper left.
  // Use the actual transformed points, not the nominal width/height rectangle.
  if (o.type === 'polyline' && Array.isArray(geometry.points)) {
    let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity
    const projected={x:0,y:0}
    for (const point of geometry.points as Array<{x:number;y:number}|[number,number]>) {
      const {x,y}=Array.isArray(point)
        ? projectScenePoint(matrix,point[0],point[1],projected)
        : projectScenePoint(matrix,point.x,point.y,projected)
      minX = Math.min(minX, x); minY = Math.min(minY, y)
      maxX = Math.max(maxX, x); maxY = Math.max(maxY, y)
    }
    return { x: round(minX), y: round(minY), width: round(Math.max(1, maxX - minX)), height: round(Math.max(1, maxY - minY)), rotation: 0 }
  }
  const isImage = o.type === 'image'
  const width = Math.max(1, num(geometry.width, isImage ? 0 : 120))
  const height = Math.max(1, num(geometry.height, isImage ? 0 : 60))
  if (isImage && (num(geometry.width) <= 0 || num(geometry.height) <= 0)) return null
  const angle = rotationDegrees(matrix)
  if (angle !== null) {
    const [a, b, c, d, e, f] = matrix
    const centerX = e + a * width / 2 + c * height / 2
    const centerY = f + b * width / 2 + d * height / 2
    if (!finite(centerX) || !finite(centerY)) return null
    return { x: round(centerX - width / 2), y: round(centerY - height / 2), width, height, rotation: angle }
  }
  // 旋转叠加正的（可能非均匀）缩放仍是旋转矩形：两列保持垂直且方向不变，
  // 因此包围框保留真实旋转角与缩放后尺寸。
  const oriented = orientedScale(matrix)
  if (oriented) {
    const [a, b, c, d, e, f] = matrix
    const displayWidth = oriented.scaleX * width, displayHeight = oriented.scaleY * height
    const centerX = e + a * width / 2 + c * height / 2
    const centerY = f + b * width / 2 + d * height / 2
    if (![centerX, centerY, displayWidth, displayHeight].every(finite) || displayWidth <= 0 || displayHeight <= 0) return null
    return { x: round(centerX - displayWidth / 2), y: round(centerY - displayHeight / 2), width: round(displayWidth), height: round(displayHeight), rotation: oriented.angle }
  }
  // 镜像或剪切变换无法表示为旋转，唯一诚实的包围框是四个变换后角点的轴对齐边界。
  // 若把 matrix[4]/matrix[5] 当左上角，镜像对象的轮廓与命中测试会整体偏移一个尺寸。
  let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity
  for (const [localX, localY] of [[0, 0], [width, 0], [0, height], [width, height]]) {
    const {x,y}=projectScenePoint(matrix,localX,localY)
    if (!finite(x) || !finite(y)) return null
    if (x < minX) minX = x
    if (y < minY) minY = y
    if (x > maxX) maxX = x
    if (y > maxY) maxY = y
  }
  const displayWidth = maxX - minX, displayHeight = maxY - minY
  if (![displayWidth, displayHeight].every(finite) || displayWidth <= 0 || displayHeight <= 0) return null
  return { x: round(minX), y: round(minY), width: round(displayWidth), height: round(displayHeight), rotation: 0 }
}

// orientedScale 识别“旋转 × 正缩放”（无剪切、无镜像）。上面的纯单位旋转
// 分支先行处理以保持既有几何；这里覆盖列仍垂直且行列式为正的缩放变换
// （镜像/负均匀缩放等价于 180 度旋转）。
function orientedScale(matrix: SceneMatrix6): { scaleX: number; scaleY: number; angle: number } | null {
  const [a, b, c, d] = matrix
  const scaleX = Math.hypot(a, b), scaleY = Math.hypot(c, d)
  if (!finite(scaleX) || !finite(scaleY) || scaleX <= 0 || scaleY <= 0) return null
  if (!(a * d - b * c > 0)) return null
  if (Math.abs(a * c + b * d) > 1e-9 * scaleX * scaleY) return null
  let degrees = Math.atan2(b, a) * 180 / Math.PI
  if (degrees < 0) degrees += 360
  if (degrees >= 360) degrees -= 360
  return { scaleX, scaleY, angle: round(degrees) }
}

export function sceneSelectionBoxes(scene: unknown, ids: string[]): { id: string; x: number; y: number; width: number; height: number; rotation: number }[] {
  return withEditorSceneLookup(scene, () => {
    const s = obj(scene)
    if (!Array.isArray(s.objects) || !Array.isArray(ids) || ids.length === 0) return []
    const wanted = ids.filter(id => typeof id === 'string' && id)
    const boxes: { id: string; x: number; y: number; width: number; height: number; rotation: number }[] = []
    for (const value of editorObjectsByIds(scene,wanted)) {
      const box = objectDisplayBox(s, value) ?? mgpGroupDisplayBox(s, value)
      if (box) boxes.push({ id: String(value.id), ...box })
    }
    return boxes
  })
}

// 对象为何无法绘制。'' 表示可显示或为合法组合容器。
// 隐藏图层/对象是有意为之，不算占位。
export function objectDisplayIssue(scene: unknown, object: unknown): string {
  if (!isRecord(object)) return '图元数据无效'
  const o = object
  if (typeof o.id !== 'string' || !o.id) return '图元缺少有效 ID'
  if (objectContainer(scene, o)) return ''
  if (!DRAWABLE_TYPES.includes(String(o.type))) return '类型「' + String(o.type || '未知') + '」暂不支持可视绘制'
  if (!isRecord(o.geometry) || !isRecord(o.style)) return '几何或样式结构无效'
  if (!matrixOf(o.transform)) return '变换矩阵无效'
  const layer = objectLayer(scene, o)
  if (!layer) return '所在图层不存在'
  if (layer.visible === false) return '所在图层已隐藏'
  const parents = parentChain(scene, o)
  if (!parents.ok) return parents.reason || '父组层级无效'
  for (const parent of parents.chain) {
    const parentLayer = objectLayer(scene, parent)
    if (!parentLayer) return '父组图层缺失'
    if (parentLayer.visible === false) return '父组图层已隐藏'
  }
  if (o.type === 'polyline' && !validPoints(o.geometry.points)) return '折线点数据无效'
  if (o.type === 'image' && !validImageGeometry(o.geometry)) return '图片资源引用无效'
  return ''
}

function hasChildren(scene: unknown, id: unknown): boolean {
  const s = obj(scene)
  if (activeLookup && activeLookup.scene === s) return activeLookup.parents.has(id)
  return Array.isArray(s.objects) && (s.objects as unknown[]).some(value => isRecord(value) && value.parentId === id)
}

// MGP/HT groups are organizational: Import stores their transforms as identity,
// and may serialize a missing parent as null. Traversing the full chain allows
// nested imported objects without treating translated/rotated ancestors as local
// canvas coordinates. Existing world-space drag/resize operations need identity.
const IDENTITY = [1, 0, 0, 1, 0, 0]
function canUseCanvasCoordinates(scene: unknown, chain: SceneRecord[]): boolean {
  return chain.every(parent => parent.type === 'group'
    && parent.locked !== true
    && editableLayer(objectLayer(scene, parent))
    && matrixOf(parent.transform)?.every((value, i) => value === IDENTITY[i]))
}

// Read-only reasons only describe restrictions that stop a safe edit. Fonts,
// dash patterns, text alignment, opacity and extra style properties do not:
// the editor patches one property and preserves the untouched source metadata.
export function objectReadonlyReasons(scene: unknown, object: unknown): string[] {
  if (!objectInspectable(scene, object) || !isRecord(object)) return []
  const o = object, reasons: string[] = []
  if (o.type === 'group') return ['父组']
  if (o.type === 'polyline' && isTuplePath(obj(o.geometry).points)) reasons.push('旧版折线坐标')
  if (Array.isArray(o.bindings) && o.bindings.length) reasons.push('绑定')
  if (Array.isArray(o.actions) && o.actions.length) reasons.push('动作')
  if (!canUseCanvasCoordinates(scene, parentChain(scene, o).chain) || hasChildren(scene, o.id)) reasons.push('父组')
  if (o.locked === true) reasons.push('锁定')
  if (!editableLayer(objectLayer(scene, o))) reasons.push('锁定图层')
  if (rotationDegrees(o.transform) === null) reasons.push('变换')
  return reasons
}

// Bindings/actions constrain structural operations, not a targeted edit of a
// leaf's base geometry or style. Runtime overrides are left untouched.
export function objectPropertiesEditable(scene: unknown, object: unknown): boolean {
  if (!objectDisplayable(scene, object)) return false
  return objectReadonlyReasons(scene, object).every(reason => reason === '绑定' || reason === '动作')
}

export function objectReadonly(scene: unknown, object: unknown): boolean {
  return objectReadonlyReasons(scene, object).length > 0
}

// 只有可安全使用当前画布坐标的图元才开放属性和拖拽/缩放/旋转手柄。
export function objectEditable(scene: unknown, object: unknown): boolean {
  if (!objectDisplayable(scene, object)) return false
  return objectReadonlyReasons(scene, object).length === 0
}

// A world-space translation only changes the local translation column.
// It can safely support invertible transformed parents without enabling other
// operations (scale handles, direct pipe edits) that still assume identity.
export function planWorldObjectTranslation(scene:unknown,object:unknown,dx:number,dy:number):SceneMatrix6|null {
  if(!isRecord(object)||!objectDisplayable(scene,object)||hasChildren(scene,object.id)||
    (object.type==='polyline'&&isTuplePath(obj(object.geometry).points))||
    object.locked===true||object.visible===false||!editableLayer(objectLayer(scene,object))||
    ['actions','bindings'].some(key=>object[key]!=null&&(!Array.isArray(object[key])||(object[key] as unknown[]).length>0)))return null
  const matrix=matrixOf(object.transform)
  if(!matrix||rotationDegrees(matrix)===null)return null
  const parents=parentChain(scene,object)
  if(!parents.ok||parents.chain.some(parent=>parent.type!=='group'||parent.visible===false||parent.locked===true||
    (parent.visible!==undefined&&typeof parent.visible!=='boolean')||!editableLayer(objectLayer(scene,parent))||
    ['actions','bindings'].some(key=>parent[key]!=null&&(!Array.isArray(parent[key])||(parent[key] as unknown[]).length>0))))return null
  const parentWorld=composeWorldMatrix(IDENTITY,parents.chain.map(parent=>parent.transform))
  if(!parentWorld)return null
  const delta=sceneLocalDelta(parentWorld,dx,dy)
  if(!delta)return null
  const next:SceneMatrix6=[matrix[0],matrix[1],matrix[2],matrix[3],matrix[4]+delta.x,matrix[5]+delta.y]
  return composeWorldMatrix(next,[parentWorld])?next:null
}

// 无法绘制对象的占位标记，而不是静默跳过。
// 锚点尽量来自已保存的变换。
export function scenePlaceholders(scene: unknown): { id: string; x: number; y: number; reason: string }[] {
  return withEditorSceneLookup(scene, () => {
    const s = obj(scene)
    if (!Array.isArray(s.objects)) return []
    const canvas = obj(s.canvas), canvasWidth = num(canvas.width), canvasHeight = num(canvas.height)
    const rows: { id: string; x: number; y: number; reason: string }[] = []
    for (const value of s.objects as unknown[]) {
      if (!isRecord(value)) continue
      if (value.visible === false) continue
      const issue = objectDisplayIssue(s, value)
      if (!issue) continue
      const layer = objectLayer(s, value)
      if (layer && layer.visible === false) continue
      const parents = parentChain(s, value)
      if (parents.ok && parents.chain.some(parent => { const parentLayer = objectLayer(s, parent); return !parentLayer || parentLayer.visible === false })) continue
      const transform = Array.isArray(value.transform) ? value.transform as unknown[] : []
      let x = num(transform[4], 8), y = num(transform[5], 8)
      if (canvasWidth > 0 && canvasHeight > 0) {
        x = Math.max(0, Math.min(canvasWidth - 18, x))
        y = Math.max(0, Math.min(canvasHeight - 18, y))
      }
      rows.push({ id: String(value.id || ''), x: round(x), y: round(y), reason: issue })
    }
    return rows
  })
}

export function sceneCapabilitySummary(scene: unknown): { total: number; displayable: number; selectable: number; editable: number; readonly: number; dynamic: number; containers: number; placeholders: number } {
  return withEditorSceneLookup(scene, () => {
    const s = obj(scene)
    const objects = Array.isArray(s.objects) ? (s.objects as unknown[]).filter(isRecord) : []
    let displayable = 0, selectable = 0, editable = 0, readonly = 0, dynamic = 0, containers = 0
    for (const object of objects) {
      if (objectContainer(s, object)) { containers++; if (objectReadonly(s, object)) readonly++; continue }
      if (!objectDisplayable(s, object)) continue
      displayable++
      if (objectSelectable(s, object)) selectable++
      if (objectEditable(s, object)) editable++
      else if (objectReadonly(s, object)) readonly++
      if ((Array.isArray(object.bindings) && object.bindings.length) || (Array.isArray(object.actions) && object.actions.length)) dynamic++
    }
    return { total: objects.length, displayable, selectable, editable, readonly, dynamic, containers, placeholders: scenePlaceholders(s).length }
  })
}

// ---------- MGP 导入能力文案（GET /settings 的 data.mgp） ----------
// 引擎为内置纯 Go 转换器；旧 Docker/Python 回退已移除（等价验收见
// docs/mgp-go-conversion.md），残留 docker 配置会明确报错。
// 能力/字体事实来自服务端诊断，尚未加载时回退到明确标注的默认文案。
export interface MgpImportNote {
  loaded: boolean
  engine: string
  engineLabel: string
  isolation: string
  isolationLabel: string
  converterVersion: string
  engineLine: string
  dockerNote: string
  capabilityLine: string
  fontLine: string
  summary: string
  imageRequired: boolean
}

export function mgpImportNote(mgp: unknown): MgpImportNote {
  const data = obj(mgp)
  const engine = typeof data.engine === 'string' ? data.engine.toLowerCase() : ''
  const isolation = typeof data.isolation === 'string' ? data.isolation : ''
  const converterVersion = typeof data.converterVersion === 'string' ? data.converterVersion : ''
  const loaded = ['go', 'invalid'].includes(engine) || !!converterVersion
  const engineLabel = engine === 'go' ? '内置 Go 引擎' : engine === 'docker' ? 'Docker 引擎（已移除）' : engine === 'invalid' ? '引擎配置无效' : '未加载（按默认 Go 引擎说明）'
  const isolationLabel = isolation === 'worker' ? '受限子进程 worker' : isolation === 'inproc' ? '进程内执行 inproc' : isolation === 'invalid' ? '隔离配置无效' : '未加载'
  let engineLine: string
  if (!loaded) engineLine = 'MGP 由服务端内置 Go 引擎转换，无需安装 Docker 或 Python（能力诊断未加载，按默认 Go 引擎提示）。'
  else if (engine === 'go') engineLine = 'MGP 由服务端内置 Go 引擎转换，无需安装 Docker 或 Python。'
  else if (engine === 'docker') engineLine = 'Docker 转换引擎已移除，请清除 MINISCADA_MGP_ENGINE=docker 配置。'
  else engineLine = '服务端 MGP 引擎配置无效：' + (typeof data.engineError === 'string' && data.engineError ? data.engineError : '请检查 MINISCADA_MGP_ENGINE（仅支持 go）') + '。'
  const dockerNote = engine === 'docker'
    ? 'Docker/Python 转换回退已移除：请改用 Go 引擎（MINISCADA_MGP_ENGINE=go 或留空），或按 docs/mgp-go-conversion.md 核对迁移。'
    : ''
  let capabilityLine: string
  if (loaded) {
    const issues = Array.isArray(data.issues) ? (data.issues as unknown[]).filter(item => typeof item === 'string' && item).slice(0, 2) : []
    capabilityLine = '转换版本 ' + (converterVersion || '—') + ' · 引擎 ' + engineLabel + ' · 隔离 ' + isolationLabel + (issues.length ? ' · 能力诊断问题：' + issues.join('；') : '')
  } else capabilityLine = '转换版本 / 隔离方式：服务端能力诊断未加载，使用默认 Go 引擎与受限子进程说明。'
  let fontLine: string
  const embedded = obj(data.embeddedFont)
  const fonts = Array.isArray(data.fonts) ? (data.fonts as unknown[]).filter(isRecord) : []
  if (!loaded) fontLine = '字体能力：服务端能力诊断未加载，按运行环境系统字体与随包字体处理。'
  else if (embedded.available === true) fontLine = '随包中文字体可用' + (typeof embedded.license === 'string' && embedded.license ? '（' + embedded.license + '）' : '') + '；' + (fonts.length ? fonts.length + ' 项字体能力来自服务端诊断' : '字体明细未报告') + '。'
  else fontLine = '当前构建未包含内嵌中文字体；非 Windows 环境可能缺少中文字形，请在服务端能力诊断中核对字体。'
  const summary = engineLine + ' 支持 HT JSON、ZIP 与 MGP；MGP 经服务端转换后仅生成草稿并须人工复核。支持部分简单内嵌 PNG/JPEG，复杂图片和未识别图元显示为占位；视觉和动态行为需人工复核。'
  return { loaded, engine, engineLabel, isolation, isolationLabel, converterVersion, engineLine, dockerNote, capabilityLine, fontLine, summary, imageRequired: false }
}
