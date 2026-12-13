<script setup lang="ts">
import {computed,ref,watch,onMounted,onBeforeUnmount} from 'vue'
import SceneCanvas from '../../shared/scene/renderer/SceneCanvas.vue'
import type {SceneClickPayload} from '../../shared/scene/renderer/sceneCanvas'
import {buildSceneModel,changedSamplePointIDs} from '../../shared/scene/model/sceneModel'
import type {SceneModel} from '../../shared/scene/model/sceneModel'
import {dragScroll,pinchZoom,readViewportSettings,touchDistance,zoomStep} from '../../shared/scene/model/sceneViewport'
type SceneSamples=Record<string,{value:unknown;quality:string}>
// model 是可选的共享模型：Runtime.vue 已在 scene/samples 变化时构建一次并经这个 prop
// 传入，组件直接复用（F-03：避免每帧重复构建并重置 SceneCanvas 的 delta 基线）。
// 未传 model 的独立使用/测试保留原来的组件内增量构建逻辑。
const props=defineProps<{scene:unknown;slug:string;version:string;samples:SceneSamples;model?:SceneModel|null}>()
const emit=defineEmits<{'point-select':[value:SceneClickPayload]}>()
// 组件内增量模型基线：scene 与 samples 都按不可变快照使用。只有值对象引用发生变化的
// 测点可能改变图元，因此把前后样本表的差异交给 buildSceneModel 做增量构建；场景引用
// 变化、samples 引用未变（无法比较）或首次构建时传 undefined 走全量构建。
let modelScene:unknown=null
let modelSamples:SceneSamples|null=null
const internalModel=computed<SceneModel|null>(()=>{
 const scene=props.scene, samples=props.samples
 const changed=modelScene===scene&&modelSamples!==null&&modelSamples!==samples?changedSamplePointIDs(modelSamples,samples):undefined
 const next=buildSceneModel(scene,samples,true,changed)
 modelScene=scene;modelSamples=samples
 return next
})
const model=computed<SceneModel|null>(()=>props.model!==undefined?props.model:internalModel.value)
const viewer=ref<HTMLElement|null>(null), zoom=ref(1)
const runtimeCanvas=ref<InstanceType<typeof SceneCanvas>|null>(null)
const fitOverride=ref<'contain'|'none'>()
const viewport=computed(()=>{
 const settings=readViewportSettings(props.scene&&typeof props.scene==='object'?(props.scene as {canvas?:unknown}).canvas:undefined)
 return fitOverride.value ? {...settings,fit:fitOverride.value,align:'center' as const} : settings
})
// SceneCanvas 内部的 .scene-wrap 才是实际溢出的滚动容器；.viewer 本身通常不滚动。
function scrollSurface():HTMLElement|null{
 const inner=viewer.value?.querySelector('.scene-wrap') as HTMLElement|null
 return inner||viewer.value
}
type PanStart={left:number;top:number;x:number;y:number;dx:number;dy:number}
let dragStart:PanStart|null=null
let mousePan:(PanStart & {pointerId:number})|null=null
let pinchStartDistance=0,pinchStartZoom=1
let suppressClickAfterPan=false
const mousePanning=ref(false)
const offset=ref({x:0,y:0})
const fullscreen=ref(false),notice=ref('')
const controlsOpen=ref(false)
const toolsVisible=ref(false)
let hideTools: ReturnType<typeof setTimeout> | undefined
function revealTools(event:PointerEvent){
 if(event.type==='pointermove' && (event.buttons || event.pointerType==='touch' || event.clientX<window.innerWidth-110 || event.clientY<window.innerHeight-96))return
 const bounds=(event.currentTarget as HTMLElement).getBoundingClientRect()
 if(bounds.right-event.clientX>110 || bounds.bottom-event.clientY>96)return
 toolsVisible.value=true
 clearTimeout(hideTools)
 hideTools=setTimeout(()=>{toolsVisible.value=false},2000)
}
const controlsToggle=ref<HTMLButtonElement|null>(null)
const viewerRoot=()=>viewer.value?.closest<HTMLElement>('.runtime')??viewer.value
type ViewSnapshot={zoom:number;fit:'contain'|'none'|undefined;offset:{x:number;y:number};left:number;top:number}
let beforeFullscreen:ViewSnapshot|null=null
let restoreFrame=0
function fullscreenChanged(){
 const wasFullscreen=fullscreen.value
 fullscreen.value=!!viewerRoot()&&document.fullscreenElement===viewerRoot()
 if(wasFullscreen&&!fullscreen.value&&beforeFullscreen){
  const saved=beforeFullscreen
  beforeFullscreen=null
  anchor=null
  zoom.value=saved.zoom;fitOverride.value=saved.fit;offset.value=saved.offset
  // Wait for the canvas renderer and its ResizeObserver to lay out the
  // normal viewport before restoring native scroll offsets (which clamp).
  if(restoreFrame)cancelAnimationFrame(restoreFrame)
  restoreFrame=requestAnimationFrame(()=>{
   restoreFrame=requestAnimationFrame(()=>{
    restoreFrame=0
    const surface=scrollSurface()
    if(surface){surface.scrollLeft=saved.left;surface.scrollTop=saved.top}
   })
  })
 }
}
function closeControls(){
 controlsOpen.value=false
 controlsToggle.value?.focus({preventScroll:true})
}
onMounted(()=>{if(typeof document!=='undefined')document.addEventListener?.('fullscreenchange',fullscreenChanged)})
onBeforeUnmount(()=>{
 clearTimeout(hideTools)
 if(typeof document!=='undefined')document.removeEventListener?.('fullscreenchange',fullscreenChanged)
 if(restoreFrame)cancelAnimationFrame(restoreFrame)
})
async function toggleFullscreen(){
 notice.value=''
 try{
  const root=viewerRoot()
  if(!root?.requestFullscreen)throw Error()
  if(document.fullscreenElement===root)await document.exitFullscreen()
  else {
   if(document.fullscreenElement)throw Error()
   const surface=scrollSurface()
   beforeFullscreen={zoom:zoom.value,fit:fitOverride.value,offset:{...offset.value},
    left:surface?.scrollLeft??0,top:surface?.scrollTop??0}
   await root.requestFullscreen()
  }
 }catch{if(!fullscreen.value)beforeFullscreen=null;notice.value='浏览器未允许全屏，请使用浏览器的全屏功能'}
}
let anchor:{x:number;y:number;u:number;v:number}|null=null
function changeZoom(value:number,x?:number,y?:number){
 if(value===zoom.value)return
 const box=viewer.value?.querySelector('.canvas')?.getBoundingClientRect()
 const surface=scrollSurface()
 if(box?.width&&box.height&&surface&&viewport.value.overflow==='auto'){
  const rect=surface.getBoundingClientRect()
  const px=x??rect.left+rect.width/2,py=y??rect.top+rect.height/2
  anchor={x:px,y:py,u:(px-box.left)/box.width,v:(py-box.top)/box.height}
 }
 zoom.value=value
}
function restoreAnchor(){
 const surface=scrollSurface(),box=viewer.value?.querySelector('.canvas')?.getBoundingClientRect()
 const point=anchor
 anchor=null
 if(!surface||!point||!box)return
 // The old translation is already in the bounding box. Each axis uses one
 // mechanism at a time, including when a fitting diagram becomes scrollable.
 const left=surface.scrollLeft+box.left-offset.value.x+point.u*box.width-point.x
 const top=surface.scrollTop+box.top-offset.value.y+point.v*box.height-point.y
 const scrollX=surface.scrollWidth>surface.clientWidth,scrollY=surface.scrollHeight>surface.clientHeight
 surface.scrollLeft=scrollX?left:0
 surface.scrollTop=scrollY?top:0
 // At the published scale a fitting axis returns to the configured alignment.
 // In particular, wheel zoom out must not carry a translation into a later resize.
 const home=Math.abs(zoom.value-1)<1e-8
 offset.value={
  x:scrollX||home?0:clampOffset(-left,surface.clientWidth),
  y:scrollY||home?0:clampOffset(-top,surface.clientHeight),
 }
}
function clampOffset(value:number,size:number){return Math.min(size/2,Math.max(-size/2,value))}
function resetView(fit?:'contain'|'none'){
 anchor=null
 offset.value={x:0,y:0}
 fitOverride.value=fit
 zoom.value=1
 const surface=scrollSurface()
 if(surface){surface.scrollLeft=0;surface.scrollTop=0}
}
function beginPan(x:number,y:number):PanStart|null{
 const surface=scrollSurface()
 if(!surface||viewport.value.overflow==='hidden')return null
 return {left:surface.scrollLeft,top:surface.scrollTop,x,y,dx:offset.value.x,dy:offset.value.y}
}
function pan(state:PanStart,x:number,y:number){
 const surface=scrollSurface()
 if(!surface||viewport.value.overflow==='hidden'||Math.hypot(x-state.x,y-state.y)<5&&!suppressClickAfterPan)return false
 const next=dragScroll(state.left,state.top,state.x,state.y,x,y)
 if(!next)return false
 if(!suppressClickAfterPan)runtimeCanvas.value?.cancelInteractions(true)
 suppressClickAfterPan=true
 surface.scrollLeft=next.left
 surface.scrollTop=next.top
 // If a drawing fits, allow the operator to move it away from a panel.
 // Keep a visible strip accessible. Overflowing axes use native scrollbars.
 offset.value={
  x:surface.scrollWidth<=surface.clientWidth?clampOffset(state.dx+x-state.x,surface.clientWidth):0,
  y:surface.scrollHeight<=surface.clientHeight?clampOffset(state.dy+y-state.y,surface.clientHeight):0,
 }
 return true
}
function beginInteraction(){
 // Keep suppression after the native click event: Leafer can defer a TAP
 // until after mouseup. Only a new genuine gesture re-arms the surface.
 if(suppressClickAfterPan)runtimeCanvas.value?.cancelInteractions(false)
 suppressClickAfterPan=false
}
function onMousePointerDown(event:PointerEvent){
 if(event.pointerType!=='mouse'||event.button!==0)return
 beginInteraction()
 const start=beginPan(event.clientX,event.clientY)
 if(start)mousePan={...start,pointerId:event.pointerId}
}
function onMousePointerMove(event:PointerEvent){
 const state=mousePan
 if(!state||state.pointerId!==event.pointerId)return
 if(!(event.buttons&1)){finishMousePointer(event);return}
 if(!pan(state,event.clientX,event.clientY))return
 if(!mousePanning.value){
  mousePanning.value=true
  try{viewer.value?.setPointerCapture?.(event.pointerId)}catch{/* pointer already released */}
 }
 if(event.cancelable)event.preventDefault()
}
function finishMousePointer(event:PointerEvent){
 if(mousePan?.pointerId!==event.pointerId)return
 mousePan=null
 mousePanning.value=false
}
function onClickCapture(event:MouseEvent){
 if(!suppressClickAfterPan)return
 event.preventDefault()
 event.stopPropagation()
}
function onTouchStart(event:TouchEvent){
 const [first,second]=Array.from(event.touches)
 if(second){
  runtimeCanvas.value?.cancelInteractions(true)
  pinchStartDistance=touchDistance(first,second);pinchStartZoom=zoom.value
  dragStart=null;suppressClickAfterPan=true
 }else if(first){
  beginInteraction()
  dragStart=beginPan(first.clientX,first.clientY)
 }
}
function onTouchMove(event:TouchEvent){
 const [first,second]=Array.from(event.touches)
 if(second){
  if(!pinchStartDistance){onTouchStart(event);return}
  if(event.cancelable)event.preventDefault()
  changeZoom(pinchZoom(pinchStartDistance,touchDistance(first,second),pinchStartZoom),
   (first.clientX+second.clientX)/2,(first.clientY+second.clientY)/2)
 }else if(first&&dragStart&&pan(dragStart,first.clientX,first.clientY)&&event.cancelable)event.preventDefault()
}
function onTouchEnd(event:TouchEvent){
 pinchStartDistance=0
 const touch=event.touches[0]
 dragStart=touch?beginPan(touch.clientX,touch.clientY):null
}
function onWheel(event:WheelEvent){
 if(!(event.ctrlKey||event.metaKey)||!event.deltaY)return
 if(event.cancelable)event.preventDefault()
 changeZoom(zoomStep(zoom.value,event.deltaY<0?1:-1),event.clientX,event.clientY)
}
watch(()=>[props.slug,props.version],()=>{
 pinchStartDistance=0;dragStart=null;mousePan=null;mousePanning.value=false;beginInteraction()
 beforeFullscreen=null
 if(restoreFrame){cancelAnimationFrame(restoreFrame);restoreFrame=0}
 controlsOpen.value=false;notice.value=''
 resetView()
})
</script>
<template>
 <div v-if="!model" class="scene-empty" role="alert">画面格式无效，无法显示。</div>
 <section v-else class="runtime-scene" @pointermove.passive="revealTools" @pointerup.passive="revealTools" aria-label="组态画面区域" :data-zoom="zoom" :data-fit="viewport.fit">
  <div v-if="model.truncated||model.issues.length" class="scene-diagnostics" role="status">
   <p v-if="model.truncated">画面超过 10000 个对象，仅显示前 10000 个。</p>
   <p v-if="model.issues.length">画面存在提示：{{model.issues.slice(0,5).join('、')}}{{model.issues.length>5?`（另有 ${model.issues.length-5} 项）`:''}}。请核对相关图元。</p>
  </div>
  <div ref="viewer" class="viewer" :class="{'mouse-panning':mousePanning}" @pointerdown="onMousePointerDown" @pointermove="onMousePointerMove" @pointerup="finishMousePointer" @pointercancel="finishMousePointer" @lostpointercapture="finishMousePointer" @click.capture="onClickCapture" @touchstart="onTouchStart" @touchmove="onTouchMove" @touchend="onTouchEnd" @touchcancel="onTouchEnd" @wheel="onWheel">
   <SceneCanvas ref="runtimeCanvas" :model="model" :asset-scope="{kind:'runtime',key:slug,version}" :zoom="zoom" :viewport="viewport" label="组态画面" interactive @viewport-change="restoreAnchor" :style="{translate:offset.x+'px '+offset.y+'px'}" @point-select="!suppressClickAfterPan&&emit('point-select',$event)"  />
  </div>
  <div class="view-controls" :class="{'controls-open':controlsOpen,'tools-visible':toolsVisible}" @keydown.esc.stop="closeControls">
   <button ref="controlsToggle" type="button" class="view-toggle" aria-label="视图工具" aria-controls="runtime-view-tools" :aria-expanded="controlsOpen"
     :title="controlsOpen?'收起视图工具':'展开视图工具'" @click="controlsOpen=!controlsOpen">
     <svg width="17" height="17" viewBox="0 0 18 18" fill="none" stroke="currentColor" aria-hidden="true"><path d="M3 6V3h3m6 0h3v3m0 6v3h-3m-6 0H3v-3m3-3h6m-3-3v6"/></svg>
   </button>
   <div v-show="controlsOpen" class="view-tools" id="runtime-view-tools" role="group" aria-label="运行视图控制">
    <button type="button" aria-label="缩小" title="缩小" @click="changeZoom(zoomStep(zoom,-1))">−</button>
    <button type="button" aria-label="恢复发布视图" title="恢复发布视图" @click="resetView()">{{Math.round(zoom*100)}}%</button>
    <button type="button" aria-label="放大" title="放大" @click="changeZoom(zoomStep(zoom,1))">＋</button>
    <button type="button" title="完整显示并居中" @click="resetView('contain')">适配</button>
    <button type="button" title="按图纸原始尺寸显示" @click="resetView('none')">原寸</button>
    <button type="button" @click="toggleFullscreen">{{fullscreen?'退出全屏':'全屏'}}</button>
   </div>
   <span v-if="notice" role="status">{{notice}}</span>
  </div>
 </section>
</template>
<style scoped>
.runtime-scene{position:absolute;inset:0;min-width:0;min-height:0}
.viewer{width:100%;height:100%;min-height:0;overflow:hidden;touch-action:none;cursor:grab;user-select:none;-webkit-user-select:none}.viewer.mouse-panning{cursor:grabbing}
.scene-empty{padding:16px;color:#a52f2f;background:#fff}
.scene-diagnostics{position:absolute;top:8px;right:8px;z-index:3;max-width:min(600px,calc(100% - 16px));padding:8px 12px;background:var(--c-warn-soft);color:#8a6410;border:1px solid #f3d19e;font-size:13px;pointer-events:none}
.view-controls{position:absolute;right:14px;bottom:14px;z-index:4;display:flex;align-items:center;gap:2px;padding:3px;border:1px solid #ffffff42;background:#262f3eed;border-radius:4px;box-shadow:0 2px 8px #13223830;opacity:0;pointer-events:none;transition:opacity .15s}
.view-controls.tools-visible,.view-controls:hover,.view-controls:has(:focus-visible),.view-controls.controls-open{opacity:1;pointer-events:auto}
.view-tools{display:flex;align-items:center;gap:2px}
.view-controls .view-toggle{order:1;display:grid;place-items:center;padding:0}
.view-controls.controls-open .view-toggle{border-left:1px solid #ffffff42;border-radius:0}
.view-controls button{height:30px;min-width:32px;padding:0 8px;border:0;background:transparent;color:white;font:500 13px var(--font);font-variant-numeric:tabular-nums;border-radius:3px;cursor:pointer}
.view-controls button:hover,.view-controls button:focus-visible{background:#1890ff}
.view-controls span{position:absolute;right:0;bottom:100%;background:#262f3e;color:white;width:max-content;padding:6px}
@media(pointer:coarse){.view-controls button{height:40px;min-width:40px}.view-controls.tools-visible{opacity:.95}}
</style>
