import { SCENE_OBJECT_LIMIT } from '../../../shared/scene/model/sceneLimits'
import type { PipePoint } from '../../../shared/scene/model/orthogonalPipe'
import {SCENE_ANCHOR_SIDES,isSceneAnchorSide,projectSceneBoxAnchor,type SceneAnchor} from '../../../shared/scene/model/sceneEdge'
import {composeWorldMatrix} from '../../../shared/scene/model/sceneMatrix'
import {objectLayer,parentChain,withEditorSceneLookup} from './editorCapabilities'

const CELL = 32
const PORT_TYPES = new Set(['rect','ellipse','image'])
export type PipeAnchor=SceneAnchor
export interface PipePort extends PipePoint, PipeAnchor {}
export const isPortSide=isSceneAnchorSide
type Input = Record<string, unknown>
const record = (value: unknown): Input => value && typeof value === 'object' && !Array.isArray(value) ? value as Input : {}
const finite = (n: unknown): n is number => typeof n === 'number' && Number.isFinite(n) && Math.abs(n) <= 100000
const key = (x: number, y: number) => x + ':' + y

// Visibility affects snapping, not connectivity: hiding a device must not
// irreversibly detach its saved pipes.
function portFromMatrix(o:Input,matrix:unknown,side:PipeAnchor['side']):PipePoint|null {
 const geometry=record(o.geometry)
 if(typeof o.type!=='string'||!PORT_TYPES.has(o.type)||!Array.isArray(matrix)||!matrix.every(finite)||!finite(geometry.width)||!finite(geometry.height))return null
 const value=projectSceneBoxAnchor(matrix,geometry.width,geometry.height,side)
 return value&&finite(value.x)&&finite(value.y)?value:null
}

function portWorldMatrix(scene:unknown,o:Input,parents?:ReturnType<typeof parentChain>) {
 if(o.parentId==null||o.parentId==='')return o.transform
 if(typeof o.parentId!=='string')return null
 parents??=parentChain(scene,o)
 if(!parents.ok||parents.chain.some(parent=>parent.type!=='group'))return null
 return composeWorldMatrix(o.transform,parents.chain.map(parent=>parent.transform))
}

export function pipePortPoint(object: unknown, side: PipeAnchor['side']): PipePoint | null {
 const o=record(object)
 return o.parentId==null||o.parentId===''?portFromMatrix(o,o.transform,side):null
}

export function pipePortPointInScene(scene:unknown,object:unknown,side:PipeAnchor['side']):PipePoint|null {
 const o=record(object)
 return withEditorSceneLookup(scene,()=>portFromMatrix(o,portWorldMatrix(scene,o),side))
}

// A locked device is still safe to snap to; placement does not modify it.
export function buildPipePortIndex(scene: unknown) {
 const input = record(scene)
 const visibleLayers = new Set((Array.isArray(input.layers) ? input.layers : [])
  .map(record).filter(layer => layer.visible !== false).map(layer => layer.id))
 const buckets = new Map<string, PipePort[]>()
 const values = Array.isArray(input.objects) ? input.objects : []
 withEditorSceneLookup(scene,()=>{
  const count=Math.min(values.length,SCENE_OBJECT_LIMIT)
  for(let i=0;i<count;i++){
   const o=record(values[i])
   if (typeof o.id!=='string'||!o.id||o.id.length>256||o.visible===false||!visibleLayers.has(o.layerId)||
    typeof o.type!=='string'||!PORT_TYPES.has(o.type))continue
   const parents=o.parentId?parentChain(scene,o):undefined
   if(parents?.chain.some(parent=>parent.visible===false||!visibleLayers.has(objectLayer(scene,parent)?.id)))continue
   const matrix=portWorldMatrix(scene,o,parents)
   for (const side of SCENE_ANCHOR_SIDES) {
    const point=portFromMatrix(o,matrix,side)
    if(!point)continue
    const cell=key(Math.floor(point.x/CELL),Math.floor(point.y/CELL))
    const port={...point,objectId:o.id,side}
    const list=buckets.get(cell)
    if(list)list.push(port)
    else buckets.set(cell,[port])
   }
  }
 })
 return {
  nearest(point: PipePoint, clientScaleX: number, clientScaleY: number, maxPixels = 12): PipePort | null {
   if (!finite(point.x)||!finite(point.y)||!Number.isFinite(clientScaleX)||clientScaleX<=0||
      !Number.isFinite(clientScaleY)||clientScaleY<=0||!Number.isFinite(maxPixels)||maxPixels<=0) return null
   // Maximum cell budget prevents an extreme zoom or imprecise pointer from
   // iterating an unbounded rectangle in one pointer move.
   const rx=Math.min(256,maxPixels/clientScaleX), ry=Math.min(256,maxPixels/clientScaleY)
   let best: PipePort | null = null, nearest = maxPixels*maxPixels
   for(let cx=Math.floor((point.x-rx)/CELL);cx<=Math.floor((point.x+rx)/CELL);cx++)
    for(let cy=Math.floor((point.y-ry)/CELL);cy<=Math.floor((point.y+ry)/CELL);cy++)
     for(const port of buckets.get(key(cx,cy))??[]){
      const dx=point.x-port.x,dy=point.y-port.y
      if(Math.abs(dx)>rx||Math.abs(dy)>ry)continue
      const squared=(dx*clientScaleX)**2+(dy*clientScaleY)**2
      if(squared<=nearest){best=port;nearest=squared}
     }
   return best
  },
 }
}
export type PipePortIndex = ReturnType<typeof buildPipePortIndex>
