<script setup lang="ts">
import {ref,watch} from 'vue'
import {request} from '../../shared/api/client'
const props=defineProps<{term:string}>()
defineEmits<{open:[id:string]}>()
type Entry={hash:string;mime:string;name:string;screenId:string}
const page=ref(1), refresh=ref(0), busy=ref(false), more=ref(false), error=ref('')
const rows=ref<Entry[]>([])
watch(()=>props.term,()=>{page.value=1})
watch([()=>props.term,page,refresh],([term,p],_,cleanup)=>{
 const abort=new AbortController()
 busy.value=true
 rows.value=[]
 error.value=''
 more.value=false
 const timer=setTimeout(async()=>{
  try{
   const data=await request<{items:Entry[];more:boolean}>('/project-images?'+new URLSearchParams({q:term.trim(),page:String(p)}),'GET',undefined,abort.signal)
   if(!abort.signal.aborted){rows.value=data.items;more.value=data.more}
  }catch(e){
   if(!abort.signal.aborted)error.value=e instanceof Error?e.message:'读取失败'
  }finally{if(!abort.signal.aborted)busy.value=false}
 },180)
 cleanup(()=>{clearTimeout(timer);abort.abort()})
},{immediate:true})
</script>
<template>
 <section>
  <p class="sub">按已保存草稿列出图片引用。点击画面名查看来源。</p>
  <p v-if="busy" role="status">读取项目图片…</p>
  <p v-else-if="error" role="alert">{{error}} <button @click="refresh++">重试</button></p>
  <p v-else-if="!rows.length">{{term?'没有匹配的图片':'草稿中没有图片引用'}}</p>
  <div v-for="row in rows" :key="row.hash+row.screenId">
   <button class="text-button" @click="$emit('open',row.screenId)">{{row.name}}</button>
   <small :title="row.hash">{{row.mime}} · {{row.hash.slice(0,10)}}</small>
  </div>
  <footer><button :disabled="busy||page===1" @click="page--">上一页</button> {{page}} <button :disabled="busy||!more" @click="page++">下一页</button></footer>
 </section>
</template>
<style scoped>
div,footer{display:flex;align-items:center;justify-content:space-between;gap:6px;padding:6px 0;border-top:1px solid var(--c-line)}
small{white-space:nowrap;color:var(--c-muted)}
button{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
</style>
