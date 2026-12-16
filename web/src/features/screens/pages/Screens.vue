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
import ScreensAdvancedPanel from '../../../components/screens/ScreensAdvancedPanel.vue'
import { screensContextKey } from '../screensContext'
import { useScreensStage } from '../useScreensStage'
import { useScreenImport } from '../useScreenImport'
import { useEditorDocuments } from '../useEditorDocuments'
import { useScreenDraft } from '../useScreenDraft'
import { useScreenPublish } from '../useScreenPublish'
import { createFolderState, createScreensEditorContext, fetchScreenRow, rememberScreen } from '../screensEditorContext'
import ScreensCreateDialog from '../../../components/screens/ScreensCreateDialog.vue'
import DrawingImportDialog from '../../../components/screens/DrawingImportDialog.vue'
import {drawingImportAccept,type DrawingImportMode} from '../drawingImportOptions'
import { fetchScreenById, screenDetailPath, screenRoute, screenCreateBody, newScreenSlug } from '../screensList'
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

const props=defineProps<{section?:'all'|'manage'|'import'|'versions'|'editor';screenId?:string;batchId?:string;versionSource?:string}>()
const mode=computed(()=>props.section||'all')
const showAll=computed(()=>mode.value==='all')
const showManage=computed(()=>showAll.value||mode.value==='manage')
const showImport=computed(()=>showAll.value||mode.value==='import')
const showVersions=computed(()=>showAll.value||mode.value==='versions')
const showEditor=computed(()=>showAll.value||mode.value==='editor')
const advancedOpen=ref(false)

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
let previewOpener:HTMLElement|null=null
let previewFocusPending:HTMLElement|null=null
function rememberPreviewOpener(){
  if(previewMode.value)return
  const active=document.activeElement
  previewOpener=typeof HTMLElement!=='undefined'&&active instanceof HTMLElement&&active!==document.body?active:null
  previewFocusPending=null
}
function restorePreviewFocus(target:HTMLElement|null) {
  if(!target?.isConnected||!target.getClientRects().length||target.closest('[hidden],[inert]')||previewMode.value)return
  // Preserve focus if the user has already moved to a different workbench
  // action, especially when the read completes after the preview is closed.
  const active=document.activeElement
  if(active!==document.body&&active!==document.documentElement)return
  if(target.matches(':disabled')){if(busy.value)previewFocusPending=target;return}
  target.focus({preventScroll:true})
}
function closePreview(){
  const target=previewOpener
  previewOpener=null
  previewMode.value=null
  void nextTick(()=>restorePreviewFocus(target))
}
watch(busy,value=>{
  if(value||!previewFocusPending)return
  const target=previewFocusPending
  previewFocusPending=null
  void nextTick(()=>restorePreviewFocus(target))
})
const draftAvailable=computed(()=>!!draftPreview.value&&!jsonDirty.value&&!editorPending.value)
function openDraftPreview(){if(draftAvailable.value&&!busy.value){rememberPreviewOpener();previewMode.value='draft'}}
async function openPublishedPreview(){
  if(busy.value||!selected.value?.publishedVersionId||versionStale.value)return
  rememberPreviewOpener()
  publishedPreview.value=null
  previewMode.value='published'
  await showPublished()
}
watch(()=>selected.value?.id,()=>{previewOpener=null;previewFocusPending=null;previewMode.value=null;versionDrawerOpen.value=false;jsonOpen.value=false;checkedDraft.value=null;importChoice.value=null;advancedOpen.value=false})
const screenOptions=computed(()=>screens.value.map(s=>({id:s.id,name:s.name,folderId:s.folderId,draftVersionId:s.draftVersionId})))
const hasUnsavedChanges=computed(()=>mode.value==='editor'
 ? editorHasUnsavedChanges(openDocs.value,activeDocId.value,draftDirty.value,editorPending.value)
 : selectedHasUnsavedChanges(selected.value,draftDirty.value,editorPending.value))
function onOpenAdvanced(){advancedOpen.value=true}
watch(hasUnsavedChanges, value=>{sceneDraftDirty.value=value}, {immediate:true,flush:'sync'})
const editorSelectedIds=ref<string[]>([])
const presetBindingObjectId=computed(()=>editorSelectedIds.value.length===1?editorSelectedIds.value[0]:'')
function onEditorSelection(ids:string[]){editorSelectedIds.value=Array.isArray(ids)?ids:[]}
const pending=ref<PendingBatch[]>([])
const pendingLoading=ref(false), pendingError=ref('')
let pendingRequest=0
const batchLoading=ref(false), batchError=ref('')
let batchReader:AbortController|undefined
const screenManager=ref<{refreshPage:()=>Promise<void>}|null>(null)
async function refreshCurrentScreenList(){
  if(mode.value==='manage'){await screenManager.value?.refreshPage();return}
  await load()
}
let pendingRestore:RestoredVersion|null=null
let pendingManual:RestoredVersion|null=null
async function loadPending(){
  const sequence=++pendingRequest
  pendingLoading.value=true;pendingError.value=''
  try {
    const result=await request<{items:PendingBatch[]}>('/imports')
    if(sequence===pendingRequest)pending.value=result.items
  }catch(e){
    if(sequence===pendingRequest)pendingError.value=e instanceof Error?e.message:'无法读取暂存批次'
    throw e
  }finally{if(sequence===pendingRequest)pendingLoading.value=false}
}
const stageFlow = useScreensStage({ busy, execute, load, loadPending, notice, error, screenVersionBySlug: slug => screens.value.find(s => s.slug === slug)?.version })
async function loadRouteBatch(force=false){
  batchReader?.abort();batchReader=undefined
  const id=props.batchId
  batchError.value=''
  if(!id||!showImport.value||(!force&&stageFlow.stage?.id===id)){batchLoading.value=false;return}
  const reader=new AbortController()
  batchReader=reader;batchLoading.value=true
  try{await stageFlow.restoreRouteStage(id,reader.signal)}
  catch(e){if(!reader.signal.aborted)batchError.value=e instanceof Error?e.message:'无法读取暂存批次'}
  finally{if(batchReader===reader){batchReader=undefined;batchLoading.value=false}}
}
function openImportBatch(id:string){
  if(busy.value||stageFlow.stageWriteBusy||stageFlow.versionStageBusy)return
  if(id===props.batchId){void loadRouteBatch(true);return}
  void router.push('/imports/'+encodeURIComponent(id))
}
const versionSelection=computed(()=>mode.value!=='versions'?selected.value:props.screenId&&selected.value?.id===props.screenId?selected.value:null)
const versionWrite=ref(false), versionScopeReading=ref(false)
let versionReader:AbortController|undefined
async function loadVersionScope(id:string|undefined){
  versionReader?.abort()
  const reader=new AbortController()
  versionReader=reader;versionScopeReading.value=true
  error.value=''
  try{
    if(!id){
      selected.value=null
      // The list can already be used while ancillary metadata is pending.
      const results=await Promise.allSettled([load({signal:reader.signal}),loadFolders(reader.signal)])
      if(results[0].status==='rejected')throw results[0].reason
      return
    }
    const current=await fetchScreenById(key=>request<Screen>(screenDetailPath(key),'GET',undefined,reader.signal),id)
    if(reader.signal.aborted)return
    let scene:unknown=JSON.parse(blankSceneText())
    if(current.draftVersionId){
      const draft=await request<{scene:unknown;versionId:string;screenVersion:number}>(`/screens/${current.id}/draft`,'GET',undefined,reader.signal)
      if(reader.signal.aborted)return
      if(!draftSnapshotMatches(draft,current))throw Error('画面在读取时已变化，请重新选择')
      scene=draft.scene
    }
    if(props.screenId===id&&versionReader===reader){rememberScreen(ctx,current);applyScreenScene(current,scene)}
  }catch(e){
    if(!reader.signal.aborted&&versionReader===reader)error.value=e instanceof Error?e.message:'读取画面版本失败'
  }finally{
    if(versionReader===reader){versionReader=undefined;versionScopeReading.value=false}
  }
}
async function runVersionWrite(action:()=>Promise<void>){
  if(mode.value!=='versions'){await action();return}
  if(versionWrite.value||busy.value||versionScopeReading.value||!versionSelection.value)return
  versionWrite.value=true
  try{await action()}finally{versionWrite.value=false}
}
function publishFromVersions(note:string){void runVersionWrite(()=>publish(note))}
function unpublishFromVersions(){void runVersionWrite(unpublish)}
function retryVersionScope(){if(!versionScopeReading.value)void loadVersionScope(props.screenId)}
const editorAddressUnresolved=ref(false)
const editorSelection=computed(()=>editorAddressUnresolved.value?null:selected.value)
async function openAddressedEditor(id:string){
  if(activeDoc.value?.id===id){editorAddressUnresolved.value=false;return}
  editorAddressUnresolved.value=true
  await openDocById(id)
  if(props.screenId===id)editorAddressUnresolved.value=activeDocId.value!==id
}
const screenImport = useScreenImport()
const batchInput=ref<HTMLInputElement|null>(null)
type ImportChoice={files:File[];folderId:string;opener?:HTMLElement|null}
const importChoice=shallowRef<ImportChoice|null>(null)
let batchOpener:HTMLElement|null=null
let batchFolder=''
function importDroppedDrawing(file:File){
 if(!busy.value)importChoice.value={files:[file],folderId:selected.value?.folderId||''}
}
const importBusy=computed(()=>['uploading','converting','committing'].includes(screenImport.phase.value))
const importPhaseLabel=computed(()=>({uploading:'上传中',converting:'转换中',committing:'生成草稿'} as Record<string,string>)[screenImport.phase.value]||'')
const newDrawing=ref<{folderId:string;initialName?:string}|null>(null)
function openNewDrawing(folderId:string,initialName?:string){
 if(busy.value)return
 error.value=''
 newDrawing.value={folderId,initialName}
}
function openNewDrawingFromEditor(event:MouseEvent){
 // The file menu closes on selection; return dialog focus to its visible trigger.
 const menu=(event.currentTarget as HTMLElement|null)?.closest('details')
 menu?.querySelector<HTMLElement>('summary')?.focus()
 openNewDrawing(selected.value?.folderId||'','未命名')
}
async function createDrawing(data:{name:string;slug:string;folderId:string}){
 if(!data.name.trim()||busy.value)return
 let created:Screen|undefined
 await execute(async()=>{
  created=await request<Screen>('/screens','POST',screenCreateBody(data.name,data.slug||newScreenSlug(),data.folderId))
  rememberScreen(ctx,created)
  newDrawing.value=null
  notice.value='画面已创建'
 })
 if(created)openEditor(created)
}
function openImportPicker(){openBatchPicker(selected.value?.folderId||'')}
function openBatchPicker(folderId=''){
 if(busy.value)return
 batchFolder=folderId
 const active=document.activeElement
 batchOpener=typeof HTMLElement!=='undefined'&&active instanceof HTMLElement&&active!==document.body?active:null
 batchInput.value?.click()
}
function onBatchFilesPicked(e:Event){
 const input=e.target as HTMLInputElement, files=Array.from(input.files||[])
 input.value=''
 if(files.length&&!busy.value)importChoice.value={files,folderId:batchFolder,opener:batchOpener}
 batchOpener=null
}
async function submitDrawingImport(options:{mode:DrawingImportMode;folderId:string}){
 const choice=importChoice.value
 if(!choice||busy.value)return
 importChoice.value=null
 const editor=mode.value==='editor'
 let createdId='',message=''
 await execute(async()=>{
  const outcome=await screenImport.importBatch(choice.files,{...options,conflict:'rename'})
  if(outcome.status!=='completed')throw Error(outcome.error||'导入失败')
  const failures=outcome.results.filter(r=>r.status!=='committed').map(r=>r.file+'：'+(r.message||r.status)).join('；')
  if(!outcome.created)throw Error(failures||'导入失败，未创建图纸')
  const result=outcome.results[0]
  if(editor&&choice.files.length===1&&result?.status==='committed'&&result.screenId){
   createdId=result.screenId
   message=`已导入「${choice.files[0].name}」 · 已新建图纸「${result.name||choice.files[0].name}」`
  }else{
   message=`已创建 ${outcome.created} 个画面${outcome.failed?`，失败 ${outcome.failed} 个（${failures}）`:''}`
  }
  notice.value=message
  if(editor){
   catalogController?.abort()
   catalogController=undefined
   void loadEditorCatalog()
  }else await refreshCurrentScreenList()
 })
 // Keep unsaved fields and active tools intact. A clean editor can open a new tab.
 if(createdId&&!leaving&&!error.value&&!hasUnsavedChanges.value&&!versionStale.value){
  await openDocById(createdId)
  if(!leaving)notice.value=message
 }
}
async function cancelScreenImport(){if(!importBusy.value||screenImport.cancelling.value)return;await screenImport.cancelImport()}
function openEditor(s:Screen){if(showAll.value){void choose(s);return}void router.push(screenRoute('edit',s.id))}
async function choose(target:Screen|string){if(busy.value||!confirmDiscardScene())return;const previousScene=draftPreview.value,previousText=text.value,previousPending=[...pendingInputs].sort().join('|');await execute(async()=>{const id=typeof target==='string'?target:target.id;const current=await fetchScreenRow(id);let scene:unknown=JSON.parse(blankSceneText());if(current.draftVersionId){const draft=await request<{scene:unknown;versionId:string;screenVersion:number}>(`/screens/${current.id}/draft`);if(!draftSnapshotMatches(draft,current))throw Error('画面在读取时已变化，请重新选择');scene=draft.scene}if(draftPreview.value!==previousScene||text.value!==previousText||[...pendingInputs].sort().join('|')!==previousPending)throw Error('加载期间画面发生修改，请先保存后重试');rememberScreen(ctx,current);applyScreenScene(current,scene)})}
function onVersionRestored(result:RestoredVersion){if(selected.value?.id===result.screenId){versionStale.value=true;pendingRestore=result}}
function onRestoreUncertain(id:string){if(selected.value?.id===id){versionStale.value=true;error.value='恢复结果需要核对，请重新选择画面'}}
function onVersionBusy(value:boolean){
  busy.value=value
  const managingVersions=mode.value==='versions'
  if(value){if(managingVersions)versionWrite.value=true;return}
  const result=pendingRestore
  pendingRestore=null
  if(result){void finishRestore(result).finally(()=>{if(managingVersions)versionWrite.value=false})}
  else if(managingVersions)versionWrite.value=false
}
async function finishRestore(result:RestoredVersion,message='历史版本已恢复为新草稿，已发布画面未改变'){const previousScene=draftPreview.value,previousText=text.value;await execute(async()=>{const current=await fetchScreenRow(result.screenId);if(!restoreSnapshotMatches(current,result))throw Error('更新后画面已变化，请重新选择并核对');const draft=await request<{scene:unknown;versionId:string;screenVersion:number}>(`/screens/${result.screenId}/draft`);if(!restoredDraftMatches(draft,result,draftPreview.value===previousScene&&text.value===previousText))throw Error('更新后画面已变化，请重新选择并核对');rememberScreen(ctx,current);applyScreenScene(current,draft.scene);syncActiveDocFromScreen();notice.value=message})}
function onManualSaved(result:RestoredVersion){if(selected.value?.id===result.screenId){versionStale.value=true;pendingManual=result}}
function onManualUncertain(id:string){if(selected.value?.id===id){versionStale.value=true;error.value='绑定结果需要核对，请重新选择画面'}}
function onManualBusy(value:boolean){busy.value=value;if(!value&&pendingManual){const result=pendingManual;pendingManual=null;void finishRestore(result,'绑定已保存为新草稿，已发布画面未改变')}}
function warnBeforeUnload(event:BeforeUnloadEvent){if(busy.value||hasUnsavedChanges.value){event.preventDefault();event.returnValue=''}}
// Only the initial import catalog/list GETs may hold the shared busy flag
// without owning a write. They still disable forms until they complete.
let importBootstrapReading=false
const removeNavigationGuard=router.beforeEach((to,from)=>{
  if(to.fullPath===from.fullPath)return true
  if(mode.value==='import'&&((busy.value&&!importBootstrapReading)||stageFlow.stageWriteBusy||stageFlow.versionStageBusy)){
    notice.value='当前导入操作仍在处理，请等待结果后再切换批次或离开。'
    return false
  }
  if((mode.value==='editor'&&busy.value)||(mode.value==='versions'&&versionWrite.value))return false
  return docs.isAuthorizedDocumentRoute(to.fullPath)||confirmDiscardScene()
})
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

watch(()=>props.batchId,()=>void loadRouteBatch(),{immediate:true})
watch(()=>props.screenId, id=>{if(mode.value==='versions')void loadVersionScope(id)},{immediate:true})
watch(()=>props.screenId,async id=>{
  if(!id||mode.value==='versions')return
  if(mode.value==='editor'){
    await openAddressedEditor(id)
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
    await openAddressedEditor(props.screenId)
    if(!leaving) void loadEditorCatalog()
    return
  }
  if(mode.value==='manage'){await execute(loadFolders);return}
  if(mode.value==='versions')return
  importBootstrapReading=mode.value==='import'
  try{
    await execute(async()=>{
      await Promise.all([load(),loadFolders(),...(showImport.value||showAll.value?[loadPending().catch(()=>{})]:[])])
    })
  }finally{importBootstrapReading=false}
  if(!leaving&&showImport.value)void stageFlow.loadMgpCapability()
  if(props.screenId)await choose(props.screenId)
})
onBeforeUnmount(()=>{
  leaving=true;catalogController?.abort();batchReader?.abort();versionReader?.abort();versionReader=undefined;pendingRequest++
  window.removeEventListener('beforeunload',warnBeforeUnload)
  removeNavigationGuard();sceneDraftDirty.value=false
})
const currentScreen = computed(()=>selected.value as Screen)
provide(screensContextKey,{screens,folders,selected,pending,busy,error,notice,execute,loadScreens:load,loadFolders,flow:stageFlow})
</script>
<template>
 <div v-if="mode==='editor' && (error || catalogIncomplete || importBusy)" class="editor-feedback">
  <div v-if="error && !newDrawing" class="alert error" role="alert">{{error}} <router-link v-if="editorAddressUnresolved" to="/screens">返回画面管理</router-link><button v-else type="button" class="text-button" @click="error=''">关闭</button></div>
  <div v-if="catalogIncomplete" class="alert warning" role="status">项目目录加载不全。 <button type="button" class="text-button" @click="loadEditorCatalog">重试</button></div>
  <div v-if="importBusy" class="alert warning" role="status">正在导入：{{importPhaseLabel}}… <button type="button" class="outline" :disabled="screenImport.cancelling.value" @click="cancelScreenImport">停止等待</button><small>会尝试取消任务，不会撤销已生成的草稿。</small></div>
 </div>
 <template v-if="mode!=='editor'">
 <div v-if="error && !newDrawing" class="alert error" role="alert">{{error}}</div>
 <div v-if="notice" class="alert" role="status">{{notice}}</div>
 <div v-if="importBusy" class="alert warning" role="status">正在导入：{{importPhaseLabel}}… <button type="button" class="outline" :disabled="screenImport.cancelling.value" @click="cancelScreenImport">停止等待</button><small>会尝试取消任务，不会撤销已生成的草稿。</small></div>
 </template>
 <ScreensEditorToolbar v-if="mode==='editor'" v-model:auto-save="autoSave" :active-draft-dirty="draftDirty||editorPending" :json-open="jsonOpen" @toggle-json="jsonOpen=!jsonOpen" :draft-available="!!editorSelection&&draftAvailable" :open-docs="openDocs" :active-doc-id="activeDocId" :selected="editorSelection" :busy="busy" :version-stale="versionStale" :has-unsaved-changes="hasUnsavedChanges" @switch-doc="switchDoc" @close-doc="closeDoc" @show-draft="openDraftPreview" @show-published="openPublishedPreview" @save="save" @publish="publish" @check-publish="openPublishCheck" @unpublish="unpublish" @open-advanced="advancedOpen = true" @open-versions="versionDrawerOpen = true" @import="openImportPicker">
 </ScreensEditorToolbar>
 <div v-if="showVersions && !props.screenId && !versionSelection" class="page-head"><div><h1>版本与发布</h1><p class="sub">选择画面查看版本历史、回滚、发布与只读令牌。</p></div></div>
 <EditorPreviewDialog v-if="selected && previewMode && !editorAddressUnresolved && (mode!=='versions'||!!versionSelection)" :mode="previewMode" :title="selected.name" :id="selected.id" :slug="selected.slug" :draft-version="selected.draftVersionId" :published-version="selected.publishedVersionId" :draft="draftAvailable ? draftPreview : null" :published="publishedPreview" :busy="busy" :error="error" :dirty="draftDirty" @draft="openDraftPreview" @published="openPublishedPreview" @close="closePreview" />
 <EditorVersionDrawer v-if="mode==='editor' && editorSelection && versionDrawerOpen" :key="editorSelection.id" :screen="editorSelection" :busy="busy" :stale="versionStale" :unsaved="draftDirty||editorPending||jsonDirty" @dismiss="versionDrawerOpen=false" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy" />
 <DrawingImportDialog v-if="importChoice&&!editorAddressUnresolved" :files="importChoice.files" :folders="folders" :folder-id="importChoice.folderId" :editor="mode==='editor'" :busy="busy" :opener="importChoice.opener" @cancel="!busy&&(importChoice=null)" @submit="submitDrawingImport"/>
 <PublishCheckDialog v-if="checkedDraft&&!editorAddressUnresolved" :result="checkedDraft" @dismiss="checkedDraft=null" @locate="locatePublishFinding" />
 <ScreensImportPanel v-if="showImport" :batch-id="props.batchId" :batch-loading="batchLoading" :batch-error="batchError"
  :pending-loading="pendingLoading" :pending-error="pendingError" :version-source="props.versionSource"
  @open-batch="openImportBatch" @retry-batches="loadPending().catch(()=>{})" />
 <ScreensListPanel v-if="showManage" ref="screenManager" :server-paging="mode==='manage'" @open="openEditor" @create-from-files="openBatchPicker" @new-drawing="openNewDrawing" />
 <ScreensVersionsPanel v-if="showVersions" :selected="versionSelection" :addressed="!!props.screenId" :reading="versionScopeReading" :load-error="error" @retry="retryVersionScope" :version-stale="versionStale" :has-unsaved-changes="hasUnsavedChanges" @publish="publishFromVersions" @unpublish="unpublishFromVersions" @show-published="openPublishedPreview" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy" />
 <ScreensCreateDialog v-if="newDrawing" :folders="folders" :folder-id="newDrawing.folderId" :initial-name="newDrawing.initialName" :busy="busy" :error="error" @dismiss="newDrawing=null" @create="createDrawing"/>
 <ScreensEditorPanel :notice="mode==='editor' ? notice : ''" v-if="editorSelection && showEditor" ref="editorPanel" :text="(jsonOpen||jsonDirty) ? draftApi.displayText.value : ''" @update:text="text=$event" v-model:json-dirty="jsonDirty" :show-json="jsonOpen" @toggle-json="jsonOpen=!jsonOpen" :selected="currentScreen" :show-all="showAll" :draft-preview="draftPreview" :published-preview="publishedPreview" :pending-inputs="[...pendingInputs]" :editor-pending="editorPending" :busy="busy" :version-stale="versionStale" :has-unsaved-changes="hasUnsavedChanges" :active-draft-dirty="draftDirty" :screen-options="screenOptions" :folders="folders" :active-doc-id="activeDocId" @change="editorChange" @selection-change="onEditorSelection" @open-advanced="onOpenAdvanced" @open-screen="openDocById" @import-file="importDroppedDrawing" @binding-saved="onManualSaved" @binding-uncertain="onManualUncertain" @binding-busy="onManualBusy" @mark-input="markEditorInput" @render-draft="renderDraft" @save="save" @publish="publish" @unpublish="unpublish" @show-published="showPublished" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy"  >
  <template #file-menu>
   <button type="button" :disabled="busy" @click="openNewDrawingFromEditor">新建图纸</button>
   <button v-if="showAll" type="button" :disabled="busy||versionStale" @click="openImportPicker">导入</button>
  </template>
  <template #file-tools>
   <button class="graph-action" type="button" title="重新加载草稿" aria-label="重新加载草稿" :disabled="busy||hasUnsavedChanges||editorPending" @click="editorSelection&&choose(editorSelection.id)">
    <svg viewBox="0 0 18 18"><path d="M9 2a7 7 0 1 0 7 7M6 5l3-3-3-2"/></svg>
   </button>
  </template>
  <template #access-tools>
   <button class="graph-action" type="button" aria-label="打开版本与发布" title="打开版本与发布（含免登录访问）" :disabled="busy" @click="editorSelection&&router.push('/screens/'+editorSelection.id+'/versions')">
    <svg viewBox="0 0 18 18"><path d="M2 8l11-5v12L2 11zM5 12l1 4h2l-1-4M15 7v4"/></svg>
   </button>
  </template>
 </ScreensEditorPanel>
 <ScreensAdvancedPanel v-if="editorSelection&&showEditor&&advancedOpen" :selected="currentScreen" :draft-preview="draftPreview" :screens="screens" :busy="busy" :version-stale="versionStale" :json-dirty="jsonDirty" :editor-pending="editorPending" :preset-object-id="presetBindingObjectId" @change="editorChange" @close="advancedOpen=false"/>
 <input ref='batchInput' type="file" :accept="drawingImportAccept" multiple style="display:none" @change="onBatchFilesPicked">
</template>


<style scoped>
.editor-feedback{position:fixed;top:64px;left:50%;transform:translateX(-50%);z-index:100;max-width:90vw;max-height:40vh;overflow:auto}
</style>

<style scoped>
.graph-action{display:grid;place-items:center;width:28px;height:28px;padding:0;border:0;background:none;color:var(--c-text)}
.graph-action svg{width:18px;height:18px;fill:none;stroke:currentColor;stroke-width:1.08;stroke-linejoin:round}
.graph-action:hover:enabled{background:var(--c-panel-2)}
</style>
