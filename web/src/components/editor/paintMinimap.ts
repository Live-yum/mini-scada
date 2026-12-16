import type {Canvas} from 'leafer-ui'
import type {SceneMatrix6} from '../../shared/scene/model/sceneMatrix'

export interface MiniShape {
 kind:'rect'|'ellipse'|'text'|'polyline'|'polygon'|'image'
 width:number
 height:number
 matrix:SceneMatrix6
 fill?:string
 stroke?:string
 strokeWidth:number
 text?:string
 fontSize?:number
 points?:number[]
}

// The miniatures only need a single passive surface. Drawing into a Leafer
// Canvas avoids a DOM (or a hit-testable display tree) for each object.
// Canvas paths store transformed coordinates; stroke at identity to retain
// the previous non-scaling strokes even under nested non-uniform transforms.
export function beginMinimapPaint(
 surface:Canvas,view:HTMLCanvasElement,
 box:{x:number;y:number;width:number;height:number},
 style:{line:string;strong:string;font:string},
){
 const ctx=surface.context
 const sx=view.width/box.width,sy=view.height/box.height
 const density=Number(surface.pixelRatio)||1
 ctx.setTransform(1,0,0,1,0,0)
 ctx.clearRect(0,0,view.width,view.height)
 function shape(shape:MiniShape){
  const {kind,width,height,matrix:[a,b,c,d,e,f]}=shape
  ctx.setTransform(sx*a,sy*b,sx*c,sy*d,sx*(e-box.x),sy*(f-box.y))
  if(kind==='text'){
   const fontSize=shape.fontSize??12
   ctx.fillStyle=shape.fill??'#2b3646'
   ctx.font=fontSize+'px '+style.font
   ctx.fillText(shape.text??'',0,fontSize)
   return
  }
  ctx.beginPath()
  if(kind==='ellipse')ctx.ellipse(width/2,height/2,width/2,height/2,0,0,Math.PI*2)
  else if(kind==='polygon'||kind==='polyline'){
   const points=shape.points
   if(!points||points.length<4)return
   ctx.moveTo(points[0],points[1])
   for(let i=2;i<points.length;i+=2)ctx.lineTo(points[i],points[i+1])
   if(kind==='polygon')ctx.closePath()
  }else ctx.rect(0,0,width,height)
  if(kind!=='polyline'){
   ctx.fillStyle=kind==='image'?style.line:shape.fill??'#000'
   ctx.fill()
  }
  const stroke=kind==='image'?style.strong:shape.stroke
  if(stroke){
   ctx.setTransform(1,0,0,1,0,0)
   ctx.lineWidth=density*(kind==='image'?1:shape.strokeWidth)
   ctx.strokeStyle=stroke
   ctx.stroke()
  }
 }
 return {shape,finish(){ctx.setTransform(1,0,0,1,0,0);surface.paint()}}
}

export function paintMinimap(
 surface:Canvas,view:HTMLCanvasElement,shapes:readonly MiniShape[],
 box:{x:number;y:number;width:number;height:number},
 style:{line:string;strong:string;font:string},
){
 const frame=beginMinimapPaint(surface,view,box,style)
 for(const item of shapes)frame.shape(item)
 frame.finish()
}
