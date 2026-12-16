<script setup lang="ts">
import { ref } from 'vue'
import type { Folder } from '../../features/screens/types'
import { folderLabel } from '../../features/screens/screensList'
import AppModal from '../ui/AppModal.vue'

const props=defineProps<{folders: Folder[]; folderId: string; initialName?: string; busy?: boolean; error?: string}>()
const emit=defineEmits<{dismiss:[];create:[data:{name:string;slug:string;folderId:string}]}>()
const name=ref(props.initialName||''),slug=ref(''),folder=ref(props.folderId),advanced=ref<HTMLDetailsElement>()
function close(){if(!props.busy)emit('dismiss')}
function submit(){if(!props.busy&&name.value.trim())emit('create',{name:name.value.trim(),slug:slug.value.trim(),folderId:folder.value})}
function revealInvalid(){if(advanced.value)advanced.value.open=true}
</script>

<template>
 <AppModal label="新建图纸" size="small" @dismiss="close">
  <form class="modal-card screen-new-dialog" @submit.prevent="submit">
   <header><h2>新建图纸</h2><button type="button" class="text-button" aria-label="关闭" :disabled="busy" @click="close">×</button></header>
   <p v-if="error" class="alert error" role="alert">{{error}}</p>
   <label>画面名称<input v-model.trim="name" required maxlength="120" autofocus :disabled="busy" placeholder="请输入图纸名称"></label>
   <label>所属目录<select v-model="folder" :disabled="busy"><option value="">根目录</option><option v-for="f in folders" :key="f.id" :value="f.id">{{folderLabel(folders,f.parentId)}}/{{f.name}}</option></select></label>
   <details ref="advanced" class="create-advanced">
    <summary>更多设置</summary>
    <label>访问标识（选填）<input v-model.trim="slug" pattern="[a-z0-9](?:[a-z0-9]|-)*" maxlength="80" placeholder="留空自动生成" aria-describedby="create-screen-slug-help" :disabled="busy" @invalid="revealInvalid"></label>
    <p id="create-screen-slug-help" class="sub">用于访问已发布画面的地址。自定义时可用小写字母、数字和短横线。</p>
   </details>
   <footer><button type="button" class="outline" :disabled="busy" @click="close">取消</button><button type="submit" class="primary" :disabled="busy||!name.trim()">确定</button></footer>
  </form>
 </AppModal>
</template>

<style scoped>
.screen-new-dialog{display:grid;width:min(420px,100%);padding:16px;gap:14px;overflow:auto}
.screen-new-dialog header,.screen-new-dialog footer{display:flex;align-items:center;justify-content:space-between;gap:8px}
.screen-new-dialog h2{margin:0;font-size:16px}
.screen-new-dialog header button{color:var(--c-muted);font-size:20px}
.screen-new-dialog footer{justify-content:flex-end}
.screen-new-dialog label{display:grid;gap:5px;font-size:13px;min-width:0}
.screen-new-dialog label>:is(input,select){width:100%;min-width:0}
.create-advanced{border-block-start:1px solid var(--c-line);padding-block-start:10px;min-width:0}
.create-advanced>summary{cursor:pointer;color:var(--c-text-2);font-size:13px}
.create-advanced[open]>summary{margin-bottom:10px}
.create-advanced .sub{margin:5px 0 0}
</style>
