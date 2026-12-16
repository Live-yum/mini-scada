<script setup lang="ts">
import {computed,ref,watch} from 'vue'
import AppModal from '../ui/AppModal.vue'
import CatalogSymbolPreview from './CatalogSymbolPreview.vue'
import {catalogTemplates,configureCatalogTemplate} from './catalogTemplates'
import type {EditorPreset} from './editorPresets'

const props=defineProps<{initialKey:string}>()
const emit=defineEmits<{cancel:[];insert:[item:EditorPreset&{meta:string}]}>()
const key=ref(catalogTemplates.some(item=>item.key===props.initialKey)?props.initialKey:(catalogTemplates[0]?.key??''))
const percent=ref<string|number>('100'),tag=ref(''), error=ref('')
const selected=computed(()=>catalogTemplates.find(item=>item.key===key.value))
const defaultTag=computed(()=>selected.value?.objects.find(object=>object.type==='text')?.text??'')
const draft=computed(()=>configureCatalogTemplate(key.value,tag.value,percent.value))
watch([key,percent,tag],()=>{error.value=''})
function insert(){
 const result=draft.value
 if(!result.ok){error.value=result.error;return}
 emit('insert',result.item)
}
</script>

<template>
 <AppModal label="按参数插入组件" size="medium" @dismiss="emit('cancel')">
  <form class="modal-card template-dialog" novalidate @submit.prevent="insert">
   <header><h2>按参数插入组件</h2></header>
   <div class="modal-body template-form">
    <div class="template-fields">
     <label>模板<select v-model="key" autofocus><option v-for="item in catalogTemplates" :key="item.key" :value="item.key">{{item.label}}</option></select></label>
     <label>位号<input v-model="tag" autocomplete="off" :placeholder="defaultTag"></label>
     <label>比例 (%)<input v-model="percent" type="number" inputmode="numeric" min="25" max="300" step="1"></label>
    </div>
    <div v-if="draft.ok || selected" class="template-preview" aria-label="组件预览">
     <CatalogSymbolPreview :objects="draft.ok ? draft.item.objects : selected!.objects" />
    </div>
    <p v-if="error" class="alert warning" role="alert">{{error}}</p>
   </div>
   <footer><button type="button" class="outline" @click="emit('cancel')">取消</button><button class="primary" type="submit">插入组件</button></footer>
  </form>
 </AppModal>
</template>

<style scoped>
.template-dialog{width:min(530px,100%)}
.template-form,.template-fields{display:grid;gap:10px}
.template-fields{grid-template-columns:repeat(auto-fit,minmax(108px,1fr))}
.template-fields label{display:grid;gap:4px}
.template-fields input,.template-fields select{width:100%;min-width:0;margin:0}
.template-preview{height:128px;background:var(--c-panel-2);border:1px solid var(--c-line);padding:6px}
.template-preview :deep(.catalog-drawing){display:block;width:100%;height:100%}
.template-form p{margin:0}
</style>
