<script setup lang="ts">
import {onBeforeUnmount,ref,watch} from 'vue'
import {request} from '../../shared/api/client'
import {captureComponentTemplate,type ComponentTemplateDetail,type ComponentTemplateItem,type ComponentTemplatePage} from '../../features/screens/editor/reusableTemplates'

const props=defineProps<{scene:unknown;screenId?:string;selectedIds:string[];canEdit:boolean;pending:boolean}>()
const emit=defineEmits<{insert:[detail:ComponentTemplateDetail]}>()
const items=ref<ComponentTemplateItem[]>([])
const cursor=ref('')
const listBusy=ref(false),busy=ref(false),archived=ref(false),open=ref(false),entered=ref(false)
const name=ref(''),error=ref(''),status=ref('')
let visible=true,epoch=0,controller:AbortController|undefined
const path='/component-templates'
const explain=(e:unknown)=>e instanceof Error?e.message:'无法读取模板'
watch(()=>props.screenId,()=>{epoch++;error.value='';status.value='';entered.value=false})
onBeforeUnmount(()=>{visible=false;epoch++;controller?.abort()})
async function load(more=false){
  controller?.abort()
  const c=controller=new AbortController()
  const query='?limit=30&archived='+archived.value+(more?'&afterId='+encodeURIComponent(cursor.value):'')
  listBusy.value=true
  try{
    const result=await request<ComponentTemplatePage>(path+query,'GET',undefined,c.signal)
    if(!visible||c.signal.aborted)return
    items.value=more?[...items.value,...result.items]:result.items
    cursor.value=result.nextAfterId
  }catch(e){if(visible&&!c.signal.aborted)error.value=explain(e)}
  finally{if(controller===c)listBusy.value=false}
}
function toggle(e:Event){
  const expanded=(e.currentTarget as HTMLDetailsElement).open
  open.value=expanded
  if(expanded)void load()
}
function mode(next:boolean){
  archived.value=next;items.value=[];cursor.value='';status.value='';error.value=''
  void load()
}
async function save(){
  if(!props.canEdit||props.pending||!name.value.trim()||busy.value)return
  const snapshot=captureComponentTemplate(props.scene,props.selectedIds,props.screenId)
  if(!snapshot.ok){error.value=snapshot.error;return}
  const start=epoch
  busy.value=true;status.value='';error.value=''
  try{
    const item=await request<ComponentTemplateDetail>(path,'POST',{name:name.value.trim(),document:snapshot.document})
    if(!visible||epoch!==start)return
    name.value='';entered.value=false
    status.value=item.archived?'同名同内容模板已归档，请先恢复':'已保存到项目模板库'
    await load()
  }catch(e){if(visible&&epoch===start)error.value=explain(e)}
  finally{busy.value=false}
}
async function insert(item:ComponentTemplateItem){
  if(!props.canEdit||props.pending||busy.value||item.archived)return
  const start=epoch
  const drawing=props.scene
  busy.value=true;error.value='';status.value=''
  try{
    const detail=await request<ComponentTemplateDetail>(path+'/'+encodeURIComponent(item.id))
    if(!visible||epoch!==start||!open.value||props.pending||!props.canEdit||drawing!==props.scene)return
    if(detail.archived){error.value='模板已被归档，请刷新列表';return}
    emit('insert',detail)
  }catch(e){if(visible&&start===epoch)error.value=explain(e)}
  finally{busy.value=false}
}
async function setArchive(item:ComponentTemplateItem){
  if(busy.value)return
  busy.value=true;error.value='';status.value=''
  try{
    await request(path+'/'+encodeURIComponent(item.id)+'/archived','PUT',{archived:!item.archived,expectedVersion:item.version})
    if(!visible)return
    status.value=item.archived?'模板已恢复':'模板已归档，已插入的图元保持不变'
    await load()
  }catch(e){if(visible)error.value=explain(e)}
  finally{busy.value=false}
}
</script>

<template>
  <details class="project-templates" @toggle="toggle">
    <summary>项目模板</summary>
    <div v-if="open" class="project-template-body">
      <div class="template-tools">
        <button type="button" :aria-pressed="!archived" :disabled="busy" @click="mode(false)">可用</button>
        <button type="button" :aria-pressed="archived" :disabled="busy" @click="mode(true)">已归档</button>
        <button type="button" :disabled="busy||props.pending||!props.canEdit||!props.selectedIds.length" @click="entered=!entered">保存所选为模板</button>
      </div>
      <form v-if="entered" @submit.prevent="save">
        <label>模板名称 <input v-model="name" maxlength="80" required></label>
        <button type="submit" :disabled="busy||props.pending||!name.trim()">保存模板</button>
      </form>
      <p v-if="error" role="alert">{{error}}</p>
      <p v-if="status" role="status">{{status}}</p>
      <p v-if="!items.length&&!listBusy&&!error">暂无模板</p>
      <ul v-if="items.length" aria-label="项目模板列表">
        <li v-for="item in items" :key="item.id">
          <span :title="item.name">{{item.name}} · {{item.objectCount}}</span>
          <button v-if="!item.archived" type="button" :aria-label="'插入 '+item.name" :disabled="busy||props.pending||!props.canEdit" @click="insert(item)">插入</button>
          <button type="button" :aria-label="(item.archived?'恢复 ':'归档 ')+item.name" :disabled="busy" @click="setArchive(item)">{{item.archived?'恢复':'归档'}}</button>
        </li>
      </ul>
      <button v-if="cursor" type="button" :disabled="listBusy||busy" @click="load(true)">更多模板</button>
    </div>
  </details>
</template>

<style scoped>
.project-templates{margin:4px 2px;border:1px solid var(--c-line);border-radius:var(--radius)}
summary{padding:6px 8px;cursor:pointer;color:var(--c-text-2)}
.project-template-body{display:grid;gap:6px;padding:6px}
.template-tools,form{display:flex;flex-wrap:wrap;gap:4px;align-items:center}
form label{min-width:0;display:grid}
ul{margin:0;padding:0;list-style:none}
li{display:flex;gap:4px;align-items:center;padding:3px 0}
li span{min-width:0;flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
button[aria-pressed=true]{color:var(--c-primary);border-color:var(--c-primary)}
p{margin:0;font-size:12px}
</style>
