import {resizePanelLayout,type PanelLayout,type PanelResizeState,type ResizeKind} from './editorLayout'

export function createPanelResizeInteraction(target:EventTarget|undefined,read:()=>PanelLayout,write:(next:PanelLayout)=>void,persist:()=>void){
 let active:{pointerId:number;state:PanelResizeState}|undefined
 const move=(event:Event)=>{
  const pointer=event as PointerEvent
  if(active&&pointer.pointerId===active.pointerId)write(resizePanelLayout(read(),active.state,pointer.clientX,pointer.clientY))
 }
 const end=(event:Event)=>{if((event as PointerEvent).pointerId===active?.pointerId)stop(true)}
 function stop(save=false){
  if(!active)return
  active=undefined
  target?.removeEventListener('pointermove',move)
  target?.removeEventListener('pointerup',end)
  target?.removeEventListener('pointercancel',end)
  if(save)persist()
 }
 function start(kind:ResizeKind,event:PointerEvent){
  if(!target||event.button!==0)return
  stop(true)
  event.preventDefault()
  const layout=read()
  active={pointerId:event.pointerId,state:{kind,startX:event.clientX,startY:event.clientY,startLeft:layout.left,startRight:layout.right,startBottom:layout.bottom}}
  target.addEventListener('pointermove',move)
  target.addEventListener('pointerup',end)
  target.addEventListener('pointercancel',end)
 }
 return {start,stop}
}
