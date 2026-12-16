<script setup lang="ts">
import { formatInZone } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'
import {onBeforeUnmount,ref} from 'vue'
import {request} from '../../../shared/api/client'
import {alarmSeverityLabel,type AlarmSeverity} from '../../../shared/presentation/alarmSeverity'

import type {ActiveAlarmRow} from './activeAlarmOverview'

const emit=defineEmits<{inspect:[row:ActiveAlarmRow]}>()
const opened=ref(false),busy=ref(false),readError=ref<{message:string;append:boolean}>(),cursor=ref('')
const severity=ref<AlarmSeverity|''>(''),ack=ref(''),rows=ref<ActiveAlarmRow[]>([])
let requestHandle:AbortController|undefined
onBeforeUnmount(()=>requestHandle?.abort())
const eventDate=(iso:string)=>formatInZone(iso,configuredTimeZone.value)
async function load(append=false){
  requestHandle?.abort()
  const c=requestHandle=new AbortController()
  readError.value=undefined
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
  }catch(e){if(!c.signal.aborted)readError.value={message:e instanceof Error?e.message:'读取活动报警失败',append}}
  finally{if(requestHandle===c)busy.value=false}
}
// Synchronize the visible server-owned filters once after an acknowledged
// write. Remain lazy while collapsed; there is no independent polling.
function refreshIfOpen(){if(opened.value)void load()}
defineExpose({refreshIfOpen})
function toggle(e:Event){
  opened.value=(e.currentTarget as HTMLDetailsElement).open
  if(opened.value)void load()
  else requestHandle?.abort()
}
</script>

<template>
  <details class="active-alarms" @toggle="toggle">
    <summary>当前报警</summary>
    <section v-if="opened" aria-label="当前报警总览" :aria-busy="busy">
      <div class="filters">
        <label>等级 <select v-model="severity" @change="load()"><option value="">全部</option><option value="critical">严重</option><option value="warning">预警</option><option value="info">提示</option></select></label>
        <label>确认 <select v-model="ack" @change="load()"><option value="">全部</option><option value="pending">待确认</option><option value="acknowledged">已确认</option></select></label>
        <button class="outline" type="button" :disabled="busy" @click="load()">刷新当前报警</button>
      </div>
      <p v-if="readError" class="active-feedback" role="alert">
        <span>{{readError.message}}</span><button class="text-button" type="button" @click="load(readError?.append)">重试当前报警</button>
      </p>
      <p v-else-if="busy&&!rows.length" class="sub" role="status">正在读取活动报警…</p>
      <p v-else-if="!busy&&!rows.length" class="active-empty" role="status">没有符合条件的活动报警</p>
      <p v-if="rows.length" class="sub scope-count">当前筛选 · 已加载 {{ rows.length }} 条<template v-if="cursor">，仍可加载更多</template></p>
      <div v-if="rows.length" class="active-table" role="region" aria-label="滚动查看活动报警" tabindex="0">
        <table aria-label="活动报警列表">
          <thead><tr><th scope="col">等级</th><th scope="col">点位</th><th scope="col">激活时间</th><th scope="col">状态</th><th scope="col">操作</th></tr></thead>
          <tbody>
            <tr v-for="row in rows" :key="row.ruleId">
              <td><span class="workbench-status severity" :data-severity="row.severity" :data-tone="row.severity==='critical'?'invalid':row.severity==='warning'?'warning':'info'">{{alarmSeverityLabel(row.severity)}}</span></td>
              <td>{{row.pointCode}} · {{row.pointName}}{{row.pointArchived?'（点位已归档）':''}}</td>
              <td><time :datetime="row.activatedAt">{{eventDate(row.activatedAt)}}</time></td>
              <td><span class="workbench-status" :data-tone="row.acknowledged?'info':'warning'">{{row.acknowledged?'已确认，仍在报警':'待确认'}}</span></td>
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
.active-alarms { min-inline-size:0; border:1px solid var(--c-line-strong); background:var(--c-panel); border-radius:var(--radius); }
summary { min-block-size:40px; padding:9px 12px; cursor:pointer; font-weight:650; color:var(--c-text); }
summary:focus-visible,.active-table:focus-visible { outline:2px solid var(--c-text); outline-offset:-2px; }
section { padding:8px 12px 12px; display:grid; gap:8px; min-inline-size:0; }
.filters,.active-feedback { display:flex; align-items:center; flex-wrap:wrap; gap:8px; min-inline-size:0; }
.filters label { display:inline-flex; align-items:center; gap:4px; }
.active-feedback,.active-empty { padding:8px; border:1px solid var(--c-line-strong); border-radius:var(--radius); overflow-wrap:anywhere; }
.active-feedback { color:var(--status-invalid-ink); background:var(--status-invalid-surface); border-color:var(--status-invalid-border); }
.active-feedback button { color:inherit; }
.active-empty { color:var(--c-text-2); background:var(--c-panel); }
.scope-count,table { font-variant-numeric:tabular-nums; }
.active-table { overflow:auto; max-block-size:19rem; min-inline-size:0; border:1px solid var(--c-line); border-radius:var(--radius); }
table { width:100%; border-collapse:collapse; }
td,th { padding:6px 8px; border-bottom:1px solid var(--c-line); text-align:left; }
td:not(:nth-child(2)),th { white-space:nowrap; }
td:nth-child(2) { min-inline-size:8rem; overflow-wrap:anywhere; }
thead { position:sticky; top:0; background:var(--c-panel); }
p { margin:0; }
</style>
