// 画布视口数学：小地图窗口、缩放锚定、居中/适配滚动。
// 纯函数，供编辑器组件的滚动与缩放事件处理复用。
export interface EditorMinimapView { x: number; y: number; width: number; height: number }
export interface EditorScroll { left: number; top: number }

/** 计算视口当前可见区域在小地图上的窗口（画布坐标系，宽高至少为 1）。 */
export function minimapView(canvasWidth: number, canvasHeight: number, scrollLeft: number, scrollTop: number, viewportWidth: number, viewportHeight: number, pad: number, zoom: number): EditorMinimapView {
  const scale = zoom > 0 ? zoom : 1
  const left = Math.max(0, Math.min(canvasWidth, (scrollLeft - pad) / scale))
  const top = Math.max(0, Math.min(canvasHeight, (scrollTop - pad) / scale))
  const right = Math.max(left, Math.min(canvasWidth, (scrollLeft - pad + viewportWidth) / scale))
  const bottom = Math.max(top, Math.min(canvasHeight, (scrollTop - pad + viewportHeight) / scale))
  return { x: left, y: top, width: Math.max(1, right - left), height: Math.max(1, bottom - top) }
}

/** 让画布在视口中居中所需的滚动位置。 */
export function centerScroll(canvasWidth: number, canvasHeight: number, zoom: number, viewportWidth: number, viewportHeight: number, pad: number): EditorScroll {
  return {
    left: Math.max(0, pad + canvasWidth * zoom / 2 - viewportWidth / 2),
    top: Math.max(0, pad + canvasHeight * zoom / 2 - viewportHeight / 2),
  }
}

/** 视口中心锚点当前对应的画布坐标点。 */
export function anchorFromViewport(scrollLeft: number, scrollTop: number, viewportWidth: number, viewportHeight: number, pad: number, zoom: number): { x: number; y: number } {
  const scale = zoom > 0 ? zoom : 1
  return { x: (scrollLeft + viewportWidth / 2 - pad) / scale, y: (scrollTop + viewportHeight / 2 - pad) / scale }
}

/** 把给定画布锚点重新放回视口中心所需的滚动位置。 */
export function scrollFromAnchor(anchor: { x: number; y: number }, zoom: number, viewportWidth: number, viewportHeight: number, pad: number): EditorScroll {
  return {
    left: Math.max(0, pad + anchor.x * zoom - viewportWidth / 2),
    top: Math.max(0, pad + anchor.y * zoom - viewportHeight / 2),
  }
}

/** 适配画布到视口的缩放比例。 */
export function fitZoom(canvasWidth: number, canvasHeight: number, viewportWidth: number, viewportHeight: number, pad: number): number {
  const availableWidth = Math.max(1, viewportWidth - pad * 2)
  const availableHeight = Math.max(1, viewportHeight - pad * 2)
  return Math.min(availableWidth / Math.max(1, canvasWidth), availableHeight / Math.max(1, canvasHeight))
}

// The workspace is session-only. Growing it never edits the saved page or
// translates existing objects. Keep whole ruler intervals for predictable sizes.
export function expandedSide(width:number,height:number,pad:number,scale:number,limit:number) {
  const extent = Math.max(width,height)-2*pad
  if (!(extent>0 && scale>0)) return 0
  return Math.min(limit, Math.ceil(extent / scale / 1000 - 1e-9)*1000)
}
