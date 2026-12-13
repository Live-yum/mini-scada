<script setup lang="ts">
import { computed, defineAsyncComponent, h, nextTick, onBeforeUnmount, onMounted, provide, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { request } from '../../../shared/api/client'
import { confirmDiscardScene, sceneDraftDirty } from '../draftGuard'
import EditorPreviewDialog from '../../../components/screens/EditorPreviewDialog.vue'
import PublishCheckDialog from '../../../components/screens/PublishCheckDialog.vue'
import type { SavedDraftCheck } from '../publishChecks'
import ScreensEditorToolbar from '../../../components/screens/ScreensEditorToolbar.vue'
import ScreensImportPanel from '../../../components/screens/ScreensImportPanel.vue'
import ScreensListPanel from '../../../components/screens/ScreensListPanel.vue'
import ScreensVersionsPanel from '../../../components/screens/ScreensVersionsPanel.vue'
import ScreensViewTokens from '../../../components/screens/ScreensViewTokens.vue'
import ScreensAdvancedPanel from '../../../components/screens/ScreensAdvancedPanel.vue'
import { screensContextKey } from '../screensContext'
import { useScreensStage } from '../useScreensStage'
import { useScreenImport } from '../useScreenImport'
import { useEditorDocuments } from '../useEditorDocuments'
import { useScreenDraft } from '../useScreenDraft'
import { useScreenPublish } from '../useScreenPublish'
import { createFolderState, createScreensEditorContext, fetchScreenRow, rememberScreen } from '../screensEditorContext'
import AppModal from '../../../components/ui/AppModal.vue'
import DrawingImportDialog from '../../../components/screens/DrawingImportDialog.vue'
import {drawingImportAccept,type DrawingImportMode} from '../drawingImportOptions'
import { screenRoute, screenCreateBody, newScreenSlug } from '../screensList'
import {
  blankSceneText, draftSnapshotMatches, editorHasUnsavedChanges, restoreSnapshotMatches, restoredDraftMatches,
  selectedHasUnsavedChanges,
} from '../screensDraft'
import type { PendingBatch, RestoredVersion, Screen } from '../types'

// Management, version and import pages share this shell but do not need the
// editable canvas or its inspectors. Load that surface only when mounted.
const importEditorSurface = () => import('../../../components/screens/ScreensEditorPanel.vue').then(module => module.default)
const ScreensEditorPanel = defineAsyncComponent({
  loader: importEditorSurface,
  delay: 150,
  timeout: 20000,
  loadingComponent: {render:()=>h('p', {class:'sub editor-surface-state',role:'status'}, '正在加载画布…')},
  errorComponent: {render:()=>h('div', {class:'alert error editor-surface-state',role:'alert'}, [
    '画布未能加载。', h('button', {class:'text-button',type:'button',onClick:()=>location.reload()}, '重新加载'),
  ])},
})

const EditorVersionDrawer = defineAsyncComponent(() => import('../../../components/screens/EditorVersionDrawer.vue'))
const versionDrawerOpen = ref(false)

const props=defineProps<{section?:'all'|'manage'|'import'|'versions'|'editor';screenId?:string;batchId?:string}>()
const mode=computed(()=>props.section||'all')
const showAll=computed(()=>mode.value==='all')
const showManage=computed(()=>showAll.value||mode.value==='manage')
const showImport=computed(()=>showAll.value||mode.value==='import')
const showVersions=computed(()=>showAll.value||mode.value==='versions')
const showEditor=computed(()=>showAll.value||mode.value==='editor')
const advancedOpen=ref(false)
const advancedKind=ref<'binding'|'navigation'|'image'>('binding')

// 页面状态集中在 ctx（screensEditorContext），三个组合函数共享读写：
// useEditorDocuments（多文档标签）、useScreenDraft（草稿保存）、useScreenPublish（发布）。
const ctx=createScreensEditorContext()
const {screens,selected,error,notice,busy,text,draftDirty,jsonDirty,draftPreview,publishedPreview,pendingInputs,versionStale,editorPending,execute,load}=ctx
const {folders,loadFolders}=createFolderState()
const router=useRouter()
const canvasTabs=shallowRef<HTMLElement|null>(null)
provide('canvasTabs',canvasTabs)
const docs=useEditorDocuments({ctx,router})
const {openDocs,activeDocId,activeDoc,snapshotActiveDoc,syncActiveDocFromScreen,openDocById,switchDoc,closeDoc}=docs
const jsonOpen=ref(false), autoSave=ref(true)
const draftApi=useScreenDraft({ctx,docs,autoSaveEnabled:()=>mode.value==='editor'&&autoSave.value})
const {applyScreenScene,editorChange,renderDraft,markEditorInput,save}=draftApi
const publishApi=useScreenPublish({ctx,docs,hasUnsavedChanges:()=>hasUnsavedChanges.value})
const {showPublished,publish,unpublish,checkDraft}=publishApi
const checkedDraft=shallowRef<SavedDraftCheck|null>(null)
const editorPanel=ref<{locateObject:(id:string)=>boolean}|null>(null)
async function openPublishCheck(opener:HTMLElement){
  if(!editorPanel.value){error.value='画布尚未加载，请稍候';return}
  const result=await checkDraft()
  if(!result)return
  await nextTick()
  if(opener.isConnected)opener.focus({preventScroll:true})
  checkedDraft.value=result
}
async function locatePublishFinding(id:string){
  const reviewed=checkedDraft.value
  checkedDraft.value=null
  await nextTick()
  const current=selected.value
  if(!reviewed||current?.id!==reviewed.screenId||current.version!==reviewed.screenVersion||current.draftVersionId!==reviewed.draftVersionId||hasUnsavedChanges.value)return
  if(!editorPanel.value?.locateObject(id))error.value='这个图元已不可定位，请重新检查草稿'
}
const previewMode=ref<'draft'|'published'|null>(null)
const draftAvailable=computed(()=>!!draftPreview.value&&!jsonDirty.value&&!editorPending.value)
function openDraftPreview(){if(draftAvailable.value&&!busy.value)previewMode.value='draft'}
async function openPublishedPreview(){
  if(busy.value||!selected.value?.publishedVersionId||versionStale.value)return
  publishedPreview.value=null
  previewMode.value='published'
  await showPublished()
}
watch(()=>selected.value?.id,()=>{previewMode.value=null;versionDrawerOpen.value=false;jsonOpen.value=false;checkedDraft.value=null;if(importChoice.value?.target)importChoice.value=null})
const screenOptions=computed(()=>screens.value.map(s=>({id:s.id,name:s.name,folderId:s.folderId,draftVersionId:s.draftVersionId})))
const hasUnsavedChanges=computed(()=>mode.value==='editor'
 ? editorHasUnsavedChanges(openDocs.value,activeDocId.value,draftDirty.value,editorPending.value)
 : selectedHasUnsavedChanges(selected.value,draftDirty.value,editorPending.value))
function onOpenAdvanced(kind:'binding'|'navigation'){advancedKind.value=kind;advancedOpen.value=true}
watch(hasUnsavedChanges, value=>{sceneDraftDirty.value=value}, {immediate:true,flush:'sync'})
const editorSelectedIds=ref<string[]>([])
const componentPresetId=computed(()=>{const id=editorSelectedIds.value.length===1?editorSelectedIds.value[0]:'';return /^(valve|pump)-[0-9a-f]{8,40}-1$/.test(id)?id:''})
const presetBindingObjectId=computed(()=>componentPresetId.value||(editorSelectedIds.value.length===1?editorSelectedIds.value[0]:''))
function onEditorSelection(ids:string[]){editorSelectedIds.value=Array.isArray(ids)?ids:[]}
const pending=ref<PendingBatch[]>([])
const screenManager=ref<{refreshPage:()=>Promise<void>}|null>(null)
async function refreshCurrentScreenList(){
  if(mode.value==='manage'){await screenManager.value?.refreshPage();return}
  await load()
}
let pendingRestore:RestoredVersion|null=null
let pendingManual:RestoredVersion|null=null
async function loadPending(){pending.value=(await request<{items:PendingBatch[]}>('/imports')).items}
const stageFlow = useScreensStage({ busy, execute, load, loadPending, notice, error, screenVersionBySlug: slug => screens.value.find(s => s.slug === slug)?.version })
const screenImport = useScreenImport()
const importInput=ref<HTMLInputElement|null>(null)
const batchInput=ref<HTMLInputElement|null>(null)
type ImportChoice={files:File[];folderId:string;target?:{id:string;name:string;replace:boolean;version:number};notice?:string}
const importChoice=shallowRef<ImportChoice|null>(null)
let batchFolder=''
function chooseCurrentImport(file:File){
 const screen=selected.value
 if(!screen||busy.value||versionStale.value)return
 importChoice.value={files:[file],folderId:screen.folderId||'',target:{id:screen.id,name:screen.name,replace:!!screen.draftVersionId,version:screen.version}}
}
const importBusy=computed(()=>['uploading','converting','committing'].includes(screenImport.phase.value))
const importPhaseLabel=computed(()=>({uploading:'上传中',converting:'转换中',committing:'生成草稿'} as Record<string,string>)[screenImport.phase.value]||'')
const newDrawing=ref(false)
const drawingName=ref('未命名')
async function createDrawing(){
 if(!drawingName.value.trim()||busy.value)return
 let created:Screen|undefined
 await execute(async()=>{
  created=await request<Screen>('/screens','POST',screenCreateBody(drawingName.value.trim(),newScreenSlug(),selected.value?.folderId||''))
  rememberScreen(ctx,created)
  newDrawing.value=false
 })
 if(created)openEditor(created)
}
function openImportPicker(){if(busy.value||!selected.value||versionStale.value)return;importInput.value?.click()}
function openBatchPicker(folderId=''){
 if(busy.value)return
 batchFolder=folderId
 batchInput.value?.click()
}
function onBatchFilesPicked(e:Event){
 const input=e.target as HTMLInputElement, files=Array.from(input.files||[])
 input.value=''
 if(files.length&&!busy.value)importChoice.value={files,folderId:batchFolder}
}
function onImportFilePicked(e:Event){
 const input=e.target as HTMLInputElement, file=input.files?.[0]
 input.value=''
 if(file)chooseCurrentImport(file)
}
async function submitDrawingImport(options:{mode:DrawingImportMode;folderId:string}){
 const choice=importChoice.value
 if(!choice||busy.value)return
 if(choice.target){
  const screen=selected.value
  if(!screen||screen.id!==choice.target.id||versionStale.value)return
  if(screen.version!==choice.target.version|| (!!screen.draftVersionId)!==choice.target.replace){
   chooseCurrentImport(choice.files[0])
   if(importChoice.value)importChoice.value={...importChoice.value,notice:'草稿版本在准备导入期间发生变化，请重新核对目标。'}
   return
  }
  if(!confirmDiscardScene())return
  importChoice.value=null
  await runImportFile(screen,choice.files[0],options.mode)
  return
 }
 importChoice.value=null
 await execute(async()=>{
  const outcome=await screenImport.importBatch(choice.files,{mode:options.mode,folderId:options.folderId,conflict:'rename'})
  if(outcome.status!=='completed')throw Error(outcome.error||'批量导入失败')
  await refreshCurrentScreenList()
  notice.value=`已创建 ${outcome.created} 个画面${outcome.failed?`，失败 ${outcome.failed} 个（${outcome.results.filter(r=>r.status!=='committed').map(r=>r.file+': '+(r.message||r.status)).join('；')}）`:''}`
 })
}
async function runImportFile(screen:Screen,file:File,importMode:DrawingImportMode){
 const replace=!!screen.draftVersionId
 await execute(async()=>{const outcome=await screenImport.importToScreen(screen.id,file,{mode:importMode,expectedVersion:screen.version,replace})
  if(selected.value?.id!==screen.id)return
  if(outcome.status!=='completed'){
   if(/恰好一个画面/.test(outcome.error)&&file.name.toLowerCase().endsWith('.zip')){
    importChoice.value={files:[file],folderId:screen.folderId||'',notice:'此 ZIP 有多个画面，不能覆盖当前草稿。可改为创建独立草稿。'}
    return
   }
   throw Error(outcome.error||'导入失败')
  }
  const current=await fetchScreenRow(screen.id);rememberScreen(ctx,current)
  let scene:unknown=JSON.parse(blankSceneText())
  if(current.draftVersionId){const draft=await request<{scene:unknown;versionId:string;screenVersion:number}>(`/screens/${current.id}/draft`);if(!draftSnapshotMatches(draft,current))throw Error('画面在导入后被并行修改，请重新选择画面核对');scene=draft.scene}
  applyScreenScene(current,scene);syncActiveDocFromScreen()
  const diagnosticCount=Object.values(outcome.diagnosticSummary??{}).reduce((sum,count)=>sum+count,0)
  notice.value=`已导入「${file.name}」 · 草稿${diagnosticCount>0?` · ${diagnosticCount} 项诊断`:''}`})
}
async function cancelScreenImport(){if(!importBusy.value)return;await screenImport.cancelImport()}
function openEditor(s:Screen){if(showAll.value){void choose(s);return}void router.push(screenRoute('edit',s.id))}
async function choose(target:Screen|string){if(busy.value||!confirmDiscardScene())return;const previousScene=draftPreview.value,previousText=text.value,previousPending=[...pendingInputs].sort().join('|');await execute(async()=>{const id=typeof target==='string'?target:target.id;const current=await fetchScreenRow(id);let scene:unknown=JSON.parse(blankSceneText());if(current.draftVersionId){const draft=await request<{scene:unknown;versionId:string;screenVersion:number}>(`/screens/${current.id}/draft`);if(!draftSnapshotMatches(draft,current))throw Error('画面在读取时已变化，请重新选择');scene=draft.scene}if(draftPreview.value!==previousScene||text.value!==previousText||[...pendingInputs].sort().join('|')!==previousPending)throw Error('加载期间画面发生修改，请先保存后重试');rememberScreen(ctx,current);applyScreenScene(current,scene)})}
function onVersionRestored(result:RestoredVersion){if(selected.value?.id===result.screenId){versionStale.value=true;pendingRestore=result}}
function onRestoreUncertain(id:string){if(selected.value?.id===id){versionStale.value=true;error.value='恢复结果需要核对，请重新选择画面'}}
function onVersionBusy(value:boolean){busy.value=value;if(!value&&pendingRestore){const result=pendingRestore;pendingRestore=null;void finishRestore(result)}}
async function finishRestore(result:RestoredVersion,message='历史版本已恢复为新草稿，已发布画面未改变'){const previousScene=draftPreview.value,previousText=text.value;await execute(async()=>{const current=await fetchScreenRow(result.screenId);if(!restoreSnapshotMatches(current,result))throw Error('更新后画面已变化，请重新选择并核对');const draft=await request<{scene:unknown;versionId:string;screenVersion:number}>(`/screens/${result.screenId}/draft`);if(!restoredDraftMatches(draft,result,draftPreview.value===previousScene&&text.value===previousText))throw Error('更新后画面已变化，请重新选择并核对');rememberScreen(ctx,current);applyScreenScene(current,draft.scene);syncActiveDocFromScreen();notice.value=message})}
function onManualSaved(result:RestoredVersion){if(selected.value?.id===result.screenId){versionStale.value=true;pendingManual=result}}
function onManualUncertain(id:string){if(selected.value?.id===id){versionStale.value=true;error.value='绑定结果需要核对，请重新选择画面'}}
function onManualBusy(value:boolean){busy.value=value;if(!value&&pendingManual){const result=pendingManual;pendingManual=null;void finishRestore(result,'绑定已保存为新草稿，已发布画面未改变')}}
function warnBeforeUnload(event:BeforeUnloadEvent){if(busy.value||hasUnsavedChanges.value){event.preventDefault();event.returnValue=''}}
const removeNavigationGuard=router.beforeEach((to,from)=>to.fullPath===from.fullPath||(!(mode.value==='editor'&&busy.value)&&(docs.isAuthorizedDocumentRoute(to.fullPath)||confirmDiscardScene())))
const catalogIncomplete = ref(false)
let catalogController: AbortController | undefined
let leaving = false
async function loadEditorCatalog() {
  if (leaving || catalogController) return
  const controller = new AbortController()
  catalogController = controller
  catalogIncomplete.value = false
  const results = await Promise.allSettled([
    load({ signal: controller.signal, openIds: () => new Set(openDocs.value.map(doc => doc.id)) }),
    loadFolders(controller.signal),
  ])
  if (controller.signal.aborted) return
  catalogController = undefined
  catalogIncomplete.value = results.some(result => result.status === 'rejected')
}

watch(()=>props.screenId,async id=>{
  if(!id)return
  if(mode.value==='editor'){
    if(activeDoc.value?.id!==id) await openDocById(id)
    return
  }
  if(selected.value?.id===id)return
  if(!screens.value.length)await execute(async()=>{await load()})
  await choose(id)
})
onMounted(async()=>{
  window.addEventListener('beforeunload',warnBeforeUnload)
  if(mode.value==='editor'&&props.screenId){
    // Request the editor code alongside the document so splitting the
    // management route does not introduce a new editor network waterfall.
    void importEditorSurface().catch(()=>{})
    // A known ID opens through the detail/draft API, never the whole project list.
    // Discovery is independent so slow pages do not hold the editor busy.
    await openDocById(props.screenId)
    if(!leaving) void loadEditorCatalog()
    return
  }
  if(mode.value==='manage'){await execute(loadFolders);return}
  await execute(async()=>{
    await Promise.all([load(),loadFolders(),...(showImport.value||showAll.value?[loadPending()]:[])])
  })
  if(showImport.value)void stageFlow.loadMgpCapability()
  if(props.batchId)await stageFlow.restoreStage(props.batchId)
  if(props.screenId)await choose(props.screenId)
})
onBeforeUnmount(()=>{
  leaving=true;catalogController?.abort()
  window.removeEventListener('beforeunload',warnBeforeUnload)
  removeNavigationGuard();sceneDraftDirty.value=false
})
const currentScreen = computed(()=>selected.value as Screen)
provide(screensContextKey,{screens,folders,selected,pending,busy,error,notice,execute,loadScreens:load,loadFolders,flow:stageFlow})
</script>
<template>
 <div v-if="error" class="alert error" role="alert">{{error}}</div><div v-if="notice && (mode!=='editor'||!['草稿已保存','草稿已自动保存'].includes(notice))" class="alert success" role="status">{{notice}}</div>
 <div v-if="mode==='editor' && catalogIncomplete" class="alert warning" role="status">项目目录加载不全。 <button type="button" class="text-button" @click="loadEditorCatalog">重试</button></div>
 <div v-if="importBusy" class="alert warning" role="status">正在导入：{{importPhaseLabel}}… <button type="button" class="outline" @click="cancelScreenImport">取消</button></div>
 <input v-if="mode==='editor'" ref="importInput" type="file" :accept="drawingImportAccept" style="display:none" @change="onImportFilePicked">
 <ScreensEditorToolbar v-if="mode==='editor'" v-model:auto-save="autoSave" :active-draft-dirty="draftDirty||editorPending" :json-open="jsonOpen" @toggle-json="jsonOpen=!jsonOpen" :draft-available="draftAvailable" :open-docs="openDocs" :active-doc-id="activeDocId" :selected="selected" :busy="busy" :version-stale="versionStale" :has-unsaved-changes="hasUnsavedChanges" @switch-doc="switchDoc" @close-doc="closeDoc" @show-draft="openDraftPreview" @show-published="openPublishedPreview" @save="save" @publish="publish" @check-publish="openPublishCheck" @unpublish="unpublish" @open-advanced="advancedOpen = true" @open-versions="versionDrawerOpen = true" @import="openImportPicker">
 </ScreensEditorToolbar>
 <div v-if="showVersions && !selected" class="page-head"><div><h1>版本与发布</h1><p class="sub">选择画面查看版本历史、回滚、发布与只读令牌。</p></div></div>
 <EditorPreviewDialog v-if="mode==='editor' && selected && previewMode" :mode="previewMode" :title="selected.name" :id="selected.id" :slug="selected.slug" :draft-version="selected.draftVersionId" :published-version="selected.publishedVersionId" :draft="draftAvailable ? draftPreview : null" :published="publishedPreview" :busy="busy" :error="error" :dirty="draftDirty" @draft="openDraftPreview" @published="openPublishedPreview" @close="previewMode=null" />
 <EditorVersionDrawer v-if="mode==='editor' && selected && versionDrawerOpen" :key="selected.id" :screen="selected" :busy="busy" :stale="versionStale" :unsaved="draftDirty||editorPending||jsonDirty" @dismiss="versionDrawerOpen=false" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy" />
 <DrawingImportDialog v-if="importChoice" :files="importChoice.files" :folders="folders" :folder-id="importChoice.folderId" :target="importChoice.target" :dirty="draftDirty||editorPending" :busy="busy" :notice="importChoice.notice" @cancel="importChoice=null" @submit="submitDrawingImport"/>
 <PublishCheckDialog v-if="checkedDraft" :result="checkedDraft" @dismiss="checkedDraft=null" @locate="locatePublishFinding" />
 <ScreensImportPanel v-if="showImport" />
 <ScreensListPanel v-if="showManage" ref="screenManager" :server-paging="mode==='manage'" @open="openEditor" @create-from-files="openBatchPicker" />
 <ScreensVersionsPanel v-if="showVersions" :selected="selected" :published-preview="publishedPreview" :version-stale="versionStale" :has-unsaved-changes="hasUnsavedChanges" @publish="publish" @unpublish="unpublish" @show-published="showPublished" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy" @choose="choose" />
 <AppModal v-if="newDrawing" label="新建图纸" @dismiss="newDrawing=false">
  <form class="modal-card" style="width:min(380px,94vw);padding:16px" @submit.prevent="createDrawing">
   <h2>新建图纸</h2>
   <label>名称 <input v-model="drawingName" autofocus maxlength="100" required></label>
   <footer><button type="button" @click="newDrawing=false">取消</button><button class="primary" :disabled="busy||!drawingName.trim()">确定</button></footer>
  </form>
 </AppModal>
 <ScreensEditorPanel @preview="openDraftPreview" v-if="selected && showEditor" ref="editorPanel" :text="(jsonOpen||jsonDirty) ? draftApi.displayText.value : ''" @update:text="text=$event" v-model:json-dirty="jsonDirty" :show-json="jsonOpen" @toggle-json="jsonOpen=!jsonOpen" :selected="currentScreen" :show-all="showAll" :draft-preview="draftPreview" :published-preview="publishedPreview" :pending-inputs="[...pendingInputs]" :editor-pending="editorPending" :busy="busy" :version-stale="versionStale" :has-unsaved-changes="hasUnsavedChanges" :active-draft-dirty="draftDirty" :screen-options="screenOptions" :folders="folders" :active-doc-id="activeDocId" @change="editorChange" @selection-change="onEditorSelection" @open-advanced="onOpenAdvanced" @open-screen="openDocById" @import-file="chooseCurrentImport" @binding-saved="onManualSaved" @binding-uncertain="onManualUncertain" @binding-busy="onManualBusy" @mark-input="markEditorInput" @render-draft="renderDraft" @save="save" @publish="publish" @unpublish="unpublish" @show-published="showPublished" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy"  >
  <template #file-menu>
   <button type="button" :disabled="busy" @click="drawingName='未命名';newDrawing=true">新建图纸</button>
   <button type="button" :disabled="busy||versionStale" @click="openImportPicker">导入</button>
  </template>
  <template #file-tools>
   <button class="graph-action" type="button" title="重新加载草稿" aria-label="重新加载草稿" :disabled="busy||hasUnsavedChanges||editorPending" @click="choose(selected.id)">
    <svg viewBox="0 0 18 18"><path d="M9 2a7 7 0 1 0 7 7M6 5l3-3-3-2"/></svg>
   </button>
   <button class="graph-action" type="button" title="切换自动保存" aria-label="切换自动保存" :aria-pressed="autoSave" @click="autoSave=!autoSave">
    <svg viewBox="0 0 18 18"><path d="M7 15H2V2h10l3 3v3M5 2v5h6V2M5 15v-5h3M15 15l2 2"/><circle cx="12" cy="12" r="3.5"/></svg>
   </button>
   <span class="graph-divider"/>
   <button class="graph-action" type="button" title="版本历史" aria-label="版本历史" aria-haspopup="dialog" :disabled="busy" @click="versionDrawerOpen=true">
    <svg viewBox="0 0 18 18"><path d="M2 3v5h5M2 8a7 7 0 1 1 1 5M9 5v5h4"/></svg>
   </button>
   <button class="graph-action" type="button" title="发布前检查" aria-label="检查当前版本" :disabled="busy||versionStale||hasUnsavedChanges||!selected.draftVersionId" @click="openPublishCheck($event.currentTarget as HTMLElement)">
    <svg viewBox="0 0 18 18"><path d="M2 3v5h5M2 8a7 7 0 1 1 1 5M6 10l2 2 5-6"/></svg>
   </button>
   <button class="graph-action" type="button" title="访问最新发布版本" aria-label="访问最新发布版本" :disabled="busy||versionStale||!selected.publishedVersionId" @click="openPublishedPreview">
    <svg viewBox="0 0 18 18"><path d="M2 3h14v10H2zM6 15h6"/><path d="M7 5l5 3-5 3z" fill="currentColor"/></svg>
   </button>
  </template>
  <template #access-tools>
   <button class="graph-action" type="button" aria-label="管理访问链接" title="管理访问链接" :disabled="busy" @click="router.push('/screens/'+selected.id+'/versions')">
    <svg viewBox="0 0 18 18"><path d="M2 8l11-5v12L2 11zM5 12l1 4h2l-1-4M15 7v4"/></svg>
   </button>
  </template>
 </ScreensEditorPanel>
 <ScreensViewTokens v-if="selected && (showAll || showVersions)" :screen="currentScreen" />
 <ScreensAdvancedPanel v-if="selected && (showAll || (showEditor && advancedOpen))" :selected="currentScreen" :show-all="showAll" :show-editor="showEditor" :advanced-kind="advancedKind" :draft-preview="draftPreview" :screens="screens" :busy="busy" :version-stale="versionStale" :json-dirty="jsonDirty" :editor-pending="editorPending" :has-unsaved-changes="hasUnsavedChanges" :component-preset-id="componentPresetId" :preset-binding-object-id="presetBindingObjectId" @change="editorChange" @close="advancedOpen=false" @update:kind="advancedKind=$event" @saved="onManualSaved" @uncertain="onManualUncertain" @busy-change='onManualBusy' />
 <input ref='batchInput' type="file" :accept="drawingImportAccept" multiple style="display:none" @change="onBatchFilesPicked">
</template>


<style scoped>
</style>

<style scoped>
.graph-action{display:grid;place-items:center;width:28px;height:28px;padding:0;border:0;background:none;color:var(--c-text)}
.graph-action svg{width:18px;height:18px;fill:none;stroke:currentColor;stroke-width:1.08;stroke-linejoin:round}
.graph-action[aria-pressed=true]{color:var(--c-primary)}
.graph-action:hover:enabled{background:var(--c-panel-2)}
.graph-divider{width:1px;height:18px;background:var(--c-line);margin:0 4px}
</style>
