<script setup lang="ts">
import { computed, ref, watch, type ObjectDirective } from 'vue'
import type {PipeFlowAppearance} from '../../shared/scene/model/pipeFlow'
import {objectPropertiesEditable} from '../../features/screens/editor/editorCapabilities'
import InspectorDataPanel from './InspectorDataPanel.vue'
import InspectorStylePanel from './InspectorStylePanel.vue'
import { readViewportSettings } from '../../shared/scene/model/sceneViewport'
import { record } from '../../features/screens/editor/editorSceneModel'
import { CANVAS_MAX_SIZE, canvasSettingsDraft } from '../../features/screens/editor/editorCanvasSettings'

type InspectorTab = 'style' | 'animation' | 'interaction' | 'binding'
const props = defineProps<{
  tabs: Array<{ key: InspectorTab; label: string }>
  activeTab: InspectorTab
  scene: unknown
  readCapabilities?: <T>(read:(document:unknown)=>T)=>T
  selected: Record<string, any> | null
  selectedIds: string[]
  pending: boolean
  pendingKeys: string[]
  screenId: string
  expectedVersion: number
  bindingDisabled: boolean
}>()
const alignmentTools = [
  ['left','左对齐','M3 2v16 M6 6h11 M6 14h7'],
  ['center','水平居中','M10 2v16 M2 6h16 M5 14h10'],
  ['right','右对齐','M17 2v16 M3 6h11 M7 14h7'],
  ['top','顶对齐','M2 3h16 M6 6v11 M14 6v7'],
  ['middle','垂直居中','M2 10h16 M6 2v16 M14 5v10'],
  ['bottom','底对齐','M2 17h16 M6 3v11 M14 7v7'],
] as const
const selectedPropsEditable=computed(()=>props.readCapabilities?props.readCapabilities(document=>objectPropertiesEditable(document,props.selected)):objectPropertiesEditable(props.scene,props.selected))
const canvasFolded = ref(false)
const simplified=ref(false)
const propertySearch = ref('')
const inspectorBody = ref<HTMLElement>()
const noMatches = ref(false)
watch([() => props.selectedIds, () => props.activeTab], () => { propertySearch.value = '' })
watch([propertySearch, () => props.pending], () => {
  const query = props.pending ? '' : propertySearch.value.trim().toLowerCase()
  const sections = inspectorBody.value?.querySelectorAll?.<HTMLElement>('.form-section, .canvas-properties dl > div')
  if (!sections) return
  let matches = 0
  for (const section of Array.from(sections)) {
    const match = !query || section.textContent?.toLowerCase().includes(query)
    section.hidden = !match
    if (match) matches++
  }
  noMatches.value = !!sections.length && !matches
}, { flush: 'post' })
const emit = defineEmits<{
  distribute: [axis: 'x' | 'y']
  align: [position: typeof alignmentTools[number][0]]
  'update:tab': [tab: InspectorTab]
  'toggle-collapse': []
  'edit-binding':[id:string,bindings:unknown[]]
  'open-binding-audit': []
  'apply-flow-appearance': [id:string,value:PipeFlowAppearance]
  change: [key: string, event: Event]
  'finish-input': [key: string, event: Event]
  'reset-pivot': []
  'toggle-visible': []
  'toggle-locked': []
  remove: []
  'select-group': [direction: 'parent' | 'children']
  'open-advanced': [kind: 'binding' | 'navigation']
  'binding-saved': [value: { screenId: string; versionId: string; screenVersion: number }]
  'binding-uncertain': [id: string]
  'binding-busy': [value: boolean]
  'change-canvas': [key: string, event: Event]
  'finish-canvas-input': [key: string, event: Event]
  'cancel-canvas-input': [event: KeyboardEvent]
}>()
const canvas = computed(() => record(record(props.scene).canvas))
const viewport = computed(() => readViewportSettings(canvas.value))
const canvasDraft = computed(() => canvasSettingsDraft(props.scene))
const fitOptions = [['none','原始尺寸'],['contain','完整显示'],['cover','填满裁切'],['width','适应宽度'],['height','适应高度']]
const alignOptions = [['top-left','左上'],['center','居中']]
const overflowOptions = [['auto','自动'],['hidden','裁切']]
const vEditorValue: ObjectDirective<HTMLInputElement | HTMLSelectElement, unknown> = {
  mounted(element, {value}) { element.value = value == null ? '' : String(value) },
  updated(element, {value, oldValue}) { if (!Object.is(oldValue, value)) element.value = value == null ? '' : String(value) },
}
function canvasChange(key: string, event: Event) { emit('change-canvas', key, event) }
function canvasBlocked(key: string) { return props.pendingKeys.some(pending => pending !== `canvas:${key}`) }
function canvasFinish(key: string, event: Event) { emit('finish-canvas-input', key, event) }
function forwardChange(key: string, event: Event) { emit('change', key, event) }
function forwardFinishInput(key: string, event: Event) { emit('finish-input', key, event) }
function forwardAdvanced(kind: 'binding' | 'navigation') { emit('open-advanced', kind) }
function forwardSaved(value: { screenId: string; versionId: string; screenVersion: number }) { emit('binding-saved', value) }
function forwardUncertain(id: string) { emit('binding-uncertain', id) }
function forwardBusy(value: boolean) { emit('binding-busy', value) }
function selectTab(tab: InspectorTab) { emit('update:tab', tab) }
function toggleCollapse() { emit('toggle-collapse') }
function resetPivot() { emit('reset-pivot') }
function toggleVisible() { emit('toggle-visible') }
function toggleLocked() { emit('toggle-locked') }
function removeObject() { emit('remove') }
function selectGroup(direction: 'parent' | 'children') { emit('select-group', direction) }
</script>

<template>
  <div class="property-tools">
    <button v-for="axis in (['x','y'] as const)" :key="axis" type="button"
      :aria-label="axis==='x'?'选区水平等间距':'选区垂直等间距'" :title="axis==='x'?'选区水平等间距':'选区垂直等间距'"
      :disabled="selectedIds.length<3||pending" @click="emit('distribute',axis)">
      <svg viewBox="0 0 20 20" aria-hidden="true"><path :transform="axis==='y'?'rotate(90 10 10)':undefined" d="M3 3v14M17 3v14M8 6v8h4V6z"/></svg>
    </button>
    <button v-for="[position,label,path] in alignmentTools" :key="position" type="button" :title="'相对画布'+label"
      :aria-label="'相对画布'+label" :disabled="!selectedIds.length||pending" @click="emit('align',position)">
      <svg viewBox="0 0 20 20" aria-hidden="true"><path :d="path"/></svg>
    </button>
    <template v-if="!selectedIds.length||activeTab==='style'">
      <input type="search" v-model="propertySearch" aria-label="筛选属性分组" :disabled="pending" @keydown.esc="propertySearch=''">
      <button type="button" :disabled="pending" title="简化/全部" aria-label="简化/全部" :aria-pressed="simplified" @click="simplified=!simplified">
        <svg viewBox="0 0 20 20" aria-hidden="true"><path d="M2 3h16l-6 7v7l-4-2v-5zM13 12h5m-5 3h4"/></svg>
      </button>
    </template>
  </div>
  <div v-if="selectedIds.length===0" class="canvas-inspector-head">
    <strong>图纸属性</strong>
    <button type="button" class="text-button audit-entry" :disabled="!scene" @click="emit('open-binding-audit')">全图点位绑定</button>
    <button type="button" class="panel-collapse" title="折叠右侧检查器" aria-label="折叠右侧检查器" @click="toggleCollapse()"><svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 3l5 5-5 5m5-10 5 5-5 5" stroke="currentColor" fill="none"/></svg></button>
  </div>
  <div v-else class="tabs inspector-tabs" role="tablist" aria-label="检查器分类">
    <button v-for="tab in tabs" :key="tab.key" type="button" role="tab" :class="{active:activeTab===tab.key}" :aria-selected="activeTab===tab.key" @click="selectTab(tab.key)">{{tab.label}}</button>
    <button type="button" class="panel-collapse" title="折叠右侧检查器" aria-label="折叠右侧检查器" @click="toggleCollapse()"><svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 3l5 5-5 5m5-10 5 5-5 5" stroke="currentColor" fill="none"/></svg></button>
  </div>
  <div v-if="selectedIds.length>0&&activeTab==='binding'" class="binding-audit-row">
    <button type="button" class="text-button" @click="emit('open-binding-audit')">全图点位绑定</button>
  </div>
  <div ref="inspectorBody" class="inspector-body" :class="{simplified:simplified&&!pending&&!propertySearch}">
    <div v-if="noMatches" class="sub" role="status">没有匹配的属性分组</div>
    <div v-if="selectedIds.length===0" class="canvas-properties">
      <h2><button type="button" :aria-expanded="!canvasFolded||!!propertySearch" :disabled="pending||!!propertySearch" @click="canvasFolded=!canvasFolded">基础</button></h2>
      <dl v-show="!canvasFolded||propertySearch">
        <div><dt><label for="canvas-inline-color">背景</label></dt><dd class="canvas-color"><input id="canvas-inline-color" v-editor-value="canvasDraft.color" type="color" data-editor-key="canvas:background" aria-label="画布背景颜色" :disabled="!scene||canvasDraft.transparent||canvasBlocked('background')" @change="canvasChange('background',$event)" @blur="canvasFinish('background',$event)"><label><input type="checkbox" data-editor-key="canvas:transparent" :checked="canvasDraft.transparent" :disabled="!scene||canvasBlocked('transparent')" @change="canvasChange('transparent',$event)"> 透明</label></dd></div>
        <div><dt><label for="canvas-inline-width">基础宽度</label></dt><dd><input id="canvas-inline-width" v-editor-value="canvas.width" type="number" min="1" :max="CANVAS_MAX_SIZE" step="1" data-editor-key="canvas:width" aria-label="画布宽度" :disabled="!scene||canvasBlocked('width')" @change="canvasChange('width',$event)" @blur="canvasFinish('width',$event)" @keydown.enter.prevent="($event.target as HTMLInputElement).blur()" @keydown.esc.prevent="emit('cancel-canvas-input',$event)"></dd></div>
        <div><dt><label for="canvas-inline-height">基础高度</label></dt><dd><input id="canvas-inline-height" v-editor-value="canvas.height" type="number" min="1" :max="CANVAS_MAX_SIZE" step="1" data-editor-key="canvas:height" aria-label="画布高度" :disabled="!scene||canvasBlocked('height')" @change="canvasChange('height',$event)" @blur="canvasFinish('height',$event)" @keydown.enter.prevent="($event.target as HTMLInputElement).blur()" @keydown.esc.prevent="emit('cancel-canvas-input',$event)"></dd></div>
        <div><dt><label for="canvas-inline-fit">屏幕适配</label></dt><dd><select id="canvas-inline-fit" v-editor-value="viewport.fit" aria-label="画面适配" :disabled="!scene||pending" @change="canvasChange('fit',$event)"><option v-for="[value,label] in fitOptions" :key="value" :value="value">{{label}}</option></select></dd></div>
        <div><dt><label for="canvas-inline-align">对齐</label></dt><dd><select id="canvas-inline-align" v-editor-value="viewport.align" aria-label="画面对齐" :disabled="!scene||pending" @change="canvasChange('align',$event)"><option v-for="[value,label] in alignOptions" :key="value" :value="value">{{label}}</option></select></dd></div>
        <div><dt><label for="canvas-inline-overflow">滚动条</label></dt><dd><select id="canvas-inline-overflow" v-editor-value="viewport.overflow" aria-label="超出画面" :disabled="!scene||pending" @change="canvasChange('overflow',$event)"><option v-for="[value,label] in overflowOptions" :key="value" :value="value">{{label}}</option></select></dd></div>
      </dl>
    </div>
    <InspectorStylePanel :read-capabilities="readCapabilities" @edit-binding="(id,bindings)=>emit('edit-binding',id,bindings)" :filtering="!!propertySearch.trim()&&!pending" v-else-if="activeTab==='style'" :scene="scene" :selected="selected" :selected-ids="selectedIds" :pending="pending" @change="forwardChange" @finish-input="forwardFinishInput" @reset-pivot="resetPivot" @toggle-visible="toggleVisible" @toggle-locked="toggleLocked" @remove="removeObject" @select-group="selectGroup" @open-advanced="forwardAdvanced"/>
    <InspectorDataPanel v-else @edit-binding="(id,bindings)=>emit('edit-binding',id,bindings)" :tab="activeTab" :selected="selected" :scene="scene" :screen-id="screenId" :expected-version="expectedVersion" :disabled="bindingDisabled" :flow-appearance-disabled="pending||!selected||!selectedPropsEditable" @apply-flow-appearance="(id,value)=>emit('apply-flow-appearance',id,value)" @open-advanced="forwardAdvanced" @binding-saved="forwardSaved" @binding-uncertain="forwardUncertain" @binding-busy="forwardBusy"/>
  </div>
</template>

<style scoped>
.inspector-tabs{flex:none;padding:0 4px}
.inspector-tabs button{padding:8px 12px;font-size:12.5px}
.canvas-inspector-head .audit-entry{margin-left:auto}
.binding-audit-row{padding:2px 10px;border-bottom:1px solid var(--c-line)}
.canvas-inspector-head .panel-collapse{margin-left:3px}
.canvas-inspector-head{display:flex;align-items:center;min-height:36px;padding:0 10px;border-bottom:1px solid var(--c-line)}
.canvas-properties h2{margin:0;background:var(--c-panel-2);padding:7px 8px;font-size:13px;font-weight:600}
.canvas-properties dl{margin:0 0 12px}.canvas-properties dl div{display:grid;grid-template-columns:80px minmax(0,1fr);align-items:center;min-height:36px;border-bottom:1px solid var(--c-line)}.canvas-properties dt{color:var(--c-text-2)}.canvas-properties dd{margin:0;overflow-wrap:anywhere;color:var(--c-text)}
.canvas-properties dd>input[type=number],.canvas-properties dd>select{box-sizing:border-box;width:100%;height:32px;border:1px solid var(--c-line);background:var(--c-panel);color:var(--c-text);padding:2px 6px;font:inherit}
.canvas-color{display:flex;align-items:center;gap:10px}.canvas-color input[type=color]{width:40px;height:26px;padding:1px;border:1px solid var(--c-line);background:var(--c-panel)}.canvas-color label{white-space:nowrap}
.inspector-body{flex:1;min-height:0;overflow:auto;padding:8px 10px;display:flex;flex-direction:column;gap:8px}
.inspector-body :deep(:is(input[type=number],input[type=text],input:not([type]),select)){min-height:32px}
.inspector-body :deep(:is(input,select,textarea,summary):focus-visible){outline:2px solid var(--c-primary);outline-offset:1px}
.panel-collapse{border:1px solid transparent;background:transparent;color:var(--c-muted);padding:3px 6px;border-radius:var(--radius);margin-left:auto;font-size:12px;line-height:1;flex:none}
.panel-collapse:hover{background:var(--c-primary-soft);color:var(--c-primary-active)}
button:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
.property-tools{display:flex;align-items:center;padding:3px 6px;gap:3px;height:36px;flex:none;color:var(--c-primary)}
.property-tools button{display:grid;place-items:center;flex:none;width:22px;height:26px;padding:0;border:0;background:none;color:var(--c-text-2)}
.property-tools button:hover:enabled{background:var(--c-primary-soft);color:var(--c-primary-active)}
.property-tools button:disabled{opacity:.25}
.property-tools svg{width:17px;height:17px;stroke:currentColor;stroke-width:1.5;fill:none;flex:none}
.property-tools input{margin-left:auto;width:34%;min-width:0;height:28px;border:1px solid var(--c-line)}
.inspector-body :deep([hidden]){display:none!important}
.canvas-inspector-head{min-height:30px;font-size:12px}
.canvas-properties{font-size:12px}
.canvas-properties dl div{padding:1px 2px;border:0}


.canvas-properties h2{padding:0;background:var(--c-panel-2)}
.canvas-properties h2 button{width:100%;display:flex;align-items:center;gap:10px;color:var(--c-text);border:0;background:none;height:30px;font:inherit}
.canvas-properties h2 button::before{content:'';width:6px;height:6px;border:solid currentColor;border-width:0 1px 1px 0;transform:rotate(45deg) translateY(-2px)}
.canvas-properties h2 button[aria-expanded=false]::before{transform:rotate(-45deg)}
.canvas-properties dd>input[type=number],.canvas-properties dd>select,.property-tools input{min-height:28px;border-radius:0}

.property-tools button[aria-pressed=true]{color:var(--c-primary)}
.simplified .canvas-properties dl>div:has(#canvas-inline-overflow),
.simplified .canvas-properties dl>div:has(#canvas-inline-align),
.simplified :deep(.advanced-field-group){display:none}
.property-tools{height:32px}
.tabs.inspector-tabs{display:flex;gap:0;padding:0;background:var(--c-nav);border:0;height:32px}
.tabs.inspector-tabs button{margin:0;padding:0 8px;border:none;border-radius:0;color:var(--ui-chrome);background:transparent;font:12px/32px "Microsoft YaHei",sans-serif}
.tabs.inspector-tabs button[role=tab]{flex:1;white-space:nowrap}
.tabs.inspector-tabs button.active{background:var(--c-primary);color:var(--ui-on-accent)}
.tabs.inspector-tabs button:hover:not(.active){background:var(--c-text-2)}
.inspector-body{padding-top:4px;scrollbar-width:thin}
</style>
