<script setup lang="ts">
import {computed, onBeforeUnmount, ref} from 'vue'
import {composeWorldMatrix} from '../../shared/scene/model/sceneMatrix'
type Obj=Record<string,any>
type Rect={x:number;y:number;width:number;height:number}
const props=withDefaults(defineProps<{scene:unknown;workspaceSize?:{width:number;height:number;x?:number;y?:number};maxWidth?:number;maxHeight?:number;view?:Rect|null;interactive?:boolean;thumbnail?:boolean;label?:string}>(),{maxWidth:280,maxHeight:150,view:null,interactive:false,label:'画面缩略预览'})
const emit=defineEmits<{locate:[point:{x:number;y:number}]}>()
const record=(value:unknown):Obj=>value!==null&&typeof value==='object'&&!Array.isArray(value)?value as Obj:{}
const num=(value:unknown,fallback=0)=>typeof value==='number'&&Number.isFinite(value)&&Math.abs(value)<=100000?value:fallback
const safeColor=(value:unknown)=>{if(typeof value!=='string')return undefined;return /^#(?:[0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/i.test(value)||value==='black'||value==='white'||value==='transparent'?value:undefined}
const scene=computed(()=>record(props.scene))
const canvas=computed(()=>record(scene.value.canvas))
const background=computed(()=>{
 const value=typeof canvas.value.background==='string'?canvas.value.background.trim().toLowerCase():''
 return value==='none'?'none':safeColor(value)??'var(--c-panel-2)'
})
const width=computed(()=>Math.max(1,props.workspaceSize?.width??num(canvas.value.width,320)))
const height=computed(()=>Math.max(1,props.workspaceSize?.height??num(canvas.value.height,240)))
const size=computed(()=>{const scale=Math.min(props.maxWidth/width.value,props.maxHeight/height.value,1);return {width:Math.max(1,Math.round(width.value*scale)),height:Math.max(1,Math.round(height.value*scale))}})
const layerIndex=computed(()=>{const map=new Map<string,number>();const layers=Array.isArray(scene.value.layers)?scene.value.layers:[];layers.forEach((raw:unknown,index:number)=>{const layer=record(raw);if(typeof layer.id==='string')map.set(layer.id,index)});return map})
const layerVisible=computed(()=>{const map=new Map<string,boolean>();const layers=Array.isArray(scene.value.layers)?scene.value.layers:[];for(const raw of layers){const layer=record(raw);if(typeof layer.id==='string')map.set(layer.id,layer.visible!==false)}return map})
type MiniShape={key:number;kind:'rect'|'ellipse'|'text'|'polyline'|'polygon'|'image';x:number;y:number;width:number;height:number;matrix:string;fill?:string;stroke?:string;strokeWidth:number;text?:string;fontSize?:number;points?:string}
const shapes=computed(()=>{
 const objects=Array.isArray(scene.value.objects)?scene.value.objects.map(record):[]
 const byID=new Map<string,Obj>()
 for(const object of objects){if(typeof object.id==='string')byID.set(object.id,object)}
 const hidden=(object:Obj)=>object.visible===false||layerVisible.value.get(String(object.layerId))===false
 const matrixFor=(object:Obj)=>{
  if(hidden(object))return null
  const ancestors:unknown[]=[], seen=new Set([object.id])
  for(let cursor=object;typeof cursor.parentId==='string';){
   const id=cursor.parentId
   const parent=byID.get(id)
   if(!parent||hidden(parent)||seen.has(id)||ancestors.length>=32)return null
   seen.add(id);ancestors.push(parent.transform);cursor=parent
  }
  const matrix=composeWorldMatrix(object.transform,ancestors)
  return matrix?'matrix('+matrix.join(' ')+')':null
 }
 const sorted=[...objects].sort((a,b)=>num(layerIndex.value.get(String(a.layerId))??0)-num(layerIndex.value.get(String(b.layerId))??0)||num(a.z)-num(b.z))
 const list:MiniShape[]=[]
 for(const object of sorted){
  const type=String(object.type)
  if(type!=='rect'&&type!=='ellipse'&&type!=='text'&&type!=='polyline'&&type!=='image')continue
  const matrix=matrixFor(object)
  if(!matrix)continue
  const geometry=record(object.geometry),style=record(object.style)
  const shapeWidth=Math.max(0,num(geometry.width,0)),shapeHeight=Math.max(0,num(geometry.height,0))
  if(shapeWidth<=0&&shapeHeight<=0)continue
  const strokeWidth=Math.max(0.5,num(style.strokeWidth,1))
  const common={x:0,y:0,width:shapeWidth,height:shapeHeight,matrix,fill:safeColor(style.fill),stroke:safeColor(style.stroke),strokeWidth}
  if(type==='image'){list.push({key:list.length,kind:'image',x:0,y:0,width:shapeWidth,height:shapeHeight,matrix,fill:undefined,stroke:undefined,strokeWidth:0});continue}
  if(type==='text'){list.push({key:list.length,kind:'text',x:0,y:0,width:shapeWidth,height:shapeHeight,matrix,fill:safeColor(style.fill)||'#2b3646',stroke:undefined,strokeWidth:0,text:(typeof geometry.text==='string'?geometry.text:'').slice(0,40),fontSize:Math.max(1,Math.min(512,num(style.fontSize,20)))}) ;continue}
  if(type==='polyline'){
   const raw=Array.isArray(geometry.points)?geometry.points:[]
   const points:string[]=[]
   for(const point of raw.slice(0,1000)){const px=num(record(point).x),py=num(record(point).y);points.push(px+','+py)}
   if(points.length<2)continue
   const closed=geometry.closed===true
   list.push({key:list.length,kind:closed?'polygon':'polyline',x:0,y:0,width:shapeWidth,height:shapeHeight,matrix,fill:closed?safeColor(style.fill):undefined,stroke:safeColor(style.stroke)||'#476b86',strokeWidth,points:points.join(' ')})
   continue
  }
  list.push({key:list.length,kind:type==='ellipse'?'ellipse':'rect',...common})
 }
 return props.interactive ? list : list.slice(0,400)
})
const ox=computed(()=>props.workspaceSize?.x??0)
const oy=computed(()=>props.workspaceSize?.y??0)
const viewRect=computed(()=>{const view=props.view;if(!view)return null;const left=Math.max(0,Math.min(width.value,view.x-ox.value));const top=Math.max(0,Math.min(height.value,view.y-oy.value));const right=Math.max(0,Math.min(width.value,view.x-ox.value+view.width));const bottom=Math.max(0,Math.min(height.value,view.y-oy.value+view.height));if(right<=left||bottom<=top)return null;return {x:left,y:top,width:right-left,height:bottom-top}})
// Keep the point grabbed within the viewport under the pointer until release.
let gesture:{id:number; box:DOMRect; dx:number; dy:number}|undefined
const dragging=ref(false)
let frame=0
let pending:{x:number;y:number}|undefined
function flush(){
  frame=0
  if(pending)emit('locate',pending)
  pending=undefined
}
function move(event:PointerEvent){
  if(!gesture||gesture.id!==event.pointerId)return
  const {box,dx,dy}=gesture
  const x=(event.clientX-box.left)*width.value/box.width+dx
  const y=(event.clientY-box.top)*height.value/box.height+dy
  pending={x:ox.value+Math.max(0,Math.min(width.value,x)),y:oy.value+Math.max(0,Math.min(height.value,y))}
  if(!frame)frame=requestAnimationFrame(flush)
}
function begin(event:PointerEvent){
  if(!props.interactive||gesture||event.button!==0)return
  const svg=event.currentTarget as SVGSVGElement
  const box=svg.getBoundingClientRect()
  if(!box.width||!box.height)return
  event.preventDefault()
  const x=(event.clientX-box.left)*width.value/box.width
  const y=(event.clientY-box.top)*height.value/box.height
  const v=viewRect.value
  const inside=v&&x>=v.x&&x<=v.x+v.width&&y>=v.y&&y<=v.y+v.height
  const origin=props.view
  gesture={id:event.pointerId,box,dx:inside&&origin?origin.x-ox.value+origin.width/2-x:0,dy:inside&&origin?origin.y-oy.value+origin.height/2-y:0}
  svg.setPointerCapture(event.pointerId)
  dragging.value=true
  if(!inside)move(event)
}
function cancel(event?:PointerEvent){
  if(event&&event.pointerId!==gesture?.id)return
  if(frame)cancelAnimationFrame(frame)
  frame=0;pending=undefined;gesture=undefined;dragging.value=false
}
function end(event:PointerEvent){
  if(event.pointerId!==gesture?.id)return
  move(event)
  if(frame)cancelAnimationFrame(frame)
  flush()
  cancel()
}
onBeforeUnmount(cancel)
</script>
<template>
 <div class="minimap" :class="{interactive,dragging,thumbnail}" :style="thumbnail?undefined:{width:size.width+'px',height:size.height+'px'}" :title="label">
  <svg :viewBox="'0 0 '+width+' '+height" :preserveAspectRatio="thumbnail?'xMidYMid meet':'none'" role="img" :aria-label="label" @pointerdown="begin" @pointermove="move" @pointerup="end" @pointercancel="cancel" @lostpointercapture="cancel">
   <rect class="mini-bg" x="0" y="0" :width="width" :height="height" :fill="background"/>
   <g v-memo="[shapes,ox,oy]" :transform="'translate('+(-ox)+' '+(-oy)+')'" pointer-events="none">
   <g v-for="shape in shapes" :key="shape.key" :transform="shape.matrix">
    <rect v-if="shape.kind==='rect'" class="mini-shape" :x="shape.x" :y="shape.y" :width="shape.width" :height="shape.height" :fill="shape.fill" :stroke="shape.stroke" :stroke-width="shape.strokeWidth"/>
    <ellipse v-else-if="shape.kind==='ellipse'" class="mini-shape" :cx="shape.x+shape.width/2" :cy="shape.y+shape.height/2" :rx="shape.width/2" :ry="shape.height/2" :fill="shape.fill" :stroke="shape.stroke" :stroke-width="shape.strokeWidth"/>
    <text v-else-if="shape.kind==='text'" class="mini-text" :x="shape.x" :y="shape.y+Number(shape.fontSize||12)" :font-size="shape.fontSize" :fill="shape.fill">{{shape.text}}</text>
    <polygon v-else-if="shape.kind==='polygon'" class="mini-shape" :points="shape.points" :fill="shape.fill" :stroke="shape.stroke" :stroke-width="shape.strokeWidth"/>
    <polyline v-else-if="shape.kind==='polyline'" class="mini-shape" :points="shape.points" fill="none" :stroke="shape.stroke" :stroke-width="shape.strokeWidth"/>
    <rect v-else class="mini-image" :x="shape.x" :y="shape.y" :width="shape.width" :height="shape.height"/>
   </g>
   </g>
   <rect v-if="viewRect" class="mini-view" :x="viewRect.x" :y="viewRect.y" :width="viewRect.width" :height="viewRect.height"/>
  </svg>
 </div>
</template>
<style scoped>
.minimap{position:relative;flex:none;overflow:hidden;background:var(--c-panel);border:1px solid var(--c-line);border-radius:var(--radius)}
.minimap.thumbnail{width:100%;height:100%;border:0;border-radius:0;background:transparent}
.minimap.interactive{cursor:crosshair}
.minimap svg{display:block;width:100%;height:100%}
.mini-shape{vector-effect:non-scaling-stroke}
.mini-image{fill:var(--c-line);stroke:var(--c-line-strong);vector-effect:non-scaling-stroke}
.mini-text{font-family:var(--font)}
.mini-view{fill:rgba(24,144,255,0.16);stroke:var(--c-primary);stroke-width:1.5;vector-effect:non-scaling-stroke}
.interactive svg{touch-action:none;user-select:none}
.interactive .mini-view{cursor:grab}
.interactive.dragging svg,.interactive.dragging .mini-view{cursor:grabbing}

</style>
