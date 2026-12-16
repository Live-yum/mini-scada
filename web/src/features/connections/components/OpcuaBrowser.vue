<script setup lang="ts">
import {computed,onBeforeUnmount,ref,watch} from 'vue'
import {request} from '../../../shared/api/client'
import AppModal from '../../../components/ui/AppModal.vue'
import {pointDraftFromNode} from '../opcuaBrowse'

type Node = {nodeId:string;browseName:string;displayName:string;nodeClass:string;namespaceUri?:string}
const props=defineProps<{connectionId:string;connectionName:string}>()
const emit=defineEmits<{'close':[];'created':[]}>()
const base='/connections/'+encodeURIComponent(props.connectionId)
const root=ref('i=85'), full=ref(true), depth=ref(2), limit=ref(200), pointType=ref('float64')
const nodes=ref<Node[]>([]),selected=ref(new Set<string>()),completed=ref(new Set<string>())
const task=ref<'browse'|'import'|''>(''),busy=computed(()=>!!task.value)
const error=ref(''),notice=ref(''),truncated=ref(false),searched=ref(false),filter=ref(''),page=ref(1)
const perPage=50
const matches=computed(()=>{
 const q=filter.value.trim().toLowerCase()
 return q?nodes.value.filter(n=>[n.nodeId,n.browseName,n.displayName].some(v=>v?.toLowerCase().includes(q))):nodes.value
})
const pages=computed(()=>Math.max(1,Math.ceil(matches.value.length/perPage)))
const visible=computed(()=>matches.value.slice((page.value-1)*perPage,page.value*perPage))
const eligible=computed(()=>matches.value.filter(n=>!completed.value.has(n.nodeId)))
const count=computed(()=>eligible.value.filter(n=>selected.value.has(n.nodeId)).length)
const allChecked=computed(()=>count.value>0&&count.value===eligible.value.length)
function clearResults(){
 nodes.value=[];selected.value.clear();completed.value.clear();filter.value='';page.value=1
 notice.value=error.value='';searched.value=truncated.value=false
}
watch(filter,()=>{page.value=1})
watch([root,full,depth,limit],clearResults,{flush:'sync'})
let pending:AbortController|undefined
onBeforeUnmount(()=>pending?.abort())
function close(){
 if(task.value==='import')return
 pending?.abort()
 emit('close')
}
async function browse(){
 if(busy.value)return
 clearResults()
 task.value='browse'
 pending=new AbortController()
 try{
  const data=await request<{nodes:Node[];truncated:boolean}>(base+'/browse','POST',
   {nodeId:root.value.trim(),all:full.value,...(full.value?{}:{depth:depth.value,limit:limit.value})},pending.signal)
  const seen=new Set<string>()
  nodes.value=(data.nodes??[]).filter(n=>{
   if(!n.nodeId||!['NodeClassVariable','Variable'].includes(n.nodeClass)||seen.has(n.nodeId))return false
   seen.add(n.nodeId)
   return true
  })
  searched.value=true
  truncated.value=!!data.truncated
 }catch(e){error.value=e instanceof Error?e.message:'浏览失败'}
 finally{task.value='';pending=undefined}
}
function toggleAll(){
 const checked=allChecked.value
 const next=new Set(selected.value)
 for(const n of eligible.value)checked?next.delete(n.nodeId):next.add(n.nodeId)
 selected.value=next
}
async function importSelected(){
 if(busy.value||!selected.value.size)return
 const chosen=nodes.value.filter(n=>selected.value.has(n.nodeId))
 const used=new Set<string>()
 const rows=chosen.map(n=>({id:n.nodeId,draft:pointDraftFromNode(n,pointType.value,used)}))
 if(rows.some(r=>!r.draft)){error.value='点位地址无效，请重新浏览';return}
 task.value='import';error.value=''
 let created=0,skipped=0
 const progress=()=>{notice.value='已处理 '+(created+skipped)+' / '+rows.length+'，新增 '+created+'，已存在 '+skipped}
 progress()
 pending=new AbortController()
 try{
  for(let i=0;i<rows.length;i+=100){
   const batch=rows.slice(i,i+100)
   const items=batch.map(row=>{
    const {code,name,type,source}=row.draft!
    return {code,name,type,source}
   })
   const result=await request<{created:number;skipped:number}>(base+'/import-points','POST',{items},pending.signal)
   if(result.created+result.skipped!==batch.length)throw Error('导入结果需要核对')
   created+=result.created;skipped+=result.skipped
   for(const row of batch){completed.value.add(row.id);selected.value.delete(row.id)}
   progress()
  }
 }catch(e){error.value=(e instanceof Error?e.message:'导入失败')+'。未确认的点位已保留，可重试。'}
 finally{task.value='';pending=undefined;emit('created')}
}
</script>
<template>
 <AppModal :label="'OPC UA 点位导入 · '+connectionName" size="large" @dismiss="close">
  <div class="modal-card opc-browser">
   <header><h2>OPC UA 点位导入 · {{connectionName}}</h2><button class="text-button" :disabled="task==='import'" @click="close">关闭</button></header>
   <div class="opc-content">
    <form class="inline-form" @submit.prevent="browse">
     <label class="root">根节点<input v-model.trim="root" :disabled="busy" maxlength="2048" placeholder="i=85"></label>
     <label>浏览范围<select v-model="full" :disabled="busy"><option :value="true">全部层级</option><option :value="false">指定深度</option></select></label>
     <template v-if="!full">
      <label>深度<input v-model.number="depth" :disabled="busy" type="number" min="1" max="5" required></label>
      <label>数量上限<input v-model.number="limit" :disabled="busy" type="number" min="1" max="500" required></label>
     </template>
     <button class="primary" :disabled="busy">{{task==='browse'?'浏览中…':'浏览节点'}}</button>
    </form>
    <p v-if="truncated" class="alert warning" role="alert">只返回了部分节点，请指定更小的根节点范围后继续浏览。</p>
    <p v-if="error" class="alert error" role="alert">{{error}}</p>
    <template v-if="nodes.length">
     <div class="batch-row">
      <input type="search" v-model="filter" aria-label="搜索点位" placeholder="搜索名称或 NodeID">
      <button class="outline" :disabled="busy||!eligible.length" @click="toggleAll">{{allChecked?'取消全选':filter.trim()?'全选筛选结果':truncated?'全选已加载':'全选全部点位'}}（{{eligible.length}}）</button>
      <button class="text-button" :disabled="busy||!selected.size" @click="selected.clear()">清空选择</button>
     </div>
     <div class="table-wrap"><table>
      <thead><tr><th><input type="checkbox" aria-label="全选点位" :checked="allChecked" :indeterminate="count>0&&!allChecked" :disabled="busy||!eligible.length" @change="toggleAll"></th><th>显示名称</th><th>浏览名称</th><th>NodeID</th></tr></thead>
      <tbody>
       <tr v-for="node in visible" :key="node.nodeId" :class="{picked:selected.has(node.nodeId)}">
        <td><span v-if="completed.has(node.nodeId)" class="tag good">已处理</span><input v-else type="checkbox" :checked="selected.has(node.nodeId)" :disabled="busy" :aria-label="'选择 '+node.browseName" @change="selected.has(node.nodeId)?selected.delete(node.nodeId):selected.add(node.nodeId)"></td>
        <td>{{node.displayName||node.browseName}}</td><td>{{node.browseName}}</td><td><code>{{node.nodeId}}</code></td>
       </tr>
       <tr v-if="!matches.length"><td class="empty" colspan="4">没有匹配的点位</td></tr>
      </tbody>
     </table></div>
     <div class="batch-row pager"><span>共 {{matches.length}} 个点位</span><button class="outline" :disabled="page<=1" @click="page--">上一页</button>{{page}} / {{pages}}<button class="outline" :disabled="page>=pages" @click="page++">下一页</button></div>
    </template>
    <p v-else-if="!busy&&!error" class="empty">{{searched?'未找到变量点位':'浏览节点后可全选或勾选点位'}}</p>
   </div>
   <footer><label>测点类型 <select v-model="pointType" :disabled="busy"><option v-for="t in ['float64','float32','int32','int64','bool','text']" :key="t">{{t}}</option></select></label>
    <span role="status" class="sub">{{notice}}</span><button class="primary" :disabled="busy||!selected.size" @click="importSelected">{{task==='import'?'导入中…':'导入所选（'+selected.size+'）'}}</button>
   </footer>
  </div>
 </AppModal>
</template>
<style scoped>
.opc-browser{width:min(900px,100%);max-height:90dvh;overflow:auto}
.opc-browser header,.opc-browser footer{flex:none;flex-wrap:wrap;align-items:center}
.opc-browser h2{overflow-wrap:anywhere;font-size:16px}
.opc-content{padding:16px 20px;display:grid;grid-template-columns:minmax(0,1fr);gap:12px;overflow:auto}
.opc-content :is(form,p,.table-wrap){margin:0}
.inline-form,.batch-row{display:flex;flex-wrap:wrap;gap:8px}
.batch-row{align-items:center}
.pager{justify-content:flex-end}
.pager span{margin-right:auto}
.root,.batch-row input{flex:1;min-width:150px}
input[type=number]{width:90px}
.table-wrap{max-height:42vh;overflow:auto}
th{position:sticky;top:0;background:var(--c-panel);z-index:1}
td{max-width:320px;overflow-wrap:anywhere;white-space:normal}
.picked{background:var(--c-primary-soft)}
input[type=checkbox]{width:16px;height:16px;margin:0;accent-color:var(--c-primary)}
</style>
