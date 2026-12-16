<script setup lang="ts">
import {computed,nextTick,onBeforeUnmount,onMounted,ref,watch} from 'vue'
import {bridgeRoot,bridgeSameFrame,bridgePaintTiming} from '../../../local-diagnostics/cohortBridge'
import {createSceneAnimations} from './sceneAnimations'
import {createSceneMotionPolicy} from './sceneMotionPolicy'
import {createSceneSpin} from './sceneSpin'
import {applyRuntimeObjectPatch,applySceneModel,createSceneState} from './sceneCanvas'
import {rasterWindow,canvasPixelRatio,clampZoom,layoutSceneViewport,type SceneViewportSettings} from '../model/sceneViewport'
import {watchSceneFonts} from '../model/sceneFont'
import {createImageAssets} from '../assets/imageAssets'
import type {AssetScope} from '../assets/imageAssets'
import type {PointHandler,SceneClickPayload} from './sceneCanvas'
import {nativeRuntimeViewportSlots,viewportSlots} from '../model/sceneModel'
import type {SceneModel,SceneShape} from '../model/sceneModel'
import type {RuntimeObjectPatch} from '../model/runtimePatch'
import {createRuntimePatchQueue} from './runtimePatchQueue'
import {runtimeVectorBatch,type RuntimeVectorBatch} from './runtimeVectorBatch'

const props=defineProps<{model:SceneModel;label:string;interactive?:boolean;assetScope?:AssetScope;zoom?:number;viewport?:SceneViewportSettings}>()
const emit=defineEmits<{'viewport-change':[];'point-select':[value:SceneClickPayload]}>()
const raster=ref<HTMLElement|null>(null)
const screenDensity=()=>typeof window==='undefined'?1:Math.max(1,window.devicePixelRatio||1)
let scrollWindow: {width:number;height:number;left:number;top:number;x:number;y:number}|null=null
function onScroll(event:Event){
 const previous=scrollWindow
 if(!previous||raf)return
 const surface=event.currentTarget as HTMLElement
 const next=rasterWindow(previous.width,previous.height,surface.clientWidth,surface.clientHeight,
   surface.scrollLeft-previous.left,surface.scrollTop-previous.top,screenDensity())
 if(next.x!==previous.x||next.y!==previous.y)schedule()
}
const host=ref<HTMLElement|null>(null), error=ref(''), imageMissing=ref(false), imageIntegrityMissing=ref(false), densityLimited=ref(false)
let imageURLs:Record<string,string>={}
function changedImages(before:Record<string,string>|undefined,after:Record<string,string>):Set<string>{
 const hashes=new Set<string>()
 if(before===after)return hashes
 for(const hash of Object.keys(after))if(before?.[hash]!==after[hash])hashes.add(hash)
 for(const hash of Object.keys(before??{}))if(!Object.hasOwn(after,hash))hashes.add(hash)
 return hashes
}
const assets=createImageAssets((urls,missing,failure)=>{
 imageMissing.value=missing
 imageIntegrityMissing.value=failure==='digest-unavailable'
 // Loading/failure notifications may change the warning without changing any node.
 if(!changedImages(imageURLs,urls).size)return
 imageURLs=urls
 schedule()
})
// Asset notifications may arrive between samples. Index immutable scene snapshots
// lazily, and leave scenes with ambiguous object IDs to the full reconciliation.
const assetShapes=new WeakMap<SceneModel,Map<string,SceneShape[]>|null>()
function shapesForAssets(model:SceneModel):Map<string,SceneShape[]>|null{
 const cached=assetShapes.get(model)
 if(cached!==undefined)return cached
 const ids=new Set<string>(),index=new Map<string,SceneShape[]>()
 for(const shape of model.shapes){
  if(ids.has(shape.id)){assetShapes.set(model,null);return null}
  ids.add(shape.id)
  if(shape.type!=='image'||typeof shape.geometry.assetHash!=='string')continue
  const hash=shape.geometry.assetHash, group=index.get(hash)
  if(group)group.push(shape)
  else index.set(hash,[shape])
 }
 assetShapes.set(model,index)
 return index
}
// A visibility binding changes painting, not the version's authorized assets.
const assetHashes=computed(()=>props.model.assetHashes??[...new Set(props.model.shapes.filter(s=>s.type==='image').map(s=>typeof s.geometry.assetHash==='string'?s.geometry.assetHash:''))].sort())
function imageKey(){return JSON.stringify([props.assetScope?.kind,props.assetScope?.key,props.assetScope?.version,assetHashes.value])}
let engine:typeof import('leafer-ui')|undefined, leafer:InstanceType<typeof import('leafer-ui')['Leafer']>|undefined, observer:ResizeObserver|undefined, disposed=false, raf=0
let interactionsBlocked=false
const interactionAllowed=()=>!interactionsBlocked
let state=createSceneState(interactionAllowed)
const cancelInteractions=(blocked?:boolean)=>{
 if(blocked!==undefined)interactionsBlocked=blocked
 state.taps.clear()
}
defineExpose({cancelInteractions})
const patchQueue=createRuntimePatchQueue()
const motion=createSceneMotionPolicy()
const animations=createSceneAnimations(motion)
const spin=createSceneSpin(undefined,motion)
let lastModel:SceneModel|undefined, lastImages:Record<string,string>|undefined
let mountedSlots: Map<string,number>|null=null
let windowKey=''
let baseScale=1, lastScale=0, lastWidth=0, lastHeight=0, lastDpr=0, lastBackground=''
let lastScope=''
let vectorBatch:RuntimeVectorBatch|null=null
let cohortRoot:ReturnType<typeof bridgeRoot>|undefined
let nativeGroup:InstanceType<typeof import('leafer-ui')['Group']>|null=null
function resetImages(){
 const scope=JSON.stringify([props.assetScope?.kind,props.assetScope?.key,props.assetScope?.version])
 if(scope!==lastScope){
  lastScope=scope
  animations.stop();spin.stop()
  cancelInteractions();cohortRoot?.dispose();leafer?.destroy()
  leafer=undefined;nativeGroup=null;vectorBatch=null
  mountedSlots=null;windowKey=''
  lastModel=undefined
  patchQueue.reset()
  state=createSceneState(interactionAllowed)
 }
 void assets.start(props.assetScope,[...assetHashes.value])
 schedule()
}
let earlyPaintCoolingUntil=0
function render(afterSampleSubmit=false){
 if(disposed||!host.value||!raster.value||!engine)return
 const hostElement=host.value, leaferEngine=engine
 try{
  const model=props.model
  const frame=props.assetScope?.kind==='runtime' ? model.contentBounds : null
  const sceneWidth=frame?.width??model.width,sceneHeight=frame?.height??model.height
  const surface=hostElement.parentElement
  const width=Math.max(1,Math.min(1600,surface?.clientWidth||800))
  const base=Math.min(width/sceneWidth,600/sceneHeight,1)
  // 完整显示按无边框视口计算，避免上次放大产生的滚动条反过来缩小适配基准。
  const fitWindow=props.viewport?.fit==='contain'
  const layout=props.viewport ? layoutSceneViewport(sceneWidth,sceneHeight,(fitWindow?surface?.offsetWidth:surface?.clientWidth)||1,(fitWindow?surface?.offsetHeight:surface?.clientHeight)||1,props.viewport,Number(props.zoom ?? 1)) : null
  const scale=layout?.scale ?? base*clampZoom(Number(props.zoom ?? 1))
  const fullWidth=Math.max(1,Math.ceil(sceneWidth*scale-1e-7)),fullHeight=Math.max(1,Math.ceil(sceneHeight*scale-1e-7))
  hostElement.style.left=(layout?.left ?? 0)+'px';hostElement.style.top=(layout?.top ?? 0)+'px'
  hostElement.style.width=fullWidth+'px'
  hostElement.style.height=fullHeight+'px'
  // Restore the zoom anchor before choosing the visible bitmap. A single
  // zoom step can move the viewport beyond the entire overscan area.
  if(!leafer||scale!==lastScale)emit('viewport-change')
  const previousWindow=scrollWindow
  const {width:actualWidth,height:actualHeight,x,y}=rasterWindow(fullWidth,fullHeight,surface?.clientWidth||0,surface?.clientHeight||0,
    (surface?.scrollLeft||0)-(layout?.left??0),(surface?.scrollTop||0)-(layout?.top??0),screenDensity())
  scrollWindow=actualWidth<fullWidth||actualHeight<fullHeight
    ? {width:fullWidth,height:fullHeight,left:layout?.left??0,top:layout?.top??0,x,y} : null
  raster.value.style.left=x+'px'
  raster.value.style.top=y+'px'
  const shifted=x!==(previousWindow?.x??0)||y!==(previousWindow?.y??0)
  const requestedDpr=screenDensity()
  const dpr=canvasPixelRatio(actualWidth,actualHeight,requestedDpr)
  densityLimited.value=dpr<requestedDpr
  const resized=scale!==lastScale||actualWidth!==lastWidth||actualHeight!==lastHeight||dpr!==lastDpr
  const fill=model.background==='none'?'transparent':model.background
  const backgroundChanged=lastBackground!==model.background
  // Draw at the original model scale. A native viewport matrix is shared by
  // rendering, subsequent data patches and hit testing throughout the gesture.
  const nextBatch=props.assetScope?.kind==='runtime'&&props.interactive ? runtimeVectorBatch(model):null
  const recreate=!leafer||vectorBatch!==nextBatch||(resized&&typeof leafer.resize!=='function')
  if(recreate){
   spin.stop()
   cancelInteractions();cohortRoot?.dispose();leafer?.destroy()
   state=createSceneState(interactionAllowed)
   leafer=new leaferEngine.Leafer({view:raster.value,width:actualWidth,height:actualHeight,pixelRatio:dpr,fill,pointer:{snap:false},hittable:!!props.interactive})
   cohortRoot=bridgeRoot(leafer as unknown as Parameters<typeof bridgeRoot>[0],leaferEngine.RenderEvent.START,leaferEngine.RenderEvent.END)
   baseScale=scale
   vectorBatch=nextBatch;nativeGroup=null
   if(vectorBatch){
    const staticGroup=new leaferEngine.Group({hittable:false})
    for(const tile of vectorBatch.tiles)staticGroup.add(new leaferEngine.Path({
     path:tile.commands,fill:tile.fill,scaleX:baseScale,scaleY:baseScale,hittable:false,
    }))
    nativeGroup=new leaferEngine.Group()
    leafer.add(staticGroup);leafer.add(nativeGroup)
   }
  }else if(leafer){
   if(backgroundChanged)leafer.fill=fill
   if(resized){
    leafer.scaleX=leafer.scaleY=scale/baseScale
    leafer.resize({width:actualWidth,height:actualHeight,pixelRatio:dpr})
   }
  }
  if(!leafer)return
  // Pan the root, keeping per-node transforms and pointer hit testing in sync.
  leafer.x=-(frame?.x??0)*scale-x
  leafer.y=-(frame?.y??0)*scale-y
  lastScale=scale;lastWidth=actualWidth;lastHeight=actualHeight;lastDpr=dpr;lastBackground=model.background
  const redraw=resized||shifted||backgroundChanged
  // Query in world coordinates only when the raster moves. The compiled
  // bounds include all position ranges, so live data can reuse these slots.
  const key=scrollWindow&&frame ? [x,y,actualWidth,actualHeight,scale].join('/') : ''
  const moved=windowKey!==key
  if(!recreate&&!moved&&model===lastModel&&imageURLs===lastImages){
   patchQueue.reset(lastModel)
   if(redraw)leafer.forceRender?.(undefined,true)
   return
  }
  // Coalesce continuous changes before rAF; missing ancestry requires full reconciliation.
  const drawPlan=patchQueue.plan(model,lastModel)
  const adjacentDelta=drawPlan.kind==='patch'?drawPlan.patch:null
  let patch:RuntimeObjectPatch|null=null
  if(!recreate){
   if(imageURLs===lastImages)patch=adjacentDelta
   else if(model===lastModel||adjacentDelta!==null){
    const indexed=shapesForAssets(model)
    if(indexed){
     const ids=new Set(adjacentDelta?.objectIds)
     const shapeById=new Map(adjacentDelta?.shapeById)
     for(const hash of changedImages(lastImages,imageURLs)){
      for(const shape of indexed.get(hash)??[])if(shape.visible){
       ids.add(shape.id)
       shapeById.set(shape.id,shape)
      }
     }
     patch={objectIds:[...ids],shapeById}
    }
   }
  }
  const previousSlots=mountedSlots
  if(!key)mountedSlots=null
  else if(recreate||moved||!lastModel||(model!==lastModel&&!adjacentDelta)){
   const margin=16/scale
   const area={
    x:(frame?.x??0)+x/scale-margin,y:(frame?.y??0)+y/scale-margin,
    width:actualWidth/scale+margin*2,height:actualHeight/scale+margin*2,
   }
   mountedSlots=vectorBatch?nativeRuntimeViewportSlots(model,area,vectorBatch.ids):viewportSlots(model,area)
  }
  windowKey=key
  const slots=mountedSlots
  if(moved){
   // A pan may coincide with a sample or image update. Reconcile both in
   // one patch, preserving animation phase and node identity in the overlap.
   if(previousSlots&&slots&&(patch||model===lastModel)&&!recreate&&imageURLs===lastImages){
    const changes=new Map<string,SceneShape>()
    const ids=new Set<string>()
    for(const id of previousSlots.keys())if(!slots.has(id))ids.add(id)
    for(const [id,slot] of slots)if(!previousSlots.has(id)||patch?.shapeById.has(id)){
     ids.add(id)
     changes.set(id,model.shapes[slot])
    }
    patch={objectIds:[...ids],shapeById:changes}
   }else patch=null
  }else if(patch&&(slots||vectorBatch)){
   patch={objectIds:patch.objectIds.filter(id=>slots?slots.has(id):!vectorBatch?.ids.has(id)),shapeById:patch.shapeById}
  }
  if(patch?.objectIds.length===0){
   if(redraw)leafer.forceRender?.(undefined,true)
   lastModel=model;lastImages=imageURLs;patchQueue.reset(model)
   return
  }
  const onSelect:PointHandler|undefined=props.interactive?(value)=>emit('point-select',value):undefined
  const orderedShapes=()=>slots?Array.from(slots.values(),slot=>model.shapes[slot]):vectorBatch?model.shapes.filter(s=>!vectorBatch?.ids.has(s.id)):model.shapes
  const liveTarget=nativeGroup??leafer
  const mayPaintNow=afterSampleSubmit&&bridgeSameFrame()&&props.assetScope?.kind==='runtime'&&
   patch!==null&&patch.objectIds.length>0&&!moved&&!recreate&&!redraw&&!document.hidden
  const startPatch=mayPaintNow?performance.now():0
  const drawn=patch!==null
   ?applyRuntimeObjectPatch(liveTarget,leaferEngine,patch,orderedShapes,baseScale,onSelect,imageURLs,state)
   :applySceneModel(liveTarget,leaferEngine,(slots||vectorBatch)?{...model,shapes:orderedShapes()}:model,baseScale,onSelect,imageURLs,state)
  const patchIds=patch?.objectIds??null
  animations.sync(state,drawn,patchIds)
  spin.sync(state.spin,patchIds)
  if(props.assetScope?.kind==='runtime')cohortRoot?.commit(model,state.nodes,{scale,x:leafer.x,y:leafer.y,dpr,width:actualWidth,height:actualHeight})
  if(!recreate&&redraw)leafer.forceRender?.(undefined,true)
  error.value=''
  lastModel=model;lastImages=imageURLs;patchQueue.reset(model)
  if(mayPaintNow){
   // Candidate only: after this already-coalesced patch, run the exact same
   // native dirty-layout render now if its budget is small. Do not create a
   // full-canvas dirty block or change any data, geometry, hit or scope rule.
   // Large writes, animations, resizing/gestures, unavailable internals and
   // overloaded pages keep the normal scheduler and original frame guard.
   const start=performance.now()
   const renderer=leafer.renderer
   if(!patch||patch.objectIds.length>2500||start-startPatch>7||start<earlyPaintCoolingUntil||
     state.blink.size||state.flow.size||state.spin.size){
    bridgePaintTiming('budgetFallback')
   }else if(leafer.viewReady&&renderer?.changed&&!renderer.rendering&&renderer.running){
    bridgePaintTiming('attempt')
    renderer.render()
    const end=performance.now()
    if(end-start>12){earlyPaintCoolingUntil=end+500;bridgePaintTiming('slow')}
   }else bridgePaintTiming('notReady')
  }
 }catch{
  // 异常路径先停止动画再销毁，避免计时器继续操作已销毁的节点。
  animations.stop();spin.stop();cancelInteractions();cohortRoot?.dispose();leafer?.destroy();leafer=undefined;nativeGroup=null;vectorBatch=null;state=createSceneState(interactionAllowed);lastModel=undefined;patchQueue.reset();error.value='画布渲染失败或超过浏览器画布资源上限，请检查画面配置。'
 }
}
function schedule(){if(disposed||raf)return;raf=requestAnimationFrame(()=>{raf=0;render()})}
// Published samples have already been batched by runtimeSampleFrames. Append
// every model to the patch queue synchronously, then submit once after Vue
// finishes the batch. Leafer schedules its own render; another wrapper rAF
// would delay both normal pixels and loss-of-quality placeholders by a frame.
// Initial mount, image/viewport work and non-runtime previews keep their rAF.
let modelQueued=false
function submitModel(){
 modelQueued=false
 if(disposed||raf)return
 if(props.assetScope?.kind!=='runtime'||!lastModel||!leafer){schedule();return}
 if(props.model!==lastModel)render(true)
}
watch(()=>props.model,model=>{
 patchQueue.offer(model)
 if(!modelQueued){modelQueued=true;void nextTick(submitModel)}
},{flush:'sync'})
// Runtime wheel interpolation already runs once per animation frame.
// Commit the new matrix before the browser paints or the next input samples it.
watch(()=>props.zoom,()=>{
 if(props.assetScope?.kind!=='runtime'){schedule();return}
 if(raf){cancelAnimationFrame(raf);raf=0}
 render()
},{flush:'post'})
watch(()=>props.viewport,()=>void nextTick(schedule),{deep:true})
watch(imageKey,resetImages,{flush:'sync'})
let stopWatchingFonts: (()=>void) | undefined
onMounted(async()=>{
 stopWatchingFonts=watchSceneFonts(()=>{
  for(const node of state.nodes.values())if(node.type==='text')node.shape.forceUpdate?.('fontFamily')
 }, true)
 try{resetImages();engine=await import('leafer-ui');if(disposed)return;render();if(host.value?.parentElement&&typeof ResizeObserver!=='undefined'){observer=new ResizeObserver(schedule);observer.observe(host.value.parentElement)}window.addEventListener('resize',schedule)}
 catch{error.value='Leafer 图形引擎加载失败。'}
})
onBeforeUnmount(()=>{disposed=true;stopWatchingFonts?.();animations.stop();spin.stop();assets.clear();if(raf)cancelAnimationFrame(raf);observer?.disconnect();patchQueue.reset();window.removeEventListener('resize',schedule);cancelInteractions();cohortRoot?.dispose();leafer?.destroy()})
</script>
<template>
 <div class="scene-wrap" @scroll.passive="onScroll" :class="{'scene-viewport':!!viewport}" :style="viewport?{overflow:viewport.overflow,background:assetScope?.kind==='runtime'||model.background==='none'?'transparent':model.background}:undefined">
  <p v-if="error" class="scene-warning" role="alert">{{error}}</p>
  <p v-if="densityLimited&&!error" class="scene-warning" role="status">已达到画布像素上限，缩小可恢复清晰度。</p>
  <p v-if="imageMissing" class="scene-warning" role="status">{{imageIntegrityMissing ? '无法校验图片完整性，已显示占位。请使用本机地址或受信任的 HTTPS。' : '部分图片不可用，已显示占位。'}}</p>
  <div ref="host" class="canvas" role="img" :aria-label="label"><div ref="raster" style="position:absolute"></div></div>
 </div>
</template>
<style scoped>
.scene-wrap{overflow:auto;background:var(--c-panel-2);border:1px solid var(--c-line);max-height:600px}
.canvas{position:relative}
.scene-warning{padding:10px;color:var(--c-warn);font-size:12px}
.scene-viewport{position:relative;width:100%;height:100%;max-height:none;min-height:0;border:0}
.scene-viewport .canvas{position:absolute;overflow:clip}
.scene-viewport .scene-warning{position:sticky;top:0;left:0;z-index:2;width:fit-content;max-width:100%;background:var(--c-warn-soft);color:var(--c-warn);pointer-events:none}
</style>
