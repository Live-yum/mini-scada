// Compile a conservative vector batch for large immutable runtime scenes.
// Only passive opaque primitive rectangles move into the background group.
// Each accepted rectangle is disjoint from previously processed content, so
// moving it behind native nodes cannot change an authored stacking decision.
// Unknown or animated geometry is an ordering barrier, never approximated.
import type {IncludedEntry,SceneModel,SceneShape} from '../model/compileScene'
import {fixedRuntimeEntries} from '../model/sceneModel'
type Box={x:number;y:number;r:number;b:number}
type Tile={fill:string;commands:number[];ids:string[]}
export type RuntimeVectorBatch={ids:ReadonlySet<string>;tiles:readonly Tile[]}
const plans=new WeakMap<readonly IncludedEntry[],RuntimeVectorBatch|null>()
const MIN_SCENE=12_000,MIN_BATCH=2048,TILE=128,CELL=32,MIN_TILE=12
const PAINT_PAD=.25
const boxFields=(shape:SceneShape):Box|null=>{
 const [a,b,c,d,x,y]=shape.matrix
 const {width,height}=shape.geometry
 if(a!==1||b!==0||c!==0||d!==1||typeof width!=='number'||typeof height!=='number'||
   !Number.isFinite(x+y+width+height)||width<=0||height<=0)return null
 return {x,y,r:x+width,b:y+height}
}
const overlaps=(a:Box,b:Box)=>a.x<b.r&&b.x<a.r&&a.y<b.b&&b.y<a.b
function forbiddenStyle(s:SceneShape){
 const p=s.style
 return (p.stroke!=null&&p.stroke!=='none')||!!p.strokeWidth||!!p.cornerRadius||!!p.shadow||
   !!p.blur||!!p.blendMode||!!p.filter
}
// Native open polylines can be ordering blockers without ending the whole
// scan. They are never batched. Match the retained Line's default centered
// stroke/miter limit, with a deliberately wider margin than its paint.
function fixedPolylineBox(s:SceneShape,e:IncludedEntry):Box|null{
 const style=s.style,points=s.geometry.points
 const [a,b,c,d,x,y]=s.matrix
 if(e.dynamic||e.layout||s.issue||s.rotation!==0||s.spin||s.flow||s.geometry.closed===true||
   a!==1||b!==0||c!==0||d!==1||style.pipeBand===true||style.fillOpenPath===true||
   style.startArrow&&style.startArrow!=='none'||style.endArrow&&style.endArrow!=='none'||
   style.cornerRadius||style.shadow||style.blur||style.blendMode||style.filter||
   typeof style.stroke!=='string'||!/^#[a-f0-9]{6}$/i.test(style.stroke)||
   typeof style.strokeWidth!=='number'||!Number.isFinite(style.strokeWidth)||style.strokeWidth<=0||style.strokeWidth>128||
   !Array.isArray(points)||points.length<2||points.length>4096)return null
 let left=Infinity,top=Infinity,right=-Infinity,bottom=-Infinity
 for(const p of points){
  if(!p||typeof p.x!=='number'||typeof p.y!=='number'||!Number.isFinite(p.x+p.y)||Math.abs(p.x)>1e7||Math.abs(p.y)>1e7)return null
  left=Math.min(left,p.x);top=Math.min(top,p.y);right=Math.max(right,p.x);bottom=Math.max(bottom,p.y)
 }
 const pad=style.strokeWidth*10+PAINT_PAD
 return {x:x+left-pad,y:y+top-pad,r:x+right+pad,b:y+bottom+pad}
}
function fixedBox(s:SceneShape,e:IncludedEntry):Box|null{
 if(s.type==='polyline')return fixedPolylineBox(s,e)
 if((s.type!=='rect'&&s.type!=='ellipse')||e.layout||e.dynamic?.position||e.dynamic?.rotation||
   e.dynamic?.spin||e.dynamic?.stroke||e.dynamic?.level||forbiddenStyle(s))return null
 const box=boxFields(s)
 return box&&{x:box.x-PAINT_PAD,y:box.y-PAINT_PAD,r:box.r+PAINT_PAD,b:box.b+PAINT_PAD}
}
function passive(s:SceneShape,e:IncludedEntry){
 return s.type==='rect'&&s.visible&&s.style.opacity===1&&
   typeof s.style.fill==='string'&&/^#[a-f0-9]{6}$/i.test(s.style.fill)&&
   !e.dynamic&&!e.layout&&!s.issue&&!s.pointId&&!s.navigateTarget&&!s.backAction&&
   !s.historyAction&&!s.popupAction&&!s.dblAction&&s.level===null&&!s.blink&&!s.spin&&!s.flow&&
   !s.geometry.cornerRadius
}
function compile(model:SceneModel,entries:readonly IncludedEntry[]):RuntimeVectorBatch|null{
 const tiles=new Map<string,Tile>(),grid=new Map<string,Box[]>(),large:Box[]=[]
 let accepted=0
 for(let i=0;i<model.shapes.length;i++){
  const s=model.shapes[i],e=entries[i]
  if(!e)break
  // Visibility is immutable only without a visibility plan. A hidden live
  // shape may still overlap later passive rectangles after a sample update.
  if(!s.visible&&!e.dynamic?.visibility)continue
  const blocker=fixedBox(s,e)
  if(!blocker)break
  const x0=Math.floor(blocker.x/CELL),y0=Math.floor(blocker.y/CELL)
  const x1=Math.floor(blocker.r/CELL),y1=Math.floor(blocker.b/CELL)
  const size=(x1-x0+1)*(y1-y0+1)
  let free=size<=16&&passive(s,e)&&!large.some(x=>overlaps(x,blocker))
  if(size>64){
   large.push(blocker)
   if(large.length>48)break
   continue
  }
  for(let y=y0;y<=y1;y++)for(let x=x0;x<=x1;x++){
   const key=x+':'+y
   const cell=grid.get(key)
   if(!cell){grid.set(key,[blocker]);continue}
   if(free&&cell.some(x=>overlaps(x,blocker)))free=false
   // Do not turn a stack of coincident objects into a quadratic query.
   if(cell.length<64)cell.push(blocker)
   else if(cell.length===64)cell.push({x:x*CELL-1,y:y*CELL-1,r:(x+1)*CELL+1,b:(y+1)*CELL+1})
  }
  if(!free)continue
  const [, , , , x,y]=s.matrix
  const {width,height}=s.geometry as {width:number;height:number}
  if(![x,y,width,height].every(Number.isInteger))continue
  const color=s.style.fill as string
  const key=Math.floor(x/TILE)+':'+Math.floor(y/TILE)+':'+color
  let tile=tiles.get(key)
  if(!tile){if(tiles.size>=2048)continue;tiles.set(key,tile={fill:color,commands:[],ids:[]})}
  // Leafer PathData command 21 is the native rectangular subpath.
  tile.commands.push(21,x,y,width,height);tile.ids.push(s.id);accepted++
 }
 if(accepted<MIN_BATCH)return null
 const held=[...tiles.values()].filter(x=>x.ids.length>=MIN_TILE)
 const ids=new Set(held.flatMap(x=>x.ids))
 if(ids.size<MIN_BATCH||ids.size*4<model.shapes.length)return null
 return {ids,tiles:held}
}
export function runtimeVectorBatch(model:SceneModel):RuntimeVectorBatch|null{
 if(model.shapes.length<MIN_SCENE||model.truncated)return null
 const entries=fixedRuntimeEntries(model)
 if(!entries)return null
 if(!plans.has(entries))plans.set(entries,compile(model,entries))
 return plans.get(entries)??null
}
