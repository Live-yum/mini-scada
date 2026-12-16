<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { boundedRuntimeJSON, createRuntimeRequestGate } from './runtimeRequests'
import { createRuntimeStreamClient } from './runtimeStreamClient'
import { createRuntimeSampleFrames, scheduleRuntimeSampleFrame } from './runtimeSampleFrames'
import type { RuntimeStreamDetail, RuntimeStreamSamplesMeta } from './runtimeStreamClient'
import { createRealtimeSampleNormalizer, markRealtimeUnavailable, type RuntimeSampleEncoding } from '../../shared/realtime/realtimeQuality'
import { PUBLISHED_SCENE_POINT_LIMIT, SCENE_OBJECT_LIMIT } from '../../shared/scene/model/sceneLimits'
import { lockPublishedObjectList } from '../../shared/scene/model/compileScene'
import { buildSceneModel, COMPARE_RUNTIME_SAMPLES } from '../../shared/scene/model/sceneModel'
import type { SceneModel } from '../../shared/scene/model/sceneModel'
import { expectedNavigationVersion, navigationPath } from './runtimeNavigation'
import { applyServerTimeZone, loadConfiguredTimeZone, reportTimeZoneUnavailable, timeZoneError } from '../../shared/time/timeZone'
import type {Sample} from '../../shared/api/client'
import type {SceneClickPayload} from '../../shared/scene/renderer/sceneCanvas'
import RuntimeScene from './RuntimeScene.vue'
import RuntimePointDetail from './RuntimePointDetail.vue'
import RuntimeMultiHistory from './RuntimeMultiHistory.vue'
import RuntimeActionPopup from './RuntimeActionPopup.vue'
import WorkbenchFeedback from '../../components/ui/WorkbenchFeedback.vue'
import AppModal from '../../components/ui/AppModal.vue'

const slug=decodeURIComponent(location.pathname.slice('/view/'.length))
const authenticated=ref(false), initialized=ref(true), loading=ref(true), loginBusy=ref(false), error=ref(''), scene=shallowRef<unknown>(null), version=ref(''), samples=shallowRef<Record<string,Sample>>({})
let initialProjection:{scene:unknown;samples:Record<string,Sample>;model:SceneModel}|null=null
const sampleFrames=createRuntimeSampleFrames<Sample>(latest=>{
 if(!disposed)samples.value={...samples.value,...latest}
},scheduleRuntimeSampleFrame)
function invalidateStreamProjection(){
 // Keep metadata from accepted pending values, but never expose them as live
 // after a transport fault. An older scheduled flush may no longer commit.
 const pending=sampleFrames.take()
 samples.value=markRealtimeUnavailable(pending?{...samples.value,...pending}:samples.value)
}
// The published-screen stream is preferred; HTTP polling is only a bounded,
// visibly marked fallback while the stream is connecting/retrying/unavailable.
const streamState=ref('idle'), streamNotice=ref(''), browserOffline=ref(false)
const username=ref('admin'), password=ref('')
const canLogin=computed(()=>!loginBusy.value&&!!username.value.trim()&&!!password.value)
const selectedPoint=ref<{objectId:string;pointId:string;version:string}|null>(null)
type Interaction=SceneClickPayload & {navigateTarget:string;version:string}
const choice=ref<Interaction|null>(null),navigationBusy=ref(false),navigationError=ref('')
const runtimeRoot=ref<HTMLElement|null>(null)
let targetVersion='',targetVersionInvalid=false, activeNavigation:Interaction|null=null
try{targetVersion=expectedNavigationVersion(location.search)}catch{targetVersionInvalid=true}
let timer: ReturnType<typeof setTimeout> | undefined, disposed=false
let streamClient: ReturnType<typeof createRuntimeStreamClient> | null = null
let streamProbeController: AbortController | undefined
let streamGeneration=0
const reads=createRuntimeRequestGate(), authReads=createRuntimeRequestGate(),navigationReads=createRuntimeRequestGate()
type Operation = { signal: AbortSignal; current(): boolean }
const current=(operation:Operation)=>!disposed&&operation.current()
// Background tab throttling can delay timeout callbacks. Reject a response
// whose wall-clock age already exceeds the same deadline even if it arrived
// before the delayed callback was dispatched.
async function timelyJSON(url:string, options:RequestInit, signal:AbortSignal){
 const started=Date.now(), result=await boundedRuntimeJSON(fetch,url,options,signal)
 if(Date.now()-started>10000)throw Error('运行画面请求超时')
 return result
}
// Only points named by the loaded, immutable scene are admissible. A broken or
// partial response must never leave a previous value marked good.
const scenePointScopes=new WeakMap<object,readonly string[]>()
function scenePointIDs(value:unknown):readonly string[] {
 if(!value||typeof value!=='object'||Array.isArray(value))throw Error('画面格式无效')
 const prior=scenePointScopes.get(value)
 if(prior)return prior
 const objects=(value as Record<string,unknown>).objects
 if(!Array.isArray(objects)||objects.length>SCENE_OBJECT_LIMIT)throw Error('画面对象无效')
 const ids=new Set<string>()
 for(const object of objects){
  if(!object||typeof object!=='object'||Array.isArray(object))throw Error('画面对象无效')
  const bindings=(object as Record<string,unknown>).bindings
  if(bindings===undefined||bindings===null)continue
  if(!Array.isArray(bindings))throw Error('画面绑定无效')
  for(const binding of bindings){
   if(!binding||typeof binding!=='object'||Array.isArray(binding))throw Error('画面绑定无效')
   const points=(binding as Record<string,unknown>).pointIds
   if(!Array.isArray(points)||!points.length)throw Error('画面绑定测点无效')
   for(const point of points){if(typeof point!=='string'||!/^[0-9a-f]{32}$/.test(point))throw Error('画面绑定测点无效');ids.add(point);if(ids.size>PUBLISHED_SCENE_POINT_LIMIT)throw Error('画面绑定测点过多')}
  }
 }
 const scope=Object.freeze([...ids])
 scenePointScopes.set(value,scope)
 return scope
}
// Published scenes and validated sample maps are immutable snapshots. Recompute the
// allowed points when a different scene loads, not for every stream/poll frame.
const allowedScenePointIDs=computed(()=>scenePointIDs(scene.value))
const denseRuntimeScope=()=>!!scene.value&&allowedScenePointIDs.value.length>1000
const validateSceneSamples=computed(()=>createRealtimeSampleNormalizer(allowedScenePointIDs.value,PUBLISHED_SCENE_POINT_LIMIT))
// Both transports share subscription and receipt-time validation.
function normalizeSceneSamples(items:unknown, complete:boolean,encoding?:RuntimeSampleEncoding){
 return validateSceneSamples.value(items,complete,encoding)
}
async function fetchScene(operation:Operation) {
 const {response:res,data}=await timelyJSON(`/api/v1/runtime/${encodeURIComponent(slug)}/scene`,{cache:'no-store'},operation.signal)
 if(!current(operation))return
 if(res.status===401||res.status===403){detailExpired();throw new Error('画面访问权限已失效，请重新验证')}
 if(!res.ok)throw new Error(data.error?.message || `画面读取失败 (${res.status})`)
 const id=res.headers.get('X-Scene-Version') || ''
 if(!/^[0-9a-f]{32}$/.test(id)) throw new Error('服务未提供有效的发布版本标识')
 if(targetVersionInvalid || (targetVersion && targetVersion!==id))throw Error('跳转目标发布版本已变化，请返回来源画面重试')
 // Presentation-only zone delivered with the authorized scene response; it
 // never changes the absolute UTC times inside payloads.
 const zone=res.headers.get('X-System-Timezone')
 if(typeof zone==='string'&&zone)applyServerTimeZone(zone)
 // Validate before publishing the snapshot into reactive render state. A broken
 // response must be an explicit fault, never an exception inside a computed.
 scenePointIDs(data.data)
 lockPublishedObjectList(data.data)
 const empty:Record<string,Sample>={}
 const initial=buildSceneModel(data.data,empty,true)
 if(!initial)throw Error('画面格式无效，无法显示')
 initialProjection={scene:data.data,samples:empty,model:initial}
 targetVersion=''
 sampleFrames.discard()
 samples.value=empty; scene.value=data.data; version.value=id
}
function schedulePoll(delay=3000){
 if(disposed||!authenticated.value||streamState.value==='live')return
 if(timer)clearTimeout(timer)
 timer=setTimeout(refresh,delay)
}
// Bounded HTTP polling: the visible fallback while the stream is not live. It
// stops as soon as a stream snapshot owns the values.
async function refresh() {
 if(disposed||!authenticated.value)return
 if(streamState.value==='live'){if(timer)clearTimeout(timer);timer=undefined;return}
 if(timer)clearTimeout(timer)
 const operation=reads.begin()
 try {
  if(!version.value)await fetchScene(operation)
  if(!current(operation))return
  // A scoped WebSocket snapshot is the initial value load for a dense
  // screen. Do not first download and project a second 20,000-point HTTP
  // snapshot. Unsupported or failed sockets still enter the normal poll path.
  if(!streamClient&&denseRuntimeScope()&&!browserOffline.value){
   startStream()
   return
  }
  const {response,data}=await timelyJSON(`/api/v1/runtime/${encodeURIComponent(slug)}/values?version=${encodeURIComponent(version.value)}`,{cache:'no-store'},operation.signal)
  if(!current(operation))return
  if(response.status===401||response.status===403){detailExpired();return}
  if(response.status===409){detailInvalidated();return}
  if(!response.ok)throw new Error(data.error?.message || `实时数据读取失败 (${response.status})`)
  if(data.data?.versionId!==version.value || !Array.isArray(data.data?.items)) throw new Error('实时数据版本不匹配')
  samples.value=normalizeSceneSamples(data.data.items,true)
  error.value=''
  if(!streamClient)startStream()
 } catch(e) { if(current(operation)){closeInteractions();samples.value={};error.value=e instanceof Error?e.message:'运行画面读取失败'} }
 if(current(operation)&&authenticated.value)schedulePoll()
}
// A token link can be a same-document fragment navigation. Null means no
// token attempt; an empty string is an explicit but malformed token attempt.
function tokenFragment():string|null {
 const hash=typeof location.hash==='string'?location.hash:''
 if(!/^#token(?:=|$)/.test(hash))return null
 return /^#token=([0-9a-f]{64})$/.exec(hash)?.[1]??''
}
function tokenFragmentChanged(){
 if(disposed||tokenFragment()===null)return
 // Invalidate every old producer before exposing the new authorization state.
 // An aborted transport may still finish, so all reads also retain their gate.
 stopRenewal();authReads.cancel();reads.cancel();stopStream();closeInteractions()
 if(timer)clearTimeout(timer)
 timer=undefined
 authenticated.value=false;loading.value=true;loginBusy.value=false
 initialProjection=null;scene.value=null;version.value='';samples.value={}
 streamState.value='idle';streamNotice.value='';error.value=''
 void boot()
}
function stopStream(){
 streamGeneration++
 sampleFrames.discard()
 if(streamProbeController){streamProbeController.abort();streamProbeController=undefined}
 const client=streamClient
 streamClient=null
 if(client)client.stop()
}
// One bounded GET classifies why the socket closed: a revoked view session is a
// 401 (never retried), a republished/cancelled scene is a 409. Network failures
// fall through to backoff retry and the visible polling fallback.
async function probeStreamSession(probeVersion:string){
 if(disposed)return {status:0}
 if(streamProbeController)streamProbeController.abort()
 const controller=new AbortController()
 streamProbeController=controller
 try{
  const {response}=await boundedRuntimeJSON(fetch,`/api/v1/runtime/${encodeURIComponent(slug)}/values?version=${encodeURIComponent(probeVersion)}`,{cache:'no-store'},controller.signal)
  return {status:response.status}
 }catch{return {status:0}}
 finally{if(streamProbeController===controller)streamProbeController=undefined}
}
function handleStreamState(state:string,detail:RuntimeStreamDetail){
 if(disposed)return
 streamState.value=state
 if(state==='live'){
  // 挂起的轮询响应不得覆盖权威的实时推送数据。
  reads.cancel()
  streamNotice.value='';error.value=''
  if(timer)clearTimeout(timer)
  timer=undefined
  return
 }
 if(state==='degraded'){
  streamNotice.value='实时推送不可用，已降级为有界 3 秒 HTTP 轮询；数据更新可能慢于实时推送。'
  schedulePoll();return
 }
 if(state==='retrying'){
  const seconds=Math.max(1,Math.round((detail.retryInMs||0)/1000))
  streamNotice.value=`实时推送连接中断，重连中（${seconds} 秒后重试）；当前以有界 3 秒 HTTP 轮询兜底。`
  schedulePoll();return
 }
 if(state==='connecting'){
  if(denseRuntimeScope()){
   streamNotice.value='正在连接实时推送；若未及时连接，将以有界 HTTP 轮询兜底。'
   schedulePoll(8000)
  }else{
   streamNotice.value='正在连接实时推送；连接完成前以有界 3 秒 HTTP 轮询显示数据。'
   schedulePoll()
  }
  return
 }
 if(state==='stopped'){streamNotice.value='';return}
 if(timer)clearTimeout(timer)
 timer=undefined
}
function handleStreamInvalid(reason:string){
 if(disposed)return
 closeInteractions()
 // 断流后不得继续把旧 good 值当作当前值展示：保留 lastGoodTime 并标记失效；
 // 版本变化/会话失效时的彻底清空由 reloadScene/detailExpired 负责。
 invalidateStreamProjection()
 streamNotice.value=`实时数据已标记为陈旧：${reason}`
 schedulePoll()
}
function applyStreamSamples(items:unknown[], meta:RuntimeStreamSamplesMeta){
 if(disposed)return
 try{
  const next=normalizeSceneSamples(items,meta.kind==='snapshot',meta.sampleEncoding)
  // Protocol callback must throw immediately for a rejected frame. Never
  // postpone validation or rely on a rendered snapshot to advance sequence.
  if(meta.kind==='snapshot'){
   sampleFrames.discard()
   samples.value=next
  }else if(selectedPoint.value||choice.value||activeNavigation||popupObject.value||historyObject.value){
   // Interaction guards must see hide/quality changes immediately so a
   // queued navigation cannot complete against an obsolete visible shape.
   const pending=sampleFrames.take()
   samples.value={...samples.value,...pending,...next}
  }else sampleFrames.push(next)
  error.value=''
 }catch(e){
  // 校验失败的帧不得让旧 good 值继续伪装实时：保留 lastGoodTime 并标记失效，
  // 再把错误抛给客户端，由客户端关闭连接并退避重连。
  invalidateStreamProjection()
  streamNotice.value=`实时数据无效：${e instanceof Error?e.message:'格式错误'}`
  throw e
 }
}
function startStream(){
 stopStream()
 if(disposed||!authenticated.value||!version.value)return
 const generation=streamGeneration
 const active=()=>!disposed&&generation===streamGeneration
 const client=createRuntimeStreamClient({
  slug,
  acceptCompactSamples:denseRuntimeScope(),
  location:{protocol:location.protocol,host:location.host},
  WebSocket:(globalThis as unknown as {WebSocket?:unknown}).WebSocket,
  probe:version=>active()?probeStreamSession(version):Promise.resolve({status:0}),
  onState:(state,detail)=>{if(active())handleStreamState(state,detail)},
  onSamples:(items,meta)=>{if(active())applyStreamSamples(items,meta)},
  onInvalid:reason=>{if(active())handleStreamInvalid(reason)},
  onVersionChanged:()=>{if(active())void reloadScene('画面发布版本已变化，正在重新加载最新画面。')},
  onUnauthorized:()=>{if(active())detailExpired()},
 })
 streamClient=client
 client.start(version.value)
}
async function reloadScene(message:string){
 stopStream()
 closeInteractions();initialProjection=null;scene.value=null;version.value='';samples.value={}
 streamState.value='connecting'
 error.value=message
 const operation=reads.begin()
 try{
  await fetchScene(operation)
  if(!current(operation))return
  error.value=''
  streamNotice.value=''
  startStream()
  if(!denseRuntimeScope())void refresh()
 }catch(e){if(current(operation)){streamState.value='idle';error.value=e instanceof Error?e.message:'画面重新加载失败';schedulePoll()}}
}
// A live WebSocket may run for days without making an HTTP request.
// Renew the HttpOnly view cookie separately, without retaining the link secret.
let renewal:ReturnType<typeof setTimeout>|undefined
function stopRenewal(){
 if(renewal!==undefined)clearTimeout(renewal)
 renewal=undefined
}
function scheduleRenewal(operation:Operation,delay=60*60*1000){
 stopRenewal()
 renewal=setTimeout(async()=>{
  if(!current(operation)||!authenticated.value)return
  let retry=false
  try{
   const {response}=await timelyJSON('/api/v1/runtime/'+encodeURIComponent(slug)+'/renew',{method:'POST',cache:'no-store'},operation.signal)
   if(!current(operation)||!authenticated.value)return
   if(response.status===401||response.status===403){detailExpired();return}
   retry=!response.ok
  }catch{retry=true}
  if(current(operation)&&authenticated.value)scheduleRenewal(operation,retry?60000:undefined)
 },delay)
}
async function boot() {
 const operation=authReads.begin(),fragmentToken=tokenFragment()
 try {
  if(fragmentToken!==null){
   if(!fragmentToken){history.replaceState(null,'',location.pathname+location.search);throw Error('画面令牌格式无效，请使用完整的访问链接')}
   const exchange=await timelyJSON('/api/v1/runtime/'+encodeURIComponent(slug)+'/exchange',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({token:fragmentToken})},operation.signal)
   if(!current(operation)||tokenFragment()!==fragmentToken)return
   history.replaceState(null,'',location.pathname+location.search)
   if(!exchange.response.ok)throw new Error(exchange.data.error?.message || '画面令牌无效')
   authenticated.value=true;initialized.value=true;loading.value=false
   scheduleRenewal(operation)
   const zone=(exchange.data as {data?:{timezone?:unknown}}|undefined)?.data?.timezone
   if(!applyServerTimeZone(zone))reportTimeZoneUnavailable('画面令牌会话未提供有效的服务端时区配置')
   await refresh()
   if(current(operation)&&authenticated.value&&!streamClient)startStream()
   return
  }
  const {response,data}=await timelyJSON('/api/v1/auth/me',{cache:'no-store'},operation.signal)
  if(!current(operation))return
  if(!response.ok)throw new Error(data.error?.message || `认证状态读取失败 (${response.status})`)
  initialized.value=!!data.data?.initialized;authenticated.value=!!data.data?.authenticated
  if(authenticated.value){
   // Administrators keep the previous behavior: the full /settings document is
   // readable with their session. A failure is surfaced instead of hidden.
   await loadConfiguredTimeZone(true)
   if(!current(operation))return
   await refresh()
   if(current(operation)&&authenticated.value&&!streamClient)startStream()
   return
  }
  // A scoped view cookie survives a page reload while the one-time token does
  // not; recover the authorized scene before showing the admin login form.
  if(await tryRestoreViewSession(operation)){
   scheduleRenewal(operation,0)
   await refresh()
   if(current(operation)&&authenticated.value&&!streamClient)startStream()
  }
 }
 catch(e){if(current(operation))error.value=e instanceof Error?e.message:'认证状态读取失败'}finally{if(current(operation))loading.value=false}
}
async function tryRestoreViewSession(operation:Operation):Promise<boolean>{
 if(targetVersionInvalid)return false
 try{
  await fetchScene(operation)
  if(!current(operation))return false
  authenticated.value=true
  streamState.value='connecting'
  return true
 }catch(e){if(current(operation))error.value=e instanceof Error?e.message:'画面会话恢复失败';return false}
}
async function login() {
 if(!canLogin.value)return
 loginBusy.value=true;error.value=''
 const operation=authReads.begin()
 try {
  const {response,data}=await timelyJSON('/api/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({username:username.value,password:password.value})},operation.signal)
  if(!current(operation))return
  if(!response.ok)throw new Error(data.error?.message || `登录失败 (${response.status})`)
  password.value='';authenticated.value=true
  await loadConfiguredTimeZone(true)
  if(!current(operation))return
  await refresh()
  if(current(operation)&&authenticated.value&&!streamClient)startStream()
 }
 catch(e){if(current(operation))error.value=e instanceof Error?e.message:'登录失败'}finally{if(current(operation))loginBusy.value=false}
}
function offline(){browserOffline.value=true;if(!authenticated.value)return;stopStream();reads.cancel();closeInteractions();samples.value={};error.value='网络已断开，实时数据不可用';streamState.value='retrying';streamNotice.value='网络已断开，正在等待恢复；恢复后重新建立实时推送。';if(timer)clearTimeout(timer);timer=setTimeout(refresh,3000)}
function online(){browserOffline.value=false;revalidate()}
function revalidate(){
 if(disposed||!authenticated.value||document.visibilityState!=='visible')return
 if(streamClient&&streamState.value==='live'){streamClient.resync();return}
 samples.value={}
 void refresh()
 if(!streamClient)startStream()
}
// 共享画面模型（F-03）：scene/samples 变化时只构建一次，绘制与选中/跳转校验共用。
// 样本变更由构建器根据其真实缓存基线推导，避免组件再扫描一次前后快照。
let modelScene:unknown=null
let modelSamples:Record<string,Sample>|null=null
const sceneModel=computed<SceneModel|null>(()=>{
 const nextScene=scene.value,nextSamples=samples.value
 const seed=initialProjection
 initialProjection=null
 if(seed&&seed.scene===nextScene){
  modelScene=seed.scene
  modelSamples=seed.samples
  if(seed.samples===nextSamples)return seed.model
 }
 const changed=modelScene===nextScene&&modelSamples!==null&&modelSamples!==nextSamples?COMPARE_RUNTIME_SAMPLES:undefined
 const next=buildSceneModel(nextScene,nextSamples,true,changed)
 modelScene=nextScene
 modelSamples=nextSamples
 return next
})
const qualityNotice=computed(()=>{
 if(!scene.value||!authenticated.value)return ''
 const ids=allowedScenePointIDs.value
 let invalid=0
 const sampleMap=samples.value
 for(const id of ids)if(sampleMap[id]?.quality!=='good')invalid++
 return invalid?`${invalid} 个测点尚无有效实时值或数据品质异常；异常值已标识。`:''
})
function isSelectable(value:{objectId:string;pointId:string;version:string}){
 if(!scene.value||!version.value||value.version!==version.value)return false
 const model=sceneModel.value
 return !!model?.shapes.some(shape=>shape.id===value.objectId&&shape.visible&&shape.pointId===value.pointId)
}
function isNavigable(value:Interaction){
 if(!authenticated.value||!scene.value||!version.value||value.version!==version.value)return false
 return !!value.navigateTarget && !!sceneModel.value?.shapes.some(shape=>{
  if(shape.id!==value.objectId||!shape.visible)return false
  if(value.navigationTrigger==='dblclick')return shape.dblAction?.type==='navigate'&&shape.dblAction.targetScreenId===value.navigateTarget
  const trigger=shape.dblAction?.type==='navigate'?'click':undefined
  return value.navigationTrigger===trigger&&shape.navigateTarget===value.navigateTarget
 })
}
function cancelNavigation(){navigationReads.cancel();activeNavigation=null;navigationBusy.value=false}
async function navigate(value:Interaction){
 if(navigationBusy.value||!isNavigable(value))return
 choice.value=null;navigationError.value='';navigationBusy.value=true;activeNavigation=value
 const operation=navigationReads.begin()
 try{
  const query=new URLSearchParams({version:value.version,objectId:value.objectId})
  if(value.navigationTrigger)query.set('trigger',value.navigationTrigger)
  const {response,data}=await timelyJSON(`/api/v1/runtime/${encodeURIComponent(slug)}/navigation?${query}`,{cache:'no-store'},operation.signal)
  if(!current(operation)||!isNavigable(value))return
  if(response.status===401||response.status===403){detailExpired();return}
  if(response.status===409){detailInvalidated();return}
  if(!response.ok)throw Error('目标画面未发布或跳转不可用')
  const path=navigationPath(data?.data,value.version,value.objectId,value.navigateTarget,value.navigationTrigger)
  if(current(operation)&&isNavigable(value))location.assign(path)
 }catch(e){if(current(operation))navigationError.value=e instanceof Error?e.message:'画面跳转失败'}
 finally{if(current(operation)){navigationBusy.value=false;activeNavigation=null}}
}
function goBack(){if(window.history.length>1){window.history.back()}else{navigationError.value='没有可返回的页面'}}
const historyObject=ref(''),popupObject=ref('')
function selectPoint(value:SceneClickPayload){
 // A click between incoming and rendered frames must use current visibility.
 const pending=sampleFrames.take()
 if(pending)samples.value={...samples.value,...pending}
 if(navigationBusy.value||!authenticated.value||!version.value)return
 const shape=sceneModel.value?.shapes.find(item=>item.id===value.objectId&&item.visible)
 if(!shape)return
 if(value.backAction&&!shape.backAction||value.historyAction&&!shape.historyAction&&shape.dblAction?.type!=='history'||value.popupAction&&!shape.popupAction)return
 if(value.backAction){goBack();return}
 if(value.historyAction){historyObject.value=value.objectId;return}
 if(value.popupAction){popupObject.value=value.objectId;return}
 const candidate={...value,navigateTarget:value.navigateTarget||'',version:version.value}
 if(candidate.navigateTarget&&isNavigable(candidate)){
  if(candidate.pointId&&isSelectable(candidate))choice.value=candidate
  else void navigate(candidate)
 }else if(candidate.pointId&&isSelectable(candidate))selectedPoint.value=candidate
}
function chooseDetail(){const value=choice.value;choice.value=null;if(value&&isSelectable(value))selectedPoint.value=value}
function navigateChoice(){const value=choice.value;if(value)void navigate(value)}
function closeInteractions(){selectedPoint.value=null;choice.value=null;historyObject.value='';popupObject.value='';cancelNavigation();navigationError.value=''}
function detailExpired(){stopRenewal();closeInteractions();reads.cancel();if(timer)clearTimeout(timer);timer=undefined;stopStream();streamState.value='unauthorized';initialProjection=null;scene.value=null;version.value='';samples.value={};authenticated.value=false;error.value='会话已失效，请重新登录'}
function detailInvalidated(){closeInteractions();reads.cancel();void reloadScene('发布版本已变化或测点绑定不可用，正在重新加载')}
watch([scene,samples,version],()=>{
 if(selectedPoint.value&&!isSelectable(selectedPoint.value))selectedPoint.value=null
 if(choice.value&&(!isSelectable(choice.value)||!isNavigable(choice.value)))choice.value=null
 if(popupObject.value&&!sceneModel.value?.shapes.some(shape=>shape.id===popupObject.value&&shape.visible&&shape.popupAction))popupObject.value=''
 if(historyObject.value&&!sceneModel.value?.shapes.some(shape=>shape.id===historyObject.value&&shape.visible&&(shape.historyAction||shape.dblAction?.type==='history')))historyObject.value=''
 if(activeNavigation&&!isNavigable(activeNavigation)){cancelNavigation();navigationError.value='图元状态已变化，跳转已取消'}
},{flush:'sync'})
onMounted(()=>{window.addEventListener('hashchange',tokenFragmentChanged);window.addEventListener('offline',offline);window.addEventListener('online',online);window.addEventListener('focus',revalidate);document.addEventListener('visibilitychange',revalidate);void boot()})
onUnmounted(()=>{disposed=true;stopRenewal();stopStream();if(timer)clearTimeout(timer);window.removeEventListener('hashchange',tokenFragmentChanged);window.removeEventListener('offline',offline);window.removeEventListener('online',online);window.removeEventListener('focus',revalidate);document.removeEventListener('visibilitychange',revalidate);reads.cancel();authReads.cancel();cancelNavigation()})
</script>
<template>
 <main ref="runtimeRoot" class="runtime" tabindex="-1" :data-connection="streamState" :data-version="version" :aria-busy="loading">
  <div v-if="loading" class="runtime-state">
   <WorkbenchFeedback class="runtime-status-card" state="loading" title="正在加载画面…" detail="正在核对访问权限。" />
  </div>
  <div v-else-if="!authenticated" class="runtime-state">
   <form v-if="initialized" class="login" aria-labelledby="runtime-login-title" aria-describedby="runtime-login-help" :aria-busy="loginBusy" @submit.prevent="login">
    <h1 id="runtime-login-title">画面访问验证</h1>
    <p id="runtime-login-help" class="runtime-login-help">这是独立只读画面。免登录链接失效时，可向画面管理员获取有效链接。</p>
    <p v-if="error" class="alert error runtime-login-error" role="alert">{{ error }}</p>
    <label>用户名<input v-model="username" autocomplete="username" required></label>
    <label>密码<input v-model="password" type="password" autocomplete="current-password" required></label>
    <button type="submit" class="primary wide" :disabled="!canLogin">{{loginBusy?'登录中…':'登录'}}</button>
   </form>
   <WorkbenchFeedback v-else class="runtime-status-card" :state="error ? 'error' : 'empty'" heading="h1" title="系统尚未初始化，暂时无法访问画面。" :detail="error" />
  </div>
  <template v-else>
   <RuntimeScene v-if="scene" :scene="scene" :samples="samples" :model="sceneModel" :slug="slug" :version="version" @point-select="selectPoint" />
   <div v-else class="runtime-state">
    <WorkbenchFeedback v-if="!error || streamState==='connecting'" class="runtime-status-card" state="loading" title="正在读取画面…" :detail="error || '正在读取已发布的画面。'" />
    <WorkbenchFeedback v-else class="runtime-status-card" state="error" heading="h1" title="暂时无法显示画面" :detail="error" />
   </div>
   <AppModal v-if="choice" label="选择图元操作" size="small" :return-focus="runtimeRoot" @dismiss="choice=null">
    <section class="modal-card runtime-choice">
     <header><h2>选择图元操作</h2></header>
     <div class="modal-body">此图元同时关联测点和画面跳转，请选择操作。</div>
     <footer>
      <button type="button" class="outline" autofocus @click="choice=null">取消</button>
      <button type="button" class="outline" @click="chooseDetail">查看测点详情</button>
      <button type="button" class="primary" @click="navigateChoice">跳转画面</button>
     </footer>
    </section>
   </AppModal>
   <RuntimeActionPopup v-if="popupObject" :key="`popup:${version}:${popupObject}`" :slug="slug" :version="version" :object-id="popupObject" :samples="samples" :subscribed-point-ids="allowedScenePointIDs" @close="popupObject=''" @expired="detailExpired" @invalidated="detailInvalidated" />
   <RuntimeMultiHistory v-if="historyObject" :key="`multi:${version}:${historyObject}`" :slug="slug" :version="version" :object-id="historyObject" @close="historyObject=''" @expired="detailExpired" @invalidated="detailInvalidated" />
   <RuntimePointDetail v-if="selectedPoint" :key="`${selectedPoint.version}:${selectedPoint.objectId}`" :slug="slug" :version="selectedPoint.version" :object-id="selectedPoint.objectId" :point-id="selectedPoint.pointId" :sample="samples[selectedPoint.pointId]" :return-focus="runtimeRoot" @close="selectedPoint=null" @expired="detailExpired" @invalidated="detailInvalidated" />
  </template>
  <aside v-if="navigationError || navigationBusy || authenticated && scene && (error || streamNotice || timeZoneError || qualityNotice)" class="runtime-notices" aria-label="画面状态提示">
   <p v-if="authenticated && scene && error" class="runtime-notice error" :data-tone="browserOffline ? 'unavailable' : 'invalid'" role="alert">{{error}}</p>
   <p v-if="authenticated&&streamNotice" class="runtime-notice warning" :data-tone="browserOffline ? 'unavailable' : streamState === 'connecting' ? 'info' : 'warning'" role="status">{{streamNotice}}</p>
   <p v-if="authenticated&&qualityNotice" class="runtime-notice warning" data-tone="warning" role="status">{{qualityNotice}}</p>
   <p v-if="authenticated&&timeZoneError" class="runtime-notice warning" data-tone="warning" role="status">未能读取服务端时区配置，历史时间按北京时间显示（{{timeZoneError}}）</p>
   <p v-if="navigationBusy" class="runtime-notice warning" data-tone="info" role="status">正在检查跳转目标…</p>
   <p v-if="navigationError" class="runtime-notice error" data-tone="invalid" role="alert">{{navigationError}}</p>
  </aside>
 </main>
</template>
<style scoped>
.runtime{position:relative;width:100%;height:100vh;height:100dvh;overflow:hidden;background:var(--c-panel);color:var(--c-text)}
.runtime-state{height:100%;display:grid;align-items:safe center;justify-items:center;padding:clamp(14px,4vw,24px);overflow:auto;background:var(--c-bg)}
.runtime-status-card,.login{width:min(420px,100%);min-inline-size:0}
.login{padding:clamp(16px,4vw,28px);background:var(--c-panel);border:1px solid var(--c-line);border-radius:var(--radius-lg)}
.login h1{margin:0;font-size:clamp(18px,3vw,23px);line-height:1.3}
.runtime-login-help{margin:8px 0;color:var(--c-text-2)}
.runtime-login-error{margin:12px 0;overflow-wrap:anywhere}
.login :is(input,button):focus-visible{outline:2px solid var(--ui-focus);outline-offset:2px}
.login label{display:block;margin:14px 0}.login input{display:block;width:100%;padding:8px;margin-top:5px}
.login button{min-height:40px}
.login button:disabled{opacity:1;background:var(--c-panel-2);color:var(--c-muted);border-color:var(--c-line)}
.runtime-notices{position:absolute;left:8px;bottom:8px;z-index:10;max-width:min(640px,calc(100% - 16px));display:grid;gap:4px;pointer-events:none}
.runtime-choice footer{flex-wrap:wrap}
.runtime-choice :is(header,footer){flex:none}
.runtime-choice :is(header,footer) button{min-block-size:36px}
</style>
