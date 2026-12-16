<script setup lang="ts">
import { formatInZone } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'
import {onBeforeUnmount,ref} from 'vue'
import {request} from '../../../shared/api/client'
import {alarmSeverityLabel,type AlarmSeverity} from '../../../shared/presentation/alarmSeverity'

import type {ActiveAlarmRow} from './activeAlarmOverview'

const emit=defineEmits<{inspect:[row:ActiveAlarmRow]}>()
const opened=ref(false),busy=ref(false),error=ref(''),cursor=ref('')
const severity=ref<AlarmSeverity|''>(''),ack=ref(''),rows=ref<ActiveAlarmRow[]>([])
let requestHandle:AbortController|undefined
onBeforeUnmount(()=>requestHandle?.abort())
const eventDate=(iso:string)=>formatInZone(iso,configuredTimeZone.value)
async function load(append=false){
  requestHandle?.abort()
  const c=requestHandle=new AbortController()
  error.value=''
  busy.value=true
  if(!append){rows.value=[];cursor.value=''}
  const query=new URLSearchParams({limit:'25'})
  if(severity.value)query.set('severity',severity.value)
  if(ack.value)query.set('ack',ack.value)
  if(append&&cursor.value)query.set('cursor',cursor.value)
  try{
    const out=await request<{items:ActiveAlarmRow[];nextCursor?:string}>('/alarms/active?'+query,'GET',undefined,c.signal)
    if(c.signal.aborted)return
    const dedup=new Map((append?rows.value:[]).map(row=>[row.ruleId,row]))
    for(const row of out.items)dedup.set(row.ruleId,row)
    rows.value=[...dedup.values()]
    cursor.value=out.nextCursor??''
  }catch(e){if(!c.signal.aborted)error.value=e instanceof Error?e.message:'读取活动报警失败'}
  finally{if(requestHandle===c)busy.value=false}
}
function toggle(e:Event){
  opened.value=(e.currentTarget as HTMLDetailsElement).open
  if(opened.value)void load()
  else requestHandle?.abort()
}
</script>

<template>
  <details class="active-alarms" @toggle="toggle">
    <summary>当前报警</summary>
    <section v-if="opened" aria-label="当前报警总览">
      <div class="filters">
        <label>等级 <select v-model="severity" @change="load()"><option value="">全部</option><option value="critical">严重</option><option value="warning">预警</option><option value="info">提示</option></select></label>
        <label>确认 <select v-model="ack" @change="load()"><option value="">全部</option><option value="pending">待确认</option><option value="acknowledged">已确认</option></select></label>
        <button class="outline" type="button" :disabled="busy" @click="load()">刷新当前报警</button>
      </div>
      <p v-if="error" role="alert">{{error}}</p>
      <p v-else-if="!busy&&!rows.length">没有符合条件的活动报警</p>
      <div v-if="rows.length" class="active-table" :aria-busy="busy">
        <table aria-label="活动报警列表">
          <thead><tr><th scope="col">等级</th><th scope="col">点位</th><th scope="col">激活时间</th><th scope="col">状态</th><th scope="col">操作</th></tr></thead>
          <tbody>
            <tr v-for="row in rows" :key="row.ruleId">
              <td><span class="severity" :data-severity="row.severity">{{alarmSeverityLabel(row.severity)}}</span></td>
              <td>{{row.pointCode}} · {{row.pointName}}{{row.pointArchived?'（点位已归档）':''}}</td>
              <td>{{eventDate(row.activatedAt)}}</td>
              <td>{{row.acknowledged?'已确认，仍在报警':'待确认'}}</td>
              <td><button class="text-button" type="button" @click="emit('inspect',row)">查看事件</button></td>
            </tr>
          </tbody>
        </table>
      </div>
      <button v-if="cursor" class="outline" type="button" :disabled="busy" @click="load(true)">更多当前报警</button>
    </section>
  </details>
</template>

<style scoped>
.active-alarms{border:1px solid var(--c-line);background:var(--c-panel);border-radius:var(--radius)}
summary{padding:7px 10px;cursor:pointer;font-weight:650}
section{padding:8px 10px;display:grid;gap:8px}
.filters{display:flex;align-items:center;flex-wrap:wrap;gap:10px}
.active-table{overflow:auto;max-height:19rem}
table{width:100%;border-collapse:collapse;font-variant-numeric:tabular-nums}
td,th{padding:6px;border-bottom:1px solid var(--c-line);text-align:left;white-space:nowrap}
thead{position:sticky;top:0;background:var(--c-panel)}
.severity{padding:2px 5px;border-radius:var(--radius);background:var(--c-panel-2)}
.severity[data-severity="critical"]{color:var(--status-invalid-ink,var(--c-bad));background:var(--status-invalid-surface,var(--c-bad-soft))}
.severity[data-severity="warning"]{color:var(--status-warning-ink,var(--c-warn));background:var(--status-warning-surface,var(--c-warn-soft))}
p{margin:0}
</style>
