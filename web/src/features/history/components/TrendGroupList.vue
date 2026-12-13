<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { request } from '../../../shared/api/client'
import { Close, Delete, Plus, RefreshRight, Search } from '@element-plus/icons-vue'
const dialog=ref<HTMLDialogElement|null>(null)

interface GroupSummary { id:string; name:string; description:string; version:number }
const props=defineProps<{activeId:string; disabled:boolean; dirty:boolean; refreshToken:number}>()
const emit=defineEmits<{select:[id:string]; removed:[id:string]}>()
const groups=ref<GroupSummary[]>([]),search=ref(''),error=ref(''),loading=ref(false),saving=ref(false),creating=ref(false)
const name=ref(''),description=ref('')
const filtered=computed(()=>groups.value.filter(group=>group.name.toLocaleLowerCase().includes(search.value.trim().toLocaleLowerCase())))
let sequence=0,active=true,controller:AbortController|undefined
async function load(){
 const ticket=++sequence;controller?.abort();const current=new AbortController();controller=current;loading.value=true;error.value=''
 try{
  const data=await request<{items:GroupSummary[]}>('/trend-groups','GET',undefined,current.signal)
  if(!active||ticket!==sequence)return
  if(!Array.isArray(data?.items)||data.items.length>200||data.items.some(g=>!g||!/^[0-9a-f]{32}$/.test(g.id)||typeof g.name!=='string'||typeof g.description!=='string'||!Number.isSafeInteger(g.version)||g.version<1))throw Error('趋势组列表响应无效')
  groups.value=data.items
 }catch(e){if(active&&ticket===sequence)error.value=e instanceof Error?e.message:'读取趋势组失败'}
 finally{if(controller===current)controller=undefined;if(active&&ticket===sequence)loading.value=false}
}
function openCreate(){name.value='';description.value='';error.value='';creating.value=true;dialog.value?.showModal()}
async function create(){
 if(saving.value||props.disabled)return
 const title=name.value.trim(),desc=description.value.trim()
 if(!title||Array.from(title).length>20||Array.from(desc).length>200){error.value='趋势组名称需为 1–20 字，描述最多 200 字';return}
 saving.value=true;error.value=''
 try{
  const group=await request<GroupSummary>('/trend-groups','POST',{name:title,description:desc})
  if(!active)return
  if(!group||!/^[0-9a-f]{32}$/.test(group.id))throw Error('创建响应无效，请刷新列表')
  dialog.value?.close();await load();if(active)emit('select',group.id)
 }catch(e){if(active)error.value=e instanceof Error?e.message:'创建趋势组失败'}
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
  <div class="pane-head"><strong>趋势组</strong><span class="group-tools">
   <button type="button" class="iot-icon" title="刷新趋势组" aria-label="刷新趋势组" :disabled="loading||saving||disabled" @click="load"><RefreshRight /></button>
   <button type="button" class="iot-icon" title="添加趋势组" aria-label="添加趋势组" :disabled="saving||disabled||dirty" @click="openCreate"><Plus /></button>
  </span></div>
  <div class="pane-body group-body">
   <div class="iot-search"><Search aria-hidden="true"/><input v-model="search" type="search" placeholder="搜索名称" aria-label="搜索趋势组"></div>
   <p v-if="error&&!creating" class="alert error" role="alert">{{error}}</p>
   <p v-if="loading" class="sub group-empty">正在读取…</p>
   <p v-else-if="!filtered.length" class="sub group-empty">{{groups.length?'没有匹配的趋势组':'暂无数据'}}</p>
   <ul v-else class="group-list"><li v-for="group in filtered" :key="group.id" :class="{active:group.id===activeId}"><button type="button" class="group-name" :disabled="disabled||saving" :title="group.description||group.name" @click="emit('select',group.id)">{{group.name}}</button><button type="button" class="group-delete" :disabled="disabled||saving||dirty" :aria-label="'删除趋势组 '+group.name" @click="remove(group)"><Delete /></button></li></ul>
  </div>
  <dialog ref="dialog" class="iot-dialog group-modal" aria-labelledby="trend-create-title" @cancel="saving && $event.preventDefault()" @close="creating=false">
   <header><h2 id="trend-create-title">添加趋势组</h2><button type="button" class="iot-icon" aria-label="关闭添加趋势组" :disabled="saving" @click="dialog?.close()"><Close /></button></header>
   <form @submit.prevent="create">
    <label><span>趋势组名称</span><input v-model="name" aria-label="趋势组名称" maxlength="40" placeholder="请输入趋势组名称" required autofocus><small>{{Array.from(name).length}} / 20</small></label>
    <label>描述<textarea v-model="description" aria-label="趋势组描述" maxlength="400" rows="3" placeholder="请输入描述"></textarea><small>{{Array.from(description).length}} / 200</small></label>
    <p v-if="error" class="alert error" role="alert">{{error}}</p>
    <footer><button type="button" class="outline" :disabled="saving" @click="dialog?.close()">取消</button><button class="primary" :disabled="saving">确定</button></footer>
   </form>
  </dialog>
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
.group-modal form,.group-modal label { display: grid; gap: 18px; }
.group-modal label { gap: 8px; position: relative; }
.group-modal label span::before { content: '* '; color: var(--c-bad); }
.group-modal small { position: absolute; right: 10px; bottom: 7px; color: var(--c-muted); }
.group-modal input, .group-modal textarea { width: 100%; padding-right: 70px; }
.group-modal footer { display: flex; justify-content: flex-end; gap: 24px; margin-top: 16px; }
@media(max-width:900px){.trend-groups{min-height:175px}}
</style>
