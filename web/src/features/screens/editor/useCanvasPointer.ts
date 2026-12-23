import { onUnmounted, ref, type Ref } from 'vue'
import { dragScroll } from '../../../shared/scene/model/sceneViewport'

type Point = { x: number; y: number }

export function useCanvasPointer(
  viewport: Ref<HTMLElement | null>,
  toScene: (x: number, y: number) => Point | null,
  syncScroll: () => void,
) {
  const pointer = ref<Point | null>(null)
  const panState = ref<(Point & { left: number; top: number; pointerId: number }) | null>(null)
  const spacePan = ref(false)
  let frame = 0
  let pending: Point | null = null

  function showPointer() {
    frame = 0
    const position = pending
    pending = null
    if (!position) return
    const point = toScene(position.x, position.y)
    if (!point) {
      pointer.value = null
      return
    }
    const x = Math.round(point.x)
    const y = Math.round(point.y)
    if (pointer.value?.x !== x || pointer.value.y !== y) pointer.value = { x, y }
  }

  function onCanvasMove(event: MouseEvent) {
    pending = { x: event.clientX, y: event.clientY }
    if (frame) return
    if (typeof requestAnimationFrame === 'function') frame = requestAnimationFrame(showPointer)
    else showPointer()
  }

  function clearPointer() {
    if (frame) cancelAnimationFrame(frame)
    frame = 0
    pending = null
    pointer.value = null
  }

  function panDown(event: PointerEvent) {
    const el = viewport.value
    if (!el || event.button !== 0 || panState.value) return
    event.preventDefault()
    el.setPointerCapture?.(event.pointerId)
    panState.value = {
      pointerId: event.pointerId, left: el.scrollLeft, top: el.scrollTop,
      x: event.clientX, y: event.clientY,
    }
  }

  function panMove(event: PointerEvent) {
    const state = panState.value
    const el = viewport.value
    if (!state || state.pointerId !== event.pointerId || !el) return
    const next = dragScroll(state.left, state.top, state.x, state.y, event.clientX, event.clientY)
    if (!next) return
    el.scrollLeft = next.left
    el.scrollTop = next.top
    syncScroll()
  }

  function panUp(event?: PointerEvent) {
    const state = panState.value
    if (!state || (event && state.pointerId !== event.pointerId)) return
    panState.value = null
    const el = viewport.value
    if (el?.hasPointerCapture?.(state.pointerId)) el.releasePointerCapture(state.pointerId)
  }

  function finishSpacePan() { spacePan.value = false }
  function interruptPan() {
    finishSpacePan()
    panUp()
  }

  onUnmounted(() => {
    interruptPan()
    clearPointer()
  })
  return { pointer, panState, spacePan, finishSpacePan, interruptPan, onCanvasMove, clearPointer, panDown, panMove, panUp }
}
