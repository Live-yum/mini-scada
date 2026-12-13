import {planNativeAppendContext,projectNativeAppend,type NativeAppend} from './sceneAppendPlan'
// 折线辅助函数：插入与点编辑都是纯函数且防御性校验。点坐标相对图元变换原点，
// width/height 由点集推导，用于命中测试与运行态诊断。
const MAX_POINTS = 1000
const LIMIT = 100000

type SceneRecord = Record<string, unknown>
interface PolylinePoint { x: number; y: number }

const isRecord = (value: unknown): value is SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value)
// 校验并规范化点集：2–1000 个有界有限坐标，坐标保留 3 位小数；任何非法输入返回 null。
function validPoints(points: unknown): PolylinePoint[] | null {
  if (!Array.isArray(points) || points.length < 2 || points.length > MAX_POINTS) return null
  const out: PolylinePoint[] = []
  for (const point of points as unknown[]) {
    if (!isRecord(point)) return null
    const x = point.x, y = point.y
    if (typeof x !== 'number' || typeof y !== 'number' || !Number.isFinite(x) || !Number.isFinite(y)) return null
    if (Math.abs(x) > LIMIT || Math.abs(y) > LIMIT) return null
    out.push({ x: Math.round(x * 1000) / 1000, y: Math.round(y * 1000) / 1000 })
  }
  return out
}

// 由点集推导包围尺寸（最小 1，保留 3 位小数）。
function dimensions(points: PolylinePoint[]): { width: number; height: number } {
  const xs = points.map(point => point.x), ys = points.map(point => point.y)
  const width = Math.max(1, Math.max(...xs) - Math.min(...xs))
  const height = Math.max(1, Math.max(...ys) - Math.min(...ys))
  return { width: Math.round(width * 1000) / 1000, height: Math.round(height * 1000) / 1000 }
}

// 追加一条默认折线（200×1 像素），不修改输入场景；id 重复、图层缺失或超限返回 null。
export function planPolylineAppend(scene:unknown,id:string,layerId=''):NativeAppend|null {
  if(typeof id!=='string'||!/^[0-9a-z-]{8,64}$/.test(id))return null
  const context=planNativeAppendContext(scene,[id],layerId)
  if(!context)return null
  const points: PolylinePoint[] = [{ x: 0, y: 0 }, { x: 200, y: 0 }]
  const { width, height } = dimensions(points)
  const object:SceneRecord={
    id,
    type: 'polyline',
    layerId: context.layerId,
    z: context.z+1,
    transform: [1, 0, 0, 1, 30, 30],
    geometry: { width, height, points },
    style: { stroke: '#476b86', strokeWidth: 2 },
    bindings: [],
    actions: [],
  }
  return {source:context.source,objects:[object],objectIds:[id]}
}

export function insertPolylineObject(scene:unknown,id:string,layerId=''){
  const plan=planPolylineAppend(scene,id,layerId)
  return plan?{scene:projectNativeAppend(plan).scene,objectId:id}:null
}

// 属性检查器的“点坐标”输入：接受 JSON 字符串或数组，校验后重算宽高并返回新对象，
// 不修改输入图元；非法输入返回 null。
export function setPolylinePoints(object: unknown, raw: unknown): SceneRecord | null {
  if (!object || typeof object !== 'object' || Array.isArray(object)) return null
  const target = object as SceneRecord
  let value = raw
  if (typeof raw === 'string') {
    if (raw.length === 0 || raw.length > 200000) return null
    try { value = JSON.parse(raw) } catch { return null }
  }
  const points = validPoints(value)
  if (!points) return null
  const geometry = target.geometry
  if (!isRecord(geometry)) return null
  const { width, height } = dimensions(points)
  return { ...target, geometry: { ...geometry, points, width, height } }
}
