type RowWithId={id?:unknown}
type NodeEntry<Row,Kind extends string>={object:Row;kind:Kind}

export function createEditorCanvasRegistry<Row,Kind extends string,Entry extends NodeEntry<Row,Kind>>(){
 return {positions:new Map<string,Entry>(),signatures:new Map<string,string>(),order:[] as string[]}
}

type Adapter<Row,Kind extends string,Entry,Spec>={
 sorted:()=>Row[]
 select:(ids:ReadonlySet<string>)=>Row[]
 signature:(row:Row)=>string
 describe:(row:Row)=>Spec|null
 create:(id:string,row:Row,spec:Spec)=>Entry
 bind?:(id:string,entry:Entry)=>void
 update:(entry:Entry,row:Row,spec:Spec,created:boolean)=>void
 remove:(entry:Entry)=>void
 reorder:(retained:string[],ordered:string[])=>void
}

// Sparse writes avoid scanning the entire scene or reordering unrelated nodes.
export function reconcileEditorCanvas<Row extends RowWithId,Kind extends string,Entry extends NodeEntry<Row,Kind>,Spec extends {kind:Kind}>(
 registry:ReturnType<typeof createEditorCanvasRegistry<Row,Kind,Entry>>,adapter:Adapter<Row,Kind,Entry,Spec>,dirtyIds?:readonly string[],
){
 const removed=new Set<string>()
 const drop=(id:string)=>{
  const old=registry.positions.get(id)
  if(!old)return
  adapter.remove(old)
  registry.positions.delete(id)
  registry.signatures.delete(id)
  removed.add(id)
 }
 const dirty=dirtyIds&&new Set(dirtyIds),desired:string[]=[]
 let added=false
 for(const row of dirty?adapter.select(dirty):adapter.sorted()){
  const id=String(row.id)
  dirty?.delete(id)
  let item=registry.positions.get(id)
  const signature=adapter.signature(row)
  if(item&&registry.signatures.get(id)===signature){item.object=row;desired.push(id);continue}
  const spec=adapter.describe(row)
  if(!spec){drop(id);continue}
  desired.push(id)
  if(item&&item.kind!==spec.kind){drop(id);item=undefined}
  const created=!item
  if(!item){
   item=adapter.create(id,row,spec)
   registry.positions.set(id,item)
   adapter.bind?.(id,item)
   added=true
  }
  adapter.update(item,row,spec,created)
  registry.signatures.set(id,signature)
 }
 if(dirty)for(const id of dirty)drop(id)
 else {
  const active=new Set(desired)
  for(const id of registry.positions.keys())if(!active.has(id))drop(id)
 }
 if(!dirtyIds||added||removed.size){
  const retained=registry.order.filter(id=>!removed.has(id))
  const next=dirtyIds?(added?adapter.sorted().map(row=>String(row.id)).filter(id=>registry.positions.has(id)):retained):desired
  adapter.reorder(retained,next)
  registry.order=next
 }
}
