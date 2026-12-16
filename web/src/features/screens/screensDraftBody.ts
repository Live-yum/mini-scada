// Large plain editor snapshots are already immutable. Serialize the captured
// object list in slices so Vue can paint the saving state, and pass a UTF-8
// Blob to fetch instead of synchronously converting a huge DOMString there.
import { SCENE_OBJECT_LIMIT } from '../../shared/scene/model/sceneLimits'

const DRAFT_SLICE=256
const LARGE_DRAFT_OBJECTS=10_000
const DRAFT_SLICE_BUDGET_MS=6

function yieldDraftEncoding():Promise<void>{
 const scheduler=(globalThis as typeof globalThis&{scheduler?:{yield?:()=>Promise<void>}}).scheduler
 if(typeof scheduler?.yield==='function')return scheduler.yield()
 return new Promise(resolve=>setTimeout(resolve,0))
}

export function shouldEncodeDraftInSlices(scene:object):boolean{
 const objects=(scene as Record<string,unknown>).objects
 return Array.isArray(objects)&&objects.length>=LARGE_DRAFT_OBJECTS&&objects.length<=SCENE_OBJECT_LIMIT
}

// The caller still submits the same expectedVersion to the same authenticated
// endpoint. JSON is split only at object boundaries: keys, Unicode, nulls and
// floating point values have normal JSON.stringify semantics.
export async function encodeDraftInSlices(expectedVersion:number,scene:object):Promise<Blob>{
 const {objects,...root}=scene as Record<string,unknown>
 if(!Array.isArray(objects))throw Error('画面图元列表无效')
 await yieldDraftEncoding()
 const encoder=new TextEncoder()
 const metadata=JSON.stringify(root)
 const fields=metadata.length>2?metadata.slice(1,-1)+',':''
 const parts:BlobPart[]=[encoder.encode('{"expectedVersion":'+JSON.stringify(expectedVersion)+',"scene":{'+fields+'"objects":[')]
 let since=performance.now()
 for(let i=0;i<objects.length;i+=DRAFT_SLICE){
  const json=JSON.stringify(objects.slice(i,i+DRAFT_SLICE))
  parts.push(encoder.encode((i?',':'')+json.slice(1,-1)))
  if(performance.now()-since>=DRAFT_SLICE_BUDGET_MS){
   await yieldDraftEncoding()
   since=performance.now()
  }
 }
 parts.push(encoder.encode(']}}'))
 return new Blob(parts,{type:'application/json'})
}
