<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import TransformEditor from './TransformEditor.vue'
import BindingPointPicker from './BindingPointPicker.vue'
import {compileTransform, TransformDiagnostic} from '../../../../shared/scene/model/valueTransform'
import {runtimeText} from '../../../../shared/scene/model/runtimeBindings'
import { request, type Page, type Point, type Sample } from '../../../../shared/api/client'
import { boundedBindingRequest, validateBindingSave } from './manualBindingRequests'
import { ANIMATION_RANGE, validateManualBinding, type AnimationProperty } from './manualBindingValidation'
import { inspectManualBindingRemoval } from './manualBindingRemoval'
import BindingColorForm from './BindingColorForm.vue'
import {colorBindingParams,emptyColorBindingDraft,isColorOperator,previewColorBinding} from './colorBindingDraft'

type LayoutField='x'|'y'|'width'|'height'
const layoutField=(key:string)=>['x','y','width','height'].includes(key)
type Selection={id:string;type:string;geometry?:unknown;bindings:unknown[]}
type Saved={screenId:string;versionId:string;screenVersion:number}
const props=defineProps<{screenId:string;expectedVersion:number;scene:unknown;disabled:boolean;presetObjectId?:string;presetProperty?:AnimationProperty|'fill'|'stroke'|'text'|'visible'|LayoutField;local?:boolean;footerId?:string;initialPoint?:Point;initialOperator?:string}>()
const emit=defineEmits<{apply:[bindings:unknown[]];cancel:[];saved:[value:Saved];uncertain:[id:string];busyChange:[value:boolean]}>()
const objects=computed<Selection[]>(()=>{const s=props.scene;if(!s||typeof s!=='object'||!('objects' in s)||!Array.isArray(s.objects))return [];return s.objects.filter((v):v is Selection=>!!v&&typeof v==='object'&&typeof v.id==='string'&&typeof v.type==='string'&&['rect','ellipse','text','polyline','image','group'].includes(v.type)).map(v=>({...v,bindings:Array.isArray(v.bindings)?v.bindings:[]}))})
const object=ref(''),point=ref(''),property=ref<'text'|'visible'|LayoutField|'fill'|'stroke'|AnimationProperty>('visible'),op=ref('bool'),paramsJSON=ref(''),page=ref(1),items=ref<Point[]>([]),total=ref(0),loading=ref(false),busy=ref(false),error=ref('')
const pointSearch=ref(''),appliedSearch=ref('')
const authorableProperties=[{key:'visible',label:'布尔可见性'},{key:'text',label:'文本'},{key:'fill',label:'填充颜色'},{key:'stroke',label:'描边颜色'},{key:'level',label:'液位（矩形）'}]
const disabledReason='请先保存草稿并确认当前版本'
const ruleHints:Record<string,string>={mapRange:'区间包含下限、不含上限；越界时用默认值，质量异常时用未知值。',rangeColor:'区间包含下限、不含上限；未知色须与默认色、区间色不同。',enumColor:'真、假、未知使用三个不同颜色。'}
const colorDraft=ref(emptyColorBindingDraft())
const colorProperty=computed(()=>property.value==='fill'||property.value==='stroke'?property.value:null)
const colorOperator=computed(()=>colorProperty.value&&isColorOperator(op.value)?op.value:null)
const position=ref({min:0,max:100,dx:20,dy:0})
const interval=ref({start:0,end:100,mapped:0,fallback:0,unknown:0})
const rangeSpec=computed(()=>property.value==='rotation'||property.value==='opacity'||property.value==='level'?ANIMATION_RANGE[property.value]:null)
function defaultRule(p:typeof property.value){
 return p==='text'||layoutField(p)?'identity':p==='rotation'||p==='opacity'||p==='level'||p==='position'?'mapRange':p==='visible'||p==='blink'||p==='flow'||p==='spin'?'bool':'rangeColor'
}
watch(property,value=>{op.value=defaultRule(value)})
watch(rangeSpec,spec=>{if(spec){const [mapped,fallback,unknown]=spec.defaults;interval.value={start:0,end:100,mapped,fallback,unknown}}},{immediate:true})
watch(op,value=>{paramsJSON.value=value==='formatNumber'?'{"decimals":2,"suffix":""}':value==='enumText'?'{"map":{"0":"关闭","1":"开启"}}':value==='rangeColor'?'{"ranges":[{"min":0,"max":100,"color":"#00aa00"}],"defaultColor":"#dddddd","unknownColor":"#777777"}':value==='enumColor'?'{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#777777"}':''})
const decimals=ref(2),suffix=ref('')
function currentParams(){
 if(props.local&&op.value==='formatNumber')return JSON.stringify({decimals:decimals.value,suffix:suffix.value})
 if(property.value==='position')return JSON.stringify({ranges:[position.value]})
 if(colorOperator.value)return JSON.stringify(colorBindingParams(colorOperator.value,colorDraft.value))
 const spec=rangeSpec.value
 if(!spec)return paramsJSON.value
 const {start,end,mapped,fallback,unknown}=interval.value
 return JSON.stringify({ranges:[{min:start,max:end,[spec.field]:mapped}],[spec.fallback]:fallback,[spec.unknown]:unknown})
}
const original=computed(()=>objects.value.find(v=>v.id===object.value))
const current=computed(()=>original.value?.bindings.find((b:any)=>b?.property===property.value||(property.value==='text'&&b?.property==='value')) as Record<string,any>|undefined)
const selection=computed(()=>props.local&&original.value?{...original.value,bindings:original.value.bindings.filter(b=>b!==current.value)}:original.value)
const linked=ref<Point>()
const selectedPoint=computed(()=>items.value.find(v=>v.id===point.value)??(linked.value?.id===point.value?linked.value:undefined))
const colorValid=computed(()=>{
 if(!colorOperator.value)return true
 if(!selection.value||!selectedPoint.value)return false
 try{
  previewColorBinding({object:selection.value,point:selectedPoint.value,property:property.value,op:colorOperator.value,paramsJSON:currentParams()},'good',colorOperator.value==='enumColor'?true:0)
  return true
 }catch{return false}
})
const removeProperty=ref('')
const removableProperties=computed(()=>[...new Set((selection.value?.bindings||[]).flatMap(b=>b&&typeof b==='object'&&'property' in b&&typeof b.property==='string'&&b.property?[b.property]:[]))])
const chosenRemoval=computed(()=>props.local?current.value?.property:props.presetProperty||removeProperty.value)
const removal=computed(()=>inspectManualBindingRemoval(props.scene,object.value,chosenRemoval.value))
const alreadyBound=computed(()=>!props.local&&!!props.presetProperty&&removableProperties.value.includes(props.presetProperty))
const isRange=computed(()=>op.value==='mapRange'&&rangeSpec.value!==null)
watch(object,()=>{removeProperty.value='';error.value=''})
watch(()=>[props.presetObjectId,props.presetProperty,objects.value] as const,()=>{const preset=props.presetObjectId;if(!preset)return;const target=objects.value.find(item=>item.id===preset);if(!target)return;const fixed=props.presetProperty;if(object.value!==preset||(fixed&&property.value!==fixed)){object.value=preset;property.value=fixed||(target.type==='text'?'text':'fill');op.value=defaultRule(property.value);point.value='';error.value=''}},{immediate:true})
let active=true, sequence=0, pendingRead:AbortController|undefined
async function load(next:number,query=appliedSearch.value){
 const ticket=++sequence;pendingRead?.abort();const controller=new AbortController();pendingRead=controller
 loading.value=true;error.value='';point.value='';items.value=[];total.value=0;page.value=next;appliedSearch.value=query
 try{
  const data=await boundedBindingRequest(signal=>request<Page<Point>>(`/points?page=${next}&pageSize=100&q=${encodeURIComponent(query)}`,'GET',undefined,signal),controller,10000)
  if(!active||ticket!==sequence)return
  if(!data||!Array.isArray(data.items)||data.items.length>100||data.page!==next||data.pageSize!==100||!Number.isSafeInteger(data.total)||data.total<0||data.items.some(p=>!p||typeof p.id!=='string'||!/^[0-9a-f]{32}$/.test(p.id)||typeof p.name!=='string'||typeof p.code!=='string'||typeof p.type!=='string'||typeof p.connectionId!=='string'||p.archived!==false))throw Error('测点列表响应无效')
  items.value=data.items;total.value=data.total
 }catch(e){if(active&&ticket===sequence)error.value=controller.signal.aborted?'读取测点超时或已取消':e instanceof Error?e.message:'读取测点失败'}
 finally{if(pendingRead===controller)pendingRead=undefined;if(active&&ticket===sequence)loading.value=false}
}
function searchPoints(){
 if(props.disabled||busy.value||loading.value)return
 const value=pointSearch.value.trim()
 if(new TextEncoder().encode(value).length>120){point.value='';items.value=[];total.value=0;page.value=1;appliedSearch.value='';error.value='搜索条件不能超过 120 字节';return}
 void load(1,value)
}

const picking=ref(false),expanded=ref(true),source=ref<string>(props.local?current.value?.transformScript??'return value':'return value')
function choose(p:Point){sequence++;pendingRead?.abort();loading.value=false;linked.value=p;point.value=p.id;picking.value=false;error.value=''}
const script=computed(()=>/^return\s+value\s*;?$/.test(source.value.trim())?'':source.value)
const conversion=computed(()=>{
 if(!script.value)return {}
 try{return {run:compileTransform(script.value)}}catch(e){
  return {error:e instanceof TransformDiagnostic?{message:e.message,from:e.from,to:e.to}:{message:'脚本无效',from:0,to:0}}
 }
})
const sample=ref<Sample>()
watch(point,(id,_,cleanup)=>{
 sample.value=undefined
 if(!props.local||!id)return
 const controller=new AbortController()
 const read=async()=>{
  try{
   const data=await request<{items:Sample[]}>('/values/latest','POST',{pointIds:[id]},controller.signal)
   if(!controller.signal.aborted)sample.value=data.items.find(item=>item.pointId===id)
  }catch{if(!controller.signal.aborted)sample.value=undefined}
  if(!controller.signal.aborted)timer=setTimeout(read,1000)
 }
 let timer:ReturnType<typeof setTimeout>
 cleanup(()=>{controller.abort();clearTimeout(timer)})
 void read()
})
// Match runtime: interpret on a copy and never promote the input sample quality.
const liveConversion=computed(()=>{
 const reading=sample.value
 const run=conversion.value.run
 if(!run||!reading||reading.quality!=='good')return {}
 try{
  const result=run(reading,point.value,object.value,original.value?.type??'')
  if((op.value==='bool'||op.value==='enumColor')&&typeof result!=='boolean')throw Error('此规则需要转换返回布尔值')
  if((['mapRange','signedFlow','rangeColor','formatNumber'].includes(op.value)||layoutField(property.value))&&typeof result!=='number')
   throw Error('此规则需要转换返回数值')
  return {reading:{...reading,value:result}}
 }catch(e){return {error:e instanceof Error?e.message:'转换执行失败'}}
})
const textPreview=computed(()=>{
 if(conversion.value.error||liveConversion.value.error)return '转换未通过'
 const reading=liveConversion.value.reading??sample.value
 if(!reading||reading.quality!=='good')return '暂无有效数值'
 try{
  if(property.value!=='text')return String(reading.value)
  const params=currentParams()
  const result=runtimeText({property:'text',op:op.value,pointIds:[reading.pointId],...(params?{params:JSON.parse(params)}:{})},{[reading.pointId]:reading})
  return result.issue||result.text
 }catch(e){return e instanceof Error?e.message:'请检查格式'}
})
watch(source,()=>{error.value=''})
const multiRange=computed(()=>current.value?.op==='mapRange'&&current.value.params?.ranges?.length>1)
const replacingBlocked=computed(()=>props.local&&!!current.value&&(!removal.value.valid||multiRange.value))
function applyLocal(clear=false){
 const o=selection.value
 if(!o||props.disabled||replacingBlocked.value)return
 if(clear){emit('apply',o.bindings);return}
 if(!selectedPoint.value)return
 try{
  if(conversion.value.error)throw Error(conversion.value.error.message)
  if(liveConversion.value.error)throw Error(liveConversion.value.error)
  const input=selectedPoint.value
  const booleanOutput=op.value==='bool'&&input.type!=='int64'&&conversion.value.run
  const rule=validateManualBinding({object:o,point:booleanOutput?{...input,type:'bool'}:input,property:property.value,op:op.value,paramsJSON:currentParams()})
  const next:Record<string,unknown>={...current.value,property:property.value,pointIds:[selectedPoint.value.id],...rule}
  if(script.value)next.transformScript=script.value
  else delete next.transformScript
  if(rule.params===undefined)delete next.params
  emit('apply',[...o.bindings,next])
 }catch(e){error.value=e instanceof Error?e.message:'请检查转换参数'}
}
async function save(){if(props.local){applyLocal();return}if(props.disabled||busy.value||alreadyBound.value||!selection.value||!selectedPoint.value||!colorValid.value)return;try{validateManualBinding({object:selection.value,point:selectedPoint.value,property:property.value,op:op.value,paramsJSON:currentParams()})}catch(e){error.value=e instanceof Error?e.message:'绑定参数无效';return}if(!confirm(`确认将测点“${selectedPoint.value.name}”绑定到图元“${selection.value.id}”的${property.value}属性？此操作会创建新草稿。`))return
 if(props.disabled||busy.value||!selection.value||!selectedPoint.value)return
 const target=props.screenId,expected=props.expectedVersion,objectId=object.value,pointId=point.value,selectedProperty=property.value
 let selectedRule;try{selectedRule=validateManualBinding({object:selection.value,point:selectedPoint.value,property:selectedProperty,op:op.value,paramsJSON:currentParams()})}catch(e){error.value=e instanceof Error?e.message:'绑定参数无效';return}
 if(!Number.isSafeInteger(expected)||!Number.isSafeInteger(expected+1)){error.value='画面版本号无效，请重新选择画面';return}
 busy.value=true;error.value='';emit('busyChange',true);const controller=new AbortController();try{const response=await boundedBindingRequest(signal=>request<Saved>(`/screens/${target}/bindings`,'POST',{expectedVersion:expected,objectId,pointId,property:selectedProperty,...selectedRule},signal),controller,30000);const result=validateBindingSave(response,target,expected);if(active)emit('saved',result)}catch(e){if(active){error.value=`${controller.signal.aborted?'绑定请求超时':e instanceof Error?e.message:'绑定失败'}；结果可能已提交，请重新选择画面核对`;emit('uncertain',target)}}finally{if(active){busy.value=false;emit('busyChange',false)}}}
async function remove(){
 if(props.disabled||busy.value||!removal.value.valid)return
 const target=props.screenId,expected=props.expectedVersion,objectId=object.value,selectedProperty=chosenRemoval.value,preview=removal.value.preview
 if(!Number.isSafeInteger(expected)||!Number.isSafeInteger(expected+1)){error.value='画面版本号无效，请重新选择画面';return}
 if(!confirm(`确认移除图元“${objectId}”的“${selectedProperty}”绑定？此操作会创建新草稿，已发布画面不会改变。`))return
 if(props.disabled||busy.value||target!==props.screenId||expected!==props.expectedVersion||objectId!==object.value||selectedProperty!==chosenRemoval.value||!removal.value.valid||preview!==removal.value.preview){error.value='画面或绑定已变化，请重新核对';return}
 busy.value=true;error.value='';emit('busyChange',true);const controller=new AbortController()
 try{
  const response=await boundedBindingRequest(signal=>request<Saved>(`/screens/${target}/bindings/remove`,'POST',{expectedVersion:expected,objectId,property:selectedProperty},signal),controller,30000)
  const result=validateBindingSave(response,target,expected);if(active)emit('saved',result)
 }catch(e){if(active){error.value=`${controller.signal.aborted?'移除请求超时':e instanceof Error?e.message:'移除失败'}；结果可能已提交，请重新选择画面核对`;emit('uncertain',target)}}
 finally{if(active){busy.value=false;emit('busyChange',false)}}
}
watch(alreadyBound,(value,previous)=>{if(previous&&!value)void load(1)})
onMounted(async()=>{
 if(props.local&&props.initialPoint){if(property.value==='text'&&props.initialOperator==='formatNumber')op.value='formatNumber';choose(props.initialPoint);return}
 if(alreadyBound.value)return
 const prior=props.local?current.value:undefined
 const id=prior?.pointIds?.[0]
 if(!props.local)await load(1)
 else await Promise.resolve()
 if(!active||!prior||!id||replacingBlocked.value)return
 const params=prior.params??{}
 op.value=prior.op
 if(prior.op==='formatNumber'){decimals.value=params.decimals;suffix.value=params.suffix??''}
 if(isColorOperator(prior.op))colorDraft.value={...colorDraft.value,...params,...(params.ranges?{ranges:params.ranges.map((r:any,i:number)=>({...r,id:i+1}))}:{})}
 if(prior.op==='mapRange'){
  const r=params.ranges?.[0],spec=rangeSpec.value
  if(r&&spec)interval.value={start:r.min,end:r.max,mapped:r[spec.field],fallback:params[spec.fallback],unknown:params[spec.unknown]}
  if(r&&property.value==='position')position.value={...r}
 }
 const initial=sequence
 try{
  const found=items.value.find(p=>p.id===id)??await request<Point>('/points/'+encodeURIComponent(id))
  if(!active||sequence!==initial||point.value)return
  linked.value=found;point.value=id
  if(prior.op==='enumText')paramsJSON.value=JSON.stringify(params,null,2)
 }catch{if(active&&sequence===initial)error.value='原测点不可用，可重新选择或清除绑定'}
});onBeforeUnmount(()=>{active=false;sequence++;pendingRead?.abort()})
</script>
<template>
 <section :class="{'preset-binding':presetProperty}">
  <h3 v-if="!presetProperty">手动添加测点绑定</h3>
  <p v-if="disabled" class="sub">请先保存草稿</p>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <p v-if="replacingBlocked" class="alert warning">{{multiRange?'已有多段映射，请在高级面板中编辑。':removal.message}}</p>
  <template v-else-if="!alreadyBound">
   <template v-if="local">
    <div class="point-field">测点选择
     <button type="button" aria-label="测点选择" :disabled="disabled" @click="picking=true">
      <span>{{selectedPoint?selectedPoint.name+' ('+selectedPoint.code+')':''}}</span>
      <svg viewBox="0 0 20 20" width="16" height="16" fill="none" stroke="currentColor"><path d="M2 16V4h6l2 2h6v3M2 16l3-7h13l-3 7z"/></svg>
     </button>
    </div>
    <BindingPointPicker v-if="picking" :initial="selectedPoint" @choose="choose" @cancel="picking=false"/>
    <div class="convert">
     <button type="button" :aria-expanded="expanded" @click="expanded=!expanded">数据转换<span></span></button>
     <TransformEditor v-if="expanded" v-model="source" :disabled="disabled" :error="conversion.error"/>
     <p v-else-if="conversion.error" role="alert">{{conversion.error.message}}</p>
     <p v-if="liveConversion.error" class="conversion-live" role="alert">当前测点无法执行此转换：{{liveConversion.error}}</p>
     <p v-else-if="conversion.run&&!liveConversion.reading" class="conversion-live sub">语法已通过，等待有效测点值验证执行结果。</p>
    </div>
   </template>
   <button v-else-if="presetObjectId" type="button" class="outline" :disabled="disabled||busy" @click="picking=true">点位选择</button>
   <BindingPointPicker v-if="!local&&picking" :initial="selectedPoint" @choose="choose" @cancel="picking=false"/>
   <form v-if="!local" class="inline-form" @submit.prevent="searchPoints"><label>搜索测点<input v-model="pointSearch" maxlength="120" :disabled="disabled||busy||loading"></label><button type="submit" class="outline" :disabled="disabled||busy||loading">搜索绑定测点</button></form>
   <div v-if="!layoutField(property)&&(!local||colorProperty||rangeSpec||['position','text','flow'].includes(property))" :class="{rules:local}">
   <div v-if="!local||!presetProperty||colorProperty||property==='text'||property==='flow'" class="inline-form">
    <template v-if="!presetProperty">
     <label>图元<select v-model="object" :disabled="disabled||busy"><option value="">请选择</option><option v-for="o in objects" :key="o.id" :value="o.id">{{o.id}} · {{o.type}}</option></select></label>
     <label>属性<select v-model="property" :disabled="disabled||busy"><option v-for="entry in authorableProperties" :key="entry.key" :value="entry.key">{{entry.label}}</option></select></label>
    </template>
    <label v-if="property==='flow'">{{local?'显示规则':'流向规则'}}<select v-model="op" :aria-label="local?'显示规则':undefined" :disabled="disabled||busy"><option value="bool">布尔启停</option><option value="signedFlow" title="正值正向、负值反向、零或坏质量停止">数值正反向</option></select></label>
    <label v-if="property==='text'">{{local?'显示规则':'文本规则'}}<select v-model="op" :aria-label="local?'显示规则':undefined" :disabled="disabled||busy"><option value="identity">原值</option><option value="formatNumber">数值格式</option><option value="enumText">枚举文本</option></select></label>
    <label v-if="property==='fill'||property==='stroke'">{{local?'显示规则':'颜色规则'}}<select v-model="op" :aria-label="local?'显示规则':undefined" :disabled="disabled||busy"><option value="rangeColor">数值区间</option><option value="enumColor">布尔颜色</option></select></label>
    <label v-if="!local">测点<select aria-label="测点" v-model="point" :disabled="disabled||busy||loading"><option value="">{{loading?'正在读取…':error&&!items.length?'读取失败':!items.length?'没有匹配测点':'请选择'}}</option><option v-if="linked&&!items.some(p=>p.id===linked?.id)" :value="linked.id">{{linked.name}} · {{linked.code}}</option><option v-for="p in items" :key="p.id" :value="p.id">{{p.name}} · {{p.code}} · {{p.type}}{{local?'':' · '+p.connectionId}}</option></select></label>
   </div>
   <div v-if="!local" class="quick compact"><button class="outline" :disabled="disabled||busy||loading||page<=1" @click="load(page-1)">上一页测点</button><span>{{page}} 页 · {{total}} 点</span><button class="outline" :disabled="disabled||busy||loading||page*100>=total" @click="load(page+1)">下一页测点</button></div>
   <p v-if="colorOperator&&selectedPoint" class="sub point-meta">测点类型 {{selectedPoint.type}}<span v-if="selectedPoint.unit"> · {{selectedPoint.unit}}</span></p>
   <BindingColorForm v-if="colorOperator&&colorProperty" v-model="colorDraft" :op="colorOperator" :property="colorProperty" :point="selectedPoint" :object="selection" :disabled="disabled||busy" />
   <fieldset v-else-if="property==='position'" class="interval" :disabled="disabled||busy">
    <legend>位置偏移区间</legend>
    <label>下限<input v-model.number="position.min" type="number" step="any"></label>
    <label>上限<input v-model.number="position.max" type="number" step="any"></label>
    <label>X 偏移<input v-model.number="position.dx" type="number" min="-4096" max="4096" step="any"></label>
    <label>Y 偏移<input v-model.number="position.dy" type="number" min="-4096" max="4096" step="any"></label>
   </fieldset>
   <fieldset v-else-if="isRange&&rangeSpec" class="interval" :disabled="disabled||busy">
    <legend :title="ruleHints.mapRange">数值区间</legend>
    <label>下限<input v-model.number="interval.start" type="number" step="any"></label>
    <label>上限<input v-model.number="interval.end" type="number" step="any"></label>
    <label>{{rangeSpec.label}}<input v-model.number="interval.mapped" type="number" step="any" :min="rangeSpec.min" :max="rangeSpec.max"></label>
    <label>默认值<input v-model.number="interval.fallback" type="number" step="any" :min="rangeSpec.min" :max="rangeSpec.max"></label>
    <label>未知值<input v-model.number="interval.unknown" type="number" step="any" :min="rangeSpec.min" :max="rangeSpec.max"></label>
   </fieldset>
   <div v-else-if="local&&op==='formatNumber'" class="inline-form numeric-fields"><label>小数位数<input v-model.number="decimals" type="number" min="0" max="6"></label><label>单位后缀<input v-model="suffix" maxlength="64"></label></div>
   <label v-else-if="!['identity','bool','signedFlow'].includes(op)" :title="ruleHints[op]">规则参数（JSON）<textarea v-model="paramsJSON" :disabled="disabled||busy" rows="4" spellcheck="false" class="binding-json"></textarea></label>
   </div>
   <Teleport v-if="local" :to="footerId ? '#'+footerId : 'body'" :disabled="!footerId" defer>
   <div class="binding-actions">
    <span v-if="selectedPoint" class="text-preview">预览 <strong>{{textPreview}}</strong></span>
    <button type="button" class="primary" :disabled="disabled||loading||!selectedPoint||!colorValid||!!conversion.error||!!liveConversion.error" @click="save">确定</button>
    <button type="button" class="outline clear" :disabled="!current||disabled||loading" @click="applyLocal(true)">清除</button>
    <button type="button" class="outline" @click="emit('cancel')">取消</button>
   </div>
   </Teleport>
   <button v-else class="primary" :title="disabled?disabledReason:undefined" :disabled="disabled||busy||loading||!selection||!selectedPoint||!colorValid" @click="save">确认添加绑定</button>
  </template>
  <template v-if="selection && (alreadyBound || (!presetProperty && selection.bindings.length))">
   <h3 v-if="!presetProperty">移除已保存的绑定</h3>
   <label v-if="!presetProperty">待移除绑定属性<select v-model="removeProperty" :disabled="disabled||busy"><option value="">请选择</option><option v-for="name in removableProperties" :key="name" :value="name">{{name}}</option></select></label>
   <template v-if="chosenRemoval"><p v-if="!removal.valid" class="alert warning">{{removal.message}}</p><label>待移除绑定内容<textarea readonly :value="removal.preview" aria-label="待移除绑定内容" rows="5" class="binding-json"></textarea></label><button type="button" class="outline" :disabled="disabled||busy||!removal.valid" @click="remove">确认移除此绑定</button></template>
  </template>
 </section>
</template>

<style scoped>
.text-preview{display:flex;align-items:center;gap:16px;padding:10px 12px;background:var(--c-panel-2);color:var(--c-text-2);border-radius:4px;font-size:13px;overflow-wrap:anywhere}
.text-preview strong{color:var(--c-primary);font-variant-numeric:tabular-nums}
.preset-binding>.inline-form.numeric-fields{grid-template-columns:repeat(2,minmax(0,1fr))}
.binding-actions{display:flex;justify-content:flex-end;gap:10px;padding-top:16px;border-top:1px solid var(--c-line)}
.preset-binding,.preset-binding>.inline-form,.preset-binding>.inline-form>label{display:grid;gap:7px}
.preset-binding select,.preset-binding input{min-width:0;width:100%}
.preset-binding .compact{display:flex;justify-content:space-between;align-items:center;gap:4px;font-size:11px;flex-wrap:wrap}
.preset-binding .compact button{padding:4px}
.interval{min-inline-size:0;display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:6px;border:1px solid var(--c-line);margin:4px 0;padding:7px}
.interval label{display:grid;gap:4px}
.interval input,.binding-json{display:block;width:100%;min-width:0}
.binding-json{font:12px monospace}
.point-meta{margin:2px 0}
.preset-binding{gap:10px}
.preset-binding>.inline-form{gap:10px}
.preset-binding .primary{width:100%;min-height:32px}
.preset-binding :is(input,select):not([type=checkbox]){border-radius:5px}
.point-field{display:grid;gap:10px;font-size:14px}
.point-field button,.convert>button{display:flex;align-items:center;justify-content:space-between;width:100%;background:var(--c-panel);color:var(--c-text-2);font:inherit}
.point-field button{height:32px;border-radius:2px;border:1px solid var(--c-line);padding:0 12px}
.point-field span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.point-field button:hover{border-color:var(--c-primary)}
.convert{border-block:1px solid var(--c-line-light)}
.convert>button{padding:0 12px 0 0;border:0;height:48px;font-size:13px;color:var(--c-text)}
.convert>button span{border:solid var(--c-text-2);border-width:0 1px 1px 0;width:7px;height:7px;transform:rotate(-45deg)}
.convert>button[aria-expanded=true] span{transform:rotate(45deg)}
.convert>div:last-child{margin-bottom:18px}
.convert [role=alert]{color:var(--c-bad)}
.conversion-live{font-size:12px;margin:8px 0 12px}
.rules{font-size:13px;min-width:0}
.rules .inline-form{margin:6px 0}
.preset-binding>div:not(.binding-actions):not(.convert):not(.point-field)>.inline-form{display:grid;gap:8px}
.preset-binding>div>.inline-form>label{display:grid;min-width:0;gap:4px}
.preset-binding>.rules>.inline-form>label{grid-template-columns:max-content minmax(0,1fr);align-items:center;gap:8px}
.binding-actions{border:none;gap:12px;align-items:center;padding:0;flex-wrap:wrap;background:var(--c-panel)}
.binding-actions button{min-width:60px;height:32px;border-radius:2px;padding:0 12px;flex:none;font-size:14px}
.binding-actions button.primary{background:var(--c-primary);border-color:var(--c-primary);width:auto}
.binding-actions button.clear{background:var(--c-bad-soft);color:var(--c-bad);border-color:var(--status-invalid-border);opacity:1}
.binding-actions .text-preview{margin-right:auto;min-width:0;padding:0;background:none;gap:8px;white-space:nowrap}
.text-preview strong{overflow:hidden;text-overflow:ellipsis}
</style>
