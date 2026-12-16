// Composition module for the import/staging workflow of the screen manager.
// Screens.vue keeps the page orchestration (loading, routing, editor docs) and
// provides this state to the import/versions panels. Pure payload/response
// helpers live in screensImport.ts so Node can test them without Vue.
import { computed, reactive, ref, watch, type Ref } from 'vue'
import { request, upload } from '../../shared/api/client'
import { mgpImportNote } from './editor/editorCapabilities'
import type { ImportedScreen, ImportResult, MgpCapability, MultiStageResult, ScreenCommitResult, Stage } from './types'
import {defaultDrawingImportMode} from './drawingImportOptions'
import type { CandidatePageScope, CommitRecord, CommitScreenResult, CommitScreenStatus, PerScreenCommitChoice } from './screensImport'
import {
  applyCommitPart, boundCandidateSelection, candidatePageScope, commitPartSlice, commitPartTotal, commitRecordCounts,
  isValidBatchId, loadStoredCommitRecord, markCommitInterrupted, normalizeStage, prepareCommitAttempt,
  previewScreens, reconcileCommitRecord, remainingStageScreens, requireBatchChosenScreens, requireChosenScreens,
  resumableCommitScreens, resumableStageScreens, retryableCommitScreens, stagePerScreenCommitScreens, stageCommitScreens,
  storeCommitRecord, validateCandidatePage, validatePerScreenCommitResponse, validateRestoredStage, validateRetryResponse,
  validateServerBatch, validateStageCancelResponse,
} from './screensImport'

interface PerScreenCommitResponse {
  version: number
  screens: ScreenCommitResult[]
  committed: number
  failed: number
  skipped?: number
  final?: boolean
}

export interface ScreensStageOptions {
  busy: Ref<boolean>
  execute: (fn: () => Promise<void>) => Promise<void>
  load: () => Promise<void>
  loadPending: () => Promise<void>
  notice: Ref<string>
  error: Ref<string>
  // screenVersionBySlug lets overwrite commits pin the target screen version
  // (CAS) against the list the operator is looking at.
  screenVersionBySlug?: (slug: string) => number | undefined
}

interface CandidateScope extends CandidatePageScope {
  version: number
  items: Array<{ id: string; x: number | null; y: number | null }>
}

interface CandidateTotal { total: number; confirmed: number; pending: number }

function commitStorage(): Storage | null {
  try {
    if (typeof window === 'undefined') return null
    const storage = window.localStorage
    return storage && typeof storage.getItem === 'function' && typeof storage.setItem === 'function' ? storage : null
  } catch { return null }
}

const numericCoordinate = (value: unknown): number | null => typeof value === 'number' && Number.isFinite(value) ? value : null
const safeReportCount = (value: unknown): number => Number.isSafeInteger(value) && (value as number) >= 0 ? value as number : 0

export function useScreensStage(options: ScreensStageOptions) {
 const { busy, execute, load, loadPending, notice, error, screenVersionBySlug } = options

const mgpCapability=ref<MgpCapability|null>(null)
const mgpNote=computed(()=>mgpImportNote(mgpCapability.value))
async function loadMgpCapability(){try{const result=await request<{mgp?:MgpCapability}>('/settings');if(result&&typeof result==='object')mgpCapability.value=result.mgp??null}catch{/* 能力诊断不可用时使用默认 Go 引擎说明 */}}

const stageHighlights=reactive<Record<string,{x:number;y:number}>>({})
function onCandidateHighlight(screenId:string,value:{x:number;y:number}|null){if(value)stageHighlights[screenId]=value;else delete stageHighlights[screenId]}
function clearStageHighlights(){for(const key of Object.keys(stageHighlights))delete stageHighlights[key]}

const importFile=ref<File|null>(null), importFiles=ref<File[]>([]), multiStageResults=ref<MultiStageResult[]>([]), versionFile=ref<File|null>(null), versionStageBusy=ref(false), importMode=ref<'editable'|'appearance'|'hybrid'>(defaultDrawingImportMode), importScreens=ref<ImportedScreen[]>([]), importIndex=ref(0), importDiagnostics=ref(''), width=ref(''), height=ref('')
const stage=ref<Stage|null>(null)
const stageWriteBusy=ref(false), stageUncertain=ref(false), stageEpoch=ref(0), importFolderId=ref('')

// D08: one bounded candidate page per staged screen. The preview markers and the
// candidate list panel share this scope, and the selection is kept by stable
// candidate id across pages instead of being refiltered to the current page.
const stageCandidateIds=reactive<Record<string,string[]>>({})
const stageCandidateScopes=reactive<Record<string,CandidateScope>>({})
const stageCandidateTotals=reactive<Record<string,CandidateTotal>>({})
const stageCandidateTotal=computed<number|null>(()=>{let total=0,known=false;for(const id of Object.keys(stageCandidateTotals)){total+=stageCandidateTotals[id].total;known=true}return known?total:null})

function clearStageCandidates(){for(const key of Object.keys(stageCandidateIds))delete stageCandidateIds[key];for(const key of Object.keys(stageCandidateScopes))delete stageCandidateScopes[key];for(const key of Object.keys(stageCandidateTotals))delete stageCandidateTotals[key]}
// Full selection sync from the candidate list (already merged across pages).
function onStageCandidateSelection(screenId:string,ids:string[]){stageCandidateIds[screenId]=boundCandidateSelection(ids)}
// Marquee selection only names the markers of the preview's current page, so ids
// selected on other pages are kept instead of silently dropped.
function onMarqueeSelect(screenId:string,ids:string[]){
 const scope=stageCandidateScopes[screenId]
 const pageIds=new Set(scope?scope.items.map(item=>item.id):[])
 const offPage=(stageCandidateIds[screenId]||[]).filter(id=>!pageIds.has(id))
 stageCandidateIds[screenId]=boundCandidateSelection([...offPage,...(Array.isArray(ids)?ids:[])])
}
function candidatePageTotal(value:unknown,fallback:CandidateTotal|undefined):number|null{
 if(Number.isSafeInteger(value)&&(value as number)>=0)return value as number
 return fallback?fallback.total:null
}
function onStageCandidatePage(screenId:string,page:unknown){
 const batch=stage.value
 if(!batch)return
 if(!validateCandidatePage(page,batch.version)){
  error.value='候选页响应无效或批次版本已变化，请重新恢复暂存批次核对'
  stageUncertain.value=true
  delete stageCandidateScopes[screenId]
  return
 }
 const scope=candidatePageScope(page.offset,page.items.length,page.more,candidatePageTotal(page.total,stageCandidateTotals[screenId]))
 stageCandidateScopes[screenId]={...scope,version:page.version,items:page.items.map(item=>({id:item.id,x:numericCoordinate(item.x),y:numericCoordinate(item.y)}))}
}
async function loadStageCandidateTotals(){
 const batch=stage.value
 if(!batch)return
 try{
  const result=await request<{screens?:Array<Record<string,unknown>>}>(`/imports/${batch.id}/report`)
  if(!stage.value||stage.value.id!==batch.id)return
  for(const key of Object.keys(stageCandidateTotals))delete stageCandidateTotals[key]
  for(const screen of Array.isArray(result.screens)?result.screens:[]){
   if(!screen||typeof screen.id!=='string')continue
   stageCandidateTotals[screen.id]={total:safeReportCount(screen.candidates),confirmed:safeReportCount(screen.confirmed),pending:safeReportCount(screen.pending)}
  }
 }catch{/* 报告不可用时仅显示当前页范围 */}
}

const perScreenResults=ref<CommitScreenResult[]>([]), perScreenNotice=ref('')

// D07: the commit result record lives independently from the transient stage. It
// is persisted (best effort) and reconciled through GET /imports/:id, so a failed
// or interrupted commit stays visible after the preview is cleared or reloaded.
const commitRecord=ref<CommitRecord|null>(loadStoredCommitRecord(commitStorage()))
const commitStateBusy=ref(false), commitStateError=ref('')
const commitCounts=computed(()=>commitRecordCounts(commitRecord.value?commitRecord.value.screens:[]))
const resumableCount=computed(()=>resumableCommitScreens(commitRecord.value).length)
const retryableCount=computed(()=>retryableCommitScreens(commitRecord.value).length)
function saveCommitRecord(record:CommitRecord|null){commitRecord.value=record;storeCommitRecord(commitStorage(),record);perScreenResults.value=record?record.screens:[]}
function dismissCommitRecord(){commitStateError.value='';saveCommitRecord(null)}

async function restoreStageNow(id:string, signal?:AbortSignal):Promise<void>{
 if(!isValidBatchId(id))throw Error('暂存批次 ID 无效')
 const result=await request<Stage>(`/imports/${id}`,'GET',undefined,signal)
 if(signal?.aborted)return
 const restored=normalizeStage(validateRestoredStage(result,id))
 stage.value=restored;stageUncertain.value=false;stageEpoch.value++
 const record=commitRecord.value
 if(record&&record.batchId===id){const reconciled=reconcileCommitRecord(record,result);if(reconciled)saveCommitRecord(reconciled)}
}
async function restoreStage(id:string){if(busy.value||stageWriteBusy.value)return;await execute(async()=>{clearStageHighlights();await restoreStageNow(id)})}

function pick(e:Event){
 if(busy.value||stageWriteBusy.value)return
 const files=Array.from((e.target as HTMLInputElement).files||[])
 // Canceling the file chooser is not a new selection and must not discard a batch.
 if(!files.length)return
 importFiles.value=files;importFile.value=files[0]
 multiStageResults.value=[];stage.value=null;stageUncertain.value=false
 importScreens.value=[];importIndex.value=0;importDiagnostics.value='[]'
 clearStageHighlights()
}
async function inspect(){
 const file=importFile.value
 if(busy.value||stageWriteBusy.value||!file||importFiles.value.length!==1||file.name.toLowerCase().endsWith('.mgp'))return
 await execute(async()=>{
  const body=new FormData();body.append('file',file);body.append('mode',importMode.value)
  if(width.value)body.append('width',width.value)
  if(height.value)body.append('height',height.value)
  const result=await upload<ImportResult & {screens?:ImportedScreen[];diagnostics:unknown[]}>('/imports/preview',body)
  importScreens.value=previewScreens(result,file.name);importIndex.value=0
  importDiagnostics.value=JSON.stringify(result.diagnostics,null,2)
 })
}
function pickVersion(e:Event){versionFile.value=(e.target as HTMLInputElement).files?.[0]||null}
async function importVersionZip(){
 if(busy.value||stageWriteBusy.value||versionStageBusy.value)return
 versionStageBusy.value=true;error.value='';notice.value=''
 try{
  const file=versionFile.value
  if(!file)return
  const body=new FormData();body.append('file',file)
  const result=await upload<{batchId:string}>('/imports/version',body)
  if(!result||!isValidBatchId(result.batchId))throw Error('版本回导响应无效')
  await restoreStage(result.batchId)
  notice.value='版本包已暂存，请检查诊断后提交草稿'
  try{await loadPending()}catch{
   error.value='版本包已暂存，但暂存批次列表未能刷新，请重新加载页面核对。'
  }
 }catch(e){error.value=e instanceof Error?e.message:'版本包回导失败'}
 finally{versionStageBusy.value=false}
}

async function stageImport(){if(busy.value||stageWriteBusy.value)return;await execute(async()=>{const files=importFiles.value.length?importFiles.value:(importFile.value?[importFile.value]:[]);if(!files.length)return;if(files.length===1){const body=new FormData();body.append('file',files[0]);body.append('mode',importMode.value);if(width.value)body.append('width',width.value);if(height.value)body.append('height',height.value);const result=normalizeStage(await upload<Stage>('/imports/stage',body));stage.value=result;stageUncertain.value=false;stageEpoch.value++;await loadPending();return}
 const results:MultiStageResult[]=[];let last:Stage|null=null
 for(let i=0;i<files.length;i++){notice.value=`正在暂存 ${i+1}/${files.length}：${files[i].name}`;try{const body=new FormData();body.append('file',files[i]);body.append('mode',importMode.value);if(width.value)body.append('width',width.value);if(height.value)body.append('height',height.value);const result=normalizeStage(await upload<Stage>('/imports/stage',body));results.push({file:files[i].name,id:result.id,screens:result.screens.length});last=result}catch(e){results.push({file:files[i].name,error:e instanceof Error?e.message:'暂存失败'})}}
 multiStageResults.value=results;if(last){stage.value=last;stageUncertain.value=false;stageEpoch.value++}
 const ok=results.filter(item=>item.id).length,failed=results.length-ok;notice.value=`已暂存 ${ok}/${results.length} 个文件${failed?`，失败 ${failed} 个（见列表）`:""}`;await loadPending()})}

// runCommitParts is shared by the first attempt and by resuming an interrupted
// batch: it persists every part response immediately and keeps the record if the
// network or a version conflict interrupts the loop.
async function runCommitParts(batch:Stage,chosen:PerScreenCommitChoice[],folderId:string,base:CommitRecord|null){
 const partTotal=commitPartTotal(chosen.length)
 let current=prepareCommitAttempt(base,{batchId:batch.id,version:batch.version,screens:chosen,folderId})
 if(!current)throw Error('提交记录无效，已取消提交')
 saveCommitRecord(current)
 perScreenNotice.value=`正在逐画面提交（共 ${partTotal} 批）…`
 for(let part=1;part<=partTotal;part++){
  const slice=commitPartSlice(chosen,part)
  try{
   const result=await request<PerScreenCommitResponse>(`/imports/${batch.id}/commit/per-screen`,'POST',{expectedVersion:current.version,partIndex:part,partTotal,screens:slice,folderId})
   if(!validatePerScreenCommitResponse(result,current.version))throw Error('逐画面提交响应无效')
   const next=applyCommitPart(current,result,part,partTotal)
   if(!next)throw Error('逐画面提交记录无效')
   current=next
   saveCommitRecord(current)
   if(stage.value&&stage.value.id===batch.id)stage.value.version=current.version
  }catch(e){
   const interrupted=markCommitInterrupted(current,e instanceof Error?e.message:'网络中断',current.version)
   if(interrupted)saveCommitRecord(interrupted)
   if(stage.value&&stage.value.id===batch.id){stage.value.version=current.version;stageUncertain.value=true}
   perScreenNotice.value='逐画面提交中断：结果已保留，可刷新服务端状态后继续提交或只重试失败画面。'
   throw e
  }
 }
 const counts=commitRecordCounts(current.screens)
 perScreenNotice.value=`成功 ${counts.committed} 个，失败 ${counts.failed} 个，跳过 ${counts.skipped} 个（共 ${partTotal} 批）。`
 return current
}

function overwriteWarning(chosen: PerScreenCommitChoice[]){
 const overwrites=chosen.filter(screen=>screen.nameConflict==='overwrite')
 if(!overwrites.length)return ''
 const slugs=overwrites.slice(0,4).map(screen=>screen.slug).join('、')
 return '\n\n将覆盖 '+overwrites.length+' 个同标识画面的草稿（'+slugs+(overwrites.length>4?'…':'')+'）。已发布版本不会改变。'
}
async function commitPerScreen(){if(busy.value||stageWriteBusy.value||stageUncertain.value)return;await execute(async()=>{const batch=stage.value;if(!batch)return;const chosen=requireChosenScreens(stagePerScreenCommitScreens(batch,{pendingOnly:true,screenVersionBySlug}));if(!chosen.length)throw Error('没有可提交的暂存画面，请刷新批次状态核对');const partTotal=commitPartTotal(chosen.length);if(!confirm(`逐画面提交 ${chosen.length} 个画面（分 ${partTotal} 批，每批不超过 100 个）？每张画面独立事务：失败画面不会留下半张草稿，其余成功画面保留。${overwriteWarning(chosen)}`))return;perScreenResults.value=[];perScreenNotice.value='';await runCommitParts(batch,chosen,importFolderId.value,null);stage.value=null;await Promise.all([load(),loadPending()]);const counts=commitRecordCounts(commitRecord.value?commitRecord.value.screens:[]);notice.value=counts.failed>0||counts.skipped>0?'部分画面已创建为草稿，请检查失败原因后重试或重新暂存':'导入草稿已创建，请检查诊断和视觉效果'})}

// refreshCommitState re-reads the authoritative persisted batch state. It is also
// called after a page reload, so a persisted record never claims to be final when
// the server says a batch is still staged or has per-screen failures.
async function refreshCommitState(){
 const record=commitRecord.value
 if(!record||commitStateBusy.value)return
 commitStateBusy.value=true;commitStateError.value=''
 try{
  const result=await request<unknown>(`/imports/${record.batchId}`)
  const current=commitRecord.value
  if(!current||current.batchId!==record.batchId)return
  if(!validateServerBatch(result,record.batchId))throw Error('批次状态响应无效')
  const reconciled=reconcileCommitRecord(current,result)
  if(!reconciled)throw Error('无法核对批次状态')
  saveCommitRecord(reconciled)
  const counts=commitRecordCounts(reconciled.screens)
  perScreenNotice.value=`成功 ${counts.committed} 个，失败 ${counts.failed} 个，跳过 ${counts.skipped} 个。`
  if(reconciled.serverStatus==='staged')notice.value=`服务端暂存批次还有 ${resumableCommitScreens(reconciled).length} 个画面未提交，可继续提交`
 }catch(e){commitStateError.value=e instanceof Error?e.message:'刷新服务端批次状态失败'}
 finally{commitStateBusy.value=false}
}

// resumeCommit continues an interrupted part-based commit. Only screens that are
// still staged on the server are submitted; committed screens are never recreated.
async function resumeCommit(){
 const record=commitRecord.value
 if(!record||record.serverStatus!=='staged'||busy.value||stageWriteBusy.value||stageUncertain.value)return
 await execute(async()=>{
  const base=commitRecord.value
  if(!base)return
  await restoreStageNow(base.batchId)
  const batch=stage.value
  if(!batch)throw Error('恢复暂存批次失败')
  const pending=resumableStageScreens(batch,commitRecord.value)
  if(!pending.length)throw Error('没有待继续提交的画面，请刷新服务端状态核对')
  const wanted=new Set(pending.map(screen=>screen.id))
  for(const screen of batch.screens)screen.include=wanted.has(screen.id)
  const chosen=requireChosenScreens(stagePerScreenCommitScreens(batch,{pendingOnly:true,screenVersionBySlug}))
  if(!confirm(`继续提交批次中剩余的 ${chosen.length} 个画面？已成功的画面不会重复创建。${overwriteWarning(chosen)}`))return
  perScreenResults.value=[];perScreenNotice.value=''
  const current=commitRecord.value
  await runCommitParts(batch,chosen,current?current.folderId||importFolderId.value:importFolderId.value,current)
  stage.value=null
  await Promise.all([load(),loadPending()])
  const counts=commitRecordCounts(commitRecord.value?commitRecord.value.screens:[])
  notice.value=counts.failed>0?'已提交剩余画面；失败画面可按行重试':'剩余画面已提交为草稿'
 })
}

async function commitImport(){if(busy.value||stageWriteBusy.value||stageUncertain.value)return;await execute(async()=>{const batch=stage.value;if(!batch)return;if(batch.screens.some(screen=>screen.include && screen.conflict && screen.conflict!=='fail'))throw Error('自定义冲突策略须使用逐画面提交');const chosen=requireBatchChosenScreens(stageCommitScreens(batch));if(!confirm(`确认导入 ${chosen.length} 个画面为草稿？请先检查诊断及占位图元。`))return;await request(`/imports/${batch.id}/commit`,'POST',{expectedVersion:batch.version,screens:chosen,folderId:importFolderId.value});stage.value=null;await Promise.all([load(),loadPending()]);notice.value='导入草稿已创建，请检查诊断和视觉效果'})}
async function cancelStageScreen(id:string){const batch=stage.value;if(!batch||busy.value||stageWriteBusy.value)return;if(!confirm('取消该暂存画面？批次其余画面仍可处理。'))return;await execute(async()=>{const result=await request<{version:number}>(`/imports/${batch.id}/screens/${id}/cancel`,'POST',{expectedVersion:batch.version});if(!validateStageCancelResponse(result,batch.version))throw Error('取消响应无效');batch.version=result.version;const record=commitRecord.value;if(record&&record.batchId===batch.id)saveCommitRecord({...record,version:result.version,screens:record.screens.map(screen=>screen.id===id?{...screen,status:'cancelled' as CommitScreenStatus,message:'暂存画面已取消'}:screen)});const left=remainingStageScreens(batch.screens,id);if(!left.length){stage.value=null}else batch.screens=left;await loadPending();notice.value='暂存画面已取消'})}

// retryFailedScreen only ever targets one failed screen of an already committed
// batch; the server creates a fresh staged batch from the retained staged file.
async function retryFailedScreen(item:ScreenCommitResult){const record=commitRecord.value;if(!record||busy.value||stageWriteBusy.value)return;const status=(item as CommitScreenResult).status;if(record.serverStatus!=='committed'||status!=='failed'){error.value='仅已提交批次中的失败画面可以重试';return}if(!confirm(`重试失败画面「${item.name||item.id.slice(0,8)}」？仅该画面会生成新的暂存批次，成功画面不会重复创建。`))return;await execute(async()=>{const result=await request<{batchId:string;screenId:string;version:number}>(`/imports/${record.batchId}/screens/${item.id}/retry`,'POST',{});if(!validateRetryResponse(result))throw Error('重试响应无效');const screens=record.screens.map(screen=>screen.id===item.id?{...screen,status:'retried' as CommitScreenStatus,message:`已创建重试暂存批次 ${result.batchId.slice(0,8)}`}:screen);saveCommitRecord({...record,screens,updatedMs:Date.now()});stage.value=null;await restoreStageNow(result.batchId);notice.value='已生成重试暂存批次，请检查后提交'})}

async function cancelImport(){if(busy.value||stageWriteBusy.value||stageUncertain.value)return;await execute(async()=>{const batch=stage.value;if(!batch)return;await request(`/imports/${batch.id}/cancel`,'POST',{expectedVersion:batch.version});const record=commitRecord.value;if(record&&record.batchId===batch.id)saveCommitRecord({...record,status:'cancelled',serverStatus:'cancelled',stale:false,lastError:''});stage.value=null;await loadPending();notice.value='暂存批次已取消'})}
function onStageMappingBusy(value:boolean){stageWriteBusy.value=value}
function onStageMappingVersion(value:{batchId:string;version:number}){if(stage.value?.id!==value.batchId||!Number.isSafeInteger(value.version)||value.version!==stage.value.version+1){stageUncertain.value=true;error.value='暂存批次版本需要重新核对';return}stage.value.version=value.version;const record=commitRecord.value;if(record&&record.batchId===value.batchId)saveCommitRecord({...record,version:value.version})}
function onStageMappingUncertain(id:string){if(stage.value?.id===id){stageUncertain.value=true;error.value='候选映射结果不确定，请从待处理批次重新恢复并核对'}}

watch(()=>stage.value?.id,()=>{clearStageHighlights();clearStageCandidates();if(stage.value)void loadStageCandidateTotals()})

 return reactive({
  mgpCapability, mgpNote, loadMgpCapability,
  stageHighlights, onCandidateHighlight, clearStageHighlights,
  importFile, importFiles, multiStageResults, versionFile, versionStageBusy, importMode, importScreens, importIndex, importDiagnostics, width, height,
  stage, stageWriteBusy, stageUncertain, stageEpoch, importFolderId,
  stageCandidateIds, stageCandidateScopes, stageCandidateTotals, stageCandidateTotal,
  clearStageCandidates, onMarqueeSelect, onStageCandidateSelection, onStageCandidatePage, loadStageCandidateTotals,
  restoreStage, restoreRouteStage:restoreStageNow, pick, inspect, pickVersion, importVersionZip, stageImport,
  perScreenResults, perScreenNotice, commitPerScreen, commitImport, cancelStageScreen, retryFailedScreen, cancelImport,
  commitRecord, commitCounts, commitStateBusy, commitStateError, resumableCount, retryableCount,
  refreshCommitState, resumeCommit, dismissCommitRecord,
  onStageMappingBusy, onStageMappingVersion, onStageMappingUncertain,
 })
}

export type ScreensStage = ReturnType<typeof useScreensStage>
