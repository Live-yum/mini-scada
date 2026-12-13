// 画布框选/套索命中的纯几何数学：只通过能力模型读取场景，
// 视口度量全部作为参数传入。
import { objectDisplayBox, objectDisplayable, objectSelectable, withEditorSceneLookup } from './editorCapabilities'
import { record } from './editorSceneModel'
import type { SceneRecord } from './editorSceneModel'

export interface EditorPoint { x: number; y: number }
export interface EditorBox { x: number; y: number; width: number; height: number }

export function scenePointFromClient(clientX: number, clientY: number, box: { left: number; top: number; width: number; height: number } | null, scrollLeft: number, scrollTop: number, pad: number, zoom: number): EditorPoint | null {
  if (!box || !Number.isFinite(clientX) || !Number.isFinite(clientY)) return null
  if (!Number.isFinite(box.width) || !Number.isFinite(box.height) || box.width <= 0 || box.height <= 0) return null
  const scale = zoom > 0 ? zoom : 1
  return { x: (clientX - box.left + scrollLeft - pad) / scale, y: (clientY - box.top + scrollTop - pad) / scale }
}

// 可显示对象的轴对齐边界，包含其旋转。
export function sceneObjectAABB(scene: unknown, object: unknown): EditorBox | null {
  if (!scene || !objectDisplayable(scene, object)) return null
  const box = objectDisplayBox(scene, object)
  if (!box || box.width <= 0 || box.height <= 0) return null
  const radians = box.rotation * Math.PI / 180, c = Math.cos(radians), s = Math.sin(radians)
  const centerX = box.x + box.width / 2, centerY = box.y + box.height / 2, halfWidth = box.width / 2, halfHeight = box.height / 2
  let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity
  for (const [dx, dy] of [[-halfWidth, -halfHeight], [halfWidth, -halfHeight], [halfWidth, halfHeight], [-halfWidth, halfHeight]]) {
    const x = centerX + c * dx - s * dy, y = centerY + s * dx + c * dy
    if (x < minX) minX = x
    if (y < minY) minY = y
    if (x > maxX) maxX = x
    if (y > maxY) maxY = y
  }
  if (![minX, minY, maxX, maxY].every(Number.isFinite)) return null
  return { x: minX, y: minY, width: maxX - minX, height: maxY - minY }
}

function sceneObjects(scene: unknown): SceneRecord[] {
  return Array.isArray(record(scene).objects) ? (record(scene).objects as unknown[]).filter(value => value !== null && typeof value === 'object' && !Array.isArray(value)) as SceneRecord[] : []
}

export function pointHitsSceneObject(scene: unknown, x: number, y: number): boolean {
  return withEditorSceneLookup(scene, () => {
    for (const object of sceneObjects(scene)) {
      if (!objectSelectable(scene, object)) continue
      const box = sceneObjectAABB(scene, object)
      if (box && x >= box.x && x <= box.x + box.width && y >= box.y && y <= box.y + box.height) return true
    }
    return false
  })
}

export function objectsInMarquee(scene: unknown, box: EditorBox): string[] {
  return withEditorSceneLookup(scene, () => {
    const ids: string[] = []
    for (const object of sceneObjects(scene)) {
      if (!objectSelectable(scene, object)) continue
      const bounds = sceneObjectAABB(scene, object)
      if (!bounds) continue
      const intersects = bounds.x <= box.x + box.width && bounds.x + bounds.width >= box.x && bounds.y <= box.y + box.height && bounds.y + bounds.height >= box.y
      if (intersects) ids.push(String(object.id))
    }
    return ids
  })
}

export function pointInPolygon(x: number, y: number, poly: EditorPoint[]): boolean {
  let inside = false
  for (let i = 0, j = poly.length - 1; i < poly.length; j = i++) {
    const xi = poly[i].x, yi = poly[i].y, xj = poly[j].x, yj = poly[j].y
    if (((yi > y) !== (yj > y)) && (x < (xj - xi) * (y - yi) / (yj - yi) + xi)) inside = !inside
  }
  return inside
}

// 套索按对象 AABB 中心判定选中，与原实现一致。
export function objectsInLasso(scene: unknown, poly: EditorPoint[]): string[] {
  return withEditorSceneLookup(scene, () => {
    if (!Array.isArray(poly) || poly.length < 3) return []
    const ids: string[] = []
    for (const object of sceneObjects(scene)) {
      if (!objectSelectable(scene, object)) continue
      const box = sceneObjectAABB(scene, object)
      if (!box) continue
      if (pointInPolygon(box.x + box.width / 2, box.y + box.height / 2, poly)) ids.push(String(object.id))
    }
    return ids
  })
}
