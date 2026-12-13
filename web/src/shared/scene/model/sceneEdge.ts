import {projectScenePoint,validMatrix,type ScenePoint} from './sceneMatrix'
import type {PipeWaypoint} from './orthogonalPipe'

export const SCENE_ANCHOR_SIDES=['top','right','bottom','left'] as const
export type SceneAnchorSide=typeof SCENE_ANCHOR_SIDES[number]
export interface SceneAnchor { objectId:string;side:SceneAnchorSide }

// Persisted V1 pipe metadata has optional object anchors and free waypoints.
// Keep endpoint identity separate from its resolved world position.
export interface SceneEdge {
 version:1
 routing?:'direct'
 waypoints:PipeWaypoint[]
 start?:SceneAnchor
 end?:SceneAnchor
}

export const isSceneAnchorSide=(side:unknown):side is SceneAnchorSide=>SCENE_ANCHOR_SIDES.some(value=>value===side)

export function readSceneAnchor(value:unknown):SceneAnchor|undefined {
 if(!value||typeof value!=='object'||Array.isArray(value))return
 const {objectId,side}=value as Record<string,unknown>
 if(typeof objectId==='string'&&objectId.length>0&&objectId.length<=256&&isSceneAnchorSide(side))return {objectId,side}
}

// Resolve a box-side anchor using the same affine world projection as the
// canvas and editor. Visibility/locking policies belong to the caller.
export function projectSceneBoxAnchor(matrix:unknown,width:number,height:number,side:SceneAnchorSide):ScenePoint|null {
 if(!isSceneAnchorSide(side)||!validMatrix(matrix)||!Number.isFinite(width)||width<=0||!Number.isFinite(height)||height<=0)return null
 const [a,b,c,d]=matrix
 if(Math.abs(a*d-c*b)<1e-9)return null
 const x=side==='left'?0:side==='right'?width:width/2
 const y=side==='top'?0:side==='bottom'?height:height/2
 const point=projectScenePoint(matrix,x,y)
 return Number.isFinite(point.x)&&Number.isFinite(point.y)?point:null
}
