// Placement operates on a small, detached append plan. No scene writes during hover or drag.
import {sampleCubicBezier} from '../../../shared/scene/model/sceneComponents'
type Item = Record<string, any>
export type Position = { x:number; y:number }
export type Placement = { key:string; items:Item[]; origin:Position; width:number; height:number }
const round = (v:number) => Math.round(v*1000)/1000

export function preparePlacement(key:string, items:Item[]):Placement {
  if(['rounded','triangle','hexagon','star','sector'].includes(key)){
    items=items.map(o=>({...o,geometry:scaleGeometry(o.geometry,30/o.geometry.width,30/o.geometry.height)}))
  }
  const points = items.flatMap(({transform:t,geometry:g}) => {
    const local:Position[] = g.points ?? [{x:0,y:0},{x:g.width,y:g.height}]
    return local.map(p => ({x:t[4]+p.x,y:t[5]+p.y}))
  })
  const x = Math.min(...points.map(p=>p.x)), y = Math.min(...points.map(p=>p.y))
  return {key,items,origin:{x,y},width:Math.max(1,Math.max(...points.map(p=>p.x))-x),
    height:Math.max(1,Math.max(...points.map(p=>p.y))-y)}
}

export function clickOrigin(plan:Placement,p:Position):Position {
  if(plan.key==='text')return {x:p.x,y:p.y-plan.height/2}
  if(!['rect','ellipse','node','rounded','triangle','hexagon','star','sector'].includes(plan.key))return p
  return {x:p.x-plan.width/2,y:p.y-plan.height/2}
}

export function placeItems(plan:Placement, start:Position, end?:Position, constrain=false):Item[] {
  const dx=end?end.x-start.x:plan.width, dy=end?end.y-start.y:plan.height
  if(plan.key==='curve'&&end){
    const x=Math.min(start.x,end.x),y=Math.min(start.y,end.y)
    const a={x:start.x-x,y:start.y-y},b={x:end.x-x,y:end.y-y}
    const bend=constrain?0:Math.hypot(dx,dy)/3
    const c1={x:round(a.x+dx/3),y:round(a.y+dy/3-bend)}
    const c2={x:round(a.x+dx*2/3),y:round(a.y+dy*2/3+bend)}
    const points=sampleCubicBezier(a,c1,c2,b,32)
    if(points)return [{...plan.items[0],transform:[1,0,0,1,x,y],
      geometry:{width:Math.max(1,Math.abs(dx)),height:Math.max(1,Math.abs(dy)),points,
        bezier:{start:a,control1:c1,control2:c2,end:b,segments:32}}}]
  }
  if (plan.key==='polyline' && end) {
    const item=plan.items[0]
    const x=constrain&&Math.abs(dx)<Math.abs(dy)?0:round(dx)
    const y=constrain&&Math.abs(dx)>=Math.abs(dy)?0:round(dy)
    return [{...item,transform:[1,0,0,1,Math.min(start.x,start.x+x),Math.min(start.y,start.y+y)],
      geometry:{width:Math.max(1,Math.abs(x)),height:Math.max(1,Math.abs(y)),points:[
        {x:Math.max(0,-x),y:Math.max(0,-y)},{x:Math.max(0,x),y:Math.max(0,y)}]}}]
  }
  const sx=Math.max(1,Math.abs(dx))/plan.width, sy=Math.max(1,Math.abs(dy))/plan.height
  const kx=constrain?Math.max(sx,sy):sx, ky=constrain?kx:sy
  const left=start.x-(dx<0?plan.width*kx:0), top=start.y-(dy<0?plan.height*ky:0)
  return plan.items.map(item=>{
    const t=[...item.transform]
    t[4]=round(left+(t[4]-plan.origin.x)*kx)
    t[5]=round(top+(t[5]-plan.origin.y)*ky)
    return {...item,transform:t,geometry:scaleGeometry(item.geometry,kx,ky)}
  })
}

export function scaleGeometry(g:Item,sx:number,sy:number):Item {
  const scale=({x,y}:Position)=>({x:round(x*sx),y:round(y*sy)})
  const result:Item={...g,width:Math.max(1,round(g.width*sx)),height:Math.max(1,round(g.height*sy))}
  if (g.points) result.points=g.points.map(scale)
  if (g.bezier) {
    result.bezier={...g.bezier}
    for (const k of ['start','control1','control2','end']) result.bezier[k]=scale(g.bezier[k])
  }
  return result
}
