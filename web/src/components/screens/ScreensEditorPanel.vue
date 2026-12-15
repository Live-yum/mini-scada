<script setup lang="ts">
// Visual editing surface: scene editor, JSON sync, warnings and the quick
// save/publish bar. Draft state stays in the page; edits are re-emitted.
import { provide, ref, shallowRef, watch, type Component } from 'vue'
import type { EditorBlueprint, Folder, RestoredVersion, Screen } from '../../features/screens/types'
import SceneEditor from '../../features/screens/editor/components/SceneEditor.vue'
import ScenePreview from '../../shared/scene/renderer/ScenePreview.vue'
import ScreenVersions from '../../features/screens/components/ScreenVersions.vue'

const props = defineProps<{
  notice?: string
  selected: Screen
  showAll: boolean
  draftPreview: unknown
  publishedPreview: unknown
  text: string
  showJson?: boolean
  jsonDirty: boolean
  pendingInputs: string[]
  editorPending: boolean
  busy: boolean
  versionStale: boolean
  hasUnsavedChanges: boolean
  activeDraftDirty?: boolean
  screenOptions: EditorBlueprint[]
  folders?: Folder[]
  activeDocId: string
}>()
const emit = defineEmits<{
  'update:text': [value: string]
  'toggle-json': []
  'update:jsonDirty': [value: boolean]
  change: [scene: unknown, appliedInput: string]
  'selection-change': [ids: string[]]
  'open-advanced': [kind: 'binding' | 'navigation']
  'open-screen': [id: string]
  'import-file': [file: File]
  'binding-saved': [value: { screenId: string; versionId: string; screenVersion: number }]
  'binding-uncertain': [id: string]
  'binding-busy': [value: boolean]
  'mark-input': [event: Event]
  'render-draft': []
  preview: []
  save: []
  publish: []
  unpublish: []
  'show-published': []
  restored: [result: RestoredVersion]
  'restore-uncertain': [id: string]
  'busy-change': [busy: boolean]
}>()
// Keep the gallery independent of the document-specific SceneEditor instance.
provide('blueprintBrowser', { tileSize: ref(68), folder: '', top: 0, limit: 60 })
const sceneEditor = ref<InstanceType<typeof SceneEditor> | null>(null)
defineExpose({ locateObject: (id: string) => sceneEditor.value?.locateObject(id) ?? false })
function editorChange(scene: unknown, appliedInput: string) { emit('change', scene, appliedInput) }
const onEditorSelection = (ids: string[]) => emit('selection-change', ids)
const onOpenAdvanced = (kind: 'binding' | 'navigation') => emit('open-advanced', kind)
const openDocById = (id: string) => emit('open-screen', id)
const importFile = (file: File) => emit('import-file', file)
const bindingSaved = (value: { screenId: string; versionId: string; screenVersion: number }) => emit('binding-saved', value)
const bindingUncertain = (id: string) => emit('binding-uncertain', id)
const bindingBusy = (value: boolean) => emit('binding-busy', value)
const failed = ref(false)
const sourceEditor = shallowRef<Component>()
const canVirtualize = typeof document !== 'undefined' && !!document.documentElement?.style
const virtual = ref(false)
// Keep the same input mounted when edits cross the threshold (including Select All / Delete).
watch(() => [props.selected.id, props.text, props.jsonDirty, props.showJson] as const, (_, previous) => {
  if (props.jsonDirty && previous?.[0] === props.selected.id) return
  virtual.value = canVirtualize && props.text.length >= 65536
  if (virtual.value && !sourceEditor.value && !failed.value) {
    import('./SceneJsonEditor.vue').then(module => { sourceEditor.value = module.default })
      .catch(() => { failed.value = true })
  }
}, { immediate: true })
function changeSource(text: string) { emit('update:text', text); emit('update:jsonDirty', true) }
function onTextInput(event: Event) { changeSource((event.target as HTMLTextAreaElement).value) }
const renderDraft = () => emit('render-draft')
const save = () => emit('save')
const publish = () => emit('publish')
const unpublish = () => emit('unpublish')
const showPublished = () => emit('show-published')
const onVersionRestored = (result: RestoredVersion) => emit('restored', result)
const onRestoreUncertain = (id: string) => emit('restore-uncertain', id)
const onVersionBusy = (value: boolean) => emit('busy-change', value)
</script>
<template>
<section class="panel editor-panel" :style="showAll ? {} : { flex: '1', minHeight: '0', display: 'flex', flexDirection: 'column', overflow: 'hidden', padding: '0', border: '0' }">
 <h1 class="visually-hidden">编辑画面：{{selected.name}}</h1>
 <h2 v-if="showAll">编辑草稿：{{selected.name}}</h2>
 <template v-if="showAll"><ScreenVersions :key="selected.id" :screen-id="selected.id" :expected-version="selected.version" :can-restore="!busy && !versionStale && !hasUnsavedChanges" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy" /></template>
 <h3 v-if="showAll">可视编辑</h3>
 <p v-if="jsonDirty && showAll" class="sub">JSON 已修改，先更新预览。</p>
 <p v-if="jsonDirty && !showAll" class="alert warning">JSON 已修改，先更新预览。</p>
 <div v-if="!jsonDirty" :inert="busy" @input.capture="$emit('mark-input', $event)" :style="showAll ? {} : { flex: '1', minHeight: '0', display: 'flex', flexDirection: 'column' }">
  <SceneEditor :notice="notice" ref="sceneEditor" :save-disabled="busy||versionStale" :preview-disabled="busy||!draftPreview" @preview-shortcut="emit('preview')" :key="showAll ? selected.id : (activeDocId || selected.id)" :scene="draftPreview" :audit-dirty="activeDraftDirty" :pending-keys="[...pendingInputs]" :screen-id="selected.id" :screens="screenOptions" :folders="folders" :screen-name="selected.name" :screen-version="selected.version" :binding-disabled="busy || versionStale || hasUnsavedChanges || !selected.draftVersionId" @save-shortcut="!busy && !versionStale && !editorPending && save()" @change="editorChange" @selection-change="onEditorSelection" @open-advanced="onOpenAdvanced" @open-screen="openDocById" @import-file="importFile" @binding-saved="bindingSaved" @binding-uncertain="bindingUncertain" @binding-busy="bindingBusy">
    <template #file-menu><slot name="file-menu"/></template>
    <template #file-tools><slot name="file-tools"/></template>
    <template #access-tools><slot name="access-tools"/></template>
  </SceneEditor>
 </div>
 <button v-if="showAll" type="button" class="outline" :aria-expanded="showJson" @click="$emit('toggle-json')">高级 JSON</button>
 <section v-if="jsonDirty || showJson" class="advanced-json" :class="{'source-overlay': !showAll && !jsonDirty}" aria-label="高级 JSON">
  <header><h3>Scene JSON</h3>
   <button v-if="!showAll && !jsonDirty" type="button" class="text-button" aria-label="关闭 Scene JSON" @click="emit('toggle-json')">×</button>
  </header>
  <template v-if="virtual && !failed">
   <component v-if="sourceEditor" :is="sourceEditor" :key="selected.id" :text="text" :disabled="busy||editorPending" @change="changeSource"/>
   <p v-else class="sub" role="status">正在加载编辑器…</p>
  </template>
  <textarea v-else :disabled="busy||editorPending" :value="text" @input="onTextInput" spellcheck="false" aria-label="Scene JSON"></textarea>
  <button v-if="!showAll && jsonDirty" class="outline" :disabled="busy||editorPending" @click="renderDraft">更新静态预览</button>
 </section>
 <p v-if="versionStale" class="alert warning">版本已变更，请重新打开画面。</p>
 <p v-if="hasUnsavedChanges && showAll" class="alert warning">当前修改尚未保存；请保存后再发布。</p>

 <div v-if="showAll" class="quick"><button class="outline" :disabled="busy||editorPending" @click="renderDraft">更新静态预览</button><button class="primary" :disabled="busy||versionStale" @click="save">保存草稿</button><button class="outline" :disabled="busy||versionStale||hasUnsavedChanges||!selected.draftVersionId" @click="publish">发布草稿</button><button class="outline" :disabled="busy||!selected.publishedVersionId" @click="showPublished">查看发布快照</button><button class="outline" :disabled="busy||versionStale||!selected.publishedVersionId" @click="unpublish">取消发布</button></div>
 <template v-if="showAll"><h3>草稿预览</h3><ScenePreview :scene="draftPreview" :asset-scope="{kind:'draft',key:selected.id,version:selected.draftVersionId}"/><template v-if="publishedPreview"><h3>发布快照</h3><ScenePreview :scene="publishedPreview" :asset-scope="{kind:'runtime',key:selected.slug,version:selected.publishedVersionId}"/></template></template>
</section>
</template>
<style scoped>
.editor-panel{position:relative}
h3{margin:24px 0 12px;font-size:14px}
.advanced-json{display:flex;flex-direction:column;gap:8px;height:min(420px,45vh);min-height:0;padding:10px 14px;background:var(--c-panel)}
.advanced-json.source-overlay{position:absolute;inset:auto 0 0;z-index:12;box-shadow:0 -4px 16px var(--ui-ring);border-top:1px solid var(--c-line)}
.advanced-json:not(.source-overlay){flex:1 1 360px}
.advanced-json header{display:flex;align-items:center;justify-content:space-between}
.advanced-json h3{margin:0}
.advanced-json .text-button{font-size:20px;line-height:1;text-decoration:none}
.advanced-json textarea{flex:1;min-height:0;width:100%;font:13px/20px Consolas,monospace;border:1px solid var(--c-line);padding:10px;resize:none}
.advanced-json .outline{align-self:flex-end}
</style>
