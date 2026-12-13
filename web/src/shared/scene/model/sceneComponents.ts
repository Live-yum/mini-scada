import {planNativeAppendContext,projectNativeAppend,type NativeAppend} from './sceneAppendPlan'
// 可复用的泵/阀预设由受支持的基础图元构成。组件以普通可编辑对象插入（不隐藏为组合），
// 因此操作员可用现有工具分别选择、移动、组合、绑定或删除每个部件。
const LIMIT = 100000

// 场景 JSON 与图元的宽松记录类型：字段由服务端与编辑器共同维护，访问具体字段前
// 先按运行时校验收窄，避免把外部 JSON 当成可信结构。
type SceneRecord = Record<string, unknown>
interface ComponentPoint { x: number; y: number }

const isRecord = (value: unknown): value is SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value)

// 坐标点校验（与历史行为一致：不排除数组，只要求 x/y 为有界有限数）。
const isComponentPoint = (value: unknown): value is ComponentPoint => {
  if (!value || typeof value !== 'object') return false
  const point = value as { x?: unknown; y?: unknown }
  return typeof point.x === 'number' && typeof point.y === 'number' && Number.isFinite(point.x) && Number.isFinite(point.y) && Math.abs(point.x) <= LIMIT && Math.abs(point.y) <= LIMIT
}
// 贝塞尔控制点额外排除数组，避免把 [x,y] 当成 {x,y}。
const isBezierPoint = (value: unknown): value is ComponentPoint => isComponentPoint(value) && !Array.isArray(value)
const roundPoint = (point: ComponentPoint): ComponentPoint => ({ x: Math.round(point.x * 1000) / 1000, y: Math.round(point.y * 1000) / 1000 })

function dims(points: ComponentPoint[]): { width: number; height: number } {
  const xs = points.map(point => point.x), ys = points.map(point => point.y)
  return { width: Math.max(1, Math.max(...xs) - Math.min(...xs)), height: Math.max(1, Math.max(...ys) - Math.min(...ys)) }
}

function polyline(id: string, layerId: string, z: number, x: number, y: number, points: ComponentPoint[], closed: boolean, extra: SceneRecord = {}): SceneRecord {
  const { width, height } = dims(points)
  return {
    id,
    type: 'polyline',
    layerId,
    z,
    transform: [1, 0, 0, 1, x, y],
    geometry: { width, height, points, ...(closed ? { closed: true } : {}) },
    style: { stroke: '#476b86', strokeWidth: 2 },
    bindings: [],
    actions: [],
    ...extra,
  }
}

function text(id: string, layerId: string, z: number, x: number, y: number, label: string): SceneRecord {
  return {
    id,
    type: 'text',
    layerId,
    z,
    transform: [1, 0, 0, 1, x, y],
    geometry: { width: 64, height: 20, text: label },
    style: { fill: '#172b3a', fontSize: 14 },
    bindings: [],
    actions: [],
  }
}

// 泵阀由独立原生图元组成；仅规划本次新增内容。
export function planComponentAppend(scene:unknown,kind:'valve'|'pump',baseId:string):NativeAppend|null{
  if(kind!=='valve'&&kind!=='pump')return null
  const preset=presetScene(scene,baseId,3)
  if(!preset)return null
  const {source,layerId,ids,z}=preset
  const objects:SceneRecord[]=[]
  if (kind === 'valve') {
    objects.push(polyline(ids[0], layerId, z + 1, 60, 60, [{ x: 0, y: 20 }, { x: 20, y: 0 }, { x: 40, y: 20 }, { x: 20, y: 40 }], true, { style: { stroke: '#476b86', strokeWidth: 2, fill: '#d9eafa' } }))
    objects.push(polyline(ids[1], layerId, z + 2, 60, 60, [{ x: 20, y: 0 }, { x: 20, y: -16 }], false))
    objects.push(text(ids[2], layerId, z + 3, 52, 108, '阀门'))
  } else {
    objects.push({
      id: ids[0], type: 'ellipse', layerId, z: z + 1,
      transform: [1, 0, 0, 1, 60, 60],
      geometry: { width: 48, height: 48 },
      style: { fill: '#d9eafa', stroke: '#476b86', strokeWidth: 2 },
      bindings: [], actions: [],
    })
    objects.push(polyline(ids[1], layerId, z + 2, 60, 60, [{ x: 8, y: 8 }, { x: 40, y: 40 }, { x: 40, y: 8 }, { x: 8, y: 40 }], false))
    objects.push(text(ids[2], layerId, z + 3, 52, 108, '泵'))
  }
  return {source,objects,objectIds:ids}
}
export function insertComponent(scene:unknown,kind:'valve'|'pump',baseId:string){
  const plan=planComponentAppend(scene,kind,baseId)
  return plan?projectNativeAppend(plan):null
}

// 三次贝塞尔采样保持曲线落在现有折线图元内，运行态无需新增渲染器；
// 分段数有界以保证场景体积。
export function sampleCubicBezier(start: unknown, control1: unknown, control2: unknown, end: unknown, segments = 16): ComponentPoint[] | null {
  if (!isComponentPoint(start) || !isComponentPoint(control1) || !isComponentPoint(control2) || !isComponentPoint(end)) return null
  if (!Number.isInteger(segments) || segments < 4 || segments > 256) return null
  const points: ComponentPoint[] = []
  for (let index = 0; index <= segments; index++) {
    const t = index / segments, u = 1 - t
    const x = u * u * u * start.x + 3 * u * u * t * control1.x + 3 * u * t * t * control2.x + t * t * t * end.x
    const y = u * u * u * start.y + 3 * u * u * t * control1.y + 3 * u * t * t * control2.y + t * t * t * end.y
    points.push({ x: Math.round(x * 1000) / 1000, y: Math.round(y * 1000) / 1000 })
  }
  return points
}

function presetScene(scene:unknown,baseId:string,count:number){
  if(typeof baseId!=='string'||!/^[a-z]+-[0-9a-f]{8,40}$/.test(baseId))return null
  const ids=Array.from({length:count},(_,i)=>baseId+'-'+(i+1))
  const context=planNativeAppendContext(scene,ids)
  return context?{...context,ids}:null
}

// 插入贝塞尔曲线：折线点由控制点采样，控制点同时保存在 geometry.bezier 供再次编辑。
export function planCurveAppend(scene:unknown,baseId:string):NativeAppend|null {
  const preset = presetScene(scene, baseId, 1)
  if (!preset) return null
  const points = sampleCubicBezier({ x: 0, y: 40 }, { x: 60, y: -40 }, { x: 120, y: 120 }, { x: 180, y: 40 }, 16)
  if (!points) return null
  const { width, height } = dims(points)
  const objects:SceneRecord[]=[]
  objects.push({
    id: preset.ids[0], type: 'polyline', layerId: preset.layerId, z: preset.z + 1,
    transform: [1, 0, 0, 1, 40, 80],
    geometry: { width, height, points, bezier: { start: { x: 0, y: 40 }, control1: { x: 60, y: -40 }, control2: { x: 120, y: 120 }, end: { x: 180, y: 40 }, segments: 16 } },
    style: { stroke: '#476b86', strokeWidth: 2 },
    bindings: [], actions: [],
  })
  return {source:preset.source,objects,objectIds:preset.ids}
}

// 插入箭头：主线 + 闭合三角形箭头，均为普通折线图元。
export function planArrowAppend(scene:unknown,baseId:string):NativeAppend|null {
  const preset = presetScene(scene, baseId, 2)
  if (!preset) return null
  const objects:SceneRecord[]=[]
  objects.push(polyline(preset.ids[0], preset.layerId, preset.z + 1, 40, 80, [{ x: 0, y: 0 }, { x: 180, y: 0 }], false))
  objects.push(polyline(preset.ids[1], preset.layerId, preset.z + 2, 40, 80, [{ x: 160, y: 0 }, { x: 144, y: -10 }, { x: 144, y: 10 }], true, { style: { stroke: '#476b86', strokeWidth: 2, fill: '#476b86' } }))
  return {source:preset.source,objects,objectIds:preset.ids}
}

export function insertCurve(scene:unknown,baseId:string){
  const plan=planCurveAppend(scene,baseId)
  return plan?projectNativeAppend(plan):null
}
export function insertArrow(scene:unknown,baseId:string){
  const plan=planArrowAppend(scene,baseId)
  return plan?projectNativeAppend(plan):null
}

// 贝塞尔曲线把控制点保存在 geometry.bezier，采样后的折线点仍是运行态图元；
// setBezierCurve 在数值编辑后重采样并重算包围尺寸。
export function setBezierCurve(object: unknown, raw: unknown): SceneRecord | null {
  if (!object || typeof object !== 'object' || Array.isArray(object)) return null
  const target = object as SceneRecord
  let value = raw
  if (typeof raw === 'string') {
    if (raw.length === 0 || raw.length > 100000) return null
    try { value = JSON.parse(raw) } catch { return null }
  }
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const input = value as SceneRecord
  const { start, control1, control2, end } = input
  if (!isBezierPoint(start) || !isBezierPoint(control1) || !isBezierPoint(control2) || !isBezierPoint(end)) return null
  const segments = input.segments === undefined ? 16 : input.segments as number
  const points = sampleCubicBezier(start, control1, control2, end, segments)
  if (!points) return null
  const geometry = target.geometry
  if (!isRecord(geometry)) return null
  const { width, height } = dims(points)
  return {
    ...target,
    geometry: {
      ...geometry,
      width,
      height,
      points,
      bezier: { start: roundPoint(start), control1: roundPoint(control1), control2: roundPoint(control2), end: roundPoint(end), segments },
    },
  }
}

// 贝塞尔控制点手柄允许编辑器拖拽控制点；点保持局部坐标，显示位置跟随图元旋转矩阵。
const bezierKeys: string[] = ['start', 'control1', 'control2', 'end']

// 只有单位正交旋转矩阵才接受拖拽（排除缩放/剪切）。
function rotationMatrix(object: unknown): [number, number, number, number, number, number] | null {
  const transform = isRecord(object) ? object.transform : undefined
  if (!Array.isArray(transform) || transform.length !== 6 || !transform.every(value => typeof value === 'number' && Number.isFinite(value))) return null
  const numbers = transform as number[]
  const [a, b, c, d] = numbers
  const tolerance = 1e-5
  if (Math.abs(a * a + b * b - 1) > tolerance || Math.abs(a - d) > tolerance || Math.abs(b + c) > tolerance) return null
  return numbers as [number, number, number, number, number, number]
}

// 校验并取出 geometry.bezier 的四个控制点；任意一个非法返回 null。
function bezierPointsOf(bezier: unknown): Record<string, ComponentPoint> | null {
  if (!bezier || typeof bezier !== 'object') return null
  const points: Record<string, ComponentPoint> = {}
  for (const key of bezierKeys) {
    const point = (bezier as Record<string, unknown>)[key]
    if (!isBezierPoint(point)) return null
    points[key] = point
  }
  return points
}

export function bezierHandlePositions(object: unknown): { key: string; x: number; y: number }[] | null {
  const transform = rotationMatrix(object)
  const geometry = isRecord(object) ? object.geometry : undefined
  if (!transform || !geometry || typeof geometry !== 'object') return null
  const points = bezierPointsOf((geometry as Record<string, unknown>).bezier)
  if (!points) return null
  const [a, b, c, d, e, f] = transform
  const round = (value: number): number => Math.round(value * 1000) / 1000
  return bezierKeys.map(key => {
    const point = points[key]
    return { key, x: round(e + a * point.x + c * point.y), y: round(f + b * point.x + d * point.y) }
  })
}

// 把屏幕指针位置换算到图元局部坐标并更新对应控制点，然后重采样折线点。
export function moveBezierPoint(object: unknown, key: string, pointerX: number, pointerY: number): SceneRecord | null {
  const transform = rotationMatrix(object)
  const geometry = isRecord(object) ? object.geometry : undefined
  if (!transform || !geometry || typeof geometry !== 'object' || !bezierKeys.includes(key)) return null
  if (typeof pointerX !== 'number' || typeof pointerY !== 'number' || !Number.isFinite(pointerX) || !Number.isFinite(pointerY)) return null
  const bezier = (geometry as Record<string, unknown>).bezier
  const points = bezierPointsOf(bezier)
  if (!points) return null
  const [a, b, c, d, e, f] = transform
  const dx = pointerX - e, dy = pointerY - f
  const localX = d * dx - c * dy
  const localY = -b * dx + a * dy
  if (!Number.isFinite(localX) || !Number.isFinite(localY) || Math.abs(localX) > LIMIT || Math.abs(localY) > LIMIT) return null
  const updated: Record<string, unknown> = {
    start: { ...points.start },
    control1: { ...points.control1 },
    control2: { ...points.control2 },
    end: { ...points.end },
    segments: (bezier as Record<string, unknown>).segments,
  }
  updated[key] = { x: Math.round(localX * 1000) / 1000, y: Math.round(localY * 1000) / 1000 }
  return setBezierCurve(object, updated)
}

// 运行态图元点集校验：2–1000 个有界有限坐标点。
export function componentPointsValid(points: unknown): boolean {
  if (!Array.isArray(points) || points.length < 2 || points.length > 1000) return false
  return (points as unknown[]).every(point => isComponentPoint(point))
}
