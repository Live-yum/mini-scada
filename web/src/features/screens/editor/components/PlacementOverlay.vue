<script setup lang="ts">
import { computed, ref, onBeforeUnmount } from 'vue'
import { clickOrigin, placeItems, type Placement, type Position } from '../editorPlacement'

const props=defineProps<{plan:Placement; startX?:number;startY?:number;width:number; height:number; zoom:number; marginX:number; marginY:number; snap:boolean; grid:number}>()
const emit=defineEmits<{place:[items:Record<string,any>[]]; cancel:[]}>()
const cursor=ref<Position>(), start=ref<Position>(), constrained=ref(false)
let active:number|undefined
let frame=0
let pending:PointerEvent|undefined
const overlay=ref<SVGSVGElement>()
function sample(event:MouseEvent){
  const box=overlay.value!.getBoundingClientRect()
  const step=props.snap&&!event.ctrlKey&&!event.metaKey?props.grid:1
  const bound=(value:number,max:number,margin:number)=>Math.min(max+margin,Math.max(-margin,Math.round(value/step)*step))
  return {x:(props.startX??0)+bound((event.clientX-box.left)/props.zoom,props.width,props.marginX),
    y:(props.startY??0)+bound((event.clientY-box.top)/props.zoom,props.height,props.marginY)}
}
const preview=computed(()=>{
  const p=cursor.value, anchor=start.value
  if(!p)return []
  const drag=anchor&&Math.hypot(p.x-anchor.x,p.y-anchor.y)*props.zoom>=3
  return placeItems(props.plan,drag?anchor!:clickOrigin(props.plan,anchor??p),drag?p:undefined,!!drag&&constrained.value)
})
function clearFrame(){
  if(frame)cancelAnimationFrame(frame)
  frame=0;pending=undefined
}
onBeforeUnmount(clearFrame)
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
  if(!e.dataTransfer?.types.includes('application/x-scada-item'))return
  e.preventDefault()
  e.dataTransfer.dropEffect='copy'
  cursor.value=sample(e)
  if(drop)emit('place',preview.value)
}
function lost(e:PointerEvent){if(active===e.pointerId)cancel()}
function leave(){if(active===undefined){clearFrame();cursor.value=undefined}}
function cancel(){clearFrame();active=undefined;emit('cancel')}
</script>
<template>
  <svg ref="overlay" class="placement-overlay" :width="width" :height="height" aria-label="绘图放置区"
    @dragover="drag($event)" @drop="drag($event,true)" @dragleave="leave"
    @pointerdown.stop.prevent="down" @pointermove.stop="move" @pointerup.stop="up"
    @pointerleave="leave" @pointercancel.stop="cancel" @lostpointercapture="lost" @contextmenu.stop.prevent="cancel">
    <!-- Keep the SVG origin at the document origin while accepting drops in the whole workspace. -->
    <rect :x="-marginX" :y="-marginY" :width="width+2*marginX" :height="height+2*marginY" fill="transparent"/>
    <g v-for="item in preview" :key="item.id" :transform="'translate('+(item.transform[4]-(startX??0))+' '+(item.transform[5]-(startY??0))+')'"
      :stroke="item.style?.stroke||'#1688e8'" :stroke-width="1.5/zoom" :fill="item.style?.fill||'none'">
      <ellipse v-if="item.type==='ellipse'" :cx="item.geometry.width/2" :cy="item.geometry.height/2" :rx="item.geometry.width/2" :ry="item.geometry.height/2"/>
      <component v-else-if="item.geometry.points" :is="item.geometry.closed?'polygon':'polyline'"
        :points="item.geometry.points.map((p:Position)=>p.x+','+p.y).join(' ')"/>
      <rect v-else :width="item.geometry.width" :height="item.geometry.height"
        :fill="item.type==='rect' ? item.style?.fill||'#409eff22' : '#409eff22'"/>
      <text v-if="item.type==='text'" stroke="none" :y="item.style?.fontSize||14" :font-size="item.style?.fontSize||14">{{item.geometry.text}}</text>
    </g>
  </svg>
</template>
<style scoped>
.placement-overlay{overflow:visible;position:absolute;inset:0;pointer-events:auto;touch-action:none;cursor:crosshair;user-select:none;z-index:5}
.placement-overlay g{pointer-events:none;opacity:.8}
</style>
