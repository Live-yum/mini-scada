<script setup lang="ts">
import {computed,ref} from 'vue'
import AppModal from '../ui/AppModal.vue'
import type {Folder} from '../../features/screens/types'
import {defaultDrawingImportMode,drawingImportFormat,drawingImportModes,type DrawingImportMode} from '../../features/screens/drawingImportOptions'

const props=defineProps<{
 files:File[]; folders:Folder[]; folderId:string; target?:{id:string;name:string;replace:boolean}
 dirty:boolean; busy:boolean; notice?:string
}>()
const emit=defineEmits<{cancel:[];submit:[options:{mode:DrawingImportMode;folderId:string}]}>()
const mode=ref<DrawingImportMode>(defaultDrawingImportMode)
const folder=ref(props.folderId||'')
const formats=computed(()=>props.files.map(file=>drawingImportFormat(file.name)))
const unknown=computed(()=>formats.value.some(format=>!format))
const mgp=computed(()=>formats.value.includes('MGP'))
const allowed=computed(()=>props.files.length>0&&!unknown.value&&!props.busy&&(!props.target||props.files.length===1)&&
  (props.target||!folder.value||props.folders.some(item=>item.id===folder.value)))
const label=computed(()=>props.target?.replace?'替换当前草稿':props.target?'导入为草稿':'创建草稿')
const paths=computed(()=>{
 const byId=new Map(props.folders.map(f=>[f.id,f]))
 return new Map(props.folders.map(f=>{
  const names:string[]=[],visited=new Set<string>()
  for(let current:Folder|undefined=f;current&&!visited.has(current.id);current=byId.get(current.parentId||'')){
   visited.add(current.id);names.unshift(current.name)
  }
  return [f.id,names.join(' / ')]
 }))
})
function submit(){if(allowed.value)emit('submit',{mode:mode.value,folderId:folder.value})}
</script>

<template>
 <AppModal label="导入图纸" @dismiss="emit('cancel')">
  <form class="modal-card drawing-import" @submit.prevent="submit">
   <header><h2>导入图纸</h2><span class="tag">{{files.length}} 个文件</span></header>
   <p v-if="notice" class="alert warning" role="status">{{notice}}</p>
   <ul aria-label="选定文件"><li v-for="(file,index) in files" :key="index"><span :title="file.name">{{file.name}}</span><strong>{{formats[index]||'不支持'}}</strong></li></ul>
   <p v-if="unknown" class="alert error" role="alert">请选择 MGP、JSON 或 ZIP 文件。</p>
   <label>导入模式 <select v-model="mode" autofocus><option v-for="item in drawingImportModes" :key="item.id" :value="item.id">{{item.label}}</option></select></label>
   <label v-if="!target">目标目录 <select v-model="folder"><option value="">根目录</option><option v-for="item in folders" :key="item.id" :value="item.id">{{paths.get(item.id)}}</option></select></label>
   <p v-else>当前图纸：<strong>{{target.name}}</strong> · {{paths.get(folder)||(folder?'目录 '+folder.slice(0,8):'根目录')}}</p>
   <p v-if="target?.replace" class="alert warning">将替换当前草稿，旧版本保留在版本历史。<template v-if="dirty">当前未保存内容不会写入新草稿。</template></p>
   <p v-else-if="!target" class="sub">各画面新建为独立草稿；名称冲突会自动改名，不覆盖已有画面。</p>
   <p class="sub">此操作不会发布。<template v-if="mgp">MGP 的动态、交互和候选测点需要人工核对。</template></p>
   <footer><button type="button" class="outline" @click="emit('cancel')">取消</button><button type="submit" class="primary" :disabled="!allowed">{{label}}</button></footer>
  </form>
 </AppModal>
</template>
<style scoped>
.drawing-import{display:grid;gap:10px;width:min(510px,94vw);max-height:84dvh;overflow:auto;padding:16px}
.drawing-import header,.drawing-import footer,.drawing-import li{display:flex;align-items:center;justify-content:space-between;gap:10px}
.drawing-import h2,.drawing-import p,.drawing-import ul{margin:0}
.drawing-import ul{padding:0;list-style:none;max-height:16dvh;overflow:auto}
.drawing-import li{padding:5px 0;border-bottom:1px solid var(--c-line)}
.drawing-import li span{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.drawing-import li strong{flex:none;color:var(--c-muted)}
.drawing-import label{display:grid;gap:4px}.drawing-import footer{justify-content:flex-end}
</style>
