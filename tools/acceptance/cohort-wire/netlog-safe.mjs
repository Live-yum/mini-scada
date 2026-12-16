import { existsSync, readFileSync, renameSync, statSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'

const EVENTS=['WEBSOCKET_RECV_FRAME_HEADER','SOCKET_BYTES_RECEIVED',
 'HTTP_STREAM_REQUEST_BOUND_TO_JOB','SOCKET_POOL_BOUND_TO_SOCKET']
const LINKS=new Set(EVENTS.slice(2))
const MAX_RAW_BYTES=512*1024*1024
const problems={
 // Enumerated fixed strings from the unchanged original verifier only; never
 // emit external exception messages (they may carry URL/request content).
 'unknown NetLog time origin':'TIME_ORIGIN',
 'need one WS source in a separate capture':'WS_SOURCE_COUNT',
 'missing or ambiguous verified source chain':'SOURCE_CHAIN',
 'invalid socket byte stream':'SOCKET_BYTE_ORDER',
 'unsupported WS framing':'FRAME_FLAGS_OR_ORDER',
 'unsupported WS opcode':'FRAME_OPCODE',
 'invalid control frame':'CONTROL_FRAME',
 'no read before header':'HEADER_WITHOUT_PRECEDING_TCP_READ',
 'invalid cross-source event time':'HEADER_READ_CLOCK_ORDER',
 'socket bytes and frame-header ordering disagree':'PREFIX_CONSTRAINT_EMPTY',
 'actual Go 101 write count disagrees with Chrome header constraints':'PREFIX_ACTUAL_101_WRITE_DISAGREES',
 'data followed close':'DATA_AFTER_CLOSE',
 'missing continuation':'OUTSTANDING_FRAGMENT_BEFORE_NEXT_MESSAGE',
 'orphan continuation':'CONTINUATION_WITHOUT_MESSAGE',
 'truncated fragmentation or missing final frame':'CAPTURE_ENDED_WITH_UNFINISHED_MESSAGE',
 'no browser WS callbacks':'BROWSER_CALLBACKS_EMPTY',
 'missing initial NetLog message':'NETLOG_MESSAGE_COUNT_TOO_SMALL',
 'cannot align omissions by nearest timestamp':'NETLOG_MESSAGE_COUNT_MISMATCH',
 'missing JS ordinal':'BROWSER_CALLBACK_ORDINAL_GAP',
 'JS/NetLog opcode mismatch':'BROWSER_OPCODE_MISMATCH',
 'clock mismatch or misalignment':'FRAME_HEADER_AFTER_CALLBACK',
 'decoded byte length differs':'UNCOMPRESSED_BYTE_LENGTH_MISMATCH',
 'no causally possible payload read for this ordinal':'COMPLETE_PAYLOAD_AFTER_CALLBACK',
}
const prerequisites={
 'missing browser callback records':'BROWSER_CALLBACKS_EMPTY',
 'socket reconnect precludes strict ordinal join':'BROWSER_RECONNECTED',
 'browser ordinal gap':'BROWSER_CALLBACK_ORDINAL_GAP',
 'browser stream changed':'BROWSER_LOGICAL_STREAM_CHANGED',
 'missing clock validation':'MISSING_CLOCK_BRACKETS',
 'wall and performance clocks disagree':'CLOCK_BRACKET_CONFLICT',
 'server opened multiple instrumented streams; refuse ambiguous join':'MULTIPLE_GO_STREAMS',
 'absent or truncated server summary':'MISSING_OR_TRUNCATED_GO_SUMMARY',
 'server scope differs from fixture':'GO_SCOPE_MISMATCH',
 'server ordinal duplicated':'GO_ORDINAL_DUPLICATE',
 'server data sequence duplicated':'GO_SEQ_DUPLICATE',
 'server/browser data seq or ordinal mismatch':'GO_JS_ORDINAL_SEQ_MISMATCH',
 'browser data length exceeds server JSON bytes':'GO_JS_LENGTH_MISMATCH',
 'saved aligned/browser rows disagree':'SAVED_ALIGNMENT_LENGTH_MISMATCH',
 'saved alignment is from another run':'SAVED_ALIGNMENT_IDENTITY_MISMATCH',
}
const own=(obj,key)=>Object.hasOwn(obj,key)?obj[key]:undefined
export function failure(kind,error){
 const lookup=kind==='alignment'?problems:prerequisites
 const id=typeof error?.message==='string'?own(lookup,error.message.split('\n',1)[0]):undefined
 const safeID=id??(kind==='alignment'?'ALIGNMENT_UNCLASSIFIED':'PREREQUISITE_UNCLASSIFIED')
 return {failureKind:kind,assertionID:safeID}
}

function integer(x){
 if(Number.isSafeInteger(x))return x
 if(typeof x==='string'&&/^-?\d{1,17}$/.test(x)&&Number.isSafeInteger(Number(x)))return Number(x)
 return null
}
function bool(x){
 if(typeof x==='boolean')return x
 if(x===1||x===0)return x===1
 return null
}
const availableType=(dict,name)=>Number.isSafeInteger(dict?.[name])
export function sanitizeObject(n){
 const dict=n?.constants?.logEventTypes
 if(!dict||!Array.isArray(n?.events))return {failureKind:'raw-shape',assertionID:'RAW_STRUCTURE'}
 const absent=EVENTS.filter(name=>!availableType(dict,name))
 const tags=new Map(EVENTS.filter(name=>availableType(dict,name)).map(name=>[dict[name],name]))
 const headers=[],socketBytes=[],links=[]
 const counts={invalidHeaderRows:0,invalidSocketReadRows:0,invalidLinkRows:0,totalNumericSourceEvents:0}
 const offsetMs=integer(n.constants.timeTickOffset)
 for(const [eventIndex,e] of n.events.entries()){
  const type=tags.get(e?.type)
  if(!type)continue
  const source=integer(e?.source?.id),tickMs=integer(e?.time)
  const data=e?.params
  if(type==='WEBSOCKET_RECV_FRAME_HEADER'){
   const opcode=integer(data?.opcode),payload_length=integer(data?.payload_length)
   const flags=['masked','final','reserved1','reserved2','reserved3'].map(k=>bool(data?.[k]))
   if(source===null||tickMs===null||opcode===null||payload_length===null||flags.some(x=>x===null)){
    counts.invalidHeaderRows++;continue
   }
   const [masked,final,reserved1,reserved2,reserved3]=flags
   headers.push({source,eventIndex,tickMs,masked,final,opcode,payload_length,reserved1,reserved2,reserved3})
  }else if(type==='SOCKET_BYTES_RECEIVED'){
   const bytes=integer(data?.byte_count)
   // Same positive-byte selection as v1. Zero represents no received data.
   if(bytes===0)continue
   if(source===null||tickMs===null||bytes===null||bytes<0){
    counts.invalidSocketReadRows++;continue
   }
   socketBytes.push({source,eventIndex,tickMs,bytes})
  }else if(LINKS.has(type)){
   const dependency=integer(data?.source_dependency?.id)
   if(source===null||tickMs===null||dependency===null){
    counts.invalidLinkRows++;continue
   }
   links.push({source,tickMs,dependency,type,eventIndex})
  }
  counts.totalNumericSourceEvents++
 }
 const metadata={headers,socketBytes,links,offsetMs}
 const report={headerCount:headers.length,socketReadCount:socketBytes.length,linkCount:links.length,
  availableNumericOffset:offsetMs!==null,missingRequiredEventTypes:absent,...counts}
 // These in-scope headers cannot have a missing event; preserve the useful
 // sanitized material before refusing to analyze. Ambiguous link-source /
 // zero-match scenarios still go through the original verifier.
 if(offsetMs===null||absent.length||counts.invalidHeaderRows>0)
  return {metadata,report,failureKind:'raw-shape',assertionID:offsetMs===null?'RAW_TIME_ORIGIN':
   absent.length?'RAW_EVENT_TYPES_MISSING':'RAW_WEBSOCKET_HEADER_FIELDS'}
 return {metadata,report}
}
export function writeSafe(root,name,obj){
 const tmp=resolve(root,'.'+name+'.pending-'+process.pid)
 writeFileSync(tmp, JSON.stringify(obj)+'\n',{mode:0o600,flag:'wx'})
 renameSync(tmp,resolve(root,name))
}
export function captureOnDisk(raw, root){
 if(!raw)return null
 const file=resolve(raw)
 // Never accept a public/log URL or copy a raw trace into the report tree.
 if(!/^\/dev\/shm\/scada-(?:density-raw|fill-ab|raster)-[A-Za-z0-9]+\/netlog\.json$/.test(file))
  return {failureKind:'raw-path',assertionID:'RAW_NOT_IN_PRIVATE_MEMORY'}
 let n
 try{
  if(!existsSync(file))return {failureKind:'raw-access',assertionID:'RAW_MISSING'}
  const st=statSync(file)
  if(!st.isFile()||st.size<=0||st.size>MAX_RAW_BYTES)
   return {failureKind:'raw-access',assertionID:'RAW_SIZE_OR_TYPE'}
  n=JSON.parse(readFileSync(file,'utf8'))
 }catch(e){
  return e instanceof SyntaxError?{failureKind:'raw-format',assertionID:'RAW_JSON_INCOMPLETE_OR_INVALID'}:
   {failureKind:'raw-access',assertionID:'RAW_READ_FAILED'}
 }
 const result=sanitizeObject(n)
 if(result.metadata){
  try{
   writeSafe(root,'chromium-whitelisted-events.json',result.metadata)
  }catch{
   return {failureKind:'whitelist-storage',assertionID:'WHITELIST_WRITE_FAILED',report:result.report}
  }
 }
 return result
}
export function sourceChainCounts(data){
 const ws=new Set(data.headers.map(x=>x.source))
 const jobs=new Set(data.links.filter(x=>x.type==='HTTP_STREAM_REQUEST_BOUND_TO_JOB'&&ws.has(x.source)).map(x=>x.dependency))
 const sockets=new Set(data.links.filter(x=>x.type==='SOCKET_POOL_BOUND_TO_SOCKET'&&jobs.has(x.source)).map(x=>x.dependency))
 const firstIndex=data.headers[0]?.eventIndex
 const reads=data.socketBytes.filter(x=>sockets.has(x.source)&&x.eventIndex<firstIndex)
 return {wsSources:ws.size,httpJobs:jobs.size,tcpSocketCandidates:sockets.size,
  selectedSocketReadsBeforeFirstWebSocketHeader:sockets.size===1?reads.length:null,
  selectedSocketCumulativeBytesAtReadsBeforeFirstHeader:sockets.size===1?reads.reduce((a,b)=>a+b.bytes,0):null}
}
