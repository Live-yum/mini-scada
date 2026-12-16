<script setup lang="ts">
// Screen manager split view: folder tree, search, create form and screen cards.
// It renders from the provided context and re-emits the two page-level intents
// (open a screen, clear the selected screen after deletion).
import { computed, inject, nextTick, reactive, ref, watch } from 'vue'
import { ElConfigProvider } from 'element-plus/es/components/config-provider/index'
import { Plus, RefreshRight, Search, Delete, MoreFilled, Files, InfoFilled, Monitor, ArrowDown } from '@element-plus/icons-vue'
import { ElPagination } from 'element-plus/es/components/pagination/index'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import 'element-plus/es/components/pagination/style/css'
import { request } from '../../shared/api/client'
import { visibleFolderTree } from '../../features/screens/screenTree'
import {
  filterScreens, folderCreateBody, folderDropAllowed, folderLabel as folderLabelOf, folderPatchBody,
  screenDuplicateBody, screenPatchBody, thumbURL as thumbURLOf,
} from '../../features/screens/screensList'
import { screensContextKey } from '../../features/screens/screensContext'
import { useScreenManagerPage } from '../../features/screens/useScreenManagerPage'
import {
  SCREENS_VIEW_MODES, loadScreensViewMode, normalizeScreensViewMode, persistScreensViewMode,
  screenModeLabel, screenStatusLabels, screenUpdatedText,
} from '../../features/screens/screensViewMode'
import { formatInZone } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import ScreensShareDialog from './ScreensShareDialog.vue'
import type { Folder, Screen } from '../../features/screens/types'

const props = defineProps<{serverPaging?: boolean}>()
const host = inject(screensContextKey)!
const screens = host.screens
const folders = host.folders
const selected = host.selected
const busy = host.busy
const error = host.error
const notice = host.notice
const execute = host.execute
const loadLegacy = host.loadScreens
const loadFolders = host.loadFolders
const emit = defineEmits<{ open: [screen: Screen]; 'create-from-files': [folderId:string]; 'new-drawing':[folderId:string] }>()

const sharing=ref<Screen|null>(null)
const cardAccessIcon='M20.5 13a2.5 2.5 0 0 1 2.5 2.5v.5a1 1 0 0 1 1 1v4a1 1 0 0 1-1 1h-5a1 1 0 0 1-1-1v-4a1 1 0 0 1 1-1v-.5a2.5 2.5 0 0 1 2.5-2.5m0 1a1.5 1.5 0 0 0-1.5 1.5v.5h3v-.5a1.5 1.5 0 0 0-1.5-1.5M20 4H2v12h13v2h-2v2h2v2H7v-2h2v-2H2a2 2 0 0 1-2-2V4c0-1.11.89-2 2-2h18a2 2 0 0 1 2 2v7.53c-.59-.34-1.27-.53-2-.53z'
const cardViewIcon = 'M2 3h20v15h-9v2h5v2H6v-2h5v-2H2zm2 2v11h16V5zm5 2 7 3.5L9 14z'
const cardEditIcon = 'M3 2h12l5 5v3h-2V8h-5V4H5v16h5v2H3zm9 16 8-8 3 3-8 8-4 1z'

const workspace=ref<HTMLElement|null>(null)
const editorTrigger=ref<HTMLButtonElement|null>(null)
const directoryTrigger=ref<HTMLButtonElement|null>(null)
const foldersDialog = ref<HTMLDialogElement | null>(null)
const folderNameInput=ref<HTMLInputElement|null>(null)
let directoryReturn:HTMLElement|null=null
function focusAvailable(element:HTMLElement|null|undefined){
  if(!element?.isConnected||!element.getClientRects().length||element.matches(':disabled')||element.closest('[inert]'))return false
  element.focus({preventScroll:true})
  return document.activeElement===element
}
const directoryOpen = ref(true)
async function refreshDirectory() {
  await execute(async () => {
    await loadFolders()
    if (folderFilter.value && !folders.value.some(folder => folder.id === folderFilter.value)) folderFilter.value = ''
  })
}
function openFoldersDialog(event?:MouseEvent) {
  if(busy.value)return
  directoryReturn=(event?.currentTarget as HTMLElement|null)??directoryTrigger.value
  newFolderParent.value = folderFilter.value
  error.value = '';notice.value=''
  foldersDialog.value?.showModal()
}
function closeFoldersDialog() { if(!busy.value)foldersDialog.value?.close() }
async function afterDirectoryClose(){
  if(foldersDialog.value?.open)return
  const opener=directoryReturn
  directoryReturn=null
  await nextTick()
  if(!focusAvailable(opener))focusAvailable(directoryTrigger.value)
}
function openCreateDialog() { if(!busy.value)emit('new-drawing',folderFilter.value) }
// 卡片/表格只是列表展示偏好：localStorage 持久化，不改变搜索、目录筛选与空态语义。
const viewMode = ref(loadScreensViewMode())
function setViewMode(mode: 'cards' | 'table') { viewMode.value = persistScreensViewMode(normalizeScreensViewMode(mode)) }
function formatScreenUpdated(s: Screen) { return screenUpdatedText(s, ms => formatInZone(ms, configuredTimeZone.value)) }
// A failed request applies to one thumbnail URL, not the screen forever.
// Draft/version changes produce a new URL and should be allowed to load.
const thumbFailed=reactive(new Map<string,string>())
function thumbURL(s: Screen) { return thumbURLOf(s) }
function markThumbFailed(id:string,url:string){thumbFailed.set(id,url)}
function retryThumbnail(id:string){thumbFailed.delete(id)}
const folderSearch=ref(''), screenSearch=ref(''), newFolderName=ref(''), newFolderParent=ref('')
const folderFilter=ref(''), dragging=ref<{type:'screen'|'folder';id:string}|null>(null)
const expandedFolders=ref(new Set<string>())
const folderTree=computed(()=>visibleFolderTree(folders.value,folderSearch.value,expandedFolders.value) as unknown as Array<Folder&{depth:number;hasChildren:boolean;expanded:boolean}>)
function toggleFolder(id:string){const next=new Set(expandedFolders.value);if(next.has(id))next.delete(id);else next.add(id);expandedFolders.value=next}
const publication=ref('')
const editorDialog=ref<HTMLDialogElement|null>(null)
const editorChoice=ref('')
const choosingEditor=ref(false)
const localFilteredScreens=computed(()=>{
  if(props.serverPaging)return []
  const matches=filterScreens(screens.value,folders.value,screenSearch.value,folderFilter.value)
  if(!publication.value)return matches
  return matches.filter(screen=>!!screen.publishedVersionId===(publication.value==='published'))
})
async function chooseEditor(){
  if(busy.value||choosingEditor.value)return
  choosingEditor.value=true
  editorChoice.value=visibleScreens.value[0]?.id??''
  await nextTick()
  editorDialog.value?.showModal()
}
function positionOptions(event:MouseEvent){
 const button=event.currentTarget as HTMLButtonElement
 const menu=button.popoverTargetElement as HTMLElement|null
 if(!menu)return
 const rect=button.getBoundingClientRect()
 menu.style.left=Math.max(8,Math.min(window.innerWidth-144,rect.right-136))+'px'
 menu.style.top=(rect.bottom+164<window.innerHeight ? rect.bottom+5 : Math.max(8,rect.top-164))+'px'
}
function dismissOptions(event:MouseEvent){
 if((event.target as Element).closest('button'))(event.currentTarget as HTMLElement).hidePopover()
}
function closeMenu(event:Event){
  const menu=event.currentTarget as HTMLDetailsElement
  menu.open=false
  menu.querySelector('summary')?.focus()
}
function leaveMenu(event:FocusEvent){
  const menu=event.currentTarget as HTMLDetailsElement
  if(!menu.contains(event.relatedTarget as Node|null))menu.open=false
}
function editChoice(){
  if(busy.value||listPending.value||listError.value||!editorDialog.value?.open)return
  const screen=editorChoices.value.find(item=>item.id===editorChoice.value)
  if(!screen)return
  editorDialog.value?.close()
  openEditor(screen)
}
function manageFolder(id:string,event:MouseEvent){
  if(busy.value)return
  folderFilter.value=id
  openFoldersDialog(event)
}
const page=ref(1),pageSize=ref(10)
watch([screenSearch,folderFilter,pageSize,publication],()=>{page.value=1},{flush:'sync'})
const {rows:serverRows,total:serverTotal,pending:listPending,error:listError,refresh:refreshPage}=useScreenManagerPage({
  active:()=>!!props.serverPaging,search:screenSearch,folderId:folderFilter,publication,page,pageSize,
})
const total=computed(()=>props.serverPaging?serverTotal.value:localFilteredScreens.value.length)
const pageCount=computed(()=>Math.max(1,Math.ceil(total.value/pageSize.value)))
const visibleScreens=computed(()=>props.serverPaging?serverRows.value:localFilteredScreens.value.slice((Math.min(page.value,pageCount.value)-1)*pageSize.value,Math.min(page.value,pageCount.value)*pageSize.value))
const editorChoices=computed(()=>props.serverPaging?visibleScreens.value:localFilteredScreens.value)
const hasFilters=computed(()=>!!(screenSearch.value.trim()||folderFilter.value||publication.value))
watch(pageCount,count=>{if(!props.serverPaging&&page.value>count)page.value=count},{flush:'sync'})
watch(editorChoices,rows=>{
  if(choosingEditor.value&&!rows.some(row=>row.id===editorChoice.value))editorChoice.value=rows[0]?.id??''
})
function load(){return props.serverPaging?refreshPage():loadLegacy()}
defineExpose({refreshPage:load})
const folderLabel=(id?:string)=>folderLabelOf(folders.value,id)
async function createFolder(){const name=newFolderName.value.trim();if(!name||busy.value)return;await execute(async()=>{await request('/screens/folders','POST',folderCreateBody(name,newFolderParent.value));newFolderName.value='';await loadFolders();notice.value='文件夹已创建'})}
async function renameFolder(f:Folder){const next=prompt('文件夹新名称',f.name);if(next===null)return;const trimmed=next.trim();if(!trimmed||trimmed===f.name)return;await execute(async()=>{await request(`/screens/folders/${f.id}`,'PATCH',folderPatchBody(f.version,{name:trimmed}));await loadFolders();await load();notice.value='文件夹已重命名'})}
function moveFolder(f:Folder,event:MouseEvent){openMoveDialog({kind:'folder',item:f},f.parentId||'',event)}
async function deleteFolder(f:Folder){if(!confirm(`删除文件夹「${f.name}」？仅空文件夹可删除。`))return;await execute(async()=>{await request(`/screens/folders/${f.id}`,'DELETE',{expectedVersion:f.version});await loadFolders();if(folderFilter.value===f.id)folderFilter.value='';notice.value='文件夹已删除'})}
async function renameScreen(s:Screen){const next=prompt('新画面名称',s.name);if(next===null)return;const trimmed=next.trim();if(!trimmed||trimmed===s.name)return;await execute(async()=>{await request(`/screens/${s.id}`,'PATCH',screenPatchBody(s.version,{name:trimmed}));await load();notice.value='画面已重命名'})}
function startDrag(type:'screen'|'folder',id:string){dragging.value={type,id}}
function allowDrop(event:DragEvent){event.preventDefault()}
async function dropOnFolder(targetId:string){const drag=dragging.value;dragging.value=null;if(!drag)return
 if(drag.type==='folder'){
  const folder=folders.value.find(f=>f.id===drag.id);if(!folder)return
  if(!folderDropAllowed(folders.value,drag.id,targetId)){error.value='不能把文件夹移动到自身或子目录';return}
  await execute(async()=>{await request(`/screens/folders/${folder.id}`,'PATCH',folderPatchBody(folder.version,{parentId:targetId}));await loadFolders();notice.value='文件夹已移动'})
  return
 }
 const screen=(props.serverPaging?visibleScreens.value:screens.value).find(s=>s.id===drag.id);if(!screen)return
 await execute(async()=>{await request(`/screens/${screen.id}`,'PATCH',screenPatchBody(screen.version,{folderId:targetId}));await Promise.all([load(),loadFolders()]);notice.value='画面已移动'})
}
function moveScreen(s:Screen,event:MouseEvent){openMoveDialog({kind:'screen',item:s},s.folderId||'',event)}
type MoveTarget = { kind: 'screen'; item: Screen } | { kind: 'folder'; item: Folder }
const moveDialog = ref<HTMLDialogElement | null>(null)
const moveTarget = ref<MoveTarget | null>(null)
const moveDestination = ref('')
const moveError=ref(''), moveLocked=ref(false)
let moveReturn:HTMLElement|null=null
const moveAllowed=computed(()=>!!moveTarget.value&&(!moveDestination.value||moveDestinations.value.some(folder=>folder.id===moveDestination.value)))
const moveDestinations = computed(() => {
  const target = moveTarget.value
  return target?.kind === 'folder'
    ? folders.value.filter(folder => folderDropAllowed(folders.value, target.item.id, folder.id))
    : folders.value
})
function openMoveDialog(target:MoveTarget,currentFolder:string,event:MouseEvent) {
  if(busy.value||moveDialog.value?.open)return
  const opener=event.currentTarget as HTMLElement
  const popover=opener.closest('[popover]')
  const cardMenu=opener.closest('details')
  // The menu itself closes when selecting Move. Restore the visible trigger,
  // or the original row button inside a directory dialog that stays open.
  const popoverButton=popover&&Array.from(workspace.value?.querySelectorAll<HTMLButtonElement>('button[popovertarget]')??[])
    .find(button=>button.popoverTargetElement===popover)
  moveReturn=popoverButton||cardMenu?.querySelector('summary')||opener
  moveTarget.value=target
  moveDestination.value=currentFolder
  moveError.value='';moveLocked.value=false;error.value=''
  moveDialog.value?.showModal()
}
function closeMoveDialog(){if(!busy.value)moveDialog.value?.close()}
async function afterMoveClose(){
  if(moveDialog.value?.open)return
  const opener=moveReturn
  moveReturn=null;moveTarget.value=null
  await nextTick()
  if(focusAvailable(opener))return
  focusAvailable(foldersDialog.value?.open?folderNameInput.value:editorTrigger.value)
}
async function confirmMove(){
  const target=moveTarget.value
  if(!target||busy.value||moveLocked.value||!moveAllowed.value||!moveDialog.value?.open)return
  const destination=moveDestination.value
  let written=false
  moveError.value=''
  await execute(async()=>{
    try {
      if(target.kind==='folder'){
        if(!folderDropAllowed(folders.value,target.item.id,destination))throw Error('不能把文件夹移动到自身或子目录')
        await request(`/screens/folders/${target.item.id}`,'PATCH',folderPatchBody(target.item.version,{parentId:destination}))
        written=true
        await loadFolders()
      }else{
        await request(`/screens/${target.item.id}`,'PATCH',screenPatchBody(target.item.version,{folderId:destination}))
        written=true
      }
      await load()
      notice.value=target.kind==='folder'?'文件夹已移动':'画面已移动'
      moveDialog.value?.close()
    }catch(e){
      const status=(e as {status?:number}|null)?.status
      if(written||status===409){
        moveLocked.value=true
        moveError.value=written?'移动已提交，但列表未能刷新。请关闭后核对。':'目录或图纸已变化。请关闭、刷新列表后重新选择，再尝试移动。'
      }else{
        moveLocked.value=typeof status!=='number'||status>=500
        const message=e instanceof Error?e.message:'移动请求失败'
        moveError.value=moveLocked.value?message+'。请关闭后刷新核对，避免重复提交。':message
      }
    }
  })
}
async function duplicateScreen(s:Screen){const nextName=prompt('副本名称',s.name+' 副本');if(nextName===null)return;const nextSlug=prompt('副本访问标识（小写字母、数字、短横线）',s.slug+'-copy');if(nextSlug===null)return;await execute(async()=>{await request(`/screens/${s.id}/duplicate`,'POST',screenDuplicateBody(nextName,nextSlug));await load();notice.value='副本已创建为未发布画面'})}
async function deleteScreen(s:Screen){if(!confirm(`删除画面「${s.name}」？仅未发布且未被其他画面跳转引用的画面可删除。`))return;await execute(async()=>{await request(`/screens/${s.id}`,'DELETE',{expectedVersion:s.version});if(selected.value?.id===s.id)selected.value=null;await load();notice.value='画面已删除'})}
function openEditor(s: Screen) { emit('open', s) }
function closePickerAnd(act:()=>void){
  if(busy.value)return
  editorDialog.value?.close()
  focusAvailable(editorTrigger.value)
  // Do not await before opening the OS file chooser: it needs the click/Enter
  // user activation, and its modal return target has just been restored.
  act()
}
function createFromFiles() { if(!busy.value)emit('create-from-files',folderFilter.value) }

</script>
<template>
  <h1 class="visually-hidden">画面管理</h1>
 <div ref="workspace" class="split screen-workspace">
  <aside v-show="directoryOpen" class="pane-tree" aria-label="画面目录" id="screen-directory">
    <div class="pane-head"><strong>画面目录</strong><span>
      <button type="button" class="iot-icon" :disabled="busy" title="刷新目录" aria-label="刷新目录" @click="refreshDirectory"><RefreshRight/></button>
      <button ref="directoryTrigger" type="button" class="iot-icon" :disabled="busy" title="目录管理" aria-label="目录管理" @click="openFoldersDialog"><Plus/></button>
    </span></div>
    <div class="screen-folder-search iot-search"><Search aria-hidden="true"/><input v-model="folderSearch" maxlength="120" type="search" aria-label="搜索画面目录" placeholder="搜索"></div>
    <div class="pane-body folder-tree">
      <button type="button" class="tree-row tree-root" :class="{active:!folderFilter}" :aria-pressed="!folderFilter" @click="folderFilter=''" @dragover="allowDrop" @drop.prevent="dropOnFolder('')">全部画面</button>
      <div v-for="row in folderTree" :key="row.id" class="tree-row" :class="{active:folderFilter===row.id}" :style="{paddingLeft:(10+row.depth*16)+'px'}" draggable="true" @dragstart="startDrag('folder',row.id)" @dragend="dragging=null" @dragover="allowDrop" @drop.prevent="dropOnFolder(row.id)">
        <button v-if="row.hasChildren" type="button" class="folder-expander" :aria-label="(row.expanded?'收起':'展开')+row.name" :aria-expanded="row.expanded" :disabled="!!folderSearch.trim()" @click.stop="toggleFolder(row.id)"><svg viewBox="0 0 16 16" aria-hidden="true" :class="{expanded:row.expanded}"><path d="M6 3.5 10.5 8 6 12.5z"/></svg></button><span v-else class="folder-expander-spacer" aria-hidden="true"></span>
        <button type="button" class="text-button folder-select" :aria-pressed="folderFilter===row.id" :title="row.name" @click="folderFilter=row.id"><span>{{row.name}}</span></button>
        <span class="folder-info" :title="folderLabel(row.id)"><InfoFilled/></span>
        <button type="button" class="folder-options" :aria-label="'管理目录 '+row.name" title="管理目录" @click="manageFolder(row.id,$event)"><MoreFilled/></button>
      </div>
    </div>
  </aside>
  <button class="iot-fold" type="button" :aria-expanded="directoryOpen" aria-controls="screen-directory" :aria-label="directoryOpen ? '收起画面目录' : '展开画面目录'" @click="directoryOpen = !directoryOpen"></button>
  <div class="pane-main">
    <section class="panel">
      <div class="panel-head">
        <div class="visually-hidden"><h2>{{folderFilter?folderLabel(folderFilter):'全部画面'}}</h2><span>{{total}} 个</span></div>
        <div class="panel-tools">
          <div class="view-toggle" role="group" aria-label="画面视图">
            <button v-for="option in SCREENS_VIEW_MODES" :key="option.value" type="button" class="text-button" :class="{active:viewMode===option.value}" :aria-pressed="viewMode===option.value" :title="option.value==='cards'?'卡片视图':'表格视图'" @click="setViewMode(option.value)">{{option.label}}</button>
          </div>
          <div class="publication-filter">
            <label><span>发布状态</span><select v-model="publication" aria-label="发布状态">
              <option value="">全部</option><option value="published">已发布</option><option value="draft">未发布</option>
            </select><ArrowDown/></label>
            <button class="iot-icon" type="button" title="重置发布状态" aria-label="重置发布状态" @click="publication=''"><RefreshRight/></button>
          </div>
          <div class="screen-name-search iot-search"><Search aria-hidden="true"/><input v-model="screenSearch" maxlength="120" type="search" aria-label="搜索画面名称或标识" placeholder="搜索图纸名称"></div>
          <button type="button" class="iot-icon refresh-screens" :disabled="busy" title="刷新画面" aria-label="刷新画面" @click="execute(load)"><RefreshRight/></button>
          <button ref="editorTrigger" type="button" class="outline open-editor" :disabled="busy" @click="chooseEditor">打开编辑器</button>
          <button class="primary" :disabled="busy" @click="openCreateDialog">新建图纸</button>
        </div>
      </div>
      <!-- A focused native search field otherwise consumes Escape to clear the
           query instead of dismissing this read-only picker. -->
      <dialog ref="editorDialog" @keydown.esc.stop.prevent="editorDialog?.close()" @close="choosingEditor=false" class="screen-create-dialog" aria-labelledby="open-editor-title">
        <form v-if="choosingEditor" @submit.prevent="editChoice">
          <header><h2 id="open-editor-title">打开编辑器</h2><button type="button" class="text-button" aria-label="关闭" @click="editorDialog?.close()">×</button></header>
          <label v-if="serverPaging">搜索图纸<input v-model="screenSearch" type="search" maxlength="120" autofocus></label>
          <p v-if="listPending" role="status">正在读取画面…</p>
          <p v-else-if="listError" class="alert error" role="alert">{{listError}} <button type="button" class="text-button" @click="load()">重试</button></p>
          <label v-else-if="editorChoices.length">选择图纸<select v-model="editorChoice" :autofocus="!serverPaging" :disabled="busy"><option v-for="item in editorChoices" :key="item.id" :value="item.id">{{item.name}}</option></select></label>
          <p v-else>当前筛选下没有图纸。</p>
          <div v-if="serverPaging&&pageCount>1" class="screen-picker-page">
            <button type="button" class="outline" :disabled="page<=1||listPending" @click="page--">上一页</button>
            <span>{{page}} / {{pageCount}}</span>
            <button type="button" class="outline" :disabled="page>=pageCount||listPending" @click="page++">下一页</button>
          </div>
          <footer><button type="button" class="outline create-from-files" title="选择多个 MGP、JSON 或 ZIP 文件" :disabled="busy" @click="closePickerAnd(createFromFiles)">从文件新建</button>
            <button v-if="editorChoices.length" class="primary" :disabled="busy||listPending||!!listError||!editorChoice">打开</button>
            <button v-else-if="!listPending&&!listError" type="button" class="primary" @click="closePickerAnd(openCreateDialog)">新建图纸</button></footer>
        </form>
      </dialog>
      <dialog ref="foldersDialog" class="screen-create-dialog screen-folders-dialog" aria-labelledby="screen-folders-title" :aria-busy="busy" @close="afterDirectoryClose" @cancel="busy && $event.preventDefault()">
        <div class="folder-dialog-body"><header><h2 id="screen-folders-title">目录管理</h2><button type="button" class="text-button" aria-label="关闭" :disabled="busy" @click="closeFoldersDialog">×</button></header>
        <p v-if="error" class="alert error" role="alert">{{error}}</p>
        <p v-else-if="notice" class="alert" role="status">{{notice}}</p>
        <form class="folder-create-form" @submit.prevent="createFolder">
          <label>新文件夹名称<input ref="folderNameInput" v-model.trim="newFolderName" :disabled="busy" required maxlength="120" autofocus></label>
          <label>父文件夹<select v-model="newFolderParent" :disabled="busy"><option value="">根目录</option><option v-for="f in folders" :key="f.id" :value="f.id">{{folderLabel(f.parentId)}}/{{f.name}}</option></select></label>
          <button class="outline" :disabled="busy">新建文件夹</button>
        </form>
        <div v-if="folders.length" class="table-wrap"><table><thead><tr><th>名称</th><th>路径</th><th>操作</th></tr></thead><tbody><tr v-for="f in folders" :key="f.id"><td>{{f.name}}</td><td class="sub">{{folderLabel(f.parentId)}}</td><td><button class="text-button" :disabled="busy" @click="renameFolder(f)">重命名</button> <button class="text-button" :disabled="busy" @click="moveFolder(f,$event)">移动</button> <button class="text-button danger-text" :disabled="busy" @click="deleteFolder(f)">删除</button></td></tr></tbody></table></div>
        <p v-else class="sub">暂无文件夹。</p>
        </div>
      </dialog>
      <dialog ref="moveDialog" class="screen-create-dialog" aria-labelledby="move-dialog-title" :aria-busy="busy" @close="afterMoveClose" @cancel="busy && $event.preventDefault()">
        <form @submit.prevent="confirmMove">
          <header><h2 id="move-dialog-title">移动{{moveTarget?.kind==='folder'?'文件夹':'画面'}}</h2><button type="button" class="text-button" aria-label="关闭" :disabled="busy" @click="closeMoveDialog">×</button></header>
          <p v-if="moveError" class="alert error" role="alert">{{moveError}}</p>
          <strong v-if="moveTarget">{{moveTarget.item.name}}</strong>
          <label>目标目录<select v-model="moveDestination" :disabled="busy||moveLocked" autofocus><option value="">根目录</option><option v-for="f in moveDestinations" :key="f.id" :value="f.id">{{folderLabel(f.parentId)}}/{{f.name}}</option></select></label>
          <footer><button type="button" class="outline" :disabled="busy" @click="closeMoveDialog">取消</button><button class="primary" :disabled="busy||moveLocked||!moveAllowed">{{busy?'正在移动…':'确定移动'}}</button></footer>
        </form>
      </dialog>
      <p v-if="listPending" class="empty-state" role="status">正在读取画面…</p>
      <p v-else-if="listError" class="alert error" role="alert">{{listError}} <button type="button" class="text-button" @click="load()">重试</button></p>
      <div v-else-if="!visibleScreens.length" class="empty-state">
        <span class="empty-icon" aria-hidden="true">▱</span>
        <p>{{hasFilters||screens.length?'没有匹配画面':'暂无画面；新建画面后在编辑器内导入 MGP/HT 即可生成草稿'}}</p>
      </div>
      <div v-else-if="viewMode==='table'" class="table-wrap screens-table">
        <table>
          <thead><tr><th scope="col">名称</th><th scope="col">目录</th><th scope="col">模式</th><th scope="col">草稿/发布状态</th><th scope="col">版本</th><th scope="col">更新时间</th><th scope="col">操作</th></tr></thead>
          <tbody>
            <tr v-for="s in visibleScreens" :key="s.id" draggable="true" @dragstart="startDrag('screen',s.id)" @dragend="dragging=null">
              <td class="screen-name"><strong :title="s.name">{{s.name}}</strong><span :title="s.slug" class="sub mono">{{s.slug}}</span></td>
              <td :title="folderLabel(s.folderId)">{{folderLabel(s.folderId)}}</td>
              <td><span class="tag">{{screenModeLabel(s.mode)}}</span></td>
              <td><span v-for="status in screenStatusLabels(s)" :key="status" :class="status==='已发布'?'tag good':'tag'">{{status}}</span></td>
              <td class="mono">v{{s.version}}</td>
              <td class="sub">{{formatScreenUpdated(s)}}</td>
              <td class="row-actions"><div class="table-commands">
                <button type="button" class="text-button" :disabled="busy" @click="openEditor(s)">编辑草稿</button>
                <router-link class="text-button" :to="'/screens/'+s.id+'/versions'">版本与发布</router-link>
                <button type="button" class="text-button" :disabled="busy" aria-haspopup="dialog" @click="sharing=s">免登录访问</button>
                <a v-if="s.publishedVersionId" class="text-button" :href="'/view/'+encodeURIComponent(s.slug)" target="_blank" rel="noopener">打开运行画面</a>
                <button type="button" class="table-more" :popovertarget="'screen-options-'+s.id" title="更多操作" aria-label="更多" @click="positionOptions"><MoreFilled/></button>
                <div class="screen-options" popover="auto" :id="'screen-options-'+s.id" @click="dismissOptions">
                    <button type="button" class="text-button" :disabled="busy" @click="renameScreen(s)">重命名</button>
                    <button type="button" class="text-button" :disabled="busy" @click="moveScreen(s,$event)">移动</button>
                    <button type="button" class="text-button" :disabled="busy" @click="duplicateScreen(s)">复制</button>
                    <button type="button" class="text-button danger-text" :disabled="busy" @click="deleteScreen(s)">删除</button>
                </div></div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="cards">
        <article v-for="s in visibleScreens" :key="s.id" class="card" draggable="true" @dragstart="startDrag('screen',s.id)" @dragend="dragging=null">
          <div class="card-title" :title="s.slug+' · '+folderLabel(s.folderId)+' · '+screenModeLabel(s.mode)+' · v'+s.version">
            <strong :title="s.name">{{s.name}}</strong>
            <span :class="s.publishedVersionId?'tag good':'tag'">{{s.publishedVersionId?'已发布':'未发布'}}</span>
            <span class="visually-hidden">{{s.slug}} · {{folderLabel(s.folderId)}} · {{screenModeLabel(s.mode)}} · v{{s.version}}</span>
          </div>
          <button type="button" class="card-preview-button" :disabled="busy" :aria-label="'编辑画面：'+s.name" @click="openEditor(s)">
          <img v-if="(s.draftVersionId || s.publishedVersionId) && thumbFailed.get(s.id)!==thumbURL(s)" :key="thumbURL(s)" :src="thumbURL(s)" :alt="s.name+' 预览'" loading="lazy" class="thumb" @error="markThumbFailed(s.id,thumbURL(s))">
          <div v-else class="thumb thumb-empty">暂无预览</div>
          </button>
          <button v-if="thumbFailed.get(s.id)===thumbURL(s)" type="button" class="text-button retry-thumb" :aria-label="'重试'+s.name+'预览'" @click="retryThumbnail(s.id)">重试预览</button>
          <div class="card-actions" @click.stop>
            <button v-if="!s.publishedVersionId" class="text-button card-icon-action" type="button" title="发布后可查看" disabled aria-label="尚未发布"><Monitor/></button>
            <a v-if="s.publishedVersionId" class="text-button card-icon-action" :href="'/view/'+encodeURIComponent(s.slug)" target="_blank" rel="noopener" title="打开运行画面"><svg viewBox="0 0 24 24" aria-hidden="true"><path :d="cardViewIcon"/></svg><span class="visually-hidden">打开运行画面</span></a>
            <button type="button" class="text-button card-icon-action" :disabled="busy" title="编辑草稿" @click="openEditor(s)"><svg viewBox="0 0 24 24" aria-hidden="true"><path :d="cardEditIcon"/></svg><span class="visually-hidden">编辑草稿</span></button>
            <router-link class="text-button card-icon-action" title="版本与发布" :to="'/screens/'+s.id+'/versions'"><Files/><span class="visually-hidden">版本与发布</span></router-link>
            <button type="button" class="text-button card-icon-action" title="免登录访问" aria-label="免登录访问" aria-haspopup="dialog" :disabled="busy" @click="sharing=s"><svg viewBox="0 0 24 24" aria-hidden="true"><path :d="cardAccessIcon"/></svg></button>
            <details class="screen-action-menu" @keydown.esc="closeMenu" @focusout="leaveMenu">
              <summary title="更多操作"><MoreFilled/><span class="visually-hidden">更多</span></summary>
              <div class="screen-action-extra" @click="($event.currentTarget as HTMLElement).closest('details')?.removeAttribute('open')">
                <button type="button" class="text-button" :disabled="busy" @click="renameScreen(s)">重命名</button>
                <button type="button" class="text-button" :disabled="busy" @click="moveScreen(s,$event)">移动</button>
                <button type="button" class="text-button" :disabled="busy" @click="duplicateScreen(s)">复制</button>
              </div>
            </details>
            <button type="button" class="text-button card-icon-action delete-action" aria-label="删除" title="删除" :disabled="busy" @click="deleteScreen(s)"><Delete/></button>
          </div>
        </article>
      </div>
      <nav class="screen-pagination" aria-label="画面分页">
        <ElConfigProvider :locale="zhCn">
          <ElPagination v-model:current-page="page" v-model:page-size="pageSize" :page-sizes="[10,20,50,100]" :total="total" background layout="total, sizes, prev, pager, next, jumper" />
        </ElConfigProvider>
      </nav>
    </section>
  </div>
 </div>
 <ScreensShareDialog v-if="sharing" :screen="sharing" :blocked="busy" show-publish-link @dismiss="sharing=null" />
</template>
<style scoped>
.screen-picker-page{display:flex;align-items:center;justify-content:flex-end;gap:8px;font-variant-numeric:tabular-nums}
.screen-workspace{gap:0;margin:6px 4px 0;flex:1 0 auto;min-height:calc(100dvh - var(--topbar-h) - var(--crumb-h) - 32px)}
.screen-workspace>.pane-tree{width:204px;position:sticky;top:0;min-height:min(350px,45vh);max-height:calc(100dvh - var(--topbar-h) - var(--crumb-h) - 32px);border:0;border-radius:0}
@media(min-width:1600px){.screen-workspace>.pane-tree{width:clamp(204px,11.77vw,280px)}}
.screen-workspace .pane-head{height:40px;padding:0 7px 0 12px;color:var(--c-muted)}
.screen-workspace .iot-search input{height:32px;font-size:14px}
.folder-tree{flex:1;padding:0}
.folder-select{display:flex;align-items:center;gap:6px;min-width:0;width:100%;text-align:left}
.folder-select span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}

.folder-dialog-body{display:grid;gap:9px;padding:14px 16px;max-height:min(78vh,620px);overflow:auto}
.screen-create-dialog.screen-folders-dialog{width:min(620px,calc(100% - 2rem))}
.screen-create-dialog .folder-create-form{grid-template-columns:minmax(0,1fr) minmax(0,1fr) auto;align-items:end;padding:0;margin-bottom:4px}
.screen-action-menu{display:inline-block;vertical-align:middle}
.screen-action-menu>summary{margin:0;padding:1px 4px;font-size:inherit}
.screen-action-extra{display:flex;align-items:center;gap:2px;flex-wrap:wrap;padding:3px 0}
.screen-workspace .card-actions{align-content:center;align-items:center;min-height:36px}
.screen-workspace .card{cursor:default}

.screen-workspace>.pane-main>.panel{display:flex;flex-direction:column;min-height:100%;padding:16px;border:0;border-radius:0}
.screen-workspace>.pane-main>.panel>.panel-head{margin-bottom:16px}
.screen-workspace .panel-tools{width:100%;margin:0;gap:10px}
.screen-workspace .panel-tools :is(.outline,.primary){height:32px;padding:0 15px}
.refresh-screens{background:var(--c-panel-2);width:30px;height:32px}
.screen-workspace .card{border-radius:0;box-shadow:0 2px 4px #0002}
.screen-workspace .card-actions{justify-content:space-around}
.screen-workspace .open-editor{margin-left:auto}
.screen-workspace .panel-tools .primary,.screen-new-dialog .primary{background:var(--c-accent);border-color:var(--c-accent)}
.screen-workspace .panel-tools .primary:hover:not(:disabled),.screen-new-dialog .primary:hover:not(:disabled){background:var(--c-primary-hover);border-color:var(--c-primary-hover)}
.screen-folder-search{margin:10px}
.screen-name-search{width:200px;max-width:100%}
.screen-workspace .cards{grid-template-columns:repeat(auto-fill,min(242px,100%));gap:8px}
.card-title{display:flex;align-items:center;gap:6px;min-width:0;padding:6px 9px 4px;line-height:20px}
.card-title strong{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:14px}
.card-preview-button{display:block;border:0;background:none;padding:0;width:100%}
.card-preview-button .thumb{display:block;width:100%;height:auto;aspect-ratio:16/9;background:var(--c-panel-2);object-fit:contain}
.card-preview-button .thumb-empty{display:grid;place-items:center;color:var(--c-muted)}
.card-preview-button:focus-visible{outline-offset:-2px}
.screen-workspace .card-actions{padding:4px 7px}
.screen-pagination{display:flex;align-items:center;min-width:0;margin-top:auto;padding:14px 0 0;overflow-x:auto}
.screen-pagination :deep(.el-pagination){flex:none;margin-left:auto}
.screen-pagination :deep(.el-select__input){display:none}
.card-icon-action{display:inline-flex;align-items:center;justify-content:center;min-width:28px;min-height:26px;color:var(--c-text-2)}
.card-icon-action svg{width:18px;height:18px;fill:currentColor}
.screen-create-dialog{width:min(420px,calc(100% - 2rem));color:var(--c-text);padding:0;border:1px solid var(--c-line);border-radius:var(--radius);box-shadow:var(--shadow)}
.screen-create-dialog::backdrop{background:var(--ui-backdrop)}
.screen-create-dialog form{display:grid;gap:10px;padding:14px 16px}
.screen-create-dialog header,.screen-create-dialog footer{display:flex;align-items:center;justify-content:space-between;gap:8px}
.screen-create-dialog h2{margin:0}.screen-create-dialog footer{justify-content:flex-end}
@media(max-width:900px){.screen-workspace{gap:8px;margin:0;min-height:0}.screen-workspace>.pane-tree{display:flex!important;width:100%;position:static;min-height:132px;max-height:210px}}
@media(max-width:540px){.screen-workspace .open-editor{margin-left:0}}
@media(max-width:540px){.screen-create-dialog .folder-create-form{grid-template-columns:1fr}}

.tree{border:1px solid var(--border,var(--c-line));border-radius:6px;padding:6px;max-height:320px;overflow:auto;background:var(--c-panel-2)}
.tree-row{display:flex;padding:6px 12px;border-radius:0;cursor:pointer;font-size:14px}
.folder-expander,.folder-expander-spacer{width:16px;height:20px;flex:none}
.folder-expander{padding:2px;border:0;background:transparent;color:var(--c-muted);cursor:pointer}
.folder-expander:disabled{cursor:default}.folder-expander svg{width:12px;height:12px;fill:currentColor;transition:transform .15s}.folder-expander svg.expanded{transform:rotate(90deg)}
.tree-row:hover,.tree-row.active{background:var(--c-primary-soft)}
.tree-row .text-button{padding:0}
.tree-root{font-weight:600;border-bottom:1px dashed var(--c-line);margin-bottom:4px;width:100%;text-align:left;background:none;border-left:0;border-right:0;border-top:0}
.view-toggle{display:inline-flex;flex:none;border:1px solid var(--c-line);border-radius:var(--radius);overflow:hidden}
.view-toggle button{border:0;border-radius:0;padding:0 15px;height:30px;background:transparent;color:var(--c-text-2)}
.view-toggle button + button{border-left:1px solid var(--c-line)}
.view-toggle button:hover{background:var(--c-primary-soft);color:var(--c-primary-active)}
.view-toggle button.active{background:var(--c-accent);color:var(--ui-on-accent)}
@media(min-width:900px){
 .screens-table :is(td,th):last-child{position:sticky;right:0;background:var(--c-panel,var(--c-panel));box-shadow:-3px 0 6px #0001}
 .screens-table th:last-child{z-index:2}
}
.screens-table table{min-width:900px}
.screens-table td,.screens-table th{white-space:nowrap}
.screens-table .screen-name{min-width:150px;max-width:260px}
.screens-table .row-actions{white-space:nowrap;width:1%}
.table-commands{display:flex;gap:4px;align-items:center}
.table-commands .text-button,.table-more{display:inline-flex;align-items:center;justify-content:center;height:30px;padding:0 8px;border:0;border-radius:5px;color:var(--c-primary);text-decoration:none;background:transparent}
.table-more svg{width:17px;height:17px}
.table-commands .text-button:hover,.table-more:hover{background:var(--c-primary-soft)}
.screen-options{position:fixed;inset:auto;margin:0;padding:5px;width:136px;border:1px solid var(--c-line);border-radius:8px;background:var(--c-panel);box-shadow:0 8px 28px var(--ui-ring)}
.screen-options:popover-open{display:grid}
.screen-options .text-button{justify-content:start;height:35px;color:var(--c-text)}
.screen-options .danger-text{color:var(--c-bad);border-top:1px solid var(--c-line)}
.screens-table .screen-name :is(strong,.sub){display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.screens-table td:nth-child(2){max-width:150px;text-overflow:ellipsis;overflow:hidden}
.screens-table :is(td,th){padding-inline:9px}
.screens-table .table-commands{justify-content:flex-end}
.screens-table .screen-name .sub{display:block;margin-top:2px}
.screens-table tr:hover td{background:var(--c-primary-soft)}
@media(max-width:1050px){.table-commands{gap:0}.table-commands .text-button{padding-inline:5px;font-size:12px}}
.screens-table td .tag + .tag{margin-left:4px}
.screen-workspace{--c-accent:var(--c-primary);--el-color-primary:var(--c-primary)}
.screen-workspace .panel-tools :is(.outline,.primary){font-size:14px;white-space:nowrap}
.screen-workspace .tree-row{height:35px;gap:0;padding-right:6px}
.screen-workspace .tree-row.active{color:var(--c-text-2);font-weight:400}
.screen-workspace .tree-root{border:0;margin:0;padding-left:26px;font-weight:400}
.folder-options,.folder-info{width:18px;flex:none;display:grid;place-items:center;color:var(--c-text-2);border:0;background:none;padding:0}
.folder-options{height:26px;cursor:pointer}
.folder-options:hover{color:var(--c-accent)}
.folder-options svg{width:13px;transform:rotate(90deg)}
.folder-info svg{width:13px}
.publication-filter,.publication-filter label{display:flex;align-items:center;min-width:0}
.publication-filter{width:200px;height:32px;border:1px solid var(--c-line);border-radius:2px;color:var(--c-muted)}
.publication-filter label{position:relative;flex:1;padding-left:10px;gap:6px;font-size:14px;white-space:nowrap}
.publication-filter label svg{position:absolute;right:10px;width:13px;pointer-events:none}
.screen-workspace .publication-filter select{flex:1;min-width:0;height:30px;padding:0 22px 0 0;appearance:none;border:none;background:none;color:var(--c-text-2);font-size:14px;cursor:pointer}
.publication-filter .iot-icon{width:30px;height:30px;border-left:1px solid var(--c-line);border-radius:0}
.screen-workspace .card{position:relative;color:var(--c-text-2);border-color:var(--c-line);box-shadow:0 2px 4px #0002}
.screen-workspace .card-title{height:36px;padding:0 8px;border-bottom:1px solid var(--c-line)}
.card-title .tag{height:20px;line-height:18px;padding:0 6px;color:var(--c-warn);border:1px solid var(--status-warning-border);background:var(--c-warn-soft)}
.card-title .tag.good{color:var(--c-ok);background:var(--c-ok-soft);border-color:var(--status-normal-border)}
.screen-workspace .card-preview-button .thumb{border:none}
.screen-workspace .card-actions{display:grid;grid-template-columns:repeat(6,minmax(0,1fr));height:37px;gap:0;padding:0 5px;background:var(--c-panel)}
.card-actions .card-icon-action,.card-actions summary{display:grid;place-items:center;color:var(--c-text-2);cursor:pointer;height:32px;padding:0;list-style:none}
.card-actions .card-icon-action:hover:not(:disabled),.card-actions summary:hover{color:var(--c-accent)}
.card-actions .delete-action:hover:not(:disabled){color:var(--c-bad)}
.card-actions .card-icon-action:disabled{color:var(--c-line-strong);cursor:not-allowed}
.card-actions summary svg{width:18px}
.card-actions .screen-action-extra{position:absolute;bottom:36px;right:22px;background:var(--c-panel);box-shadow:0 2px 12px #0002;display:grid;border:1px solid var(--c-line-light);min-width:98px}
.card-actions .screen-action-extra button{height:30px;color:var(--c-text-2);text-decoration:none}
.card-actions .screen-action-extra button:hover{background:var(--c-primary-soft);color:var(--c-primary-active)}
.retry-thumb{position:absolute;bottom:52px;align-self:center}
.screen-pagination :deep(.el-pagination.is-background .btn-next),.screen-pagination :deep(.el-pagination.is-background .btn-prev){background:transparent}
.screen-pagination :deep(.el-pagination__sizes .el-select){width:128px}
.screen-workspace .screen-create-dialog footer .create-from-files{margin-right:auto}
@media(max-width:1260px){.screen-workspace .panel-tools{row-gap:8px}.screen-workspace .open-editor{margin-left:0}}
@media(max-width:540px){.screen-workspace .panel-tools{gap:8px}.publication-filter{width:176px}.screen-name-search{flex:1;min-width:145px}}
</style>
