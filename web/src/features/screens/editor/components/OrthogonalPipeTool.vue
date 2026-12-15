<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watchEffect } from 'vue'
import type { PipePort, PipePortIndex } from '../pipePorts'
import type { AnchoredPipeWaypoint } from '../pipeTopology'
import { orthogonalPipePath, orthogonalPipeRoute, PIPE_WAYPOINT_LIMIT, type PipePoint } from '../../../../shared/scene/model/orthogonalPipe'

import { pipeShapes, type EditorToolLayer } from '../editorToolLayer'

const owner = Symbol('pipe')
const props = defineProps<{ layer:EditorToolLayer; zoom:number; startX?:number;startY?:number;width: number; height: number; mode?:'orthogonal'|'edge'|'flow'|'path'; ports?: PipePortIndex }>()
const emit = defineEmits<{ 'finish': [waypoints: AnchoredPipeWaypoint[]]; 'cancel': [] }>()
const overlay = ref<HTMLElement | null>(null)
const waypoints = ref<AnchoredPipeWaypoint[]>([])
const current = ref<PipePoint | null>(null), verticalFirst = ref(false)
const hoveredPort = ref<PipePort | null>(null)
const last = computed(() => waypoints.value.at(-1)?.point)
const connecting=computed(()=>props.mode==='flow'||props.mode==='edge')
const preview = computed(() => {
  const end = current.value
  const path = end && last.value && waypoints.value.length < PIPE_WAYPOINT_LIMIT && orthogonalPipeRoute(last.value, end, verticalFirst.value)
    ? [...waypoints.value, { point: end, verticalFirst: verticalFirst.value }]
    : waypoints.value
  return (props.mode==='path'||connecting.value?path.map(w=>w.point):orthogonalPipePath(path)) ?? []
})
watchEffect(() => {
  props.layer.show(owner, pipeShapes(preview.value, waypoints.value, hoveredPort.value, props.mode, props.zoom))
})
let opener: HTMLElement | null = null
onMounted(() => {
  if (document.activeElement instanceof HTMLElement) opener = document.activeElement
  overlay.value?.focus({ preventScroll: true })
})
onBeforeUnmount(() => {
  props.layer.clear(owner)
  if (document.activeElement === overlay.value) opener?.focus({ preventScroll: true })
})

function pointAt(event: PointerEvent): PipePoint | null {
  const bounds = overlay.value?.getBoundingClientRect()
  hoveredPort.value = null
  if (!bounds?.width || !bounds.height) return null
  const ox=props.startX??0,oy=props.startY??0
  const x = ox + props.width * (event.clientX - bounds.left) / bounds.width
  const y = oy + props.height * (event.clientY - bounds.top) / bounds.height
  if (x < ox || x > ox+props.width || y < oy || y > oy+props.height) return null
  const port = !event.ctrlKey && !event.metaKey ? props.ports?.nearest({ x,y },bounds.width/props.width,bounds.height/props.height,connecting.value?22:12) : null
  if (port && port.x >= ox && port.x <= ox+props.width && port.y >= oy && port.y <= oy+props.height) hoveredPort.value = port
  return hoveredPort.value ?? { x,y }
}
function track(event: PointerEvent) {
  verticalFirst.value = event.shiftKey
  current.value = pointAt(event)
}
function choose(event: PointerEvent) {
  if (event.button !== 0 || !event.isPrimary) return
  track(event)
  const end = current.value
  if (!end) return
  const port = hoveredPort.value
  const anchor = port ? { objectId: port.objectId, side: port.side } : undefined
  const point = { x: end.x, y: end.y }
  if(connecting.value){
    if(!anchor)return
    overlay.value?.setPointerCapture(event.pointerId)
    waypoints.value=[{point,verticalFirst:false,anchor}]
    return
  }
  if (!last.value) { waypoints.value = [{ point, verticalFirst: false, anchor }]; return }
  if (waypoints.value.length >= PIPE_WAYPOINT_LIMIT || !orthogonalPipeRoute(last.value, end, verticalFirst.value)) return
  const next = [...waypoints.value, { point, verticalFirst: verticalFirst.value, anchor }]
  if (event.altKey||props.mode==='path') waypoints.value = next
  else emit('finish', next)
}
function release(event:PointerEvent){
  if(!connecting.value||!event.isPrimary||!last.value)return
  const source=waypoints.value[0]
  track(event)
  const port=hoveredPort.value
  waypoints.value=[]
  if(!port||port.objectId===source.anchor?.objectId)return
  emit('finish',[source,{point:{x:port.x,y:port.y},verticalFirst:false,anchor:{objectId:port.objectId,side:port.side}}])
}
function finishPath(){
  if(props.mode==='path'&&waypoints.value.length>=2)emit('finish',waypoints.value)
}
function keydown(event: KeyboardEvent) {
  if (event.key === 'Escape') { event.preventDefault(); emit('cancel') }
  if (event.key === 'Shift') verticalFirst.value = true
  if (event.key === 'Backspace' && waypoints.value.length) {
    event.preventDefault()
    waypoints.value = waypoints.value.slice(0, -1)
  }
  if (event.key === 'Enter' && waypoints.value.length >= 2 && !event.repeat) {
    event.preventDefault()
    emit('finish', waypoints.value)
  }
}
</script>

<template>
  <div ref="overlay" class="pipe-tool-overlay" tabindex="-1"
       :data-waypoints="waypoints.length" :data-port="hoveredPort && [hoveredPort.x,hoveredPort.y].join(',')"
       :aria-description="preview.length ? '路径：'+preview.map(p=>p.x+','+p.y).join(' ') : undefined"
       :aria-label="connecting?'拖动连接两个节点':mode==='path'?'自由管道，双击结束':'画布直角管线工具'"
       @pointerup.stop="release" @pointercancel="emit('cancel')" @contextmenu.stop.prevent="emit('cancel')" @dblclick.stop.prevent="finishPath" @pointerdown.stop.prevent="choose"
       @pointermove="track" @pointerleave="current=null; hoveredPort=null" @keydown.stop="keydown"
       @keyup.stop="event => { if (event.key === 'Shift') verticalFirst = false }">
  </div>
</template>
<style scoped>
.pipe-tool-overlay{position:absolute;inset:0;z-index:2;pointer-events:auto;cursor:crosshair;touch-action:none;outline:none}
</style>
