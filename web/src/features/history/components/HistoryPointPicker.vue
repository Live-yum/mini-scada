<script setup lang="ts">
import {onMounted, onUnmounted, ref} from 'vue'
import {request, type Page, type Point} from '../../../shared/api/client'

const props=defineProps<{modelValue:Point[];disabled?:boolean}>()
const emit=defineEmits<{'update:modelValue':[points:Point[]]}>()
const input=ref(''), applied=ref(''), items=ref<Point[]>([]), page=ref(1), total=ref(0), loading=ref(false), error=ref('')
const size=20
let sequence=0,active=true,controller:AbortController|undefined

async function load(target:number,query:string){
 if(props.disabled)return
 const ticket=++sequence;controller?.abort();const current=new AbortController();controller=current
 loading.value=true;error.value='';items.value=[];total.value=0;page.value=target;applied.value=query
 const timer=setTimeout(()=>current.abort(),10000)
 try{
  const data=await request<Page<Point>>(`/points?page=${target}&pageSize=${size}&includeArchived=1&q=${encodeURIComponent(query)}`,'GET',undefined,current.signal)
  if(!active||ticket!==sequence)return
  if(current.signal.aborted)throw Error('读取测点超时')
  if(!data||!Array.isArray(data.items)||data.items.length>size||data.page!==target||data.pageSize!==size||!Number.isSafeInteger(data.total)||data.total<0||data.items.some(p=>!p||typeof p.id!=='string'||!/^[0-9a-f]{32}$/.test(p.id)||typeof p.code!=='string'||typeof p.name!=='string'||typeof p.type!=='string'||typeof p.archived!=='boolean'))throw Error('测点列表响应无效')
  items.value=data.items;total.value=data.total
 }catch(e){if(active&&ticket===sequence)error.value=current.signal.aborted?'读取测点超时':e instanceof Error?e.message:'读取测点失败'}
 finally{clearTimeout(timer);if(controller===current)controller=undefined;if(active&&ticket===sequence)loading.value=false}
}
function search(){const value=input.value.trim();if(new TextEncoder().encode(value).length>120){items.value=[];total.value=0;page.value=1;applied.value='';error.value='搜索条件不能超过 120 字节';return}void load(1,value)}
function toggle(point:Point){if(props.disabled||loading.value)return;const ids=new Set(props.modelValue.map(p=>p.id));if(!ids.has(point.id)&&ids.size>=20){error.value='最多选择 20 个测点';return}const next=ids.has(point.id)?props.modelValue.filter(p=>p.id!==point.id):[...props.modelValue,point];emit('update:modelValue',next)}
onMounted(()=>void load(1,''))
onUnmounted(()=>{active=false;sequence++;controller?.abort()})
</script>

<template>
 <div class="history-point-picker">
  <p>已选测点：{{modelValue.length ? modelValue.map(p=>p.code).join('、') : '未选择'}}（最多 20 个）</p>
  <div class="inline-form"><label>搜索测点代码、名称或别名<input v-model="input" maxlength="120" :disabled="disabled||loading" @keyup.enter.prevent="search"></label><button type="button" class="outline" :disabled="disabled||loading" @click="search">搜索测点</button></div>
  <details class="sub"><summary>测点选择说明</summary><p>可选择已归档测点查询历史。测点名称与归档状态为选择时的快照；如需刷新，请重新选择。列表可能随其他会话的修改变化。</p></details>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <div class="table-wrap"><table><thead><tr><th>代码</th><th>名称</th><th>类型</th><th>操作</th></tr></thead><tbody><tr v-for="point in items" :key="point.id"><td>{{point.code}}</td><td>{{point.name}}<template v-if="point.archived">（已归档）</template></td><td>{{point.type}}</td><td><button type="button" class="text-button" :disabled="disabled||loading" @click="toggle(point)">{{modelValue.some(p=>p.id===point.id)?'已选择':'选择'}}</button></td></tr><tr v-if="!items.length"><td colspan="4" class="empty">{{loading?'正在读取…':error?'读取失败':'没有匹配测点'}}</td></tr></tbody></table></div>
  <div class="quick"><button type="button" class="outline" :disabled="disabled||loading||page<=1" @click="load(page-1,applied)">上一页测点</button><span>第 {{page}} 页 · 共 {{total}} 条</span><button type="button" class="outline" :disabled="disabled||loading||page*size>=total" @click="load(page+1,applied)">下一页测点</button></div>
 </div>
</template>
