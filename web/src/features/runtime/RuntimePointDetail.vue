<script setup lang="ts">
import QualityBadge from '../../components/ui/QualityBadge.vue'
import {nextTick,onBeforeUnmount,onMounted,ref} from 'vue'
import {boundedRuntimeJSON,createRuntimeRequestGate} from './runtimeRequests'
import type {Sample} from '../../shared/api/client'
import {formatInZone} from '../../shared/time/time'
import {configuredTimeZone} from '../../shared/time/timeZone'
import RuntimePointHistory from './RuntimePointHistory.vue'
import RuntimePointAlarms from './RuntimePointAlarms.vue'

const props=defineProps<{slug:string;version:string;objectId:string;pointId:string;sample?:Sample}>()
const emit=defineEmits<{close:[];expired:[];invalidated:[]}>()
type Point={id:string;code:string;name:string;type:string;unit:string}
const point=ref<Point|null>(null),error=ref(''),loading=ref(true),showHistory=ref(false),showAlarms=ref(false)
const closeButton=ref<HTMLButtonElement|null>(null)
const gate=createRuntimeRequestGate()
let disposed=false
// 服务端时间为 UTC/RFC3339；按系统配置时区显示。
function date(value?:string){return value ? formatInZone(value,configuredTimeZone.value) : '—'}
async function load(){
 const operation=gate.begin(),started=Date.now()
 try{
  const query=new URLSearchParams({version:props.version,objectId:props.objectId})
  const {response,data}=await boundedRuntimeJSON(fetch,`/api/v1/runtime/${encodeURIComponent(props.slug)}/point?${query}`,{cache:'no-store'},operation.signal)
  if(disposed||!operation.current())return
  if(Date.now()-started>10000)throw Error('测点详情请求超时')
  if(response.status===401||response.status===403){emit('expired');return}
  if(response.status===409){emit('invalidated');return}
  if(!response.ok)throw Error('测点详情不可用')
  const result=data?.data, p=result?.point as {id?:unknown;code?:unknown;name?:unknown;type?:unknown;unit?:unknown}|undefined, sample=result?.sample as {pointId?:unknown;value?:unknown;quality?:unknown}|undefined
  if(result?.versionId!==props.version||!p||p.id!==props.pointId||!sample||sample.pointId!==props.pointId||typeof p.code!=='string'||p.code.length>120||typeof p.name!=='string'||p.name.length>120||typeof p.unit!=='string'||p.unit.length>64||!['bool','int32','int64','float32','float64','text'].includes(p.type as string))throw Error('测点详情与当前画面不一致')
  point.value={id:p.id as string,code:p.code,name:p.name,type:p.type as string,unit:p.unit}
 }catch(e){if(!disposed&&operation.current())error.value=e instanceof Error?e.message:'测点详情读取失败'}finally{if(!disposed&&operation.current())loading.value=false}
}
onMounted(()=>{void nextTick(()=>closeButton.value?.focus?.());void load()})
onBeforeUnmount(()=>{disposed=true;gate.cancel()})
</script>
<template>
 <div class="overlay" @click.self="emit('close')" @keydown.esc="emit('close')">
  <section role="dialog" aria-modal="true" aria-label="测点详情" class="dialog">
   <div class="head"><h2>测点详情</h2><button ref="closeButton" type="button" @click="emit('close')">关闭</button></div>
   <p v-if="loading">正在读取测点详情…</p>
   <p v-else-if="error" class="error" role="alert">{{error}}</p>
   <template v-else-if="point">
    <dl>
     <dt>名称</dt><dd>{{point.name}}</dd><dt>代码</dt><dd>{{point.code}}</dd><dt>类型</dt><dd>{{point.type}}</dd>
     <dt>当前值</dt><dd>{{(sample?.quality==='good'||sample?.quality==='uncertain')&&sample.value!=null ? sample.value : '—'}}</dd><dt>单位</dt><dd>{{point.unit||'—'}}</dd>
     <dt>质量</dt><dd><QualityBadge :quality="sample?.quality"/></dd>
     <dt>接收时间</dt><dd>{{date(sample?.receivedTime)}}</dd><dt>最后有效时间</dt><dd>{{date(sample?.lastGoodTime)}}</dd>
     <dt>来源</dt><dd>{{sample?.source||'—'}}</dd>
    </dl>
    <p class="note">只读信息；值和质量随当前画面刷新，断开时不保留为正常。</p>
    <button v-if="!showAlarms" type="button" @click="showAlarms=true">查看当前报警</button>
    <RuntimePointAlarms v-else :slug="slug" :version="version" :object-id="objectId" @close="showAlarms=false" @expired="emit('expired')" @invalidated="emit('invalidated')" />
    <button v-if="!showHistory" type="button" @click="showHistory=true">查看最近一小时历史</button>
    <RuntimePointHistory v-else :slug="slug" :version="version" :object-id="objectId" :point-id="pointId" :point-type="point.type" @close="showHistory=false" @expired="emit('expired')" @invalidated="emit('invalidated')" />
   </template>
  </section>
 </div>
</template>
<style scoped>.overlay{position:fixed;inset:0;z-index:1000;display:grid;place-items:center;background:var(--ui-backdrop)}.dialog{max-height:85vh;overflow:auto;width:min(440px,90vw);background:var(--c-panel);border-radius:var(--radius-lg);padding:20px;box-shadow:0 10px 40px #0004}.head{display:flex;align-items:center;justify-content:space-between}.head h2{margin:0}.head button{padding:6px 12px}dl{display:grid;grid-template-columns:6em 1fr;gap:8px}dt{color:var(--c-text-2)}dd{margin:0;overflow-wrap:anywhere}.error{color:var(--c-bad)}.note{font-size:12px;color:var(--c-text-2)}</style>
