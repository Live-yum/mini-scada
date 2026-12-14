import {wheelZoom} from '../model/sceneViewport'

// One animation per viewport. Retarget from the visible zoom while accumulating
// wheel travel against the previous destination, even between adjacent frames.
export function createWheelZoom(apply:(value:number,x:number,y:number,newAnchor:boolean)=>void) {
  let newAnchor=true
  let frame=0, last=0, end=0, from=1, target=1, x=0, y=0
  function cancel(){
    if(frame)cancelAnimationFrame(frame)
    frame=0
  }
  function tick(now:number){
    // Advance even when new wheel events arrive on every display frame.
    const t=now>=end?1:Math.max(0,(now-last)/(end-last))
    last=now
    frame=t<1?requestAnimationFrame(tick):0
    from=t===1?target:from+(target-from)*t*(2-t)
    if(t>0){apply(from,x,y,newAnchor);newAnchor=false}
  }
  function push(event:WheelEvent,current:number,min?:number,max?:number){
    target=wheelZoom(frame?target:current,event.deltaY,event.deltaMode,min,max)
    from=current
    if(!frame||x!==event.clientX||y!==event.clientY)newAnchor=true
    x=event.clientX
    y=event.clientY
    const now=performance.now()
    if(!frame)last=now
    end=now+85
    if(target===from || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches){
      cancel()
      apply(target,x,y,true)
    }else if(!frame)frame=requestAnimationFrame(tick)
  }
  return {push,cancel}
}
