<script setup lang="ts">
import {computed,ref} from 'vue'
import {request} from '../../../shared/api/client'
import {draftsFromNodes} from '../opcuaBrowse'
type Node = {nodeId:string;browseName:string;displayName:string;nodeClass:string;namespaceUri?:string}
const props=defineProps<{connectionId:string;connectionName:string}>()
const emit=defineEmits<{'close':[];'created':[]}>()
const nodes=ref<Node[]>([]), selected=ref<Set<string>>(new Set()), root=ref('i=85'), depth=ref(2), limit=ref(200), pointType=ref('float64')
const busy=ref(false), error=ref(''), notice=ref(''), skipped=ref(0), truncated=ref(false)
async function browse(){
 if(busy.value)return
 busy.value=true;error.value='';notice.value=''
 try{
  const result=await request<{nodes:Node[];truncated:boolean}>('/connections/'+encodeURIComponent(props.connectionId)+'/browse','POST',{nodeId:root.value.trim(),depth:depth.value,limit:limit.value})
  nodes.value=Array.isArray(result.nodes)?result.nodes:[];selected.value=new Set();truncated.value=!!result.truncated
  notice.value=nodes.value.length?'已浏览 '+nodes.value.length+' 个节点':'没有可显示的子节点'
 }catch(e){error.value=e instanceof Error?e.message:'浏览失败';nodes.value=[]}finally{busy.value=false}
}
function toggle(nodeId:string){const next=new Set(selected.value);if(next.has(nodeId))next.delete(nodeId);else next.add(nodeId);selected.value=next}
const selectedNodes=computed(()=>nodes.value.filter(node=>selected.value.has(node.nodeId)))
const canCreate=computed(()=>!busy.value&&selected.value.size>0&&selected.value.size<=100)
async function createSelected(){
 if(!canCreate.value)return
 busy.value=true;error.value='';notice.value='';skipped.value=0
 const {drafts,skipped:skippedNodes}=draftsFromNodes(selectedNodes.value,pointType.value)
 let created=0;const failures:string[]=[]
 for(const draft of drafts){
  try{await request('/points','POST',{connectionId:props.connectionId,...draft});created++}
  catch(e){failures.push((draft as {code:string}).code+': '+(e instanceof Error?e.message:'创建失败'))}
 }
 skipped.value=skippedNodes.length
 notice.value='已创建 '+created+' 个测点'+(failures.length?'；失败 '+failures.length+' 个':'')
 if(failures.length)error.value=failures.slice(0,3).join('；')
 if(created)emit('created')
 busy.value=false
}
</script>
<template>
 <section class="panel">
  <div class="panel-head"><h2>OPC UA 节点浏览：{{connectionName}}</h2><button type="button" class="outline" :disabled="busy" @click="emit('close')">关闭</button></div>
  <p class="sub">仅使用只读 Browse 服务；根节点留空默认 i=85（Objects）。批量创建前请选择测点类型，创建后可在测点管理中调整。</p>
  <form class="inline-form" @submit.prevent="browse">
   <label>根节点<input v-model.trim="root" maxlength="2048" placeholder="i=85"></label>
   <label>深度<input v-model.number="depth" type="number" min="1" max="5" required></label>
   <label>数量上限<input v-model.number="limit" type="number" min="1" max="500" required></label>
   <button class="primary" :disabled="busy">{{busy?'浏览中…':'浏览'}}</button>
  </form>
  <p v-if="truncated" class="alert warning" role="status">结果已达到数量上限并截断，请缩小根节点范围或降低深度。</p>
  <p v-if="notice" class="alert success" role="status">{{notice}}</p>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <div class="table-wrap" v-if="nodes.length"><table><thead><tr><th>选择</th><th>NodeID</th><th>BrowseName</th><th>显示名</th><th>节点类别</th></tr></thead><tbody><tr v-for="node in nodes" :key="node.nodeId"><td><input type="checkbox" :checked="selected.has(node.nodeId)" :aria-label="'选择 '+node.browseName" @change="toggle(node.nodeId)"></td><td><code>{{node.nodeId}}</code></td><td>{{node.browseName}}</td><td>{{node.displayName}}</td><td>{{node.nodeClass}}</td></tr></tbody></table></div>
  <p v-else-if="!busy" class="sub" role="status">尚未浏览节点。</p>
  <div class="inline-form">
   <label>测点类型<select v-model="pointType"><option value="float64">float64</option><option value="float32">float32</option><option value="int32">int32</option><option value="int64">int64</option><option value="bool">bool</option><option value="text">text</option></select></label>
   <button class="primary" :disabled="!canCreate">{{busy?'创建中…':'批量创建测点（' + selected.size + '）'}}</button>
   <span class="sub">已选 {{selected.size}} 个；超过 100 个请分批。</span>
  </div>
  <p v-if="skipped" class="sub" role="status">有 {{skipped}} 个节点缺少 NodeID 或名称，已跳过。</p>
 </section>
</template>
<style scoped>.panel .inline-form{margin:12px 0}code{font-size:12px}.alert{margin:12px 0}</style>
