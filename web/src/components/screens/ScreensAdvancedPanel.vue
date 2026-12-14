<script setup lang="ts">
// Advanced drawer of the screen editor: navigation, manual data binding and
// image insertion. It only renders and re-emits the existing child events.
import type { RestoredVersion, Screen } from '../../features/screens/types'
import SceneNavigationEditor from '../../features/screens/editor/components/SceneNavigationEditor.vue'
import ManualBinding from '../../features/screens/editor/bindings/ManualBinding.vue'
import SceneImageInserter from '../../features/screens/editor/components/SceneImageInserter.vue'

defineProps<{
  selected: Screen
  showAll: boolean
  showEditor: boolean
  advancedKind: 'binding' | 'navigation' | 'image'
  draftPreview: unknown
  screens: Screen[]
  busy: boolean
  versionStale: boolean
  jsonDirty: boolean
  editorPending: boolean
  hasUnsavedChanges: boolean
  componentPresetId: string
  presetBindingObjectId: string
}>()
const emit = defineEmits<{
  change: [scene: unknown, appliedInput: string]
  close: []
  'update:kind': [value: 'binding' | 'navigation' | 'image']
  saved: [result: RestoredVersion]
  uncertain: [id: string]
  'busy-change': [value: boolean]
}>()
function editorChange(scene: unknown, appliedInput: string) { emit('change', scene, appliedInput) }
function close() { emit('close') }
const onManualSaved = (result: RestoredVersion) => emit('saved', result)
const onManualUncertain = (id: string) => emit('uncertain', id)
const onManualBusy = (value: boolean) => emit('busy-change', value)
</script>
<template>
<section class="panel" :class="{ 'editor-drawer': showEditor && !showAll }">
 <template v-if="showEditor && !showAll">
  <div class="panel-head"><h2>画面配置</h2><button class="text-button" type="button" :disabled="busy" @click="close">关闭</button></div>
  <div class="drawer-options" role="group" aria-label="画面配置">
   <button class="outline" type="button" :disabled="busy" :aria-pressed="advancedKind==='binding'" @click="emit('update:kind','binding')">数据绑定</button>
   <button class="outline" type="button" :disabled="busy" :aria-pressed="advancedKind==='navigation'" @click="emit('update:kind','navigation')">画面跳转</button>
   <button class="outline" type="button" :disabled="busy" :aria-pressed="advancedKind==='image'" @click="emit('update:kind','image')">图片资源</button>
  </div>
 </template>
 <div v-show="showAll || advancedKind==='navigation'"><SceneNavigationEditor :key="selected.id" :scene="draftPreview" :screens="screens" :preset-object-id="presetBindingObjectId" :disabled="busy || versionStale || jsonDirty || editorPending" @change="editorChange($event,'')" /></div>
 <div v-show="showAll || advancedKind==='binding'" id="manual-binding"><p v-if="componentPresetId" class="tag good" role="status">已选图元 · 填充色</p><ManualBinding :key="selected.id" :preset-object-id="presetBindingObjectId" :screen-id="selected.id" :expected-version="selected.version" :scene="draftPreview" :disabled="busy || versionStale || jsonDirty || hasUnsavedChanges || !selected.draftVersionId" @saved="onManualSaved" @uncertain="onManualUncertain" @busy-change="onManualBusy" /></div>
 <div v-show="showAll || advancedKind==='image'"><SceneImageInserter :key="selected.id" :scene="draftPreview" :screen-id="selected.id" :disabled="busy || versionStale || jsonDirty" @change="editorChange($event,'')" /></div>
</section>
</template>
<style scoped>
.drawer-options{display:flex;gap:6px;margin:0 0 10px;flex-wrap:wrap}
.drawer-options button[aria-pressed=true]{border-color:var(--c-primary);color:var(--c-primary-active);background:var(--c-primary-soft)}
</style>
