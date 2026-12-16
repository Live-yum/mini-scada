<script setup lang="ts">
import {computed, ref, watch} from 'vue'
import {objectNames} from '../editorObjectNames'
import {request} from '../../../../shared/api/client'

type Screen={id:string;name:string;slug:string;publishedVersionId:string}
type ObjectRecord=Record<string,unknown>
const props=defineProps<{scene:unknown;screens:Screen[];disabled:boolean;presetObjectId?:string}>()
const emit=defineEmits<{change:[scene:unknown]}>()
const objectId=ref(''), targetId=ref(''), error=ref('')
const trigger=ref<'click'|'dblclick'>('click')
const record=(value:unknown):ObjectRecord|null=>value!==null&&typeof value==='object'&&!Array.isArray(value)?value as ObjectRecord:null
const names=computed(()=>objectNames(props.scene))
const objects=computed(()=>{const scene=record(props.scene);return Array.isArray(scene?.objects)?scene.objects.map(record).filter((o):o is ObjectRecord=>!!o&&typeof o.id==='string'&&['rect','ellipse','text','polyline','image'].includes(String(o.type))):[]})
watch(() => props.presetObjectId, id => {
 if(id&&objects.value.filter(item=>item.id===id).length===1){
  objectId.value=id
  trigger.value='click'
  targetId.value=''
 }
},{immediate:true})
const targets=computed(()=>props.screens.filter(s=>/^[0-9a-f]{32}$/.test(s.id)&&/^[0-9a-f]{32}$/.test(s.publishedVersionId)))
const selected=computed(()=>{const matches=objects.value.filter(o=>o.id===objectId.value);return matches.length===1?matches[0]:null})
const actionSlots=computed(() => {
 const existing=selected.value?.actions
 if(existing===undefined)return {actions:[] as ObjectRecord[], indexes:new Map<string,number>()}
 if(!Array.isArray(existing)||existing.length>2)return null
 const actions:ObjectRecord[]=[], indexes=new Map<string,number>()
 for(const item of existing){
  const action=record(item)
  if(!action)return null
  const trigger=action.trigger===undefined||action.trigger===''?'click':action.trigger
  if((trigger!=='click'&&trigger!=='dblclick')||indexes.has(trigger))return null
  indexes.set(trigger,actions.length)
  actions.push(action)
 }
 return {actions,indexes}
})
const selectedIndex=computed(()=>actionSlots.value?.indexes.get(trigger.value))
const slottedAction=computed(()=>selectedIndex.value===undefined?null:actionSlots.value?.actions[selectedIndex.value]||null)
function isNavigationSlot(action: ObjectRecord): boolean {
 return Object.keys(action).length===3&&action.type==='navigate'&&(action.trigger==='click'||action.trigger==='dblclick')&&
  typeof action.targetScreenId==='string'&&/^[0-9a-f]{32}$/.test(action.targetScreenId)
}
const pairable=computed(()=>!!actionSlots.value&&actionSlots.value.actions.every(isNavigationSlot))
const addable=computed(()=>!!selected.value&&pairable.value&&selectedIndex.value===undefined)
const removable=computed(()=>{
 const action=slottedAction.value
 return !!action&&Object.keys(action).every(key=>['type','trigger','targetScreenId'].includes(key))&&action.type==='navigate'&&typeof action.targetScreenId==='string'&&/^[0-9a-f]{32}$/.test(action.targetScreenId)
})
const existingTarget=computed(()=>{if(!removable.value)return '';const id=String(slottedAction.value?.targetScreenId);const screen=props.screens.find(item=>item.id===id);return screen?`${screen.name} · ${screen.slug}${screen.publishedVersionId?'':'（未发布）'}`:id})
const triggerRows=computed(()=> (['click','dblclick'] as const).map(key=>{
 const slots=actionSlots.value, index=slots?.indexes.get(key)
 const action=index===undefined?null:slots?.actions[index]
 const screen=action&&isNavigationSlot(action)?props.screens.find(item=>item.id===action.targetScreenId):null
 return {key, event:key==='click'?'单击':'双击', action:!slots?'待核对':!action?'未设置':isNavigationSlot(action)?'画面跳转':action.type==='popup'?'测点提示弹窗':action.type==='history'?'历史趋势':'已有动作',
  target:screen?screen.name+(screen.publishedVersionId?'':'（未发布）'):action&&isNavigationSlot(action)?'未找到目标':action?.pointId?'已配置测点':'—'}
}))
const pointSearch=ref(''), point=ref(''), finding=ref(false)
const points=ref<{id:string;name:string;code:string}[]>([])
const pointAction=computed(()=>actionSlots.value?.actions.every(a=>
 (a.type==='popup'&&a.trigger==='click'||a.type==='history'&&['click','dblclick'].includes(String(a.trigger))) &&
 Object.keys(a).length===3&&typeof a.pointId==='string'&&/^[0-9a-f]{32}$/.test(a.pointId)))
async function findPoints(){
 if(finding.value)return
 finding.value=true
 points.value=[];point.value='';error.value=''
 try{
  const result=await request<{items:typeof points.value}>('/points?pageSize=50&q='+encodeURIComponent(pointSearch.value.trim()))
  points.value=result.items
  if(!result.items.length)error.value='没有匹配的测点'
 }catch(e){error.value=e instanceof Error?e.message:'测点读取失败'}
 finally{finding.value=false}
}
function configurePoint(mode:'popup'|'history'|'both'|'clear'){
 if(props.disabled||!selected.value||!pointAction.value||!actionSlots.value)return
 if(mode!=='clear'&&(!points.value.some(p=>p.id===point.value)||!/^[0-9a-f]{32}$/.test(point.value)))return
 const copy=JSON.parse(JSON.stringify(props.scene)) as {objects:ObjectRecord[]}
 const target=copy.objects.find(o=>o.id===objectId.value)
 if(!target)return
 const actions:ObjectRecord[]=[]
 if(mode==='both'||mode==='popup')actions.push({type:'popup',trigger:'click',pointId:point.value})
 if(mode==='both'||mode==='history')actions.push({type:'history',trigger:mode==='both'?'dblclick':'click',pointId:point.value})
 target.actions=actions
 error.value=''
 emit('change',copy)
}
function update(remove:boolean){
 error.value=''
 if(props.disabled||!selected.value||!actionSlots.value||!['click','dblclick'].includes(trigger.value)||(remove?!removable.value:!addable.value))return
 if(!remove&&!targets.value.some(target=>target.id===targetId.value)){error.value='请选择已发布的目标画面';return}
 try{
  const copy=JSON.parse(JSON.stringify(props.scene)) as {objects:ObjectRecord[]}
  const matches=copy.objects.filter(o=>o&&o.id===objectId.value)
  if(matches.length!==1)throw Error('图元不存在或存在歧义')
  const existing=Array.isArray(matches[0].actions)?matches[0].actions:[]
  if(remove){
   const index=selectedIndex.value
   if(index===undefined)throw Error('动作不存在')
   existing.splice(index,1)
  }else existing.push({type:'navigate',trigger:trigger.value,targetScreenId:targetId.value})
  matches[0].actions=existing
  emit('change',copy)
 }catch(e){error.value=e instanceof Error?e.message:'无法更新画面'}
}
</script>

<template>
 <section class="scene-actions">
  <h3>画面跳转与测点动作</h3>

  <p v-if="disabled" class="sub">请先应用当前修改</p>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <div class="inline-form">
   <label>图元<select v-model="objectId" :disabled="disabled"><option value="">请选择</option><option v-for="o in objects" :key="String(o.id)" :value="o.id">{{names.get(String(o.id))||'未命名图元'}}</option></select></label>
   <label>目标画面<select v-model="targetId" :disabled="disabled"><option value="">请选择</option><option v-for="s in targets" :key="s.id" :value="s.id">{{s.name}} · {{s.slug}}</option></select></label>
   <label>触发<select v-model="trigger" :disabled="disabled"><option value="click">点击</option><option value="dblclick">双击</option></select></label>
   <button type="button" class="outline" :disabled="disabled||!addable||!targetId" @click="update(false)">添加跳转</button>
   <button type="button" class="outline" :disabled="disabled||!removable" @click="update(true)">移除跳转</button>
  </div>
  <table v-if="selected" aria-label="画面跳转预置"><thead><tr><th>事件</th><th>动作</th><th>目标</th></tr></thead>
   <tbody><tr v-for="row in triggerRows" :key="row.key"><td>{{row.event}}</td><td>{{row.action}}</td><td>{{row.target}}</td></tr></tbody>
  </table>
  <details v-if="selected&&pointAction">
   <summary>测点提示与历史趋势</summary>
   <p class="sub">应用后替换此图元的测点动作。</p>
   <input v-model="pointSearch" placeholder="代码或名称" aria-label="动作测点搜索" @keydown.enter.prevent="findPoints">
   <button type="button" :disabled="finding" @click="findPoints">搜索测点</button>
   <select v-model="point" aria-label="动作测点"><option value="">请选择测点</option><option v-for="p in points" :key="p.id" :value="p.id">{{p.code}} · {{p.name}}</option></select>
   <div class="inline-form">
    <button type="button" :disabled="disabled||!point" @click="configurePoint('popup')">单击弹窗</button>
    <button type="button" :disabled="disabled||!point" @click="configurePoint('history')">单击趋势</button>
    <button type="button" :disabled="disabled||!point" @click="configurePoint('both')">单击提示、双击趋势</button>
    <button v-if="actionSlots?.actions.length" type="button" :disabled="disabled" @click="configurePoint('clear')">移除测点动作</button>
   </div>
  </details>
  <p v-if="removable"  class="sub">当前跳转目标：{{existingTarget}}</p>
  <p v-if="selected && !pairable && !pointAction" class="sub">现有非跳转动作会保留；本页暂不支持与其他动作混合配置。</p>
  <p v-if="selected && !addable && !removable" class="sub">此触发动作不可覆盖</p>
  <p v-if="!targets.length" class="sub">无已发布的目标画面</p>
 </section>
</template>

<style scoped>
.scene-actions{min-width:0;display:grid;gap:10px}
.scene-actions h3,.scene-actions p{margin:0}
.scene-actions .inline-form{display:flex;align-items:end;flex-wrap:wrap;gap:8px}
.scene-actions .inline-form label{display:grid;gap:4px;flex:1 1 145px;min-width:0}
.scene-actions select,.scene-actions input{width:100%;min-width:0}
.scene-actions table{width:100%;table-layout:fixed}
.scene-actions th,.scene-actions td{overflow-wrap:anywhere}
.scene-actions summary{cursor:pointer}
.scene-actions details>select,.scene-actions details>input,.scene-actions details>button{margin-block:5px}
@media(max-width:500px){.scene-actions .inline-form label{flex:1 1 100%}}
</style>
