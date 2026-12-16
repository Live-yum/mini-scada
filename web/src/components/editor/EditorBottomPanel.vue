<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import SceneMinimap from './SceneMinimap.vue'
import { actionCount, bindingCount, layerRows as buildLayerRows, objectRows as buildObjectRows, typeLabel } from '../../features/screens/editor/editorSceneModel'
import { objectNames } from '../../features/screens/editor/editorObjectNames'
import { scenePlaceholders } from '../../features/screens/editor/editorCapabilities'
import { request } from '../../shared/api/client'
import { diagnosticDetails, diagnosticJSON, diagnosticSourceID, diagnosticTargets, readImportDiagnostics, type ImportDiagnostic } from '../../features/screens/editor/importDiagnostics'

type BottomTab = 'list' | 'layers' | 'minimap' | 'diagnostics'
const props = defineProps<{
  scene: unknown
  rowScene?: unknown
  selectedIds: string[]
  pending: boolean
  activeTab: BottomTab
  workspaceSize?: {width:number;height:number;x?:number;y?:number}
  minimapView: { x: number; y: number; width: number; height: number }
  collapsed: boolean
  height: number
  screenId?: string
}>()
const emit = defineEmits<{
  'update:tab': [tab: BottomTab]
  'toggle-collapse': []
  'select-object': [id: string, additive?: boolean]
  'set-layer-visible': [id: string, visible: boolean]
  'set-layer-locked': [id: string, locked: boolean]
  'find': []
  'add-layer': []
  'remove-layer': [id:string]
  'layer-option': [id:string, key:'selectable'|'movable', value:boolean]
  'shift-layer': [id: string, delta: number]
  locate: [point: { x: number; y: number }]
}>()
const bottomTabs: Array<{ key: BottomTab; label: string }> = [{ key: 'list', label: '列表' }, { key: 'layers', label: '图层' }, { key: 'minimap', label: '鹰眼' }, { key: 'diagnostics', label: '诊断' }]
// Building rows sorts and inspects the whole scene. Selection changes do not
// change those capabilities, so keep the selection lookup separate; otherwise
// every click on a large MGP screen repeats the full scene analysis.
const rowDocument = computed(() => props.rowScene===undefined ? props.scene : props.rowScene)
const objectRows = computed(() => buildObjectRows(rowDocument.value, []))
const names = computed(() => objectNames(rowDocument.value))
const filterText=ref('')
const revealedId=ref('')
const body=ref<HTMLElement|null>(null)
const scrollY=ref(0)
const rowHeight=32
const matches=computed(()=>{
  const query=filterText.value.trim().toLowerCase()
  if(!query)return objectRows.value
  return objectRows.value.filter(({object:o})=>[o.id,names.value.get(String(o.id)),o.name,o.layerId,typeLabel(o.type),(o.geometry as {text?:string})?.text]
    .some(value=>typeof value==='string'&&value.toLowerCase().includes(query)))
})
const queryActive = computed(() => !!filterText.value.trim())
const foldedGroups = ref(new Set<string>())
const expandedLayers = ref(new Set<string>())
const allLayers = computed(() => buildLayerRows(props.rowScene===undefined?props.scene:props.rowScene, [], objectRows.value))
type ObjectRow = ReturnType<typeof buildObjectRows>[number]
const focusedLayer=defineModel<string>('focusedLayer',{default:''})
const layerIndex=computed(()=>{
 const index=allLayers.value.findIndex(row=>row.layer.id===focusedLayer.value)
 return index<0?0:index
})
const currentLayer=computed(()=>allLayers.value[layerIndex.value])
const layerActions=[
 {title:'置顶',delta:-Infinity,path:'M3 3h14M4 15l6-8 6 8z'},
 {title:'上移',delta:-1,path:'M4 14l6-8 6 8z'},
 {title:'下移',delta:1,path:'M4 6l6 8 6-8z'},
 {title:'置底',delta:Infinity,path:'M3 17h14M4 5l6 8 6-8z'},
]
function orderLayer(delta:number){
 if(currentLayer.value)shiftLayer(currentLayer.value.layer.id,Number.isFinite(delta)?delta:Math.sign(delta)*allLayers.value.length)
}
type LayerRow = ReturnType<typeof buildLayerRows>[number]
type TreeItem = { item: ObjectRow; depth: number; expandable: boolean }
type Row = {key:string; item:ObjectRow; depth:number; expandable?:boolean; layer?:never}
  | {key:string;layer:LayerRow;item?:never}
const idOf = (item: ObjectRow) => String(item.object.id)
const objectLayerForId = computed(() => new Map(allLayers.value.flatMap(layer =>
  layer.objects.map(item => [idOf(item), layer.layer.id] as const))))
const objectLabel = (item: ObjectRow) => names.value.get(idOf(item)) ?? '图元'
function states(item: ObjectRow): string[] {
  const o=item.object, labels:string[]=[]
  if(o.visible===false) labels.push('隐藏')
  if(o.locked===true) labels.push('锁定')
  if(!item.inspectable) labels.push('占位')
  else if(item.readonly) labels.push('只读')
  if(o.parentId) labels.push('子图元')
  if(bindingCount(o)) labels.push('绑定 '+bindingCount(o))
  if(actionCount(o)) labels.push('动作 '+actionCount(o))
  return labels
}
const objectTitle = (item: ObjectRow) => [objectLabel(item),typeLabel(item.object.type),...states(item)].join(' · ')
function toggleLayer(id: string, expand: boolean) {
  if (expandedLayers.value.has(id) === expand) return
  const next = new Set(expandedLayers.value)
  if (expand) next.add(id)
  else next.delete(id)
  expandedLayers.value = next
}

// Keep the tree in sibling drawing order, independent of how descendants are
// interleaved by the scene's flat z order. List mode keeps that original order.
const tree = computed(() => {
  const parents = new Map<string, string>()
  const layers = allLayers.value.map(layer => {
    const byId = new Map(layer.objects.map(item => [idOf(item), item]))
    const children = new Map<string, ObjectRow[]>()
    const roots: ObjectRow[] = []
    for (const item of layer.objects) {
      const id = idOf(item)
      const parent = item.object.parentId
      if (typeof parent !== 'string' || parent === id || byId.get(parent)?.object.type !== 'group') {
        roots.push(item)
        continue
      }
      parents.set(id, parent)
      const bucket = children.get(parent)
      if (bucket) bucket.push(item)
      else children.set(parent, [item])
    }
    const order: TreeItem[] = []
    const seen = new Set<string>()
    const append = (root: ObjectRow) => {
      const stack = [{ item: root, depth: 0 }]
      while (stack.length) {
        const { item, depth } = stack.pop()!
        const id = idOf(item)
        if (seen.has(id)) continue
        seen.add(id)
        const next = children.get(id) ?? []
        order.push({ item, depth, expandable: next.some(child => !seen.has(idOf(child))) })
        for (let index = next.length - 1; index >= 0; index--) {
          if (!seen.has(idOf(next[index]))) stack.push({ item: next[index], depth: depth + 1 })
        }
      }
    }
    for (const item of roots) append(item)
    // Keep malformed, cyclic source rows reachable rather than dropping them.
    for (const item of layer.objects) if (!seen.has(idOf(item))) {
      parents.delete(idOf(item))
      append(item)
    }
    return { layer, order }
  })
  return { byLayer: new Map(layers.map(row=>[row.layer.layer.id,row.order])), parents }
})
function ancestorIds(id: string): string[] {
  const result: string[] = []
  const seen = new Set([id])
  for (let parent = tree.value.parents.get(id); parent && !seen.has(parent); parent = tree.value.parents.get(parent)) {
    seen.add(parent)
    result.push(parent)
  }
  return result
}
function toggleGroup(id: string, expand: boolean) {
  if (queryActive.value || foldedGroups.value.has(id) === !expand) return
  const next = new Set(foldedGroups.value)
  if (expand) next.delete(id)
  else next.add(id)
  foldedGroups.value = next
}
const searchPath = computed(() => {
  if (!queryActive.value) return null
  const ids = matches.value.map(idOf)
  if (revealedId.value) ids.push(revealedId.value)
  const visible = addAncestors(ids)
  for (const id of ids) visible.add(id)
  return visible
})
const rows=computed<Row[]>(()=>{
  const result:Row[]=[]
  if(props.activeTab==='layers'){
    const path = searchPath.value
    for(const layer of allLayers.value){
      const id = layer.layer.id
      const order = path || expandedLayers.value.has(id) ? tree.value.byLayer.get(id) ?? [] : []
      if (path && !order.some(({ item }) => path.has(idOf(item)))) continue
      result.push({key:'l:'+id,layer})
      let hiddenBelow = Infinity
      for (const { item, depth, expandable } of order) {
        const id = idOf(item)
        if (path ? !path.has(id) : depth > hiddenBelow) continue
        result.push({key:'o:'+id, item, depth, expandable})
        hiddenBelow = !path && foldedGroups.value.has(id) ? depth : Infinity
      }
    }
  }else if(props.activeTab==='list'){
    for (const item of matches.value) result.push({key:'o:'+idOf(item), item, depth:item.depth})
    if (revealedId.value && !matches.value.some(item=>idOf(item)===revealedId.value)) {
      const item=objectRows.value.find(item=>idOf(item)===revealedId.value)
      if (item) result.unshift({key:'o:'+idOf(item),item,depth:item.depth})
    }
  }
  return result
})
const selectedLayers = computed(() => props.activeTab === 'layers'
  ? new Set(props.selectedIds.map(id => objectLayerForId.value.get(id)))
  : new Set<string>())
function addAncestors(ids: string[]): Set<string> {
  const result = new Set<string>()
  const parents = tree.value.parents
  for (const id of ids) {
    for (let parent = parents.get(id); parent && !result.has(parent); parent = parents.get(parent)) result.add(parent)
  }
  return result
}
const selectionAncestors = computed(() => props.activeTab === 'layers' && (queryActive.value || expandedLayers.value.size) ? addAncestors(props.selectedIds) : new Set<string>())
watch(() => props.screenId, () => { foldedGroups.value = new Set(); expandedLayers.value = new Set(); revealedId.value='' })
const windowed=computed(()=>rows.value.length>500)
const start=computed(()=>windowed.value?Math.max(0,Math.min(rows.value.length-1,Math.floor(scrollY.value/rowHeight))-8):0)
const end=computed(()=>windowed.value?Math.min(rows.value.length,start.value+Math.ceil(props.height/rowHeight)+18):rows.value.length)
const visibleRows=computed(()=>rows.value.slice(start.value,end.value))
function onScroll(event:Event){scrollY.value=(event.target as HTMLElement).scrollTop}
function scrollToRow(top:number){
  scrollY.value=Math.max(0,top)
  if(body.value)body.value.scrollTop=scrollY.value
}
watch(filterText,()=>{revealedId.value='';scrollToRow(0)})
function returnToSearch(){revealedId.value='';scrollToRow(0)}
watch([focusedLayer,layerIndex],()=>{
  if(!focusedLayer.value||props.activeTab!=='layers'||props.collapsed||!body.value)return
  const index=rows.value.findIndex(row=>row.key==='l:'+focusedLayer.value)
  if(index<0)return
  if(!windowed.value){
    body.value.querySelector<HTMLElement>('.layer-head.focused')?.scrollIntoView?.({block:'nearest'})
    return
  }
  const height=body.value.clientHeight||props.height
  if(index*rowHeight<scrollY.value||(index+1)*rowHeight>scrollY.value+height)
    scrollToRow(index*rowHeight-height/2)
},{flush:'post'})
const lastSelected=computed(()=>props.selectedIds.at(-1)??'')
const selectionFiltered=computed(()=>!!lastSelected.value && queryActive.value && !matches.value.some(item=>idOf(item)===lastSelected.value))
let revealTicket=0
async function revealSelection(explicit=false){
  const ticket=++revealTicket
  const {activeTab:tab,collapsed}=props
  const last=lastSelected.value
  if(!last||collapsed||(tab!=='list'&&tab!=='layers'))return
  if(selectionFiltered.value){
    // A new selection elsewhere must not erase the operator's current search.
    if(!explicit)return
    revealedId.value=last
  }
  if(tab==='layers'){
    const layer=objectLayerForId.value.get(last)
    if(layer)toggleLayer(layer,true)
    const folded=ancestorIds(last).filter(id=>foldedGroups.value.has(id))
    if(folded.length){
      const next=new Set(foldedGroups.value)
      for(const id of folded)next.delete(id)
      foldedGroups.value=next
    }
  }
  await nextTick()
  if(ticket!==revealTicket||tab!==props.activeTab||last!==lastSelected.value||props.collapsed||!body.value)return
  const index=rows.value.findIndex(row=>row.item?.object.id===last)
  if(index<0)return
  const height=body.value.clientHeight||props.height
  if(windowed.value){
    if(index*rowHeight<scrollY.value||(index+1)*rowHeight>scrollY.value+height)
      scrollToRow(index*rowHeight-height/2+rowHeight/2)
  }else{
    const target=Array.from(body.value.querySelectorAll?.<HTMLElement>('.object-row.active')??[]).find(node=>node.dataset.objectId===last)
    target?.scrollIntoView?.({block:'nearest'})
  }
}
watch(()=>[props.activeTab,props.selectedIds,props.collapsed] as const,([tab],previous)=>{
  if(tab!==previous?.[0])scrollToRow(0)
  if(revealedId.value!==lastSelected.value)revealedId.value=''
  void revealSelection()
},{flush:'post'})
const selectedSet = computed(() => new Set(props.selectedIds))
const placeholders = computed(() => scenePlaceholders(props.scene))
const importDiagnostics = ref<ImportDiagnostic[]>([])
const importDiagnosticsError = ref('')
const importDiagnosticsNotice = ref('')
const importDiagnosticsLoaded = ref(false)
const importDiagnosticsLoading = ref(false)
const importDiagnosticsAppending = ref(false)
const importDiagnosticsHasMore = ref(false)
const importDiagnosticsCursor = ref('')
const diagnosticPage = ref(1)
const DIAGNOSTIC_PAGE_SIZE = 25
const diagnosticPages = computed(() => Math.max(1, Math.ceil(importDiagnostics.value.length / DIAGNOSTIC_PAGE_SIZE)))
const expandedDiagnostics = ref(new Set<string>())
const diagnosticRows = computed(() => {
  const start = (diagnosticPage.value - 1) * DIAGNOSTIC_PAGE_SIZE
  return importDiagnostics.value.slice(start, start + DIAGNOSTIC_PAGE_SIZE).map((item, offset) => ({
    item, index: start + offset, details: diagnosticDetails(item), sourceID: diagnosticSourceID(item),
    target: diagnosticTargets(props.scene, item),
  }))
})
let diagnosticRequest = 0
let diagnosticController: AbortController | undefined
const diagnosticCursors = new Set<string>()

function cancelDiagnosticRequest() {
  diagnosticRequest++
  diagnosticController?.abort()
  diagnosticController = undefined
  importDiagnosticsLoading.value = false
  importDiagnosticsAppending.value = false
}
function cancelImportDiagnostics() {
  if (!importDiagnosticsLoading.value) return
  cancelDiagnosticRequest()
  importDiagnosticsNotice.value = importDiagnosticsLoaded.value ? '已取消继续读取，已加载记录保留。' : '已取消读取，可刷新重试。'
}
function resetImportDiagnostics() {
  importDiagnostics.value = []
  importDiagnosticsLoaded.value = false
  importDiagnosticsError.value = ''
  importDiagnosticsNotice.value = ''
  importDiagnosticsHasMore.value = false
  importDiagnosticsCursor.value = ''
  diagnosticCursors.clear()
  diagnosticPage.value = 1
  expandedDiagnostics.value = new Set()
}
watch(() => [props.activeTab, props.screenId, props.collapsed] as const, ([tab, screen], previous) => {
  cancelDiagnosticRequest()
  if (screen !== previous?.[1]) resetImportDiagnostics()
  if (tab === 'diagnostics' && !props.collapsed && screen) void loadImportDiagnostics()
}, { immediate: true })
onBeforeUnmount(cancelDiagnosticRequest)

async function loadImportDiagnostics(append = false) {
  const screen = props.screenId
  if (!screen || importDiagnosticsLoading.value || (append && (!importDiagnosticsLoaded.value || !importDiagnosticsHasMore.value || !importDiagnosticsCursor.value))) return
  const cursor = append ? importDiagnosticsCursor.value : ''
  cancelDiagnosticRequest()
  const current = diagnosticRequest
  const controller = new AbortController()
  diagnosticController = controller
  if (!append) resetImportDiagnostics()
  importDiagnosticsError.value = ''
  importDiagnosticsNotice.value = ''
  importDiagnosticsLoading.value = true
  importDiagnosticsAppending.value = append
  try {
    const query = '?limit=200' + (cursor ? '&before=' + encodeURIComponent(cursor) : '')
    const response = await request<unknown>(`/screens/${encodeURIComponent(screen)}/import-diagnostics${query}`, 'GET', undefined, controller.signal)
    if (current !== diagnosticRequest || controller.signal.aborted || screen !== props.screenId) return
    const page = readImportDiagnostics(response)
    if (!page || (page.nextCursor && diagnosticCursors.has(page.nextCursor))) throw Error('导入诊断分页响应无效，请重新读取')
    const previousCount = importDiagnostics.value.length
    const wasLastPage = diagnosticPage.value === diagnosticPages.value
    const existing = new Set(importDiagnostics.value.map(item => item.id))
    const additions = page.items.filter(item => !existing.has(item.id))
    importDiagnostics.value = append ? [...importDiagnostics.value, ...additions] : page.items
    importDiagnosticsHasMore.value = page.hasMore
    importDiagnosticsCursor.value = page.nextCursor
    if (page.nextCursor) diagnosticCursors.add(page.nextCursor)
    importDiagnosticsLoaded.value = true
    if (append && wasLastPage && additions.length) {
      diagnosticPage.value = Math.floor(previousCount / DIAGNOSTIC_PAGE_SIZE) + 1
      expandedDiagnostics.value = new Set()
    }
  } catch (e) {
    if (current !== diagnosticRequest || controller.signal.aborted) return
    importDiagnosticsError.value = e instanceof Error ? e.message : '读取导入诊断失败'
  } finally {
    if (current === diagnosticRequest) {
      importDiagnosticsLoading.value = false
      importDiagnosticsAppending.value = false
      diagnosticController = undefined
    }
  }
}

function locateDiagnostic(item: ImportDiagnostic, targetID?: string) {
  const targets = diagnosticTargets(props.scene, item)
  const id = targetID ?? (targets.ids.length === 1 ? targets.ids[0] : '')
  if (id && targets.ids.includes(id)) emit('select-object', id)
}
function toggleDiagnostic(id: string, event: Event) {
  const expanded = new Set(expandedDiagnostics.value)
  if ((event.target as HTMLDetailsElement).open) expanded.add(id)
  else expanded.delete(id)
  expandedDiagnostics.value = expanded
}
function changeDiagnosticPage(delta: number) {
  diagnosticPage.value = Math.max(1, Math.min(diagnosticPages.value, diagnosticPage.value + delta))
  expandedDiagnostics.value = new Set()
}

function selectTab(tab: BottomTab) { emit('update:tab', tab) }
function toggleCollapse() { emit('toggle-collapse') }
function selectObject(id: string,event?: MouseEvent) { emit('select-object', id, !!(event?.ctrlKey||event?.metaKey||event?.shiftKey)) }
function setLayerVisible(id: string, visible: boolean) { emit('set-layer-visible', id, visible) }
function setLayerLocked(id: string, locked: boolean) { emit('set-layer-locked', id, locked) }
function shiftLayer(id: string, delta: number) { emit('shift-layer', id, delta) }
function locate(point: { x: number; y: number }) { emit('locate', point) }
</script>

<template>
  <div class="right-bottom" :class="{collapsed:collapsed}" :style="{height:height+'px'}">
    <div class="tabs bottom-tabs" role="tablist" aria-label="列表、图层与鹰眼">
      <button v-for="tab in bottomTabs" :key="tab.key" type="button" role="tab" :class="{active:activeTab===tab.key}" :aria-selected="activeTab===tab.key" @click="selectTab(tab.key)">{{tab.label}}</button>
      <button type="button" class="panel-collapse" :title="collapsed?'展开下部面板':'折叠下部面板'" :aria-label="collapsed?'展开下部面板':'折叠下部面板'" @click="toggleCollapse()"><svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path :d="collapsed?'M3 10l5-5 5 5':'M3 6l5 5 5-5'" fill="none" stroke="currentColor"/></svg></button>
    </div>
    <div v-if="!collapsed&&(activeTab==='list'||activeTab==='layers')" class="object-filter">
      <input type="search" placeholder="查找名称、文字、图层或 ID" aria-label="查找图元" v-model="filterText">
      <span>{{matches.length}} 项</span>
      <button v-if="lastSelected" type="button" class="text-button locate-selection"
              :title="selectionFiltered?'暂时显示所选图元，不清除筛选':'定位所选图元'" @click="revealSelection(true)">定位所选</button>
      <button v-if="revealedId" type="button" class="text-button" @click="returnToSearch">返回筛选</button>
      <button v-if="activeTab==='list'" class="find-tool" type="button" aria-label="查找与替换" title="查找与替换" :disabled="pending" @click="emit('find')">
       <svg viewBox="0 0 20 20"><path d="M2 3h5v5H2zM2 12h5v5H2zM10 4h8m-8 3h6m-6 6h8m-8 3h6"/></svg>
      </button>
    </div>
    <div v-if="!collapsed&&activeTab==='layers'" class="layer-columns"><span>名称</span><span>可见</span><span>可选中</span><span>可移动</span><span>可编辑</span></div>
    <div v-if="!collapsed&&activeTab==='layers'" class="layer-actions">
      <button type="button" title="添加" aria-label="添加图层" :disabled="pending" @click="emit('add-layer')"><svg viewBox="0 0 20 20"><path d="M3 3h14v14H8l-5-5zM3 12h5v5"/></svg></button>
      <button type="button" title="删除空图层" aria-label="删除空图层" :disabled="pending||allLayers.length<2||!!currentLayer?.objects.length" @click="currentLayer&&emit('remove-layer',currentLayer.layer.id)"><svg viewBox="0 0 20 20"><path d="M2 5h16M7 5V3h6v2M5 5v13h10V5M8 8v7m4-7v7"/></svg></button>
      <span style="flex:1"></span>
      <button v-for="action in layerActions" :key="action.title" type="button" :title="action.title" :aria-label="'图层'+action.title"
        :disabled="pending||(action.delta<0?layerIndex===0:layerIndex===allLayers.length-1)" @click="orderLayer(action.delta)">
        <svg viewBox="0 0 20 20"><path :d="action.path"/></svg>
      </button>
    </div>
    <div v-if="!collapsed" ref="body" class="bottom-body" @scroll="onScroll">
      <template v-if="activeTab==='list'||activeTab==='layers'">
        <ul v-if="rows.length" class="object-list" :class="{'layer-objects':activeTab==='layers',windowed}"
            :style="{paddingTop:start*rowHeight+'px',paddingBottom:(rows.length-end)*rowHeight+'px'}">
          <li v-for="row in visibleRows" :key="row.key" :class="{'tree-object':activeTab==='layers' && row.item}">
            <header v-if="row.layer" class="layer-head" :class="{linked:selectedLayers.has(row.layer.layer.id),focused:currentLayer?.layer.id===row.layer.layer.id}" @click="focusedLayer=row.layer.layer.id">
              <span class="layer-title">
                <button v-if="row.layer.objects.length" type="button" class="tree-disclosure"
                  :disabled="queryActive" :aria-expanded="queryActive || expandedLayers.has(row.layer.layer.id)"
                  :aria-label="(queryActive || expandedLayers.has(row.layer.layer.id)?'折叠':'展开')+'图层 '+(row.layer.layer.name||row.layer.layer.id)"
                  @click.stop="toggleLayer(row.layer.layer.id,!expandedLayers.has(row.layer.layer.id))">{{queryActive || expandedLayers.has(row.layer.layer.id)?'▾':'▸'}}</button>
                <button class="layer-name" type="button" :title="row.layer.layer.id" :aria-pressed="currentLayer?.layer.id===row.layer.layer.id">{{row.layer.layer.name||row.layer.layer.id}}</button>
              </span>
              <input type="checkbox" aria-label="可见" :checked="row.layer.layer.visible!==false" :disabled="pending" @change="setLayerVisible(row.layer.layer.id, ($event.target as HTMLInputElement).checked)">
              <input v-for="key in (['selectable','movable'] as const)" :key="key" type="checkbox" :aria-label="key==='selectable'?'可选中':'可移动'" :checked="row.layer.layer[key]!==false" :disabled="pending" @change="emit('layer-option',row.layer.layer.id,key,($event.target as HTMLInputElement).checked)">
              <input type="checkbox" aria-label="可编辑" :checked="row.layer.layer.locked!==true" :disabled="pending" @change="setLayerLocked(row.layer.layer.id,!($event.target as HTMLInputElement).checked)">
            </header>
            <template v-else>
              <span v-if="activeTab==='layers'" class="tree-indent" :style="{width:Math.min(row.depth*8,32)+'px'}" aria-hidden="true"></span>
              <button v-if="activeTab==='layers' && row.expandable" type="button" class="tree-disclosure"
                :aria-label="(foldedGroups.has(String(row.item.object.id)) && !queryActive?'展开组合 ':'折叠组合 ')+String(row.item.object.name||row.item.object.id)"
                :aria-expanded="queryActive || !foldedGroups.has(String(row.item.object.id))"
                :disabled="queryActive"
                @click="toggleGroup(String(row.item.object.id),foldedGroups.has(String(row.item.object.id)))"
                @keydown.left.prevent="toggleGroup(String(row.item.object.id),false)"
                @keydown.right.prevent="toggleGroup(String(row.item.object.id),true)">
                <span aria-hidden="true">{{queryActive || !foldedGroups.has(String(row.item.object.id))?'▾':'▸'}}</span>
              </button>
              <span v-else-if="activeTab==='layers'" class="tree-disclosure-spacer" aria-hidden="true"></span>
            <button type="button" :aria-pressed="selectedSet.has(String(row.item.object.id))" class="object-row" :class="{active:selectedSet.has(String(row.item.object.id)), 'contains-selection':selectionAncestors.has(String(row.item.object.id))}" :data-object-id="String(row.item.object.id)" :title="objectTitle(row.item)" :aria-label="objectTitle(row.item)" @click="selectObject(String(row.item.object.id),$event)">
              <span class="object-indent" :style="{paddingLeft:(activeTab==='list'?Math.min(row.depth*10,28):0)+'px'}" aria-hidden="true"></span>
              <span class="object-name" :title="objectLabel(row.item)">{{objectLabel(row.item)}}</span>
              <span class="object-kind" :data-type="row.item.object.type" aria-hidden="true"></span>
              <span v-if="states(row.item).length" class="object-states" aria-hidden="true">
                <span class="tag">{{states(row.item)[0]}}</span><span v-if="states(row.item).length>1" class="tag">+{{states(row.item).length-1}}</span>
              </span>
            </button>
            </template>
          </li>
        </ul>
        <p v-else class="empty">{{filterText?'没有匹配的图元。':'画面尚无图元。'}}</p>
      </template>
      <template v-else-if="activeTab==='diagnostics'">
        <div class="diagnostics-pane">
          <section>
            <header class="diag-head"><strong>画面诊断</strong><span class="sub">占位图元 {{placeholders.length}} 项</span></header>
            <p v-if="!placeholders.length" class="sub">画面中没有标记为占位的图元；导入完整性请核对下方诊断。</p>
            <ul v-else class="diag-list">
              <li v-for="item in placeholders" :key="String(item.id)">
                <span class="tag warn">占位</span>
                <span>{{names.get(String(item.id)) ?? '占位图元'}}</span>
                <span class="sub">{{item.reason}}</span>
                <button type="button" class="text-button" @click="selectObject(String(item.id))">定位</button>
              </li>
            </ul>
          </section>
          <section>
            <header class="diag-head"><strong>导入诊断</strong><button type="button" class="text-button" :disabled="importDiagnosticsLoading||!screenId" @click="loadImportDiagnostics()">刷新</button><button v-if="importDiagnosticsLoading" type="button" class="text-button" @click="cancelImportDiagnostics">取消读取</button></header>
            <p v-if="importDiagnosticsError" class="alert error" role="alert">{{ importDiagnosticsError }}</p>
            <p v-if="importDiagnosticsLoading" class="sub" role="status">{{importDiagnosticsAppending?'正在读取更多诊断…':'正在读取导入诊断…'}}</p>
            <p v-else-if="importDiagnosticsNotice" class="sub" role="status">{{importDiagnosticsNotice}}</p>
            <p v-else-if="!importDiagnosticsLoaded&&!importDiagnosticsError" class="sub">尚未读取。</p>
            <p v-if="importDiagnosticsLoaded&&!importDiagnosticsLoading&&!importDiagnosticsError&&!importDiagnostics.length" class="sub">该画面没有导入诊断记录。</p>
            <template v-if="importDiagnostics.length">
             <ul class="diag-list">
              <li v-for="row in diagnosticRows" :key="row.item.id" class="diag-import-row" :data-diagnostic-index="row.index">
                <div class="diag-line">
                 <span class="tag" :class="row.item.severity==='error' ? 'warn' : ''">{{row.item.severity}}</span>
                 <span class="mono">{{row.item.code}}</span>
                 <span class="diag-msg" :title="row.item.message">{{row.item.message}}</span>
                 <button v-if="row.target.ids.length===1" type="button" class="text-button" @click="locateDiagnostic(row.item)">定位</button>
                </div>
                <details class="diag-details" :open="expandedDiagnostics.has(row.item.id)" @toggle="toggleDiagnostic(row.item.id,$event)">
                 <summary>来源与详情</summary>
                 <div v-if="expandedDiagnostics.has(row.item.id)" class="diag-detail-body">
                  <p>{{row.item.message}}</p>
                  <dl>
                   <dt>导入批次</dt><dd class="mono">{{row.item.batchId}}</dd>
                   <template v-if="row.sourceID!==''"><dt>源对象编号</dt><dd class="mono">{{row.sourceID}}</dd></template>
                   <template v-if="typeof row.details.sourcePath==='string'"><dt>源对象路径</dt><dd class="mono">{{row.details.sourcePath}}</dd></template>
                   <template v-if="typeof row.details.sourceEndOffset==='number'"><dt>源对象结束偏移（字节）</dt><dd class="mono">{{row.details.sourceEndOffset}}</dd></template>
                  </dl>
                  <p v-if="row.target.notice" class="sub diag-locate-notice">{{row.target.notice}}</p>
                  <div v-if="row.target.ids.length>1" class="diag-targets">
                   <button v-for="id in row.target.ids" :key="id" type="button" class="text-button" :aria-label="'定位 '+(names.get(id)??'来源图元')" @click="locateDiagnostic(row.item,id)">{{names.get(id)??'来源图元'}}</button>
                  </div>
                  <p v-if="row.details.executable===false" class="sub">未转换参数仅供核对，不会执行。</p>
                  <pre class="diag-json">{{diagnosticJSON(row.item)}}</pre>
                 </div>
                </details>
              </li>
             </ul>
             <nav v-if="diagnosticPages>1" class="diag-pagination" aria-label="导入诊断分页">
              <button type="button" class="text-button" :disabled="diagnosticPage<=1" @click="changeDiagnosticPage(-1)">上一页诊断</button>
              <span class="sub">{{diagnosticPage}} / {{diagnosticPages}} 页 · {{importDiagnostics.length}} 条</span>
              <button type="button" class="text-button" :disabled="diagnosticPage>=diagnosticPages" @click="changeDiagnosticPage(1)">下一页诊断</button>
             </nav>
            </template>
            <div v-if="importDiagnosticsLoaded" class="diag-continuation">
             <span class="sub">已读取 {{importDiagnostics.length}} 条<template v-if="importDiagnosticsHasMore">，仍有更多记录。</template><template v-else>，已到查询末尾；刷新可读取新记录。</template></span>
             <button v-if="importDiagnosticsHasMore" type="button" class="text-button" :disabled="importDiagnosticsLoading" @click="loadImportDiagnostics(true)">加载更多诊断</button>
            </div>
          </section>
        </div>
      </template>
      <template v-else>
        <div class="minimap-pane">
          <SceneMinimap :workspace-size="workspaceSize" :scene="scene" :view="minimapView" :max-width="320" :max-height="Math.max(80,height-62)" interactive label="画面鹰眼预览" @locate="locate($event)"/>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
/* 底部面板 */
.right-bottom{flex:none;height:208px;display:flex;flex-direction:column;min-height:0;border-top:1px solid var(--c-line-strong);background:var(--c-panel)}
.bottom-tabs{flex:none;padding:0 4px;display:flex;align-items:center}
.diagnostics-pane{display:flex;flex-direction:column;gap:10px;padding:8px 10px;overflow:auto}
.diag-head{display:flex;align-items:center;gap:8px;font-size:12.5px}
.diag-list{list-style:none;margin:4px 0 0;padding:0;display:flex;flex-direction:column;gap:4px}
.diag-list li{display:flex;align-items:center;gap:8px;font-size:12px;padding:3px 6px;background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius)}
.diag-list li.diag-import-row{display:block}
.diag-line{display:flex;align-items:center;gap:8px;min-width:0}
.diag-details{margin-top:4px}
.diag-details summary{cursor:pointer;color:var(--c-text-2);font-size:11px}
.diag-detail-body{padding:6px 0;overflow-wrap:anywhere}
.diag-detail-body p{margin:3px 0;white-space:pre-wrap}
.diag-detail-body dl{display:grid;grid-template-columns:minmax(80px,auto) minmax(0,1fr);gap:3px 6px;margin:5px 0}
.diag-detail-body dd{margin:0;white-space:pre-wrap}
.diag-json{margin:6px 0 0;max-height:260px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;font:11px 'Cascadia Mono',Consolas,monospace;color:var(--c-text-2)}
.diag-targets{display:flex;flex-direction:column;align-items:flex-start;gap:4px}
.diag-targets button{overflow-wrap:anywhere;max-width:100%;text-align:left}
.diag-continuation{display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-top:6px}
.diag-pagination{display:flex;align-items:center;gap:6px;flex-wrap:wrap;margin-top:6px}
.diag-msg{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.bottom-tabs button{padding:7px 10px;font-size:12px}
.bottom-tabs .panel-collapse{margin-left:auto}
.bottom-body{flex:1;min-height:0;overflow:auto;padding:6px 8px}
.object-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:1px}
.object-row{display:flex;align-items:center;gap:5px;width:100%;min-width:0;padding:4px 5px;border:0;border-radius:var(--radius);background:transparent;color:var(--c-text-2);font-size:12px;text-align:left}
.object-row:hover{background:var(--c-panel-2)}
.object-row.active{background:var(--c-primary-soft);color:var(--c-primary-active)}
.object-indent{display:inline-block;flex:none}
.object-states{display:flex;flex:none;align-items:center;gap:2px;white-space:nowrap}.object-states .tag{white-space:nowrap;line-height:1.15;padding-inline:4px}
.layer-list{display:flex;flex-direction:column;gap:6px}
.layer-card{border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel)}
.layer-head{display:flex;align-items:center;gap:5px;flex-wrap:wrap;padding:5px 6px;background:var(--c-panel-2);border-bottom:1px solid var(--c-line)}
.layer-name{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:11px}
.check{display:inline-flex;align-items:center;gap:3px;font-size:11px;color:var(--c-text-2);white-space:nowrap}
.layer-head .text-button{font-size:11px;padding:0 3px}
.layer-objects{padding:3px}
.tree-object{display:flex;align-items:center}
.tree-indent,.tree-disclosure-spacer{flex:none}
.tree-disclosure,.tree-disclosure-spacer{width:23px;flex:none}
.tree-disclosure{border:0;background:transparent;color:var(--c-text-2);padding:0;height:26px}
.tree-disclosure:hover:not(:disabled){background:var(--c-primary-soft);color:var(--c-primary-active)}
.object-row.contains-selection:not(.active){box-shadow:inset 2px 0 var(--c-primary)}
.layer-empty{padding:6px}
.minimap-pane{display:flex;flex-direction:column;align-items:center;gap:6px;padding:2px 0}
.minimap-pane .sub{text-align:center}
.panel-collapse{border:1px solid transparent;background:transparent;color:var(--c-muted);padding:3px 6px;border-radius:var(--radius);margin-left:auto;font-size:12px;line-height:1;flex:none}
.panel-collapse:hover{background:var(--c-primary-soft);color:var(--c-primary-active)}
button:focus-visible,summary:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
.right-bottom{max-height:52vh}
.locate-selection{flex:none;white-space:nowrap;padding:3px 4px;font-size:11.5px}
.object-filter{display:flex;align-items:center;gap:8px;padding:4px 8px;color:var(--c-muted);font-size:12px;border-bottom:1px solid var(--c-line)}
.object-filter input{flex:1;min-width:0;height:26px;min-height:26px;padding:0 7px}
.object-list.windowed{gap:0}
.windowed>li{height:32px;flex:none}
.object-row{height:30px}
.layer-head{flex-wrap:nowrap;padding:2px 4px;white-space:nowrap}
.layer-head.linked{box-shadow:inset 3px 0 var(--c-primary);background:var(--c-primary-soft)}
.layer-head .check,.layer-head .text-button{font-size:11px;flex:none;padding:2px}
.object-filter{order:3;border:0;border-top:1px solid var(--c-line);padding:4px}
.bottom-body:has(.object-list){padding:0}
.object-kind{display:flex;align-items:center;gap:4px;flex:none}
.object-kind::before{content:'';height:10px;width:12px;border:1px solid var(--c-muted);background:var(--c-line)}
.object-kind[data-type=text]::before{content:'A';line-height:10px;border:0;background:none;text-align:center}
.object-kind[data-type=ellipse]::before{border-radius:50%}
.object-name{flex:1 1 auto;min-width:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.right-bottom{container-type:inline-size}
@container(max-width:270px){.object-kind{font-size:0;gap:0}.object-row{gap:3px}.object-filter{gap:4px}.object-filter>span{white-space:nowrap}}
.layer-columns,.layer-head{display:grid;grid-template-columns:minmax(0,1fr) 40px 40px 30px 30px;align-items:center;gap:2px;padding:0 6px;font-size:12px}
.layer-columns{height:28px;flex:none;background:var(--c-panel-2);text-align:center;border-bottom:1px solid var(--c-line)}
.layer-columns span:first-child{text-align:left}
.layer-columns span:last-child{grid-column:span 2}
.layer-head .check{justify-content:center;margin:0}
.layer-head .text-button{padding:0}

.minimap-pane :deep(.minimap){max-width:100%}
 .layer-columns,.layer-head{grid-template-columns:minmax(0,1fr) repeat(4,clamp(28px,15%,50px));gap:0;padding:0 4px;height:30px;text-align:center}
.layer-columns span:last-child{grid-column:auto}
.layer-columns span,.layer-head>*{justify-self:center}
.layer-head input{width:14px;height:14px;margin:0;accent-color:var(--c-primary);cursor:pointer}
.layer-head.focused{background:var(--c-primary-soft)}
.layer-title{display:flex;align-items:center;gap:2px;min-width:0;max-width:100%;justify-self:stretch}
.layer-head .layer-name{border:0;background:none;max-width:100%;overflow:hidden;text-overflow:ellipsis;font:inherit}
.layer-actions{order:4;display:flex;align-items:center;padding:2px 4px;border-top:1px solid var(--c-line)}
.layer-actions button,.find-tool{display:grid;place-items:center;width:24px;height:26px;padding:0;background:none;border:0;color:var(--c-text)}
.layer-actions button:enabled:hover,.find-tool:hover{background:var(--c-primary-soft);color:var(--c-primary-active)}
.layer-actions button:disabled{opacity:.35}
.layer-actions svg,.find-tool svg{width:17px;height:17px;fill:none;stroke:currentColor;stroke-width:1.2}
.bottom-tabs.tabs{padding:0;gap:0;background:var(--c-nav)}
.bottom-tabs.tabs button[role=tab]{flex:1;border:none;margin:0;height:32px;border-radius:0;background:transparent;color:var(--ui-chrome)}
.bottom-tabs.tabs button.active{background:var(--c-primary);color:var(--ui-on-accent)}
.bottom-tabs.tabs .panel-collapse{color:var(--ui-chrome)}
</style>
