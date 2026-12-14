<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { ANIMATION_PROPERTIES, actionText, bindingParamsText, pointIdsText, propertyLabel } from '../../features/screens/editor/editorSceneModel'
import BindingCandidates from '../../features/screens/editor/bindings/BindingCandidates.vue'
import { ANIMATION_LABEL, ANIMATION_ORDER, supportsAnimation, type AnimationProperty } from '../../features/screens/editor/bindings/manualBindingValidation'
import PipeFlowAppearance from '../../features/screens/editor/bindings/PipeFlowAppearance.vue'
import type {PipeFlowAppearance as FlowAppearance} from '../../shared/scene/model/pipeFlow'
import PropertyBindingDialog,{type EditableProperty} from './PropertyBindingDialog.vue'
import BindingLink from './BindingLink.vue'
import ManualBinding from '../../features/screens/editor/bindings/ManualBinding.vue'

const props = defineProps<{
  tab: 'style' | 'animation' | 'interaction' | 'binding'
  selected: Record<string, any> | null
  scene: unknown
  screenId: string
  expectedVersion: number
  disabled: boolean
  flowAppearanceDisabled?:boolean
}>()
const emit = defineEmits<{
  'edit-binding':[id:string,bindings:unknown[]]
  'apply-flow-appearance': [id:string,value:FlowAppearance]
  'open-advanced': [kind: 'binding' | 'navigation']
  'binding-saved': [value: { screenId: string; versionId: string; screenVersion: number }]
  'binding-uncertain': [id: string]
  'binding-busy': [value: boolean]
}>()
const editing=ref<EditableProperty>()
watch(()=>[props.selected?.id,props.tab],()=>editing.value=undefined)
function apply(bindings:unknown[]){
 if(props.selected)emit('edit-binding',props.selected.id,bindings)
 editing.value=undefined
}
const selected = computed(() => props.selected)
const selectedBindings = computed(() => Array.isArray(selected.value?.bindings) ? (selected.value!.bindings as unknown[]).filter(value => value !== null && typeof value === 'object' && !Array.isArray(value)) as Record<string, any>[] : [])
const selectedActions = computed(() => Array.isArray(selected.value?.actions) ? (selected.value!.actions as unknown[]).filter(value => value !== null && typeof value === 'object' && !Array.isArray(value)) as Record<string, any>[] : [])
const openAnimation = ref<AnimationProperty | ''>('')
const openBinding = ref(-1)
const detailId = useId()
function toggleBinding(index:number) { openBinding.value=openBinding.value===index?-1:index }
const animationGroups = computed(() => ANIMATION_ORDER.map(property => ({
  property,
  label: ANIMATION_LABEL[property],
  supported: supportsAnimation(property, String(selected.value?.type ?? ''), selected.value?.geometry),
  bindings: selectedBindings.value.filter(binding => binding.property === property),
})).filter(group => group.supported || group.bindings.length))
const actionGroups = computed(() => (['click', 'dblclick'] as const).map(trigger => ({
  trigger,
  label: trigger === 'click' ? '点击' : '双击',
  actions: selectedActions.value.filter(action => (action.trigger || 'click') === trigger),
})))
const otherActions = computed(() => selectedActions.value.filter(action => action.trigger && !['click', 'dblclick'].includes(action.trigger)))
const actionLabels: Record<string,string> = {navigate:'画面跳转',back:'返回',popup:'测点详情',history:'测点历史'}
const actionLabel = (type: unknown) => actionLabels[String(type)] || '其他动作'
watch(() => [selected.value?.id, props.tab], () => { openAnimation.value = ''; openBinding.value=-1 })
watch(() => selected.value?.bindings, () => { openBinding.value=-1 })
function toggleAnimation(property: AnimationProperty) { openAnimation.value = openAnimation.value === property ? '' : property }
function openAdvanced(kind: 'binding' | 'navigation') { emit('open-advanced', kind) }
function forwardSaved(value: { screenId: string; versionId: string; screenVersion: number }) { emit('binding-saved', value) }
function forwardUncertain(id: string) { emit('binding-uncertain', id) }
function forwardBusy(value: boolean) { emit('binding-busy', value) }
</script>

<template>
  <PropertyBindingDialog v-if="editing&&selected" :key="selected.id+editing" :object-id="selected.id" :scene="scene" :editing="editing" :disabled="!!flowAppearanceDisabled" @cancel="editing=undefined" @apply="apply"/>
  <template v-if="tab==='animation'">
    <div v-if="!selected" class="empty-state"><span class="empty-icon" aria-hidden="true">◇</span><p>未选择图元</p></div>
    <template v-else>
      <div v-if="!animationGroups.length" class="empty">此图元没有可配置的动画</div>
      <section v-for="group in animationGroups" :key="group.property" class="inspector-group">
        <button type="button" class="inspector-group-heading" :aria-expanded="openAnimation===group.property" @click="toggleAnimation(group.property)">
          <span aria-hidden="true">{{openAnimation===group.property?'⌄':'›'}}</span><strong>{{group.label}}</strong><span class="sub">{{group.bindings.length ? '已绑定' : '未绑定'}}</span>
        </button>
        <div v-if="openAnimation===group.property" class="inspector-group-body">
         <template v-if="group.bindings.length">
          <p v-for="(binding,index) in group.bindings" :key="index" class="mono point-key" :title="pointIdsText(binding)">测点 {{pointIdsText(binding)}}</p>
         </template>
         <PipeFlowAppearance v-if="group.property==='flow'&&group.supported" :key="selected.id" :object="selected" :disabled="flowAppearanceDisabled||false" @apply="(id,value)=>emit('apply-flow-appearance',id,value)"/>
         <button v-if="group.supported" class="outline" :disabled="flowAppearanceDisabled" @click="editing=group.property">数据绑定</button>
         <ManualBinding v-if="group.supported"  :key="String(selected.id)+':'+group.property" :preset-object-id="String(selected.id)" :preset-property="group.property" :screen-id="screenId" :expected-version="expectedVersion" :scene="scene" :disabled="disabled" @saved="forwardSaved" @uncertain="forwardUncertain" @busy-change="forwardBusy" />
         <button v-else type="button" class="outline" @click="openAdvanced('binding')">核对绑定</button>
        </div>
      </section>
    </template>
  </template>
  <template v-else-if="tab==='interaction'">
    <div v-if="!selected" class="empty-state"><span class="empty-icon" aria-hidden="true">◇</span><p>未选择图元</p></div>
    <template v-else>
      <details open class="inspector-group">
        <summary class="inspector-group-heading">预置动作</summary>
        <div class="inspector-group-body">
          <div v-for="group in actionGroups" :key="group.trigger" class="trigger-row">
            <strong>{{group.label}}</strong><span v-if="!group.actions.length" class="sub">无</span>
            <template v-else><details v-for="(action,index) in group.actions" :key="index"><summary>{{actionLabel(action.type)}}</summary><pre class="json-text">{{actionText(action)}}</pre></details></template>
          </div>
          <details v-if="otherActions.length"><summary>其他动作（只读）</summary><pre v-for="(action,index) in otherActions" :key="index" class="json-text">{{actionText(action)}}</pre></details>
          <button type="button" class="outline" @click="openAdvanced('navigation')">配置画面跳转</button>
        </div>
      </details>
    </template>
  </template>
  <template v-else>
    <div v-if="!selected" class="empty-state"><span class="empty-icon" aria-hidden="true">◇</span><p>未选择图元</p></div>
    <template v-else>
      <section v-if="selectedBindings.length" class="binding-list" aria-label="已保存绑定">
        <h3>已保存绑定 <span class="sub">{{selectedBindings.length}}</span></h3>
        <article v-for="(binding,index) in selectedBindings" :key="index" class="binding-card">
          <button type="button" class="binding-summary"
                  :aria-expanded="openBinding===index" :aria-controls="detailId+'-'+index" @click="toggleBinding(index)">
            <span aria-hidden="true">{{openBinding===index?'⌄':'›'}}</span>
            <strong>{{propertyLabel(binding.property)}}</strong>
            <span class="tag">{{binding.op || '—'}}</span>
            <span v-if="ANIMATION_PROPERTIES.includes(String(binding.property))" class="tag">动画</span>
          </button>
          <div v-show="openBinding===index" :id="detailId+'-'+index" class="binding-detail">
            <dl v-if="openBinding===index" class="kv">
              <dt>编辑</dt><dd><BindingLink :label="propertyLabel(binding.property)" :bound="true" :disabled="!!flowAppearanceDisabled" @click="editing=binding.property==='value'?'text':binding.property"/></dd>
              <template v-if="binding.transformScript"><dt>数据转换</dt><dd><pre class="json-text">{{binding.transformScript}}</pre></dd></template>
              <dt>测点</dt><dd class="mono">{{pointIdsText(binding)}}</dd>
              <dt>参数</dt><dd><pre class="json-text">{{bindingParamsText(binding)}}</pre></dd>
              <dt>坏质量</dt><dd>{{binding.badPolicy || 'placeholder（占位）'}}</dd>
            </dl>
          </div>
        </article>
      </section>
      <BindingCandidates :screen-id="screenId" :expected-version="expectedVersion" :selected="selected" :scene="scene" :disabled="disabled" @saved="forwardSaved" @uncertain="forwardUncertain" @busy-change="forwardBusy" />
      <ManualBinding :key="String(selected.id)" :preset-object-id="String(selected.id)" :screen-id="screenId" :expected-version="expectedVersion" :scene="scene" :disabled="disabled" @saved="forwardSaved" @uncertain="forwardUncertain" @busy-change="forwardBusy" />
      <div class="form-actions advanced-entry"><button type="button" class="outline" @click="openAdvanced('binding')">更多绑定选项</button></div>
    </template>
  </template>
</template>

<style scoped>
.form-actions{display:flex;flex-wrap:wrap;gap:6px}
.form-actions button{padding:5px 10px;font-size:12px}
.binding-list{display:grid;gap:4px}
.binding-list h3{margin:0;padding:2px 0;font-size:13px}
.binding-card{min-width:0;background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius)}
.binding-summary{box-sizing:border-box;min-height:32px;width:100%;display:flex;align-items:center;gap:6px;padding:4px 8px;border:0;background:transparent;text-align:left;flex-wrap:wrap}
.binding-summary strong{font-size:12.5px;color:var(--c-text)}
.binding-summary:hover{background:var(--c-primary-soft)}
.binding-detail{border-top:1px solid var(--c-line);padding:6px 8px;overflow-wrap:anywhere}
.binding-detail .kv{font-size:11.5px;gap:4px 10px}
.json-text{margin:0;padding:0;white-space:pre-wrap;word-break:break-all;font:11px 'Cascadia Mono',Consolas,monospace;color:var(--c-text-2)}
.advanced-entry{margin-top:2px}
.inspector-group{background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius);flex:none}
.inspector-group-heading{box-sizing:border-box;width:100%;padding:7px 9px;cursor:pointer;text-align:left;color:var(--c-text);font-size:13px}
button.inspector-group-heading{display:grid;grid-template-columns:auto 1fr auto;align-items:center;gap:7px;border:0;background:transparent}
.inspector-group-heading strong{font-size:13px}
.inspector-group-heading .sub{font-size:11px}
.inspector-group-body{display:grid;gap:6px;padding:7px 9px;border-top:1px solid var(--c-line);min-width:0}
.trigger-row{display:grid;grid-template-columns:56px minmax(0,1fr);align-items:start;gap:5px;font-size:12px}
.trigger-row summary{cursor:pointer}
.point-key{margin:0;color:var(--c-text-2);overflow-wrap:anywhere;font-size:11px}
button:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
.advanced-entry .outline{width:100%;min-height:31px}
</style>
