// Share platform observers across the independent clocks of one surface.
export function createSceneMotionPolicy(){
 let visibility:Document|undefined
 let media:MediaQueryList|undefined
 const listeners=new Set<()=>void>()
 function announce(){for(const listener of [...listeners])if(listeners.has(listener))listener()}
 function attach(){
  visibility=typeof document==='undefined'?undefined:document
  media=typeof window==='undefined'?undefined:window.matchMedia?.('(prefers-reduced-motion: reduce)')
  visibility?.addEventListener?.('visibilitychange',announce)
  media?.addEventListener?.('change',announce)
 }
 function detach(){
  visibility?.removeEventListener?.('visibilitychange',announce)
  media?.removeEventListener?.('change',announce)
  visibility=undefined
  media=undefined
 }
 return {
  subscribe(listener:()=>void){
   if(!listeners.size)attach()
   const entry=()=>listener()
   listeners.add(entry)
   return ()=>{if(listeners.delete(entry)&&!listeners.size)detach()}
  },
  get hidden(){return visibility?.hidden===true},
  get reduced(){return media?.matches===true},
 }
}
