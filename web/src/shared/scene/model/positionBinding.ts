// Translates one leaf only, in canvas coordinates. Unknown/out-of-range
// samples never keep an old offset and no scene or device state is modified.
export const POSITION_OFFSET_LIMIT=4096
export interface PositionRange {min:number;max:number;dx:number;dy:number}
export function supportsPosition(type:string){return ['rect','ellipse','text','polyline','image'].includes(type)}
const bounded=(x:unknown,limit:number):x is number=>typeof x==='number'&&Number.isFinite(x)&&Math.abs(x)<=limit
const object=(x:unknown):x is Record<string,unknown>=>!!x&&typeof x==='object'&&!Array.isArray(x)

export function parsePositionRanges(value:unknown):PositionRange[]|null{
 if(!object(value)||Object.keys(value).length!==1||!Array.isArray(value.ranges)||value.ranges.length<1||value.ranges.length>64)return null
 const ranges:PositionRange[]=[]
 for(const r of value.ranges){
  if(!object(r)||Object.keys(r).length!==4||!bounded(r.min,1e12)||!bounded(r.max,1e12)||r.min>=r.max||
     !bounded(r.dx,POSITION_OFFSET_LIMIT)||!bounded(r.dy,POSITION_OFFSET_LIMIT))return null
  ranges.push({min:r.min,max:r.max,dx:r.dx,dy:r.dy})
 }
 ranges.sort((a,b)=>a.min-b.min)
 return ranges.some((r,i)=>i>0&&r.min<ranges[i-1].max)?null:ranges
}
