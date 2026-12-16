<script setup lang="ts">
import {computed,ref} from 'vue'
import AppModal from '../ui/AppModal.vue'
import type {Folder} from '../../features/screens/types'
import {defaultDrawingImportMode,drawingImportFormat,drawingImportModes,type DrawingImportMode} from '../../features/screens/drawingImportOptions'

const props=defineProps<{
 files:File[]; folders:Folder[]; folderId:string; editor:boolean; busy:boolean; opener?:HTMLElement|null
}>()
const emit=defineEmits<{cancel:[];submit:[options:{mode:DrawingImportMode;folderId:string}]}>()
const mode=ref<DrawingImportMode>(defaultDrawingImportMode)
const folder=ref(props.folderId||'')
const formats=computed(()=>props.files.map(file=>drawingImportFormat(file.name)))
const unknown=computed(()=>formats.value.some(format=>!format))
const mgp=computed(()=>formats.value.includes('MGP'))
const allowed=computed(()=>props.files.length>0&&!unknown.value&&!props.busy&&
  (!folder.value||props.folders.some(item=>item.id===folder.value)))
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
function dismiss(){if(!props.busy)emit('cancel')}
function submit(){if(allowed.value)emit('submit',{mode:mode.value,folderId:folder.value})}
</script>

<template>
 <AppModal label="导入图纸" size="medium" :return-focus="opener" @dismiss="dismiss">
  <form class="modal-card drawing-import" :aria-busy="busy||undefined" @submit.prevent="submit">
   <header><h2>导入图纸</h2><span class="tag">{{files.length}} 个文件</span></header>
   <div class="import-fields">
    <ul aria-label="选定文件"><li v-for="(file,index) in files" :key="index"><span :title="file.name">{{file.name}}</span><strong>{{formats[index]||'不支持'}}</strong></li></ul>
    <p v-if="unknown" class="alert error" role="alert">请选择 MGP、JSON 或 ZIP 文件。</p>
    <label>导入模式 <select v-model="mode" autofocus :disabled="busy"><option v-for="item in drawingImportModes" :key="item.id" :value="item.id">{{item.label}}</option></select></label>
    <label>目标目录 <select v-model="folder" :disabled="busy"><option value="">根目录</option><option v-for="item in folders" :key="item.id" :value="item.id">{{paths.get(item.id)}}</option></select></label>
    <p class="sub">按文件名新建图纸，保存为独立草稿。重名时自动改名，不会覆盖已有图纸。</p>
    <p class="sub">此操作不会发布。<template v-if="mgp">MGP 的动态、交互和候选测点需要人工核对。</template></p>
   </div>
   <footer><button type="button" class="outline" :disabled="busy" @click="dismiss">取消</button><button type="submit" class="primary" :disabled="!allowed">{{editor?'新建图纸':'创建草稿'}}</button></footer>
  </form>
 </AppModal>
</template>
<style scoped>
.drawing-import{width:min(510px,100%);max-height:min(84dvh,100%);overflow:hidden}
.import-fields{display:grid;gap:10px;min-height:0;overflow:auto;padding:12px 16px}
.drawing-import > :is(header,footer){flex:none}
.drawing-import header .tag{flex:none}
.drawing-import header,.drawing-import footer,.drawing-import li{display:flex;align-items:center;justify-content:space-between;gap:10px}
.drawing-import h2,.drawing-import p,.drawing-import ul{margin:0}
.drawing-import ul{padding:0;list-style:none;max-height:16dvh;overflow:auto}
.drawing-import li{padding:5px 0;border-bottom:1px solid var(--c-line)}
.drawing-import li span{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.drawing-import li strong{flex:none;color:var(--c-muted)}
.drawing-import label{display:grid;gap:4px;min-width:0}.drawing-import select{min-width:0;max-width:100%}.drawing-import footer{justify-content:flex-end;flex-wrap:wrap}
</style>
