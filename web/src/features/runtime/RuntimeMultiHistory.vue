<script setup lang="ts">
import {onBeforeUnmount,onMounted,ref} from 'vue'
import {boundedRuntimeJSON,createRuntimeRequestGate} from './runtimeRequests'
import {normalizeMultiHistory, type MultiHistoryResult} from './runtimeHistoryMulti'
import {formatInZone} from '../../shared/time/time'
import {configuredTimeZone} from '../../shared/time/timeZone'

const props=defineProps<{slug:string;version:string;objectId:string}>()
const emit=defineEmits<{close:[];expired:[];invalidated:[]}>()
const result=ref<MultiHistoryResult|null>(null),loading=ref(true),error=ref('')
const quality:Record<string,string>={good:'正常',bad:'无效',uncertain:'不确定',stale:'过期',unknown:'未知'}
const gate=createRuntimeRequestGate();let disposed=false
function date(ms:number){return formatInZone(ms,configuredTimeZone.value)}
// good and uncertain carry a displayable reading (uncertain keeps its own label);
// bad/stale/unknown stay masked.
function value(row:{quality:string;value:unknown}){return (row.quality==='good'||row.quality==='uncertain')&&row.value!==null?row.value:'—'}
async function load(){
 const operation=gate.begin(),started=Date.now();loading.value=true;error.value='';result.value=null
 try{
  const query=new URLSearchParams({version:props.version,objectId:props.objectId})
  const {response,data}=await boundedRuntimeJSON(fetch,`/api/v1/runtime/${encodeURIComponent(props.slug)}/history/multi?${query}`,{cache:'no-store'},operation.signal)
  if(disposed||!operation.current())return
  if(Date.now()-started>10000)throw Error('历史请求超时')
  if(response.status===401||response.status===403){emit('expired');return}
  if(response.status===409||response.status===404){emit('invalidated');return}
  if(!response.ok)throw Error('历史库不可用或查询失败')
  result.value=normalizeMultiHistory(data?.data,props.version)
 }catch(e){if(!disposed&&operation.current())error.value=e instanceof Error?e.message:'多点历史读取失败'}finally{if(!disposed&&operation.current())loading.value=false}
}
onMounted(()=>void load());onBeforeUnmount(()=>{disposed=true;gate.cancel()})
</script>
<template>
 <section class="multi-history" aria-label="图元多点历史">
  <div class="head"><h3>图元测点历史（最近一小时）</h3><button type="button" @click="emit('close')">关闭</button></div>
  <p class="note">仅显示服务器解析出的该图元绑定测点（最多 5 个），按时间升序，每点最多 200 条；无效、过期或未知质量的值显示为占位。</p>
  <p v-if="loading">正在读取多点历史…</p>
  <p v-else-if="error" class="error" role="alert">{{error}} <button type="button" @click="load">重试</button></p>
  <p v-else-if="!result?.points.length">该图元没有可显示的历史测点。</p>
  <template v-else>
   <section v-for="series in result.points" :key="series.point.id" class="series">
    <h4>{{series.point.code}} · {{series.point.name}}<span class="unit">{{series.point.unit || ''}}</span><span class="sub">（{{series.point.type}}，{{series.samples.length}} 条）</span></h4>
    <p v-if="series.truncated" class="warning" role="status">该测点结果已截断，仅显示最早的 200 条。</p>
    <p v-if="!series.samples.length" class="sub">该时段没有历史记录。</p>
    <div v-else class="table-wrap"><table><thead><tr><th>时间</th><th>值</th><th>质量</th></tr></thead><tbody><tr v-for="row in series.samples" :key="row.timeMs"><td>{{date(row.timeMs)}}</td><td>{{value(row)}}</td><td>{{quality[row.quality]||'未知'}}</td></tr></tbody></table></div>
   </section>
  </template>
 </section>
</template>
<style scoped>.multi-history{position:absolute;right:16px;top:16px;z-index:20;width:min(640px,calc(100% - 32px));max-height:calc(100% - 32px);overflow:auto;border:1px solid var(--c-line);border-radius:var(--radius-lg);padding:12px;margin-top:0;background:var(--c-panel)}.head{display:flex;justify-content:space-between;gap:8px}.head h3{margin:0}.note{font-size:12px;color:var(--c-text-2)}.series{margin-top:12px}.series h4{margin:8px 0 4px;font-size:13px}.unit{margin-left:6px;color:var(--c-text-2)}.sub{font-size:12px;color:var(--c-text-2)}.warning{color:var(--c-warn)}.error{color:var(--c-bad)}table{width:100%;font-size:12px;text-align:left}td,th{padding:4px;overflow-wrap:anywhere}</style>
