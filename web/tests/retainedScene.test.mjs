import { test, expect } from 'vitest'
import { syncNodeOrder } from '../src/shared/scene/renderer/nodeOrder'
import { commitObjectChanges,stepSceneHistory } from '../src/features/screens/editor/editorHistory'

test('reorder and insert preserve stable neighbours including paired fill nodes',()=>{
 const children=id=>id==='b'?['b','level']:[id]
 const current=['a','b','c','d','e'],items=current.flatMap(children)
 const moved=[]
 const target={
  add(child){items.push(child)},
  remove(child){moved.push(child);items.splice(items.indexOf(child),1)},
  addAt(child,index){items.splice(index,0,child)}
 }
 const desired=['d','a','b','new','c','e']
 syncNodeOrder(target,current,desired,children)
 expect(items).toEqual(desired.flatMap(children))
 expect(moved).toEqual(['d'])
})
test('inverse multi-delete restores exact slots without storing both 5000-ID arrays',()=>{
 const objects=Array.from({length:5000},(_,i)=>({id:'item'+i,text:'流量'}))
 const deleted=[0,555,3434,4999],stacks={undo:[],redo:[]}
 commitObjectChanges(stacks,deleted.map(index=>({
   index,id:objects[index].id,before:JSON.stringify(objects[index]),after:null,
 })))
 expect(stacks.undo[0].bytes).toBeLessThan(1000)
 const current=JSON.stringify({objects:objects.filter((_,i)=>!deleted.includes(i))})
 const undo=stepSceneHistory(stacks,'undo',current)
 expect(undo.snapshot).toEqual(JSON.stringify({objects}))
 expect(stepSceneHistory(stacks,'redo',undo.snapshot).snapshot).toEqual(current)
})
test('history uses a UTF-8 byte limit, oversized commands invalidate both stacks',()=>{
 const stacks={undo:[],redo:[]}
 const change={id:'x',before:'{}',after:JSON.stringify({id:'x',text:'泵'.repeat(500)})}
 expect(commitObjectChanges(stacks,[change],1000)).toContain('容量')
 expect(stacks).toEqual({undo:[],redo:[]})
})
