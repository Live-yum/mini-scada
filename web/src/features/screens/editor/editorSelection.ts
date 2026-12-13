import {computed,shallowRef} from 'vue'

export function createEditorSelection(resolve:(ids:readonly string[])=>ReadonlySet<unknown>,notify:(ids:string[])=>void){
 const selectedIds=shallowRef<string[]>([])
 const selectedId=computed(()=>selectedIds.value.length===1?selectedIds.value[0]:'')
 function applySelection(ids:string[]){
  const matches=resolve(ids)
  const next=[...new Set(ids.filter(id=>matches.has(id)))]
  if(next.length===selectedIds.value.length&&next.every((id,i)=>id===selectedIds.value[i]))return
  selectedIds.value=next
  notify([...next])
 }
 return {selectedIds,selectedId,applySelection,resetSelection:()=>{selectedIds.value=[]}}
}
