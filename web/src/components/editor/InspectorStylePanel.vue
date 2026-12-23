<script setup lang="ts">
import BindingLink from './BindingLink.vue'
import PropertyBindingDialog from './PropertyBindingDialog.vue'
import {supportsAnimation,ANIMATION_LABEL,type AnimationProperty} from '../../features/screens/editor/bindings/manualBindingValidation'
import {ref as fieldMessage} from 'vue'
import { computed, ref, watch, type ObjectDirective } from 'vue'
import { deletableSelectionIDs, objectLayer, mgpGroupDisplayBox, mgpGroupMoveMembers, objectDisplayBox, objectDisplayIssue, objectDisplayable, objectPropertiesEditable, objectInspectable, objectReadonlyReasons } from '../../features/screens/editor/editorCapabilities'
import { batchTargets } from '../../features/screens/editor/editorInputRules'
import { color, record, typeLabel } from '../../features/screens/editor/editorSceneModel'
import { objectNames } from '../../features/screens/editor/editorObjectNames'
import { objectPivot, rotationDegrees } from '../../features/screens/editor/editorOperations'

// Keep the operator's uncommitted input in the native control. A pending
// input changes parent state before change/blur: a regular :value binding
// would patch the old Scene value back into the control during that render.
const editorValue = (value: unknown): string => value == null ? '' : String(value)
const vEditorValue: ObjectDirective<HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement, unknown> = {
  mounted(element, {value}) { element.value = editorValue(value) },
  updated(element, {value, oldValue}) {
    if (!Object.is(oldValue, value)) element.value = editorValue(value)
  },
}

const props = defineProps<{
  bindingShortcut?: {objectId:string;point?:import('../../shared/api/client').Point;property:import('./PropertyBindingDialog.vue').EditableProperty;operator?:string}
  scene: unknown
  readCapabilities?: <T>(read:(document:unknown)=>T)=>T
  selected: Record<string, any> | null
  selectedIds: string[]
  filtering?: boolean
  pending: boolean
}>()
const emit = defineEmits<{
  'edit-binding':[id:string,bindings:unknown[]]
  'consume-binding-shortcut':[]
  change: [key: string, event: Event]
  'finish-input': [key: string, event: Event]
  'reset-pivot': []
  'toggle-visible': []
  'toggle-locked': []
  remove: []
  'select-group': [direction: 'parent' | 'children']
  'open-advanced': [kind: 'binding' | 'navigation']
}>()
const selected = computed(() => props.selected)
const layerName=computed(()=>{
  const id=selected.value?.layerId
  const layers=record(props.scene).layers
  const layer=Array.isArray(layers)?layers.map(record).find(item=>item.id===id):undefined
  return typeof layer?.name==='string'&&layer.name.trim()?layer.name:String(id||'—')
})
const names=computed(()=>objectNames(props.scene))
const objectTitle=computed(()=>selected.value ? names.value.get(String(selected.value.id)) ?? '图元' : '图元属性')
const collapsed = ref(new Set<string>())
function toggleSection(name:string) {
  if (!collapsed.value.delete(name)) collapsed.value.add(name)
}
const multiSelected = computed(() => props.selectedIds.length > 1)
const multiline = ref(false)
watch(()=>props.selected?.id,()=>{multiline.value=false})
const hasBreaks = computed(()=>String(record(selected.value?.geometry).text??'').includes('\n'))
function inspect<T>(read:(document:unknown)=>T):T{
 return props.readCapabilities?props.readCapabilities(read):read(props.scene)
}
const batch = computed(()=>props.selectedIds.length>1?inspect(document=>batchTargets(document,props.selectedIds)):[])
const textBatch = computed(()=>batch.value.length>0 && batch.value.every(item=>item.type==='text'))
function sharedStyle(key:string, fallback:string|number) {
  const values=batch.value.map(item=>record(item.style)[key]??fallback)
  return values.every(v=>v===values[0]) ? values[0] : ''
}
const selectedEditable = computed(() => !!selected.value && inspect(document=>objectPropertiesEditable(document, selected.value)))
const selectedDeletable = computed(() => !!selected.value && !!inspect(document=>deletableSelectionIDs(document, [String(selected.value?.id)])))
const selectedInspectable = computed(() => !!selected.value && inspect(document=>objectInspectable(document, selected.value)))
const selectedGroupBox = computed(() => selected.value ? inspect(document=>mgpGroupDisplayBox(document, selected.value)) : null)
const sourceSymbol = computed(() => record(record(selected.value?.compat).mgpSymbol))
const selectedReadonlyText = computed(() => selectedGroupBox.value ? (inspect(document=>mgpGroupMoveMembers(document, selected.value)) ? '可整体拖动；组合属性和缩放暂不可编辑' : '组合含无法安全移动的子项，整体移动暂不可用') : selected.value ? inspect(document=>objectReadonlyReasons(document, selected.value)).join('、') : '')
const selectedBox = computed(() => selectedGroupBox.value ?? (inspect(document=>selected.value && objectDisplayable(document, selected.value) ? objectDisplayBox(document, selected.value) : null)))
const displayIssue = computed(() => selected.value ? inspect(document=>objectDisplayIssue(document, selected.value)) : '')
const selectedBindings = computed(() => Array.isArray(selected.value?.bindings) ? selected.value!.bindings as unknown[] : [])
const labels={x:'横坐标',y:'纵坐标',width:'宽度',height:'高度',text:'文本内容',fill:'填充颜色',stroke:'描边颜色',visible:'可见性',...ANIMATION_LABEL}
const paintFields=[
 {key:'fill',label:'填充',fallback:'#172b3a'},
 {key:'stroke',label:'描边',fallback:'#476b86'},
] as const
type Property=keyof typeof labels
const editing=ref<Property>()
const initialBinding=ref<typeof props.bindingShortcut>()
watch(()=>props.selected?.id,()=>{editing.value=undefined})
const bindingLocked=computed(()=>props.pending||props.selected?.locked===true||inspect(document=>objectLayer(document,props.selected)?.locked===true))
const available=computed(()=>{
 const o=selected.value
 if(!o||multiSelected.value||!['rect','ellipse','text','polyline','image','group'].includes(o.type))return []
 return (Object.keys(labels) as Property[]).filter(key=>{
  if(['x','y','width','height'].includes(key))return ['rect','ellipse','image','text'].includes(o.type)
  if(key==='text')return o.type==='text'
  if(key==='fill')return ['rect','ellipse','text','group'].includes(o.type)||o.type==='polyline'&&o.geometry?.closed
  if(key==='stroke')return ['rect','ellipse','polyline','group'].includes(o.type)
  return key==='visible'||supportsAnimation(key as AnimationProperty,o.type,o.geometry)
 })
})
watch(()=>props.bindingShortcut, shortcut=>{
 if(!shortcut||shortcut.objectId!==props.selected?.id||!available.value.includes(shortcut.property)||bindingLocked.value)return
 initialBinding.value=shortcut
 editing.value=shortcut.property
 emit('consume-binding-shortcut')
},{immediate:true})
watch(editing,value=>{if(!value)initialBinding.value=undefined})
function linked(key:Property){
 return selectedBindings.value.some(b=>record(b).property===key||(key==='text'&&record(b).property==='value'))
}
function applyBinding(bindings:unknown[]){
 if(selected.value)emit('edit-binding',String(selected.value.id),bindings)
 editing.value=undefined
}
const selectedActions = computed(() => Array.isArray(selected.value?.actions) ? selected.value!.actions as unknown[] : [])
// Commit valid spinner steps before Vue renders the pending state across the workbench.
function liveFont(event: Event) {
  const value = Number((event.target as HTMLInputElement).value)
  if (value >= 1 && value <= 512) onInputChange('fontSize', event)
}
function onInputChange(key: string, event: Event) { emit('change', key, event) }
function onInputFinish(key: string, event: Event) { emit('finish-input', key, event) }
function resetPivot() { emit('reset-pivot') }
function toggleVisible() { emit('toggle-visible') }
function toggleLocked() { emit('toggle-locked') }
function removeObject() { emit('remove') }
function selectGroup(direction: 'parent' | 'children') { emit('select-group', direction) }
function openAdvanced(kind: 'binding' | 'navigation') { emit('open-advanced', kind) }
const fieldHint = fieldMessage('')
function checkField(event:Event){
 const input=event.target
 fieldHint.value=input instanceof HTMLInputElement && input.type==='number' && (!input.value || !input.validity.valid)
  ? (input.closest('label')?.textContent?.trim() || '数值')+' · '+(input.validationMessage || '请输入数值') : ''
}
</script>

<template>
  <div v-if="selected&&selectedEditable" :key="selected.id" class="style-form" @input="checkField" @focusout="fieldHint=''">
    <small v-if="fieldHint" role="status" class="field-hint">{{fieldHint}}</small>
    <div class="form-head">
      <strong :title="objectTitle">{{objectTitle}}</strong>
      <p class="sub">{{typeLabel(selected.type)}} · 图层 {{layerName}}</p>
      <span v-if="selected.actions?.length" class="mono object-id" :title="selected.id">ID {{selected.id}}</span>
    </div>
    <section class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('控制')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('控制')" @click="toggleSection('控制')">控制</button></h4>
      <div class="field-grid">
        <div class="bind-field"><label>可见<input type="checkbox" :checked="selected.visible!==false" :disabled="pending" @change="toggleVisible()"></label><BindingLink v-if="available.includes('visible')" :label="labels.visible" :bound="linked('visible')" :disabled="bindingLocked" @click="editing='visible'"/></div>
        <label>锁定<input type="checkbox" :checked="!!selected.locked" :disabled="pending" @change="toggleLocked()"></label>
      </div>
    </section>
    <section class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('位置与尺寸')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('位置与尺寸')" @click="toggleSection('位置与尺寸')" aria-label="位置与尺寸">布局<span hidden>位置与尺寸</span></button><BindingLink v-if="available.includes('position')" :label="labels.position" :bound="linked('position')" :disabled="pending" @click="editing='position'"/></h4>
      <div class="field-grid">
        <div class="bind-field"><label>横坐标<input type="number" :data-editor-key="selected.id+':x'" v-editor-value="selected.transform[4]" @change="onInputChange('x', $event)" @blur="onInputFinish('x', $event)"></label><BindingLink v-if="available.includes('x')" :label="labels.x" :bound="linked('x')" :disabled="bindingLocked" @click="editing='x'"/></div>
        <div class="bind-field"><label>纵坐标<input type="number" :data-editor-key="selected.id+':y'" v-editor-value="selected.transform[5]" @change="onInputChange('y', $event)" @blur="onInputFinish('y', $event)"></label><BindingLink v-if="available.includes('y')" :label="labels.y" :bound="linked('y')" :disabled="bindingLocked" @click="editing='y'"/></div>
        <div class="bind-field"><label>宽度<input type="number" min="1" :data-editor-key="selected.id+':width'" v-editor-value="record(selected.geometry).width" @change="onInputChange('width', $event)" @blur="onInputFinish('width', $event)"></label><BindingLink v-if="available.includes('width')" :label="labels.width" :bound="linked('width')" :disabled="bindingLocked" @click="editing='width'"/></div>
        <div class="bind-field"><label>高度<input type="number" min="1" :data-editor-key="selected.id+':height'" v-editor-value="record(selected.geometry).height" @change="onInputChange('height', $event)" @blur="onInputFinish('height', $event)"></label><BindingLink v-if="available.includes('height')" :label="labels.height" :bound="linked('height')" :disabled="bindingLocked" @click="editing='height'"/></div>
        <div class="bind-field"><label>角度<input type="number" min="0" max="360" step="0.1" :data-editor-key="selected.id+':rotation'" v-editor-value="rotationDegrees(selected.transform) ?? 0" @change="onInputChange('rotation', $event)" @blur="onInputFinish('rotation', $event)"></label><BindingLink v-if="available.includes('rotation')" :label="labels.rotation" :bound="linked('rotation')" :disabled="pending" @click="editing='rotation'"/></div>
      </div>
    </section>
    <section class="form-section advanced-field-group">
      <h4 :class="{folded:!filtering&&collapsed.has('旋转中心')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('旋转中心')" @click="toggleSection('旋转中心')">旋转中心</button></h4>
      <div class="field-grid">
        <label>中心 X%<input type="number" min="0" max="100" step="0.1" :data-editor-key="selected.id+':pivotX'" v-editor-value="objectPivot(selected)[0]*100" @change="onInputChange('pivotX', $event)" @blur="onInputFinish('pivotX', $event)"></label>
        <label>中心 Y%<input type="number" min="0" max="100" step="0.1" :data-editor-key="selected.id+':pivotY'" v-editor-value="objectPivot(selected)[1]*100" @change="onInputChange('pivotY', $event)" @blur="onInputFinish('pivotY', $event)"></label>
      </div>
      <div class="form-actions"><button type="button" class="outline" :disabled="pending" @click="resetPivot()">复位旋转中心</button></div>
    </section>
    <section v-if="selected.type==='text'" class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('文本')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('文本')" @click="toggleSection('文本')">文本</button> <button type="button" class="text-button" :disabled="hasBreaks||pending" :aria-pressed="multiline||hasBreaks" @click="multiline=!multiline">{{multiline||hasBreaks?'多行编辑中':'多行编辑'}}</button></h4>
      <div class="bind-field text-content"><label class="field">内容
        <textarea v-if="multiline||hasBreaks" rows="3" :data-editor-key="selected.id+':text'" v-editor-value="record(selected.geometry).text" maxlength="1000" @change="onInputChange('text', $event)" @blur="onInputFinish('text', $event)"></textarea>
        <input v-else :data-editor-key="selected.id+':text'" v-editor-value="record(selected.geometry).text" maxlength="1000" @change="onInputChange('text', $event)" @blur="onInputFinish('text', $event)">
      </label><BindingLink v-if="available.includes('text')" :label="labels.text" :bound="linked('text')" :disabled="pending" @click="editing='text'"/></div>
      <label class="field">字体<input type="text" placeholder="默认（sans-serif）" maxlength="160" spellcheck="false" autocomplete="off" :data-editor-key="selected.id+':fontFamily'" v-editor-value="record(selected.style).fontFamily" @change="onInputChange('fontFamily', $event)" @blur="onInputFinish('fontFamily', $event)"></label>
      <div class="field-grid">
        <label>字号<input type="number" min="1" max="512" :data-editor-key="selected.id+':fontSize'" v-editor-value="record(selected.style).fontSize||16" @input="liveFont" @change="onInputChange('fontSize', $event)" @blur="onInputFinish('fontSize', $event)"></label>
        <label>换行<select :data-editor-key="selected.id+':textWrap'" v-editor-value="record(selected.style).textWrap||'normal'" @change="onInputChange('textWrap',$event)"><option value="normal">自动</option><option value="none">仅手动</option></select></label>
      </div>
    </section>
    <section v-if="selected.type==='polyline'" class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('线型')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('线型')" @click="toggleSection('线型')">线型</button></h4>
      <label class="field">起点箭头<select :data-editor-key="selected.id+':startArrow'" v-editor-value="record(selected.style).startArrow||'none'" @change="onInputChange('startArrow', $event)"><option value="none">无</option><option value="angle">角形</option><option value="arrow">箭头</option><option value="triangle">三角</option><option value="circle">圆点</option><option value="diamond">菱形</option></select></label>
      <label class="field">终点箭头<select :data-editor-key="selected.id+':endArrow'" v-editor-value="record(selected.style).endArrow||'none'" @change="onInputChange('endArrow', $event)"><option value="none">无</option><option value="angle">角形</option><option value="arrow">箭头</option><option value="triangle">三角</option><option value="circle">圆点</option><option value="diamond">菱形</option></select></label>
      <label class="field">虚线<input type="text" maxlength="200" placeholder="如 8,4（空为实线）" :data-editor-key="selected.id+':dashPattern'" v-editor-value="((record(selected.style).dashPattern as unknown[])||[]).join(',')" @change="onInputChange('dashPattern', $event)"></label>
    </section>
    <section v-if="selected.type==='polyline'&&record(selected.geometry).bezier" class="form-section advanced-field-group">
      <h4 :class="{folded:!filtering&&collapsed.has('贝塞尔控制点')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('贝塞尔控制点')" @click="toggleSection('贝塞尔控制点')">贝塞尔控制点</button></h4>
      <label class="field">控制点 JSON<textarea :data-editor-key="selected.id+':bezier'" v-editor-value="JSON.stringify(record(selected.geometry).bezier)" rows="2" @change="onInputChange('bezier', $event)" @blur="onInputFinish('bezier', $event)"></textarea></label>
    </section>
    <section class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('外观')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('外观')" @click="toggleSection('外观')">外观</button></h4>
      <div class="paint-row" role="group" aria-label="图元颜色">
        <div v-for="field in paintFields" :key="field.key" class="paint-cell">
          <label class="paint-field">{{field.label}}
            <input type="color" :data-editor-key="selected.id+':'+field.key" v-editor-value="color(record(selected.style)[field.key],field.fallback)" @change="onInputChange(field.key,$event)" @blur="onInputFinish(field.key,$event)">
          </label>
          <BindingLink v-if="available.includes(field.key)" :label="labels[field.key]" :bound="linked(field.key)" :disabled="bindingLocked" @click="editing=field.key"/>
        </div>
      </div>
    </section>
    <section class="binding-fields" v-if="available.length">
      <template v-for="key in available" :key="key">
        <div v-if="!selectedEditable||!['visible','text','fill','stroke','position','rotation','x','y','width','height'].includes(key)" class="binding-line">
          <span>{{labels[key]}}</span>
          <BindingLink :label="labels[key]" :bound="linked(key)" :disabled="bindingLocked" @click="editing=key"/>
        </div>
      </template>
    </section>
    <section class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('操作')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('操作')" @click="toggleSection('操作')">操作</button></h4>
      <div class="form-actions">
        <button v-if="selected.parentId" type="button" class="outline" :disabled="pending" @click="selectGroup('parent')">选择父组</button>
        <button type="button" class="outline" :disabled="pending" @click="toggleVisible()">{{selected.visible===false?'显示图元':'隐藏图元'}}</button>
        <button type="button" class="outline" :disabled="pending" @click="toggleLocked()">{{selected.locked===true?'解锁图元':'锁定图元'}}</button>
        <button v-if="selectedDeletable" type="button" class="danger" @click="removeObject()">删除图元</button>
      </div>
    </section>
  </div>
  <div v-else-if="selected&&selectedInspectable" :key="selected.id+':readonly'" class="style-form readonly-inspector">
    <div class="form-head">
      <strong :title="objectTitle">{{objectTitle}}</strong>
      <p class="sub">{{selectedGroupBox?'组合对象':'只读图元'}} · 图层 {{layerName}}</p>
      <span v-if="selected.actions?.length" class="mono object-id" :title="selected.id">ID {{selected.id}}</span>
    </div>
    <section class="binding-fields" v-if="available.length">
      <template v-for="key in available" :key="key">
        <div v-if="!selectedEditable||!['visible','text','fill','stroke','position','rotation','x','y','width','height'].includes(key)" class="binding-line">
          <span>{{labels[key]}}</span>
          <BindingLink :label="labels[key]" :bound="linked(key)" :disabled="bindingLocked" @click="editing=key"/>
        </div>
      </template>
    </section>
    <p class="alert warning readonly-banner">{{selectedGroupBox?'':'只读：'}}{{selectedReadonlyText}}</p>
    <section class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('只读属性')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('只读属性')" @click="toggleSection('只读属性')">只读属性</button></h4>
      <dl class="kv readonly-kv">
        <template v-if="selectedGroupBox&&sourceSymbol.libraryName"><dt>符号库名称</dt><dd>{{sourceSymbol.libraryName}}</dd></template>
        
        <template v-if="selectedBox"><dt>显示位置</dt><dd class="mono">X {{selectedGroupBox?Math.round(selectedBox.x):selectedBox.x}} · Y {{selectedGroupBox?Math.round(selectedBox.y):selectedBox.y}}</dd><dt>显示尺寸</dt><dd class="mono">{{selectedGroupBox?Math.round(selectedBox.width):selectedBox.width}} × {{selectedGroupBox?Math.round(selectedBox.height):selectedBox.height}}</dd><dt>显示旋转</dt><dd class="mono">{{Math.round(selectedBox.rotation*100)/100}}°</dd></template>
        <dt>绑定</dt><dd>{{selectedBindings.length}} 项</dd>
        <dt>动作</dt><dd>{{selectedActions.length}} 项</dd>
        <template v-if="selected.parentId"><dt>父组</dt><dd>{{names.get(String(selected.parentId)) ?? '组合'}}</dd></template>
        <template v-if="Object.keys(record(selected.style)).length"><dt>样式字段</dt><dd class="mono">{{Object.keys(record(selected.style)).join('、')}}</dd></template>
      </dl>
    </section>
    <section class="form-section">
      <h4 :class="{folded:!filtering&&collapsed.has('可见与高级配置')}"><button class="section-toggle" type="button" :disabled="pending||filtering" :aria-expanded="filtering||!collapsed.has('可见与高级配置')" @click="toggleSection('可见与高级配置')">可见与高级配置</button></h4>
      <div class="form-actions">
        <button v-if="selected.parentId" type="button" class="outline" :disabled="pending" @click="selectGroup('parent')">选择父组</button>
        <button v-if="selected.type==='group'" type="button" class="outline" :disabled="pending" @click="selectGroup('children')">选择子图元</button>
        <button v-if="selected.type==='group'&&selectedDeletable" type="button" class="danger" :disabled="pending" @click="removeObject()">删除组合</button>
        <button type="button" class="outline" :disabled="pending" @click="toggleVisible()">{{selected.visible===false?'显示图元':'隐藏图元'}}</button>
        <button type="button" class="outline" :disabled="pending" @click="toggleLocked()">{{selected.locked===true?'解锁图元':'锁定图元'}}</button>
      </div>
    </section>
  </div>
  <template v-else-if="multiSelected">
    <section :key="selectedIds.join(',')" class="form-section">
      <h4>已选择 {{selectedIds.length}} 个图元</h4>
      <template v-if="batch.length">
        <div class="paint-row" role="group" aria-label="选区颜色">
          <label v-for="field in paintFields" :key="field.key" class="paint-field">{{field.label}}
            <input type="color" :data-editor-key="'batch:'+field.key" v-editor-value="sharedStyle(field.key,field.fallback)||field.fallback" @change="onInputChange(field.key,$event)">
          </label>
        </div>
        <div v-if="textBatch" class="field-grid">
          <label>字号<input type="number" min="1" max="512" placeholder="混合" data-editor-key="batch:fontSize" v-editor-value="sharedStyle('fontSize',16)" @input="liveFont" @change="onInputChange('fontSize',$event)" @blur="onInputFinish('fontSize',$event)"></label>
          <label>换行<select data-editor-key="batch:textWrap" v-editor-value="sharedStyle('textWrap','normal')" @change="onInputChange('textWrap',$event)"><option value="" disabled>混合</option><option value="normal">自动</option><option value="none">仅手动</option></select></label>
        </div>
      </template>
      <p v-else class="sub">选区包含只读或不支持编辑的图元，无法批量修改样式。</p>
    </section>
    <div class="form-actions"><button type="button" class="danger" :disabled="pending" @click="removeObject()">删除选中图元</button></div>
  </template>
  <div v-else-if="selected" class="alert warning">该图元无法绘制：{{displayIssue||'类型或结构不在可视编辑器支持范围'}}。原数据保留，请使用 JSON 编辑或静态预览核对。</div>
  <div v-else class="empty-state"><span class="empty-icon" aria-hidden="true">◇</span><p>未选择图元</p></div>
  <PropertyBindingDialog v-if="editing&&selected" :key="selected.id+editing" :object-id="selected.id" :scene="scene" :editing="editing" :initial-point="initialBinding?.point" :initial-operator="initialBinding?.operator" :disabled="bindingLocked" @cancel="editing=undefined" @apply="applyBinding"/>
</template>

<style scoped>
.style-form{display:flex;flex-direction:column;gap:10px}
.form-head strong{display:block;font-size:13px;color:var(--c-text)}
.identity-detail{font-size:11px;color:var(--c-muted)}
.identity-detail code{overflow-wrap:anywhere}
.form-head p{margin-top:2px;overflow-wrap:anywhere}
.form-section{padding-top:0;display:flex;flex-direction:column;gap:6px}
.form-section h4{margin:0;font-size:12px;font-weight:600;color:var(--c-text-2)}
.field-grid{display:grid;grid-template-columns:1fr 1fr;gap:6px 8px}
.field-grid label{display:grid;grid-template-columns:auto minmax(0,1fr);align-items:center;gap:5px;font-size:11.5px;color:var(--c-text-2);min-width:0}
.field{display:flex;flex-direction:column;gap:3px;font-size:11.5px;color:var(--c-text-2);min-width:0}
.field-grid select,.field-grid input{min-width:0;width:100%;min-height:26px}
.field input,.field select{width:100%;min-height:28px}
.field textarea{width:100%;min-height:48px;resize:vertical}
.field input[type='color']{padding:2px;min-height:30px}
.form-actions{display:flex;flex-wrap:wrap;gap:6px}
.form-actions button{padding:5px 10px;font-size:12px}
.readonly-inspector .readonly-banner{margin:0}
.readonly-kv{font-size:11.5px}
button:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
.form-section h4{min-height:30px;background:var(--c-panel-2);color:var(--c-text);padding:0 6px}
.section-toggle{display:flex;align-items:center;gap:10px;flex:1;height:30px;padding:0;border:0;background:none;color:inherit;font:inherit}
.section-toggle::before{content:'';width:6px;height:6px;border:solid currentColor;border-width:0 1px 1px 0;transform:rotate(45deg) translateY(-2px)}
.folded .section-toggle::before{transform:rotate(-45deg)}
.form-section h4.folded ~ *{display:none}
.field-grid input,.field-grid select{height:28px}

.bind-field,.binding-line{display:flex;align-items:center;min-width:0;gap:3px}
.bind-field label{flex:1;min-width:0}
.text-content{align-items:flex-end}
.binding-fields{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:4px 12px}
.binding-line{justify-content:space-between;font-size:12px;color:var(--c-text-2)}

.style-form{gap:4px}
.form-head{display:grid;grid-template-columns:1fr auto;align-items:center;gap:2px 8px;padding:2px 4px}
.form-head strong{overflow:hidden;white-space:nowrap;text-overflow:ellipsis}
.form-head p{margin:0;font-size:12px}
.form-head .object-id{grid-column:1/-1;font-size:12px;color:var(--c-text-2);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;user-select:text}
.identity-detail{grid-column:1/-1;display:flex}
.identity-detail summary{float:left;margin-right:8px;cursor:pointer}
.form-section{gap:2px}
.form-section h4{margin:0 -10px;padding:0 10px;background:var(--c-panel-2)}
.field-grid,.binding-fields{grid-template-columns:minmax(0,1fr);gap:2px}
.field-grid label,.field{display:grid;grid-template-columns:72px minmax(0,1fr);align-items:center;gap:6px;font-size:12px;color:var(--c-text);min-height:32px}
.field-grid>label,.form-section>label,.bind-field:not(:has(.bind-link)){padding-right:27px}
.field-grid :is(select,input),.field :is(select,input,textarea){height:32px;border-radius:0;border-color:var(--c-line);font-size:12px}
.paint-row{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:4px 10px;min-width:0}
.paint-cell{display:flex;align-items:flex-end;gap:4px;min-width:0}
.paint-field{display:grid;gap:3px;flex:1;min-width:0;font-size:12px;color:var(--c-text)}
.paint-field input[type=color]{box-sizing:border-box;display:block;min-width:0;width:100%;height:32px;padding:3px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel)}
.paint-row :deep(.bind-link){margin-bottom:3px}
.paint-field input:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
.text-content{align-items:center}
.binding-line{min-height:32px}
.field-grid input[type=checkbox]{width:14px;height:14px;margin:0;accent-color:var(--c-primary)}
</style>
