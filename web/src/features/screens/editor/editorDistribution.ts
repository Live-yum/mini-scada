// Equal *edge* spacing in the selected objects' displayed AABB, not spread
// against the whole canvas. The first/last objects remain in place.
export type DistributionAxis = 'x' | 'y'
export interface DistributionBox { id:string; x:number; y:number; width:number; height:number; rotation:number }
export interface DistributionMove { id:string; dx:number; dy:number }

export function equalSpacing(boxes: readonly DistributionBox[], axis: DistributionAxis): DistributionMove[] | null {
  if (boxes.length < 3 || (axis!=='x' && axis!=='y')) return null
  const ids = new Set<string>()
  const spans: { id:string; start:number; end:number; width:number; center:number }[]=[]
  for(const b of boxes){
    if(!b.id||ids.has(b.id)||![b.x,b.y,b.width,b.height,b.rotation].every(Number.isFinite)||b.width<=0||b.height<=0)return null
    ids.add(b.id)
    const r=b.rotation*Math.PI/180, c=Math.abs(Math.cos(r)), s=Math.abs(Math.sin(r))
    const width=axis==='x'?c*b.width+s*b.height:s*b.width+c*b.height
    const center=axis==='x'?b.x+b.width/2:b.y+b.height/2
    if(![width,center,center-width/2,center+width/2].every(Number.isFinite)||width<=0)return null
    spans.push({id:b.id,width,center,start:center-width/2,end:center+width/2})
  }
  spans.sort((a,b)=>a.center-b.center||(a.id<b.id?-1:1))
  const first=spans[0],last=spans[spans.length-1]
  const gap=(last.end-first.start-spans.reduce((sum,item)=>sum+item.width,0))/(spans.length-1)
  if(!Number.isFinite(gap)||gap< -1e-7)return null
  const moves: DistributionMove[]=[]
  let next=first.end+Math.max(0,gap)
  for(const item of spans.slice(1,-1)){
    const amount=next-item.start
    if(Math.abs(amount)>1e-7)moves.push({id:item.id,dx:axis==='x'?amount:0,dy:axis==='y'?amount:0})
    next+=item.width+Math.max(0,gap)
  }
  return moves
}
