<script setup lang="ts">
import QualityBadge from '../../components/ui/QualityBadge.vue'
import AppModal from '../../components/ui/AppModal.vue'
import {onBeforeUnmount,onMounted,ref} from 'vue'
import {boundedRuntimeJSON,createRuntimeRequestGate} from './runtimeRequests'
import type {Sample} from '../../shared/api/client'
import {formatInZone} from '../../shared/time/time'
import {configuredTimeZone} from '../../shared/time/timeZone'
import RuntimePointHistory from './RuntimePointHistory.vue'
import RuntimePointAlarms from './RuntimePointAlarms.vue'

const props=defineProps<{slug:string;version:string;objectId:string;pointId:string;sample?:Sample;returnFocus?:HTMLElement|null}>()
const emit=defineEmits<{close:[];expired:[];invalidated:[]}>()
type Point={id:string;code:string;name:string;type:string;unit:string}
const point=ref<Point|null>(null),error=ref(''),loading=ref(true),showHistory=ref(false),showAlarms=ref(false)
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
onMounted(()=>{void load()})
onBeforeUnmount(()=>{disposed=true;gate.cancel()})
</script>
<template>
 <AppModal label="测点详情" size="medium" variant="drawer" :return-focus="returnFocus" @dismiss="emit('close')">
  <section class="modal-card runtime-point-drawer">
   <header><h2>测点详情</h2><button type="button" class="outline" autofocus @click="emit('close')">关闭</button></header>
   <div class="modal-body runtime-detail-body">
   <p v-if="loading" role="status">正在读取测点详情…</p>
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
   </div>
  </section>
 </AppModal>
</template>
<style scoped>
.runtime-point-drawer{width:min(530px,100%);border-radius:var(--radius-lg) 0 0 var(--radius-lg);min-block-size:0}
.runtime-point-drawer header{flex:none}
.runtime-point-drawer header button{min-block-size:36px}
.runtime-detail-body{flex:1;min-block-size:0;overflow:auto;overscroll-behavior:contain}
.runtime-detail-body>button{display:block;margin:8px 0;min-block-size:36px}
.runtime-detail-body>dl{display:grid;grid-template-columns:minmax(5em,6em) minmax(0,1fr);gap:8px;font-variant-numeric:tabular-nums}
dt{color:var(--c-text-2)}dd{margin:0;overflow-wrap:anywhere}
.error{color:var(--c-bad)}.note{font-size:12px;color:var(--c-text-2)}
</style>
