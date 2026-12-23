<script setup lang="ts">
import { computed, inject, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import ProjectImages from './ProjectImages.vue'
import SceneImageInserter from '../../features/screens/editor/components/SceneImageInserter.vue'
import type {Point} from '../../shared/api/client'
import CatalogSymbolPreview from './CatalogSymbolPreview.vue'
import ReusableTemplatesPanel from './ReusableTemplatesPanel.vue'
import type {ComponentTemplateDetail} from '../../features/screens/editor/reusableTemplates'
import CatalogTemplateDialog from './CatalogTemplateDialog.vue'
import {catalogTemplates} from './catalogTemplates'
import { catalogCategories, industrialCatalog, type CatalogCategory, type CatalogCommand, type CatalogItem } from './industrialCatalog'
import {MAX_SVG_BYTES,parseFlatSVG} from './flatSVGImport'
import SceneMinimap from './SceneMinimap.vue'
import PointsBrowsePanel from './PointsBrowsePanel.vue'
import { type EditorPresetPrimitive, ASSET_IMAGE_SIZE, galleryPresets, iconPresets } from './editorPresets'
import {readCatalogFavorites,saveCatalogFavorites} from './editorCatalogFavorites'
import type { EditorBlueprint, Folder } from '../../features/screens/types'
import { buildFolderTree, visibleFolderTree } from '../../features/screens/screenTree'
import { displayableLayer } from '../../features/screens/editor/editorCapabilities'
import { filterByQuery, isRecord, record, shortId } from '../../features/screens/editor/editorSceneModel'

type LeftTab = 'blueprints' | 'icons' | 'gallery' | 'components' | 'resources' | 'points'
type PresetItem = { key: string; label: string; meta: string; glyph: string; kind: string; objects: unknown[] }


const props = defineProps<{
  previewScene?:unknown
  scene: unknown
  screenId?: string
  activeScreenName: string
  screenList: Array<Pick<EditorBlueprint, 'id' | 'name'> & Partial<EditorBlueprint>>
  folders?: Folder[]
  canEdit: boolean
  pending: boolean
  placing?: string
  activeTab: LeftTab
  selected: Record<string, any> | null
  selectedIds?: string[]
  expectedVersion: number
  bindingDisabled: boolean
}>()
const search = defineModel<string>('search', {default: ''})
const emit = defineEmits<{
  'update:tab': [tab: LeftTab]
  'toggle-collapse': []
  'cancel-placement': []
  'open-screen': [id: string]
  'insert-preset': [item: PresetItem]
  'insert-catalog': [item: CatalogCommand]
  'insert-reusable-template': [item: ComponentTemplateDetail]
  'insert-asset': [asset: Record<string, any>]
  'insert-uploaded-image':[scene:unknown]
  'configure-binding':[value:{point:Point;property:'visible'|'text';operator:string}]
  'binding-saved': [value: { screenId: string; versionId: string; screenVersion: number }]
  'binding-uncertain': [id: string]
  'binding-busy': [value: boolean]
}>()

const leftTabs: Array<{ key: LeftTab; label: string }> = [{ key: 'blueprints', label: '图纸' }, { key: 'icons', label: '图标' }, { key: 'gallery', label: '图库' }, { key: 'components', label: '组件' }, { key: 'resources', label: '资源' }, { key: 'points', label: '测点' }]
const sceneAssets = computed(() => Array.isArray(record(props.scene).assets) ? (record(props.scene).assets as unknown[]).filter(isRecord) as Record<string, any>[] : [])
const assetSearch = computed(() => search.value.trim().toLowerCase())
const assetIndex = computed(() => sceneAssets.value.map(asset => ({
  asset,
  terms: [asset.hash, asset.mime, asset.kind].filter(value => typeof value === 'string').map(value => value.toLowerCase()),
})))
const libraryFilter=ref<Record<string,string>>({})
const filteredAssets = computed(() => {
  const query = assetSearch.value
  const results=query ? assetIndex.value.filter(({terms}) => terms.some(term => term.includes(query))).map(({asset}) => asset) : sceneAssets.value
  const mime=libraryFilter.value.resources
  return mime?results.filter(asset=>String(asset.mime||'其他')===mime):results
})
const assetPageSize = 40
const assetPage = ref(0)
const assetPageCount = computed(() => props.activeTab === 'resources' ? Math.ceil(filteredAssets.value.length / assetPageSize) : 0)
const visibleAssets = computed(() => filteredAssets.value.slice(assetPage.value * assetPageSize, (assetPage.value + 1) * assetPageSize))
watch([assetSearch, () => props.screenId], () => { assetPage.value = 0 }, {flush: 'sync'})
watch(assetPageCount, pages => {assetPage.value = Math.min(assetPage.value, Math.max(0, pages - 1))}, {flush: 'sync'})
const screenList = computed(() => Array.isArray(props.screenList) ? props.screenList.filter(item => !!item && typeof item.id === 'string' && typeof item.name === 'string') : [])
const hasScreenDirectory = computed(() => screenList.value.length > 0)
const folder = ref('')
// 参考站图标族：命令条目用单色深灰图形图标，替代文字符号
const commandIcons: Record<string, string> = {
  text: 'M7 6h10M12 6v12M9 18h6',
  rect: 'M5 7h14v10H5z',
  ellipse: 'M12 7c3.9 0 7 2.2 7 5s-3.1 5-7 5-7-2.2-7-5 3.1-5 7-5z',
  polyline: 'M4 18l5-8 4 5 6-9',
  curve: 'M4 12c2.5-5.5 5.5-5.5 8 0s5.5 5.5 8 0',
  arrow: 'M4 12h14m-5-6 6 6-6 6',
}
const rootExpanded = ref(true)
const expandedFolders = ref(new Set<string>())
const folderChosen = ref(false)
const folderTree = computed(() => visibleFolderTree(props.folders, '', expandedFolders.value).map(row => ({
  id: String(row.id), name: String(row.name ?? ''), depth: row.depth, hasChildren: row.hasChildren, expanded: row.expanded,
})))
const folderRows = computed(() => buildFolderTree(props.folders))
const childFolders = computed(() => folderRows.value.filter(row => folder.value ? row.parentId === folder.value : row.depth === 0))
const folderScreens = computed(() => screenList.value.filter(screen => (screen.folderId ?? '') === folder.value))
const filteredScreens = computed(() => {
  const query = search.value.trim().toLowerCase()
  return folderScreens.value.filter(item => !query || item.name.toLowerCase().includes(query) || item.id.toLowerCase().includes(query))
})
const visibleFolders = computed(() => childFolders.value.filter(row => String(row.name ?? '').toLowerCase().includes(search.value.trim().toLowerCase())))
function revealFolder(id: string) {
  const byId = new Map((props.folders ?? []).map(item => [item.id, item]))
  const expanded = new Set(expandedFolders.value), seen = new Set<string>()
  let current = byId.get(id)
  while (current?.parentId && !seen.has(current.parentId)) {
    seen.add(current.parentId); expanded.add(current.parentId); current = byId.get(current.parentId)
  }
  expandedFolders.value = expanded
  rootExpanded.value = true
}
function selectFolder(id: string) { folderChosen.value = true; folder.value = id; revealFolder(id) }
function toggleFolder(id: string) {
  const next = new Set(expandedFolders.value)
  if (next.has(id)) next.delete(id); else next.add(id)
  expandedFolders.value = next
}
watch([() => props.screenId, screenList, () => props.folders], () => {
  if (folderChosen.value) return
  const current = screenList.value.find(item => item.id === props.screenId)
  if (!current) return
  folder.value = current.folderId ?? ''
  revealFolder(folder.value)
}, { immediate: true })
const failedThumbnails = ref<Record<string, string>>({})
function thumbnail(screen: Partial<EditorBlueprint>): string {
  return '/api/v1/screens/'+encodeURIComponent(screen.id??'')+'/thumbnail?v='+encodeURIComponent(screen.draftVersionId??'')
}
const iconItems = iconPresets as unknown as PresetItem[]
const galleryItems = galleryPresets as unknown as PresetItem[]
const filteredIcons = computed(() => filterByQuery(iconItems.filter(inLibrary), search.value))
const filteredGallery = computed(() => filterByQuery(galleryItems.filter(inLibrary), search.value))
const browser = inject('blueprintBrowser', () => ({tileSize:ref(68),folder:'',top:0,limit:60}), true)
const tileSize = browser.tileSize
const thumbnails = ref<HTMLElement>()
const compactTiles=ref(true)
const libraryOpen=ref(true)
const projectScope=ref(false)
const libraryBody=ref<HTMLElement>()
const positions=new Map<string,number>()
const libraryKey=computed(()=>JSON.stringify([props.activeTab,libraryFilter.value[props.activeTab],search.value]))
watch(libraryKey,async(key,previous)=>{
 if(libraryBody.value){
  positions.set(previous,libraryBody.value.scrollTop)
  if(positions.size>48)positions.delete(positions.keys().next().value!)
 }
 await nextTick()
 if(libraryBody.value&&key===libraryKey.value&&['icons','gallery','resources'].includes(props.activeTab))
  libraryBody.value.scrollTop=positions.get(key)??0
})
const libraryFolders=computed(()=>{
 if(props.activeTab==='icons')return [{name:'设备',keys:['power','gear','pipe','gauge','fan','valve']},{name:'状态',keys:['bell','flame','drop','bolt','warn','arrow','lock']}]
 if(props.activeTab==='gallery')return [{name:'工艺设备',keys:['pump-station','valve-group','tank','heat-exchanger','pipe-loop']},{name:'电气设备',keys:['cabinet','motor-drive','alarm-tower']}]
 return [...new Set(sceneAssets.value.map(asset=>String(asset.mime||'其他')))].map(name=>({name,keys:[] as string[]}))
})
function chooseLibrary(name:string){
 libraryFilter.value[props.activeTab]=name
 search.value=''
 assetPage.value=0
}
function inLibrary(item:PresetItem){
 const category=libraryFilter.value[props.activeTab]
 return !category||libraryFolders.value.some(f=>f.name===category&&f.keys.includes(item.key))
}
const foldersOpen=ref(true)
const catalogCategory = ref<CatalogCategory | ''>('')
const favoritesOnly=ref(false)
const catalogKeys=new Set(industrialCatalog.map(item=>item.key))
const favorites=ref(readCatalogFavorites(catalogKeys))
function toggleCatalogFavorite(key:string){
  if(!catalogKeys.has(key))return
  const next=new Set(favorites.value)
  if(next.has(key))next.delete(key);else next.add(key)
  favorites.value=next
  saveCatalogFavorites(next)
}
function showFavorites(){favoritesOnly.value=true;catalogCategory.value='';search.value=''}
const catalogFilter = computed(() => props.activeTab==='components' ? search.value.trim().toLowerCase() : '')
const catalogItems = ref<HTMLElement|null>(null)
const catalogLocation = computed(()=>favoritesOnly.value?'收藏':catalogCategories.find(item=>item.id===catalogCategory.value)?.label||'')
const catalogKey = computed(()=>JSON.stringify([favoritesOnly.value,catalogCategory.value,catalogFilter.value]))
const catalogScroll = new Map<string,number>()
watch([()=>props.activeTab,catalogKey], async ([tab,key],[previousTab,previousKey])=>{
  if(previousTab==='components'&&catalogItems.value){
    // Bound the cache even when an operator types many distinct searches.
    catalogScroll.delete(previousKey)
    catalogScroll.set(previousKey,catalogItems.value.scrollTop)
    if(catalogScroll.size>32)catalogScroll.delete(catalogScroll.keys().next().value!)
  }
  await nextTick()
  if(tab==='components'&&props.activeTab===tab&&key===catalogKey.value&&catalogItems.value)
    catalogItems.value.scrollTop=catalogScroll.get(key)??0
})
const catalogIndex = catalogCategories.map(category=>({
  ...category,
  entries:industrialCatalog.filter(item=>item.category===category.id).map(item=>({
    item,query:[item.label,item.meta,item.key,category.label].join(' ').toLowerCase(),
  })),
}))
const catalogGroups = computed(()=>catalogIndex.map(category=>({
  ...category,
  items:category.entries.filter(({item,query})=>{
    if(favoritesOnly.value&&!favorites.value.has(item.key))return false
    return catalogFilter.value?query.includes(catalogFilter.value):
      !catalogCategory.value||catalogCategory.value===category.id
  }).map(entry=>entry.item),
})).filter(category=>category.items.length))
const catalogCount=computed(()=>catalogGroups.value.reduce((count,group)=>count+group.items.length,0))
const screenLimit=ref(browser.folder===folder.value?browser.limit:60)
// Keep the active drawing reachable even when its name sorts beyond the first page.
const visibleScreens = computed(() => {
  const matches = filteredScreens.value
  const limit = screenLimit.value
  const first = matches.slice(0, limit)
  if (matches.length <= limit || first.some(item => item.id === props.screenId)) return first
  const current = matches.find(item => item.id === props.screenId)
  return current ? [current, ...first.slice(0, limit - 1)] : first
})
onBeforeUnmount(()=>{
  if(!thumbnails.value || search.value)return
  browser.folder=folder.value
  browser.limit=screenLimit.value
  browser.top=thumbnails.value.scrollTop
})
onMounted(()=>{
  if(thumbnails.value && browser.folder===folder.value)thumbnails.value.scrollTop=browser.top
})
watch([search,folder],()=>{screenLimit.value=60})
function showCategory(id: CatalogCategory | '') { favoritesOnly.value=false;catalogCategory.value=id;search.value='' }
const leftSearchPlaceholder = computed(() => props.activeTab === 'blueprints' ? '搜索画面名称' : props.activeTab === 'icons' ? '搜索图标' : props.activeTab === 'gallery' ? '搜索图库组件' : props.activeTab === 'resources' ? '搜索图片资源' : '搜索内置组件')
function assetURL(hash: unknown) {
  if (!props.screenId || typeof hash !== 'string' || !/^[0-9a-f]{64}$/.test(hash)) return ''
  return '/api/v1/screens/' + props.screenId + '/assets/' + hash
}
function assetInsertable(asset: Record<string, any>): boolean {
  return !!props.screenId && /^[0-9a-f]{64}$/.test(String(asset.hash ?? '')) && (asset.mime === 'image/png' || asset.mime === 'image/jpeg') && asset.kind === 'image'
}
function selectTab(tab: LeftTab) { emit('update:tab', tab) }
function toggleCollapse() { emit('toggle-collapse') }
function openScreen(id: string) { emit('open-screen', id) }
const nativeDragGhost=ref<HTMLCanvasElement|null>(null)
function beginDrag(event:DragEvent,item:PresetItem|CatalogItem){
  if(!event.dataTransfer||!props.canEdit||props.pending)return
  event.dataTransfer.effectAllowed='copy'
  event.dataTransfer.setData('application/x-scada-item',item.key)
  // HTML drag and the Leafer placement preview used to draw two images at
  // once: a full card from the browser and the actual object from Leafer.
  // Keep the native copy gesture, but let Leafer provide the only preview.
  if(nativeDragGhost.value&&typeof event.dataTransfer.setDragImage==='function'){
    event.dataTransfer.setDragImage(nativeDragGhost.value,0,0)
  }
  emit('cancel-placement')
  if('objects' in item)emit('insert-preset',item)
  else emit('insert-catalog',item)
}
function insertPresetItem(item: PresetItem) { emit('insert-preset', item) }
function insertCatalogItem(item: CatalogItem) {
  if ('objects' in item) emit('insert-preset', item)
  else emit('insert-catalog', item)
}
const templateOpen=ref<{screenId: string|undefined; version:number; initialKey:string}|null>(null)
const templateKeySet=new Set(catalogTemplates.map(item=>item.key))
function openTemplate(){
 if(!props.canEdit||props.pending||props.activeTab!=='components')return
 const initialKey=catalogGroups.value.flatMap(group=>group.items).find(item=>templateKeySet.has(item.key))?.key??''
 templateOpen.value={screenId:props.screenId,version:props.expectedVersion,initialKey}
}
function applyTemplate(item:PresetItem){
 const original=templateOpen.value
 templateOpen.value=null
 if(!original||original.screenId!==props.screenId||original.version!==props.expectedVersion||props.pending||!props.canEdit||props.activeTab!=='components')return
 emit('insert-preset',{...item,kind:'template'})
}
watch(()=>[props.screenId,props.activeTab,props.expectedVersion],()=>{if(templateOpen.value)templateOpen.value=null})
function insertAsset(asset: Record<string, any>) { emit('insert-asset', asset) }
const svgInput=ref<HTMLInputElement|null>(null)
const svgBusy=ref(false), svgError=ref('')
let svgContext=0
onBeforeUnmount(()=>{svgContext++})
watch(()=>[props.screenId,props.activeTab],()=>{svgContext++;svgError.value=''})
async function importFlatSVG(event:Event){
 const input=event.target as HTMLInputElement
 const file=input.files?.[0]
 input.value=''
 if(!file||svgBusy.value||!props.canEdit||props.pending||props.activeTab!=='resources')return
 svgError.value=''
 if(file.size>MAX_SVG_BYTES){svgError.value='SVG 文件超过 256 KiB';return}
 const context=svgContext, document=props.scene
 svgBusy.value=true
 try{
  const objects=parseFlatSVG(await file.text())
  if(context!==svgContext||document!==props.scene||props.pending||!props.canEdit)return
  emit('insert-preset',{key:'flat-svg',label:'SVG 图元',meta:'转换为本地图元',kind:'gallery',glyph:'',objects})
 }catch(err){
  if(context===svgContext)svgError.value=err instanceof Error?err.message:'无法读取 SVG'
 }finally{svgBusy.value=false}
}
</script>

<template>
  <canvas ref="nativeDragGhost" class="native-drag-ghost" width="1" height="1" aria-hidden="true"/>
  <div class="tabs left-tabs" role="tablist" aria-label="资源分类">
    <button v-for="tab in leftTabs" :key="tab.key" type="button" role="tab" :class="{active:activeTab===tab.key}" :aria-selected="activeTab===tab.key" @click="selectTab(tab.key)">{{tab.label}}</button>
    <button type="button" class="panel-collapse" title="折叠左侧资源面板" aria-label="折叠左侧资源面板" @click="toggleCollapse()"><svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 3 3 8l5 5m5-10-5 5 5 5" stroke="currentColor" fill="none"/></svg></button>
  </div>
  <div v-if="activeTab!=='points'" class="left-search"><input v-model="search" class="search wide" type="search" :placeholder="leftSearchPlaceholder" aria-label="搜索左侧资源">
    <button v-if="activeTab==='icons'||activeTab==='gallery'" type="button" class="view-mode" aria-label="缩略图视图" :title="compactTiles?'列表视图':'缩略图视图'" :aria-pressed="compactTiles" @click="compactTiles=!compactTiles">
      <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path :d="compactTiles?'M1 3h2m2 0h10M1 8h2m2 0h10M1 13h2m2 0h10':'M2 2h4v4H2zM10 2h4v4h-4zM2 10h4v4H2zM10 10h4v4h-4z'" fill="none" stroke="currentColor"/></svg>
    </button>
    <input v-if="activeTab==='blueprints'||activeTab==='components'||(compactTiles&&(activeTab==='icons'||activeTab==='gallery'))" v-model.number="tileSize" type="range" min="56" max="112" step="2" aria-label="缩略图大小">
  </div>
  <div ref="libraryBody" class="left-body" :class="{browser:activeTab==='blueprints'||activeTab==='components'}" :style="{'--tile-size':tileSize+'px'}">
    <div v-if="activeTab==='resources'" class="asset-header resource-switch" role="group" aria-label="图片资源范围">
      <button type="button" class="outline" :aria-pressed="!projectScope" @click="projectScope=false">画面图片</button>
      <button type="button" class="outline" :aria-pressed="projectScope" @click="projectScope=true">项目图片</button>
    </div>
    <nav v-if="['icons','gallery'].includes(activeTab)||(activeTab==='resources'&&!projectScope&&libraryFolders.length>1)" class="catalog-folders library-directories" :class="{'resource-directory':activeTab==='resources'}" aria-label="资源目录">
      <div class="catalog-parent">
        <button class="view-mode" type="button" aria-label="展开资源目录" :aria-expanded="libraryOpen" @click="libraryOpen=!libraryOpen">
         <svg width="14" height="14" viewBox="0 0 16 16"><path :d="libraryOpen?'M3 6l5 5 5-5':'M6 3l5 5-5 5'" fill="none" stroke="currentColor"/></svg>
        </button>
        <button class="catalog-root" type="button" :aria-pressed="!libraryFilter[activeTab]" @click="chooseLibrary('')">／ {{leftTabs.find(tab=>tab.key===activeTab)?.label}}根目录</button>
      </div>
      <template v-if="libraryOpen">
       <button v-for="group in libraryFolders" :key="group.name" type="button" :aria-pressed="libraryFilter[activeTab]===group.name" @click="chooseLibrary(group.name)">
        <svg width="16" height="14" viewBox="0 0 20 16"><path d="M1 2h7l2 2h9v11H1z" fill="var(--c-primary-soft)" stroke="var(--c-primary)" stroke-width="1.2" stroke-linejoin="round"/><path d="M1 6h18" stroke="var(--c-primary)" stroke-width="1.2"/></svg>{{group.name}}
       </button>
      </template>
    </nav>
    <template v-if="activeTab==='blueprints'">
      <div class="blueprint-browser">
        <div class="blueprint-folders" role="group" aria-label="图纸目录">
          <div class="folder-line" :class="{active:!folder}">
            <button type="button" class="folder-toggle" :aria-label="rootExpanded?'收起图纸根目录':'展开图纸根目录'" :aria-expanded="rootExpanded" @click="rootExpanded=!rootExpanded">{{rootExpanded?'▾':'▸'}}</button>
            <button type="button" class="folder-select" :aria-pressed="!folder" @click="selectFolder('')">／ 图纸根目录</button>
          </div>
          <div v-for="row in rootExpanded?folderTree:[]" :key="row.id" class="folder-line" :class="{active:folder===row.id}" :style="{paddingLeft:(16+row.depth*12)+'px'}">
            <button v-if="row.hasChildren" type="button" class="folder-toggle" :aria-label="(row.expanded?'收起':'展开')+row.name" :aria-expanded="row.expanded" @click="toggleFolder(row.id)">{{row.expanded?'▾':'▸'}}</button>
            <span v-else class="folder-spacer" aria-hidden="true"></span>
            <button type="button" class="folder-select" :aria-pressed="folder===row.id" @click="selectFolder(row.id)">
              <svg viewBox="0 0 20 16" width="15" height="14" aria-hidden="true"><path d="M1.5 3h6l2 2h9v9.5h-17z" fill="var(--c-primary-soft)" stroke="var(--c-primary)" stroke-width="1.2" stroke-linejoin="round"/></svg>
              <span>{{row.name}}</span>
            </button>
          </div>
        </div>
        <div ref="thumbnails" class="blueprint-thumbnails" role="group" aria-label="画面缩略图">
          <button v-for="item in visibleFolders" :key="String(item.id)" type="button" class="blueprint-thumbnail folder-thumbnail" :aria-label="'进入目录：'+String(item.name)" @dblclick="selectFolder(String(item.id))" @keydown.enter.prevent="selectFolder(String(item.id))" @keydown.space.prevent="selectFolder(String(item.id))">
            <svg viewBox="0 0 64 48" width="58" height="44" aria-hidden="true"><path d="M4 8h20l5 6h30v29H4z" fill="var(--c-primary)"/><path d="M8 18h47v21H8z" fill="var(--c-panel)" stroke="var(--c-line-strong)"/></svg>
            <span>{{item.name}}</span>
          </button>
          <button v-for="item in visibleScreens" :key="item.id" type="button" class="blueprint-thumbnail tree-row-button" :class="{active:item.id===screenId}" :aria-label="'打开画面：'+item.name" :title="item.name" @click="openScreen(item.id)">
            <div class="thumbnail-frame">
              <SceneMinimap v-if="item.id===screenId && scene" :scene="previewScene??scene" thumbnail label="当前画面缩略图"/>
              <img v-else-if="item.draftVersionId && failedThumbnails[item.id]!==item.draftVersionId" :src="thumbnail(item)" alt="" loading="lazy" decoding="async" @error="failedThumbnails[item.id]=item.draftVersionId||''">
            </div>
            <span>{{item.name}}</span>
          </button>
          <button v-if="filteredScreens.length>screenLimit" type="button" class="text-button more-blueprints" @click="screenLimit+=60">更多图纸（{{filteredScreens.length-screenLimit}}）</button>
          <p v-if="!visibleFolders.length&&!filteredScreens.length" class="empty">{{hasScreenDirectory?'此目录没有匹配的图纸。':activeScreenName}}</p>
        </div>
      </div>
    </template>
    <template v-else-if="activeTab==='icons'">
      <div class="preset-list" :class="{tiles:compactTiles}">
        <button v-for="item in filteredIcons" :key="item.key" type="button" class="preset-card" :draggable="canEdit&&!pending" @dragstart="beginDrag($event,item)" @dragend="emit('cancel-placement')" :aria-pressed="placing===item.key" :disabled="!canEdit||pending" :title="item.label+'：'+item.meta" @click="insertPresetItem(item)">
          <CatalogSymbolPreview class="preset-preview" :objects="item.objects as EditorPresetPrimitive[]"/>
          <span class="component-text"><strong>{{item.label}}</strong><small>{{item.meta}}</small></span>
        </button>
      </div>
      <p v-if="!filteredIcons.length" class="empty">没有匹配的图标。</p>
    </template>
    <template v-else-if="activeTab==='gallery'">
      <small class="sub">内置工艺组合 · 项目图片请前往资源</small>
      <div class="preset-list" :class="{tiles:compactTiles}">
        <button v-for="item in filteredGallery" :key="item.key" type="button" class="preset-card" :draggable="canEdit&&!pending" @dragstart="beginDrag($event,item)" @dragend="emit('cancel-placement')" :aria-pressed="placing===item.key" :disabled="!canEdit||pending" :title="item.label+'：'+item.meta" @click="insertPresetItem(item)">
          <CatalogSymbolPreview class="preset-preview" :objects="item.objects as EditorPresetPrimitive[]"/>
          <span class="component-text"><strong>{{item.label}}</strong><small>{{item.meta}}</small></span>
        </button>
      </div>
      <p v-if="!filteredGallery.length" class="empty">{{search.trim()?'没有匹配的图库组件，请清空搜索。':'当前目录没有内置组件。'}}</p>
    </template>
    <template v-else-if="activeTab==='components'">
      <nav class="catalog-folders" aria-label="组件目录">
        <div class="catalog-parent">
        <button class="view-mode" type="button" aria-label="展开组件目录" :aria-expanded="foldersOpen" @click="foldersOpen=!foldersOpen">
          <svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true"><path :d="foldersOpen?'M3 6l5 5 5-5':'M6 3l5 5-5 5'" stroke="currentColor" fill="none"/></svg>
        </button>
        <button class="catalog-root" aria-label="全部组件" type="button" :aria-pressed="!catalogFilter&&!catalogCategory&&!favoritesOnly" @click="showCategory('')">
          <span>／ 组件根目录</span><span class="catalog-count" aria-hidden="true">{{industrialCatalog.length}}</span>
        </button>
        </div>
        <template v-if="foldersOpen">
        <button type="button" :aria-pressed="favoritesOnly" @click="showFavorites">
          <span aria-hidden="true">☆</span><span>收藏</span><span class="catalog-count" aria-hidden="true">{{favorites.size}}</span>
        </button>
        <button v-for="category in catalogIndex" :key="category.id" type="button"
          :aria-pressed="!catalogFilter&&catalogCategory===category.id" @click="showCategory(category.id)">
          <svg viewBox="0 0 20 16" width="16" height="14" aria-hidden="true"><path d="M1.5 3h6l2 2h9v9.5h-17z" fill="var(--c-primary-soft)" stroke="var(--c-primary)" stroke-width="1.2" stroke-linejoin="round"/></svg>
          <span>{{category.label}}</span><span class="catalog-count" aria-hidden="true">{{category.entries.length}}</span>
        </button>
        </template>
      </nav>
      <div v-if="catalogLocation" class="catalog-trail" role="group" aria-label="当前组件路径">
        <button type="button" class="text-button" @click="showCategory('')">返回组件根目录</button>
        <span aria-hidden="true">›</span><span>{{catalogLocation}}</span>
      </div>
      <div ref="catalogItems" class="catalog-items" :key="favoritesOnly?'favorites':catalogCategory">
        <div v-if="!catalogCategory&&!catalogFilter&&!favoritesOnly" class="asset-header">
          <button v-for="task in [{id:'basics',label:'绘图'},{id:'display',label:'数据展示'},{id:'instrument',label:'仪表监测'},{id:'piping',label:'工艺连接'}] as const" :key="task.id" type="button" class="text-button" @click="showCategory(task.id)">{{task.label}}</button>
        </div>
        <div v-if="!catalogCategory&&!catalogFilter&&!favoritesOnly" class="catalog-grid">
          <button v-for="category in catalogCategories" :key="category.id" type="button" class="catalog-tile catalog-directory"
            :aria-label="'进入分类 '+category.label" @click="showCategory(category.id)">
            <svg viewBox="0 0 60 52" aria-hidden="true">
              <path fill="var(--c-primary)" d="M2 1h21l6 6h29v44H2z"/>
              <path fill="var(--c-panel)" stroke="var(--c-line-strong)" d="M7 14h46v32H7z"/>
              <path fill="var(--c-panel-2)" d="M8 15h44v12H8z"/>
              <path stroke="var(--c-line)" stroke-width="3" d="M11 20h38"/>
            </svg>
            <span>{{category.label}}</span>
          </button>
        </div>
      <p v-if="catalogFilter" class="sub catalog-search-results" role="status">搜索结果 {{catalogCount}} 项</p>
      <section v-for="category in catalogGroups" :key="category.id" class="catalog-group" :aria-label="category.label">
        <h3>{{category.label}}</h3>
        <div class="catalog-grid">
          <div v-for="item in category.items" :key="item.key" class="catalog-cell">
            <button type="button" class="catalog-tile" :disabled="!canEdit||pending"
              :title="item.meta" :data-catalog-key="item.key" :draggable="canEdit&&!pending" @dragstart="beginDrag($event,item)" @dragend="emit('cancel-placement')" :aria-pressed="placing===item.key||(!('objects' in item)&&placing===item.kind)" @click="insertCatalogItem(item)">
              <CatalogSymbolPreview v-if="'objects' in item" :objects="item.objects" />
              <svg v-else-if="commandIcons[item.key]" class="catalog-drawing" viewBox="0 0 24 24" aria-hidden="true"><path :d="commandIcons[item.key]" fill="none" stroke="var(--c-text)" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>
              <span v-else class="catalog-glyph" aria-hidden="true">{{item.glyph}}</span>
              <span>{{item.label}}</span>
            </button>
            <button type="button" class="catalog-favorite" :aria-pressed="favorites.has(item.key)"
              :aria-label="(favorites.has(item.key)?'取消收藏 ':'收藏 ')+item.label"
              @click="toggleCatalogFavorite(item.key)">
              <span aria-hidden="true">{{favorites.has(item.key)?'★':'☆'}}</span>
            </button>
          </div>
        </div>
      </section>
      <p v-if="!catalogGroups.length" class="empty">{{favoritesOnly&&!catalogFilter?'暂无收藏组件。':'没有匹配的组件。'}}</p>
      </div>
      <div class="catalog-actions">
      <ReusableTemplatesPanel :scene="scene" :screen-id="screenId" :selected-ids="selectedIds??[]" :can-edit="canEdit" :pending="pending" @insert="emit('insert-reusable-template',$event)"/>
      <button class="outline catalog-parameters" type="button" :disabled="!canEdit||pending" @click="openTemplate">按参数插入组件</button>
      </div>
    </template>
    <template v-else-if="activeTab==='points'">
      <PointsBrowsePanel :screen-id="screenId || ''" :selected="selected" :disabled="!canEdit||pending" @configure-binding="emit('configure-binding',$event)"/>
    </template>
    <ProjectImages v-else-if="projectScope" :term="search" @open="openScreen"/>
    <template v-else>
      <div class="resource-actions" aria-label="导入画面资源">
        <details v-if="screenId"><summary>上传并插入图片</summary>
          <SceneImageInserter :scene="previewScene||scene" :screen-id="screenId" :disabled="!canEdit||pending" @change="emit('insert-uploaded-image',$event)"/>
        </details>
        <button type="button" class="outline" :disabled="!canEdit||pending||svgBusy" @click="svgInput?.click()">导入简单 SVG</button>
        <input ref="svgInput" type="file" accept=".svg,image/svg+xml" aria-label="选择简单 SVG 图元文件" class="visually-hidden" tabindex="-1" @change="importFlatSVG">
        <p v-if="svgError" class="alert warning" role="alert">{{svgError}}</p>
      </div>
      <section class="form-section">
        <div class="asset-header">
          <h4>当前引用（{{sceneAssets.length}}）</h4>
        </div>
        <nav v-if="assetPageCount>1" class="asset-pagination" aria-label="图片资源分页">
          <button type="button" class="text-button" :disabled="assetPage===0" @click="assetPage--">上一页图片</button>
          <span class="sub" aria-live="polite">{{assetPage+1}} / {{assetPageCount}}</span>
          <button type="button" class="text-button" :disabled="assetPage+1>=assetPageCount" @click="assetPage++">下一页图片</button>
        </nav>
        <ul v-if="visibleAssets.length" class="asset-list">
          <li v-for="asset in visibleAssets" :key="String(asset.hash)">
            <img v-if="assetURL(asset.hash)" :src="assetURL(asset.hash)" alt="画面图片资源缩略图" class="asset-thumb" loading="lazy" decoding="async">
            <span class="mono asset-hash">{{shortId(asset.hash)}}</span>
            <span class="sub">{{asset.mime || '未知 MIME'}} · {{asset.kind || 'image'}}</span>
            <button type="button" class="text-button asset-insert" :disabled="!canEdit||!assetInsertable(asset)||pending" :title="assetInsertable(asset)?('插入为 '+ASSET_IMAGE_SIZE.width+'×'+ASSET_IMAGE_SIZE.height+' 图片图元，可在属性面板调整'):'该资源不是当前画面可插入的图片资源'" @click="insertAsset(asset)">插入图片</button>
          </li>
        </ul>
        <p v-else class="sub">{{sceneAssets.length ? '没有匹配的图片资源。' : '画面未引用图片资源。'}}</p>
        <p v-if="!screenId" class="sub">图片预览不可用。</p>
      </section>
    </template>
  </div>
  <CatalogTemplateDialog v-if="templateOpen" :initial-key="templateOpen.initialKey" @cancel="templateOpen=null" @insert="applyTemplate" />
</template>

<style scoped>
.native-drag-ghost{position:fixed;inset:0 auto auto 0;width:1px;height:1px;pointer-events:none}
.left-tabs{flex:none;padding:0 2px}
.left-tabs button{padding:7px 9px;font-size:12px;flex:none}
.left-search{flex:none;padding:8px 10px}
.left-search .search{min-width:0;width:100%;min-height:28px}
.left-body{flex:1;min-height:0;overflow:auto;padding:0 8px 8px;display:flex;flex-direction:column;gap:8px}
.left-body .tree{margin:0;padding:0}
.tree-row{display:flex;align-items:center;justify-content:space-between;gap:6px;cursor:default}
.tree-name{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;min-width:0}
.blueprint-browser{display:flex;flex:1;min-height:0;flex-direction:column}
.blueprint-folders{flex:0 1 42%;min-height:70px;overflow:auto;border-bottom:1px solid var(--c-line)}
.folder-line{display:flex;align-items:center;min-height:27px;min-width:0}
.folder-line.active{background:var(--c-primary);color:var(--ui-on-accent)}
.folder-line button{display:flex;align-items:center;border:0;background:transparent;color:inherit;font-size:12px}
.folder-toggle,.folder-spacer{width:18px;flex:none;justify-content:center;padding:3px 0}
.folder-select{gap:6px;flex:1;min-width:0;padding:4px 2px;text-align:left}
.folder-select svg{flex:none;color:var(--c-warn)}.folder-select span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.blueprint-thumbnails{display:grid;align-content:start;grid-template-columns:repeat(auto-fill,var(--tile-size));gap:5px;flex:1 1 50%;min-height:80px;overflow:auto;padding-top:8px}
.blueprint-thumbnail,.blueprint-thumbnail.tree-row-button{display:flex;flex-direction:column;align-items:center;justify-content:flex-start;gap:3px;min-width:0;width:100%;height:77px;border:1px solid transparent;border-radius:0;background:transparent;padding:3px;color:var(--c-text-2);font-size:10.5px;text-align:center}
.blueprint-thumbnail:hover,.blueprint-thumbnail.tree-row-button:hover,.blueprint-thumbnail.tree-row-button.active{border-color:var(--c-primary-active);background:var(--c-primary-soft);color:var(--c-primary-active)}
.thumbnail-frame{background:var(--c-panel-2);overflow:hidden}
.thumbnail-frame img{display:block;width:100%;height:100%;object-fit:contain}
.blueprint-thumbnail > span:last-child{max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.catalog-parameters{align-self:flex-start;min-height:28px;font-size:12px}
.catalog-folders{display:grid;align-content:start;gap:2px;border:1px solid var(--c-line);border-radius:var(--radius);padding:4px}
.catalog-folders button{display:flex;align-items:center;gap:7px;min-height:26px;padding:3px 7px;text-align:left;border:0;border-radius:3px;background:transparent;color:var(--c-text-2);font-size:12px}
.catalog-folders .catalog-root{font-weight:600}
.catalog-count{margin-inline-start:auto;color:var(--c-muted);font-size:11px;font-variant-numeric:tabular-nums}
.catalog-search-results{margin:0 2px 2px}
.catalog-folders button:focus-visible,.catalog-tile:focus-visible,.asset-insert:focus-visible{outline:2px solid var(--c-primary);outline-offset:-2px}
.catalog-folders button:hover,.catalog-folders button[aria-pressed=true]{background:var(--c-primary-soft);color:var(--c-primary-active)}
.catalog-folders svg{color:var(--c-warn);flex:none}
.catalog-group{display:grid;gap:5px}
.catalog-group h3{margin:4px 0 0;color:var(--c-text-2);font-size:11.5px}
.catalog-grid{display:grid;grid-template-columns:repeat(auto-fill,var(--tile-size));gap:5px}
.catalog-tile{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:2px;min-width:0;min-height:66px;padding:3px 4px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel);color:var(--c-text);font-size:11px}
.catalog-cell{position:relative;min-width:0}
.catalog-cell .catalog-tile{width:100%}
.catalog-favorite{position:absolute;inset:3px 3px auto auto;min-width:24px;min-height:24px;padding:0;border:1px solid transparent;border-radius:4px;background:var(--c-panel);color:var(--c-muted);font-size:14px;line-height:1;cursor:pointer}
.catalog-favorite:hover,.catalog-favorite:focus-visible{border-color:var(--c-primary);color:var(--c-primary)}
.catalog-favorite[aria-pressed=true]{color:var(--c-primary)}
.catalog-tile:hover:not(:disabled){border-color:var(--c-primary-active);background:var(--c-primary-soft)}
.catalog-tile > span:last-child{max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.catalog-drawing,.catalog-glyph{width:100%;height:38px}
.catalog-glyph{display:grid;place-items:center;color:var(--c-text);font-size:23px}
.component-text{display:flex;flex-direction:column;min-width:0}
.component-text strong{font-size:12.5px;color:var(--c-text)}
.component-text small{font-size:11px;color:var(--c-muted);line-height:1.4}
.asset-header{display:flex;align-items:center;justify-content:space-between;gap:5px;flex-wrap:wrap}
.asset-header button{font-size:12px;padding:5px 8px}
.resource-switch{justify-content:flex-start}
.resource-directory{flex:0 0 auto;min-height:0;max-height:115px}
.resource-actions{display:grid;gap:8px;padding:4px 0 8px}
.resource-actions :deep(h3){display:none}
.resource-actions :deep(input[type=file]){max-width:100%}
.resource-actions summary{cursor:pointer;padding:2px 0}
.resource-actions>button{justify-self:start}
.asset-pagination{display:flex;align-items:center;justify-content:space-between;gap:5px;margin:4px 0}
.asset-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:6px}
.asset-list li{display:flex;align-items:center;gap:6px;min-width:0;flex-wrap:wrap}
.asset-thumb{width:40px;height:28px;object-fit:contain;border:1px solid var(--c-line);border-radius:3px;background:var(--c-panel-2)}
.asset-hash{font-size:11px}
.preset-list{display:flex;flex-direction:column;gap:6px}
.preset-card{display:flex;align-items:center;gap:8px;width:100%;padding:7px 9px;text-align:left;background:var(--c-panel);border:1px solid var(--c-line);border-radius:var(--radius);color:var(--c-text-2)}
.preset-card:hover:not(:disabled){border-color:var(--c-primary);color:var(--c-primary)}
.preset-icon{width:28px;height:28px;flex:none;display:grid;place-items:center;border:1px solid var(--c-line-strong);border-radius:var(--radius);background:var(--c-panel-2);color:var(--c-text-2);font-size:14px;line-height:1}
.preset-icon::before{content:attr(data-glyph)}
.tree-row-button{width:100%;border:0;background:transparent;text-align:left;padding:4px 6px;border-radius:var(--radius);color:var(--c-text-2)}
.tree-row-button:hover:not(:disabled){background:var(--c-panel-2)}
.tree-row-button.active{background:var(--c-primary-soft);color:var(--c-primary-active)}
.asset-insert{margin-left:auto;font-size:11px;padding:2px 6px;border:1px solid var(--c-line);border-radius:var(--radius);background:transparent;color:var(--c-text-2)}
.asset-insert:hover:not(:disabled){border-color:var(--c-primary);color:var(--c-primary)}
.panel-collapse{border:1px solid transparent;background:transparent;color:var(--c-muted);padding:3px 6px;border-radius:var(--radius);margin-left:auto;font-size:12px;line-height:1;flex:none}
.panel-collapse:hover{background:var(--c-primary-soft);color:var(--c-primary-active)}
.form-section{border-top:1px solid var(--c-line);padding-top:8px;display:flex;flex-direction:column;gap:6px}
.form-section h4{margin:0;font-size:12px;font-weight:600;color:var(--c-text-2)}
button:focus-visible,summary:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
.more-blueprints{grid-column:1/-1}
.catalog-tile,.blueprint-thumbnail{content-visibility:auto;contain-intrinsic-size:auto 72px}
.left-search{order:3;display:flex;align-items:center;gap:6px;padding:4px;border-top:1px solid var(--c-line)}
.left-search input[type=range]{width:52px;min-width:52px;padding:0;accent-color:var(--c-primary)}
.left-body.browser{padding:0;gap:0;overflow:hidden}
.folder-line,.catalog-folders button{min-height:30px;border-radius:0}
.folder-select svg,.catalog-folders svg{fill:var(--c-primary-soft);color:var(--c-line-strong)}
.catalog-folders{flex:0 1 42%;min-height:70px;overflow:auto;gap:0;border:0;border-bottom:1px solid var(--c-line);padding:0}
.catalog-folders button+button{padding-left:40px}
.catalog-folders button[aria-pressed=true]{background:var(--c-primary);color:var(--ui-on-accent)}
.catalog-trail{display:flex;align-items:center;gap:5px;padding:2px 5px;flex:none;border-bottom:1px solid var(--c-line);font-size:11px}
.catalog-trail .text-button{padding:0;min-height:24px;font-size:inherit}
.catalog-items{flex:1;min-height:0;overflow:auto;padding:8px 4px}
.blueprint-thumbnails,.catalog-grid{gap:2px}
.blueprint-thumbnails{padding:8px 4px}
.catalog-tile,.blueprint-thumbnail,.blueprint-thumbnail.tree-row-button{height:calc(var(--tile-size) + 16px);font-size:12px;border-color:transparent;gap:5px;border-radius:0}
.catalog-tile>svg,.catalog-drawing,.thumbnail-frame,.folder-thumbnail>svg{height:calc(var(--tile-size) * .73);width:90%;flex:none}
.catalog-tile span:last-child{max-width:100%;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}


.catalog-group h3{padding:4px 6px;background:var(--c-panel-2)}.catalog-parameters{margin:3px 6px}.catalog-folders{flex-basis:42%}
.catalog-folders button svg path,.folder-select svg path{fill:var(--c-primary-soft)}
.catalog-folders button[aria-pressed=true] .catalog-count{color:inherit}
.catalog-directory svg{width:90%;height:calc(var(--tile-size) * .73)}
.catalog-parameters{font-size:12px;padding:3px 6px}
.browser :deep(.project-templates){margin:0;border:0;overflow:auto;flex:none}
.browser :deep(.project-templates summary){padding:6px 8px;font-size:12px}

.catalog-actions{display:grid;grid-template-columns:1fr auto;align-items:center;border-top:1px solid var(--c-line);flex:none;max-height:50%;overflow:auto}
.catalog-actions:has(details[open]){display:block}
.catalog-actions :deep(summary){line-height:20px}
.catalog-actions .catalog-parameters{border:0;color:var(--c-primary);margin:2px}
.catalog-directory span:last-child{font-size:11px}
.catalog-folders button{border-radius:0}

.preset-card[aria-pressed=true],.catalog-tile[aria-pressed=true]{border-color:var(--c-primary-active);background:var(--c-primary-soft)}
.catalog-parent{display:flex;align-items:center}
.catalog-parent .catalog-root{flex:1}
.left-search .view-mode,.catalog-parent .view-mode{display:grid;place-items:center;padding:0;width:22px;min-width:22px;height:26px;flex:none;border:0;color:inherit;background:transparent}
.view-mode:hover,.view-mode[aria-pressed=true]{color:var(--c-primary-active);background:var(--c-primary-soft)}
.preset-list.tiles{display:grid;grid-template-columns:repeat(auto-fill,var(--tile-size));gap:3px}
.tiles .preset-card{flex-direction:column;justify-content:center;height:var(--tile-size);padding:2px;gap:3px;overflow:hidden;border-radius:0}
.tiles .component-text{max-width:100%;font-size:11px}
.tiles .component-text small{display:none}
.left-body:has(.library-directories){padding:0;gap:0}
.library-directories{flex:0 0 40%}
.library-directories>button{padding-left:40px}
.catalog-parent .catalog-root{padding-left:1px}
.preset-list{padding:4px}
.tiles .preset-card{height:calc(var(--tile-size) + 16px);border:0;background:transparent;position:relative}
.tiles .preset-icon{border:0;background:none;font-size:26px;width:36px;height:36px}
.tiles .component-text strong{font-size:12px;font-weight:400}
/* 参考站条目风格：hover 显示深灰「+」徽标，选中为蓝框+蓝字（与 hover 底色区分） */
.tiles .preset-card:hover:enabled::after{content:'+';position:absolute;top:3px;right:3px;width:15px;height:15px;border-radius:50%;background:var(--c-text-2);color:var(--ui-on-accent);font-size:11px;font-weight:600;line-height:15px;text-align:center;pointer-events:none}
.tiles .preset-card[aria-pressed=true]{background:transparent;border:1px solid var(--c-primary);color:var(--c-primary)}
.tiles .preset-card[aria-pressed=true] .component-text strong{color:var(--c-primary)}
.left-body:has(.library-directories) .kv{margin:6px}
.preset-card .preset-preview{width:32px;height:32px;flex:none;pointer-events:none}
.tiles .preset-preview{width:calc(var(--tile-size)*.7);height:calc(var(--tile-size)*.7)}
.left-body:has(.library-directories) .preset-list{min-height:0;overflow:auto}
.library-directories>button{display:flex;gap:6px;align-items:center}
</style>
