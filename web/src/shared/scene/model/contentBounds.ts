import type { IncludedEntry } from './compileScene'

const finite=(value:unknown):value is number=>typeof value==='number' && Number.isFinite(value)

export interface ContentBounds { x:number; y:number; width:number; height:number }

// Use the compiled world transforms, before live visibility/position overrides.
// Changing a sample must never move the viewport or invalidate the patch baseline.
export function contentBounds(entries:readonly IncludedEntry[]):ContentBounds | null {
  let left=Infinity,top=Infinity,right=-Infinity,bottom=-Infinity
  for(const entry of entries){
    if(entry.chainInfo.some(({o})=>o.visible===false||(o.style as {opacity?:unknown}|null)?.opacity===0))continue
    const {geometryBase:g,styleBase:style,matrix:[a,b,c,d,e,f]}=entry
    const stroke=style.stroke&&style.stroke!=='none'&&finite(style.strokeWidth)
      ? Math.max(0,style.strokeWidth)/2 : 0
    const px=stroke*Math.hypot(a,c),py=stroke*Math.hypot(b,d)
    // Position ranges are world-space offsets. Reserve their extrema once
    // so a value change never clips the object or changes the fit scale.
    let minX=0,minY=0,maxX=0,maxY=0
    const plan=entry.dynamic?.position
    if(plan?.kind==='position'){
      for(const {dx,dy} of plan.ranges){
        minX=Math.min(minX,dx)
        minY=Math.min(minY,dy)
        maxX=Math.max(maxX,dx)
        maxY=Math.max(maxY,dy)
      }
    }
    const include=(x:number,y:number,rx=0,ry=0)=>{
      if(!Number.isFinite(x+y+rx+ry))return
      left=Math.min(left,x-rx-px+minX)
      right=Math.max(right,x+rx+px+maxX)
      top=Math.min(top,y-ry-py+minY)
      bottom=Math.max(bottom,y+ry+py+maxY)
    }
    const points=entry.type==='polyline'&&Array.isArray(g.points)?g.points:null
    const w=finite(g.width)?Math.max(0,g.width)/2:0
    const h=finite(g.height)?Math.max(0,g.height)/2:0
    if(entry.dynamic?.spin||entry.dynamic?.rotation){
      const cx=entry.pivot[0]*2*w,cy=entry.pivot[1]*2*h
      let radius=0
      if(points?.length){
        for(const p of points)radius=Math.max(radius,Math.hypot(p.x-cx,p.y-cy))
      }else if(entry.type==='ellipse'&&cx===w&&cy===h){
        radius=Math.max(w,h)
      }else{
        radius=Math.hypot(w+Math.abs(w-cx),h+Math.abs(h-cy))
      }
      include(e+a*cx+c*cy,f+b*cx+d*cy,radius*Math.hypot(a,c),radius*Math.hypot(b,d))
      continue
    }
    if(points?.length){
      for(const p of points){
        if(Number.isFinite(p?.x)&&Number.isFinite(p?.y))include(e+a*p.x+c*p.y,f+b*p.x+d*p.y)
      }
      continue
    }
    const extent=entry.type==='ellipse'?Math.hypot:(x:number,y:number)=>Math.abs(x)+Math.abs(y)
    include(e+a*w+c*h,f+b*w+d*h,extent(a*w,c*h),extent(b*w,d*h))
  }
  if(!Number.isFinite(left+top+right+bottom))return null
  const width=Math.max(1,right-left),height=Math.max(1,bottom-top)
  return {x:(left+right-width)/2,y:(top+bottom-height)/2,width,height}
}
