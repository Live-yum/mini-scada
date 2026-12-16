<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type {PipeFlowAppearance} from '../../shared/scene/model/pipeFlow'
import {objectPropertiesEditable} from '../../features/screens/editor/editorCapabilities'
import InspectorDataPanel from './InspectorDataPanel.vue'
import InspectorStylePanel from './InspectorStylePanel.vue'

type InspectorTab = 'style' | 'animation' | 'interaction' | 'binding'
const props = defineProps<{
  tabs: Array<{ key: InspectorTab; label: string }>
  activeTab: InspectorTab
  bindingShortcut?: {objectId:string;point?:import('../../shared/api/client').Point;property:import('./PropertyBindingDialog.vue').EditableProperty;operator?:string}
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
const simplified=ref(false)
const propertySearch = ref('')
const inspectorBody = ref<HTMLElement>()
const noMatches = ref(false)
watch([() => props.selectedIds, () => props.activeTab], () => { propertySearch.value = '' })
watch([propertySearch, () => props.pending], () => {
  const query = props.pending ? '' : propertySearch.value.trim().toLowerCase()
  const sections = inspectorBody.value?.querySelectorAll?.<HTMLElement>('.form-section')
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
  'open-canvas-settings': []
  'consume-binding-shortcut': []
  'configure-binding':[value:Omit<NonNullable<typeof props.bindingShortcut>,'objectId'>]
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
    <template v-if="selectedIds.length&&activeTab==='style'">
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
  <div v-if="selectedIds.length>0&&activeTab==='style'" class="binding-audit-row">
    <button type="button" class="text-button" @click="emit('open-binding-audit')">全图点位绑定</button>
  </div>
  <div ref="inspectorBody" class="inspector-body" :class="{simplified:simplified&&!pending&&!propertySearch}">
    <div v-if="noMatches" class="sub" role="status">没有匹配的属性分组</div>
    <div v-if="selectedIds.length===0" class="canvas-properties">
      <div class="form-section"><p class="sub">画布尺寸、背景和显示适配集中在画面设置。</p><button type="button" class="outline" :disabled="!scene" @click="emit('open-canvas-settings')">打开画面设置</button></div>
    </div>
    <InspectorStylePanel :binding-shortcut="bindingShortcut" @consume-binding-shortcut="emit('consume-binding-shortcut')" :read-capabilities="readCapabilities" @edit-binding="(id,bindings)=>emit('edit-binding',id,bindings)" :filtering="!!propertySearch.trim()&&!pending" v-else-if="activeTab==='style'" :scene="scene" :selected="selected" :selected-ids="selectedIds" :pending="pending" @change="forwardChange" @finish-input="forwardFinishInput" @reset-pivot="resetPivot" @toggle-visible="toggleVisible" @toggle-locked="toggleLocked" @remove="removeObject" @select-group="selectGroup" @open-advanced="forwardAdvanced"/>
    <InspectorDataPanel v-else @configure-binding="emit('configure-binding',$event)" @edit-binding="(id,bindings)=>emit('edit-binding',id,bindings)" :tab="activeTab" :selected="selected" :scene="scene" :screen-id="screenId" :expected-version="expectedVersion" :disabled="bindingDisabled" :flow-appearance-disabled="pending||!selected||!selectedPropsEditable" @apply-flow-appearance="(id,value)=>emit('apply-flow-appearance',id,value)" @open-advanced="forwardAdvanced" @binding-saved="forwardSaved" @binding-uncertain="forwardUncertain" @binding-busy="forwardBusy"/>
  </div>
</template>

<style scoped>
.inspector-tabs{flex:none;padding:0 4px}
.inspector-tabs button{padding:8px 12px;font-size:12.5px}
.canvas-inspector-head .audit-entry{margin-left:auto}
.binding-audit-row{padding:2px 10px;border-bottom:1px solid var(--c-line)}
.canvas-inspector-head .panel-collapse{margin-left:3px}
.canvas-inspector-head{display:flex;align-items:center;min-height:36px;padding:0 10px;border-bottom:1px solid var(--c-line)}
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


.canvas-properties h2 button{width:100%;display:flex;align-items:center;gap:10px;color:var(--c-text);border:0;background:none;height:30px;font:inherit}
.canvas-properties h2 button::before{content:'';width:6px;height:6px;border:solid currentColor;border-width:0 1px 1px 0;transform:rotate(45deg) translateY(-2px)}
.canvas-properties h2 button[aria-expanded=false]::before{transform:rotate(-45deg)}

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
