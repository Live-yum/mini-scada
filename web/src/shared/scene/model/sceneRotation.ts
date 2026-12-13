// 旋转锚点与旋转矩阵的纯函数；运行态与编辑器共用同一套语义。
const finite = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v) && Math.abs(v) <= 1e7

// rotationPivot 归一化可选的 [x,y] 锚点：以图元几何尺寸的比例表示（0..1，左上角原点）。
// 缺失或非法的锚点回退到几何中心，保证旧场景的旋转行为不变。
export function rotationPivotValid(value: unknown): value is [number, number] {
  return Array.isArray(value) && value.length === 2 && value.every(v => finite(v) && v >= 0 && v <= 1)
}
export function rotationPivot(value: unknown): [number, number] {
  return rotationPivotValid(value) ? [value[0], value[1]] : [0.5, 0.5]
}
// 绕锚点旋转的 2D 仿射矩阵；宽度/高度非法时按 0 处理（与历史行为一致）。
export function rotationMatrixAroundPivot(degrees: number, width: unknown, height: unknown, pivot: unknown): [number, number, number, number, number, number] {
  const w = finite(width) && width >= 0 ? width : 0
  const h = finite(height) && height >= 0 ? height : 0
  const [px, py] = rotationPivot(pivot)
  const rad = degrees * Math.PI / 180
  const c = Math.cos(rad), s = Math.sin(rad)
  const ax = px * w, ay = py * h
  const e = ax - (c * ax - s * ay)
  const f = ay - (s * ax + c * ay)
  return [c, s, -s, c, e, f]
}
