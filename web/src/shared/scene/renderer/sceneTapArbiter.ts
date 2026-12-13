// One surface may have many nodes but only pending double-click decisions need
// timers. Single-only nodes are synchronous and never enter this map.
export const SCENE_DOUBLE_TAP_MS = 350

export function createSceneTapArbiter<Key>(allowed=()=>true) {
 const pending = new Map<Key,{time:number;timer:ReturnType<typeof setTimeout>;single:()=>void}>()
 function cancel(key:Key){
  const first=pending.get(key)
  if(!first)return
  clearTimeout(first.timer)
  pending.delete(key)
 }
 function clear(){ for(const key of pending.keys()) cancel(key) }
 function tap(key:Key,single:()=>void,double:()=>void,now=Date.now()){
  if(!allowed())return
  const first=pending.get(key)
  if(first){
   cancel(key)
   if(now-first.time<=SCENE_DOUBLE_TAP_MS && now>=first.time){double();return}
   // A throttled event loop can run the next tap before an expired timeout.
   // Deliver the expired single, then open a fresh decision window.
   first.single()
  }
  const timer=setTimeout(()=>{
   if(pending.get(key)?.timer!==timer)return
   pending.delete(key)
   if(allowed())single()
  },SCENE_DOUBLE_TAP_MS)
  // Tests/benchmark callers in Node must not be held alive by an idle click.
  if(typeof timer==='object'&&'unref' in timer) (timer as {unref:()=>void}).unref()
  pending.set(key,{time:now,timer,single})
 }
 return {tap,cancel,clear,allowed,has:(key:Key)=>pending.has(key)}
}
