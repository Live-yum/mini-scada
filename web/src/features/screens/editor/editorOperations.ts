import { scaleGeometry } from './editorPlacement'
// 编辑器基础对象操作的纯函数集合。不触碰 Vue 状态、DOM 或 Leafer，
// 因此无需浏览器全局对象即可测试。
import type { SceneRecord } from './editorSceneModel'

const num = (value: unknown): number => typeof value === "number" && Number.isFinite(value) && Math.abs(value) <= 100000 ? value : 0

// cloneObjectForDuplicate 返回深拷贝并把副本插到源对象之后。
// 副本 ID 由调用方提供；有界偏移让副本保持可见。
export function cloneObjectForDuplicate(objects: unknown[], id: string, newId: string, offset = 12): { objects: SceneRecord[]; object: SceneRecord } | null {
  if (!Array.isArray(objects) || typeof id !== "string" || typeof newId !== "string" || !newId) return null
  if (objects.some(o => o && (o as SceneRecord).id === newId)) return null
  const index = objects.findIndex(o => o && typeof o === "object" && (o as SceneRecord).id === id)
  if (index < 0) return null
  let clone: unknown
  try { clone = JSON.parse(JSON.stringify(objects[index])) } catch { return null }
  if (!clone || typeof clone !== "object" || Array.isArray(clone)) return null
  const copy = clone as SceneRecord
  copy.id = newId
  const transform = copy.transform
  if (Array.isArray(transform) && transform.length === 6 && transform.every(value => typeof value === "number" && Number.isFinite(value))) {
    transform[4] = num(transform[4] + offset)
    transform[5] = num(transform[5] + offset)
  }
  return { objects: [...objects.slice(0, index + 1), copy, ...objects.slice(index + 1)] as SceneRecord[], object: copy }
}

// reorderObjectZ 在所属图层内调整图元绘制顺序。同层 z 值统一重排为 0..n-1，
// 保证并列顺序确定；其他图层不受影响。
export function reorderObjectZ(objects: unknown[], id: string, delta: number): { objects: SceneRecord[]; changed: boolean } {
  if (!Array.isArray(objects) || typeof id !== "string" || !Number.isFinite(delta) || delta === 0) return { objects: objects as SceneRecord[], changed: false }
  const index = objects.findIndex(o => o && typeof o === "object" && (o as SceneRecord).id === id)
  if (index < 0) return { objects: objects as SceneRecord[], changed: false }
  const layer = (objects[index] as SceneRecord).layerId
  const siblings = objects.map((object, position) => ({ object, position })).filter(entry => entry.object && typeof entry.object === "object" && (entry.object as SceneRecord).layerId === layer)
  siblings.sort((a, b) => num((a.object as SceneRecord).z) - num((b.object as SceneRecord).z) || a.position - b.position)
  const position = siblings.findIndex(entry => (entry.object as SceneRecord).id === id)
  const target = Math.max(0, Math.min(siblings.length - 1, position + Math.trunc(delta)))
  if (target === position) return { objects: objects as SceneRecord[], changed: false }
  const ordered = siblings.map(entry => entry.object as SceneRecord)
  const [moved] = ordered.splice(position, 1)
  ordered.splice(target, 0, moved)
  const zByID = new Map<unknown, number>(ordered.map((object, order) => [object.id, order]))
  const next = objects.map(object => (object && typeof object === "object" && zByID.has((object as SceneRecord).id) ? { ...(object as SceneRecord), z: zByID.get((object as SceneRecord).id) } : object))
  return { objects: next as SceneRecord[], changed: true }
}


// instantiateClipboard 由内部剪贴板快照创建新对象。
// 它绝不信任快照：非法 JSON、非对象或缺少 id 都直接失败。
const alignXPositions = new Set(["left", "center", "right"])
const alignYPositions = new Set(["top", "middle", "bottom"])

export function instantiateClipboard(snapshot: unknown, newId: string, offset = 12): SceneRecord | null {
  if (typeof snapshot !== "string" || !snapshot || typeof newId !== "string" || !newId) return null
  let clone: unknown
  try { clone = JSON.parse(snapshot) } catch { return null }
  if (!clone || typeof clone !== "object" || Array.isArray(clone)) return null
  const copy = clone as SceneRecord
  copy.id = newId
  const transform = copy.transform
  if (Array.isArray(transform) && transform.length === 6 && transform.every(value => typeof value === "number" && Number.isFinite(value))) {
    transform[4] = num(transform[4] + offset)
    transform[5] = num(transform[5] + offset)
  }
  return copy
}

// alignObjectToCanvas 把轴对齐对象定位到画布内的指定位置。
// 旋转或缩放对象会被拒绝，而不是被静默重定位。
export function alignObjectToCanvas(object: unknown, canvasWidth: number, canvasHeight: number, axis: "x" | "y", position: string): SceneRecord | null {
  if (!object || typeof object !== "object" || Array.isArray(object)) return null
  if (typeof canvasWidth !== "number" || typeof canvasHeight !== "number" || !Number.isFinite(canvasWidth) || !Number.isFinite(canvasHeight) || canvasWidth <= 0 || canvasHeight <= 0) return null
  if (axis !== "x" && axis !== "y") return null
  if (axis === "x" ? !alignXPositions.has(position) : !alignYPositions.has(position)) return null
  const source = object as SceneRecord
  const transform = source.transform
  if (!Array.isArray(transform) || transform.length !== 6 || !transform.every(value => typeof value === "number" && Number.isFinite(value))) return null
  if (transform[0] !== 1 || transform[1] !== 0 || transform[2] !== 0 || transform[3] !== 1) return null
  const rawGeometry = source.geometry
  const geometry = rawGeometry && typeof rawGeometry === "object" && !Array.isArray(rawGeometry) ? rawGeometry as SceneRecord : null
  if (!geometry) return null
  const size = axis === "x" ? geometry.width : geometry.height
  const limit = axis === "x" ? canvasWidth : canvasHeight
  if (typeof size !== "number" || !Number.isFinite(size) || size < 0 || size > limit) return null
  let value: number
  if (axis === "x") value = position === "left" ? 0 : position === "center" ? (limit - size) / 2 : limit - size
  else value = position === "top" ? 0 : position === "middle" ? (limit - size) / 2 : limit - size
  const next = [...transform]
  next[axis === "x" ? 4 : 5] = Math.round(value * 100) / 100
  return { ...source, transform: next }
}


// 图层标记是场景 JSON 中保留的编辑器元数据：服务端校验图层 id 但保留未知字段，
// 因此 visible/locked 可原样往返。
export function setLayerFlag(scene: unknown, layerId: string, flag: "visible" | "locked", value: boolean): { scene: SceneRecord; changed: boolean } | null {
  if (!scene || typeof scene !== "object" || !Array.isArray((scene as SceneRecord).layers) || typeof layerId !== "string" || (flag !== "visible" && flag !== "locked")) return null
  const source = scene as SceneRecord
  const layersIn = source.layers as unknown[]
  const index = layersIn.findIndex(layer => layer && typeof layer === "object" && (layer as SceneRecord).id === layerId)
  if (index < 0) return null
  const layer = layersIn[index] as SceneRecord
  const next: SceneRecord = { ...layer }
  const desired = flag === "visible" ? value !== false : value === true
  next[flag] = desired
  const current = flag === "visible" ? layer.visible !== false : layer.locked === true
  const changed = current !== desired
  const layers = layersIn.map((item, position) => (position === index ? next : item))
  return { scene: { ...source, layers }, changed }
}

// moveLayerOrder 改变渲染顺序，因为绘制按图层索引排序。
export function moveLayerOrder(layers: unknown[], layerId: string, delta: number): { layers: SceneRecord[]; changed: boolean } {
  if (!Array.isArray(layers) || typeof layerId !== "string" || !Number.isFinite(delta) || delta === 0) return { layers: layers as SceneRecord[], changed: false }
  const index = layers.findIndex(layer => layer && typeof layer === "object" && (layer as SceneRecord).id === layerId)
  if (index < 0) return { layers: layers as SceneRecord[], changed: false }
  const target = Math.max(0, Math.min(layers.length - 1, index + Math.trunc(delta)))
  if (target === index) return { layers: layers as SceneRecord[], changed: false }
  const next = [...layers]
  const [moved] = next.splice(index, 1)
  next.splice(target, 0, moved)
  return { layers: next as SceneRecord[], changed: true }
}


// 选择辅助函数保证编辑器多选行为确定：加选点击切换单个 id，普通点击替换选择，
// 未知 id 被忽略。
export function toggleSelection(ids: unknown, id: string, additive: boolean): { ids: string[]; added: boolean } {
  const current: string[] = Array.isArray(ids) ? [...new Set(ids.filter(value => typeof value === "string" && value))] : []
  if (typeof id !== "string" || !id) return { ids: current, added: false }
  if (!additive) return { ids: [id], added: !current.includes(id) }
  const index = current.indexOf(id)
  if (index >= 0) {
    current.splice(index, 1)
    return { ids: current, added: false }
  }
  current.push(id)
  return { ids: current, added: true }
}

// instantiateClipboardList 粘贴多对象剪贴板：为每个副本分配新 id 并偏移位置。
// 快照非法时整体失败。
export function instantiateClipboardList(snapshot: unknown, newIds: string[], offset = 12): SceneRecord[] | null {
  if (typeof snapshot !== "string" || !snapshot || !Array.isArray(newIds) || newIds.length === 0) return null
  let items: unknown
  try { items = JSON.parse(snapshot) } catch { return null }
  if (!Array.isArray(items) || items.length !== newIds.length || items.length > 100) return null
  const clones: SceneRecord[] = []
  for (let index = 0; index < items.length; index++) {
    const item = items[index]
    if (!item || typeof item !== "object" || Array.isArray(item)) return null
    const newId = newIds[index]
    if (typeof newId !== "string" || !newId || clones.some(clone => clone.id === newId)) return null
    const clone = JSON.parse(JSON.stringify(item)) as SceneRecord
    clone.id = newId
    const transform = clone.transform
    if (Array.isArray(transform) && transform.length === 6 && transform.every(value => typeof value === "number" && Number.isFinite(value))) {
      transform[4] = num(transform[4] + offset)
      transform[5] = num(transform[5] + offset)
    }
    clones.push(clone)
  }
  return clones
}


// 旋转中心是可选 [x,y] 几何比例（0..1）；缺失或无效时按几何中心处理。
export function objectPivot(object: unknown): [number, number] {
  const raw = object && (object as SceneRecord).pivot
  if (Array.isArray(raw) && raw.length === 2 && raw.every(v => typeof v === 'number' && Number.isFinite(v) && v >= 0 && v <= 1)) return [raw[0], raw[1]]
  return [0.5, 0.5]
}
export function setObjectPivotPercent(object: unknown, index: 0 | 1, percent: number): SceneRecord | null {
  if (!object || (index !== 0 && index !== 1) || typeof percent !== 'number' || !Number.isFinite(percent) || percent < 0 || percent > 100) return null
  const pivot = objectPivot(object)
  pivot[index] = Math.round((percent / 100) * 1e6) / 1e6
  return { ...(object as SceneRecord), pivot }
}
export function objectPivotPoint(object: unknown): { x: number; y: number } | null {
  const t = object && (object as SceneRecord).transform
  const g = object && (object as SceneRecord).geometry
  if (!Array.isArray(t) || t.length !== 6 || !t.every(v => typeof v === 'number' && Number.isFinite(v))) return null
  if (Math.abs(t[0] * t[3] - t[1] * t[2]) < 1e-9) return null
  const geometry = g as SceneRecord | null | undefined
  const w = geometry && geometry.width, h = geometry && geometry.height
  if (typeof w !== 'number' || typeof h !== 'number' || !Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) return null
  const [px, py] = objectPivot(object)
  const x = px * w, y = py * h
  return { x: t[0] * x + t[2] * y + t[4], y: t[1] * x + t[3] * y + t[5] }
}
export function moveObjectPivot(object: unknown, x: number, y: number): SceneRecord | null {
  const t = object && (object as SceneRecord).transform
  const g = object && (object as SceneRecord).geometry
  if (!Array.isArray(t) || t.length !== 6 || !t.every(v => typeof v === 'number' && Number.isFinite(v))) return null
  const geometry = g as SceneRecord | null | undefined
  const w = geometry && geometry.width, h = geometry && geometry.height
  if (typeof w !== 'number' || typeof h !== 'number' || !Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) return null
  if (typeof x !== 'number' || typeof y !== 'number' || !Number.isFinite(x) || !Number.isFinite(y)) return null
  const det = t[0] * t[3] - t[1] * t[2]
  if (!Number.isFinite(det) || Math.abs(det) < 1e-9) return null
  const dx = x - t[4], dy = y - t[5]
  const localX = (t[3] * dx - t[2] * dy) / det
  const localY = (-t[1] * dx + t[0] * dy) / det
  const clamp = (value: number): number => Math.max(0, Math.min(1, Math.round(value * 1e6) / 1e6))
  return { ...(object as SceneRecord), pivot: [clamp(localX / w), clamp(localY / h)] }
}
export function resetObjectPivot(object: unknown): SceneRecord | null {
  if (!object || typeof object !== 'object' || Array.isArray(object)) return null
  const { pivot: _pivot, ...rest } = object as SceneRecord
  return rest as SceneRecord
}

// 已保存的旋转角以纯旋转矩阵形式存于 6 元 transform（a=cos, b=sin, c=-sin, d=cos）。
// 这些辅助函数保持几何中心不动，因此在编辑器中旋转对象不会让它在屏幕上偏移。
export function rotationDegrees(transform: unknown): number | null {
  if (!Array.isArray(transform) || transform.length !== 6 || !transform.every(value => typeof value === "number" && Number.isFinite(value))) return null
  const [a, b, c, d] = transform
  const tolerance = 1e-5
  if (Math.abs(a * a + b * b - 1) > tolerance || Math.abs(a - d) > tolerance || Math.abs(b + c) > tolerance) return null
  let degrees = Math.atan2(b, a) * 180 / Math.PI
  if (degrees < 0) degrees += 360
  if (degrees >= 360) degrees -= 360
  return Math.round(degrees * 1e6) / 1e6
}

export function objectCenter(object: unknown): { x: number; y: number } | null {
  if (!object || typeof object !== "object") return null
  const source = object as SceneRecord
  const transform = source.transform
  const rawGeometry = source.geometry
  if (!Array.isArray(transform) || transform.length !== 6 || !transform.every(value => typeof value === "number" && Number.isFinite(value))) return null
  if (rotationDegrees(transform) === null) return null
  if (!rawGeometry || typeof rawGeometry !== "object") return null
  const geometry = rawGeometry as SceneRecord
  const width = geometry.width, height = geometry.height
  if (typeof width !== "number" || typeof height !== "number" || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0 || width > 100000 || height > 100000) return null
  return { x: transform[4] + transform[0] * width / 2 + transform[2] * height / 2, y: transform[5] + transform[1] * width / 2 + transform[3] * height / 2 }
}

export function objectDisplayOrigin(object: unknown): { x: number; y: number } | null {
  const center = objectCenter(object)
  if (!center) return null
  const geometry = (object as SceneRecord).geometry as SceneRecord
  const width = geometry.width as number, height = geometry.height as number
  return { x: Math.round((center.x - width / 2) * 1e6) / 1e6, y: Math.round((center.y - height / 2) * 1e6) / 1e6 }
}

export function rotateObjectTo(object: unknown, degrees: number): SceneRecord | null {
  const center = objectCenter(object)
  if (!center || typeof degrees !== "number" || !Number.isFinite(degrees)) return null
  const geometry = (object as SceneRecord).geometry as SceneRecord
  const width = geometry.width as number, height = geometry.height as number
  const normalized = ((degrees % 360) + 360) % 360
  const radians = normalized * Math.PI / 180
  const round = (value: number): number => {
    const rounded = Math.round(value * 1e6) / 1e6
    return Object.is(rounded, -0) ? 0 : rounded
  }
  const cos = round(Math.cos(radians))
  const sin = round(Math.sin(radians))
  const e = round(center.x - (cos * width / 2 - sin * height / 2))
  const f = round(center.y - (sin * width / 2 + cos * height / 2))
  return { ...(object as SceneRecord), transform: [cos, sin, round(-sin), cos, e, f] }
}

export function moveObjectCenterTo(object: unknown, centerX: number, centerY: number): SceneRecord | null {
  if (!object || typeof object !== "object" || !Number.isFinite(centerX) || !Number.isFinite(centerY)) return null
  const source = object as SceneRecord
  const transform = source.transform, geometry = source.geometry
  if (!Array.isArray(transform) || transform.length !== 6 || rotationDegrees(transform) === null) return null
  if (!geometry || typeof geometry !== "object") return null
  const shape = geometry as SceneRecord
  if (typeof shape.width !== "number" || typeof shape.height !== "number" || shape.width <= 0 || shape.height <= 0) return null
  const [a, b, c, d] = transform
  const width = shape.width, height = shape.height
  const e = Math.round((centerX - (a * width / 2 + c * height / 2)) * 1e6) / 1e6
  const f = Math.round((centerY - (b * width / 2 + d * height / 2)) * 1e6) / 1e6
  return { ...source, transform: [a, b, c, d, e, f] }
}


// selectionBoxes 返回当前选择的显示空间包围框，供编辑器绘制选中轮廓
// （含旋转对象）。无效或未知 id 被忽略，不产生杂散轮廓。
export function selectionBoxes(objects: unknown[], ids: unknown): { id: string; x: number; y: number; width: number; height: number; rotation: number }[] {
  if (!Array.isArray(objects) || !Array.isArray(ids) || ids.length === 0) return []
  const wanted = new Set<string>(ids.filter(id => typeof id === "string" && id))
  const boxes: { id: string; x: number; y: number; width: number; height: number; rotation: number }[] = []
  for (const object of objects) {
    if (!object || typeof object !== "object" || !wanted.has((object as SceneRecord).id as string)) continue
    const rawGeometry = (object as SceneRecord).geometry
    if (!rawGeometry || typeof rawGeometry !== "object") continue
    const geometry = rawGeometry as SceneRecord
    const width = geometry.width, height = geometry.height
    if (typeof width !== "number" || typeof height !== "number" || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) continue
    const angle = rotationDegrees((object as SceneRecord).transform)
    if (angle === null) continue
    let display: { x: number; y: number } | null = null
    if (angle) display = objectDisplayOrigin(object)
    else {
      const transform = (object as SceneRecord).transform as number[]
      display = { x: transform[4], y: transform[5] }
    }
    if (!display || !Number.isFinite(display.x) || !Number.isFinite(display.y)) continue
    boxes.push({ id: (object as SceneRecord).id as string, x: Math.round(display.x * 1000) / 1000, y: Math.round(display.y * 1000) / 1000, width, height, rotation: angle })
  }
  return boxes
}


// resizeObject 设置显式宽高，同时保留对象原点与其他几何字段；
// 数值有界并取整，保证编辑稳定。
export function resizeObject(object: unknown, width: number, height: number): SceneRecord | null {
  if (!object || typeof object !== "object" || Array.isArray(object)) return null
  const source = object as SceneRecord
  const rawGeometry = source.geometry
  if (!rawGeometry || typeof rawGeometry !== "object" || Array.isArray(rawGeometry)) return null
  if (typeof width !== "number" || typeof height !== "number" || !Number.isFinite(width) || !Number.isFinite(height)) return null
  if (width < 1 || height < 1 || width > 100000 || height > 100000) return null
  const geometry = rawGeometry as SceneRecord
  const round = (value: number): number => Math.round(value * 1000) / 1000
  if (Array.isArray(geometry.points) && typeof geometry.width==='number' && typeof geometry.height==='number' && geometry.width>0 && geometry.height>0) {
    return { ...source, geometry: scaleGeometry(geometry,width/geometry.width,height/geometry.height) }
  }
  return { ...source, geometry: { ...geometry, width: round(width), height: round(height) } }
}


// rotationHandlePosition 返回对象上方旋转手柄的显示位置，以及用于指针角度计算的
// 中心点。手柄跟随当前旋转，始终贴在对象上边缘。
export function rotationHandlePosition(object: unknown): { x: number; y: number; centerX: number; centerY: number; angle: number } | null {
  const center = objectCenter(object)
  const angle = object ? rotationDegrees((object as SceneRecord).transform) : null
  if (!center || angle === null) return null
  const geometry = (object as SceneRecord).geometry as SceneRecord
  const height = geometry.height as number
  if (typeof height !== "number" || !Number.isFinite(height) || height <= 0) return null
  const radians = angle * Math.PI / 180
  const offset = -(height / 2 + 16)
  const round = (value: number): number => Math.round(value * 1000) / 1000
  return {
    x: round(center.x - offset * Math.sin(radians)),
    y: round(center.y + offset * Math.cos(radians)),
    centerX: round(center.x),
    centerY: round(center.y),
    angle,
  }
}

// pointerRotation 把指针位置映射为顺时针旋转角：手柄初始位于中心正上方（0 度），
// 并指向指针方向。
export function pointerRotation(object: unknown, pointerX: number, pointerY: number): SceneRecord | null {
  const center = objectCenter(object)
  if (!center || typeof pointerX !== "number" || typeof pointerY !== "number" || !Number.isFinite(pointerX) || !Number.isFinite(pointerY)) return null
  const dx = pointerX - center.x, dy = pointerY - center.y
  if (dx === 0 && dy === 0) return null
  let degrees = Math.atan2(dy, dx) * 180 / Math.PI + 90
  degrees = ((degrees % 360) + 360) % 360
  return rotateObjectTo(object, degrees)
}


// translateObjectBy 以显示空间位移平移单个对象。平移只改 transform 的平移列，
// 与线性部分无关，因此镜像/负缩放/剪切/旋转对象都按同样方式移动。变换非法时
// 返回 null 而不是 NaN，且绝不修改源对象，拖拽处理器可以安全回写结果。
export function translateObjectBy(object: unknown, dx: number, dy: number): SceneRecord | null {
  if (!object || typeof object !== "object" || Array.isArray(object)) return null
  if (typeof dx !== "number" || typeof dy !== "number" || !Number.isFinite(dx) || !Number.isFinite(dy) || Math.abs(dx) > 100000 || Math.abs(dy) > 100000) return null
  const transform = (object as SceneRecord).transform
  if (!Array.isArray(transform) || transform.length !== 6 || !transform.every(value => typeof value === "number" && Number.isFinite(value))) return null
  const round = (value: number): number => {
    const rounded = Math.round(value * 1000) / 1000
    return Object.is(rounded, -0) ? 0 : rounded
  }
  const next = [...transform]
  next[4] = round(next[4] + dx)
  next[5] = round(next[5] + dy)
  if (!next.every(value => Number.isFinite(value))) return null
  return { ...(object as SceneRecord), transform: next }
}

// translateSelection 以同一显示空间位移移动所有选中对象。因为平移与线性部分
// 无关，镜像/缩放/剪切变换也会被平移而不是跳过；无效 id 和非法变换被忽略，
// 零或非有限位移不改变场景。
export function translateSelection(objects: unknown[], ids: unknown, dx: number, dy: number): { objects: SceneRecord[]; changed: boolean } {
  if (!Array.isArray(objects) || !Array.isArray(ids) || ids.length === 0) return { objects: objects as SceneRecord[], changed: false }
  if (typeof dx !== "number" || typeof dy !== "number" || !Number.isFinite(dx) || !Number.isFinite(dy) || Math.abs(dx) > 100000 || Math.abs(dy) > 100000) return { objects: objects as SceneRecord[], changed: false }
  if (dx === 0 && dy === 0) return { objects: objects as SceneRecord[], changed: false }
  const wanted = new Set<string>(ids.filter(id => typeof id === "string" && id))
  let changed = false
  const next = objects.map(object => {
    if (!object || typeof object !== "object" || !wanted.has((object as SceneRecord).id as string)) return object
    const translated = translateObjectBy(object, dx, dy)
    if (!translated) return object
    changed = true
    return translated
  })
  return changed ? { objects: next as SceneRecord[], changed: true } : { objects: objects as SceneRecord[], changed: false }
}


// selectionBounds 返回选中对象包围框的轴对齐显示边界，供多选缩放手柄使用。
export function selectionBounds(objects: unknown[], ids: unknown): { x: number; y: number; width: number; height: number } | null {
  const boxes = selectionBoxes(objects, ids)
  if (!boxes.length) return null
  let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity
  for (const box of boxes) {
    minX = Math.min(minX, box.x)
    minY = Math.min(minY, box.y)
    maxX = Math.max(maxX, box.x + box.width)
    maxY = Math.max(maxY, box.y + box.height)
  }
  if (![minX, minY, maxX, maxY].every(Number.isFinite) || maxX <= minX || maxY <= minY) return null
  const round = (value: number): number => Math.round(value * 1000) / 1000
  return { x: round(minX), y: round(minY), width: round(maxX - minX), height: round(maxY - minY) }
}

// scaleSelection 围绕锚点缩放未旋转的选中对象。旋转对象被跳过而不是被剪切，
// 宽高永不低于 1。
export function scaleSelection(objects: unknown[], ids: unknown, scaleX: number, scaleY: number, anchorX: number, anchorY: number): { objects: SceneRecord[]; changed: boolean; skipped: number } {
  if (!Array.isArray(objects) || !Array.isArray(ids) || ids.length === 0) return { objects: objects as SceneRecord[], changed: false, skipped: 0 }
  if (![scaleX, scaleY, anchorX, anchorY].every(value => typeof value === "number" && Number.isFinite(value))) return { objects: objects as SceneRecord[], changed: false, skipped: 0 }
  if (scaleX <= 0 || scaleY <= 0 || scaleX > 100 || scaleY > 100) return { objects: objects as SceneRecord[], changed: false, skipped: 0 }
  const wanted = new Set<string>(ids.filter(id => typeof id === "string" && id))
  const round = (value: number): number => Math.round(value * 1000) / 1000
  let changed = false, skipped = 0
  const next = objects.map(object => {
    if (!object || typeof object !== "object" || !wanted.has((object as SceneRecord).id as string)) return object
    const source = object as SceneRecord
    const rawGeometry = source.geometry
    if (!rawGeometry || typeof rawGeometry !== "object" || rotationDegrees(source.transform) !== 0) { skipped++; return object }
    const geometry = rawGeometry as SceneRecord
    const width = geometry.width, height = geometry.height
    if (typeof width !== "number" || typeof height !== "number" || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) { skipped++; return object }
    const transform = [...(source.transform as number[])]
    transform[4] = round(anchorX + (transform[4] - anchorX) * scaleX)
    transform[5] = round(anchorY + (transform[5] - anchorY) * scaleY)
    if (!transform.every(value => Number.isFinite(value))) { skipped++; return object }
    changed = true
    return { ...source, transform, geometry: scaleGeometry(geometry,scaleX,scaleY) }
  })
  return changed ? { objects: next as SceneRecord[], changed: true, skipped } : { objects: objects as SceneRecord[], changed: false, skipped }
}


// resizeHandlePosition 返回对象右下角的显示空间坐标，跟随旋转，
// 便于在该点绘制缩放手柄。
export function resizeHandlePosition(object: unknown, fx=1, fy=1): { x: number; y: number; rotation: number } | null {
  if (!object || typeof object !== "object") return null
  const source = object as SceneRecord
  const angle = rotationDegrees(source.transform)
  const rawGeometry = source.geometry
  if (angle === null || !rawGeometry || typeof rawGeometry !== "object") return null
  const geometry = rawGeometry as SceneRecord
  const width = geometry.width, height = geometry.height
  if (typeof width !== "number" || typeof height !== "number" || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) return null
  const [a, b, c, d, e, f] = source.transform as number[]
  const round = (value: number): number => Math.round(value * 1000) / 1000
  return { x: round(e + a * width * fx + c * height * fy), y: round(f + b * width * fx + d * height * fy), rotation: angle }
}

// resizeRotatedObject 把指针换算到局部轴并设置宽高，让旋转对象沿自身边缩放，
// 同时保持对侧锚点不变。
export function resizeRotatedObject(object: unknown, pointerX: number, pointerY: number, fx=1, fy=1): SceneRecord | null {
  if (!object || typeof object !== "object" || !Number.isFinite(pointerX) || !Number.isFinite(pointerY)) return null
  const source = object as SceneRecord
  const angle = rotationDegrees(source.transform)
  const rawGeometry = source.geometry
  if (angle === null || !rawGeometry || typeof rawGeometry !== "object") return null
  const geometry = rawGeometry as SceneRecord
  const oldWidth = geometry.width, oldHeight = geometry.height
  if (typeof oldWidth !== "number" || typeof oldHeight !== "number" || !Number.isFinite(oldWidth) || !Number.isFinite(oldHeight) || oldWidth <= 0 || oldHeight <= 0) return null
  const [a, b, c, d, e, f] = source.transform as number[]
  const dx = pointerX - e, dy = pointerY - f
  const localX = d * dx - c * dy
  const localY = -b * dx + a * dy
  if (!Number.isFinite(localX) || !Number.isFinite(localY)) return null
  const round = (value: number): number => Math.round(value * 1000) / 1000
  const size = (factor:number, old:number, local:number) => factor===0.5 ? old :
    round(Math.min(100000, Math.max(1, factor===0 ? old-local : local)))
  const width = size(fx,oldWidth,localX), height = size(fy,oldHeight,localY)
  const x = fx===0 ? oldWidth-width : 0, y = fy===0 ? oldHeight-height : 0
  const transform = x||y ? [a,b,c,d,round(e+a*x+c*y),round(f+b*x+d*y)] : source.transform
  return { ...source, transform, geometry: scaleGeometry(geometry,width/oldWidth,height/oldHeight) }
}


// 对象级可见性与编辑器专用锁定标记存放在对象上，随保存/发布往返；
// 运行态已支持 visible=false。
export function setObjectFlag(object: unknown, flag: "visible" | "locked", value: boolean): { object: SceneRecord; changed: boolean } | null {
  if (!object || typeof object !== "object" || Array.isArray(object)) return null
  if (flag !== "visible" && flag !== "locked") return null
  const source = object as SceneRecord
  const desired = flag === "visible" ? value !== false : value === true
  const current = flag === "visible" ? source.visible !== false : source.locked === true
  const next = { ...source, [flag]: desired }
  return { object: next, changed: current !== desired }
}

// Delete/Backspace 只有在非表单元素且无修饰键时才是破坏性快捷键，
// 因此在属性输入框里打字永远不会删除选中的对象。
export function isDeleteShortcut(event: unknown): boolean {
  if (!event || typeof (event as SceneRecord).key !== "string") return false
  const source = event as SceneRecord
  if (source.key !== "Delete" && source.key !== "Backspace") return false
  if (source.metaKey || source.ctrlKey || source.altKey) return false
  const target = (source.target || {}) as SceneRecord
  const tag = String(target.tagName || "").toUpperCase()
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return false
  if (target.isContentEditable === true) return false
  return true
}
