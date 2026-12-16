// 场景编辑器的撤销/重做检查点记账。保持为纯数组辅助函数（不持 Vue ref），
// 以便 Node 测试精确验证裁剪与淘汰规则。
export const HISTORY_LIMIT: number = 4000000
export const HISTORY_COUNT_LIMIT: number = 20

const CAPACITY_NOTICE = '撤销历史已达到容量上限，仅保留最近的操作。'
const OVERSIZED_COMMIT_NOTICE = '画面超过撤销历史容量，当前操作无法撤销。'
const OVERSIZED_STEP_NOTICE = '画面超过撤销历史容量，无法保留反向操作。'

export interface HistoryStacks { undo: string[]; redo: string[] }

// 淘汰最旧快照，直到条目数与字节预算同时满足。
// prefer 指明操作方向：撤销时先淘汰更旧的 undo 快照，重做时先淘汰更旧的 redo 快照。
export function boundHistory(undo: string[], redo: string[], prefer: 'undo' | 'redo', limit: number = HISTORY_LIMIT, countLimit: number = HISTORY_COUNT_LIMIT): boolean {
  let trimmed = false
  const total = (): number => undo.reduce((sum, value) => sum + value.length, 0) + redo.reduce((sum, value) => sum + value.length, 0)
  while (undo.length + redo.length > countLimit || total() > limit) {
    const older = prefer === 'undo' ? redo : undo
    const priority = prefer === 'undo' ? undo : redo
    if (older.length) older.shift()
    else priority.shift()
    trimmed = true
  }
  return trimmed
}

// 记录修改前的检查点。返回新的检查点，以及操作无法保留时需要在界面上
// 展示的历史提示。
export function commitHistory(stacks: HistoryStacks, checkpoint: string, snapshot: string, limit: number = HISTORY_LIMIT): { checkpoint: string; notice: string } {
  let notice = ''
  if (snapshot === checkpoint) return { checkpoint, notice }
  stacks.redo.length = 0
  if (checkpoint && checkpoint.length <= limit) {
    stacks.undo.push(checkpoint)
    if (boundHistory(stacks.undo, stacks.redo, 'undo')) notice = CAPACITY_NOTICE
  } else {
    stacks.undo.length = 0
    notice = OVERSIZED_COMMIT_NOTICE
  }
  return { checkpoint: snapshot, notice }
}

// 从 undo/redo 弹出一个快照。当前序列化场景在容量允许时压入相反栈。
// 栈为空时返回 null。
export function stepHistory(stacks: HistoryStacks, direction: 'undo' | 'redo', current: string, limit: number = HISTORY_LIMIT): { snapshot: string; notice: string } | null {
  const from = direction === 'undo' ? stacks.undo : stacks.redo
  const to = direction === 'undo' ? stacks.redo : stacks.undo
  if (!from.length) return null
  const snapshot = from.pop() as string
  let notice = ''
  if (current.length <= limit) {
    to.push(current)
    if (boundHistory(stacks.undo, stacks.redo, direction === 'undo' ? 'redo' : 'undo')) notice = CAPACITY_NOTICE
  } else {
    notice = OVERSIZED_STEP_NOTICE
  }
  return { snapshot, notice }
}


// ---------------------------------------------------------------------------
// Compact reversible scene commands (P2).
// The editor materializes the checkpoint string only when the general history
// path needs it; history entries contain only changed
// entities and changed top-level fields instead of a full JSON scene snapshot.

export interface SceneHistoryChange {
 id: string
 before: string | null
 after: string | null
 index?: number
}
export interface SceneHistoryCollectionPatch {
 changes: SceneHistoryChange[]
 beforeOrder?: string[]
 afterOrder?: string[]
}
export interface SceneHistoryFieldPatch {
 beforePresent: boolean
 afterPresent: boolean
 before?: string
 after?: string
}
export interface SceneHistoryCommand {
 collections: Partial<Record<'objects'|'layers',SceneHistoryCollectionPatch>>
 fields: Record<string,SceneHistoryFieldPatch>
 bytes: number
}
export interface ScenePatchStacks { undo: SceneHistoryCommand[]; redo: SceneHistoryCommand[] }

const own = (value: object,key: string): boolean => Object.prototype.hasOwnProperty.call(value,key)
const parseRecord = (value: string): Record<string,any> | null => {
 try { const parsed=JSON.parse(value);return parsed&&typeof parsed==='object'&&!Array.isArray(parsed)?parsed:null } catch { return null }
}
const encoded = (value: unknown): string => JSON.stringify(value)
const entityKey = (value: unknown): string | null => {
 if(!value||typeof value!=='object'||Array.isArray(value))return null
 const id=(value as Record<string,unknown>).id
 return typeof id==='string'&&id?id:null
}
function collectionPatch(before: unknown,after: unknown): SceneHistoryCollectionPatch | null | undefined {
 if(!Array.isArray(before)||!Array.isArray(after))return null
 const beforeMap=new Map<string,unknown>(),afterMap=new Map<string,unknown>()
 const beforeOrder:string[]=[],afterOrder:string[]=[]
 for(const item of before){const id=entityKey(item);if(!id||beforeMap.has(id))return null;beforeMap.set(id,item);beforeOrder.push(id)}
 for(const item of after){const id=entityKey(item);if(!id||afterMap.has(id))return null;afterMap.set(id,item);afterOrder.push(id)}
 const changes:SceneHistoryChange[]=[]
 for(const id of new Set([...beforeOrder,...afterOrder])){
  const hasBefore=beforeMap.has(id),hasAfter=afterMap.has(id)
  const oldValue=hasBefore?encoded(beforeMap.get(id)):null,newValue=hasAfter?encoded(afterMap.get(id)):null
  if(oldValue!==newValue)changes.push({id,before:oldValue,after:newValue})
 }
 const orderChanged=beforeOrder.length!==afterOrder.length||beforeOrder.some((id,index)=>id!==afterOrder[index])
 if(!changes.length&&!orderChanged)return undefined
 return {changes,...(orderChanged?{beforeOrder,afterOrder}:{})}
}
function makeSceneCommand(beforeSnapshot:string,afterSnapshot:string):SceneHistoryCommand|null {
 const before=parseRecord(beforeSnapshot),after=parseRecord(afterSnapshot)
 if(!before||!after)return null
 const collections:SceneHistoryCommand['collections']={}
 const fields:SceneHistoryCommand['fields']=Object.create(null)
 for(const key of ['objects','layers'] as const){
  const patch=collectionPatch(before[key],after[key])
  if(patch===null){
   fields[key]={beforePresent:own(before,key),afterPresent:own(after,key),before:own(before,key)?encoded(before[key]):undefined,after:own(after,key)?encoded(after[key]):undefined}
  }else if(patch)collections[key]=patch
 }
 for(const key of new Set([...Object.keys(before),...Object.keys(after)])){
  if(key==='objects'||key==='layers')continue
  const beforePresent=own(before,key),afterPresent=own(after,key)
  const oldValue=beforePresent?encoded(before[key]):undefined,newValue=afterPresent?encoded(after[key]):undefined
  if(beforePresent!==afterPresent||oldValue!==newValue)fields[key]={beforePresent,afterPresent,before:oldValue,after:newValue}
 }
 return sizedCommand(collections,fields)
}
function applyCollection(current:unknown,patch:SceneHistoryCollectionPatch,forward:boolean):unknown[] {
 const items=Array.isArray(current)?current:[]
 // A splice records one index only for an actual add/remove. The same
 // transaction may also update surviving objects (e.g. children's parents).
 const hasSplice=patch.changes.some(change=>change.index!==undefined)
 if(!patch.beforeOrder&&!patch.afterOrder&&hasSplice&&patch.changes.every(change=>(change.index!==undefined)===(change.before===null||change.after===null))){
  const remove=new Set<string>(),replace=new Map<string,unknown>(),insert:Array<{index:number;value:unknown}>=[]
  for(const change of patch.changes){
   const raw=forward?change.after:change.before
   if(raw===null)remove.add(change.id)
   else if(change.index!==undefined)insert.push({index:change.index,value:JSON.parse(raw)})
   else replace.set(change.id,JSON.parse(raw))
  }
  const result=items.filter(item=>!remove.has(entityKey(item)??'')).map(item=>replace.get(entityKey(item)??'')??item)
  for(const entry of insert.sort((a,b)=>a.index-b.index))result.splice(entry.index,0,entry.value)
  return result
 }
 const map=new Map<string,unknown>()
 for(const item of items){const id=entityKey(item);if(id)map.set(id,item)}
 for(const change of patch.changes){
  const raw=forward?change.after:change.before
  if(raw===null)map.delete(change.id)
  else if(raw!==undefined)map.set(change.id,JSON.parse(raw))
 }
 const order=forward?patch.afterOrder:patch.beforeOrder
 if(order)return order.map(id=>map.get(id)).filter(item=>item!==undefined)
 return items.map(item=>{const id=entityKey(item);return id?map.get(id)??item:item}).filter(item=>item!==undefined)
}
// Apply the same command shape directly to the structured scene. Untouched
// entities keep their identity, and only encoded records in the patch are parsed.
export function applySceneHistoryModel(current:Record<string,any>,command:SceneHistoryCommand,forward:boolean):Record<string,any> {
 const next: Record<string, unknown>=Object.assign(Object.create(null),current)
 for(const key of Object.keys(command.collections) as Array<'objects'|'layers'>){
  const patch=command.collections[key]
  if(patch)next[key]=applyCollection(current[key],patch,forward)
 }
 for(const [key,patch] of Object.entries(command.fields)){
  const present=forward?patch.afterPresent:patch.beforePresent
  const raw=forward?patch.after:patch.before
  if(!present)delete next[key]
  else if(raw!==undefined)next[key]=JSON.parse(raw)
 }
 return {...next}
}
export function applySceneHistoryCommand(currentSnapshot:string,command:SceneHistoryCommand,forward:boolean):string {
 const current=parseRecord(currentSnapshot)
 if(!current)throw Error('invalid scene history snapshot')
 return JSON.stringify(applySceneHistoryModel(current,command,forward))
}
function trimSceneHistory(stacks:ScenePatchStacks,limit:number,countLimit:number):boolean {
 let trimmed=false
 const bytes=()=>stacks.undo.reduce((sum,item)=>sum+item.bytes,0)+stacks.redo.reduce((sum,item)=>sum+item.bytes,0)
 while(stacks.undo.length+stacks.redo.length>countLimit||bytes()>limit){
  if(stacks.undo.length)stacks.undo.shift()
  else if(stacks.redo.length)stacks.redo.shift()
  else break
  trimmed=true
 }
 return trimmed
}
function sizedCommand(collections: SceneHistoryCommand['collections'], fields: SceneHistoryCommand['fields']): SceneHistoryCommand {
 const bytes = new TextEncoder().encode(encoded({collections,fields})).byteLength
 return {collections,fields,bytes}
}

// The panel/save snapshot is detached from the mutable canvas scene. Property
// edits replace only the changed JSON records; retain other immutable records.
// Return null when the known write set cannot safely describe this document.
// The virtual row list does not display coordinates. A validated movement
// changes the canvas, minimap, inspector and saved JSON, but not row names,
// ordering, ancestry, permissions or read-only style indicators.
export function onlyRowNeutralTranslations(changes:readonly SceneHistoryChange[]):boolean {
 return changes.length>0&&changes.every(change=>{
  if(change.index!==undefined||typeof change.before!=='string'||typeof change.after!=='string')return false
  const before=parseRecord(change.before),after=parseRecord(change.after)
  const a=before?.transform,b=after?.transform
  if(!before||!after||!Array.isArray(a)||!Array.isArray(b)||a.length!==6||b.length!==6||
    !['rect','ellipse','text','polyline','image'].includes(before.type)||
    ![...a,...b].every(v=>typeof v==='number'&&Number.isFinite(v)&&Math.abs(v)<=1e7)||
    a.slice(0,4).some((v,i)=>v!==b[i]))return false
  return encoded({...after,transform:a})===change.before
 })
}

export function projectPropertySnapshot(
 previous: Record<string, any> | null, changes: readonly SceneHistoryChange[],
): Record<string, any> | null {
 if(!previous||!Array.isArray(previous.objects)||!changes.length)return null
 const writes=new Map<string,{before:string;next:Record<string,any>}>()
 for(const change of changes){
  if(!change.id||change.index!==undefined||typeof change.before!=='string'||typeof change.after!=='string'||writes.has(change.id))return null
  const next=parseRecord(change.after)
  if(!next||entityKey(next)!==change.id)return null
  writes.set(change.id,{before:change.before,next})
 }
 const seen=new Set<string>()
 const objects=previous.objects.slice()
 for(let i=0;i<objects.length;i++){
  const id=entityKey(objects[i])
  const write=id?writes.get(id):undefined
  if(!id||!write)continue
  if(seen.has(id)||encoded(objects[i])!==write.before)return null
  seen.add(id)
  objects[i]=write.next
 }
 return seen.size===writes.size?{...previous,objects}:null
}

// A validated native insertion describes only a contiguous tail append.
// Allocate a new objects array; share untouched snapshot records, never Vue's
// mutable live objects. Invalid projections fall back to full materialization.
export function projectAppendSnapshot(
 previous: Record<string, any> | null, changes: readonly SceneHistoryChange[],
): Record<string, any> | null {
 if(!previous||!Array.isArray(previous.objects)||!changes.length)return null
 const ids=new Set<string>()
 const inserted:Record<string,any>[]=[]
 for(let i=0;i<changes.length;i++){
  const change=changes[i]
  if(change.index!==previous.objects.length+i||change.before!==null||typeof change.after!=='string'||ids.has(change.id))return null
  const item=parseRecord(change.after)
  if(!item||entityKey(item)!==change.id)return null
  ids.add(change.id)
  inserted.push(item)
 }
 if(previous.objects.some((item:unknown)=>ids.has(entityKey(item)??'')))return null
 return {...previous,objects:[...previous.objects,...inserted]}
}

// Simple removals carry their old indexes. Read/encode only the affected
// records; copying the surviving array must not clone the drawings themselves.
export function projectRemovalSnapshot(
 previous: Record<string, any> | null, changes: readonly SceneHistoryChange[],
): Record<string, any> | null {
 if(!previous||!Array.isArray(previous.objects)||!changes.length)return null
 const removed=new Set<number>(),ids=new Set<string>()
 for(const change of changes){
  const index=change.index
  if(index===undefined||!Number.isInteger(index)||index<0||index>=previous.objects.length
   ||typeof change.before!=='string'||change.after!==null||removed.has(index)||ids.has(change.id))return null
  const object=previous.objects[index]
  if(entityKey(object)!==change.id||encoded(object)!==change.before)return null
  removed.add(index)
  ids.add(change.id)
 }
 return {...previous,objects:previous.objects.filter((_:unknown,index:number)=>!removed.has(index))}
}

// Validate a group/ungroup projection against its immutable snapshot using
// only the affected records. Surviving objects keep their positions and identity.
export function projectStructuralSnapshot(
 previous:Record<string,any>|null, changes:readonly SceneHistoryChange[],
):Record<string,any>|null {
 if(!previous||!Array.isArray(previous.objects)||!changes.length)return null
 const original=new Map<string,{index:number;item:unknown}>()
 for(const [index,item] of previous.objects.entries()){
  const id=entityKey(item)
  if(!id||original.has(id))return null
  original.set(id,{index,item})
 }
 const seen=new Set<string>(),insertions=new Set<number>()
 let length=original.size
 for(const change of changes){
  if(!change.id||seen.has(change.id)||change.before===null&&change.after===null)return null
  seen.add(change.id)
  if(change.before!==null){
   const row=original.get(change.id)
   if(!row||encoded(row.item)!==change.before)return null
   if(change.after===null){if(change.index!==row.index)return null;length--}
   else if(change.index!==undefined)return null
  }else{
   if(original.has(change.id)||change.index===undefined||!Number.isInteger(change.index)||change.index<0||insertions.has(change.index))return null
   insertions.add(change.index);length++
  }
  if(change.after!==null&&entityKey(parseRecord(change.after))!==change.id)return null
 }
 if(![...insertions].every(i=>i<length))return null
 return {...previous,objects:applyCollection(previous.objects,{changes:[...changes]},true)}
}

// Commands with known write sets store only the changed records. Record those entities directly
// No need to parse two checkpoints or re-encode every other entity.
export function commitObjectChanges(stacks: ScenePatchStacks, changes: SceneHistoryChange[], limit=HISTORY_LIMIT): string {
 const edited = changes.filter(change=>change.before!==change.after)
 if(!edited.length)return ''
 return pushCommand(stacks,sizedCommand({objects:{changes:edited}},{}),limit)
}
// A canvas settings change has a known root-field write set. Never clone or
// compare objects, layers or assets just to record layout and appearance.
export function planCanvasHistory(previous:Record<string,any>|null,nextCanvas:unknown):
 {snapshot:Record<string,any>;patch:SceneHistoryFieldPatch|undefined}|null {
 if(!previous)return null
 const after=encoded(nextCanvas)
 const canvas=parseRecord(after)
 if(!canvas)return null
 const beforePresent=own(previous,'canvas')
 const before=beforePresent?encoded(previous.canvas):undefined
 if(beforePresent&&before===after)return {snapshot:previous,patch:undefined}
 return {snapshot:{...previous,canvas},patch:{beforePresent,afterPresent:true,before,after}}
}
export function commitCanvasHistory(stacks:ScenePatchStacks,patch:SceneHistoryFieldPatch,limit=HISTORY_LIMIT,changes:SceneHistoryChange[]=[]):string {
 return pushCommand(stacks,sizedCommand(changes.length?{objects:{changes}}:{},{canvas:patch}),limit)
}

// Layer-only edits need at most the layer records and their order. Reuse the
// immutable object array and do not read or serialize any object geometry.
export function planLayerHistory(previous:Record<string,any>|null,nextLayers:unknown):
 {snapshot:Record<string,any>;patch:SceneHistoryCollectionPatch|undefined}|null {
 if(!previous)return null
 const patch=collectionPatch(previous.layers,nextLayers)
 if(patch===null)return null
 if(!patch)return {snapshot:previous,patch}
 return {snapshot:{...previous,layers:applyCollection(previous.layers,patch,true)},patch}
}
export function commitLayerChanges(stacks:ScenePatchStacks,patch:SceneHistoryCollectionPatch,limit=HISTORY_LIMIT):string {
 return pushCommand(stacks,sizedCommand({layers:patch},{}),limit)
}

function pushCommand(stacks: ScenePatchStacks,command: SceneHistoryCommand|null,limit:number) {
 stacks.redo.length=0
 if(!command||command.bytes>limit){
  stacks.undo.length=0
  return OVERSIZED_COMMIT_NOTICE
 }
 stacks.undo.push(command)
 return trimSceneHistory(stacks,limit,HISTORY_COUNT_LIMIT)?CAPACITY_NOTICE:''
}
export function commitSceneHistory(stacks:ScenePatchStacks,checkpoint:string,snapshot:string,limit:number=HISTORY_LIMIT):{checkpoint:string;notice:string}{
 if(snapshot===checkpoint)return {checkpoint,notice:''}
 const notice=pushCommand(stacks,makeSceneCommand(checkpoint,snapshot),limit)
 return {checkpoint:snapshot,notice}
}
export function stepSceneHistory(stacks:ScenePatchStacks,direction:'undo'|'redo',current:string,limit:number=HISTORY_LIMIT):{snapshot:string;notice:string}|null{
 const from=direction==='undo'?stacks.undo:stacks.redo,to=direction==='undo'?stacks.redo:stacks.undo
 const command=from.pop()
 if(!command)return null
 let snapshot:string
 try{snapshot=applySceneHistoryCommand(current,command,direction==='redo')}
 catch{from.push(command);return null}
 to.push(command)
 const notice=trimSceneHistory(stacks,limit,HISTORY_COUNT_LIMIT)?CAPACITY_NOTICE:''
 return {snapshot,notice}
}


// Apply to both independent copies before consuming the command. This keeps the
// mutable editor and the published save snapshot separate with no full clone.
export function stepEditorSceneHistory(
 stacks:ScenePatchStacks,direction:'undo'|'redo',live:Record<string,any>,snapshot:Record<string,any>,
):{live:Record<string,any>;snapshot:Record<string,any>;notice:string}|null {
 const from=direction==='undo'?stacks.undo:stacks.redo,to=direction==='undo'?stacks.redo:stacks.undo
 const command=from.at(-1)
 if(!command)return null
 const forward=direction==='redo'
 let appliedLive:Record<string,any>,appliedSnapshot:Record<string,any>
 try{
  appliedLive=applySceneHistoryModel(live,command,forward)
  appliedSnapshot=applySceneHistoryModel(snapshot,command,forward)
 }catch{return null}
 from.pop()
 to.push(command)
 return {live:appliedLive,snapshot:appliedSnapshot,notice:trimSceneHistory(stacks,HISTORY_LIMIT,HISTORY_COUNT_LIMIT)?CAPACITY_NOTICE:''}
}
