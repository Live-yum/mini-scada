import type {SceneHistoryChange} from './editorHistory'

type Entry=Record<string,unknown>
type Unwrap=(entry:Entry)=>Entry
function indexRows(input:readonly Entry[],unwrap:Unwrap){
 const rows=new Map<string,{record:Entry;index:number}>()
 for(let index=0;index<input.length;index++){
  const record=unwrap(input[index]),id=record?.id
  if(typeof id!=='string'||!id||rows.has(id))return null
  rows.set(id,{record,index})
 }
 return rows
}

// Plan reversible object changes before replacing the live draft.
export function planEditorStructuralCommand(before:readonly Entry[],after:readonly Entry[],unwrap:Unwrap=entry=>entry):SceneHistoryChange[]|null{
 const previous=indexRows(before,unwrap),next=indexRows(after,unwrap)
 if(!previous||!next)return null
 const changes:SceneHistoryChange[]=[]
 try{
  for(const [id,row] of previous)if(!next.has(id))changes.push({id,index:row.index,before:JSON.stringify(row.record),after:null})
  for(const [id,row] of next){
   const prior=previous.get(id)
   if(!prior)changes.push({id,index:row.index,before:null,after:JSON.stringify(row.record)})
   else if(prior.record!==row.record){
    const priorJSON=JSON.stringify(prior.record),nextJSON=JSON.stringify(row.record)
    if(priorJSON!==nextJSON)changes.push({id,before:priorJSON,after:nextJSON})
   }
  }
 }catch{return null}
 return changes
}
