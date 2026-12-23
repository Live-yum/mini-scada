<script setup lang="ts">
import {objectNames} from '../editorObjectNames'
import { typeLabel } from '../editorSceneModel'
import { SCENE_OBJECT_LIMIT } from '../../../../shared/scene/model/sceneLimits'
import {computed, onBeforeUnmount, ref, watch} from 'vue'
import {request, type Connection, type Page, type Point} from '../../../../shared/api/client'
import {boundedBindingRequest} from './manualBindingRequests'
import {boundCandidateSelection, candidatePageScope, candidateSelectionSummary} from '../../screensImport'

type Mapping={objectId:string;property:'visible'|'text';pointId:string}
type Candidate={id:string;name:string;objectId:string;source:string;confidence:string;x:number|null;y:number|null;mapping:Mapping|null}
type Match={id:string;code:string;name:string;connection:string;device:string;address:string;type:string;enabled:boolean;match:string}
type SceneObject={id:string;type:string;layerId:string;name:string}
const props=defineProps<{batchId:string;screenId:string;version:number;disabled:boolean;selectedCandidateIds?:string[];candidateTotal?:number|null}>()
const emit=defineEmits<{'busy-change':[value:boolean];'version-change':[value:{batchId:string;version:number}];uncertain:[batchId:string];'highlight':[value:{x:number;y:number}|null];'candidates-page':[value:{offset:number;items:Candidate[];more:boolean;version:number;total:number|null}];'selection-change':[ids:string[]]}>()
const highlightId=ref('')
function toggleHighlight(item:Candidate){if(highlightId.value===item.id){highlightId.value='';emit('highlight',null);return}if(typeof item.x!=='number'||typeof item.y!=='number'||!Number.isFinite(item.x)||!Number.isFinite(item.y)){error.value='该候选没有可用坐标，无法定位预览';return}highlightId.value=item.id;error.value='';emit('highlight',{x:item.x,y:item.y})}
const candidates=ref<Candidate[]>([]), matches=ref<Match[]>([]), connections=ref<Connection[]>([]), points=ref<Point[]>([]), objects=ref<SceneObject[]>([])
const offset=ref(0),more=ref(false),loaded=ref(false),busy=ref(false),mutating=ref(false),uncertain=ref(false),editable=ref(false),error=ref(''),notice=ref(''),selected=ref(''),total=ref(0),truncated=ref(false),sensitive=ref(false),connection=ref(''),connectionTotal=ref(0)
const objectQuery=ref(''),objectId=ref(''),property=ref<''|'visible'|'text'>(''),pointId=ref(''),pointQuery=ref(''),pointPage=ref(1),pointTotal=ref(0),pointApplied=ref('')
const base=computed(()=>`/imports/${encodeURIComponent(props.batchId)}`), blocked=computed(()=>props.disabled||busy.value||mutating.value||uncertain.value)
const selectedCandidate=computed(()=>candidates.value.find(c=>c.id===selected.value))
const checked=ref<Set<string>>(new Set())
const pendingOnPage=computed(()=>candidates.value.filter(c=>!c.mapping))
const checkedPending=computed(()=>candidates.value.filter(c=>checked.value.has(c.id)&&!c.mapping))
// D08: the loaded page is bounded and its range is shown. Selection is kept by
// stable candidate id across pages: paging/marquee only replaces this page's part.
const pageScope=computed(()=>candidatePageScope(offset.value,candidates.value.length,more.value,typeof props.candidateTotal==='number'?props.candidateTotal:null))
const selectionSummary=computed(()=>candidateSelectionSummary([...checked.value],candidates.value))
const CHECKED_LIMIT=1000
function commitChecked(ids:string[]){
 const next=boundCandidateSelection(ids,CHECKED_LIMIT)
 if(ids.length>next.length&&next.length>=CHECKED_LIMIT)error.value=`单次最多选择 ${CHECKED_LIMIT} 个候选，请分批确认`
 const same=next.length===checked.value.size&&next.every(id=>checked.value.has(id))
 if(same)return
 checked.value=new Set(next)
 emit('selection-change',next)
}
function toggleChecked(id:string){const next=new Set(checked.value);if(next.has(id))next.delete(id);else next.add(id);commitChecked([...next])}
function selectAllPending(){commitChecked([...checked.value,...pendingOnPage.value.map(c=>c.id)])}
function clearChecked(){commitChecked([])}
// The parent stores the merged full selection (all pages), so adopting it keeps
// off-page ids while dropping candidates that became mapped on this page.
function applyExternalSelection(){
 const ids=Array.isArray(props.selectedCandidateIds)?props.selectedCandidateIds:[]
 const mappedOnPage=new Set(candidates.value.filter(c=>c.mapping).map(c=>c.id))
 commitChecked(boundCandidateSelection(ids,CHECKED_LIMIT).filter(id=>!mappedOnPage.has(id)))
}
watch(()=>props.selectedCandidateIds,applyExternalSelection,{deep:true})
const compatibleObjects=computed(()=>objects.value.filter(o=>property.value==='text'?o.type==='text':property.value==='visible'&&['rect','ellipse','text','polyline','image','group'].includes(o.type)))
const filteredObjects=computed(()=>compatibleObjects.value.filter(o=>[o.id,o.name].some(value=>value.toLowerCase().includes(objectQuery.value.trim().toLowerCase()))))
const shownObjects=computed(()=>filteredObjects.value.slice(0,100))
const compatiblePoints=computed(()=>points.value.filter(p=>property.value==='visible'?p.type==='bool':property.value==='text'&&['bool','int32','float32','float64','text'].includes(p.type)))
let active=true,opened=false,sequence=0,reader:AbortController|undefined,writer:AbortController|undefined,lastAppliedVersion=props.version
const idPattern=/^[0-9a-f]{32}$/
function mappingValid(m:unknown):m is Mapping {if(!m||typeof m!=='object'||Array.isArray(m))return false;const v=m as Record<string,unknown>;return typeof v.objectId==='string'&&v.objectId.length>0&&v.objectId.length<=256&&(v.property==='visible'||v.property==='text')&&typeof v.pointId==='string'&&idPattern.test(v.pointId)}
function invalidate(){selected.value='';matches.value=[];pointId.value='';objectId.value='';property.value='';notice.value=''}
function markUncertain(message:string){uncertain.value=true;error.value=message;emit('uncertain',props.batchId)}
function readScene(value:unknown):SceneObject[]{
 if(!value||typeof value!=='object'||Array.isArray(value))throw Error('暂存画面响应无效')
 const scene=value as {mode?:unknown;layers?:unknown;objects?:unknown};if(!Array.isArray(scene.layers)||!Array.isArray(scene.objects)||scene.objects.length>SCENE_OBJECT_LIMIT)throw Error('暂存画面结构无效')
 editable.value=scene.mode==='editable'
 const names=objectNames(scene)
 const layers=new Set(scene.layers.filter((l:any)=>l&&typeof l.id==='string'&&l.visible!==false).map((l:any)=>l.id))
 return scene.objects.filter((o:any)=>o&&typeof o.id==='string'&&o.id.length>0&&o.id.length<=256&&typeof o.type==='string'&&typeof o.layerId==='string'&&layers.has(o.layerId)&&['rect','ellipse','text','polyline','image','group'].includes(o.type)).map((o:any)=>({id:o.id,type:o.type,layerId:o.layerId,name:names.get(o.id)??typeLabel(o.type)}))
}
async function load(start:number){
 if(props.disabled||mutating.value||uncertain.value)return
 // D08: bounded page loading. Never ask beyond the documented offset window and
 // always render which slice of the (possibly truncated) candidate list is shown.
 const safeStart=Number.isSafeInteger(start)&&start>=0&&start<=10000?start:0
 const ticket=++sequence;reader?.abort();const controller=new AbortController();reader=controller;busy.value=true;error.value='';invalidate()
 try{
  const [page,conns,scene]=await boundedBindingRequest((signal:AbortSignal)=>Promise.all([request<{items:Candidate[];more:boolean;version:number;offset?:number}>(`${base.value}/screens/${props.screenId}/candidates?offset=${safeStart}`,'GET',undefined,signal),request<Page<Connection>>('/connections?page=1&pageSize=100','GET',undefined,signal),request<{scene:unknown}>(`${base.value}/screens/${props.screenId}/scene`,'GET',undefined,signal)]),controller,15000) as [{items:Candidate[];more:boolean;version:number;offset?:number},Page<Connection>,{scene:unknown}]
  if(!active||ticket!==sequence)return
  if(!page||!Array.isArray(page.items)||page.items.length>100||typeof page.more!=='boolean'||!Number.isSafeInteger(page.version)||!conns||!Array.isArray(conns.items)||!Number.isSafeInteger(conns.total))throw Error('候选响应无效')
  if(page.version!==props.version){markUncertain('批次版本已变化，请重新恢复暂存批次');return}
  if(page.items.some(x=>!x||!idPattern.test(x.id)||typeof x.name!=='string'||(x.mapping!==null&&!mappingValid(x.mapping))))throw Error('候选映射响应无效')
  if(new Set(page.items.map(x=>x.id)).size!==page.items.length)throw Error('候选响应包含重复 ID')
  candidates.value=page.items;more.value=page.more;offset.value=safeStart;connections.value=conns.items;connectionTotal.value=conns.total;objects.value=readScene(scene.scene);loaded.value=true;applyExternalSelection()
  emit('candidates-page',{offset:safeStart,items:page.items,more:page.more,version:page.version,total:typeof props.candidateTotal==='number'?props.candidateTotal:null})
 }catch(e){if(active&&ticket===sequence)error.value=controller.signal.aborted?'读取候选或画面超时':e instanceof Error?e.message:'读取候选失败'}
 finally{if(reader===controller)reader=undefined;if(active&&ticket===sequence)busy.value=false}
}
async function search(item:Candidate){
 if(blocked.value)return
 const ticket=++sequence;reader?.abort();const controller=new AbortController();reader=controller;busy.value=true;error.value='';invalidate()
 try{const query=new URLSearchParams({caseSensitive:String(sensitive.value)});if(connection.value)query.set('connectionId',connection.value);const result=await boundedBindingRequest((signal:AbortSignal)=>request<{items:Match[];total:number;truncated:boolean}>(`${base.value}/candidates/${item.id}/matches?${query}`,'GET',undefined,signal),controller,15000) as {items:Match[];total:number;truncated:boolean};if(!active||ticket!==sequence)return;if(!result||!Array.isArray(result.items)||result.items.length>100||!Number.isSafeInteger(result.total)||typeof result.truncated!=='boolean')throw Error('匹配响应无效');matches.value=result.items;total.value=result.total;truncated.value=result.truncated;selected.value=item.id;void loadPoints(1,'')}
 catch(e){if(active&&ticket===sequence)error.value=controller.signal.aborted?'查询匹配超时':e instanceof Error?e.message:'查询匹配失败'}finally{if(reader===controller)reader=undefined;if(active&&ticket===sequence)busy.value=false}
}
async function loadPoints(page:number,query:string){
 if(props.disabled||mutating.value||uncertain.value)return
 const q=query.trim();if(new TextEncoder().encode(q).length>120){error.value='测点搜索条件不能超过 120 字节';return}
 const ticket=++sequence;reader?.abort();const controller=new AbortController();reader=controller;busy.value=true;error.value='';pointId.value='';points.value=[];pointTotal.value=0
 try{const data=await boundedBindingRequest((signal:AbortSignal)=>request<Page<Point>>(`/points?page=${page}&pageSize=20&q=${encodeURIComponent(q)}`,'GET',undefined,signal),controller,10000) as Page<Point>;if(!active||ticket!==sequence)return;if(!data||!Array.isArray(data.items)||data.items.length>20||data.page!==page||data.pageSize!==20||!Number.isSafeInteger(data.total)||data.total<0||data.items.some(p=>!p||!idPattern.test(p.id)||typeof p.code!=='string'||typeof p.name!=='string'||typeof p.type!=='string'||p.archived===true))throw Error('测点响应无效');points.value=data.items;pointTotal.value=data.total;pointPage.value=page;pointApplied.value=q}
 catch(e){if(active&&ticket===sequence)error.value=controller.signal.aborted?'读取测点超时':e instanceof Error?e.message:'读取测点失败'}finally{if(reader===controller)reader=undefined;if(active&&ticket===sequence)busy.value=false}
}
async function update(action:'confirm'|'revoke'){
 if(blocked.value||!editable.value||!selectedCandidate.value||!Number.isSafeInteger(props.version)||!Number.isSafeInteger(props.version+1))return
 const candidate=selectedCandidate.value,expected=props.version,batch=props.batchId
 if(action==='confirm'&&(!property.value||!shownObjects.value.some(o=>o.id===objectId.value)||!compatiblePoints.value.some(p=>p.id===pointId.value))){error.value='请明确选择属性、兼容的图元和测点';return}
 if(action==='revoke'&&!candidate.mapping)return
 const body=action==='confirm'?{expectedVersion:expected,candidateId:candidate.id,action,objectId:objectId.value,property:property.value,pointId:pointId.value}:{expectedVersion:expected,candidateId:candidate.id,action}
 mutating.value=true;emit('busy-change',true);error.value='';notice.value='';const controller=new AbortController();writer=controller
 try{
  const result=await boundedBindingRequest((signal:AbortSignal)=>request<{version:number;candidateId:string;mapping:Mapping|null}>(`${base.value}/mappings`,'POST',body,signal),controller,20000) as {version:number;candidateId:string;mapping:Mapping|null}
  if(!active)return
  if(!result||result.version!==expected+1||result.candidateId!==candidate.id||(action==='revoke'?result.mapping!==null:!mappingValid(result.mapping)||result.mapping.objectId!==objectId.value||result.mapping.pointId!==pointId.value||result.mapping.property!==property.value))throw Error('映射响应无效')
  candidate.mapping=result.mapping;lastAppliedVersion=result.version;emit('version-change',{batchId:batch,version:result.version});applyExternalSelection();objectId.value='';pointId.value='';notice.value=action==='confirm'?'已暂存映射；提交草稿后仍需检查运行效果。':'已撤销暂存映射。'
 }catch(e){if(active)markUncertain(`${controller.signal.aborted?'请求超时或已取消':e instanceof Error?e.message:'映射请求失败'}；结果可能已变更，请重新恢复暂存批次核对。`)}
 finally{if(writer===controller)writer=undefined;mutating.value=false;emit('busy-change',false)}
}

type ImportReport={
 batch:{id:string;kind:string;mode:string;status:string;version:number}
 screens:Array<{id:string;name:string;sourcePath:string;status:string;candidates:number;confirmed:number;pending:number}>
 candidates:{total:number;confirmed:number;pending:number}
 mappings:number
 diagnostics:{bySeverity:Record<string,number>;byCode:Array<{severity:string;code:string;count:number}>}
 unresolved:{items:Array<{candidateId:string;name:string;screen:string;sourceObjectId:string;rawExpression:string;confidence:string;x:number;y:number}>;truncated:boolean}
}
const report=ref<ImportReport|null>(null), reportBusy=ref(false), reportError=ref('')
function validReport(value:unknown):value is ImportReport{
 if(!value||typeof value!=='object'||Array.isArray(value))return false
 const v=value as Record<string,any>
 if(!v.batch||typeof v.batch.id!=='string'||!Number.isSafeInteger(v.batch.version))return false
 if(!v.candidates||!Number.isSafeInteger(v.candidates.total)||!Number.isSafeInteger(v.candidates.confirmed)||!Number.isSafeInteger(v.candidates.pending))return false
 if(!Number.isSafeInteger(v.mappings)||!Array.isArray(v.screens)||!Array.isArray(v.diagnostics?.byCode)||!Array.isArray(v.unresolved?.items))return false
 if(v.screens.length>1000||v.diagnostics.byCode.length>1000||v.unresolved.items.length>500)return false
 return true
}
async function loadReport(){
 if(!opened||reportBusy.value||blocked.value)return
 reportBusy.value=true;reportError.value=''
 const controller=new AbortController()
 try{const data=await boundedBindingRequest((signal:AbortSignal)=>request<unknown>(`${base.value}/report`,'GET',undefined,signal),controller,15000) as unknown;if(!active)return;if(!validReport(data))throw Error('报告响应无效');report.value=data}
 catch(e){if(active)reportError.value=controller.signal.aborted?'读取报告超时':e instanceof Error?e.message:'读取报告失败'}
 finally{reportBusy.value=false}
}
async function batchRevoke(){
 if(blocked.value||!editable.value)return
 const mapped=candidates.value.filter(c=>c.mapping)
 if(!mapped.length){error.value='本页没有已确认映射可撤销';return}
 if(!Number.isSafeInteger(props.version))return
 mutating.value=true;emit('busy-change',true);error.value='';notice.value=''
 const controller=new AbortController();writer=controller
 try{
  const actions=mapped.map(c=>({candidateId:c.id,action:'revoke'})),expected=props.version,batch=props.batchId
  const result=await boundedBindingRequest((signal:AbortSignal)=>request<{version:number;results:Array<{candidateId:string;action:string}>}>(`${base.value}/mappings/batch`,'POST',{expectedVersion:expected,actions},signal),controller,30000)
  if(!active)return
  if(!result||result.version!==expected+1||!Array.isArray(result.results)||result.results.length!==mapped.length)throw Error('批量撤销响应无效')
  for(const item of mapped)item.mapping=null
  lastAppliedVersion=result.version
  emit('version-change',{batchId:batch,version:result.version})
  notice.value=`已批量撤销 ${mapped.length} 条暂存映射。`
  void loadReport()
 }catch(e){if(active)markUncertain(`${controller.signal.aborted?'请求超时或已取消':e instanceof Error?e.message:'批量撤销失败'}；结果可能已变更，请重新恢复暂存批次核对。`)}
 finally{if(writer===controller)writer=undefined;mutating.value=false;emit('busy-change',false)}
}
async function batchConfirm(){
 if(blocked.value||!editable.value)return
 const targets=checkedPending.value
 if(!targets.length){error.value='请先勾选待确认候选';return}
 if(!property.value||!shownObjects.value.some(o=>o.id===objectId.value)||!compatiblePoints.value.some(p=>p.id===pointId.value)){error.value='请先明确选择属性、兼容的图元和测点';return}
 if(targets.length>100){error.value='单次最多批量确认 100 条';return}
 if(!Number.isSafeInteger(props.version))return
 const mapping={objectId:objectId.value,property:property.value as 'visible'|'text',pointId:pointId.value}
 mutating.value=true;emit('busy-change',true);error.value='';notice.value=''
 const controller=new AbortController();writer=controller
 try{
  const actions=targets.map(c=>({candidateId:c.id,action:'confirm',...mapping})),expected=props.version,batch=props.batchId
  const result=await boundedBindingRequest((signal:AbortSignal)=>request<{version:number;results:Array<{candidateId:string;action:string}>}>(`${base.value}/mappings/batch`,'POST',{expectedVersion:expected,actions},signal),controller,30000)
  if(!active)return
  if(!result||result.version!==expected+1||!Array.isArray(result.results)||result.results.length!==targets.length)throw Error('批量确认响应无效')
  for(const item of targets)item.mapping={...mapping}
  lastAppliedVersion=result.version
  emit('version-change',{batchId:batch,version:result.version})
  commitChecked([]);objectId.value='';pointId.value=''
  notice.value=`已批量确认 ${targets.length} 条暂存映射；提交草稿后仍需检查运行效果。`
  void loadReport()
 }catch(e){if(active)markUncertain(`${controller.signal.aborted?'请求超时或已取消':e instanceof Error?e.message:'批量确认失败'}；结果可能已变更，请重新恢复暂存批次核对。`)}
 finally{if(writer===controller)writer=undefined;mutating.value=false;emit('busy-change',false)}
}
function toggle(event:Event){opened=(event.currentTarget as HTMLDetailsElement).open;if(opened&&!loaded.value)void load(0)}
watch(()=>props.version,value=>{if(value!==lastAppliedVersion){lastAppliedVersion=value;loaded.value=false;invalidate();candidates.value=[];if(opened&&!props.disabled&&!uncertain.value)void load(offset.value)}})
watch(()=>props.disabled,value=>{if(!value&&opened&&!loaded.value&&!uncertain.value&&!busy.value)void load(offset.value)})
watch(shownObjects,items=>{if(objectId.value&&!items.some(o=>o.id===objectId.value))objectId.value=''})
watch(property,()=>{objectId.value='';pointId.value=''})
onBeforeUnmount(()=>{active=false;sequence++;reader?.abort();if(writer){writer.abort();emit('uncertain',props.batchId)}})
</script>
<template>
 <details @toggle="toggle"><summary>查看导入测点候选</summary>
  <p class="sub">匹配仅供参考，不会自动绑定。请核对画面后明确选择实际图元、属性及测点；暂仅支持布尔可见性和文字单点显示，不恢复原厂动态行为。</p>
  <p v-if="loaded&&!editable" class="sub">当前批次不是可编辑模式，不能配置候选映射。</p>
  <p v-if="uncertain" class="alert error" role="alert">结果需要重新核对，请重新恢复暂存批次。</p><p v-if="error" class="alert error" role="alert">{{error}}</p><button v-if="error&&!loaded" type="button" class="outline" :disabled="busy" @click="load(offset)">重试本页候选</button><p v-if="notice" class="visually-hidden">{{notice}}</p>
  <div class="quick"><label>限定连接<select v-model="connection" :disabled="blocked" @change="invalidate"><option value="">全部连接</option><option v-for="c in connections" :key="c.id" :value="c.id">{{c.name}}</option></select></label><label><input v-model="sensitive" type="checkbox" :disabled="blocked" @change="invalidate"> 规范化时区分大小写</label></div>
  <p v-if="connectionTotal>connections.length" class="sub">连接选择仅显示前 {{connections.length}} 项。</p><p v-if="loaded && !candidates.length" class="sub">此画面没有已提取的测点候选。</p><p v-if="loaded && candidates.length" class="sub">选择范围：当前候选页（{{pageScope.text}}）；预览标注与该页同步，翻页后按候选 ID 保留已选项，不会因翻页丢失。</p><p v-if="selectionSummary.offPage" class="sub">其他页还有 {{selectionSummary.offPage}} 条已选候选；批量确认只提交本页所选（{{selectionSummary.onPage}} 条），请翻回对应页确认。</p>
  <div class="quick"><button type="button" class="outline" :disabled="blocked" @click="loadReport">{{reportBusy?'读取报告…':'刷新导入报告'}}</button><button type="button" class="outline" :disabled="blocked||!editable||!candidates.some(c=>c.mapping)" @click="batchRevoke">批量撤销本页已确认</button><button type="button" class="outline" :disabled="blocked||!editable||!pendingOnPage.length" @click="selectAllPending">全选本页待确认（{{pendingOnPage.length}}）</button><button type="button" class="outline" :disabled="blocked||!checked.size" @click="clearChecked">取消选择（已选 {{selectionSummary.selected}}）</button><button type="button" class="primary" :disabled="blocked||!editable||!checkedPending.length||!objectId||!pointId" @click="batchConfirm">批量确认本页所选（{{checkedPending.length}}）</button></div>
  <p v-if="reportError" class="alert error" role="alert">{{reportError}}</p>
  <template v-if="report">
   <p class="sub">报告：候选 {{report.candidates.total}} · 已确认 {{report.candidates.confirmed}} · 待确认 {{report.candidates.pending}} · 映射 {{report.mappings}} · 批次版本 {{report.batch.version}}</p>
   <p v-for="(count,severity) in report.diagnostics.bySeverity" :key="severity" class="sub">诊断 {{severity}}：{{count}}</p>
   <div v-if="report.diagnostics.byCode.length" class="table-wrap"><table><thead><tr><th>严重度</th><th>代码</th><th>数量</th></tr></thead><tbody><tr v-for="item in report.diagnostics.byCode.slice(0,20)" :key="item.severity+item.code"><td>{{item.severity}}</td><td>{{item.code}}</td><td>{{item.count}}</td></tr></tbody></table></div>
   <p class="sub">未解析候选 {{report.unresolved.items.length}} 条<template v-if="report.unresolved.truncated">（已截断，仅显示前 500 条）</template>，需人工选择或明确跳过。</p>
   <div v-if="report.unresolved.items.length" class="table-wrap"><table><thead><tr><th>名称</th><th>画面</th><th>表达式</th><th>置信度</th><th>位置</th></tr></thead><tbody><tr v-for="item in report.unresolved.items.slice(0,100)" :key="item.candidateId"><td>{{item.name}}</td><td>{{item.screen}}</td><td><code>{{item.rawExpression || '—'}}</code></td><td>{{item.confidence}}</td><td>{{Number.isFinite(item.x)&&Number.isFinite(item.y)?`${item.x}, ${item.y}`:'未知'}}</td></tr></tbody></table></div>
  </template>
  <div v-for="item in candidates" :key="item.id"><div class="quick"><input v-if="!item.mapping" type="checkbox" :checked="checked.has(item.id)" :aria-label="'选择候选 '+item.name" @change="toggleChecked(item.id)"><strong>{{item.name}}</strong><span>来源对象：{{objects.find(o=>o.id===item.objectId)?.name ?? '未定位'}} · 位置：{{item.x === null || item.y === null ? '未知' : `${item.x}, ${item.y}`}} · {{item.mapping?'已确认':'未确认'}}</span><button v-if="item.x!==null&&item.y!==null" type="button" class="outline" @click="toggleHighlight(item)">{{highlightId===item.id?'取消定位':'定位预览'}}</button><button type="button" class="outline" :disabled="blocked" @click="search(item)">查询匹配并配置</button></div>
   <div v-if="selected===item.id"><p class="sub">{{total===0?'没有名称匹配的测点，仍可手动搜索':`找到 ${total} 个名称匹配${total>1?'，存在歧义':''}${truncated?'，仅显示前 100 个':''}`}}；不会自动选择。</p>
    <div v-if="matches.length" class="table-wrap"><table><thead><tr><th>匹配方式</th><th>连接 / 设备</th><th>测点</th><th>地址</th><th>类型 / 状态</th></tr></thead><tbody><tr v-for="m in matches" :key="m.id"><td>{{m.match}}</td><td>{{m.connection}} / {{m.device || '—'}}</td><td>{{m.name}} ({{m.code}})</td><td>{{m.address}}</td><td>{{m.type}} / {{m.enabled?'启用':'停用'}}</td></tr></tbody></table></div>
    <p v-if="item.mapping" class="sub">当前映射：{{objects.find(o=>o.id===item.mapping?.objectId)?.name ?? '图元'}} · {{item.mapping.property}} · 测点 {{item.mapping.pointId}} <button type="button" class="outline" :disabled="blocked||!editable" @click="update('revoke')">撤销映射</button></p>
    <template v-else><div class="inline-form"><label>绑定属性<select v-model="property" :disabled="blocked"><option value="">请选择属性</option><option value="visible">布尔可见性</option><option value="text">文字显示</option></select></label><label>搜索图元名称或 ID<input v-model.trim="objectQuery" :disabled="blocked" maxlength="256"></label><label>目标图元<select v-model="objectId" :disabled="blocked"><option value="">请选择实际图元</option><option v-for="o in shownObjects" :key="o.id" :value="o.id">{{o.name}} · {{typeLabel(o.type)}}</option></select></label></div>
    <p v-if="filteredObjects.length>100" class="sub">前 100 项 · 可按名称或 ID 筛选</p><div class="inline-form"><label>搜索测点代码、名称或别名<input v-model="pointQuery" maxlength="120" :disabled="blocked" @keyup.enter.prevent="loadPoints(1,pointQuery)"></label><button type="button" class="outline" :disabled="blocked" @click="loadPoints(1,pointQuery)">搜索测点</button><label>目标测点<select v-model="pointId" :disabled="blocked"><option value="">请选择实际测点</option><option v-for="p in compatiblePoints" :key="p.id" :value="p.id">{{p.code}} · {{p.name}} · {{p.type}}</option></select></label><button type="button" class="primary" :disabled="blocked||!editable||!objectId||!pointId" @click="update('confirm')">确认映射</button></div>
    <div class="quick"><button type="button" class="outline" :disabled="blocked||pointPage<=1" @click="loadPoints(pointPage-1,pointApplied)">上一页测点</button><span>第 {{pointPage}} 页 · 共 {{pointTotal}} 条（仅显示兼容类型）</span><button type="button" class="outline" :disabled="blocked||pointPage*20>=pointTotal" @click="loadPoints(pointPage+1,pointApplied)">下一页测点</button></div></template>
   </div>
  </div><div v-if="loaded" class="quick"><button type="button" class="outline" :disabled="blocked || !offset" @click="load(Math.max(0,offset-100))">上一页候选</button><span>{{pageScope.text}}<template v-if="selectionSummary.selected"> · 已选 {{selectionSummary.selected}} 条（本页 {{selectionSummary.onPage}} 条）</template></span><button type="button" class="outline" :disabled="blocked || !more" @click="load(offset+100)">下一页候选</button><button v-if="error" type="button" class="outline" :disabled="busy" @click="load(offset)">重试本页候选</button></div>
 </details>
</template>
