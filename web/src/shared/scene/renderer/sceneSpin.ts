import {createSceneMotionPolicy} from './sceneMotionPolicy'
import type { MatrixObject, SpinShape } from './sceneCanvas'

const DEGREES_PER_SECOND = 75
const FRAME_MS = 50

export function spinMatrix(base:MatrixObject,cx:number,cy:number,degrees:number):MatrixObject {
 if(degrees===0)return base
 const theta=degrees*Math.PI/180,c=Math.cos(theta),s=Math.sin(theta)
 const x=cx-c*cx+s*cy,y=cy-s*cx-c*cy
 return {a:base.a*c+base.c*s,b:base.b*c+base.d*s,c:base.c*c-base.a*s,d:base.d*c-base.b*s,
  e:base.e+base.a*x+base.c*y,f:base.f+base.b*x+base.d*y}
}

// One capped clock for all spinning shapes on a surface. Rotate retained
// Leafer nodes in place, leaving the scene model and event bindings untouched.
export function createSceneSpin(now=()=>performance.now(),motion=createSceneMotionPolicy()) {
 let nodes=new Map<string,SpinShape>()
 let clock:ReturnType<typeof setInterval>|undefined
 let releasePolicy:(()=>void)|undefined
 let last=0

 function paint(item:SpinShape){
  item.shape.setTransform(spinMatrix(item.base,item.cx,item.cy,motion.reduced?0:item.angle))
 }
 function pause(){
  if(clock!==undefined)clearInterval(clock)
  clock=undefined
 }
 function tick(){
  if(motion.hidden||motion.reduced)return
  const current=now(), elapsed=Math.min(150,Math.max(0,current-last))
  last=current
  if(!elapsed)return
  for(const item of nodes.values()){
   item.angle=(item.angle+elapsed*DEGREES_PER_SECOND/1000)%360
   paint(item)
  }
 }
 function policy(){
  if(!nodes.size||motion.hidden||motion.reduced)pause()
  else if(clock===undefined){last=now();clock=setInterval(tick,FRAME_MS)}
  if(!motion.hidden)for(const item of nodes.values())paint(item)
 }
 function observe(){releasePolicy??=motion.subscribe(policy)}
 function stop(){
  pause()
  releasePolicy?.()
  releasePolicy=undefined
  nodes=new Map()
 }
 function sync(map:Map<string,SpinShape>,changedIds:readonly string[]|null){
  nodes=map
  if(!nodes.size){if(releasePolicy)stop();return}
  const first=!releasePolicy
  observe()
  if(first)policy()
  else if(!motion.hidden){
   if(changedIds===null){for(const item of nodes.values())paint(item)}
   else for(const id of changedIds){const item=nodes.get(id);if(item)paint(item)}
  }
 }
 return {sync,stop}
}
