<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ApiError, request } from '../../../shared/api/client'
import { Delete, Plus, RefreshRight, Search } from '@element-plus/icons-vue'
import TrendGroupDialog from './TrendGroupDialog.vue'
const groupHeading=ref<HTMLElement|null>(null)

interface GroupSummary { id:string; name:string; description:string; version:number }
const props=defineProps<{activeId:string; disabled:boolean; dirty:boolean; refreshToken:number}>()
const emit=defineEmits<{select:[id:string]; removed:[id:string]; 'create-pending':[busy:boolean]}>()
const groups=ref<GroupSummary[]>([]),search=ref(''),error=ref(''),loading=ref(false),saving=ref(false),creating=ref(false)
const createError=ref(''), uncertain=ref(false)
const filtered=computed(()=>groups.value.filter(group=>group.name.toLocaleLowerCase().includes(search.value.trim().toLocaleLowerCase())))
let sequence=0,active=true,controller:AbortController|undefined
async function load(){
 const ticket=++sequence;controller?.abort();const current=new AbortController();controller=current;loading.value=true;error.value=''
 try{
  const data=await request<{items:GroupSummary[]}>('/trend-groups','GET',undefined,current.signal)
  if(!active||ticket!==sequence)return
  if(!Array.isArray(data?.items)||data.items.length>200||data.items.some(g=>!g||!/^[0-9a-f]{32}$/.test(g.id)||typeof g.name!=='string'||typeof g.description!=='string'||!Number.isSafeInteger(g.version)||g.version<1))throw Error('趋势组列表响应无效')
  groups.value=data.items
  if(!creating.value)uncertain.value=false
 }catch(e){if(active&&ticket===sequence)error.value=e instanceof Error?e.message:'读取趋势组失败'}
 finally{if(controller===current)controller=undefined;if(active&&ticket===sequence)loading.value=false}
}
function openCreate(){
 if(saving.value||props.disabled||props.dirty||uncertain.value)return
 createError.value='';creating.value=true
}
function closeCreate(){
 if(saving.value)return
 creating.value=false
 if(uncertain.value)error.value=createError.value
}
async function create({name,description}:{name:string;description:string}){
 if(!creating.value||saving.value||props.disabled||uncertain.value)return
 saving.value=true;createError.value=''
 emit('create-pending',true)
 let id=''
 try{
  const group=await request<GroupSummary>('/trend-groups','POST',{name,description})
  if(!active)return
  if(!group||typeof group.id!=='string'||!/^[0-9a-f]{32}$/.test(group.id))throw Error()
  id=group.id
  creating.value=false
 }catch(e){if(active){
  const definitive=e instanceof ApiError&&e.status>=400&&e.status<500&&e.status!==408
  uncertain.value=!definitive
  createError.value=definitive ? e.message : '创建结果未知。请关闭后刷新趋势组列表核对，不要重复提交。'
 }}
 finally{if(active)emit('create-pending',false);if(!id)saving.value=false}
 if(!id||!active)return
 try{await load();if(active)emit('select',id)}
 finally{if(active)saving.value=false}
}
async function remove(group:GroupSummary){
 if(saving.value||props.disabled||!confirm(`确定删除趋势组“${group.name}”？历史数据不会被删除。`))return
 saving.value=true;error.value=''
 try{await request(`/trend-groups/${group.id}`,'DELETE',{expectedVersion:group.version});if(!active)return;emit('removed',group.id);await load()}
 catch(e){if(active){const message=e instanceof Error?e.message:'删除趋势组失败';await load();if(active)error.value=message}}
 finally{if(active)saving.value=false}
}
watch(()=>props.refreshToken,()=>void load())
onMounted(()=>void load())
onUnmounted(()=>{active=false;sequence++;controller?.abort()})
</script>

<template>
 <aside class="pane-tree trend-groups" aria-label="趋势组">
  <div class="pane-head"><strong ref="groupHeading" tabindex="-1">趋势组</strong><span class="group-tools">
   <button type="button" class="iot-icon" title="刷新趋势组" aria-label="刷新趋势组" :disabled="loading||saving||disabled" @click="load"><RefreshRight /></button>
   <button type="button" class="iot-icon" title="添加趋势组" aria-label="添加趋势组" :disabled="saving||disabled||dirty||uncertain" @click="openCreate"><Plus /></button>
  </span></div>
  <div class="pane-body group-body">
   <div class="iot-search"><Search aria-hidden="true"/><input v-model="search" type="search" placeholder="搜索名称" aria-label="搜索趋势组"></div>
   <p v-if="error&&!creating" class="alert error" role="alert">{{error}}</p>
   <p v-if="loading" class="sub group-empty">正在读取…</p>
   <p v-else-if="!filtered.length" class="sub group-empty">{{groups.length?'没有匹配的趋势组':'暂无数据'}}</p>
   <ul v-else class="group-list"><li v-for="group in filtered" :key="group.id" :class="{active:group.id===activeId}"><button type="button" class="group-name" :disabled="disabled||saving" :title="group.description||group.name" @click="emit('select',group.id)">{{group.name}}</button><button type="button" class="group-delete" :disabled="disabled||saving||dirty" :aria-label="'删除趋势组 '+group.name" @click="remove(group)"><Delete /></button></li></ul>
  </div>
  <TrendGroupDialog v-if="creating" title="添加趋势组" submit-label="确定" :return-focus="groupHeading"
   :busy="saving" :error="createError" :uncertain="uncertain" @dismiss="closeCreate" @submit="create" />
 </aside>
</template>

<style scoped>
.trend-groups { border: 0; border-bottom: 1px solid var(--c-line-light); }
.trend-groups .pane-head { padding-left: 12px; }
.group-tools, .group-list li { display: flex; align-items: center; }
.group-body { display: flex; flex-direction: column; flex: 1; gap: 8px; padding: 10px; }
.group-empty { text-align: center; margin: auto 0; font-size: 14px; color: var(--c-muted); }
.group-list { list-style: none; margin: 0; padding: 0; }
.group-list li.active { background: var(--c-primary-soft); color: var(--c-primary); }
.group-name { border: 0; background: transparent; text-align: left; flex: 1; min-width: 0; padding: 8px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.group-delete { border: 0; background: transparent; color: var(--c-muted); padding: 5px 8px; }
.group-delete svg { width: 14px; height: 14px; }
@media(max-width:900px){.trend-groups{min-height:175px}}
</style>
