<script setup lang="ts">
import { computed, ref, onBeforeUnmount, watchEffect } from 'vue'
import { clickOrigin, placeItems, type Placement, type Position } from '../editorPlacement'

import { placementShapes, type EditorToolLayer } from '../editorToolLayer'

const props=defineProps<{layer:EditorToolLayer;plan:Placement; startX?:number;startY?:number;width:number; height:number; zoom:number; marginX:number; marginY:number; snap:boolean; grid:number}>()
const emit=defineEmits<{place:[items:Record<string,any>[]]; cancel:[]}>()
const cursor=ref<Position>(), start=ref<Position>(), constrained=ref(false)
let active:number|undefined
let frame=0
let pending:PointerEvent|undefined
const overlay=ref<HTMLDivElement>()
const owner=Symbol('placement')
function sample(event:MouseEvent){
  const box=overlay.value!.getBoundingClientRect()
  const step=props.snap&&!event.ctrlKey&&!event.metaKey?props.grid:1
  const bound=(value:number,max:number,margin:number)=>Math.min(max+margin,Math.max(-margin,Math.round(value/step)*step))
  return {x:(props.startX??0)+bound((event.clientX-box.left)/props.zoom,props.width,props.marginX),
    y:(props.startY??0)+bound((event.clientY-box.top)/props.zoom,props.height,props.marginY)}
}
const dragging=computed(()=>!!start.value && !!cursor.value &&
  Math.hypot(cursor.value.x-start.value.x,cursor.value.y-start.value.y)*props.zoom>=3)
const preview=computed(()=>{
  const p=cursor.value, anchor=start.value
  if(!p)return []
  return dragging.value ? placeItems(props.plan,anchor!,p,constrained.value)
    : placeItems(props.plan,clickOrigin(props.plan,anchor??p))
})
// Hover and a click below the drag threshold translate the same retained
// group. Only a resize needs fresh geometry. Commit still uses placeItems.
const original=computed(()=>placementShapes(props.plan.items,props.zoom))
watchEffect(()=>{
  if(!cursor.value){props.layer.clear(owner);return}
  if(dragging.value){props.layer.show(owner,placementShapes(preview.value,props.zoom));return}
  const p=clickOrigin(props.plan,start.value??cursor.value)
  props.layer.show(owner,original.value,p.x-props.plan.origin.x,p.y-props.plan.origin.y)
})
function clearFrame(){
  if(frame)cancelAnimationFrame(frame)
  frame=0;pending=undefined
}
onBeforeUnmount(()=>{clearFrame();props.layer.clear(owner)})
function down(e:PointerEvent){
  if(active!==undefined||e.button!==0)return
  clearFrame()
  constrained.value=e.shiftKey
  active=e.pointerId
  overlay.value!.setPointerCapture(active)
  start.value=cursor.value=sample(e)
}
function move(e:PointerEvent){
  if(active!==undefined&&active!==e.pointerId)return
  pending=e
  if(!frame)frame=requestAnimationFrame(()=>{
    frame=0
    if(pending){cursor.value=sample(pending);constrained.value=pending.shiftKey}
  })
}
function up(e:PointerEvent){
  if(active!==e.pointerId)return
  clearFrame()
  active=undefined
  cursor.value=sample(e);constrained.value=e.shiftKey
  emit('place',preview.value)
}
function drag(e:DragEvent,drop=false){
  const mime='application/x-scada-item'
  if(!e.dataTransfer?.types.includes(mime))return
  e.preventDefault()
  // Dragover cannot read the protected payload. The completed gesture must
  // still match the armed catalog key; an old drag cannot place a newer plan.
  if(drop&&e.dataTransfer.getData(mime)!==props.plan.key){leave();return}
  e.dataTransfer.dropEffect='copy'
  cursor.value=sample(e)
  if(drop)emit('place',preview.value)
}
function lost(e:PointerEvent){if(active===e.pointerId)cancel()}
function leave(){if(active===undefined){clearFrame();cursor.value=undefined}}
function cancel(){clearFrame();active=undefined;emit('cancel')}
</script>
<template>
  <div ref="overlay" role="group" class="placement-overlay" :style="{width:width+'px',height:height+'px'}" aria-label="绘图放置区"
    @dragover="drag($event)" @drop="drag($event,true)" @dragleave="leave"
    @pointerdown.stop.prevent="down" @pointermove.stop="move" @pointerup.stop="up"
    @pointerleave="leave" @pointercancel.stop="cancel" @lostpointercapture="lost" @contextmenu.stop.prevent="cancel">
    <!-- Expand pointer capture into the editable margin without changing the origin. -->
    <span aria-hidden="true" :style="{position:'absolute',inset:(-marginY)+'px '+(-marginX)+'px'}"/>
  </div>
</template>
<style scoped>
.placement-overlay{overflow:visible;position:absolute;inset:0;pointer-events:auto;touch-action:none;cursor:crosshair;user-select:none;z-index:5}
</style>
