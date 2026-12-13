// Data model for the drawing-level, read-only binding audit. Keep schema checks
// separate from the sample response: "unknown" does not mean the point is missing.
const pointId = /^[0-9a-f]{32}$/
const supported = new Set(['rect','ellipse','text','polyline','image','group'])
const asRecord = (value: unknown): Record<string, unknown> =>
  value && typeof value==='object' && !Array.isArray(value) ? value as Record<string,unknown> : {}
export type BindingAuditRow = { id:string; name:string; type:string; layer:string; ids:string[]; bindingCount:number; malformed:boolean }
export type BindingPointState = { name:string; enabled:boolean; quality:string } | null
export type BindingAuditStatus = 'unbound'|'invalid'|'quality'|'no-data'|'unchecked'|'good'
export const bindingAuditLabels:Record<BindingAuditStatus,string> = {
  unbound:'未绑定', invalid:'无效引用', quality:'质量异常', 'no-data':'无数据', unchecked:'未核对', good:'正常',
}

export function buildBindingAudit(scene:unknown):BindingAuditRow[] {
  const drawing = asRecord(scene)
  const layers=new Map<string,string>()
  if(Array.isArray(drawing.layers)) for(const raw of drawing.layers){
    const l=asRecord(raw)
    if(typeof l.id==='string')layers.set(l.id,typeof l.name==='string'&&l.name.trim()?l.name:l.id)
  }
  const rows:BindingAuditRow[]=[]
  const seen=new Set<string>()
  if(!Array.isArray(drawing.objects))return rows
  for(const raw of drawing.objects){
    const o=asRecord(raw)
    if(typeof o.id!=='string'||!o.id||seen.has(o.id)||typeof o.type!=='string')continue
    const bindings=Array.isArray(o.bindings)?o.bindings:[]
    if(!supported.has(o.type)&&!bindings.length)continue
    seen.add(o.id)
    const geometry=asRecord(o.geometry), ids=new Set<string>()
    let malformed=o.bindings!==undefined&&!Array.isArray(o.bindings)
    for(const rawBinding of bindings){
      const b=asRecord(rawBinding)
      if(!Array.isArray(b.pointIds)||!b.pointIds.length){malformed=true;continue}
      for(const id of b.pointIds){
        if(typeof id==='string'&&pointId.test(id))ids.add(id)
        else malformed=true
      }
    }
    const name=(typeof o.name==='string'?o.name.trim():'')||
      (typeof geometry.text==='string'?geometry.text.replace(/\s+/g,' ').trim():'').slice(0,100)
    const layer=typeof o.layerId==='string'?layers.get(o.layerId)||o.layerId:'—'
    rows.push({id:o.id,name,type:o.type,layer,ids:[...ids],bindingCount:bindings.length,malformed})
  }
  return rows
}

export function bindingAuditStatuses(row:BindingAuditRow, states:ReadonlyMap<string,BindingPointState>):BindingAuditStatus[]{
  if(!row.bindingCount&&!row.malformed)return ['unbound']
  const statuses=new Set<BindingAuditStatus>()
  if(row.malformed)statuses.add('invalid')
  for(const id of row.ids){
    const state=states.get(id)
    if(state===undefined)statuses.add('unchecked')
    else if(state===null)statuses.add('invalid')
    else if(!state.enabled)statuses.add('quality')
    else if(!state.quality||state.quality==='unknown')statuses.add('no-data')
    else if(state.quality!=='good')statuses.add('quality')
  }
  return statuses.size?[...statuses]:['good']
}
