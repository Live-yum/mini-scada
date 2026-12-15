<script setup lang="ts">
import {onBeforeUnmount,onMounted,ref} from 'vue'
import {boundedRuntimeJSON,createRuntimeRequestGate} from './runtimeRequests'
import {normalizeHistoryResponse} from '../history/historyQuery'
import {formatInZone} from '../../shared/time/time'
import {configuredTimeZone} from '../../shared/time/timeZone'

const props=defineProps<{slug:string;version:string;objectId:string;pointId:string;pointType:string}>()
const emit=defineEmits<{close:[];expired:[];invalidated:[]}>()
type Row={timeMs:number;value:unknown;quality:string}
const rows=ref<Row[]>([]),loading=ref(true),error=ref(''),truncated=ref(false)
const quality:Record<string,string>={good:'正常',bad:'无效',uncertain:'不确定',stale:'过期',unknown:'未知'}
const gate=createRuntimeRequestGate();let disposed=false
// 历史时间是 UTC 瞬间；按系统配置时区显示。
function date(ms:number){return formatInZone(ms,configuredTimeZone.value)}
async function load(){
 const operation=gate.begin(),started=Date.now();loading.value=true;error.value='';rows.value=[];truncated.value=false
 try{
  const query=new URLSearchParams({version:props.version,objectId:props.objectId})
  const {response,data}=await boundedRuntimeJSON(fetch,`/api/v1/runtime/${encodeURIComponent(props.slug)}/history?${query}`,{cache:'no-store'},operation.signal)
  if(disposed||!operation.current())return
  if(Date.now()-started>10000)throw Error('历史请求超时')
  if(response.status===401||response.status===403){emit('expired');return}
  if(response.status===409||response.status===404){emit('invalidated');return}
  if(!response.ok)throw Error('历史库不可用或查询失败')
  const result=data?.data
  if(!result||result.versionId!==props.version||result.pointId!==props.pointId||!Number.isSafeInteger(result.startMs)||!Number.isSafeInteger(result.endMs)||(result.endMs as number)-(result.startMs as number)!==3600000||typeof result.truncated!=='boolean'||!Array.isArray(result.samples)||result.samples.length>200||(result.truncated&&result.samples.length!==200)||result.samples.some((s:Row)=>typeof s?.value==='string'&&s.value.length>4096))throw Error('历史响应与当前画面不一致')
  const params={pointIds:[props.pointId],start:new Date(result.startMs as number).toISOString(),end:new Date(result.endMs as number).toISOString(),timeZone:configuredTimeZone.value,mode:'raw',aggregation:'avg',bucketMs:60000,limit:200}
  const normalized=normalizeHistoryResponse({items:[{pointId:props.pointId,samples:result.samples}],nextCursor:''},params,{[props.pointId]:props.pointType})
  rows.value=normalized.items[0].samples;truncated.value=result.truncated
 }catch(e){if(!disposed&&operation.current())error.value=e instanceof Error?e.message:'历史读取失败'}finally{if(!disposed&&operation.current())loading.value=false}
}
onMounted(()=>void load());onBeforeUnmount(()=>{disposed=true;gate.cancel()})
</script>
<template>
 <section class="history" aria-label="测点历史">
  <div class="head"><h3>最近一小时历史</h3><button type="button" @click="emit('close')">收起历史</button></div>
  <p class="note">按时间升序显示，最多 200 条；无效、过期或未知质量的值显示为占位。</p>
  <p v-if="truncated" class="warning" role="status">结果已截断，仅显示最近一小时内最早的 200 条。</p>
  <p v-if="loading">正在读取历史…</p><p v-else-if="error" class="error" role="alert">{{error}} <button type="button" @click="load">重试</button></p>
  <p v-else-if="!rows.length">该时段没有历史记录。</p>
  <div v-else class="table-wrap"><table><thead><tr><th>时间</th><th>值</th><th>质量</th></tr></thead><tbody><tr v-for="row in rows" :key="row.timeMs"><td>{{date(row.timeMs)}}</td><td>{{(row.quality==='good'||row.quality==='uncertain') && row.value!==null ? row.value : '—'}}</td><td>{{quality[row.quality]||'未知'}}</td></tr></tbody></table></div>
 </section>
</template>
<style scoped>.history{border-top:1px solid var(--c-line);margin-top:16px;padding-top:12px}.head{display:flex;justify-content:space-between;gap:8px}.head h3{margin:0}.note{font-size:12px;color:var(--c-text-2)}.warning{color:var(--c-warn)}.error{color:var(--c-bad)}table{width:100%;font-size:12px;text-align:left}td,th{padding:4px;overflow-wrap:anywhere}</style>
