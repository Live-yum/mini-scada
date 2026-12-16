<script setup lang="ts">
import {onMounted, onUnmounted, ref} from 'vue'
import {request, type Page, type Point} from '../../../shared/api/client'

const props=defineProps<{modelValue:Point[];disabled?:boolean}>()
const emit=defineEmits<{'update:modelValue':[points:Point[]]}>()
const input=ref(''), applied=ref(''), items=ref<Point[]>([]), page=ref(1), total=ref(0), loading=ref(false), error=ref('')
const size=20
const selected=(id:string)=>props.modelValue.some(p=>p.id===id)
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
  <div class="picker-selection">
   <strong>已选测点</strong><span v-if="!modelValue.length" class="sub">未选择</span>
   <ul v-else aria-label="已选测点代码"><li v-for="point in modelValue" :key="point.id">{{point.code}}</li></ul>
  </div>
  <form class="picker-search" @submit.prevent="search">
   <label><span>搜索测点代码、名称或别名</span><input v-model="input" maxlength="120" :disabled="disabled||loading"></label>
   <button type="submit" class="outline" :disabled="disabled||loading">搜索测点</button>
  </form>
  <details class="sub"><summary>测点选择说明</summary><p>可选择已归档测点查询历史。测点名称与归档状态为选择时的快照；如需刷新，请重新选择。列表可能随其他会话的修改变化。</p></details>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <div class="picker-results">
   <table aria-label="可选历史测点" :aria-busy="loading">
    <thead><tr><th scope="col">测点</th><th scope="col">选择</th></tr></thead>
    <tbody>
     <tr v-for="point in items" :key="point.id" :data-selected="selected(point.id)">
      <td><strong class="point-name">{{point.name}}</strong><span class="point-code">{{point.code}}</span>
       <span class="point-meta"><span>{{point.type}}</span><span v-if="point.archived">已归档</span></span>
      </td>
      <td><button type="button" class="outline picker-toggle" :aria-pressed="selected(point.id)" :disabled="disabled||loading" @click="toggle(point)">{{selected(point.id)?'已选择':'选择'}}</button></td>
     </tr>
     <tr v-if="!items.length"><td colspan="2" class="empty">{{loading?'正在读取…':error?'读取失败':'没有匹配测点'}}</td></tr>
    </tbody>
   </table>
  </div>
  <nav class="picker-pagination" aria-label="历史测点分页">
   <button type="button" class="outline" aria-label="上一页测点" :disabled="disabled||loading||page<=1" @click="load(page-1,applied)">上一页</button>
   <span class="sub" role="status">第 {{page}} 页 · 共 {{total}} 条</span>
   <button type="button" class="outline" aria-label="下一页测点" :disabled="disabled||loading||page*size>=total" @click="load(page+1,applied)">下一页</button>
  </nav>
 </div>
</template>

<style scoped>
.history-point-picker { display:grid; gap:9px; min-width:0; }
.picker-selection { display:flex; align-items:baseline; flex-wrap:wrap; gap:4px 8px; color:var(--c-text-2); font-size:12px; }
.picker-selection ul { display:flex; flex-wrap:wrap; gap:4px; list-style:none; margin:0; padding:0; min-width:0; }
.picker-selection li { max-width:100%; overflow-wrap:anywhere; padding:2px 6px; border-radius:var(--radius); color:var(--c-primary-active); background:var(--c-primary-soft); }
.picker-search { display:grid; grid-template-columns:minmax(0,1fr) auto; gap:6px; align-items:end; }
.picker-search label { display:grid; gap:4px; min-width:0; color:var(--c-text-2); font-size:12px; }
.picker-search input { width:100%; min-width:0; }
.picker-search button,.picker-toggle,.picker-pagination button { white-space:nowrap; min-height:30px; padding:4px 7px; }
.picker-results { border:1px solid var(--c-line); border-radius:var(--radius); overflow:hidden; }
.picker-results table { width:100%; border-collapse:collapse; table-layout:fixed; font-size:12px; }
.picker-results :is(th,td) { text-align:left; padding:7px 8px; border-bottom:1px solid var(--c-line-light); }
.picker-results th { background:var(--c-panel-2); color:var(--c-text-2); }
.picker-results :is(th,td):nth-child(2) { width:4.8rem; text-align:right; }
.picker-results tbody tr:last-child td { border-bottom:0; }
.picker-results tr[data-selected="true"],.picker-results tbody tr:hover { background:var(--c-panel-2); }
.picker-results .empty { text-align:center; }
.point-name,.point-code { display:block; overflow-wrap:anywhere; line-height:1.4; }
.point-name { color:var(--c-text); font-weight:600; }
.point-code { color:var(--c-text-2); }
.point-meta { display:flex; flex-wrap:wrap; gap:3px 5px; margin-top:4px; }
.point-meta span { padding:0 4px; border:1px solid var(--c-line); border-radius:var(--radius); color:var(--c-text-2); }
.picker-toggle[aria-pressed="true"]:not(:disabled) { border-color:var(--c-primary); color:var(--c-primary-active); background:var(--c-primary-soft); }
.picker-pagination { display:grid; grid-template-columns:auto minmax(0,1fr) auto; align-items:center; gap:5px; text-align:center; }
</style>
