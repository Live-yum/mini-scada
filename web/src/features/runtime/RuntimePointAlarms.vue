<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { formatInZone } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import {alarmSeverityLabel,isAlarmSeverity,type AlarmSeverity} from '../../shared/presentation/alarmSeverity'
import { boundedRuntimeJSON, createRuntimeRequestGate } from './runtimeRequests'

const props=defineProps<{slug:string;version:string;objectId:string}>()
const emit=defineEmits<{close:[];expired:[];invalidated:[]}>()
const names={high:'高限',low:'低限',boolean:'状态',stale:'点位过期',mqtt_link:'MQTT 通信中断',modbus_tcp_link:'Modbus TCP 通信中断',opcua_link:'OPC UA 会话中断'}
type AlarmRow={ruleId:string;comparator:keyof typeof names;activatedAt:string;acknowledged:boolean;severity:AlarmSeverity|'unknown'}
type WireAlarmRow=Omit<AlarmRow,'severity'>&{severity?:unknown}
const rows=ref<AlarmRow[]>([]), busy=ref(false),error=ref(''),checkedAt=ref(''),truncated=ref(false)
const gate=createRuntimeRequestGate()
const date=(value:string)=>formatInZone(value,configuredTimeZone.value)
function validRow(value:unknown):value is WireAlarmRow{
 if(!value||typeof value!=='object')return false
 const r=value as Record<string,unknown>
 return typeof r.ruleId==='string'&&/^[a-f0-9]{32}$/.test(r.ruleId)&&typeof r.comparator==='string'&&
  Object.hasOwn(names,r.comparator)&&typeof r.activatedAt==='string'&&r.activatedAt.length<=40&&
  Number.isFinite(Date.parse(r.activatedAt))&&typeof r.acknowledged==='boolean'
}
async function refresh(){
 const operation=gate.begin()
 busy.value=true;error.value='';rows.value=[];checkedAt.value='';truncated.value=false
 try{
  const query=new URLSearchParams({version:props.version,objectId:props.objectId})
  const {response,data}=await boundedRuntimeJSON(fetch,`/api/v1/runtime/${encodeURIComponent(props.slug)}/alarms?${query}`,{cache:'no-store'},operation.signal)
  if(!operation.current())return
  if(response.status===401||response.status===403){emit('expired');return}
  if(response.status===409){emit('invalidated');return}
  if(!response.ok)throw Error('图元报警不可用')
  const v=data?.data
  if(v?.versionId!==props.version||v.objectId!==props.objectId||!Array.isArray(v.items)||
     v.items.length>50||!v.items.every(validRow)||typeof v.truncated!=='boolean')throw Error('报警结果与当前画面不一致')
  // A missing/new severity must not suppress an otherwise valid active alarm,
  // particularly during a version mismatch. Do not guess its priority.
  rows.value=(v.items as WireAlarmRow[]).map(({severity,...item})=>({...item,severity:isAlarmSeverity(severity)?severity:'unknown'}))
  truncated.value=v.truncated;checkedAt.value=new Date().toISOString()
 }catch(e){if(operation.current())error.value=e instanceof Error?e.message:'图元报警读取失败'}
 finally{if(operation.current())busy.value=false}
}
onMounted(()=>void refresh())
onBeforeUnmount(()=>gate.cancel())
</script>

<template>
 <section aria-label="图元当前报警" class="runtime-object-alarms">
  <div class="heading"><h3>图元当前报警</h3><button type="button" :disabled="busy" @click="refresh">刷新报警</button><button type="button" @click="emit('close')">收起</button></div>
  <p v-if="busy" role="status">正在查询报警…</p>
  <p v-else-if="error" role="alert">{{error}}</p>
  <template v-else-if="checkedAt">
   <p v-if="!rows.length" role="status">本次查询无活动报警</p>
   <ul v-else aria-label="活动报警">
    <li v-for="row in rows" :key="row.ruleId"><strong>{{names[row.comparator]}}报警</strong> <span class="severity-tag" :data-severity="row.severity">{{alarmSeverityLabel(row.severity)}}</span><span> · {{row.acknowledged?'已确认，仍在报警':'待确认'}}</span><time :datetime="row.activatedAt">{{date(row.activatedAt)}}</time></li>
   </ul>
   <p v-if="truncated">按报警等级及触发时间显示前 50 条活动报警。</p>
   <small>查询于 {{date(checkedAt)}}</small>
  </template>
 </section>
</template>

<style scoped>
.runtime-object-alarms{border-top:1px solid var(--c-line);margin-top:8px;padding-top:7px}
.heading{display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.heading h3{margin:0;margin-inline-end:auto}
ul{padding-inline-start:1.25em}
time{display:block;font-variant-numeric:tabular-nums}
.severity-tag{font-size:11px;border:1px solid var(--c-line-strong);border-radius:3px;padding:1px 4px}
.severity-tag[data-severity="warning"]{color:var(--status-warning-ink,var(--c-warn));background:var(--status-warning-surface,var(--c-warn-soft))}
.severity-tag[data-severity="critical"]{color:var(--status-invalid-ink,var(--c-bad));background:var(--status-invalid-surface,var(--c-bad-soft))}
small{color:var(--c-text-2);font-variant-numeric:tabular-nums}
</style>
