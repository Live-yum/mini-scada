import {expect,test} from 'vitest'
import {buildEditorPresetAppend} from '../src/components/editor/editorPresets'
import {commitObjectChanges,projectAppendSnapshot,projectRemovalSnapshot,stepEditorSceneHistory,stepSceneHistory} from '../src/features/screens/editor/editorHistory'

const existing=Object.freeze({id:'before',z:10,style:Object.freeze({fill:'#224455'})})
const input=Object.freeze({objects:Object.freeze([existing]),layers:Object.freeze([Object.freeze({id:'main'})])})
const preset={objects:[{type:'rect',x:30,y:20,width:50,height:30,style:{fill:'#115577'}}]}
test('project only contiguous appended objects, preserving existing immutable records and undo/redo',()=>{
 const appended=buildEditorPresetAppend(input,preset,'gallery-abcdef01')
 expect(appended[0]).toMatchObject({id:'gallery-abcdef01-1',layerId:'main',z:11})
 const changes=appended.map((item,index)=>({id:item.id,index:input.objects.length+index,before:null,after:JSON.stringify(item)}))
 const snapshot=projectAppendSnapshot(input,changes)
 expect(snapshot.objects[0]).toBe(existing)
 expect(snapshot.layers).toBe(input.layers)
 expect(snapshot.objects[1]).toEqual(appended[0])
 expect(snapshot.objects[1]).not.toBe(appended[0])
 const stacks={undo:[],redo:[]}
 commitObjectChanges(stacks,changes)
 const back=stepSceneHistory(stacks,'undo',JSON.stringify(snapshot))
 expect(JSON.parse(back.snapshot)).toEqual(input)
 const forward=stepSceneHistory(stacks,'redo',back.snapshot)
 expect(JSON.parse(forward.snapshot)).toEqual(snapshot)
 for(const broken of [{...changes[0],index:0},{...changes[0],before:'{}'},{...changes[0],id:'before',after:JSON.stringify(existing)}]){
  expect(projectAppendSnapshot(input,[broken])).toBeNull()
 }
 expect(buildEditorPresetAppend(input,{objects:[...preset.objects,{type:'rect',width:-1,height:10}]},'gallery-abcdef01')).toBeNull()
 expect(input.objects).toEqual([existing])
})


test('remove a known record only; a mismatched snapshot fails closed',()=>{
 const first={id:'first',z:0},last={id:'last',z:3}
 const source=Object.freeze({...input,objects:Object.freeze([first,existing,last])})
 const changes=[{id:'before',index:1,before:JSON.stringify(existing),after:null}]
 const projection=projectRemovalSnapshot(source,changes)
 expect(projection.objects).toEqual([first,last])
 expect(projection.objects[0]).toBe(first)
 expect(projection.objects[1]).toBe(last)
 expect(source.objects).toHaveLength(3)
 expect(projectRemovalSnapshot(source,[{...changes[0],index:0}])).toBeNull()
 expect(projectRemovalSnapshot(source,[{...changes[0],before:JSON.stringify({...existing,z:99})}])).toBeNull()
 const history={undo:[],redo:[]}
 commitObjectChanges(history,changes)
 expect(JSON.parse(stepSceneHistory(history,'undo',JSON.stringify(projection)).snapshot)).toEqual(source)
})


test('structured undo and redo retain unchanged identities without sharing changed live records',()=>{
 const stacks={undo:[],redo:[]}
 const liveRecord={id:'before',z:10,style:{fill:'#224455'}}
 const live={...input,objects:[liveRecord]}
 const fresh={id:'new',style:{fill:'#aabbbb'}}
 const changes=[{id:'new',index:1,before:null,after:JSON.stringify(fresh)}]
 commitObjectChanges(stacks,changes)
 const pending=projectAppendSnapshot(input,changes)
 const undone=stepEditorSceneHistory(stacks,'undo',{...live,objects:[liveRecord,fresh]},pending)
 expect(undone.live.objects[0]).toBe(liveRecord)
 expect(undone.snapshot.objects[0]).toBe(existing)
 const redone=stepEditorSceneHistory(stacks,'redo',undone.live,undone.snapshot)
 expect(redone.live.objects[1]).toEqual(fresh)
 expect(redone.live.objects[1]).not.toBe(redone.snapshot.objects[1])
 redone.live.objects[1].style.fill='#001144'
 expect(redone.snapshot.objects[1].style.fill).toBe('#aabbbb')
})
