import {expect,test} from 'vitest'
import {planLayerHistory,commitLayerChanges,stepEditorSceneHistory} from '../src/features/screens/editor/editorHistory'

test('layer plans preserve all untouched objects and restore flags and order',()=>{
 const objects=Array.from({length:5000},(_,i)=>({id:'old-'+i}))
 const initial={objects,layers:[{id:'base',visible:true},{id:'top',name:'上层'}]}
 const next=[{id:'top',name:'上层',locked:true},initial.layers[0]]
 const plan=planLayerHistory(initial,next)
 expect(plan.snapshot.objects).toBe(initial.objects)
 expect(plan.snapshot.layers).toEqual(next)
 expect(plan.snapshot.layers[1]).toBe(initial.layers[0])
 expect(plan.snapshot.layers[0]).not.toBe(next[0])
 const stacks={undo:[],redo:[]}
 commitLayerChanges(stacks,plan.patch)
 expect(Object.keys(stacks.undo[0].collections)).toEqual(['layers'])
 expect(stacks.undo[0].bytes).toBeLessThan(500)
 const undo=stepEditorSceneHistory(stacks,'undo',{...initial,layers:next},plan.snapshot)
 expect(undo.snapshot).toEqual(initial)
 expect(undo.snapshot.objects).toBe(initial.objects)
 const redo=stepEditorSceneHistory(stacks,'redo',undo.live,undo.snapshot)
 expect(redo.snapshot.layers).toEqual(next)
 expect(redo.snapshot.objects).toBe(objects)
 expect(planLayerHistory(initial,initial.layers).patch).toBeUndefined()
 expect(planLayerHistory(initial,[{id:'base'},{id:'base'}])).toBeNull()
})
