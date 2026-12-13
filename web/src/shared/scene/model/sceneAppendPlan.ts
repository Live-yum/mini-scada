import {SCENE_OBJECT_LIMIT} from './sceneLimits'

type RecordValue=Record<string,unknown>
const record=(value:unknown):value is RecordValue=>!!value&&typeof value==='object'&&!Array.isArray(value)
export type NativeAppend = {source:RecordValue,objects:RecordValue[],objectIds:string[]}

// Context and next z only. No serializing or replacing a live drawing here.
export function planNativeAppendContext(scene:unknown,ids:string[],requestedLayer=''){
  if(!record(scene)||!Array.isArray(scene.objects)||!Array.isArray(scene.layers)||!ids.length||
     scene.objects.length+ids.length>SCENE_OBJECT_LIMIT)return null
  const wanted=new Set(ids)
  if(wanted.size!==ids.length||ids.some(id=>typeof id!=='string'||!id))return null
  const layer=scene.layers.find(l=>record(l)&&typeof l.id==='string'&&l.id&&l.visible!==false&&l.locked!==true&&(!requestedLayer||l.id===requestedLayer))
  if(!layer)return null
  let z=0
  for(const object of scene.objects){
    if(!record(object))continue
    if(typeof object.id==='string'&&wanted.has(object.id))return null
    if(object.layerId===layer.id&&typeof object.z==='number'&&Number.isFinite(object.z))z=Math.max(z,object.z)
  }
  return {source:scene,layerId:String(layer.id),z}
}

export function projectNativeAppend(plan:NativeAppend){
  return {scene:{...plan.source,objects:[...(plan.source.objects as unknown[]),...plan.objects]},objectIds:plan.objectIds}
}
