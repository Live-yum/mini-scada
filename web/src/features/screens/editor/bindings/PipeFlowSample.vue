<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Canvas } from 'leafer-ui'
import { PIPE_FLOW_CYCLE } from '../../../../shared/scene/model/pipeFlow'
import { toolPalette } from '../editorToolLayer'

const props = defineProps<{ path: string; color: string; moving: boolean; backward: boolean }>()
const host = ref<HTMLElement>()
const failed = ref(false)
const width = 224, height = 44, phases = PIPE_FLOW_CYCLE
const stripStyle = {
  '--strip': (phases + 1) * 100 + '%',
  '--steps': String(phases),
  '--travel': (-100 * phases / (phases + 1)) + '%',
}
let surface: Canvas | undefined
let disposed = false

function release() {
  host.value?.replaceChildren()
  surface?.destroy()
  surface = undefined
}

// Rasterize only when the shape or colors change. The final frame repeats
// phase zero so reverse playback starts at the same position. No JS timer,
// pointer tree or second Leafer application runs while the preview animates.
function paint() {
  if (!surface || disposed) return
  try {
    const path = new Path2D(props.path)
    const ctx = surface.context, dpr = surface.pixelRatio ?? 1
    for (let i = 0; i <= phases; i++) {
      ctx.save()
      try {
        ctx.setTransform(dpr, 0, 0, dpr, 0, dpr * i * height)
        ctx.clearRect(0, 0, width, height)
        ctx.beginPath()
        ctx.rect(0, 0, width, height)
        ctx.clip()
        ctx.lineJoin = ctx.lineCap = 'round'
        ctx.lineWidth = 7
        ctx.strokeStyle = toolPalette.value.muted
        ctx.stroke(path)
        ctx.lineCap = 'butt'
        ctx.lineWidth = 5
        ctx.strokeStyle = props.color
        ctx.setLineDash([8, 4])
        ctx.lineDashOffset = -(i % phases)
        ctx.stroke(path)
      } finally {
        ctx.restore()
      }
    }
    surface.paint()
  } catch {
    release()
    failed.value = true
  }
}

watch([() => props.path, () => props.color, toolPalette], paint, { flush: 'post' })
onMounted(async () => {
  if (!host.value?.replaceChildren || typeof HTMLCanvasElement === 'undefined') return
  try {
    const { Canvas } = await import('leafer-ui')
    if (disposed || !host.value) return
    // Integer DPR keeps the 13 phases pixel-aligned even at fractional
    // browser zoom. The largest allocation is 448 × 1144, under 2 MiB RGBA.
    const pixelRatio = Math.max(1, Math.min(2, Math.ceil(window.devicePixelRatio || 1)))
    surface = new Canvas({ width, height: height * (phases + 1), pixelRatio,
      hittable: false, contextSettings: { alpha: true } })
    const node = surface.canvas?.view
    if (!(node instanceof HTMLCanvasElement)) throw Error('Missing flow preview')
    Object.assign(node.style, { width: '100%', height: '100%', display: 'block' })
    host.value.replaceChildren(node)
    paint()
  } catch {
    release()
    failed.value = true
  }
})
onBeforeUnmount(() => { disposed = true; release() })
</script>

<template>
  <small v-if="failed" role="status">无法绘制临时预览，草稿未改变。</small>
  <div v-else class="flow-window" role="img" aria-label="使用模拟正向信号的管道" :style="stripStyle">
    <div ref="host" class="flow-strip" :class="{moving, backward}" aria-hidden="true"></div>
  </div>
</template>

<style scoped>
.flow-window{position:relative;width:min(100%,285px);aspect-ratio:224/44;overflow:hidden;margin-inline:auto;pointer-events:none}
.flow-strip{position:absolute;left:0;top:0;width:100%;height:var(--strip);animation:flow-preview var(--period) steps(var(--steps),end) infinite paused}
.flow-strip.moving{animation-play-state:running}
.flow-strip.backward{animation-direction:reverse}
@keyframes flow-preview{to{transform:translateY(var(--travel))}}
@media(prefers-reduced-motion:reduce){.flow-strip{animation:none}}
</style>
