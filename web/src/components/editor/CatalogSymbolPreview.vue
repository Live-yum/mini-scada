<script lang="ts">
// A grid may mount many symbols at once. One observer, window listener and
// font listener per grid lifetime; none of the tiles starts a Leafer App.
let scratch: import('leafer-ui').Canvas | undefined
type PreviewDraw = (width: number, height: number, font: string) => void
const active = new Map<Element, PreviewDraw>()
let resize: ResizeObserver | undefined
let frame = 0
function scheduleAll() {
  if (frame || !active.size) return
  frame = requestAnimationFrame(() => {
    frame = 0
    // Read dimensions together before adding or replacing any canvases.
    const batch = Array.from(active, ([host, draw]) =>
      ({draw, width: host.clientWidth, height: host.clientHeight, font: getComputedStyle(host).fontFamily}))
    for (const tile of batch) tile.draw(tile.width, tile.height, tile.font)
  })
}
function observe(host: HTMLElement, draw: PreviewDraw) {
  if (!active.size) {
    if (typeof ResizeObserver !== 'undefined') {
      resize = new ResizeObserver(entries => {
        const batch = entries.map(({target, contentRect}) => ({
          draw: active.get(target), rect: contentRect, font: getComputedStyle(target).fontFamily,
        }))
        for (const tile of batch) tile.draw?.(tile.rect.width, tile.rect.height, tile.font)
      })
    }
    window.addEventListener('resize', scheduleAll)
    document.fonts?.addEventListener?.('loadingdone', scheduleAll)
  }
  active.set(host, draw)
  if (resize) resize.observe(host)
  else scheduleAll()
  return () => {
    active.delete(host)
    resize?.unobserve(host)
    if (active.size) return
    resize?.disconnect()
    resize = undefined
    scratch?.destroy()
    scratch = undefined
    window.removeEventListener('resize', scheduleAll)
    document.fonts?.removeEventListener?.('loadingdone', scheduleAll)
    if (frame) cancelAnimationFrame(frame)
    frame = 0
  }
}
</script>

<script setup lang="ts">
import {onBeforeUnmount, onMounted, ref, watch} from 'vue'
import type {EditorPresetPrimitive} from './editorPresets'
import {paintMinimap} from './paintMinimap'
import {projectCatalog} from './projectCatalog'

const props = defineProps<{objects: EditorPresetPrimitive[]}>()
const host = ref<HTMLCanvasElement | null>(null)
let detach: (() => void) | undefined
let destroyed = false

function unavailable(el: HTMLCanvasElement) {
  el.width = el.height = 32
  const ctx = el.getContext('2d')
  if (!ctx) return
  ctx.fillStyle = '#738293'
  ctx.font = '24px sans-serif'
  ctx.fillText('◇',4,24)
}
onMounted(async () => {
  if (typeof HTMLCanvasElement === 'undefined' || !host.value?.getContext) return
  try {
    const engine = await import('leafer-ui')
    if (destroyed || !host.value) return
    detach = observe(host.value, (width, height, font) => {
      const el = host.value
      if (destroyed || !el || width < 1 || height < 1) return
      const scale = Math.min(1, 512 / width, 256 / height)
      const w = Math.max(1, Math.round(width * scale)), h = Math.max(1, Math.round(height * scale))
      const dpr = Math.min(2, Math.max(1, window.devicePixelRatio || 1))
      try {
        // Only the raster remains on each button. All symbol projection and
        // paint passes share one detached Leafer Canvas with no interaction tree.
        if (!scratch || scratch.width !== w || scratch.height !== h || scratch.pixelRatio !== dpr) {
          scratch?.destroy()
          scratch = undefined
          scratch = new engine.Canvas({width:w, height:h, pixelRatio:dpr, hittable:false, contextSettings:{alpha:true}})
        }
        const canvas = scratch.canvas?.view
        const ctx = el.getContext('2d')
        if (!(canvas instanceof HTMLCanvasElement) || !ctx) throw Error('Missing preview canvas')
        const {shapes, box} = projectCatalog(props.objects, w, h)
        paintMinimap(scratch, canvas, shapes, box,
          {line:'transparent', strong:'transparent', font:font || 'sans-serif'})
        if (el.width !== canvas.width) el.width = canvas.width
        if (el.height !== canvas.height) el.height = canvas.height
        ctx.globalCompositeOperation = 'copy'
        ctx.drawImage(canvas, 0, 0)
      } catch { unavailable(el) }
    })
  } catch {
    if (!destroyed && host.value) unavailable(host.value)
  }
})
// The parameter form creates a fresh, validated array for each edit.
watch(() => props.objects, () => {
  const el = host.value
  if (el) active.get(el)?.(el.clientWidth, el.clientHeight, getComputedStyle(el).fontFamily)
}, {flush:'post'})
onBeforeUnmount(() => { destroyed = true; detach?.() })
</script>

<template>
  <canvas ref="host" class="catalog-drawing" width="1" height="1" aria-hidden="true" />
</template>

<style scoped>
.catalog-drawing{display:block;pointer-events:none;overflow:hidden}
</style>
