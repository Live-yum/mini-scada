// highlightPosition 把源坐标转换为暂存画面画布内的百分比偏移；非法或缺失坐标不产生标记。
export interface MarkerPosition { left: number; top: number }
export interface MarqueeRect { left: number; top: number; width: number; height: number }

export function highlightPosition(candidate: unknown, scene: unknown): MarkerPosition | null {
  if (!candidate || typeof candidate !== 'object' || Array.isArray(candidate)) return null
  const point = candidate as { x?: unknown; y?: unknown }
  const x = point.x, y = point.y
  if (typeof x !== 'number' || typeof y !== 'number' || !Number.isFinite(x) || !Number.isFinite(y) || x < 0 || y < 0 || x > 100000 || y > 100000) return null
  if (!scene || typeof scene !== 'object' || Array.isArray(scene)) return null
  const stage = scene as { canvas?: unknown }
  const canvas = stage.canvas
  if (!canvas || typeof canvas !== 'object' || Array.isArray(canvas)) return null
  const size = canvas as { width?: unknown; height?: unknown }
  const width = size.width, height = size.height
  if (typeof width !== 'number' || typeof height !== 'number' || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0 || width > 100000 || height > 100000) return null
  const clamp = (value: number): number => Math.max(0, Math.min(100, Math.round(value * 100) / 100))
  return { left: clamp(x / width * 100), top: clamp(y / height * 100) }
}

// marqueeRect 把指针拖拽归一化为百分比边界；微小拖拽按点击处理，不产生选择。
export function marqueeRect(startX: number, startY: number, endX: number, endY: number): MarqueeRect | null {
  const values: unknown[] = [startX, startY, endX, endY]
  if (!values.every(value => typeof value === 'number' && Number.isFinite(value))) return null
  const clamp = (value: number): number => Math.max(0, Math.min(100, value))
  const left = clamp(Math.min(startX, endX)), right = clamp(Math.max(startX, endX))
  const top = clamp(Math.min(startY, endY)), bottom = clamp(Math.max(startY, endY))
  if (right - left < 0.5 || bottom - top < 0.5) return null
  return { left, top, width: right - left, height: bottom - top }
}

// candidatesInMarquee 返回落在百分比矩形内的候选 id；没有合法画布位置的候选被跳过。
export function candidatesInMarquee(candidates: unknown, scene: unknown, rect: MarqueeRect | null): string[] {
  if (!rect || !Array.isArray(candidates)) return []
  const right = rect.left + rect.width, bottom = rect.top + rect.height
  const ids: string[] = []
  for (const candidate of candidates as unknown[]) {
    const position = highlightPosition(candidate, scene)
    if (!position) continue
    const id = (candidate as { id?: unknown }).id
    if (position.left >= rect.left && position.left <= right && position.top >= rect.top && position.top <= bottom && typeof id === 'string') {
      ids.push(id)
    }
  }
  return ids
}
