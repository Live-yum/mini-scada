<script setup lang="ts">
import {objectNames} from '../editorObjectNames'
import {computed, ref, shallowRef, watch} from 'vue'
import AppModal from '../../../../components/ui/AppModal.vue'
import {request, type Sample} from '../../../../shared/api/client'
import {typeLabel} from '../editorSceneModel'
import {bindingAuditLabels, bindingAuditStatuses, buildBindingAudit, type BindingAuditStatus, type BindingPointState} from './bindingAudit'

type PointMeta = {id:string;name:string;code:string;enabled:boolean}
const props=defineProps<{open:boolean;scene:unknown;screenId?:string;dirty:boolean;pending:boolean;locateError?:string}>()
const emit=defineEmits<{close:[];locate:[id:string]}>()
// A collapsed modal must not inspect every binding on each editor command.
const names=computed(()=>props.open ? objectNames(props.scene) : new Map<string,string>())
const rows=computed(()=>props.open?buildBindingAudit(props.scene):[])
const filters=['all','unbound','invalid','quality','no-data','unchecked','good'] as const
type Filter=typeof filters[number]
const filter=ref<Filter>('all'), search=ref(''), page=ref(1)
const states=shallowRef(new Map<string,BindingPointState>())
const loading=ref(false), error=ref(''), lastChecked=ref('')
const PAGE=30, BATCH=200

const classified=computed(()=>rows.value.map(row=>({row,statuses:bindingAuditStatuses(row,states.value)})))
const counts=computed(()=>{
 const result=Object.fromEntries(filters.map(key=>[key,0])) as Record<Filter,number>
 for(const {statuses} of classified.value){result.all++;for(const status of statuses)result[status]++}
 return result
})
const matched=computed(()=>{
 const q=search.value.trim().toLowerCase()
 return classified.value.filter(({row,statuses})=>(filter.value==='all'||statuses.includes(filter.value))&&
   (!q||[row.id,names.value.get(row.id)??'',row.name,row.layer,typeLabel(row.type),...row.ids,...row.ids.map(id=>states.value.get(id)?.name||'')]
    .some(v=>v.toLowerCase().includes(q))))
})
const pageCount=computed(()=>Math.max(1,Math.ceil(matched.value.length/PAGE)))
const visible=computed(()=>matched.value.slice((page.value-1)*PAGE,page.value*PAGE))
watch([search,filter],()=>{page.value=1})
watch(pageCount,value=>{page.value=Math.min(page.value,value)})
watch(()=>props.screenId,()=>{states.value=new Map();filter.value='all';search.value='';page.value=1;lastChecked.value=''},{flush:'sync'})

const refresh=ref(0)
const idsKey=computed(()=>!props.open?'':JSON.stringify([...new Set(rows.value.flatMap(row=>row.ids))].sort()))
watch([idsKey,refresh],async ([key,counter], previous, onCleanup)=>{
 error.value=''
 if(!key){loading.value=false;return}
 const controller=new AbortController()
 onCleanup(()=>controller.abort())
 const signal=controller.signal
 const ids=JSON.parse(key) as string[]
 const forced=previous&&counter!==previous[1]
 const idsSet=new Set(ids)
 const relevant=new Map([...states.value].filter(([id])=>idsSet.has(id)))
 const changed=forced?ids:ids.filter(id=>!relevant.has(id))
 if(forced){
  relevant.clear()
  lastChecked.value=''
 }
 states.value=relevant
 if(!changed.length){loading.value=false;return}
 loading.value=true
 try{
  for(let i=0;i<changed.length;i+=BATCH){
   const pointIds=changed.slice(i,i+BATCH)
   const pointIdSet=new Set(pointIds)
   const [meta,data]=await Promise.all([
    request<{items:PointMeta[]}>('/points/inspect','POST',{pointIds},signal),
    request<{items:Sample[]}>('/values/latest','POST',{pointIds},signal),
   ])
   if(signal.aborted)return
   if(!Array.isArray(meta.items)||!Array.isArray(data.items))throw Error('测点响应无法读取')
   const byId=new Map(meta.items.filter(p=>pointIdSet.has(p.id)).map(p=>[p.id,p]))
   const samples=new Map(data.items.filter(s=>pointIdSet.has(s.pointId)).map(s=>[s.pointId,s]))
   const next=new Map(states.value)
   for(const id of pointIds){
    const point=byId.get(id)
    next.set(id,point?{name:point.name||point.code||id,enabled:point.enabled,quality:samples.get(id)?.quality||'unknown'}:null)
   }
   states.value=next
  }
  lastChecked.value=new Date().toLocaleTimeString()
 }catch(e){if(!signal.aborted)error.value=e instanceof Error?e.message:'读取测点失败'}
 finally{if(!signal.aborted)loading.value=false}
},{immediate:true})
const showPoint=(id:string)=>states.value.get(id)?.name||id
const stateLabel=(value:BindingAuditStatus)=>bindingAuditLabels[value]
</script>

<template>
 <AppModal v-if="open" label="全图点位绑定" size="large" @dismiss="emit('close')">
  <section class="modal-card audit" aria-label="全图绑定清单">
   <header><h2>全图点位绑定</h2><button type="button" class="outline" autofocus @click="emit('close')">关闭</button></header>
   <p v-if="locateError" class="alert warning" role="alert">{{locateError}}</p>
   <p v-if="pending" class="sub" role="status">存在尚未应用的输入。清单显示已应用内容，完成输入后才能定位。</p>
   <p v-else-if="dirty" class="sub">清单包含未保存的草稿修改。核对不会保存或发布。</p>
   <div class="audit-tools">
    <label>图元 / 测点 <input v-model="search" type="search" placeholder="名称、图层或标识"></label>
    <label>绑定状态 <select v-model="filter"><option v-for="key in filters" :key="key" :value="key">{{key==='all'?'全部':bindingAuditLabels[key]}} ({{counts[key]}})</option></select></label>
    <button type="button" class="outline" :disabled="loading" @click="refresh++">重新核对</button>
   </div>
   <p v-if="loading" class="sub" role="status">正在核对引用和采集质量…</p>
   <p v-else-if="error" class="alert warning" role="alert">读取失败，未完成的引用仍标为未核对：{{error}}</p>
   <p v-else-if="lastChecked" class="sub">质量快照 {{lastChecked}} · 不是实时订阅</p>
   <div class="table-wrap audit-table">
    <table><thead><tr><th>图元</th><th>图层</th><th>已引用测点</th><th>状态</th><th>操作</th></tr></thead><tbody>
     <tr v-for="{row,statuses} in visible" :key="row.id" :data-audit-object="row.id">
      <td><strong>{{names.get(row.id)??typeLabel(row.type)}}</strong><small>{{typeLabel(row.type)}}</small></td>
      <td>{{row.layer}}</td>
      <td><span v-for="id in row.ids.slice(0,3)" :key="id" class="point" :title="id">{{showPoint(id)}}</span><small v-if="row.ids.length>3">另有 {{row.ids.length-3}} 个测点</small><span v-if="!row.ids.length">—</span></td>
      <td><span v-for="status in statuses" :key="status" class="tag" :class="{good:status==='good',warn:status==='quality'||status==='no-data',bad:status==='invalid'}">{{stateLabel(status)}}</span></td>
      <td><button type="button" class="text-button" :disabled="pending" @click="emit('locate',row.id)">定位图元</button></td>
     </tr>
    </tbody></table>
    <p v-if="!visible.length" class="empty">{{rows.length?'没有符合筛选的图元。':'当前图纸没有可核对的图元。'}}</p>
   </div>
   <footer><span class="sub">共 {{matched.length}} 个 · 第 {{page}} / {{pageCount}} 页</span>
    <button type="button" class="outline" :disabled="page<=1" @click="page--">上一页</button>
    <button type="button" class="outline" :disabled="page>=pageCount" @click="page++">下一页</button>
   </footer>
  </section>
 </AppModal>
</template>
<style scoped>
.audit{display:grid;gap:8px;width:min(900px,94vw);max-height:86dvh;padding:12px 16px;overflow:auto}
.audit header,.audit footer,.audit-tools{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.audit header{justify-content:space-between}.audit h2,.audit p{margin:0}
.audit-tools label{display:flex;align-items:center;gap:6px}.audit-tools input{width:min(220px,47vw)}
.audit-table{min-height:155px}.audit-table td{max-width:235px;overflow-wrap:anywhere;vertical-align:top}
.audit-table .tag{margin:0 3px 2px 0}.audit-table small,.point{display:block}.audit-table small{color:var(--c-muted)}
.audit-table th:last-child,.audit-table td:last-child{white-space:nowrap}
.audit footer .sub{margin-right:auto}
</style>
