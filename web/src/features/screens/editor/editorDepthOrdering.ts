type LayerObject = {id?: unknown; layerId?: unknown; z?: unknown}
type Entry = {index: number; z: number}

const zOf = (x: unknown) => typeof x === 'number' && Number.isFinite(x) ? x : 0

// Keep the original array and all untouched z values. Duplicate indices
// retain the same source-order tie behavior as the renderer.
export function planObjectDepthMove(objects: readonly LayerObject[], id: string, delta: number): Entry[] {
  if (!Number.isFinite(delta) || Math.trunc(delta)===0) return []
  const index=objects.findIndex(o=>o?.id===id)
  if(index<0)return []
  const layer=objects[index].layerId
  const entries=objects.flatMap((o,i)=>o&&o.layerId===layer?[{index:i,z:zOf(o.z)}]:[])
    .sort((a,b)=>a.z-b.z||a.index-b.index)
  const from=entries.findIndex(entry=>entry.index===index)
  const to=Math.max(0,Math.min(entries.length-1,from+Math.trunc(delta)))
  if(from===to)return []
  const [moved]=entries.splice(from,1)
  entries.splice(to,0,moved)
  const before=entries[to-1], after=entries[to+1]
  // Prefer simply reusing the neighbour's z coordinate when the stable
  // source-order tie breaker already places the moved object on the right side.
  const inPlace = (z:number) => Number.isFinite(z)
    && (!before||z>before.z||z===before.z&&index>before.index)
    && (!after||z<after.z||z===after.z&&index<after.index)
  const between=before&&after?before.z/2+after.z/2:NaN
  const innerStep=(z:number)=>Math.max(1,Math.abs(z)*Number.EPSILON)
  for(const z of [before?.z,after?.z,between,before&&before.z+innerStep(before.z),after&&after.z-innerStep(after.z)]){
    if(z!==undefined&&inPlace(z))return [{index,z}]
  }
  // Legacy importers can write the same z for a whole layer. If no number
  // can express the intended insertion, renumber only the visible ordering
  // domain (this layer), not other layers or the document's object array.
  return entries.flatMap((entry,z)=>entry.z===z?[]:[{index:entry.index,z}])
}
