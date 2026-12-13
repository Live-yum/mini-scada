<script setup lang="ts">
import {computed,onBeforeUnmount, ref, watch} from 'vue'
import {candidatesInMarquee, highlightPosition, marqueeRect} from '../../screens/editor/bindings/candidateHighlight'
import {request} from '../../../shared/api/client'
import ScenePreview from '../../../shared/scene/renderer/ScenePreview.vue'

const props=defineProps<{batchId:string;screenId:string;initialScene?:unknown;highlight?:{x:number;y:number}|null;candidates?:Array<{id:string;x:number|null;y:number|null}>;selectedCandidateIds?:string[]}>()
const emit=defineEmits<{'select-candidates':[ids:string[]]}>()
const marker=computed(()=>highlightPosition(props.highlight,scene.value))
const candidateMarkers=computed(()=>{
 if(!Array.isArray(props.candidates))return []
 const selected=new Set(Array.isArray(props.selectedCandidateIds)?props.selectedCandidateIds:[])
 return props.candidates.map(c=>({id:c.id,position:highlightPosition(c,scene.value),selected:selected.has(c.id)})).filter((c):c is {id:string;position:{left:number;top:number};selected:boolean}=>!!c.position)
})
const marqueeStart=ref<{x:number;y:number}|null>(null), marqueeCurrent=ref<{x:number;y:number}|null>(null)
const marquee=computed(()=>marqueeStart.value&&marqueeCurrent.value?marqueeRect(marqueeStart.value.x,marqueeStart.value.y,marqueeCurrent.value.x,marqueeCurrent.value.y):null)
function pointPercent(event:PointerEvent){const host=event.currentTarget as HTMLElement;const rect=host.getBoundingClientRect();if(rect.width<=0||rect.height<=0)return null;return {x:Math.max(0,Math.min(100,(event.clientX-rect.left)/rect.width*100)),y:Math.max(0,Math.min(100,(event.clientY-rect.top)/rect.height*100))}}
function pointerDown(event:PointerEvent){if(event.button!==0||!candidateMarkers.value.length)return;const point=pointPercent(event);if(!point)return;event.preventDefault();(event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);marqueeStart.value=point;marqueeCurrent.value=point}
function pointerMove(event:PointerEvent){if(!marqueeStart.value)return;const point=pointPercent(event);if(point)marqueeCurrent.value=point}
function pointerUp(event:PointerEvent){if(!marqueeStart.value)return;const point=pointPercent(event);const start=marqueeStart.value;marqueeStart.value=null;marqueeCurrent.value=null;const rect=marqueeRect(start.x,start.y,point?point.x:start.x,point?point.y:start.y);if(rect&&Array.isArray(props.candidates))emit('select-candidates',candidatesInMarquee(props.candidates,scene.value,rect))}
function pointerCancel(){marqueeStart.value=null;marqueeCurrent.value=null}
const scene=ref<unknown>(props.initialScene ?? null), loading=ref(false), error=ref('')
let controller:AbortController|undefined, sequence=0, active=true, opened=false

function invalidate() {
 sequence++;controller?.abort();controller=undefined;loading.value=false;error.value=''
}
watch(()=>[props.batchId,props.screenId,props.initialScene],()=>{invalidate();scene.value=props.initialScene ?? null}, {flush:'sync'})
onBeforeUnmount(()=>{active=false;invalidate()})

async function load() {
 if(!opened || loading.value || scene.value!==null)return
 if(!/^[0-9a-f]{32}$/.test(props.batchId) || !/^[0-9a-f]{32}$/.test(props.screenId)){error.value='暂存画面标识无效';return}
 const batch=props.batchId, screen=props.screenId, current=++sequence
 const pending=new AbortController(), timer=setTimeout(()=>pending.abort(),15000)
 controller=pending;loading.value=true;error.value=''
 try {
  const result=await request<{scene:unknown}>(`/imports/${batch}/screens/${screen}/scene`,'GET',undefined,pending.signal)
  if(!active || !opened || current!==sequence || batch!==props.batchId || screen!==props.screenId)return
  if(!result || !result.scene || typeof result.scene!=='object' || Array.isArray(result.scene))throw Error('暂存画面响应无效')
  scene.value=result.scene
 } catch(e) {
  if(active && opened && current===sequence)error.value=pending.signal.aborted?'暂存画面读取超时':e instanceof Error?e.message:'读取暂存画面失败'
 } finally {
  clearTimeout(timer)
  if(current===sequence){controller=undefined;loading.value=false}
 }
}
function toggle(event:Event) {
 opened=(event.currentTarget as HTMLDetailsElement).open
 if(opened)void load()
 else {invalidate();scene.value=props.initialScene ?? null}
}
</script>
<template>
 <details @toggle="toggle"><summary>查看静态预览</summary>
  <p v-if="loading" class="sub" role="status">正在读取暂存画面…</p>
  <div v-else-if="error" class="alert error" role="alert">{{error}} <button type="button" class="text-button" @click="load">重试</button></div>
  <div v-else-if="scene" class="preview-wrap"><ScenePreview :scene="scene" :asset-scope="{kind:'stage',key:screenId,version:batchId}"/><span v-if="marker" class="candidate-marker" :style="{left:marker.left+'%',top:marker.top+'%'}" role="img" aria-label="候选测点位置"></span><span v-for="item in candidateMarkers" :key="item.id" class="candidate-dot" :class="{selected:item.selected}" :style="{left:item.position.left+'%',top:item.position.top+'%'}" role="img" :aria-label="(item.selected?'已选':'候选')+'测点位置'"></span><div v-if="candidateMarkers.length" class="marquee-layer" @pointerdown="pointerDown" @pointermove="pointerMove" @pointerup="pointerUp" @pointercancel="pointerCancel" aria-label="框选候选测点"><span v-if="marquee" class="marquee-box" :style="{left:marquee.left+'%',top:marquee.top+'%',width:marquee.width+'%',height:marquee.height+'%'}"></span></div></div>
 </details>
</template>
<style scoped>.preview-wrap{position:relative;display:inline-block;max-width:100%}.candidate-marker{position:absolute;width:14px;height:14px;margin:-7px 0 0 -7px;border:2px solid #d92b4b;border-radius:50%;box-shadow:0 0 0 3px rgba(217,43,75,.25);pointer-events:none}.candidate-dot{position:absolute;width:8px;height:8px;margin:-4px 0 0 -4px;border-radius:50%;background:#159c99;opacity:.55;pointer-events:none}.candidate-dot.selected{background:#d92b4b;opacity:1;box-shadow:0 0 0 3px rgba(217,43,75,.25)}.marquee-layer{position:absolute;inset:0;cursor:crosshair;touch-action:none}.marquee-box{position:absolute;border:1px dashed #159c99;background:rgba(21,156,153,.12);pointer-events:none}</style>
