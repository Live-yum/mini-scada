<script setup lang="ts">
import {computed,ref} from 'vue'
import {objectNames,resolveObjectRenames} from '../editorObjectNames'
import AppModal from '../../../../components/ui/AppModal.vue'
import {objectPropertiesEditable,objectSelectable,withEditorSceneLookup} from '../editorCapabilities'

type Row=Record<string,any>
const props=defineProps<{scene:Row;ids:string[]}>()
const emit=defineEmits<{close:[];select:[ids:string[]];apply:[changes:{id:string;field:string;value:string}[]]}>()
const tabs=['选择','重命名','替换']
const tab=ref(0),scope=ref('全部'),mode=ref('模糊'),field=ref('名称')
const query=ref(''),replacement=ref(''),pattern=ref('{$a} {$0}')
const ignoreCase=ref(true),whole=ref(false)
const counters=ref(Array.from({length:3},()=>({start:1,step:1,pad:0})))
const message=ref('')
const review=ref<{id:string;field:string;before:string;value:string}[]>([])
const skipped=ref(0)
function clearReview(){review.value=[];message.value=''}
const names=computed(()=>objectNames(props.scene))
const rows=computed(()=>withEditorSceneLookup(props.scene,()=>{
 const ids=new Set(props.ids)
 return (props.scene.objects as Row[]).filter(o=>scope.value==='全部'||ids.has(o.id)).map(o=>({
  id:o.id,tag:String(o.tag??''),name:names.value.get(String(o.id))??'图元',authoredName:String(o.name??''),text:o.type==='text'?String(o.geometry?.text??''):undefined,
  layer:String(o.layerId),visible:o.visible!==false&&props.scene.layers.some((l:Row)=>l.id===o.layerId&&l.visible!==false),
  selectable:objectSelectable(props.scene,o),editable:objectPropertiesEditable(props.scene,o)
 }))
}))
function run(flag?:'visible'|'selectable'|'duplicate',enabled=true){
 message.value=''
 const list=rows.value
 const names=new Set<string>(), duplicates=new Set<string>()
 if(flag==='duplicate')for(const o of list){if(o.authoredName&&names.has(o.authoredName))duplicates.add(o.authoredName);names.add(o.authoredName)}
 if(tab.value===0){
  const keyword=query.value.toLocaleLowerCase()
  const matches=list.filter(o=>{
   if(flag==='duplicate')return duplicates.has(o.authoredName)
   if(flag)return o[flag]===enabled
   const values=field.value==='名称'?[o.name]:field.value==='文字'?[o.text]:field.value==='图层'?[o.layer]:field.value==='标识'?[o.id]:field.value==='标签'?[o.tag]:[o.name,o.text,o.id,o.layer,o.tag]
   return values.some(v=>v!=null&&(mode.value==='精确'?v.toLocaleLowerCase()===keyword:v.toLocaleLowerCase().includes(keyword)))
  })
  if(!matches.length){message.value='没有匹配的图元';return}
  emit('select',matches.map(o=>o.id))
  return
 }
 if(tab.value===2&&!query.value){message.value='请输入查找内容';return}
 if(tab.value===1&&(!pattern.value||counters.value.some(c=>![c.start,c.step,c.pad].every(Number.isSafeInteger)||c.pad<0||c.pad>20))){
  message.value='请输入目标值和整数序号，补零位数为 0 到 20';return
 }
 const escaped=query.value.replace(/[.*+?^${}()|[\]\\]/g,'\\$&')
 const matcher=new RegExp(whole.value?'^'+escaped+'$':escaped,ignoreCase.value?'gi':'g')
 let changes=[]
 skipped.value=0
 let index=0
 for(const o of list){
  const original=field.value==='文字'?o.text:o.name
  if(original===undefined)continue
  if(!o.editable){
   if(tab.value===1||original.search(matcher)!==-1)skipped.value++
   continue
  }
  const value=tab.value===1?pattern.value.replace(/\{\$(a|[012])\}/g,(_,key)=>{
   if(key==='a')return original
   const c=counters.value[Number(key)]
   return String(c.start+index*c.step).padStart(c.pad,'0')
  }):original.replace(matcher,()=>replacement.value)
  index++
  if(value.length>(field.value==='文字'?1000:128)){message.value='结果过长，请缩短输入';return}
  if(value!==original)changes.push({id:o.id,field:field.value,before:original,value})
 }
 if(field.value!=='文字'){
  const resolved=resolveObjectRenames(props.scene,new Map(changes.map(row=>[row.id,row.value])))
  changes=changes.map(row=>({...row,value:resolved.get(row.id)??row.value}))
 }
 if(!changes.length){review.value=[];message.value=skipped.value?'匹配项均只读或没有变化，跳过只读 '+skipped.value+' 项':'没有可修改的匹配项';return}
if(!review.value.length || JSON.stringify(changes)!==JSON.stringify(review.value)){
  review.value=changes
  return
 }
 emit('apply',changes.map(({id,field,value})=>({id,field,value})))
 clearReview()
}
function switchTab(i:number){
 clearReview()
 tab.value=i
 field.value=i?'名称':'全局'
 scope.value=i&&props.ids.length?'选中':'全部'
 message.value=''
}
switchTab(0)
</script>
<template>
 <AppModal label="查找与替换" size="large" @dismiss="emit('close')">
  <section class="modal-card find-card">
   <header>查找与替换<button aria-label="关闭查找" @click="emit('close')">×</button></header>
   <nav><button v-for="(name,i) in tabs" :key="name" :aria-pressed="tab===i" @click="switchTab(i)">{{name}}</button></nav>
   <form @input="clearReview" @submit.prevent="run()">
    <label>目标<select v-model="scope"><option>全部</option><option>选中</option></select></label>
    <label v-if="!tab">模式<select v-model="mode"><option>模糊</option><option>精确</option></select></label>
    <label>类型<select v-model="field"><option v-if="!tab">全局</option><option>名称</option><option>文字</option><option v-if="!tab">图层</option><option v-if="!tab">标识</option><option v-if="!tab">标签</option></select></label>
    <label v-if="tab!==1">{{tab?'查找内容':'关键字'}}<input v-model="query" maxlength="256"></label>
    <template v-if="tab===1">
      <label>目标值<input v-model="pattern" maxlength="128"></label>
      <small>原值 {$a}，序号 {$0}、{$1}、{$2}</small>
      <div class="series"><span></span><span>当前值</span><span>步进</span><span>占位总长</span></div>
      <div v-for="(c,i) in counters" :key="i" class="series"><span>${{i}}</span>
       <input v-model.number="c.start" type="number" :aria-label="'当前值'+i"><input v-model.number="c.step" type="number" :aria-label="'步进'+i"><input v-model.number="c.pad" type="number" min="0" max="20" :aria-label="'占位总长'+i">
      </div>
    </template>
    <template v-if="tab===2">
     <label>替换为<input v-model="replacement" maxlength="1000"></label>
     <div><label>忽略大小写 <input type="checkbox" v-model="ignoreCase"></label> <label>全词匹配 <input type="checkbox" v-model="whole"></label></div>
    </template>
    <section v-if="tab&&review.length" class="change-review">
     <strong>待修改 {{review.length}} 项 · 跳过只读 {{skipped}} 项</strong>
     <p v-for="row in review.slice(0,30)" :key="row.id"><template v-if="row.field==='文字'">{{names.get(row.id)}} · </template>{{row.before}} → {{row.value}}</p>
     <small v-if="review.length>30">仅预览前 30 项，确认后应用全部变更</small>
    </section>
    <button class="execute" type="submit">{{tab?(review.length?'确认执行':'预览变更'):'选择'}}</button>
    <div v-if="!tab" class="quick">
     <button type="button" @click="run('visible')">全选可见</button><button type="button" @click="run('visible',false)">全选不可见</button>
     <button type="button" @click="run('selectable')">全选可选中</button><button type="button" @click="run('selectable',false)">全选不可选中</button>
     <button type="button" @click="run('duplicate')">全选同名</button>
    </div>
    <small v-else>范围内共 {{rows.length}} 项，跳过只读图元</small>
    <div role="status">{{message}}</div>
   </form>
  </section>
 </AppModal>
</template>
<style scoped>
.find-card{width:min(420px,95vw);font-size:12px;border-radius:0;background:var(--c-panel);overflow:auto;max-height:90vh}
header{display:flex;align-items:center;justify-content:space-between;background:var(--c-panel-2);font-size:14px;padding:5px 12px}
button{border:0;background:none;font-size:12px;min-height:26px}
.change-review{max-height:160px;overflow:auto;overflow-wrap:anywhere;background:var(--c-panel-2);padding:8px}.change-review p{margin:4px 0}
 button:hover,.execute{background:var(--c-primary-soft);color:var(--c-primary)}
header button{font-size:19px}
nav{padding:6px 8px 0}nav button{background:var(--c-top);color:var(--ui-chrome);margin-right:1px;border-radius:0}
nav button[aria-pressed=true]{background:var(--c-primary);color:var(--ui-on-accent)}
form{display:grid;gap:5px;padding:6px 10px}
form>label,.series{display:grid;grid-template-columns:74px 1fr;align-items:center;gap:4px}
.series{grid-template-columns:74px repeat(3,minmax(0,1fr))}
input:not([type=checkbox]),select{width:100%;min-width:0;height:30px;border:1px solid var(--c-line);border-radius:0}
.quick{display:grid;grid-template-columns:1fr 1fr}
</style>
