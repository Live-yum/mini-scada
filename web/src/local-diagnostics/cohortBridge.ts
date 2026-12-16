// Private opt-in diagnostics, never shipped. All arms run the same hooks and lineage checks.
import {CADENCE_MS,createPixelCohort,receivedMS,type Palette,type RGBA} from './pixelCohort'
type Identity={generation:number;version:number;streamId:string}
type Sample={quality:string;value:unknown;receivedTime?:string}
type Accepted=Identity & Required<Sample> & {pointId:string;seq:number;callbackAtMs:number}
type Marker={id:string;pointId:string;x:number;y:number;slot:number;sampleOffset:number}
type Init={epochMs:number;palette:Palette;points:readonly string[];markers:readonly Marker[];width:number;height:number;encoding:"indexed-v1"|"compact-v1"|"legacy"}
type Shape={id:string;visible:boolean;pointId:string;style:Record<string,unknown>}
type Model={shapes:readonly Shape[]}
type Node={source:Shape;shape:unknown}
type Geometry={scale:number;x:number;y:number;dpr:number;width:number;height:number}
type Root={canvas:{view:unknown};on:(kind:string,fn:(event:{renderBounds?:{width:number;height:number}})=>void)=>unknown}
type Result=Extract<ReturnType<ReturnType<typeof createPixelCohort>['paint']>,{ok:true}>
type Entry={identity:Identity;markers:Accepted[];shapes:Shape[]}
type Mode='off'|'single'|'pixels'
const page=typeof window==='undefined'?undefined:window as Window & {
 __scadaLocalPixelCohortInit?:Init
 __scadaPixelWire?:{bracket:()=>void;report:()=>object}
 __scadaLocalPixelCohort?:{open:(ms:number,m:Mode)=>boolean;report:()=>object;close:()=>boolean}
}
const proposed=import.meta.env.VITE_SCADA_LOCAL_PIXEL_COHORT==='1'&&page?.location.protocol==='http:'&&
 page.location.hostname==='127.0.0.1'&&page.location.pathname.startsWith('/view/')?page.__scadaLocalPixelCohortInit:undefined
const validId=(id:string)=>/^[0-9a-f]{32}$/.test(id)
const cfg=proposed&&[32,10000,20000].includes(proposed.points.length)&&new Set(proposed.points).size===proposed.points.length&&
 proposed.points.every(validId)&&proposed.markers.length===5&&new Set(proposed.markers.map(m=>m.id)).size===5&&
 new Set(proposed.markers.map(m=>m.pointId)).size===5&&proposed.markers.every(m=>proposed.points.includes(m.pointId)&&
 /^cohort-p[0-4]$/.test(m.id)&&Number.isInteger(m.slot)&&Number.isInteger(m.x)&&Number.isInteger(m.y)&&
 m.y===proposed.markers[0].y&&m.x>=proposed.markers[0].x&&m.x<proposed.markers[0].x+125&&
 m.sampleOffset===(m.x-proposed.markers[0].x)*4)?proposed:undefined
const now=()=>performance.timeOrigin+performance.now()
export const bridgeIndexedRequested=()=>cfg?.encoding==='indexed-v1'
let receivedEncoding:string|undefined
let observeEndsMs=0
export type WireRow={
 socketOrdinal:number;wireOrdinal:number;opcode:1|2;callbackEpochMs:number;
 characters:number;op:string|null;seq:number|null
}
const wireRows:WireRow[]=[]
const wireStreams=new Set<string>()
const clockRows:Array<{lowerEpochMs:number;wallEpochMs:number;upperEpochMs:number}>=[]
let socketCount=0,wireCount=0,wireTruncated=0
export function bridgeWireURL(input:string):string{
 if(!cfg)return input
 const u=new URL(input)
 if(u.protocol!=='ws:'||u.hostname!=='127.0.0.1')throw Error('private wire opt-in refused')
 u.searchParams.set('__pixel_diag_markers',cfg.markers.map(m=>m.pointId).join(','))
 return u.href
}
export function bridgeWireOpen(){
 if(!cfg)return 0
 return ++socketCount
}
export function bridgeWireStart(s:number,raw:unknown):WireRow|undefined{
 if(!cfg||!s)return
 const index=++wireCount
 if(wireRows.length===2048){wireTruncated++;return}
 const row:WireRow={socketOrdinal:s,wireOrdinal:index,opcode:typeof raw==='string'?1:2,
   callbackEpochMs:now(),characters:typeof raw==='string'?raw.length:0,op:null,seq:null}
 wireRows.push(row)
 return row
}
export function bridgeWireParsed(row:WireRow|undefined,data:{op?:unknown;seq?:unknown;streamId?:unknown}|null){
 if(!row||!data)return
 const valid=['snapshot','delta','pong','heartbeat','error','version-changed']
 if(typeof data.op==='string')row.op=valid.includes(data.op)?data.op:'other'
 if(typeof data.seq==='number'&&Number.isSafeInteger(data.seq))row.seq=data.seq
 if(typeof data.streamId==='string'&&/^[0-9a-f]{32}$/.test(data.streamId))wireStreams.add(data.streamId)
}
if(cfg&&page)page.__scadaPixelWire={
 bracket(){
  const a=now(),wall=Date.now(),b=now()
  if(clockRows.length<16)clockRows.push({lowerEpochMs:a,wallEpochMs:wall,upperEpochMs:b})
 },
 report(){return {rows:wireRows,clockRows,streams:[...wireStreams],socketCount,wireTruncated}},
}
const geometryKey=(g:Geometry)=>[g.scale,g.x,g.y,g.dpr,g.width,g.height].join("/")
const markerPointIDs=cfg?.markers.map(marker=>marker.pointId)??[]
const markerIndex=new Map(markerPointIDs.map((id,i)=>[id,i]))
const pointScope=new Set(cfg?.points),seenPoints=new Set<string>()
const accepted=new WeakMap<object,Accepted>()
const models=new WeakMap<object,Entry>()
let readTrace:Array<Accepted|undefined>|undefined, markerSlots:number[]|undefined
const meter=createPixelCohort()
let versionKey='',versionSerial=0,identifier:Identity|undefined,confirmedSeq=0
let ticket:symbol|undefined, startsMs=0,endsMs=0,drawId=0,submissionId=0,mode:Mode='off'
let pointPixels:Array<{marker:number;bucket:number;ageMs:number;callbackMs:number;atMs:number;seq:number}>=[], lastReadColors:string[]=[],lastPointTick=[-1,-1,-1,-1,-1]
let samples:Array<Result&{atMs:number}>=[],cycles:Record<string,number>={},readMs:number[]=[],drawGapMs:number[]=[],
 frameGapMs:number[]=[],raF=0,lastFrame=0,lastDraw=0,longTasks:number[]=[],longObs:PerformanceObserver|undefined,
 visible: {code:string;start:number;last:number;known:boolean;leftCensored:boolean;ageAtStart:number}|undefined,holds:Array<{durationMs:number;staleHoldMs:number;rightCensored:boolean;leftCensored:boolean}>=[],
 readyCommits=0
const acceptedTicks=new Set<number>(), submittedTicks=new Set<number>()
const record=(name:string)=>{if(ticket&&now()<endsMs)cycles[name]=(cycles[name]??0)+1}
function same(a:Identity|undefined,b:Identity|undefined){
 return !!(a&&b&&a.generation===b.generation&&a.version===b.version&&a.streamId===b.streamId)
}
function finishHold(at:number,rightCensored:boolean){
 if(visible?.known&&visible.start<endsMs){const durationMs=Math.max(0,Math.min(at,endsMs)-visible.start);holds.push({durationMs,staleHoldMs:Math.max(0,durationMs-Math.max(0,250-visible.ageAtStart)),rightCensored:rightCensored||at>endsMs,leftCensored:visible.leftCensored})}
 visible=undefined
}
export function bridgeAccept(frame:Readonly<Record<string,Sample>>, generation:number, version:string,
 meta:{streamId:string;seq:number;sampleEncoding?:string}, callbackAtMs:number){
 if(!cfg||!validId(version))return
 receivedEncoding=meta.sampleEncoding??"legacy"
 if(version!==versionKey){versionKey=version;versionSerial++;markerSlots=undefined;readyCommits=0}
 const next={generation,version:versionSerial,streamId:meta.streamId}
 if(!same(identifier,next)){record('streamChanged');confirmedSeq=0}
 identifier=next
 if(seenPoints.size<pointScope.size)for(const id of cfg.points){
  if(!seenPoints.has(id)&&Object.hasOwn(frame,id)&&frame[id].quality==='good')seenPoints.add(id)
 }
 for(const pointId of markerPointIDs){
  if(!Object.hasOwn(frame,pointId))continue
  const reading=frame[pointId]
  if(reading.receivedTime)accepted.set(reading,{...next,pointId,seq:meta.seq,callbackAtMs,
    quality:reading.quality,value:reading.value,receivedTime:reading.receivedTime})
 }
}
export function bridgeConfirm(streamId:string,seq:number){
 if(cfg&&identifier?.streamId===streamId)confirmedSeq=Math.max(confirmedSeq,seq)
}
export function bridgeInvalidate(){
 if(cfg){record('invalidated');identifier=undefined;confirmedSeq=0;readyCommits=0}
}
export function bridgeColorRead(id:string,reading:Sample|undefined){
 if(!readTrace||!reading)return
 const i=markerIndex.get(id)
 if(i===undefined)return
 const proof=accepted.get(reading)
 if(proof?.pointId===id)readTrace[i]=proof
}
export function bridgeBuild<T extends Model|null>(build:()=>T,source:Readonly<Record<string,Sample>>,previous:Model|null){
 if(!cfg)return build()
 const old=readTrace,observed:Array<Accepted|undefined>=[]
 readTrace=observed
 let model:T
 try{model=build()}finally{readTrace=old}
 if(!model||!identifier)return model
 // One bounded-by-object-limit layout lookup on the first scene for this
 // version; steady runs use five numeric offsets and validate each identity.
 if(!markerSlots){
  const indices=cfg.markers.map(m=>model.shapes[m.slot]?.id===m.id?m.slot:model.shapes.findIndex(s=>s.id===m.id))
  if(indices.some(i=>i<0)){record('noMarkerSlot');return model}
  markerSlots=indices
 }
 const prior=previous?models.get(previous):undefined
 const trace:Accepted[]=[],shapes:Shape[]=[]
 for(let i=0;i<5;i++){
  const marker=cfg.markers[i],shape=model.shapes[markerSlots[i]],reading=source[marker.pointId]
  const proof=reading?accepted.get(reading):undefined
  const stoodStill=prior?.markers[i]===proof&&prior?.shapes[i]===shape
  if(!shape?.visible||shape.id!==marker.id||shape.pointId!==marker.pointId||!proof||!same(identifier,proof)||
    (observed[i]!==proof&&!stoodStill)){record('unprovenModel');return model}
  trace.push(proof);shapes.push(shape)
 }
 models.set(model,{identity:identifier,markers:trace,shapes})
 return model
}
function sampleRAF(ts:number){
 const time=performance.timeOrigin+ts
 if(time>=endsMs)return
 if(time>=startsMs){if(lastFrame)frameGapMs.push(time-lastFrame);lastFrame=time}
 raF=requestAnimationFrame(sampleRAF)
}
function canRead(v:unknown):v is HTMLCanvasElement{
 return v instanceof HTMLCanvasElement&&v.isConnected
}
export function bridgeRoot(root:Root,startKind:string,endKind:string){
 if(!cfg)return {commit:(_m:Model,_n:ReadonlyMap<string,Node>,_g:Geometry)=>{},dispose:()=>{}}
 let disposed=false,pass=0,committed:{id:number;atMs:number;entry:Entry}|undefined
 let snapshot:typeof committed
 let raster:Geometry|undefined,activeTicket:symbol|undefined,rasterKey=""
 root.on(startKind,()=>{
  if(disposed||!ticket)return
  if(activeTicket!==ticket){activeTicket=ticket;rasterKey=raster?geometryKey(raster):""}
  pass=++drawId
  snapshot=committed
 })
 root.on(endKind,event=>{
  if(disposed||!ticket||!pass)return
  const draw=pass;pass=0
  const painted=snapshot;snapshot=undefined
  if(!event.renderBounds||event.renderBounds.width<=0||event.renderBounds.height<=0){record('emptyPass');return}
  const at=now()
  if(at<startsMs||at>=observeEndsMs)return
  record('nonemptyDraw')
  if(at<endsMs){if(lastDraw)drawGapMs.push(at-lastDraw);lastDraw=at}
  const coherent=!!(painted&&painted===committed&&same(identifier,painted.entry.identity)&&
     !painted.entry.markers.some(m=>m.seq>confirmedSeq))
  if(coherent){
   // Count browser-committed marker cohorts independently of readback (including the off arm).
   const c=painted!.entry.markers.map(m=>receivedMS(m.receivedTime))
   if(c.every(t=>t!==null)){
    const ticks=c.map(t=>Math.floor((t!-cfg.epochMs)/CADENCE_MS))
    if(ticks.every(t=>t===ticks[0]))acceptedTicks.add(ticks[0])
   }
  }else record('unconfirmedPass')
  if(mode==='off')return
  const canvas=root.canvas.view
  if(!raster||raster.dpr!==1||raster.scale!==1||rasterKey!==geometryKey(raster)||!canRead(canvas)||canvas.width!==raster.width||canvas.height!==raster.height){
   record('geometry');finishHold(at,true);return
  }
  const context=canvas.getContext('2d')
  if(!context){record('context');finishHold(at,true);return}
  const x=Math.floor(cfg.markers[0].x+raster.x),y=Math.floor(cfg.markers[0].y+raster.y)
  if(x<0||y<0||x+125>canvas.width||y>=canvas.height){record("geometry");finishHold(at,true);return}
  let roi:Uint8ClampedArray
  const readStart=performance.now()
  try{roi=context.getImageData(x,y,mode==='single'?1:125,1).data}
  catch{record('readbackFailure');finishHold(at,true);return}
  if(at<endsMs)readMs.push(performance.now()-readStart)
  if(mode==='single')return
  const ended=now()
  const pixels=cfg.markers.map(m=>Array.from(roi.slice(m.sampleOffset,m.sampleOffset+4)) as unknown as RGBA)
  const colors=pixels.map(p=>'#'+p.slice(0,3).map(v=>v.toString(16).padStart(2,'0')).join(''))
  // Secondary proof: a physical one-pixel transition after a previous actual
  // read, exact current node+sample provenance, and the declared opaque fill.
  // Unlike the five-point gate, this doesn't wait for unrelated points, but an
  // unchanged/repeated color (even if model updated) earns no credit at all.
  if(coherent&&ended<observeEndsMs){
   for(let j=0;j<5;j++){
    const trace=painted!.entry.markers[j],shape=painted!.entry.shapes[j],rgba=pixels[j]
    if(!lastReadColors[j]||lastReadColors[j]===colors[j]||rgba[3]!==255||shape.style.fill!==colors[j]||trace.quality!=='good')continue
    const received=receivedMS(trace.receivedTime)
    if(received===null||received>trace.callbackAtMs||trace.callbackAtMs>ended)continue
    const bucket=Math.floor((received-cfg.epochMs)/CADENCE_MS)
    if(bucket<=lastPointTick[j])continue
    lastPointTick[j]=bucket
    pointPixels.push({marker:j,bucket,ageMs:ended-received,callbackMs:ended-trace.callbackAtMs,atMs:ended,seq:trace.seq})
   }
  }
  lastReadColors=colors.map((x,j)=>pixels[j][3]===255?x:'transparent')
  const colorKey=pixels.map(p=>p.join(',')).join(';')
  let result:ReturnType<typeof meter.paint>|undefined
  if(coherent)result=meter.paint(ticket,{drawId:draw,submissionId:painted!.id,atMs:ended,pixels})
  if(result?.ok){record('matched');samples.push({...result,atMs:ended})}
  else if(result)record('paint_'+result.reason)
  if(visible?.code!==colorKey){
   finishHold(ended,false)
   visible={code:colorKey,known:!!result?.ok,start:ended,last:ended,leftCensored:samples.length===1&&!!result?.ok,ageAtStart:result?.ok?Math.max(...result.agesMs):0}
  }else if(visible){
   visible.last=ended
   if(!visible.known&&result?.ok){visible.start=ended;visible.known=true;visible.leftCensored=true;visible.ageAtStart=Math.max(...result.agesMs)}
  }
 })
 return {
  commit(model:Model,nodes:ReadonlyMap<string,Node>,geometry:Geometry){
   raster=geometry
   committed=undefined
   const trace=models.get(model)
   if(!trace||!same(identifier,trace.identity))return
   if(cfg.markers.some((marker,i)=>{
    const node=nodes.get(marker.id),source=trace.shapes[i]
    return node?.source!==source||(node.shape as {fill?:unknown}).fill!==source.style.fill
   })){record('wrongNode');return}
   readyCommits++
   const current={id:++submissionId,atMs:now(),entry:trace}
   committed=current
   if(ticket){
    const result=meter.submit(ticket,{id:current.id,atMs:current.atMs,markers:trace.markers})
    if(result.ok){record('submitted');submittedTicks.add(result.bucket)}
    else record('submit_'+result.reason)
   }
  },
  dispose(){disposed=true;committed=undefined;snapshot=undefined;pass=0;if(ticket)finishHold(Math.min(now(),endsMs),true)},
 }
}
if(cfg&&page){
 page.__scadaLocalPixelCohort={
  open(ms:number,m:Mode){
   if(!identifier||confirmedSeq===0||seenPoints.size!==cfg.points.length||readyCommits<4||
      ![8000,10000,60000].includes(ms)||!['off','single','pixels'].includes(m))return false
   if(ticket)meter.close(ticket)
   cancelAnimationFrame(raF);longObs?.disconnect()
   startsMs=now();endsMs=startsMs+ms;observeEndsMs=endsMs+(ms===60000?10000:0);drawId=0;samples=[];pointPixels=[];lastReadColors=[];lastPointTick=[-1,-1,-1,-1,-1];cycles={};readMs=[];drawGapMs=[]
   frameGapMs=[];lastFrame=0;lastDraw=0;longTasks=[];holds=[];visible=undefined;mode=m
   acceptedTicks.clear();submittedTicks.clear()
   const tick=Math.floor((startsMs-cfg.epochMs)/CADENCE_MS)
   if(tick<1)return false
   ticket=meter.begin({identity:identifier,pointIds:markerPointIDs,palette:cfg.palette,
    epochMs:cfg.epochMs,startsMs,endsMs:observeEndsMs,firstDecodeTick:Math.max(0,tick-100)})
   raF=requestAnimationFrame(sampleRAF)
   longObs=new PerformanceObserver(list=>{
    for(const entry of list.getEntries()){
     const at=entry.startTime+performance.timeOrigin
     if(at>=startsMs&&at<endsMs)longTasks.push(entry.duration)
    }
   })
   longObs.observe({type:'longtask'})
   return true
  },
  report(){
   const nominalStart=Math.ceil((startsMs-cfg.epochMs)/CADENCE_MS)
   const nominalEnd=Math.floor((endsMs-cfg.epochMs)/CADENCE_MS)
   const observed=holds.slice()
   const current=visible
   if(current?.known&&current.start<endsMs){const durationMs=Math.max(0,Math.min(now(),endsMs)-current.start);observed.push({durationMs,staleHoldMs:Math.max(0,durationMs-Math.max(0,250-current.ageAtStart)),rightCensored:true,leftCensored:current.leftCensored})}
   return {mode,observedEncoding:receivedEncoding,observeEndsMs,readyCommits,windowMs:endsMs-startsMs,seen:seenPoints.size,cycles:{...cycles},
    samples:[...samples],pointPixels:[...pointPixels],nominalStart,nominalEnd,startsMs,endsMs,
    acceptedTicks:[...acceptedTicks],submittedTicks:[...submittedTicks],readMs:[...readMs],drawGapMs:[...drawGapMs],
    frameGapMs:[...frameGapMs],longTasks:[...longTasks],holds:observed}
  },
  close(){
   if(!ticket)return false
   cancelAnimationFrame(raF);longObs?.disconnect()
   const closed=meter.close(ticket);ticket=undefined;return closed
  },
 }
}
