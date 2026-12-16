import {SCENE_OBJECT_LIMIT} from '../model/sceneLimits'
import type {SceneModel,SceneShape} from '../model/sceneModel'
import {adjacentRuntimePatch,type RuntimeObjectPatch} from '../model/runtimePatch'

type FullReason='initial'|'discontinuous'|'too-many-objects'

export type RuntimeDrawPlan =
 | {readonly kind:'patch';readonly patch:RuntimeObjectPatch}
 | {readonly kind:'full';readonly reason:FullReason}

const DEFAULT_LIMIT=SCENE_OBJECT_LIMIT
const EMPTY_PATCH:RuntimeObjectPatch={objectIds:Object.freeze([]),shapeById:new Map()}

// Accumulates only a bounded set of current object states and one pending
// endpoint, never a list of models. The caller resets on scene/asset scope
// changes, or if the canvas is destroyed while drawing.
export function createRuntimePatchQueue(limit=DEFAULT_LIMIT) {
 let base:SceneModel|undefined
 let pending:SceneModel|undefined
 let fallback:FullReason|null=null
 let first:RuntimeObjectPatch|null=null
 let changed: Map<string,SceneShape>|null=null
 function reset(rendered?:SceneModel){
  base=rendered;pending=rendered;fallback=null;first=null;changed=null
 }
 function fail(reason:FullReason){
  fallback=reason;first=null;changed=null
 }
 function offer(model:SceneModel){
  if(model===pending)return
  const previous=pending
  pending=model
  if(fallback!==null)return
  const patch=adjacentRuntimePatch(model,previous)
  if(!patch){fail(base===undefined?'initial':'discontinuous');return}
  if(patch.objectIds.length===0)return
  if(patch.objectIds.length>limit){fail('too-many-objects');return}
  for(const id of patch.objectIds){
   const shape=patch.shapeById.get(id)
   if(!shape||shape.id!==id){fail('discontinuous');return}
  }
  // Keep the common single-delta path zero-copy. Allocate an accumulator only
  // after the second nonempty delta; its last value per object wins.
  if(first===null&&changed===null){first=patch;return}
  if(changed===null){
   changed=new Map(first!.shapeById)
   first=null
  }
  for(const id of patch.objectIds){
   changed.set(id,patch.shapeById.get(id)!)
   if(changed.size>limit){fail('too-many-objects');return}
  }
 }
 // Retain the validated queue until render commits. Calling this without
 // watching every pending model still reconciles fully when ancestry is missing.
 function plan(current:SceneModel,rendered:SceneModel|undefined):RuntimeDrawPlan {
  if(base!==rendered)reset(rendered)
  offer(current)
  if(rendered===undefined)return {kind:'full',reason:'initial'}
  if(fallback!==null)return {kind:'full',reason:fallback}
  return {kind:'patch',patch:changed===null?(first??EMPTY_PATCH):{objectIds:[...changed.keys()],shapeById:changed}}
 }
 return {reset,offer,plan}
}
