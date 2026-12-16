<script setup lang="ts">
import QualityBadge from '../../components/ui/QualityBadge.vue'
import {computed,onBeforeUnmount,onMounted,ref} from 'vue'
import type {Sample} from '../../shared/api/client'
import {normalizeRealtimeSamples} from '../../shared/realtime/realtimeQuality'
import {boundedRuntimeJSON,createRuntimeRequestGate} from './runtimeRequests'

const props=defineProps<{slug:string;version:string;objectId:string;samples?:Record<string,{value:unknown;quality:string}>;subscribedPointIds?:readonly string[]}>()
const emit=defineEmits<{close:[];expired:[];invalidated:[]}>()
type Point={id:string;code:string;name:string;type:string;unit:string}
const point=ref<Point|null>(null),sample=ref<Sample|null>(null),loading=ref(true),error=ref('')
const gate=createRuntimeRequestGate();let disposed=false,refreshTimer:ReturnType<typeof setTimeout>|undefined
const usesStreamSample=computed(()=>props.samples!==undefined&&!!point.value&&(props.subscribedPointIds===undefined||props.subscribedPointIds.includes(point.value.id)))
const currentSample=computed(()=>usesStreamSample.value&&point.value?(props.samples?.[point.value.id]??{value:null,quality:'unknown'}):sample.value)
// good and uncertain carry a displayable reading; bad/stale/unknown stay masked.
function shown(){const value=currentSample.value;return value&&(value.quality==='good'||value.quality==='uncertain')&&value.value!==null?value.value:'—'}
async function load(){
 if(refreshTimer)clearTimeout(refreshTimer);refreshTimer=undefined
 const operation=gate.begin(),started=Date.now();loading.value=true;error.value='';point.value=null;sample.value=null
 try{
  const query=new URLSearchParams({version:props.version,objectId:props.objectId,action:'popup'})
  const {response,data}=await boundedRuntimeJSON(fetch,`/api/v1/runtime/${encodeURIComponent(props.slug)}/point?${query}`,{cache:'no-store'},operation.signal)
  if(disposed||!operation.current())return
  if(Date.now()-started>10000)throw Error('测点请求超时')
  if(response.status===401||response.status===403){emit('expired');return}
  if(response.status===409||response.status===404){emit('invalidated');return}
  if(!response.ok)throw Error('图元测点不可用')
  const result=data?.data
  const p=result?.point as {id?:unknown;code?:unknown;name?:unknown;type?:unknown;unit?:unknown}|undefined,s=result?.sample as {pointId?:unknown;value?:unknown;quality?:unknown}|undefined
  if(!result||result.versionId!==props.version||!p||typeof p.id!=='string'||!p.id||typeof p.code!=='string'||p.code.length>120||typeof p.name!=='string'||p.name.length>200||typeof p.type!=='string'||typeof p.unit!=='string'||p.unit.length>32||!s||s.pointId!==p.id||typeof s.quality!=='string'||!['good','bad','uncertain','stale','unknown'].includes(s.quality))throw Error('图元测点响应与当前画面不一致')
  // Action-only points bypass the scene stream; apply the same value/time
  // contract before the standalone HTTP sample is allowed to look current.
  sample.value=normalizeRealtimeSamples([s],[p.id])[p.id]
  point.value={id:p.id,code:p.code,name:p.name,type:p.type,unit:p.unit}
 }catch(e){if(!disposed&&operation.current())error.value=e instanceof Error?e.message:'读取图元测点失败'}finally{if(!disposed&&operation.current()){
  loading.value=false
  // Action-only points are deliberately excluded from the scene stream. Keep
  // their authorized endpoint fresh; never retain its initial sample forever.
  if(point.value&&!usesStreamSample.value)refreshTimer=setTimeout(()=>void load(),3000)
 }}
}
onMounted(()=>void load());onBeforeUnmount(()=>{disposed=true;if(refreshTimer)clearTimeout(refreshTimer);gate.cancel()})
</script>
<template>
 <section class="action-popup" aria-label="图元测点弹窗">
  <div class="head"><h3>图元测点</h3><button type="button" @click="emit('close')">关闭</button></div>
  <p v-if="loading">正在读取图元测点…</p>
  <p v-else-if="error" class="error" role="alert">{{error}} <button type="button" @click="load">重试</button></p>
  <p v-else-if="!point">该图元没有可显示的测点。</p>
  <dl v-else>
   <dt>名称</dt><dd>{{point.name}}</dd>
   <dt>代码</dt><dd>{{point.code}}</dd>
   <dt>类型</dt><dd>{{point.type}}</dd>
   <dt>单位</dt><dd>{{point.unit || '—'}}</dd>
   <dt>当前值</dt><dd>{{shown()}}</dd>
   <dt>质量</dt><dd><QualityBadge :quality="currentSample?.quality"/></dd>
  </dl>
 </section>
</template>
<style scoped>.action-popup{position:absolute;right:16px;top:16px;z-index:20;max-width:calc(100% - 32px);max-height:calc(100% - 32px);overflow:auto;border:1px solid var(--c-line);border-radius:var(--radius-lg);padding:12px;margin-top:0;background:var(--c-panel)}.head{display:flex;justify-content:space-between;gap:8px}.head h3{margin:0}.error{color:var(--c-bad)}dl{display:grid;grid-template-columns:auto 1fr;gap:6px 12px;margin:12px 0 0}dt{color:var(--c-text-2)}dd{margin:0}</style>
