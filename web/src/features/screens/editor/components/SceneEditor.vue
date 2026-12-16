<script setup lang="ts">
import { resolveObjectRenames } from '../editorObjectNames'
import {inject,type ShallowRef,computed,nextTick,onBeforeUnmount,onMounted,ref,shallowRef,toRaw,watch,type CSSProperties} from 'vue'
import {pipeStrokes} from '../../../../shared/scene/model/polylineStyle'
import {Leafer,Group,Rect,Ellipse,Text,Line as LeaferLine,Image as LeaferImage,PointerEvent as LeaferPointerEvent,DragEvent as LeaferDragEvent} from 'leafer-ui'
import {alignObjectToCanvas,isDeleteShortcut,moveLayerOrder,objectPivotPoint,moveObjectPivot,pointerRotation,resetObjectPivot,resizeHandlePosition,resizeRotatedObject,rotationHandlePosition,scaleSelection,selectionBounds,setLayerFlag,setObjectFlag,toggleSelection,translateObjectBy} from '../editorOperations'
import {equalSpacing,type DistributionAxis} from '../editorDistribution'
import {planShapePreset,type ShapePreset} from '../shapePresets'
import {planPolylineAppend} from '../../../../shared/scene/model/scenePolyline'
import {groupObjects,ungroupIssue,ungroupObject} from '../../../../shared/scene/model/sceneGroup'
import {bezierHandlePositions,planArrowAppend,planComponentAppend,planCurveAppend,moveBezierPoint} from '../../../../shared/scene/model/sceneComponents'
import { SCENE_OBJECT_LIMIT } from '../../../../shared/scene/model/sceneLimits'
import {planObjectDepthMove} from '../editorDepthOrdering'
import {gridSnapDelta} from '../editorGridSnap'
import {createWheelZoom} from '../../../../shared/scene/renderer/wheelZoom'
import {rasterWindow,canvasPixelRatio,clampZoom,dragScroll,zoomStep} from '../../../../shared/scene/model/sceneViewport'
import {createEditorSelection} from '../editorSelection'
import {planEditorStructuralCommand} from '../editorStructuralCommand'
import {createEditorCanvasRegistry,reconcileEditorCanvas} from '../editorRetainedCanvas'
import {createPanelResizeInteraction} from '../editorPanelResizeInteraction'
import {syncNodeOrder} from '../../../../shared/scene/renderer/nodeOrder'
import {editorAffineLeafFrame,editorNodeSpec,type EditorNodeSpec} from '../editorNode'
import {watchSceneFonts} from '../../../../shared/scene/model/sceneFont'
import {createEditorToolLayer,toolPalette} from '../editorToolLayer'
import PlacementOverlay from './PlacementOverlay.vue'
import {contentBounds} from '../../../../shared/scene/model/contentBounds'
import {flatPrimitivesStayInCanvas} from '../editorWorkspaceFastBounds'
import {compileScene} from '../../../../shared/scene/model/compileScene'
import {preparePlacement,placeItems,type Placement} from '../editorPlacement'
import InlineCanvasText from './InlineCanvasText.vue'
import OrthogonalPipeTool from './OrthogonalPipeTool.vue'
import {buildPipePortIndex,pipePortPointInScene} from '../pipePorts'
import {directPathGeometry,orthogonalPipePathGeometry} from '../../../../shared/scene/model/orthogonalPipe'
import {createPipeTopology,indexPipeTopology,pipeRenderingChanged,reconcilePipe,type AnchoredPipeWaypoint} from '../pipeTopology'
import EditorRuler from '../../../../components/editor/EditorRuler.vue'
import EditorAlerts from '../../../../components/editor/EditorAlerts.vue'
import EditorBottomPanel from '../../../../components/editor/EditorBottomPanel.vue'
import {PIPE_FLOW_RATE_MIN,PIPE_FLOW_RATE_MAX,readPipeFlowAppearance,type PipeFlowAppearance} from '../../../../shared/scene/model/pipeFlow'
import DrawingBindingAudit from '../bindings/DrawingBindingAudit.vue'
import EditorInspector from '../../../../components/editor/EditorInspector.vue'
import EditorFind from './EditorFind.vue'
import AppModal from '../../../../components/ui/AppModal.vue'
import {forkEditorDraft} from '../editorDraftClone'
import EditorLeftPanel from '../../../../components/editor/EditorLeftPanel.vue'
import EditorStatusBar from '../../../../components/editor/EditorStatusBar.vue'
import EditorToolbar from '../../../../components/editor/EditorToolbar.vue'
import {buildEditorPresetAppend,planAssetImageAppend} from '../../../../components/editor/editorPresets'
import {createEditorSceneLookup,deletableSelectionIDs,editorObjectsByIds,objectLayer,editableLayer as layerEditable,mgpCanvasSelectionTarget,mgpGroupMoveMembers,objectContainer,objectDisplayBox,objectEditable,objectPropertiesEditable,objectReadonly,objectReadonlyReasons,objectSelectable,parentChain,planWorldObjectTranslation,scenePlaceholders,sceneSelectionBoxes,withEditorSceneLookup} from '../editorCapabilities'
import {applyEditorInput,batchTargets} from '../editorInputRules'
import {type SceneHistoryChange,commitObjectChanges,commitSceneHistory,commitCanvasHistory,planCanvasHistory,commitLayerChanges,planLayerHistory,projectAppendSnapshot,projectPropertySnapshot,onlyRowNeutralTranslations,projectRemovalSnapshot,projectStructuralSnapshot,stepEditorSceneHistory,type SceneHistoryCommand} from '../editorHistory'
import {planReusableTemplateInsert,type ComponentTemplateDetail} from '../reusableTemplates'
import {createEditorClipboard,planEditorClipboardPaste} from '../editorClipboard'
import {sceneObjectAABB,objectsInLasso as collectObjectsInLasso,objectsInMarquee as collectObjectsInMarquee,pointHitsSceneObject as pointHitsObjectInScene,scenePointFromClient as scenePointAt} from '../editorGeometry'
import {DEFAULT_LAYOUT,RAIL_WIDTH,windowWidthSafe,fitLayoutToWindow,loadStoredLayout,persistLayout,resetPanelValue,type PanelLayout,type ResizeKind} from '../editorLayout'
import {record,num,layerOrderMap} from '../editorSceneModel'
import {editorTextOptions} from '../editorShapePresentation'
import {CANVAS_MAX_SIZE,applyCanvasSettings as applySceneCanvasSettings,canvasBackgroundFill,canvasSettingsDraft,normalizeCanvasColor,normalizeCanvasDimension,validateCanvasSettings,type CanvasSettingsDraft} from '../editorCanvasSettings'
import {expandedSide,anchorFromViewport,centerScroll as centerScrollTarget,fitZoom,minimapView as computeMinimapView} from '../editorViewport'
import type { EditorBlueprint, Folder } from '../../types'

const props=withDefaults(defineProps<{notice?:string;scene:unknown;pendingKeys:string[];screenId?:string;screens?:Array<Pick<EditorBlueprint,'id'|'name'>&Partial<EditorBlueprint>>;folders?:Folder[];screenName?:string;screenVersion?:number;saveDisabled?:boolean;previewDisabled?:boolean;bindingDisabled?:boolean;auditDirty?:boolean}>(),{screens:()=>[],screenName:'',screenVersion:0,bindingDisabled:false})
const emit=defineEmits<{change:[scene:unknown, appliedInput:string]; 'selection-change':[ids:string[]]; 'open-advanced':[kind:'binding'|'navigation']; 'open-screen':[id:string]; 'import-file':[file:File]; 'binding-saved':[value:{screenId:string;versionId:string;screenVersion:number}]; 'binding-uncertain':[id:string]; 'binding-busy':[value:boolean]; 'save-shortcut':[];'preview-shortcut':[]}>()
type Obj=Record<string,any>
type LeftTab='blueprints'|'icons'|'gallery'|'components'|'resources'|'points'
type InspectorTab='style'|'animation'|'interaction'|'binding'
type BindingShortcut={point?:import('../../../../shared/api/client').Point;property:import('../../../../components/editor/PropertyBindingDialog.vue').EditableProperty;operator?:string}
type BottomTab='list'|'layers'|'minimap'|'diagnostics'
const host=ref<HTMLElement|null>(null), scene=ref<Obj|null>(null), error=ref('')
const undoStack=ref<SceneHistoryCommand[]>([]),redoStack=ref<SceneHistoryCommand[]>([]),historyNotice=ref(''),clipboard=ref('')
const inlineText=shallowRef<{id:string;document:Obj;initial:string;placement:CSSProperties}|null>(null)
let checkpoint:string|undefined='',lastEmitted:object|undefined
const toolLayer=createEditorToolLayer()
let leafer:Leafer|undefined, selectionOverlayShapes:any[]=[]
type DrawnPosition={shape:any;x:number;y:number;object:Obj;kind:EditorNodeSpec['kind'];faint:boolean}
function updateGraphic(shape:any,spec:EditorNodeSpec,created=false){
 if(spec.kind==='pipe'){
  const {x,y,opacity,draggable,name}=spec.props
  Object.assign(shape,{x,y,opacity,draggable,name})
  pipeStrokes(spec.props).forEach((props,i)=>{
   if(created)shape.add(new LeaferLine(props as any))
   else Object.assign(shape.children[i],props)
  })
 }else if(!created)Object.assign(shape,spec.props)
 if(spec.matrix)shape.setTransform?.(spec.matrix)
}
const nodeTypes={pipe:Group,rect:Rect,ellipse:Ellipse,image:LeaferImage,missing:Rect,text:Text,polyline:LeaferLine}
const drawRegistry=createEditorCanvasRegistry<Obj,EditorNodeSpec['kind'],DrawnPosition>()
const drawnPositions=drawRegistry.positions, drawnSignatures=drawRegistry.signatures
let groupDrag:{selection:string[];leaderId:string;collapseTo?:string;items:DrawnPosition[]}|null=null
let cancelledDragLeader=''
// Leafer does not emit drag events when a mixed selection cannot move.
// Reuse its eligibility result, and notify only after an actual drag gesture.
let hitRetainedNode=false
let selectionPress:{pointerId:number;x:number;y:number;blocked:boolean}|null=null
// The index reads only structural reactive fields (arrays, entries, IDs and
// parent edges). Property edits keep it; insertion, replacement and regrouping don't.
const sceneLookup=computed(()=>createEditorSceneLookup(scene.value,true))
// The document index already walked the object list. Track pipe metadata on
// its original reactive polylines only; a first drag must not scan every rect.
const pipeTopologyIndex=computed(()=>indexPipeTopology(sceneLookup.value?.polylines??[]))
function readScene<T>(document:Obj|null,read:()=>T):T{
 return withEditorSceneLookup(document,read,document===scene.value?sceneLookup.value:undefined)
}
function sceneObject(id:string):Obj|undefined{
 const document=scene.value
 return id?readScene(document,()=>editorObjectsByIds(document,[id])[0]):undefined
}
const {selectedIds,selectedId,applySelection,resetSelection}=createEditorSelection(ids=>readScene(scene.value,()=>new Set(editorObjectsByIds(scene.value,ids).map(object=>object.id))),ids=>emit('selection-change',ids))
const selected=computed(()=>sceneObject(selectedId.value))
const multiSelected=computed(()=>selectedIds.value.length>1)
function canvasSelectionIds(ids:string[]):string[]{
 const document=scene.value;if(!document)return []
 return readScene(document,()=>{const byID=new Map<string,Obj>(editorObjectsByIds(document,ids).map(o=>[String(o.id),o]));return [...new Set(ids.map(id=>{const object=byID.get(id);return object?String((mgpCanvasSelectionTarget(document,object)??object).id):id}))]})
}
function selectAll(){const document=scene.value;if(!document)return;const ids=readScene(document,()=>document.objects.filter((o:Obj)=>selectable(o)).map((o:Obj)=>String(o.id)));applySelection(canvasSelectionIds(ids))}
const canvas=computed(()=>record(scene.value?.canvas))
const editableLayer=(l:Obj)=>layerEditable(l)
const focusedLayer=ref('')
function insertionLayer(drawing:Obj){
 const layers:Obj[]=drawing.layers
 const chosen=layers.find(layer=>layer.id===focusedLayer.value)
 if(chosen&&!editableLayer(chosen)){
  error.value='当前图层已隐藏或锁定，请选择可编辑图层'
  return
 }
 return chosen??layers.find(editableLayer)
}
const usable=computed(()=>num(canvas.value.width)>0&&num(canvas.value.width)<=CANVAS_MAX_SIZE&&num(canvas.value.height)>0&&num(canvas.value.height)<=CANVAS_MAX_SIZE&&Array.isArray(scene.value?.objects)&&Array.isArray(scene.value?.layers)&&scene.value!.layers.some((l:Obj)=>typeof l?.id==='string'&&l.id.length>0))
const canEdit=computed(()=>usable.value&&Array.isArray(scene.value?.layers)&&scene.value!.layers.some((l:Obj)=>editableLayer(record(l))))
const selectable=(o:Obj)=>objectSelectable(scene.value,o)
function readInspector<T>(read:(document:unknown)=>T):T{
 const document=scene.value
 return readScene(document,()=>read(document))
}
const readonlyObject=(o:Obj)=>readInspector(document=>objectReadonly(document,o))
const readonlyReasons=(o:Obj):string[]=>readInspector(document=>objectReadonlyReasons(document,o))
// Large read-only panels consume the immutable save document. Tracking every
// property of thousands of editable Vue proxies here dominates structural edits.
const panelScene=shallowRef<Obj|null>(null)
const rowScene=shallowRef<Obj|null>(null)
const placeholderRows=computed(()=>scenePlaceholders(rowScene.value))
const selectedReadonly=computed(()=>!!selected.value&&readonlyObject(selected.value))
const selectedReadonlyText=computed(()=>selected.value?readonlyReasons(selected.value).join('、'):'')
function load(value:unknown){try{
 // The parent returns the exact emitted snapshot unchanged. Other loads provide
 // a different reference, including imports, navigation, and Scene JSON edits.
 const source=toRaw(value)
 if(source&&typeof source==='object'&&source===lastEmitted){lastEmitted=undefined;return}
 if(contextActions.value.length)closeCanvasMenu()
 const next=forkEditorDraft(source)
 if(!next)throw Error()
 lastEmitted=undefined;undoStack.value=[];redoStack.value=[];historyNotice.value='';checkpoint=undefined;panelScene.value=source as Obj;rowScene.value=source as Obj;scene.value=next;loadWorkspace();resetSelection();error.value='';void nextTick(()=>{maybeInitialFit();draw()})}catch{scene.value=null;panelScene.value=null;rowScene.value=null;checkpoint='';lastEmitted=undefined;undoStack.value=[];redoStack.value=[];historyNotice.value='';error.value='无法读取画面数据';disposeCanvas()}}
// Screen loads, imports, restores and advanced changes replace the scene document.
watch(()=>props.scene,load)
function emitSnapshot(emitted:Obj,appliedInput:string,repaint:()=>void,rowNeutral=false){
 lastEmitted=emitted;panelScene.value=emitted
 if(!rowNeutral)rowScene.value=emitted
 emit('change',emitted,appliedInput);void nextTick(repaint)
}
function publish(snapshot:string,appliedInput='',repaint=draw){emitSnapshot(JSON.parse(snapshot),appliedInput,repaint)}
// Property commits keep the previous scene as an immutable plain document. Only
// structural commands without a known write set need the full checkpoint.
function serializedCheckpoint():string{return checkpoint??(checkpoint=JSON.stringify(panelScene.value))}
function commit(appliedInput='',repaint=draw){
 if(!scene.value)return
 reconcileStructuralPipes()
 const snapshot=JSON.stringify(toRaw(scene.value))
 const result=commitSceneHistory({undo:undoStack.value,redo:redoStack.value},serializedCheckpoint(),snapshot)
 checkpoint=result.checkpoint
 if(result.notice)historyNotice.value=result.notice
 publish(snapshot,appliedInput,repaint)
}
function historyStep(direction:'undo'|'redo'){
 cancelPlacement()
 if(!scene.value||!panelScene.value||props.pendingKeys.length)return
 const result=stepEditorSceneHistory({undo:undoStack.value,redo:redoStack.value},direction,toRaw(scene.value),panelScene.value)
 if(!result)return
 if(result.notice)historyNotice.value=result.notice
 scene.value=result.live
 checkpoint=undefined
 applySelection([...selectedIds.value])
 error.value=''
 emitSnapshot(result.snapshot,'',draw)
}
const placement=shallowRef<Placement|null>(null)
function cancelPlacement(){placement.value=null}
function armPlacement(key:string,items:Obj[]){
 if(!canEdit.value||props.pendingKeys.length||!items.length)return
 if(placement.value?.key===key){cancelPlacement();return}
 setToolMode('select')
 finishSpacePan()
 cancelMarquee()
 cancelLasso()
 error.value=''
 applySelection([])
 placement.value=preparePlacement(key,items)
 viewportEl.value?.focus?.({preventScroll:true})
}
function finishPlacement(items:Obj[]){
 if(!placement.value||!canEdit.value||props.pendingKeys.length)return
 cancelPlacement()
 commitAppendedObjects(items,false,true)
 viewportEl.value?.focus?.({preventScroll:true})
}
function insertNode(){
 const part=(type:string,x:number,y:number,width:number,height:number,fill:string)=>({type,x,y,width,height,style:{fill,stroke:fill,strokeWidth:0}})
 insertPresetItem({key:'node',kind:'icon',label:'节点',meta:'显示器',glyph:'node',objects:[
  part('rect',0,0,30,22,'#80bfdf'),part('rect',1,1,28,20,'#ffffff'),
  part('rect',3,3,24,16,'#58a9db'),part('rect',11,22,8,5,'#398dbe'),part('rect',6,27,18,3,'#398dbe'),
 ]})
}
function add(type:'rect'|'ellipse'|'text'|'polyline'){
 if(!canEdit.value||!scene.value||props.pendingKeys.length)return
 const layer=record(scene.value.layers.find((l:Obj)=>editableLayer(record(l))))
 if(!layer.id||scene.value.objects.length>=SCENE_OBJECT_LIMIT){error.value='请检查可编辑图层和图元数量';return}
 const id=(type==='polyline'?'line-':'')+crypto.randomUUID().replaceAll('-','')
 if(type==='polyline'){
  const result=planPolylineAppend(scene.value,id,String(layer.id))
  if(result)armPlacement(type,result.objects)
  return
 }
 armPlacement(type,[{id,type,layerId:layer.id,z:scene.value.objects.length,transform:[1,0,0,1,0,0],
  geometry:{width:type==='text'?100:30,height:type==='text'?18:30,...(type==='text'?{text:'文本'}:{})},
  style:{fill:type==='text'?'#111111':'#d8d8d8',stroke:'#999999',strokeWidth:1,fontSize:12},bindings:[],actions:[]}])
}
function commitProperties(objects:Obj[],before:string[],marker:string,repaint:()=>void){
 const changes=objects.map((object,i)=>({id:String(object.id),before:before[i],after:JSON.stringify(toRaw(object))}))
 if(changes.every(change=>change.before===change.after)&&panelScene.value){
  // A native change and blur can run before Vue refreshes pendingKeys.
  // Acknowledge the input without emitting a new document on the no-op.
  error.value=''
  if(marker)emit('change',panelScene.value,marker)
  return
 }
 const document=scene.value
 if(document)readScene(document,()=>{
  let x=Infinity,y=Infinity,right=-Infinity,bottom=-Infinity
  for(const object of objects){
   const box=sceneObjectAABB(document,object)
   if(!box)continue
   x=Math.min(x,box.x);y=Math.min(y,box.y)
   right=Math.max(right,box.x+box.width);bottom=Math.max(bottom,box.y+box.height)
  }
  if(Number.isFinite(x))includeWorldBox({x,y,width:right-x,height:bottom-y})
 })
 recordChanges(changes,marker,repaint,'properties')
}
// Drafts store relationships, but published viewers need only the materialized
// V1 polyline. Keep owner and dependent path in the same editor command.
function applyPipeRoute(object:Obj,result:NonNullable<ReturnType<typeof reconcilePipe>>){
 if(result.path){object.transform=result.path.transform;object.geometry=result.path.geometry}
 if(result.topology)object.pipeTopology=result.topology
 else delete object.pipeTopology
}
function reconcileStructuralPipes(){
 const drawing=scene.value
 if(!drawing||!panelScene.value)return
 const current=pipeTopologyIndex.value
 const previous=indexPipeTopology(panelScene.value.objects??[])
 if(!current.pipes.size&&!previous.pipes.size)return
 const get=(id:string)=>sceneObject(id)
 const old=new Map<string,Obj>((panelScene.value.objects as Obj[]).filter(o=>previous.pipes.has(String(o.id))).map(o=>[String(o.id),o]))
 for(const [id,before] of old){
  const object=get(id)
  if(object?.pipeTopology&&pipeRenderingChanged(before,object))delete object.pipeTopology
 }
 for(const [id,topology] of current.pipes){
  const object=get(id)
  if(!object?.pipeTopology)continue
  const patch=reconcilePipe(topology,get,(object,side)=>readScene(drawing,()=>pipePortPointInScene(drawing,object,side)))
  if(patch)applyPipeRoute(object,patch)
 }
}
function extendPipeChanges(changes:SceneHistoryChange[]){
 const drawing=scene.value
 if(!drawing)return new Set<string>()
 const topology=pipeTopologyIndex.value
 const dirty=new Set<string>()
 const byId=new Map(changes.map(change=>[change.id,change]))
 const affected=new Set<string>()
 for(const change of changes){
  const neighbors=topology.byDevice.get(change.id)
  const attached=topology.pipes.has(change.id)
  if((!neighbors&&!attached)||!change.before)continue
  const object=sceneObject(change.id)
  if(object&&!pipeRenderingChanged(JSON.parse(change.before),object))continue
  if(attached&&object){
   delete object.pipeTopology // Direct geometry edits make this a free polyline.
   change.after=JSON.stringify(toRaw(object))
   dirty.add(change.id)
  }
  for(const id of neighbors??[])affected.add(id)
 }
 for(const id of affected){
  const object=sceneObject(id), connection=topology.pipes.get(id)
  if(!object?.pipeTopology||!connection)continue
  const patch=reconcilePipe(connection,sceneObject,(device,side)=>readScene(drawing,()=>pipePortPointInScene(drawing,device,side)))
  if(!patch)continue
  const prior=byId.get(id),before=prior?.before??JSON.stringify(toRaw(object))
  applyPipeRoute(object,patch)
  const after=JSON.stringify(toRaw(object))
  if(prior)prior.after=after
  else changes.push({id,before,after})
  dirty.add(id)
 }
 return dirty
}
type CommandProjection='properties'|'append'|'remove'|'structural'
function recordChanges(changes:SceneHistoryChange[],marker:string,repaint:()=>void,projection:CommandProjection):void
function recordChanges(changes:SceneHistoryChange[],marker:string,repaint:()=>void,projection:CommandProjection|'full'='full'){
 if(!scene.value)return
 const pipeDirty=extendPipeChanges(changes)
 const render=pipeDirty.size?()=>draw([...new Set([...changes.map(change=>change.id),...pipeDirty])]):repaint
 const notice=commitObjectChanges({undo:undoStack.value,redo:redoStack.value},changes)
 if(notice)historyNotice.value=notice
 error.value=''
 const next=projection==='append'?projectAppendSnapshot(panelScene.value,changes)
  :projection==='remove'?projectRemovalSnapshot(panelScene.value,changes)
  :projection==='properties'?projectPropertySnapshot(panelScene.value,changes)
  :projection==='structural'?projectStructuralSnapshot(panelScene.value,changes):null
 if(next){
  checkpoint=undefined
  emitSnapshot(next,marker,render,projection==='properties'&&onlyRowNeutralTranslations(changes))
 }else{
  checkpoint=JSON.stringify(toRaw(scene.value))
  publish(checkpoint,marker,render)
 }
}
function batchChange(key:string,input:HTMLInputElement){
 const document=scene.value
 const targets=readScene(document,()=>batchTargets(document,selectedIds.value))
 if(!targets.length||!['fill','stroke','fontSize','textWrap'].includes(key))return
 if((key==='fontSize'||key==='textWrap')&&!targets.every(o=>o.type==='text'))return
 const before=targets.map(object=>JSON.stringify(toRaw(object)))
 const edits=targets.map(object=>({...object,style:{...record(object.style)}}))
 for(const edit of edits){
  const result=applyEditorInput(edit,key,input.value)
  if(result.status!=='applied'){error.value=result.error||'属性值无效';return}
 }
 targets.forEach((object,i)=>{object.style=edits[i].style})
 const ids=targets.map(object=>String(object.id))
 commitProperties(targets,before,input.dataset.editorKey||'',()=>draw(ids))
}
function change(key:string,event:Event){
 const input=event.target as HTMLInputElement, marker=input.dataset.editorKey||'',suffix=':'+key
 if(!marker.endsWith(suffix))return
 if(multiSelected.value&&marker==='batch'+suffix){batchChange(key,input);return}
 const drawing=scene.value,objectID=marker.slice(0,-suffix.length),o=sceneObject(objectID)
 if(!drawing||!o||!objectPropertiesEditable(drawing,o))return
 if((key==='x'||key==='y')&&objectLayer(drawing,o)?.movable===false){
  input.value=String((o.transform as number[])[key==='x'?4:5])
  if(panelScene.value)emit('change',panelScene.value,marker)
  return
 }
 const before=JSON.stringify(toRaw(o))
 const previousTransform=(key==='x'||key==='y')&&Array.isArray(o.transform)?[...o.transform]:null
 const result=applyEditorInput(o,key,input.value)
 if(result.status==='ignored')return
 if(result.status==='invalid'){error.value=result.error||'';return}
 error.value=''
 const updated=previousTransform&&o.type!=='group'&&!o.parentId&&updateDrawnPosition(o,previousTransform)
 const hasDescendants=o.type==='group'
 commitProperties([o],[before],marker,updated?renderSelectionOverlays:hasDescendants?draw:()=>draw([String(o.id)]))
}
function editorRenderSignature(drawing:Obj,object:Obj):string{
 const chain=parentChain(drawing,object).chain
 const inherited=chain.map(parent=>[toRaw(parent),toRaw(objectLayer(drawing,parent))])
 return JSON.stringify([toRaw(object),inherited,toRaw(objectLayer(drawing,object)),props.screenId])
}
function updateDrawnPosition(object:Obj,previous:unknown[]):boolean{
 const item=drawnPositions.get(String(object.id)),current=object.transform
 if(!item||item.object!==object||groupDrag||!Array.isArray(current)||previous.length!==6||current.length!==6)return false
 if(!previous.every((value,index)=>typeof value==='number'&&Number.isFinite(value)&&typeof current[index]==='number'&&Number.isFinite(current[index])))return false
 if(previous.slice(0,4).some((value,index)=>value!==current[index]))return false
 // Do not overwrite a shape that is in the middle of a pointer drag.
 if(item.shape.x!==item.x||item.shape.y!==item.y)return false
 const dx=current[4]-(previous[4] as number),dy=current[5]-(previous[5] as number)
 if(!Number.isFinite(dx)||!Number.isFinite(dy))return false
 item.x+=dx;item.y+=dy;item.shape.x=item.x;item.shape.y=item.y
 drawnSignatures.set(String(object.id),editorRenderSignature(scene.value!,object))
 return true
}
function startInlineText(object:Obj){
 const drawing=scene.value
 if(!drawing||inlineText.value||props.pendingKeys.length||toolMode.value!=='select'||object.type!=='text'||object.visible===false
  ||!objectPropertiesEditable(drawing,object)||parentChain(drawing,object).chain.some(parent=>parent.visible===false))return
 const box=objectDisplayBox(drawing,object)
 if(!box)return
 const style=editorTextOptions(object.style)
 const width=Math.max(128,box.width),height=Math.max(box.height,style.fontSize*1.5)
 applySelection([String(object.id)])
 inlineText.value={id:String(object.id),document:drawing,initial:String(record(object.geometry).text??''),placement:{
  left:Math.max(0,Math.min(box.x-startX.value,canvasWidth.value-width))+'px',
  top:Math.max(0,Math.min(box.y-startY.value,canvasHeight.value-height))+'px',
  width:width+'px',height:height+'px',fontSize:style.fontSize+'px',fontFamily:style.fontFamily,
  fontStyle:style.italic?'italic':'normal',fontWeight:style.fontWeight,textAlign:style.textAlign,
 }}
}
function finishInlineText(value:string){
 const edit=inlineText.value
 inlineText.value=null
 if(!edit||scene.value!==edit.document||value===edit.initial)return
 const current=(scene.value.objects as Obj[]).find(object=>object.id===edit.id)
 if(!current||current.type!=='text'||!objectPropertiesEditable(scene.value,current))return
 const before=JSON.stringify(toRaw(current))
 if(applyEditorInput(current,'text',value).status==='applied'){
  error.value=''
  commitProperties([current],[before],'',()=>draw([edit.id]))
 }
}
function commitGeometry(drawing:Obj,edits:ReadonlyArray<{object:Obj;next:Obj}>,marker='',notice=''){
 if(scene.value!==drawing||props.pendingKeys.length){renderSelectionOverlays();return}
 const changes:SceneHistoryChange[]=[]
 for(const {object,next} of edits){
  const prior=JSON.stringify(toRaw(object))
  for(const key of ['transform','geometry','pivot'] as const){
   if(Object.hasOwn(next,key)){if(object[key]!==next[key])object[key]=next[key]}
   else delete object[key]
  }
  const after=JSON.stringify(toRaw(object))
  if(after!==prior)changes.push({id:String(object.id),before:prior,after})
 }
 if(!changes.length){renderSelectionOverlays();return}
 recordChanges(changes,marker,()=>draw(changes.map(change=>change.id)),'properties')
 if(notice)error.value=notice
}
function commitGeometryHandle(drawing:Obj,id:string,mutate:(object:Obj)=>Obj|null){
 const object=sceneObject(id)
 if(scene.value!==drawing||!object||!selectedIds.value.includes(id)||!objectEditable(drawing,object)){
  renderSelectionOverlays();return
 }
 const next=mutate(object)
 if(next)commitGeometry(drawing,[{object,next}])
 else renderSelectionOverlays()
}
function resetPivot(){
 const drawing=scene.value,object=selected.value
 if(!drawing||!object||props.pendingKeys.length)return
 const live=sceneObject(String(object.id))
 if(!live||!objectPropertiesEditable(drawing,live)){error.value='只读图元不可修改旋转中心';return}
 const next=resetObjectPivot(live)
 if(next)commitGeometry(drawing,[{object:live,next}],String(live.id)+':pivot')
}
function editBinding(id:string,bindings:unknown[]){
 const object=sceneObject(id)
 if(!scene.value||!object||selectedId.value!==id||props.pendingKeys.length||object.locked===true||objectLayer(scene.value,object)?.locked===true)return
 const before=JSON.stringify(toRaw(object))
 object.bindings=bindings
 commitProperties([object],[before],'',()=>draw([id]))
}
function applyFlowAppearance(id:string,value:PipeFlowAppearance){
 const drawing=scene.value, object=sceneObject(id)
 if(!drawing||!object||object.type!=='polyline'||!selectedIds.value.includes(id)||props.pendingKeys.length||
  !objectPropertiesEditable(drawing,object)||!Number.isFinite(value.rate)||value.rate<PIPE_FLOW_RATE_MIN||value.rate>PIPE_FLOW_RATE_MAX||typeof value.reverse!=='boolean')return
 const prior=readPipeFlowAppearance(object.style)
 if(prior.rate===value.rate&&prior.reverse===value.reverse)return
 const before=JSON.stringify(toRaw(object)), style={...record(object.style)}
 if(value.rate===1)delete style.flowRate
 else style.flowRate=value.rate
 if(value.reverse)style.flowReverse=true
 else delete style.flowReverse
 object.style=style
 error.value=''
 commitProperties([object],[before],'',()=>draw([id]))
}
function finishInput(key:string,event:Event){const marker=(event.target as HTMLInputElement).dataset.editorKey;if(marker&&props.pendingKeys.includes(marker))change(key,event)}
function editLayers(layers:unknown[]){
 const drawing=scene.value
 if(!drawing)return
 const planned=planLayerHistory(panelScene.value,layers)
 if(planned&&!planned.patch)return
 drawing.layers=layers
 error.value=''
 if(!planned||!planned.patch){commit();return}
 const notice=commitLayerChanges({undo:undoStack.value,redo:redoStack.value},planned.patch)
 if(notice)historyNotice.value=notice
 checkpoint=undefined
 emitSnapshot(planned.snapshot,'',draw)
}
function addLayer(){
 const drawing=scene.value
 if(!drawing||props.pendingKeys.length)return
 const existing=new Set(drawing.layers.map((l:Obj)=>l.name||l.id))
 let name='未命名',n=1
 while(existing.has(name))name='未命名 '+(++n)
 const id='layer-'+crypto.randomUUID().replaceAll('-','')
 editLayers([...drawing.layers,{id,name,visible:true}])
 focusedLayer.value=id
}
function removeLayer(id:string){
 const drawing=scene.value
 if(!drawing||props.pendingKeys.length||drawing.layers.length<=1||drawing.objects.some((o:Obj)=>o.layerId===id))return
 editLayers(drawing.layers.filter((l:Obj)=>l.id!==id))
}
function layerOption(id:string,key:'selectable'|'movable',value:boolean){
 const drawing=scene.value
 if(!drawing||props.pendingKeys.length)return
 editLayers(drawing.layers.map((l:Obj)=>l.id===id?{...l,[key]:value}:l))
 if(key==='selectable'&&!value)applySelection(selectedIds.value.filter(i=>sceneObject(i)?.layerId!==id))
}
function setLayerVisible(id:string,visible:boolean){
 if(!scene.value||props.pendingKeys.length)return
 const result=setLayerFlag(scene.value,id,'visible',visible)
 if(result?.changed&&Array.isArray(result.scene.layers))editLayers(result.scene.layers)
}
function setLayerLocked(id:string,locked:boolean){
 if(!scene.value||props.pendingKeys.length)return
 const result=setLayerFlag(scene.value,id,'locked',locked)
 if(result?.changed&&Array.isArray(result.scene.layers))editLayers(result.scene.layers)
}
function shiftLayer(id:string,delta:number){
 if(!scene.value||props.pendingKeys.length)return
 const result=moveLayerOrder(scene.value.layers,id,delta)
 if(result.changed)editLayers(result.layers)
}
function insertShapePreset(kind:ShapePreset){
 if(!canEdit.value||props.pendingKeys.length)return
 const plan=planShapePreset(scene.value,kind+'-'+crypto.randomUUID().replaceAll('-',''),kind)
 if(!plan){error.value='无法插入图元，请检查图层和画面容量';return}
 armPlacement(kind,plan.objects)
}
function insertNativeTool(kind:'valve'|'pump'|'curve'|'arrow'){
 const drawing=scene.value
 if(!canEdit.value||!drawing)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 const id=kind+'-'+crypto.randomUUID().replaceAll('-','').slice(0,16)
 const plan=kind==='curve'?planCurveAppend(drawing,id):kind==='arrow'?planArrowAppend(drawing,id):planComponentAppend(drawing,kind,id)
 if(!plan){error.value='无法插入图元：请检查可编辑图层和画面容量';return}
 armPlacement(kind,plan.objects)
}
function addComponent(kind:'valve'|'pump'){insertNativeTool(kind)}
function addCurve(){insertNativeTool('curve')}
function addArrow(){insertNativeTool('arrow')}
function commitGroupStructure(drawing:Obj,next:Obj,selectedAfter:string[]){
 if(scene.value!==drawing)return
 const changes=planEditorStructuralCommand(drawing.objects as Obj[],next.objects as Obj[],toRaw)
 if(!changes){error.value='组合未执行：无法生成完整的编辑命令';return}
 if(!changes.length)return
 scene.value=next
 applySelection(selectedAfter)
 recordChanges(changes,'',()=>draw(changes.map(change=>change.id)),'structural')
}
function groupSelection(){
 const drawing=scene.value
 if(!drawing||props.pendingKeys.length)return
 const targets=readScene(drawing,()=>editorObjectsByIds(drawing,selectedIds.value))
 if(targets.length<2||targets.length!==selectedIds.value.length){error.value='至少选择两个同级图元或组合';return}
 if(targets.some(object=>object.pipeTopology)){
  error.value='组合未执行：连接管道须保留在根层，可单独组合连接设备';return
 }
 const allowed=readScene(drawing,()=>targets.every(object=>
  object.type==='group'?objectContainer(drawing,object):objectEditable(drawing,object)))
 if(!allowed){error.value='组合未执行：选择中有只读图元';return}
 const ids=targets.map(object=>String(object.id))
 const result=groupObjects(drawing,ids,'group-'+crypto.randomUUID().replaceAll('-',''))
 if(!result){error.value='组合未执行：所有对象须在同一未锁定图层和父级，且画面容量允许';return}
 commitGroupStructure(drawing,result.scene,ids)
}
function ungroupSelection(){
 if(!scene.value||!selectedIds.value.length||props.pendingKeys.length)return
 const parents=new Set<string>()
 for(const id of selectedIds.value){
  const object=scene.value.objects.find((o:Obj)=>o.id===id)
  if(object?.type==='group')parents.add(String(object.id))
  else if(object?.parentId)parents.add(String(object.parentId))
 }
 if(!parents.size){error.value='所选图元不在组合中';return}
 const original=scene.value
 let current=original
 const released:string[]=[]
 for(const parent of parents){
  if((current.objects as Obj[]).some(object=>object.parentId===parent&&object.pipeTopology)){
   error.value='解组未执行：组合包含已连接管道，请先处理连接';return
  }
  const issue=ungroupIssue(current,parent)
  if(issue){error.value='解组未执行：'+issue;return}
  const result=ungroupObject(current,parent)
  if(!result){error.value='解组失败，原画面未更改';return}
  current=result.scene;released.push(...result.childIds)
 }
 const retained=new Set((current.objects as Obj[]).map(object=>String(object.id)))
 commitGroupStructure(original,current,[...new Set(released)].filter(id=>retained.has(id)))
}
function applyObjectFlag(flag:'visible'|'locked'){
 const object=selected.value
 if(!object||!scene.value||props.pendingKeys.length)return
 const result=setObjectFlag(object,flag,flag==='visible'?object.visible===false:object.locked!==true)
 if(!result?.changed)return
 const before=JSON.stringify(toRaw(object))
 object[flag]=result.object[flag]
 commitProperties([object],[before],'',object.type==='group'?draw:()=>draw([String(object.id)]))
}
function toggleObjectVisible(){applyObjectFlag('visible')}
function toggleObjectLocked(){applyObjectFlag('locked')}
function selectGroup(direction:'parent'|'children'){
 if(!scene.value||!selected.value||props.pendingKeys.length)return
 const current=selected.value
 if(direction==='parent'&&typeof current.parentId==='string'){
  const parent=scene.value.objects.find((o:Obj)=>o.id===current.parentId&&o.type==='group')
  if(parent)applySelection([String(parent.id)])
 }else if(direction==='children'&&current.type==='group'){
  const children=scene.value.objects.filter((o:Obj)=>o.parentId===current.id).map((o:Obj)=>String(o.id))
  if(children.length)applySelection(children)
 }
}
function copySelection(){
 if(!scene.value||!selectedIds.value.length)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 const result=createEditorClipboard(scene.value,selectedIds.value,props.screenId)
 if(!result.ok){error.value=result.error;return}
 clipboard.value=result.snapshot;error.value=''
}
function commitAppendedObjects(objects:Obj[],preserveLayers=false,expand=false){
 cancelPlacement()
 const drawing=scene.value
 if(!drawing||!objects.length)return
 if(!preserveLayers&&focusedLayer.value){
  const target=insertionLayer(drawing)
  if(!target)return
  objects=objects.map(object=>({...object,layerId:target.id}))
 }
 if(expand){
  const plan=preparePlacement('',objects)
  if(plan.width>CANVAS_MAX_SIZE||plan.height>CANVAS_MAX_SIZE||
     Math.min(plan.origin.x,plan.origin.y)<-CANVAS_MAX_SIZE||
     Math.max(plan.origin.x+plan.width,plan.origin.y+plan.height)>CANVAS_MAX_SIZE||
     !includeWorldBox({...plan.origin,width:plan.width,height:plan.height})){
   error.value='图元超出工作区范围'
   return
  }
 }
 const start=drawing.objects.length
 const changes=objects.map((object,index)=>({id:String(object.id),index:start+index,before:null,after:JSON.stringify(object)}))
 const ids=changes.map(change=>change.id)
 drawing.objects.push(...objects)
 applySelection(ids)
 recordChanges(changes,'',()=>draw(ids),'append')
}
function insertReusableTemplate(detail:ComponentTemplateDetail){
 const drawing=scene.value
 if(!drawing||props.pendingKeys.length||!canEdit.value||detail.archived)return
 const result=planReusableTemplateInsert(drawing,detail.document,count=>Array.from({length:count},()=>crypto.randomUUID().replaceAll('-','')))
 if(!result.ok){error.value=result.error;return}
 commitAppendedObjects(result.objects)
}
function appendClipboard(snapshot:string,offset=12){
 if(!scene.value||!canEdit.value)return
 const result=planEditorClipboardPaste(scene.value,snapshot,
  count=>Array.from({length:count},()=>crypto.randomUUID().replaceAll('-','')),props.screenId,offset)
 if(!result.ok){error.value=result.error;return}
 commitAppendedObjects(result.objects,true)
}
function pasteClipboard(){
 if(!clipboard.value)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 appendClipboard(clipboard.value)
}
function align(position:'left'|'center'|'right'|'top'|'middle'|'bottom'){
 const drawing=scene.value
 if(!drawing||!selectedIds.value.length)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 const axis=position==='left'||position==='center'||position==='right'?'x':'y'
 const width=canvasWidth.value,height=canvasHeight.value
 const changes:Obj[]=[],before:string[]=[]
 let skipped=0,needsRedraw=false
 readScene(drawing,()=>{
  const selected=new Map(editorObjectsByIds(drawing,selectedIds.value).map(object=>[String(object.id),object as Obj]))
  for(const id of selectedIds.value){
   const object=selected.get(id)
   const aligned=object&&objectLayer(drawing,object)?.movable!==false&&objectEditable(drawing,object)?alignObjectToCanvas(object,width,height,axis,position):null
   if(!object||!aligned){skipped++;continue}
   const previous=object.transform as number[],next=aligned.transform as number[]
   if(axis==='x')next[4]+=startX.value
   else next[5]+=startY.value
   if(previous[4]===next[4]&&previous[5]===next[5])continue
   before.push(JSON.stringify(toRaw(object)))
   object.transform=next
   changes.push(object)
   if(!updateDrawnPosition(object,previous))needsRedraw=true
  }
 })
 if(skipped===selectedIds.value.length){error.value='对齐失败：图元尺寸、旋转或缩放不支持自动对齐';return}
 if(changes.length){
  const ids=changes.map(object=>String(object.id))
  commitProperties(changes,before,'',needsRedraw?()=>draw(ids):renderSelectionOverlays)
 }
 error.value=skipped?'部分图元不支持对齐，已对齐其余图元':''
}
function distribute(axis:DistributionAxis){
 const drawing=scene.value,ids=selectedIds.value
 if(!drawing||ids.length<3||props.pendingKeys.length)return
 const objects=readScene(drawing,()=>editorObjectsByIds(drawing,ids))
 if(objects.length!==ids.length||objects.some(o=>o.type==='group'||o.parentId||o.visible===false||objectLayer(drawing,o)?.movable===false||!objectEditable(drawing,o))){
  error.value='等间距分布只支持同一图层上至少 3 个可移动的顶层图元'
  return
 }
 if(new Set(objects.map(o=>o.layerId)).size!==1){error.value='不能跨图层等间距分布';return}
 const boxes=sceneSelectionBoxes(drawing,ids)
 const moves=boxes.length===ids.length?equalSpacing(boxes,axis):null
 if(!moves){error.value='选区空间不足或几何无效，未移动任何图元';return}
 if(!moves.length){error.value='';return}
 const oldById=new Map(objects.map(o=>[String(o.id),o]))
 // Validate every move before mutating the live draft. The translation path
 // must not replace the document's object array or discard retained nodes.
 const edits:Array<{id:string;object:Obj;transform:number[]}> = []
 for(const move of moves){
  const object=oldById.get(move.id)
  const next=translateObjectBy(object,move.dx,move.dy)
  if(!object||!next){error.value='图元变换无效，未移动任何图元';return}
  edits.push({id:move.id,object,transform:next.transform as number[]})
 }
 const before:string[]=[],fallback:string[]=[]
 readScene(drawing,()=>{
  for(const {id,object,transform} of edits){
   const previous=object.transform as number[]
   before.push(JSON.stringify(toRaw(object)))
   object.transform=transform
   if(!updateDrawnPosition(object,previous))fallback.push(id)
  }
 })
 // commitProperties still reconciles connected pipe endpoints and records
 // the selected transforms and any dependent pipe edits in one command.
 commitProperties(edits.map(edit=>edit.object),before,'',fallback.length?()=>draw(fallback):renderSelectionOverlays)
}
function duplicate(offset=12){
 if(!scene.value||!selectedIds.value.length)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 const copied=createEditorClipboard(scene.value,selectedIds.value,props.screenId)
 if(!copied.ok){error.value=copied.error;return}
 appendClipboard(copied.snapshot,offset)
}
function moveZ(delta:number){
 const drawing=scene.value,id=selectedId.value
 if(!drawing||!id||props.pendingKeys.length)return
 const item=sceneObject(id)
 if(!item||!objectEditable(drawing,item)){error.value='只读图元不可调整层级';return}
 const plan=planObjectDepthMove(drawing.objects,id,delta)
 if(!plan.length)return
 const objects=plan.map(change=>drawing.objects[change.index] as Obj)
 const before=objects.map(object=>JSON.stringify(toRaw(object)))
 plan.forEach(({z},i)=>{objects[i].z=z})
 // Full drawing-order reconciliation keeps retained nodes and only moves the
 // necessary paint children; the draft/history change itself is a tiny patch.
 commitProperties(objects,before,'',()=>draw())
}
function remove(){
 if(!scene.value||!selectedIds.value.length)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 const deletable=deletableSelectionIDs(scene.value,selectedIds.value)
 if(!deletable){error.value='选中对象包含无法安全删除的图元，未执行删除';return}
 const removed=new Set(deletable)
 // Connected removals also edit a surviving pipe. Use the structural delta
 // so history preserves both the removed object's original offset and its links.
 const linkedRemoval=deletable.some(id=>pipeTopologyIndex.value.byDevice.has(id))
 const changes:SceneHistoryChange[]=[]
 const objects:Obj[]=toRaw(scene.value.objects)
 scene.value.objects=objects.filter((o,index)=>{
  if(!removed.has(String(o.id)))return true
  changes.push({id:String(o.id),index,before:JSON.stringify(toRaw(o)),after:null})
  return false
 })
 applySelection([])
 recordChanges(changes,'',()=>draw([...removed]),linkedRemoval?'structural':'remove')
}
// A Leafer drag has already drawn the leader at the pointer. Commit translations
// through the normal scene history without replacing that canvas or its image nodes.
function canTranslateNestedLeaf(drawing:Obj,object:Obj){
 return !object.pipeTopology&&!pipeTopologyIndex.value.byDevice.has(String(object.id))&&
  !!planWorldObjectTranslation(drawing,object,0,0)
}
function selectionDragItems(drawing:Obj,ids:string[],allowWorldMove=false):DrawnPosition[]|null{
 return readScene(drawing,()=>{
  const byID=new Map<string,Obj>(editorObjectsByIds(drawing,ids).map(o=>[String(o.id),o])),members=new Set<Obj>()
  for(const id of ids){
   const object=byID.get(id);if(!object||objectLayer(drawing,object)?.movable===false)return null
   const editable=objectEditable(drawing,object)
   const worldMovable=!editable&&allowWorldMove&&object.type!=='group'&&canTranslateNestedLeaf(drawing,object)
   const parts=object.type==='group'?mgpGroupMoveMembers(drawing,object):editable||worldMovable?[object]:null
   if(!parts?.length)return null
   for(const part of parts){
    if(part.visible===false||parentChain(drawing,part).chain.some(parent=>parent.visible===false))return null
    members.add(part)
   }
  }
  const items=[...members].map(item=>drawnPositions.get(String(item.id)))
  return items.length&&items.every((item):item is DrawnPosition=>!!item)?items as DrawnPosition[]:null
 })
}
function cancelGroupDrag(){
 const active=groupDrag;if(!active)return
 groupDrag=null;cancelledDragLeader=active.leaderId
 for(const item of active.items){item.shape.x=item.x;item.shape.y=item.y}
 renderSelectionOverlays()
}
function dragTranslation(position:DrawnPosition,bypassSnap:boolean){
 const raw={x:num(position.shape.x,NaN)-position.x,y:num(position.shape.y,NaN)-position.y}
 return gridSnapOn.value&&!bypassSnap?gridSnapDelta(position,raw,gridSize,zoom.value):raw
}
function finishObjectDrag(drawing:Obj,id:string,position:DrawnPosition,bypassSnap=false){
 if(scene.value!==drawing||drawnPositions.get(id)!==position)return
 if(cancelledDragLeader===id){cancelledDragLeader='';position.shape.x=position.x;position.shape.y=position.y;return}
 if(groupDrag?.leaderId===id){
  const active=groupDrag;groupDrag=null
  const resetGroup=()=>{for(const item of active.items){item.shape.x=item.x;item.shape.y=item.y}renderSelectionOverlays()}
  const items=selectionDragItems(drawing,active.selection,true)
  const originals=new Set(active.items.map(item=>item.object))
  const shift=dragTranslation(position,bypassSnap)
  const dx=Math.round(shift.x*1000)/1000,dy=Math.round(shift.y*1000)/1000
  if(props.pendingKeys.length||selectedIds.value.length!==active.selection.length||selectedIds.value.some((id,index)=>id!==active.selection[index])||!items||items.length!==active.items.length||items.some(item=>!originals.has(item.object))||!Number.isFinite(dx)||!Number.isFinite(dy)||Math.abs(dx)>100000||Math.abs(dy)>100000||(!dx&&!dy)){resetGroup();return}
  const plans=readScene(drawing,()=>items.map(item=>{
   if(!objectEditable(drawing,item.object)){
    const matrix=planWorldObjectTranslation(drawing,item.object,dx,dy)
    return matrix?{matrix,repaint:true}:null
   }
   const matrix=[...(item.object.transform as number[])];matrix[4]+=dx;matrix[5]+=dy
   return matrix.every(Number.isFinite)?{matrix,repaint:false}:null
  }))
  if(plans.some(plan=>!plan)){resetGroup();return}
  const before=items.map(item=>JSON.stringify(toRaw(item.object)))
  const repaint=plans.some(plan=>plan?.repaint)
  items.forEach((item,index)=>{
   item.object.transform=plans[index]!.matrix
   if(!plans[index]!.repaint)drawnSignatures.set(String(item.object.id),editorRenderSignature(drawing,item.object))
  })
  for(const item of active.items){item.x+=dx;item.y+=dy;item.shape.x=item.x;item.shape.y=item.y}
  commitProperties(items.map(item=>item.object),before,'',repaint?()=>draw(items.map(item=>String(item.object.id))):renderSelectionOverlays);return
 }
 const reset=()=>{position.shape.x=position.x;position.shape.y=position.y}
 const leader=position.object
 const editable=objectEditable(drawing,leader)
 if((!editable&&!canTranslateNestedLeaf(drawing,leader))||leader.visible===false||leader.locked===true||parentChain(drawing,leader).chain.some(parent=>parent.visible===false)){reset();return}
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';reset();return}
 const {x:dx,y:dy}=dragTranslation(position,bypassSnap)
 if(!Number.isFinite(dx)||!Number.isFinite(dy)||(!dx&&!dy)){reset();return}
 const ids=selectedIds.value.includes(id)&&selectedIds.value.length>1?selectedIds.value:[id]
 if(!editable){
  const next=ids.length===1&&Math.abs(dx)<=100000&&Math.abs(dy)<=100000?planWorldObjectTranslation(drawing,leader,dx,dy):null
  if(!next){reset();return}
  const before=JSON.stringify(toRaw(leader))
  leader.transform=next
  position.x+=dx;position.y+=dy;position.shape.x=position.x;position.shape.y=position.y
  commitProperties([leader],[before],'',()=>draw([id]))
  return
 }
 const movedObjects:Obj[]=[],before:string[]=[]
 const move=(item:DrawnPosition)=>{
  const object=item.object
  const moved=translateObjectBy(object,dx,dy)
  if(!moved||!Array.isArray(moved.transform))return
  const shiftX=moved.transform[4]-object.transform[4],shiftY=moved.transform[5]-object.transform[5]
  if(!shiftX&&!shiftY)return
  // Keep the live object identity so pointer handlers always see its current
  // transform. The existing node retains its shape, textures and listeners.
  movedObjects.push(object);before.push(JSON.stringify(toRaw(object)))
  object.transform=moved.transform
  item.x+=shiftX;item.y+=shiftY
  item.shape.x=item.x;item.shape.y=item.y
  drawnSignatures.set(String(object.id),editorRenderSignature(drawing,object))
 }
 if(ids.length===1)move(position)
 else readScene(drawing,()=>{
  for(const selectedID of ids){
   const item=drawnPositions.get(selectedID)
   if(item&&objectEditable(drawing,item.object))move(item)
  }
 })
 reset()
 if(!movedObjects.length)return
 commitProperties(movedObjects,before,'',renderSelectionOverlays)
 if(movedObjects.length<ids.length)error.value='只读图元未移动，已移动其余可编辑图元'
}
const menuEl=ref<HTMLDivElement|null>(null)
const shapeIds=new WeakMap<object,string>()
function selectGroupLeaf(event:MouseEvent){
 if(props.pendingKeys.length||toolMode.value!=='select'||spacePan.value||!scene.value)return
 const id=contextTarget(event,true)
 if(!id)return
 const leaf=sceneObject(id)
 if(!leaf?.parentId||leaf.type==='group'||!objectSelectable(scene.value,leaf))return
 if(groupDrag)cancelGroupDrag()
 applySelection([id])
}
function contextTarget(event:MouseEvent,leaf=false){
 const hostBox=host.value?.getBoundingClientRect()
 if(!hostBox||!leafer?.selector)return
 const hit=leafer.selector.getByPoint({x:event.clientX-hostBox.left,y:event.clientY-hostBox.top},2)
 let node=hit?.target
 while(node){
  if(selectionOverlayShapes.includes(node))return selectedIds.value[0]
  const id=shapeIds.get(node)
  if(id)return leaf?id:canvasSelectionIds([id])[0]
  if(!node.parent)break
  node=node.parent
 }
}
type CanvasAction={label:string;run:()=>void;key?:string;disabled?:boolean;divider?:boolean}
function menuActions():CanvasAction[]{
 const ids=selectedIds.value, item=selected.value
 const one=ids.length===1, writable=canEdit.value
 const actions:CanvasAction[]=[]
 if(ids.length)actions.push({label:'复制',key:'Ctrl+C',run:copySelection})
 if(clipboard.value&&writable)actions.push({label:'粘贴',key:'Ctrl+V',run:pasteClipboard})
 if(!ids.length){
  actions.push({label:'全选',key:'Ctrl+A',run:selectAll},{label:'适配画布',key:'F',run:fitCanvas})
  return actions
 }
 if(writable){
  actions.push({label:'删除',key:'Delete',run:remove,disabled:!deletableSelectionIDs(scene.value,ids)})
  if(one&&item&&!selectedReadonly.value){
   const limit=scene.value!.objects.length
   actions.push({label:'置顶',divider:true,run:()=>moveZ(limit)},
    {label:'上移一层',run:()=>moveZ(1)},{label:'下移一层',run:()=>moveZ(-1)},{label:'置底',run:()=>moveZ(-limit)})
  }
  if(!one)actions.push({label:'组合',divider:true,key:'Ctrl+G',run:groupSelection})
  if(ids.some(id=>{const o=sceneObject(id);return o?.type==='group'||o?.parentId}))
   actions.push({label:'取消组合',key:'Ctrl+Shift+G',run:ungroupSelection})
  if(one&&item&&(!selectedReadonly.value||item.locked))
   actions.push({label:item.locked?'解锁':'锁定',divider:true,run:toggleObjectLocked})
 }
 if(one)actions.push({label:'数据绑定',run:()=>locateAuditedObject(ids[0])})
 return actions
}
const contextActions=shallowRef<CanvasAction[]>([])
function closeCanvasMenu(){
 menuEl.value?.hidePopover()
 contextActions.value=[]
}
async function showCanvasMenu(event:MouseEvent|KeyboardEvent){
 if(!usable.value||!scene.value||inlineText.value||pipeArmed.value||placement.value||props.pendingKeys.length||
    (event.target as HTMLElement)?.closest('input,textarea,button,select,[contenteditable]'))return
 event.preventDefault()
 const keyboard=event instanceof KeyboardEvent
 if(!keyboard){
  const id=contextTarget(event)
  if(id&&!selectedIds.value.includes(id))applySelection([id])
  else if(!id)applySelection([])
 }
 const rect=viewportEl.value!.getBoundingClientRect()
 const x=keyboard?rect.left+rect.width/2:event.clientX
 const y=keyboard?rect.top+rect.height/2:event.clientY
 contextActions.value=menuActions()
 await nextTick()
 const menu=menuEl.value
 if(!menu)return
 menu.showPopover()
 menu.style.left=Math.max(6,Math.min(x,window.innerWidth-menu.offsetWidth-6))+'px'
 menu.style.top=Math.max(6,Math.min(y,window.innerHeight-menu.offsetHeight-6))+'px'
 menu.querySelector('button')?.focus({preventScroll:true})
}
function runCanvasAction(action:CanvasAction){
 if(action.disabled)return
 closeCanvasMenu()
 viewportEl.value?.focus({preventScroll:true})
 if(!props.pendingKeys.length)action.run()
}
function onMenuKey(event:KeyboardEvent){
 const modifier=event.ctrlKey||event.metaKey
 const key=modifier?'Ctrl+'+(event.shiftKey?'Shift+':'')+event.key.toUpperCase():event.key
 const action=contextActions.value.find(item=>item.key===key)
 if(action){
  event.preventDefault()
  runCanvasAction(action)
 }else if(event.key==='Escape'||event.key==='Tab'){
  event.preventDefault()
  closeCanvasMenu()
  viewportEl.value?.focus({preventScroll:true})
 }else if(event.key==='ArrowDown'||event.key==='ArrowUp'){
  event.preventDefault()
  const buttons=Array.from(menuEl.value!.querySelectorAll<HTMLButtonElement>('button:enabled'))
  const current=buttons.indexOf(document.activeElement as HTMLButtonElement)
  buttons[(current+(event.key==='ArrowDown'?1:-1)+buttons.length)%buttons.length]?.focus()
 }
}
// Large Leafer canvases share four bubbling handlers instead of allocating
// four closures and their event maps on every retained editor node.
let delegatedNodeEvents=false
function eventPosition(event:{target?:any}|undefined):[string,DrawnPosition]|undefined{
 let shape=event?.target
 while(shape&&shape!==leafer){
  const id=shapeIds.get(shape)
  if(id){const item=drawnPositions.get(id);if(item&&item.shape===shape)return [id,item];return}
  shape=shape.parent
 }
}
function nodeDown(id:string,position:DrawnPosition,event:any){
 const shape=position.shape
 if(event?.buttons===2||event?.button===2)return
 if(groupDrag)cancelGroupDrag()
 cancelledDragLeader=''
 if(props.pendingKeys.length){shape.draggable=false;error.value='请先修正尚未应用的图元属性';return}
 const activeDrawing=scene.value
 if(!activeDrawing||drawnPositions.get(id)!==position)return
 const {object:o,faint}=position
 if(objectLayer(activeDrawing,o)?.selectable===false){shape.draggable=false;return}
 if(objectSelectable(activeDrawing,o))hitRetainedNode=true
 const additive=!!(event?.ctrlKey||event?.metaKey||event?.shiftKey),target=mgpCanvasSelectionTarget(activeDrawing,o)??o
 const targetID=String(target.id),result=!additive&&selectedIds.value.length>1&&selectedIds.value.includes(targetID)?{ids:selectedIds.value}:toggleSelection(selectedIds.value,targetID,additive)
 const same=result.ids.length===selectedIds.value.length&&result.ids.every((id,index)=>id===selectedIds.value[index]);if(!same)applySelection(result.ids)
 if(target!==o||selectedIds.value.length>1){
  const items=selectionDragItems(activeDrawing,selectedIds.value,true)
  const ready=!additive&&!faint&&!!items&&items.some(item=>item.object===o)
  shape.draggable=ready
  if(!items&&!additive&&selectionPress)selectionPress.blocked=true
  if(ready)groupDrag={selection:[...selectedIds.value],leaderId:id,collapseTo:selectedIds.value.length>1?targetID:undefined,items:items!}
 }else shape.draggable=objectLayer(activeDrawing,o)?.movable!==false&&!faint&&o.locked!==true&&(objectEditable(activeDrawing,o)||canTranslateNestedLeaf(activeDrawing,o))
}
function nodeDoubleTap(id:string,position:DrawnPosition){
 const o=position.object,drawing=scene.value
 if(!drawing||props.pendingKeys.length||position.faint||drawnPositions.get(id)!==position||!objectSelectable(drawing,o))return
 if(o.parentId){
  if(groupDrag)cancelGroupDrag()
  applySelection([id])
  return
 }
 if(position.kind==='text')startInlineText(o)
}
function nodeDragging(id:string,position:DrawnPosition){
 const shape=position.shape
 if(drawnPositions.get(id)!==position||cancelledDragLeader===id)return
 const dx=num(shape.x,NaN)-position.x,dy=num(shape.y,NaN)-position.y
 if(!Number.isFinite(dx)||!Number.isFinite(dy))return
 if(groupDrag){
  if(groupDrag.leaderId!==id)return
  groupDrag.collapseTo=undefined
  for(const item of groupDrag.items){
   if(item!==position){item.shape.x=item.x+dx;item.shape.y=item.y+dy}
  }
 }else if(!selectedIds.value.includes(id))return
 // Leafer has already moved the leader. Translate every grip from its
 // original world position, including interactive grips and the pivot.
 overlayDrag??={leader:position,items:selectionOverlayShapes.map(shape=>({shape,x:num(shape.x),y:num(shape.y)}))}
 for(const item of overlayDrag.items){
  item.shape.x=item.x+dx
  item.shape.y=item.y+dy
 }
}
function nodeDragEnd(id:string,position:DrawnPosition,event:LeaferDragEvent){
 const document=scene.value
 if(document)readScene(document,()=>finishObjectDrag(document,id,position,event?.ctrlKey||event?.metaKey))
 // A rejected or zero (snapped) move may skip the normal commit repaint.
 if(overlayDrag?.leader===position)renderSelectionOverlays()
}
function registerDelegatedEvents(leaf:Leafer){
 leaf.on(LeaferPointerEvent.DOWN,event=>{const target=eventPosition(event),document=scene.value;if(target&&document)readScene(document,()=>nodeDown(...target,event))})
 if(typeof LeaferPointerEvent.DOUBLE_TAP==='string')leaf.on(LeaferPointerEvent.DOUBLE_TAP,event=>{const target=eventPosition(event);if(target)nodeDoubleTap(...target)})
 leaf.on(LeaferDragEvent.DRAG,event=>{const target=eventPosition(event);if(target)nodeDragging(...target)})
 leaf.on(LeaferDragEvent.END,(event:LeaferDragEvent)=>{const target=eventPosition(event);if(target)nodeDragEnd(...target,event)})
}
function bindNode(id:string,position:DrawnPosition){
 const shape=position.shape
 shapeIds.set(shape,id)
 if(delegatedNodeEvents)return
 shape.on(LeaferPointerEvent.DOWN,(event:any)=>nodeDown(id,position,event))
 if(typeof LeaferPointerEvent.DOUBLE_TAP==='string')shape.on(LeaferPointerEvent.DOUBLE_TAP,()=>nodeDoubleTap(id,position))
 shape.on(LeaferDragEvent.DRAG,()=>nodeDragging(id,position))
 shape.on(LeaferDragEvent.END,(event:LeaferDragEvent)=>nodeDragEnd(id,position,event))
}
function disposeCanvas(){
 toolLayer.attach(undefined)
 clearSelectionOverlays()
 leafer?.destroy()
 leafer=undefined
 drawnPositions.clear()
 drawnSignatures.clear()
 drawRegistry.order=[]
 groupDrag=null
}
// The drawing bounds exclude the centered margins, but those margins are
// editable too. Tile the whole scroll stage and keep the page origin separate.
const windowBox=computed(()=>rasterWindow(
 Math.ceil(canvasWidth.value*zoom.value+2*marginX.value),
 Math.ceil(canvasHeight.value*zoom.value+2*marginY.value),
 viewportWidth.value,viewportHeight.value,scrollLeft.value,scrollTop.value,
 typeof window==='undefined'?1:window.devicePixelRatio))
function surfaceSize(){
 const {width,height}=windowBox.value
 // Match device pixels up to the same backing-store budget as the viewer.
 const pixelRatio=canvasPixelRatio(width,height,typeof window==='undefined'?1:window.devicePixelRatio)
 return {width,height,pixelRatio}
}
function resizeSurface(){
 if(!leafer||!usable.value)return
 const {x,y}=windowBox.value
 leafer.x=insetX.value-x
 leafer.y=insetY.value-y
 leafer.scaleX=leafer.scaleY=zoom.value
 const size=surfaceSize()
 if(leafer.width!==size.width||leafer.height!==size.height||leafer.pixelRatio!==size.pixelRatio)leafer.resize?.(size)
 leafer.forceRender?.(undefined,true)
}
function draw(dirtyIDs?:string[]){
 const drawing=scene.value
 if(!host.value||!usable.value||!drawing){disposeCanvas();return}
 clearSelectionOverlays()
 groupDrag=null;cancelledDragLeader=''
 if(!leafer){
  // Rounding before the inverse zoom magnifies a fractional CSS pixel into
  // several drawing units on large diagrams. Keep the native pointer precision.
  leafer=new Leafer({view:host.value,...surfaceSize(),pointer:{snap:false}})
  delegatedNodeEvents=(drawing.objects as Obj[]).length>=10_000
  if(delegatedNodeEvents)registerDelegatedEvents(leafer)
  dirtyIDs=undefined
  resizeSurface()
 }else if(leafer.width!==windowBox.value.width||leafer.height!==windowBox.value.height){
  if(typeof leafer.resize==='function')resizeSurface()
  else {leafer.width=canvasWidth.value;leafer.height=canvasHeight.value}
 }
 const target=leafer
 const sorted=()=>{
  const order=layerOrderMap(drawing)
  return [...drawing.objects as Obj[]].sort((a,b)=>
   (order.get(a.layerId)??0)-(order.get(b.layerId)??0)||num(a.z)-num(b.z))
 }
 readScene(drawing,()=>reconcileEditorCanvas(drawRegistry,{
  sorted,
  select:ids=>editorObjectsByIds(drawing,ids),
  signature:object=>editorRenderSignature(drawing,object),
  describe:object=>editorNodeSpec(drawing,object,assetURL),
  create:(_id,object,spec)=>{
   const Shape=nodeTypes[spec.kind],shape=spec.kind==='pipe'?new Group():new Shape(spec.props)
   return {shape,x:0,y:0,object,kind:spec.kind,faint:spec.faint}
  },
  bind:bindNode,
  update:(item,object,spec,created)=>{
   item.object=object;item.faint=spec.faint
   updateGraphic(item.shape,spec,created)
   item.x=num(item.shape.x);item.y=num(item.shape.y)
  },
  remove:item=>{target.remove(item.shape);item.shape.destroy?.()},
  reorder:(retained,next)=>syncNodeOrder<Rect|Text|LeaferLine|Ellipse|LeaferImage>(target,retained,next,id=>[drawnPositions.get(id)!.shape]),
 },dirtyIDs))
 renderSelectionOverlays()
 toolLayer.attach(target)
}
let overlayPointerActive=false
function addOverlay(shape:any,interactive=false){
 if(!leafer)return
 if(interactive)shape.on(LeaferPointerEvent.DOWN,(event:any)=>{overlayPointerActive=event?.buttons!==2&&event?.button!==2})
 leafer.add(shape)
 selectionOverlayShapes.push(shape)
}
let overlayDrag:{leader:DrawnPosition;items:Array<{shape:any;x:number;y:number}>}|null=null
function clearSelectionOverlays(){
 overlayDrag=null
 for(const shape of selectionOverlayShapes){
  leafer?.remove?.(shape)
  shape.destroy?.()
 }
 selectionOverlayShapes=[]
}
// Transient geometry only touches existing renderer nodes. The document and
// undo stack stay unchanged until the gesture is committed.
const previewNodes=new Set<string>()
function previewNode(drawing:Obj,next:Obj){
 const node=drawnPositions.get(next.id)
 if(!node)return
 const spec=editorNodeSpec(drawing,next,assetURL)
 if(!spec||spec.kind!==node.kind)return
 updateGraphic(node.shape,spec)
 previewNodes.add(next.id)
}
function renderSelectionOverlays(){
 if(previewNodes.size){
  const drawing=scene.value
  if(drawing)readScene(drawing,()=>{
   for(const id of previewNodes){
    const node=drawnPositions.get(id)
    if(node)previewNode(drawing,node.object)
   }
  })
  previewNodes.clear()
 }
 clearSelectionOverlays()
 const document=scene.value, ids=selectedIds.value
 if(!leafer||!document||!ids.length)return
 const {boxes,selectionEditable,selectionStroke}=readScene(document,()=>{
  const flags=editorObjectsByIds(document,ids)
  return {
   boxes:sceneSelectionBoxes(document,ids),
   selectionEditable:flags.length>0&&flags.every(o=>objectEditable(document,o)&&o.visible!==false&&o.locked!==true),
   selectionStroke:flags.some(o=>objectReadonly(document,o))?'#b26a00':'#1373cc',
  }
 })
 for(const box of boxes){
  const object=sceneObject(box.id)
  const affine=object&&readScene(document,()=>editorAffineLeafFrame(document,object))
  const outline=new Rect({...(affine?.props??{x:box.x,y:box.y,width:box.width,height:box.height,rotation:box.rotation}),
   fill:undefined,stroke:selectionStroke,strokeWidth:1/zoom.value,hittable:false,draggable:false})
  if(affine)outline.setTransform(affine.matrix)
  addOverlay(outline)
 }
 if(boxes.length===1&&selectionEditable){
  const box=boxes[0],object=sceneObject(box.id)
  const outline=selectionOverlayShapes[0]
  const half=3.5/zoom.value
  const anchors = [[1,1],[0,0],[1,0],[0,1],[0.5,0],[1,0.5],[0.5,1],[0,0.5]]
  const centers:{x:number;y:number}[]=[]
  const grips:{fx:number;fy:number;handle:Rect}[]=[]
  for(const [fx,fy] of anchors){
   const point=resizeHandlePosition(object,fx,fy)
   if(!point||centers.some(p=>Math.hypot(p.x-point.x,p.y-point.y)<half*2.5))continue
   centers.push(point)
   const angle=Math.atan2(fy-.5,fx-.5)+point.rotation*Math.PI/180
   const cursor=['ew-resize','nwse-resize','ns-resize','nesw-resize'][(Math.round(angle*4/Math.PI)%4+4)%4]
   const handle=new Rect({x:point.x-half,y:point.y-half,width:2*half,height:2*half,cursor,
    fill:'#ffffff',stroke:'#1890ff',strokeWidth:1/zoom.value,hittable:true,draggable:true})
   grips.push({fx,fy,handle})
   const resized=()=>resizeRotatedObject(object,num(handle.x)+half,num(handle.y)+half,fx,fy)
   handle.on(LeaferDragEvent.DRAG,()=>{
    const next=resized()
    if(!next)return
    readScene(document,()=>previewNode(document,next))
    for(const grip of grips){
     if(grip.handle===handle)continue
     const at=resizeHandlePosition(next,grip.fx,grip.fy)
     if(at)Object.assign(grip.handle,{x:at.x-half,y:at.y-half})
    }
    const t=next.transform as number[], g=record(next.geometry)
    Object.assign(outline,{x:t[4],y:t[5],width:g.width,height:g.height})
   })
   handle.on(LeaferDragEvent.END,()=>commitGeometryHandle(document,box.id,resized))
   addOverlay(handle,true)
  }
 }
 if(boxes.length>1&&selectionEditable){
  const bounds=selectionBounds(document.objects,ids)
  if(bounds){
   const multiHandle=new Rect({x:bounds.x+bounds.width-4,y:bounds.y+bounds.height-4,width:8,height:8,fill:'#1890ff',stroke:'#ffffff',strokeWidth:1,hittable:true,draggable:true})
   const outlines=new Map(boxes.map((box,i)=>[box.id,selectionOverlayShapes[i]]))
   multiHandle.on(LeaferDragEvent.DRAG,()=>readScene(document,()=>{
    const x=(num(multiHandle.x)+4-bounds.x)/Math.max(1,bounds.width)
    const y=(num(multiHandle.y)+4-bounds.y)/Math.max(1,bounds.height)
    const objects=editorObjectsByIds(document,ids)
    const result=scaleSelection(objects,ids,x,y,bounds.x,bounds.y)
    for(const next of result.changed?result.objects:objects){
     previewNode(document,next)
     const box=objectDisplayBox(document,next)
     if(box&&outlines.has(String(next.id)))Object.assign(outlines.get(String(next.id)),{x:box.x,y:box.y,width:box.width,height:box.height})
    }
   }))
   multiHandle.on(LeaferDragEvent.END,()=>{
    if(scene.value!==document||selectedIds.value.length!==ids.length||!ids.every((id,i)=>id===selectedIds.value[i])){renderSelectionOverlays();return}
    const x=(num(multiHandle.x)+4-bounds.x)/Math.max(1,bounds.width)
    const y=(num(multiHandle.y)+4-bounds.y)/Math.max(1,bounds.height)
    const objects=readScene(document,()=>editorObjectsByIds(document,ids).filter(object=>objectEditable(document,object)))
    const result=scaleSelection(objects,ids,x,y,bounds.x,bounds.y)
    if(!result.changed){renderSelectionOverlays();return}
    const edits=result.objects.flatMap((next,i)=>next!==objects[i]?[{object:objects[i] as Obj,next}]:[])
    commitGeometry(document,edits,'',result.skipped?'部分旋转图元未参与缩放，请先归零旋转':'')
   })
   addOverlay(multiHandle,true)
  }
 }
 if(boxes.length===1&&selectionEditable){
  const object=sceneObject(boxes[0].id)
  const bezierPositions=object?bezierHandlePositions(object):null
  if(bezierPositions){
   for(const point of bezierPositions){
    const control=point.key==='control1'||point.key==='control2'
    const handle=new Ellipse({x:point.x-4,y:point.y-4,width:8,height:8,fill:control?'#1890ff':'#1373cc',stroke:'#ffffff',strokeWidth:1,hittable:true,draggable:true})
    const moved=()=>moveBezierPoint(object,point.key,num(handle.x)+4,num(handle.y)+4)
    handle.on(LeaferDragEvent.DRAG,()=>readScene(document,()=>{
     const next=moved()
     if(next)previewNode(document,next)
    }))
    handle.on(LeaferDragEvent.END,()=>commitGeometryHandle(document,boxes[0].id,moved))
    addOverlay(handle,true)
   }
  }
  const handlePosition=object?rotationHandlePosition(object):null
  if(handlePosition){
   const rotator=new Ellipse({x:handlePosition.x-4,y:handlePosition.y-4,width:8,height:8,fill:'#1890ff',stroke:'#ffffff',strokeWidth:1,hittable:true,draggable:true})
   rotator.on(LeaferDragEvent.END,()=>commitGeometryHandle(document,boxes[0].id,current=>pointerRotation(current,num(rotator.x)+4,num(rotator.y)+4)))
   addOverlay(rotator,true)
  }
  const pivotPoint=object?objectPivotPoint(object):null
  if(pivotPoint){
   const marker=new Ellipse({x:pivotPoint.x-5,y:pivotPoint.y-5,width:10,height:10,fill:'#1373cc',stroke:'#ffffff',strokeWidth:1,hittable:true,draggable:true})
   // The rotation pivot can cover the exact center of a selected text box.
   // Double-click there edits the text; dragging still repositions the pivot.
   if(object?.type==='text')marker.on(LeaferPointerEvent.DOUBLE_TAP,()=>startInlineText(object))
   marker.on(LeaferDragEvent.END,()=>commitGeometryHandle(document,boxes[0].id,current=>moveObjectPivot(current,num(marker.x)+5,num(marker.y)+5)))
   addOverlay(marker,true)
  }
 }
}
// ---------- 工作台布局状态（只影响编辑器界面，不写入 Scene） ----------
const rulersOn=ref(true)
function toggleRulers(){rulersOn.value=!rulersOn.value;void nextTick(measureViewport)}
const pad=6, gridSize=20
const toolMode=ref<'select'|'pan'>('select')
const pipeArmed=ref(false)
const pipeMode=ref<'edge'|'flow'|'path'|'orthogonal'>('orthogonal')
watch([canEdit,()=>props.pendingKeys.length,()=>props.scene,()=>props.screenId],()=>{pipeArmed.value=false;cancelPlacement()})
function togglePipeTool(mode:typeof pipeMode.value='orthogonal'){
 cancelPlacement()
 pipeArmed.value=canEdit.value&&!props.pendingKeys.length&&(!pipeArmed.value||mode!==pipeMode.value)
 pipeMode.value=mode
 if(pipeArmed.value){inlineText.value=null;cancelMarquee();cancelLasso();panState.value=null}
}
// Pipe snapping reads committed geometry, not a reactive proxy for all vertices.
const activePipePorts=computed(()=>pipeArmed.value?buildPipePortIndex(panelScene.value):undefined)
function finishPipe(waypoints:AnchoredPipeWaypoint[]){
 const drawing=scene.value
 if(!pipeArmed.value||!drawing||!canEdit.value||props.pendingKeys.length)return
 if(drawing.objects.length>=SCENE_OBJECT_LIMIT){error.value='画面图元已达上限';return}
 const layer=insertionLayer(drawing)
 if(!layer)return
 const direct=pipeMode.value!=='orthogonal'
 const path=direct?directPathGeometry(waypoints.map(w=>w.point)):orthogonalPipePathGeometry(waypoints)
 if(!path||typeof layer.id!=='string'||!layer.id){error.value='管线端点或图层无效';return}
 const id='pipe-'+crypto.randomUUID().replaceAll('-','')
 const index=drawing.objects.length
 const topology=createPipeTopology(waypoints)
 if(topology&&direct)topology.routing='direct'
 const style=pipeMode.value==='orthogonal'?{stroke:'#476b86',strokeWidth:3}
  :pipeMode.value==='edge'?{stroke:'#888888',strokeWidth:1}
  :{stroke:'#40a9ff',strokeWidth:10,pipeBand:true,dashPattern:[20,30]}
 const object={id,type:'polyline',layerId:layer.id,z:index,...path,...(topology?{pipeTopology:topology}:{}),style,bindings:[],actions:[]}
 pipeArmed.value=false
 commitAppendedObjects([object],true,true)
}
const gridOn=ref(false), gridSnapOn=ref(false)
const searches=ref<Partial<Record<LeftTab,string>>>({})
const leftSearch=computed({get:()=>searches.value[leftTab.value]??'',set:(text:string)=>{searches.value[leftTab.value]=text}})
const leftTab=ref<LeftTab>('blueprints')
const inspectorTab=ref<InspectorTab>('style')
const bindingShortcut=shallowRef<BindingShortcut&{objectId:string}>()
const bottomTab=ref<BottomTab>('list')
const inspectorTabs:Array<{key:InspectorTab;label:string}>=[{key:'style',label:'样式'},{key:'animation',label:'动画'},{key:'interaction',label:'交互'},{key:'binding',label:'绑定概览'}]
const sceneStats=computed(()=>{const s=rowScene.value;const objs=Array.isArray(s?.objects)?s!.objects as Record<string,any>[]:[];let bound=0,unbound=0,warn=0;for(const o of objs){if(!o||typeof o!=='object')continue;const type=String(o.type||'');if(Array.isArray(o.bindings)&&o.bindings.length)bound++;else if(['rect','ellipse','text','polyline','image','group'].includes(type))unbound++;if(type==='placeholder')warn++;}return{objects:objs.length,bound,unbound,warn}})
function openDiagnostics(){
 bottomTab.value='diagnostics'
 if(narrowPanels.value)openInspector()
 if(layout.value.collapsedBottom)togglePanelCollapsed('bottom')
}
const viewportEl=ref<HTMLElement|null>(null)
const scrollLeft=ref(0), scrollTop=ref(0), viewportWidth=ref(0), viewportHeight=ref(0)
const zoom=ref(1)

const pointer=ref<{x:number;y:number}|null>(null)
const panState=ref<{left:number;top:number;x:number;y:number}|null>(null)
// World coordinates are independent of the scrollable DOM rectangle.
const world=ref({x:0,y:0,right:0,bottom:0})
const startX=computed(()=>world.value.x)
const startY=computed(()=>world.value.y)
const canvasWidth=computed(()=>Math.max(world.value.right,num(canvas.value.width))-startX.value)
const canvasHeight=computed(()=>Math.max(world.value.bottom,num(canvas.value.height))-startY.value)
const workspaceSize=computed(()=>({width:canvasWidth.value,height:canvasHeight.value,x:startX.value,y:startY.value}))
const marginShift=ref({x:0,y:0})
function resetMargins(){marginShift.value={x:0,y:0}}
function resetWorkspace(){
 resetMargins()
 world.value={x:0,y:0,right:0,bottom:0}
}
function includeWorldBox(box:{x:number;y:number;width:number;height:number},preserve=true){
 const old=world.value
 const x=Math.min(old.x,Math.floor(box.x)),y=Math.min(old.y,Math.floor(box.y))
 const right=Math.max(old.right,Math.ceil(box.x+box.width)),bottom=Math.max(old.bottom,Math.ceil(box.y+box.height))
 if(!Number.isFinite(x+y+right+bottom))return false
 if(x===old.x&&y===old.y&&right<=canvasWidth.value+x&&bottom<=canvasHeight.value+y)return true
 const anchor={x:sceneScrollX.value,y:sceneScrollY.value}
 world.value={x,y,right,bottom}
 // Consume the margin on the side that grew. Re-centering on drop would
 // move the object away from the pointer when scrollLeft/Top are clamped.
 if(preserve)marginShift.value={
  x:-anchor.x+x*zoom.value-marginX.value,
  y:-anchor.y+y*zoom.value-marginY.value,
 }
 if(preserve)void nextTick(()=>{
  const el=viewportEl.value
  if(!el)return
  el.scrollLeft=anchor.x+insetX.value
  el.scrollTop=anchor.y+insetY.value
  syncScroll()
 })
 return true
}
function loadWorkspace(){
 resetWorkspace()
 const raw=toRaw(scene.value)
 if(flatPrimitivesStayInCanvas(raw))return
 const compiled=compileScene(raw)
 const box=compiled&&contentBounds(compiled.includedEntries)
 if(box)includeWorldBox(box,false)
}
watch(()=>props.screenId,()=>{wheel.cancel();fittedWorkspaceKey='';zoom.value=1})
const pageFill=computed(()=>canvasBackgroundFill(canvas.value.background))
// Share the same centered origin across the DOM, rulers, hit testing and minimap.
const marginX=computed(()=>Math.max(pad,(viewportWidth.value-canvasWidth.value*zoom.value)/2))
const marginY=computed(()=>Math.max(pad,(viewportHeight.value-canvasHeight.value*zoom.value)/2))
watch([zoom,viewportWidth,viewportHeight],resetMargins,{flush:'sync'})
const paddingX=computed(()=>Math.max(pad,Math.min(2*marginX.value-pad,marginX.value+marginShift.value.x)))
const paddingY=computed(()=>Math.max(pad,Math.min(2*marginY.value-pad,marginY.value+marginShift.value.y)))
const insetX=computed(()=>paddingX.value-startX.value*zoom.value)
const insetY=computed(()=>paddingY.value-startY.value*zoom.value)
const sceneScrollX=computed(()=>scrollLeft.value-insetX.value)
const sceneScrollY=computed(()=>scrollTop.value-insetY.value)
watch([zoom,insetX,insetY,()=>windowBox.value.x,()=>windowBox.value.y,()=>windowBox.value.width,()=>windowBox.value.height],
 ([scale],[previous])=>{resizeSurface();if(scale!==previous)renderSelectionOverlays()},{flush:'post'})
const minimumZoom=computed(()=>Math.min(.25,fitZoom(Math.max(CANVAS_MAX_SIZE,canvasWidth.value),Math.max(CANVAS_MAX_SIZE,canvasHeight.value),viewportWidth.value,viewportHeight.value,pad)))
const canvasTabs=inject<ShallowRef<HTMLElement|null>|null>('canvasTabs',null)
const hasTabHost=canvasTabs!==null
function setTabHost(el:unknown){if(canvasTabs)canvasTabs.value=el as HTMLElement|null}
const activeScreenName=computed(()=>typeof props.screenName==='string'&&props.screenName.trim()?props.screenName.trim():'当前画面')
const screenList=computed(()=>Array.isArray(props.screens)?props.screens.filter(item=>!!item&&typeof item.id==='string'&&typeof item.name==='string'):[])
function setToolMode(mode:'select'|'pan'){cancelPlacement();pipeArmed.value=false;toolMode.value=mode;panState.value=null}
function toggleGrid(){gridOn.value=!gridOn.value;if(!gridOn.value)gridSnapOn.value=false}
function toggleGridSnap(){
 gridSnapOn.value=!gridSnapOn.value
 if(gridSnapOn.value)gridOn.value=true
}
function syncScroll(){if(contextActions.value.length)closeCanvasMenu();const el=viewportEl.value;if(!el)return;if(typeof el.scrollLeft==='number')scrollLeft.value=el.scrollLeft;if(typeof el.scrollTop==='number')scrollTop.value=el.scrollTop}
function measureViewport(){const el=viewportEl.value;if(!el)return;if(typeof el.clientWidth==='number')viewportWidth.value=el.clientWidth;if(typeof el.clientHeight==='number')viewportHeight.value=el.clientHeight}
function onWindowResize(){
 if(contextActions.value.length)closeCanvasMenu()
 const narrow=inNarrowEditor()
 const changed=narrow!==narrowPanels.value
 narrowPanels.value=narrow
 if(changed)narrowPanel.value=null
 if(!narrow)layout.value=fitLayoutToWindow(layout.value)
 if(changed){void nextTick(()=>{resizeSurface();measureViewport()});return}
 resizeSurface()
 measureViewport()
}
function centerScroll(){const el=viewportEl.value;if(!el)return;const next=centerScrollTarget(canvasWidth.value,canvasHeight.value,zoom.value,viewportWidth.value,viewportHeight.value,pad);if(typeof el.scrollLeft==='number'){el.scrollLeft=next.left;el.scrollTop=next.top}syncScroll()}
function applyZoom(next:number,anchor?:{x:number;y:number;clientX:number;clientY:number}){
 if(!anchor)wheel.cancel()
 if(!usable.value)return
 const value=clampZoom(next,minimumZoom.value)
 if(value===zoom.value)return
 const center=anchor??anchorFromViewport(sceneScrollX.value,sceneScrollY.value,viewportWidth.value,viewportHeight.value,0,zoom.value)
 zoom.value=value
 void nextTick(()=>{
  const el=viewportEl.value
  if(!el)return
  el.scrollLeft=insetX.value+center.x*zoom.value-(anchor?.clientX??viewportWidth.value/2)
  el.scrollTop=insetY.value+center.y*zoom.value-(anchor?.clientY??viewportHeight.value/2)
  syncScroll()
 })
}
function zoomBy(direction:number){applyZoom(zoomStep(zoom.value,direction,minimumZoom.value))}
let fittedWorkspaceKey=''
function maybeInitialFit(){if(!usable.value)return;const key=String(props.screenId||'')+'|'+canvasWidth.value+'x'+canvasHeight.value;if(fittedWorkspaceKey===key)return;measureViewport();if(viewportWidth.value<=0||viewportHeight.value<=0)return;fittedWorkspaceKey=key;if(canvasWidth.value*zoom.value>viewportWidth.value-pad*2||canvasHeight.value*zoom.value>viewportHeight.value-pad*2)fitWorkspace()}
function fitCanvas(){
 if(!usable.value)return
 loadWorkspace()
 measureViewport()
 fitWorkspace()
}
function fitWorkspace(){wheel.cancel();zoom.value=clampZoom(fitZoom(canvasWidth.value,canvasHeight.value,viewportWidth.value,viewportHeight.value,pad),minimumZoom.value);void nextTick(centerScroll)}
let wheelPoint:{x:number;y:number}|undefined
const wheel=createWheelZoom(zoomAtPointer)
function onCanvasWheel(event:WheelEvent){
 if(!event.ctrlKey||!event.deltaY||!usable.value)return
 event.preventDefault()
 wheel.push(event,zoom.value,minimumZoom.value)
}
function zoomAtPointer(next:number,px:number,py:number,newAnchor:boolean){
 const el=viewportEl.value
 if(!el||!usable.value)return
 const box=el.getBoundingClientRect()
 if(!box.width||!box.height)return
 measureViewport()
 const clientX=px-box.left,clientY=py-box.top
 if(newAnchor||!wheelPoint)wheelPoint={x:(clientX+sceneScrollX.value)/zoom.value,y:(clientY+sceneScrollY.value)/zoom.value}
 const {x,y}=wheelPoint
 if(next===zoom.value)return
 if(next<zoom.value){
  const side=expandedSide(viewportWidth.value,viewportHeight.value,pad,next,CANVAS_MAX_SIZE)
  const extend=(start:number,size:number,base:number,point:number,client:number,visible:number)=>{
   const span=Math.max(size,side)
   const centered=(base-span)/2
   // Keep the mouse anchor visible, even when zooming towards a corner.
   const desired=Math.min(point-(client-pad)/next,Math.max(centered,point+(visible-client-pad)/next-span))
   const low=Math.round(Math.max(start+size-span,Math.min(start,desired)))
   return {low,high:low+span}
  }
  const h=extend(startX.value,canvasWidth.value,num(canvas.value.width),x,clientX,viewportWidth.value)
  const v=extend(startY.value,canvasHeight.value,num(canvas.value.height),y,clientY,viewportHeight.value)
  world.value={x:h.low,y:v.low,right:h.high,bottom:v.high}
 }
 applyZoom(next,{x,y,clientX,clientY})
}
// Pointer coordinates are informational. Sample at screen refresh rate rather
// than triggering a layout read and Vue update for every raw mousemove.
let pointerFrame=0, pendingPointer:{x:number;y:number}|null=null
function showPointer(){
 pointerFrame=0
 const position=pendingPointer;pendingPointer=null
 if(!position)return
 const point=scenePointFromClient(position.x,position.y)
 if(!point){pointer.value=null;return}
 const x=Math.round(point.x),y=Math.round(point.y)
 if(pointer.value?.x!==x||pointer.value.y!==y)pointer.value={x,y}
}
function onCanvasMove(event:MouseEvent){
 pendingPointer={x:event.clientX,y:event.clientY}
 if(pointerFrame)return
 if(typeof requestAnimationFrame==='function')pointerFrame=requestAnimationFrame(showPointer)
 else showPointer()
}
function onCanvasLeave(){
 selectionPress=null
 if(pointerFrame)cancelAnimationFrame(pointerFrame)
 pointerFrame=0;pendingPointer=null;pointer.value=null
}
const spacePan=ref(false)
function finishSpacePan(){spacePan.value=false}
function panDown(event:PointerEvent){if(event.button!==0)return;const el=viewportEl.value;if(!el)return;event.preventDefault();panState.value={left:scrollLeft.value,top:scrollTop.value,x:event.clientX,y:event.clientY};const target=event.currentTarget as HTMLElement|null;if(target&&typeof target.setPointerCapture==='function')target.setPointerCapture(event.pointerId)}
function panMove(event:PointerEvent){const state=panState.value;if(!state)return;const el=viewportEl.value;if(!el)return;const next=dragScroll(state.left,state.top,state.x,state.y,event.clientX,event.clientY);if(!next)return;if(typeof el.scrollLeft==='number'){el.scrollLeft=next.left;el.scrollTop=next.top}syncScroll()}
function panUp(){panState.value=null}
function locateViewport(point:{x:number;y:number}){const el=viewportEl.value;if(!el)return;const left=Math.max(0,insetX.value+point.x*zoom.value-viewportWidth.value/2),top=Math.max(0,insetY.value+point.y*zoom.value-viewportHeight.value/2);if(typeof el.scrollLeft==='number'){el.scrollLeft=left;el.scrollTop=top}syncScroll()}
// Preserve the actual scroll origin even where the viewport overlaps the canvas margin.
// SceneMinimap clips the drawn rectangle but drags relative to this unclipped center.
const overviewWindow=computed(()=>({
 x:sceneScrollX.value/zoom.value,y:sceneScrollY.value/zoom.value,
 width:viewportWidth.value/zoom.value,height:viewportHeight.value/zoom.value,
}))
const minimapView=computed(()=>{
 const view=computeMinimapView(canvasWidth.value,canvasHeight.value,scrollLeft.value-paddingX.value,scrollTop.value-paddingY.value,viewportWidth.value,viewportHeight.value,0,zoom.value)
 return {...view,x:view.x+startX.value,y:view.y+startY.value}
})
function selectObject(id:string,additive=false){
 const drawing=scene.value,object=drawing?.objects?.find((item:Obj)=>item.id===id)
 if(!drawing||!object||objectLayer(drawing,object)?.selectable===false)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 applySelection(toggleSelection(selectedIds.value,id,additive).ids)
 const box=objectDisplayBox(drawing,object)
 if(!additive&&box&&viewportWidth.value&&viewportHeight.value){
  const x=box.x+box.width/2,y=box.y+box.height/2,view=minimapView.value
  if(x<view.x||y<view.y||x>view.x+view.width||y>view.y+view.height)locateViewport({x,y})
 }
}
const bindingAuditOpen=ref(false)
const bindingAuditError=ref('')
function showBindingAudit(){bindingAuditError.value='';bindingAuditOpen.value=true}
function locateAuditedObject(id:string){
 const object=sceneObject(id)
 if(!scene.value||!object||!selectable(object)||props.pendingKeys.length){
  bindingAuditError.value='该图元当前不可定位，请检查图层可见性或可选中权限。'
  return
 }
 bindingAuditError.value=''
 bindingAuditOpen.value=false
 openInspector()
 // Switch to the existing binding editor. Do not switch the object-list tab
 // or remove its search just to center an object on the canvas.
 void nextTick(()=>{
  measureViewport()
  selectObject(id)
  inspectorTab.value='style'
 })
}
function locateObject(id:string):boolean{
 if(!scene.value?.objects?.some((item:Obj)=>item.id===id)||props.pendingKeys.length)return false
 openInspector()
 layout.value.collapsedBottom=false
 bottomTab.value='list'
 void nextTick(()=>{measureViewport();selectObject(id)})
 return true
}
defineExpose({locateObject})
function assetURL(hash:unknown){if(!props.screenId||typeof hash!=='string'||!/^[0-9a-f]{64}$/.test(hash))return '';return '/api/v1/screens/'+props.screenId+'/assets/'+hash}
const pipeHints={edge:'普通连线 · 在节点间拖动 · Esc 取消',flow:'节点管道 · 在节点间拖动 · Esc 取消',
 path:'自由管道 · 单击加点 · 双击或 Enter 完成 · Backspace 退点 · Esc 取消',
 orthogonal:'正交管道 · 单击起止 · Alt 加中间点 · Shift 切换转角 · Backspace 退点 · Esc 取消'}
const statusMessage=computed(()=>error.value || (placement.value?'单击放置 · 拖动定尺寸 · Esc 取消'
 :pipeArmed.value?pipeHints[pipeMode.value]:historyNotice.value||props.notice||'就绪'))
// ---------- 矩形框选（选择工具下在画布空白处拖拽；Shift 追加；Esc 取消） ----------
const MARQUEE_THRESHOLD=3
const marquee=ref<{x:number;y:number;width:number;height:number}|null>(null)
let marqueeState:{startX:number;startY:number;additive:boolean}|null=null
function scenePointFromClient(clientX:number,clientY:number):{x:number;y:number}|null{
 const el=viewportEl.value
 if(!el||typeof el.getBoundingClientRect!=='function')return null
 return scenePointAt(clientX,clientY,el.getBoundingClientRect(),sceneScrollX.value,sceneScrollY.value,0,zoom.value)
}
function objectsInMarquee(box:{x:number;y:number;width:number;height:number}):string[]{return scene.value?collectObjectsInMarquee(scene.value,box):[]}
function objectsInLasso(poly:Array<{x:number;y:number}>):string[]{return scene.value?collectObjectsInLasso(scene.value,poly):[]}
function pointHitsSceneObject(x:number,y:number):boolean{const document=scene.value;return document?readScene(document,()=>pointHitsObjectInScene(document,x,y)):false}
const marqueeOwner=Symbol('marquee'),lassoOwner=Symbol('lasso')
function cancelMarquee(){marqueeState=null;marquee.value=null;toolLayer.clear(marqueeOwner)}
// ---------- 套索（选择工具下多边形框选；Shift 追加；Esc 取消） ----------
const selectionMode=ref<'rect'|'lasso'>('rect')
let lassoState:{additive:boolean;points:Array<{x:number;y:number}>;coords:number[]}|null=null
function setSelectionMode(mode:'rect'|'lasso'){cancelPlacement();pipeArmed.value=false;toolMode.value='select';selectionMode.value=mode}
function cancelLasso(){lassoState=null;toolLayer.clear(lassoOwner)}
function paintSelectionTool(){
 const z=zoom.value,{primary,tint}=toolPalette.value
 if(lassoState&&lassoState.points.length>1){
  toolLayer.show(lassoOwner,[{kind:'line',props:{points:lassoState.coords,fill:tint,
    stroke:primary,strokeWidth:1.5/z,dashPattern:[6/z,4/z]}}])
 }else if(marquee.value){
  toolLayer.show(marqueeOwner,[{kind:'rect',props:{...marquee.value,stroke:primary,fill:tint,
    strokeWidth:1/z,dashPattern:[3/z,3/z]}}])
 }else toolLayer.clear(marqueeOwner)
}
watch([zoom,toolPalette],()=>{if(marqueeState||lassoState)paintSelectionTool()})
function onTemporaryPanDown(event:PointerEvent){
 hitRetainedNode=false
 selectionPress=event.button===0&&usable.value&&!spacePan.value&&toolMode.value==='select'&&selectedIds.value.length>1
  &&!event.shiftKey&&!event.ctrlKey&&!event.metaKey
  ?{pointerId:event.pointerId,x:event.clientX,y:event.clientY,blocked:false}:null
 wheel.cancel()
 if((!spacePan.value&&toolMode.value!=='pan')||event.button!==0)return
 event.stopPropagation() // The retained Leafer node must not start a drag during either pan gesture.
 panDown(event)
}
function onCanvasPointerDown(event:PointerEvent){
 if(event.button===0&&usable.value&&!inlineText.value&&!(event.target as HTMLElement|null)?.closest?.('input,textarea,select,button,[contenteditable]'))
  viewportEl.value?.focus?.({preventScroll:true})
 if(toolMode.value==='pan'){panDown(event);return}
 if(overlayPointerActive){overlayPointerActive=false;return}
 if(!usable.value||event.button!==0||props.pendingKeys.length||hitRetainedNode)return
 const point=scenePointFromClient(event.clientX,event.clientY)
 if(!point||pointHitsSceneObject(point.x,point.y))return
 const additive=!!(event.shiftKey||event.ctrlKey||event.metaKey)
 if(selectionMode.value==='lasso'){
  lassoState={additive,points:[point],coords:[point.x,point.y]}
  const target=event.currentTarget as HTMLElement|null
  if(target&&typeof target.setPointerCapture==='function'){try{target.setPointerCapture(event.pointerId)}catch{/* 指针捕获不可用 */}}
  event.preventDefault()
  return
 }
 marqueeState={startX:point.x,startY:point.y,additive}
 marquee.value=null
 const target=event.currentTarget as HTMLElement|null
 if(target&&typeof target.setPointerCapture==='function'){try{target.setPointerCapture(event.pointerId)}catch{/* 指针捕获不可用时仍可拖拽 */}}
 event.preventDefault()
}
function onCanvasPointerMove(event:PointerEvent){
 const press=selectionPress
 if(press?.blocked&&event.pointerId===press.pointerId&&(event.buttons&1)&&
   Math.max(Math.abs(event.clientX-press.x),Math.abs(event.clientY-press.y))>=MARQUEE_THRESHOLD){
  selectionPress=null
  error.value='选中对象包含无法安全移动的图元，未执行拖动'
  return
 }
 if(panState.value){panMove(event);return}
 if(lassoState){
  const point=scenePointFromClient(event.clientX,event.clientY)
  if(!point)return
  const {points,coords}=lassoState,last=points[points.length-1]
  if(Math.abs(point.x-last.x)+Math.abs(point.y-last.y)>=1){
   points.push(point);coords.push(point.x,point.y)
   paintSelectionTool()
  }
  return
 }
 const state=marqueeState
 if(!state)return
 const point=scenePointFromClient(event.clientX,event.clientY)
 if(!point)return
 const x=Math.min(state.startX,point.x),y=Math.min(state.startY,point.y)
 const width=Math.abs(point.x-state.startX),height=Math.abs(point.y-state.startY)
 marquee.value=width>=MARQUEE_THRESHOLD||height>=MARQUEE_THRESHOLD?{x,y,width,height}:null
 paintSelectionTool()
}
function onCanvasPointerCancel(){
 selectionPress=null
 cancelGroupDrag()
 if(overlayDrag){
  const {leader}=overlayDrag
  cancelledDragLeader=String(leader.object.id)
  leader.shape.x=leader.x;leader.shape.y=leader.y
  renderSelectionOverlays()
 }
 overlayPointerActive=false;cancelMarquee();cancelLasso();panUp()
}
function onCanvasPointerUp(event:PointerEvent){
 selectionPress=null
 // A group click can arm a drag without ever moving a node or emitting END.
 if(groupDrag?.items.every(item=>item.shape.x===item.x&&item.shape.y===item.y)){
  const click=groupDrag.collapseTo
  groupDrag=null
  if(click)applySelection([click])
 }
 overlayPointerActive=false
 if(panState.value){panUp();return}
 if(lassoState){
  const state=lassoState,path=state.points
  cancelLasso()
  if(path.length<3)return
  const additive=state.additive||!!(event&&event.shiftKey)
  const next:string[]=additive?[...selectedIds.value]:[]
  for(const id of canvasSelectionIds(objectsInLasso(path)))next.push(id)
  applySelection(next);error.value='';return
 }
 const state=marqueeState
 if(!state)return
 const box=marquee.value
 cancelMarquee()
 if(!box)return
 const additive=state.additive||!!(event&&event.shiftKey)
 const next:string[]=additive?[...selectedIds.value]:[]
 for(const id of canvasSelectionIds(objectsInMarquee(box)))next.push(id)
 applySelection(next)
 error.value=''
}
// ---------- 面板调宽/折叠（仅界面布局，不写入 Scene；localStorage 持久化） ----------
// Narrow panels are overlays, not a modification of the desktop layout.
type SidePanel='left'|'right'
const inNarrowEditor=()=>{const width=windowWidthSafe();return width>0&&width<=740}
const narrowPanels=ref(inNarrowEditor())
const narrowPanel=ref<SidePanel|null>(null)
const leftPanel=ref<HTMLElement|null>(null)
const rightPanel=ref<HTMLElement|null>(null)
const editorRoot=ref<HTMLElement|null>(null)
const layout=ref<PanelLayout>(loadStoredLayout(narrowPanels.value?0:undefined)??{...DEFAULT_LAYOUT})
const leftHidden=computed(()=>narrowPanels.value?narrowPanel.value!=='left':layout.value.collapsedLeft)
const rightHidden=computed(()=>narrowPanels.value?narrowPanel.value!=='right':layout.value.collapsedRight)
function openInspector(){
 if(narrowPanels.value)narrowPanel.value='right'
 else layout.value.collapsedRight=false
}
function closeNarrowPanel(kind:SidePanel){
 if(narrowPanel.value!==kind)return
 const panel=kind==='left'?leftPanel.value:rightPanel.value
 const restoreFocus=panel?.contains(document.activeElement)
 narrowPanel.value=null
 if(restoreFocus)editorRoot.value?.querySelector<HTMLElement>(`button[aria-controls="editor-panel-${kind}"]`)?.focus()
}
function escapeNarrowPanel(kind:SidePanel,event:KeyboardEvent){
 if(!narrowPanels.value||event.defaultPrevented||event.isComposing)return
 if((event.target as HTMLElement|null)?.closest?.('input,textarea,select,[contenteditable],[role=dialog]'))return
 if(narrowPanel.value!==kind)return
 event.preventDefault()
 closeNarrowPanel(kind)
}
const leftWidth=computed(()=>layout.value.collapsedLeft?RAIL_WIDTH:layout.value.left)
const rightWidth=computed(()=>layout.value.collapsedRight?RAIL_WIDTH:layout.value.right)
const bottomHeight=computed(()=>layout.value.collapsedBottom?30:Math.max(layout.value.bottom,bottomTab.value==='layers'?230:120))
const panelResize=createPanelResizeInteraction(typeof window==='undefined'?undefined:window,()=>layout.value,next=>{layout.value=next},()=>persistLayout(layout.value))
function startPanelResize(kind:ResizeKind,event:PointerEvent){panelResize.start(kind,event)}
function resetPanelSize(kind:ResizeKind){layout.value=resetPanelValue(layout.value,kind);persistLayout(layout.value);void nextTick(measureViewport)}
function togglePanelCollapsed(kind:'left'|'right'|'bottom'){
 if(narrowPanels.value&&kind!=='bottom'){
  if(narrowPanel.value===kind)closeNarrowPanel(kind)
  else narrowPanel.value=kind
  return
 }
 const fitted=Math.abs(zoom.value-fitZoom(canvasWidth.value,canvasHeight.value,viewportWidth.value,viewportHeight.value,pad))<.001
 if(kind==='left')layout.value.collapsedLeft=!layout.value.collapsedLeft;else if(kind==='right')layout.value.collapsedRight=!layout.value.collapsedRight;else layout.value.collapsedBottom=!layout.value.collapsedBottom
 persistLayout(layout.value)
 void nextTick(fitted&&kind!=='bottom'?fitCanvas:measureViewport)
}
// ---------- 画面设置（画布尺寸/背景；使用画布字段事务，图元记录不受影响） ----------
const canvasSettingsOpen=ref(false)
const canvasSettingsError=ref('')
const canvasSettingsForm=ref<CanvasSettingsDraft>(canvasSettingsDraft(null))
function acknowledgeCanvasInput(marker:string){
 if(marker&&panelScene.value){lastEmitted=panelScene.value;emit('change',panelScene.value,marker)}
}
function recordCanvasChange(canvasRecord:Obj,marker:string){
 if(!scene.value)return
 const planned=planCanvasHistory(panelScene.value,canvasRecord)
 if(!planned){
  scene.value.canvas=canvasRecord
  commit(marker)
  return
 }
 if(!planned.patch){acknowledgeCanvasInput(marker);return}
 scene.value.canvas=canvasRecord
 const notice=commitCanvasHistory({undo:undoStack.value,redo:redoStack.value},planned.patch)
 if(notice)historyNotice.value=notice
 checkpoint=undefined
 emitSnapshot(planned.snapshot,marker,draw)
}

function changeCanvas(key:string,event:Event){
 if(!scene.value)return
 const input=event.target as HTMLInputElement|HTMLSelectElement, marker=input.dataset.editorKey||''
 if(props.pendingKeys.some(pending=>pending!==marker)){
  error.value='请先修正尚未应用的图元属性'
  if(input.tagName==='SELECT')input.value=String(canvasSettingsDraft(scene.value)[key as keyof CanvasSettingsDraft]??'')
  return
 }
 let field=key,value:unknown=input.value
 if(key==='width'||key==='height'){
  value=normalizeCanvasDimension(input.value)
  if(value===null){error.value=`画布${key==='width'?'宽度':'高度'}需为 1–50000 的整数`;return}
 }else if(key==='background'){
  const next=normalizeCanvasColor(input.value)
  if(!next){error.value='背景颜色无效';return}
  const alpha=canvasSettingsDraft(scene.value).alpha
  value=alpha&&alpha.toLowerCase()!=='ff'?next+alpha.toLowerCase():next
 }else if(key==='transparent'){
  field='background'
  const draft=canvasSettingsDraft(scene.value)
  value=(input as HTMLInputElement).checked?'none':draft.color+(draft.alpha??'')
 }else{
  const choices:Record<string,string[]>={fit:['none','contain','cover','width','height'],align:['top-left','center'],overflow:['auto','hidden']}
  if(!choices[key]?.includes(input.value)){error.value='画面设置无效';return}
 }
 const current=record(scene.value.canvas)
 error.value=''
 recordCanvasChange(Object.is(current[field],value)?current:{...current,[field]:value},marker)
}
function finishCanvasInput(key:string,event:Event){const marker=(event.target as HTMLInputElement).dataset.editorKey;if(marker&&props.pendingKeys.includes(marker))changeCanvas(key,event)}
function cancelCanvasInput(event:KeyboardEvent){
 const input=event.target as HTMLInputElement,marker=input.dataset.editorKey||'',key=marker.slice('canvas:'.length)
 if(!marker.startsWith('canvas:')||(key!=='width'&&key!=='height')||!scene.value)return
 input.value=String(record(scene.value.canvas)[key]??'');error.value=''
 if(props.pendingKeys.includes(marker))acknowledgeCanvasInput(marker)
}
function openCanvasSettings(){
 if(!scene.value){error.value='画面数据无效，无法修改画面设置';return}
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 canvasSettingsForm.value=canvasSettingsDraft(scene.value)
 canvasSettingsError.value=''
 canvasSettingsOpen.value=true
}
function closeCanvasSettings(){canvasSettingsOpen.value=false;canvasSettingsError.value=''}
function submitCanvasSettings(){
 if(!scene.value){canvasSettingsError.value='画面数据无效，无法应用画面设置';return}
 const result=validateCanvasSettings(canvasSettingsForm.value)
 if(!result.ok){canvasSettingsError.value=result.message;return}
 const applied=applySceneCanvasSettings(scene.value,result.settings)
 if(!applied){canvasSettingsError.value='画面数据无效，无法应用画面设置';return}
 canvasSettingsOpen.value=false;canvasSettingsError.value=''
 if(!applied.changed){error.value='';return}
 error.value=''
 recordCanvasChange(record(applied.scene.canvas),'canvas:settings')
}
// ---------- 左侧资源插入（真实基础图元组合，不伪造素材） ----------
function insertPresetItem(item:{kind:string;key:string;label:string;meta:string;glyph:string;objects:unknown[]}){
 if(!canEdit.value||!scene.value)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 const baseId=(item.kind==='icon'?'icon':'gallery')+'-'+crypto.randomUUID().replaceAll('-','').slice(0,16)
 const objects=buildEditorPresetAppend(scene.value,item,baseId)
 if(!objects){error.value='插入失败：请检查图层、图元数量或预设数据';return}
 if(item.key==='flat-svg'||item.kind==='template')commitAppendedObjects(objects)
 else armPlacement(item.key,objects)
}
function insertCatalogItem(item:{key:string;kind:'component'|'curve'|'arrow'|'rect'|'ellipse'|'polyline'|'text'}){
 if(!canEdit.value||!scene.value)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 if(item.kind==='component'){addComponent(item.key==='valve'?'valve':'pump');return}
 if(item.kind==='curve'){addCurve();return}
 if(item.kind==='arrow'){addArrow();return}
 add(item.kind)
}
function insertResourceImage(asset:Record<string,any>){
 if(!canEdit.value||!scene.value)return
 if(props.pendingKeys.length){error.value='请先修正尚未应用的图元属性';return}
 if(!assetInsertable(asset)){error.value='该资源不是当前画面可插入的图片资源';return}
 const object=planAssetImageAppend(scene.value,asset)
 if(!object){error.value='插入图片失败：请检查图层、资源引用或图元数量';return}
 error.value=''
 armPlacement(String(asset.hash),[object])
}
function assetInsertable(asset:Record<string,any>):boolean{
 return !!props.screenId&&/^[0-9a-f]{64}$/.test(String(asset.hash??''))&&(asset.mime==='image/png'||asset.mime==='image/jpeg')&&asset.kind==='image'
}
// ---------- 高级配置入口：由画面页打开抽屉并预选当前对象 ----------
function openAdvanced(kind:'binding'|'navigation'){if(kind==='binding')showBindingAudit();else emit('open-advanced',kind)}
function configurePointBinding(request:BindingShortcut){
 if(selectedIds.value.length!==1||!selected.value||props.pendingKeys.length)return
 inspectorTab.value='style'
 openInspector()
 bindingShortcut.value={...request,objectId:String(selected.value.id)}
}
function insertUploadedImage(value:unknown){
 if(!canEdit.value||props.pendingKeys.length)return
 const next=forkEditorDraft(value)
 if(!next)return
 scene.value=next
 commit()
}
function requestOpenScreen(id:string){if(typeof id!=='string'||!id||id===props.screenId)return;emit('open-screen',id)}
// Dropped files use the same new-drawing dialog as the toolbar.
const importDropping=ref(false)
function onImportDragOver(e:DragEvent){if(!e.dataTransfer?.types?.includes('Files'))return;e.preventDefault();importDropping.value=true}
function onImportDragLeave(e:DragEvent){if(e.currentTarget===e.target)importDropping.value=false}
function onImportDrop(e:DragEvent){importDropping.value=false;const file=e.dataTransfer?.files?.[0];if(!file)return;e.preventDefault();const name=file.name.toLowerCase();if(!/\.(mgp|json|zip)$/.test(name))return;emit('import-file',file)}
const findOpen=ref(false)
function openFind(){
 if(!scene.value||props.pendingKeys.length)return
 cancelPlacement()
 pipeArmed.value=false
 findOpen.value=true
}
function findSelect(ids:string[]){
 findOpen.value=false
 applySelection(ids)
 bottomTab.value='list'
 openInspector()
 layout.value.collapsedBottom=false
}
function applyFind(changes:{id:string;field:string;value:string}[]){
 const drawing=scene.value
 if(!drawing||props.pendingKeys.length)return
 const edits=new Map(changes.map(c=>[c.id,c]))
 const ids=[...edits.keys()]
 const objects=readScene(drawing,()=>editorObjectsByIds(drawing,ids).filter(o=>objectPropertiesEditable(drawing,o)))
 const renames=resolveObjectRenames(drawing,new Map(objects.flatMap(o=>{const edit=edits.get(String(o.id))!;return edit.field==='文字'?[]:[[String(o.id),edit.value] as const]})))
 const before=objects.map(o=>JSON.stringify(toRaw(o)))
 for(const o of objects){
  const edit=edits.get(String(o.id))!
  if(edit.field==='文字')o.geometry={...record(o.geometry),text:edit.value}
  else o.name=renames.get(String(o.id))??edit.value
 }
 findOpen.value=false
 if(objects.length)commitProperties(objects,before,'',()=>draw(ids))
}
watch(()=>props.screenId,()=>{findOpen.value=false;focusedLayer.value=''})
function onToolbarEditMenu(name:'duplicate'|'group'|'ungroup'|'copy'|'paste'|'select-all'|'clear-selection'){
 if(name==='duplicate')duplicate()
 else if(name==='group')groupSelection()
 else if(name==='ungroup')ungroupSelection()
 else if(name==='copy')copySelection()
 else if(name==='paste')pasteClipboard()
 else if(name==='select-all')selectAll()
 else applySelection([])
}
watch(scene,value=>{if(inlineText.value?.document!==value)inlineText.value=null})
watch(selectedIds,()=>{if(!leafer||!scene.value||!usable.value)return;renderSelectionOverlays()})
function onCanvasKeydown(event:KeyboardEvent){
 // Extra commands belong to the focused canvas, never to the browser chrome,
 // inline editor, inspector, dialog, or pipe tool.
 if(event.target!==event.currentTarget||event.defaultPrevented||event.isComposing||event.keyCode===229
  ||event.altKey||canvasSettingsOpen.value||inlineText.value||!usable.value||pipeArmed.value)return
 if(event.key==='ContextMenu'||(event.shiftKey&&event.key==='F10')){void showCanvasMenu(event);return}
 if(placement.value){
  if(event.key==='Escape'){event.preventDefault();cancelPlacement()}
  else if(event.key==='Enter'){
   event.preventDefault()
   const plan=placement.value
   const view=minimapView.value
   finishPlacement(placeItems(plan,{x:Math.max(startX.value,Math.round(view.x+(view.width-plan.width)/2)),y:Math.max(startY.value,Math.round(view.y+(view.height-plan.height)/2))}))
  }
  return
 }
 const key=event.key.toLowerCase(), modifier=event.ctrlKey||event.metaKey
 if(!modifier&&key==='escape'&&(groupDrag||marqueeState||lassoState||panState.value||spacePan.value)){
  event.preventDefault()
  onCanvasPointerCancel()
  finishSpacePan()
  return
 }
 if(groupDrag||marqueeState||lassoState||panState.value)return
 let action:(()=>void)|undefined
 if(modifier){
  if(key==='s')action=()=>emit('save-shortcut')
  else if(!event.shiftKey&&key==='a')action=selectAll
  else if(!event.shiftKey&&key==='c'&&selectedIds.value.length)action=copySelection
  else if(!event.shiftKey&&key==='v'&&clipboard.value&&canEdit.value)action=pasteClipboard
  else if(!event.shiftKey&&key==='d'&&selectedIds.value.length&&canEdit.value)action=()=>duplicate(0)
  else if(key==='g'&&selectedIds.value.length&&canEdit.value)action=event.shiftKey?ungroupSelection:groupSelection
 }else if(!event.shiftKey&&key==='f')action=fitCanvas
 else if(key==='+'||key==='=')action=()=>zoomBy(1)
 else if(key==='-')action=()=>zoomBy(-1)
 else if(!event.shiftKey&&key===' '){event.preventDefault();spacePan.value=true;return}
 if(action){
  event.preventDefault()
  if(!event.repeat&&!props.pendingKeys.length)action()
  return
 }
 if(modifier||!canEdit.value||props.pendingKeys.length||toolMode.value!=='select'||spacePan.value)return
 const step=event.shiftKey?10:1
 const dx=event.key==='ArrowLeft'?-step:event.key==='ArrowRight'?step:0
 const dy=event.key==='ArrowUp'?-step:event.key==='ArrowDown'?step:0
 const drawing=scene.value
 if((!dx&&!dy)||!drawing||!selectedIds.value.length)return
 event.preventDefault()
 if(event.repeat)return // One undoable operation per physical key press.
 const items=selectionDragItems(drawing,selectedIds.value,true)
 if(!items||new Set(items.map(item=>item.object.layerId)).size!==1
  ||items.some(item=>item.shape.x!==item.x||item.shape.y!==item.y)){
  error.value='仅可微移同一图层内可移动的图元，未修改选区';return
 }
 const moves=readScene(drawing,()=>items.map(item=>{
  if(objectEditable(drawing,item.object)){
   const next=[...item.object.transform as number[]]
   next[4]+=dx;next[5]+=dy
   return next.every(Number.isFinite)?{transform:next,fastPath:true}:null
  }
  const next=planWorldObjectTranslation(drawing,item.object,dx,dy)
  return next?{transform:next,fastPath:false}:null
 }))
 if(moves.some(move=>!move))return
 const before=items.map(item=>JSON.stringify(toRaw(item.object)))
 let repaint=false
 for(const [index,{object}] of items.entries()){
  const previous=object.transform,move=moves[index]!
  object.transform=move.transform
  if(!move.fastPath||!updateDrawnPosition(object,previous))repaint=true
 }
 commitProperties(items.map(item=>item.object),before,'',repaint?()=>draw(items.map(item=>String(item.object.id))):renderSelectionOverlays)
}
function onKeydown(event:KeyboardEvent){
 if(findOpen.value)return
 if(placement.value&&event.key==='Escape'){event.preventDefault();cancelPlacement();return}
 if(placement.value)return
 if(event.defaultPrevented||canvasSettingsOpen.value||inlineText.value||pipeArmed.value
   ||event.isComposing||event.keyCode===229
   ||(event.target as HTMLElement|null)?.closest?.('input,textarea,select,[contenteditable]:not([contenteditable=false]),[role=dialog]'))return
 if(!usable.value||!scene.value)return
 if(event.key==='Escape'&&(marqueeState||marquee.value||lassoState)){event.preventDefault();cancelMarquee();cancelLasso();return}
 if(props.pendingKeys.length)return
 if((event.ctrlKey||event.metaKey)&&!event.altKey&&!event.isComposing){
  const key=event.key.toLowerCase()
  if(key==='z'||key==='y'){
   event.preventDefault()
   if(event.repeat)return
   historyStep(key==='y'||event.shiftKey?'redo':'undo')
   return
  }
 }
 if(!selectedIds.value.length||!isDeleteShortcut(event))return
 event.preventDefault()
 if(!event.repeat)remove()
}
function onEditorPageHide(event:PageTransitionEvent){
 // On reload release the large retained raster before the new document
 // mounts. Browsers that preserve a back/forward entry retain its canvas.
 if(!event.persisted&&drawnPositions.size>=10000)disposeCanvas()
}
let stopWatchingFonts: (()=>void) | undefined
onMounted(()=>{
 stopWatchingFonts=watchSceneFonts(()=>{
  for(const item of drawnPositions.values())if(item.object.type==='text')item.shape.forceUpdate?.('fontFamily')
 })
 load(props.scene)
 if(typeof document!=='undefined')document.addEventListener?.('keydown',onKeydown)
 if(typeof window!=='undefined'){window.addEventListener?.('resize',onWindowResize);window.addEventListener?.('blur',finishSpacePan);window.addEventListener?.('pagehide',onEditorPageHide)}
 void nextTick(measureViewport)
})
onBeforeUnmount(()=>{
 wheel.cancel()
 stopWatchingFonts?.()
 if(typeof document!=='undefined')document.removeEventListener?.('keydown',onKeydown)
 if(typeof window!=='undefined'){window.removeEventListener?.('resize',onWindowResize);window.removeEventListener?.('blur',finishSpacePan);window.removeEventListener?.('pagehide',onEditorPageHide)}
 panelResize.stop()
 cancelMarquee()
 onCanvasLeave()
 disposeCanvas()
})
</script>
<template>
 <section ref="editorRoot" class="scene-editor" :class="{'import-dropping':importDropping,'narrow-panels':narrowPanels}" @dragover="onImportDragOver" @dragleave="onImportDragLeave" @drop="onImportDrop">
  <EditorToolbar :placing="placement?.key" :save-disabled="saveDisabled" :preview-disabled="previewDisabled" :left-hidden="leftHidden" :right-hidden="rightHidden"
    @shape="insertShapePreset" @panel="togglePanelCollapsed" @save="emit('save-shortcut')" @preview="emit('preview-shortcut')" :rulers-on="rulersOn" @rulers="toggleRulers"
    :can-edit="canEdit" :usable="usable" :pending="pendingKeys.length>0" :selected-count="selectedIds.length" :multi-selected="multiSelected" :clipboard="clipboard" :undo-count="undoStack.length" :redo-count="redoStack.length" :tool-mode="toolMode" :selection-mode="selectionMode" :grid-on="gridOn" :grid-snap-on="gridSnapOn" :zoom-percent="Math.round(zoom*10000)/100" :pipe-mode="pipeMode" :pipe-armed="pipeArmed" @toggle-pipe="togglePipeTool" @edit-menu="onToolbarEditMenu" @tool="setToolMode" @selection-mode="setSelectionMode" @add="add" @insert-node="insertNode" @find="openFind" @add-component="addComponent" @add-curve="addCurve" @add-arrow="addArrow" @history="historyStep" @align="align" @distribute="distribute" @move-z="moveZ" @toggle-grid="toggleGrid" @toggle-grid-snap="toggleGridSnap" @zoom="zoomBy" @zoom-to="applyZoom" @fit="fitCanvas">
    <template #file-menu><slot name="file-menu"/></template>
    <template #file-tools><slot name="file-tools"/></template>
    <template #access-tools><slot name="access-tools"/></template>
  </EditorToolbar>
  <EditorAlerts :usable="usable" :placeholder-count="placeholderRows.length"/>

  <div class="editor-body">
   <aside id="editor-panel-left" ref="leftPanel" v-show="!leftHidden" class="editor-left" :style="narrowPanels?undefined:{width:leftWidth+'px'}" aria-label="资源面板" @keydown.esc="escapeNarrowPanel('left',$event)">
    <EditorLeftPanel @cancel-placement="cancelPlacement" :placing="placement?.key" :scene="scene" :preview-scene="panelScene" :screen-id="screenId" :active-screen-name="activeScreenName" :screen-list="screenList" :folders="folders" :can-edit="canEdit" :pending="pendingKeys.length>0" :active-tab="leftTab" :selected="selected??null" :selected-ids="selectedIds" :expected-version="screenVersion||0" :binding-disabled="bindingDisabled||false" v-model:search="leftSearch" @update:tab="cancelPlacement();leftTab=$event" @toggle-collapse="togglePanelCollapsed('left')" @open-screen="requestOpenScreen" @insert-preset="insertPresetItem" @insert-catalog="insertCatalogItem" @insert-reusable-template="insertReusableTemplate" @insert-asset="insertResourceImage" @insert-uploaded-image="insertUploadedImage" @configure-binding="configurePointBinding" @binding-saved="emit('binding-saved',$event)" @binding-uncertain="emit('binding-uncertain',$event)" @binding-busy="emit('binding-busy',$event)"/>
   </aside>
   <div v-if="!narrowPanels&&!leftHidden" class="panel-resizer panel-resizer-v" role="separator" aria-orientation="vertical" aria-label="调整左栏宽度" title="拖动调整左栏宽度，双击复位；布局保存到本机" @pointerdown="startPanelResize('left',$event)" @dblclick="resetPanelSize('left')"></div>

   <section class="editor-center" aria-label="画布工作区">
    <div ref="menuEl" popover="auto" role="menu" aria-label="画布操作" class="canvas-menu" @keydown.stop="onMenuKey" @contextmenu.prevent @toggle="!menuEl?.matches(':popover-open') && (contextActions=[])">
     <button v-for="action in contextActions" :key="action.label" type="button" role="menuitem" :disabled="action.disabled" :class="{divider:action.divider}" @click="runCanvasAction(action)">
      {{action.label}}<kbd v-if="action.key">{{action.key}}</kbd>
     </button>
    </div>
    <div class="canvas-strip">
     <div v-if="hasTabHost" :ref="setTabHost" class="canvas-docs"></div>
     <span v-else class="canvas-strip-label" :title="activeScreenName || '画布'">{{activeScreenName || '画布'}}</span>
     <span v-if="usable" class="sub canvas-strip-size" title="编辑工作区 · Ctrl + 滚轮缩放，F 适配原画布">{{canvasWidth}} × {{canvasHeight}}</span>
     <button type="button" class="doc-tab-settings" title="画面属性：画布尺寸与背景（应用后可用撤销恢复）" :disabled="!scene" @click="openCanvasSettings">画面设置</button>
    </div>
    <div class="canvas-workspace" :class="{'no-rulers':!rulersOn,'pan-mode':toolMode==='pan'}">
     <div class="ruler-corner" aria-hidden="true"></div>
     <EditorRuler class="ruler-h" :start="startX" :length="canvasWidth" :zoom="zoom" :scroll="scrollLeft" :pad="insetX" :viewport="viewportWidth"/>
     <EditorRuler class="ruler-v" :start="startY" :length="canvasHeight" :zoom="zoom" :scroll="scrollTop" :pad="insetY" :viewport="viewportHeight" vertical/>
     <div ref="viewportEl" class="canvas-scroll" @contextmenu="showCanvasMenu" role="region" aria-label="组态画布" :tabindex="usable ? 0 : -1" aria-keyshortcuts="ArrowLeft ArrowRight ArrowUp ArrowDown Shift+ArrowLeft Shift+ArrowRight Shift+ArrowUp Shift+ArrowDown Control+A Meta+A Control+G Meta+G Control+S Meta+S F" title="方向键微移 1，Shift + 方向键微移 10" @keydown="onCanvasKeydown" @keyup.space="finishSpacePan" @blur="finishSpacePan" :class="{'pan-cursor':toolMode==='pan'||spacePan}" @scroll="syncScroll" @mousemove="onCanvasMove" @mouseleave="onCanvasLeave" @wheel="onCanvasWheel" @pointerdown.capture="onTemporaryPanDown" @pointerdown="onCanvasPointerDown" @pointermove="onCanvasPointerMove" @pointerup="onCanvasPointerUp" @pointercancel.capture="onCanvasPointerCancel">
      <div class="canvas-stage" :style="{paddingTop:paddingY+'px',paddingLeft:paddingX+'px',paddingRight:(2*marginX-paddingX)+'px',paddingBottom:(2*marginY-paddingY)+'px'}">
       <div class="canvas-sizer" :class="{'canvas-transparent':pageFill==='transparent'}" :style="{width:canvasWidth*zoom+'px',height:canvasHeight*zoom+'px',backgroundColor:pageFill}">
        <div ref="host" @dblclick.capture="selectGroupLeaf" class="canvas" :style="{left:(windowBox.x-paddingX)+'px',top:(windowBox.y-paddingY)+'px',width:windowBox.width+'px',height:windowBox.height+'px'}"></div>
        <div class="canvas-scaler" :style="{width:canvasWidth+'px',height:canvasHeight+'px',transform:'scale('+zoom+')'}">
         <div v-if="usable&&placeholderRows.length" class="canvas-placeholders"><span v-for="row in placeholderRows" :key="row.id" class="canvas-placeholder" :data-placeholder-id="row.id" :style="{left:row.x-startX+'px',top:row.y-startY+'px'}" :title="'无法绘制：'+row.reason" @pointerdown.stop.prevent="selectObject(row.id)">!</span></div>
         <div v-if="gridOn&&usable" class="canvas-grid-layer" :style="{width:canvasWidth+'px',height:canvasHeight+'px',backgroundPosition:(-startX)+'px '+(-startY)+'px',backgroundSize:gridSnapOn?'20px 20px':'40px 40px'}" aria-hidden="true"></div>
         <PlacementOverlay :layer="toolLayer" v-if="placement" :key="placement.key" :plan="placement" :zoom="zoom" :margin-x="(marginX+Math.abs(paddingX-marginX))/zoom" :margin-y="(marginY+Math.abs(paddingY-marginY))/zoom" :start-x="startX" :start-y="startY" :width="canvasWidth" :height="canvasHeight"
          :snap="gridSnapOn" :grid="gridSize" @place="finishPlacement" @cancel="cancelPlacement"/>
         <OrthogonalPipeTool :layer="toolLayer" :zoom="zoom" :start-x="startX" :start-y="startY" v-if="pipeArmed" :key="pipeMode" :mode="pipeMode" :width="canvasWidth" :height="canvasHeight" :ports="activePipePorts" @finish="finishPipe" @cancel="pipeArmed=false"/>
         <InlineCanvasText v-if="inlineText" :key="inlineText.id" :initial="inlineText.initial" :placement="inlineText.placement" @finish="finishInlineText" @cancel="inlineText=null" />
        </div>
       </div>
      </div>
      <div v-if="!usable" class="canvas-blocked" aria-hidden="true"></div>
     </div>
    </div>
    <EditorStatusBar :placing="!!placement||pipeArmed" :tool-mode="toolMode" :selection-mode="selectionMode" :pointer="pointer" :selected-count="selectedIds.length" :selected-readonly="selectedReadonly" :selected-readonly-text="selectedReadonlyText" :grid-on="gridOn" :error="error" :status-message="statusMessage" :object-count="sceneStats.objects" :binding-count="sceneStats.bound" :unbound-count="sceneStats.unbound" :warning-count="sceneStats.warn" @open-diagnostics="openDiagnostics"/>
   </section>

   <div v-if="!narrowPanels&&!rightHidden" class="panel-resizer panel-resizer-v" role="separator" aria-orientation="vertical" aria-label="调整右栏宽度" title="拖动调整右栏宽度，双击复位；布局保存到本机" @pointerdown="startPanelResize('right',$event)" @dblclick="resetPanelSize('right')"></div>
   <aside id="editor-panel-right" ref="rightPanel" v-show="!rightHidden" class="editor-right" :style="narrowPanels?undefined:{width:rightWidth+'px'}" aria-label="检查器" @keydown.esc="escapeNarrowPanel('right',$event)">
     <EditorInspector :read-capabilities="readInspector" @edit-binding="editBinding" @apply-flow-appearance="applyFlowAppearance" @open-binding-audit="showBindingAudit" @distribute="distribute" @align="align" :binding-shortcut="bindingShortcut" @consume-binding-shortcut="bindingShortcut=undefined" @open-canvas-settings="openCanvasSettings" @configure-binding="configurePointBinding" :tabs="inspectorTabs" :active-tab="inspectorTab" :scene="panelScene" :selected="selected??null" :selected-ids="selectedIds" :pending="pendingKeys.length>0" :pending-keys="pendingKeys" :screen-id="screenId||''" :expected-version="screenVersion||0" :binding-disabled="bindingDisabled||false" @update:tab="inspectorTab=$event" @toggle-collapse="togglePanelCollapsed('right')" @change-canvas="changeCanvas" @finish-canvas-input="finishCanvasInput" @cancel-canvas-input="cancelCanvasInput" @change="change" @finish-input="finishInput" @reset-pivot="resetPivot" @toggle-visible="toggleObjectVisible" @toggle-locked="toggleObjectLocked" @remove="remove" @select-group="selectGroup" @open-advanced="openAdvanced" @binding-saved="emit('binding-saved',$event)" @binding-uncertain="emit('binding-uncertain',$event)" @binding-busy="emit('binding-busy',$event)"/>
     <div v-if="!narrowPanels&&!layout.collapsedBottom&&!rightHidden" class="panel-resizer panel-resizer-h" role="separator" aria-orientation="horizontal" aria-label="调整下部面板高度" title="拖动调整下部面板高度，双击复位；布局保存到本机" @pointerdown="startPanelResize('bottom',$event)" @dblclick="resetPanelSize('bottom')"></div>
     <EditorBottomPanel :row-scene="rowScene" v-model:focused-layer="focusedLayer" @find="openFind" @add-layer="addLayer" @remove-layer="removeLayer" @layer-option="layerOption" :scene="panelScene" :selected-ids="selectedIds" :pending="pendingKeys.length>0" :active-tab="bottomTab" :workspace-size="workspaceSize" :minimap-view="overviewWindow" :collapsed="layout.collapsedBottom" :height="bottomHeight" :screen-id="screenId" @update:tab="bottomTab=$event" @toggle-collapse="togglePanelCollapsed('bottom')" @select-object="selectObject" @set-layer-visible="setLayerVisible" @set-layer-locked="setLayerLocked" @shift-layer="shiftLayer" @locate="locateViewport"/>
   </aside>
  </div>


  <DrawingBindingAudit v-if="screenId" :open="bindingAuditOpen" :screen-id="screenId" :scene="panelScene" :dirty="auditDirty||false" :pending="pendingKeys.length>0" :locate-error="bindingAuditError" @close="bindingAuditOpen=false" @locate="locateAuditedObject"/>
  <EditorFind v-if="findOpen&&scene" :scene="scene" :ids="selectedIds" @close="findOpen=false" @select="findSelect" @apply="applyFind"/>
  <AppModal v-if="canvasSettingsOpen" label="画面设置" @dismiss="closeCanvasSettings">
   <section class="modal-card canvas-settings">
    <header><h2>画面设置</h2><button type="button" class="text-button" aria-label="关闭画面设置" @click="closeCanvasSettings">×</button></header>
    <div class="modal-body">
     <form id="canvas-settings-form" class="canvas-settings-form" @submit.prevent="submitCanvasSettings">
      <label>画布宽度<input v-model="canvasSettingsForm.width" type="number" min="1" :max="CANVAS_MAX_SIZE" step="1" inputmode="numeric" aria-label="画布宽度" aria-describedby="canvas-settings-hint" autofocus></label>
      <label>画布高度<input v-model="canvasSettingsForm.height" type="number" min="1" :max="CANVAS_MAX_SIZE" step="1" inputmode="numeric" aria-label="画布高度" aria-describedby="canvas-settings-hint"></label>
      <label>背景颜色<input v-model="canvasSettingsForm.color" type="color" :disabled="canvasSettingsForm.transparent" aria-label="背景颜色"></label>
      <label class="settings-check"><input v-model="canvasSettingsForm.transparent" type="checkbox">透明背景</label>
      <label>画面适配<select v-model="canvasSettingsForm.fit" aria-label="画面适配"><option value="none">原始尺寸</option><option value="contain">完整显示（等比例）</option><option value="cover">铺满窗口（等比例）</option><option value="width">按窗口宽度</option><option value="height">按窗口高度</option></select></label>
      <label>画面对齐<select v-model="canvasSettingsForm.align" aria-label="画面对齐"><option value="top-left">左上对齐</option><option value="center">居中</option></select></label>
      <label>超出画面<select v-model="canvasSettingsForm.overflow" aria-label="超出画面"><option value="auto">允许滚动</option><option value="hidden">裁切超出部分</option></select></label>
      <p id="canvas-settings-hint" class="sub">Ctrl + 滚轮缩小可扩展工作区，最大 50000 × 50000。发布按图元范围展示。</p>
      <p v-if="canvasSettingsError" class="alert error" role="alert">{{canvasSettingsError}}</p>
     </form>
    </div>
    <footer><button type="button" class="outline" @click="closeCanvasSettings">取消</button><button type="submit" form="canvas-settings-form" class="primary" :disabled="!scene||pendingKeys.length>0">应用</button></footer>
   </section>
  </AppModal>
 </section>
</template>
<style scoped>
.scene-editor{display:flex;flex-direction:column;height:100%;min-height:0;overflow:hidden;background:var(--c-bg);font-size:12.5px}
.scene-editor.import-dropping{outline:2px dashed var(--c-primary);outline-offset:-2px}
.scene-editor button:focus-visible,.scene-editor summary:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
/* 三栏主体 */
.editor-body{display:flex;flex:1;min-height:0;min-width:0;background:var(--c-panel)}
.editor-left{width:270px;flex:none;display:flex;flex-direction:column;min-height:0;background:var(--c-panel);border-right:1px solid var(--c-line)}
/* 画布区 */
.canvas-menu{position:fixed;inset:auto;margin:0;width:200px;max-height:calc(100dvh - 12px);overflow:auto;padding:4px 0;border:1px solid var(--c-line-strong);background:var(--c-panel);color:var(--c-text);box-shadow:0 4px 14px var(--ui-ring)}
.canvas-menu button{display:flex;align-items:center;justify-content:space-between;width:100%;min-height:30px;background:transparent;color:inherit;border:none;border-radius:0;padding:0 14px;font:13px var(--font)}
.canvas-menu button.divider{border-top:1px solid var(--c-line);margin-top:4px;padding-top:4px;min-height:34px}
.canvas-menu button:enabled:is(:hover,:focus-visible){background:var(--c-primary-soft);color:var(--c-primary-active);outline:none}
.canvas-menu kbd{font:12px var(--font);color:var(--c-muted)}
.editor-center{container-type:inline-size;flex:1;min-width:0;min-height:0;display:flex;flex-direction:column;background:var(--c-panel)}
.canvas-docs{min-width:0;overflow:hidden}.canvas-strip{flex:none;display:flex;align-items:center;gap:10px;height:32px;padding:0 6px 0 0;background:var(--c-panel);border-bottom:1px solid var(--c-line);min-width:0}
.canvas-strip-label{color:var(--c-text-2);font-size:12px;font-weight:600;white-space:nowrap}
.canvas-strip-size{margin-left:auto;white-space:nowrap;font-variant-numeric:tabular-nums}
.canvas-workspace{flex:1;min-height:0;display:grid;grid-template-columns:16px minmax(0,1fr);grid-template-rows:16px minmax(0,1fr)}
.ruler-corner{grid-column:1;grid-row:1;background:var(--c-panel);border-right:1px solid var(--c-line);border-bottom:1px solid var(--c-line)}
.ruler-h{grid-column:2;grid-row:1}
.ruler-v{grid-column:1;grid-row:2}
.canvas-scroll{grid-column:2;grid-row:2;position:relative;overflow:auto;min-width:0;min-height:0;background:var(--c-panel);overscroll-behavior:contain}
.canvas-scroll:focus-visible{outline:2px solid var(--c-accent, var(--c-primary));outline-offset:-2px}
.canvas-scroll.pan-cursor{cursor:grab}
.canvas-scroll.pan-cursor:active{cursor:grabbing}
.canvas-stage{width:max-content;min-width:100%;overflow:clip}
.canvas-sizer{position:relative}
.canvas-scaler{position:absolute;inset:0;transform-origin:0 0;pointer-events:none}.canvas-scaler :deep(input),.canvas-scaler :deep(textarea),.canvas-placeholder{pointer-events:auto}
.canvas-workspace.pan-mode .canvas{pointer-events:none}
.canvas{position:absolute}
.canvas-grid-layer{position:absolute;left:0;top:0;pointer-events:none;background-image:linear-gradient(to right,var(--c-line) 1px,transparent 1px),linear-gradient(to bottom,var(--c-line) 1px,transparent 1px)}
.canvas-blocked{position:absolute;inset:0;display:grid;place-items:center;background:var(--c-panel-2);padding:20px;text-align:center}
/* 检查器 */
.editor-right{width:360px;flex:none;display:flex;flex-direction:column;min-height:0;background:var(--c-panel);border-left:1px solid var(--c-line)}
/* 状态栏 */
@media (max-width:1360px){
 .editor-left{width:248px}
 .editor-right{width:312px}
 .right-bottom{height:190px}
}
/* 面板调宽、折叠与框选覆盖层 */
.editor-left,.editor-right{position:relative}
.editor-left{max-width:44vw}
.editor-right{max-width:50vw}
.right-bottom{max-height:52vh}
.panel-resizer{flex:none;position:relative;z-index:7;background:transparent;touch-action:none}
.panel-resizer-v{width:6px;margin:0 -3px;cursor:col-resize}
.panel-resizer-h{height:6px;margin:-3px 0;cursor:row-resize}
.panel-resizer::after{content:'';position:absolute;background:var(--c-line);transition:background .12s}
.panel-resizer-v::after{top:0;bottom:0;left:2px;width:2px}
.panel-resizer-h::after{left:0;right:0;top:2px;height:2px}
.panel-resizer:hover{background:var(--c-primary-soft)}
.panel-resizer:hover::after{background:var(--c-primary)}
.panel-rail{width:100%;flex:1;display:grid;place-items:center;border:0;background:transparent;color:var(--c-text-2);font-size:15px;cursor:pointer}
.panel-rail:hover{background:var(--c-primary-soft);color:var(--c-primary-active)}
.narrow-panels .editor-body{position:relative}
.narrow-panels .editor-left,.narrow-panels .editor-right{
 position:absolute;inset-block:0;z-index:7;width:min(320px,calc(100% - 40px));max-width:none;box-shadow:var(--shadow)
}
.narrow-panels .editor-left{inset-inline-start:0}
.narrow-panels .editor-right{inset-inline-end:0}
/* 无法绘制占位 */
.canvas-placeholders{position:absolute;inset:0;pointer-events:none;z-index:4}
.canvas-placeholder{position:absolute;width:18px;height:18px;display:grid;place-items:center;border:1px dashed var(--c-warn);border-radius:3px;background:var(--c-warn-soft);color:var(--c-warn);font-size:11px;font-weight:700;pointer-events:auto;cursor:pointer}
.canvas-placeholder:hover{background:color-mix(in srgb,var(--c-warn) 18%,var(--c-warn-soft))}
/* 画面设置入口与透明画布 */
.doc-tab-settings{flex:none;margin-left:8px;border:1px solid var(--c-line);background:var(--c-panel);color:var(--c-text-2);border-radius:var(--radius);padding:2px 8px;line-height:1.6;white-space:nowrap}
.doc-tab-settings:hover:not(:disabled){background:var(--c-primary-soft);color:var(--c-primary-active)}
.canvas-sizer.canvas-transparent{background:repeating-conic-gradient(var(--c-panel-2) 0% 25%,var(--c-panel-2) 0% 50%) 50%/16px 16px}
.canvas-settings{width:min(420px,100%)}
.canvas-settings-form{display:grid;gap:10px}
.canvas-settings-form label{display:grid;gap:4px;font-size:12.5px;font-weight:600;color:var(--c-text-2)}
.canvas-settings-form label.settings-check{display:flex;align-items:center;gap:6px;font-weight:400}
.canvas-settings-form input[type=number],.canvas-settings-form input[type=color],.canvas-settings-form select{width:100%;padding:5px 8px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel);color:var(--c-text)}
.canvas-settings-form input[type=color]{height:34px;padding:2px}
.canvas-settings-form input[type=checkbox]{width:auto;margin:0}
.canvas-settings-form .alert{margin:0}
.canvas-strip-label{max-width:45%;overflow:hidden;text-overflow:ellipsis;background:var(--c-primary-active);color:var(--ui-on-accent);line-height:32px;padding:0 12px;font-weight:400}
.canvas-workspace.no-rulers{grid-template-columns:0 minmax(0,1fr);grid-template-rows:0 minmax(0,1fr)}.no-rulers .ruler-corner,.no-rulers .ruler-h,.no-rulers .ruler-v{visibility:hidden}
</style>
