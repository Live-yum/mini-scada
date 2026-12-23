<script setup lang="ts">
import {computed,onMounted,onBeforeUnmount,ref,watch} from 'vue'
import {request,type Point,type Page} from '../../../../shared/api/client'
import AppModal from '../../../../components/ui/AppModal.vue'
import BindingPointContext from './BindingPointContext.vue'

interface Device {group:string;id:string;name:string;label:string}
const props=defineProps<{initial?:Point}>()
const emit=defineEmits<{choose:[point:Point];cancel:[]}>()
const devices=ref<Device[]>([]),group=ref<string>(),device=ref<Device>(),selected=ref(props.initial)
const groups=computed(()=>[...new Set(devices.value.map(d=>d.group))])
const points=ref<Point[]>([]),error=ref(''),loading=ref(false),total=ref(0),list=ref<HTMLElement>()
const titles=['设备分组','设备列表','点位列表']
const placeholders=['搜索分组名称','搜索设备名称或标识','搜索点位名称或标识']
const queries=ref(['','',''])
const match=(v:string,i:number)=>v.toLowerCase().includes(queries.value[i].trim().toLowerCase())
const name=(d:Device)=>d.label||d.name
const code=(d:Device)=>d.label?d.name:d.id.slice(0,8)
const visibleGroups=computed(()=>groups.value.filter(g=>match(g,0)))
const visibleDevices=computed(()=>devices.value.filter(d=>d.group===group.value&&match([d.name,d.label,d.id].join(' '),1)))
function pickGroup(g:string){
 if(group.value===g)return
 group.value=g;device.value=undefined;selected.value=undefined;queries.value[1]=queries.value[2]=''
}
function pickDevice(d:Device){
 if(device.value===d)return
 device.value=d;selected.value=undefined;queries.value[2]=''
}
let directory:AbortController|undefined,read:AbortController|undefined
async function refresh(){
 directory?.abort()
 const controller=directory=new AbortController()
 error.value=''
 try{
  const {items}=await request<{items:Device[]}>('/points/binding-devices','GET',undefined,controller.signal)
  if(controller.signal.aborted)return
  devices.value=items.map(d=>({...d,group:d.group||'默认分组'}))
  const pt=selected.value
  device.value=devices.value.find(d=>pt?d.id===pt.connectionId&&d.label===(pt.deviceLabel||''):d.id===device.value?.id&&d.label===device.value.label)
  if(device.value)group.value=device.value.group
  else {selected.value=undefined;if(group.value&&!groups.value.includes(group.value))group.value=undefined}
 }catch{if(!controller.signal.aborted)error.value='读取设备失败，请刷新'}
}
async function more(){
 const d=device.value
 if(!d||loading.value)return
 const controller=read=new AbortController()
 loading.value=true;error.value=''
 try{
  const query=new URLSearchParams({connectionId:d.id,deviceLabel:d.label,q:queries.value[2].trim(),order:'code',pageSize:'100',page:String(1+Math.floor(points.value.length/100))})
  const data=await request<Page<Point>>('/points?'+query,'GET',undefined,controller.signal)
  if(controller.signal.aborted)return
  points.value.push(...data.items);total.value=data.total
 }catch{if(!controller.signal.aborted)error.value='读取点位失败，请重试'}
 finally{if(!controller.signal.aborted)loading.value=false}
}
watch([device,()=>queries.value[2]],([d,q],_,cleanup)=>{
 read?.abort();loading.value=false;points.value=[];total.value=0
 if(list.value)list.value.scrollTop=0
 if(!d)return
 const timer=setTimeout(more,q?180:0)
 cleanup(()=>clearTimeout(timer))
},{flush:'sync'})
function scroll(){const el=list.value;if(el&&el.scrollHeight-el.scrollTop-el.clientHeight<200&&points.value.length<total.value)void more()}
onMounted(refresh)
onBeforeUnmount(()=>{directory?.abort();read?.abort()})
</script>
<template>
 <Teleport to="body">
  <AppModal label="点位选择" size="large" @dismiss="emit('cancel')">
   <div class="modal-card chooser" @keydown.stop>
    <header>点位选择<button type="button" aria-label="关闭点位选择" autofocus @click="emit('cancel')">×</button></header>
    <div class="columns">
     <section v-for="(title,i) in titles" :key="title">
      <h3>{{title}}<button v-if="!i" aria-label="刷新设备分组" @click="refresh">↻</button></h3>
      <label><svg viewBox="0 0 20 20"><circle cx="8" cy="8" r="6"/><path d="m13 13 5 5"/></svg><input type="search" :placeholder="placeholders[i]" :aria-label="placeholders[i]" v-model="queries[i]" maxlength="120"/></label>
      <div v-if="i===0" class="rows groups">
       <button v-for="g in visibleGroups" :key="g" :aria-pressed="g===group" @click="pickGroup(g)">{{g}}</button>
       <p v-if="!visibleGroups.length">暂无分组</p>
      </div>
      <div v-else-if="i===1" class="rows">
       <button v-for="d in visibleDevices" :key="d.id+d.label" :title="name(d)+' · '+d.name+' · '+d.id" :aria-pressed="device===d" @click="pickDevice(d)"><span>{{name(d)}}</span><span>{{code(d)}}</span></button>
       <p v-if="!visibleDevices.length" class="empty">{{group?'暂无设备':'请选择设备分组'}}</p>
      </div>
      <div v-else :ref="el=>list=el as HTMLElement" class="rows" @scroll="scroll">
       <button v-for="pt in points" :key="pt.id" :title="pt.name+' · '+pt.code" :aria-pressed="selected?.id===pt.id" @click="selected=pt" @dblclick="emit('choose',pt)"><span>{{pt.name}}</span><span>{{pt.code}}</span></button>
       <p v-if="loading">加载中…</p>
       <button v-else-if="points.length<total" @click="more">加载更多</button>
       <p v-else-if="!points.length" class="empty">{{device?'暂无点位':'请选择设备'}}</p>
      </div>
     </section>
    </div>
    <div>
     <BindingPointContext v-if="selected && device" :point="selected" :connection="device.name" />
    </div>
    <footer><span :title="selected?.name">{{error||[device&&'已选设备：'+name(device)+'('+code(device)+')',selected&&'已选点位：'+selected.name+'('+selected.code+')'].filter(Boolean).join('　')}}</span>
     <button @click="emit('cancel')">取消</button><button class="primary" :disabled="!selected||!device" @click="selected&&emit('choose',selected)">确定</button>
    </footer>
   </div>
  </AppModal>
 </Teleport>
</template>
<style scoped>
.chooser{background:var(--c-panel);color:var(--c-text-2);font:14px/1.5 var(--font);width:min(900px,100%);height:min(670px,100%);display:grid;grid-template-rows:56px minmax(0,1fr) auto 64px;padding:0 16px;border-radius:var(--radius);box-shadow:var(--shadow);text-align:left}
header,h3,footer,.rows button{display:flex;align-items:center;justify-content:space-between}
header{font-size:18px;color:var(--c-text)}
.chooser > :is(header,footer){padding:0}
.chooser > footer{gap:8px;min-width:0}.chooser > footer span{min-width:0}.chooser > footer button{flex:none}
.chooser button{background:none;border:0;font:inherit;color:inherit;cursor:pointer;padding:0;border-radius:0}
header button,h3 button{color:var(--c-muted);width:24px;font-size:18px}
.columns{display:grid;grid-template-columns:25.35% repeat(2,minmax(0,1fr));gap:10px;overflow:auto}
section{display:flex;flex-direction:column;border:1px solid var(--c-line);min-width:0;min-height:0}
h3{flex:none;margin:0;height:40px;padding:0 12px;font-size:14px;color:var(--c-muted);border-bottom:1px solid var(--c-line-light)}
label{position:relative;margin:8px;display:block}
label svg{position:absolute;left:11px;top:9px;stroke:var(--c-muted);fill:none;width:15px}
label input{width:100%;height:32px;padding-left:32px;border:1px solid var(--c-line);border-radius:2px;font:inherit}
input::placeholder{color:var(--c-muted)}
.rows{overflow:auto;scrollbar-width:thin;scrollbar-color:var(--c-line) transparent;flex:1}
.rows button{width:100%;height:48px;border-bottom:1px solid var(--c-line-light);padding:0 16px;gap:10px}
.groups button{height:32px;padding-left:26px}
.rows button:hover{background:var(--c-panel-2)}
.rows button[aria-pressed=true]{background:var(--c-primary-soft)}
span{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
span+span,footer,p{color:var(--c-muted)}
p{text-align:center;margin-top:35%}
.empty:before{content:'';display:block;margin:0 auto 16px;width:58px;height:42px;border:1px solid var(--c-line);background:linear-gradient(145deg,var(--c-panel-2) 50%,var(--c-panel-2) 50%);border-radius:4px;box-shadow:0 9px 0 -5px var(--c-line-light)}
.chooser header button{color:var(--c-muted)}
.chooser footer button.primary{background:var(--c-primary);color:var(--ui-on-accent);border-color:var(--c-primary)}
.chooser footer button:hover:enabled{color:var(--c-primary);background:var(--c-primary-soft);border-color:var(--c-line-strong)}
footer{gap:12px;font-size:13px}
footer span{margin-right:auto}
.chooser footer button{border:1px solid var(--c-line);height:32px;min-width:60px;border-radius:2px;color:var(--c-text-2)}
footer button.primary{background:var(--c-primary);border-color:var(--c-primary);color:var(--ui-on-accent)}
button:disabled{opacity:.5;cursor:default}
@media(max-width:690px){.columns{grid-template-columns:140px 210px 240px}}
</style>
