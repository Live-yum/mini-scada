import { SCENE_OBJECT_LIMIT } from '../src/shared/scene/model/sceneLimits'
import {test} from 'vitest'
import assert from 'node:assert/strict'
import {projectStructuralSnapshot,commitObjectChanges,stepEditorSceneHistory} from '../src/features/screens/editor/editorHistory'
import {groupObjects} from '../src/shared/scene/model/sceneGroup'

const rect=(id,z)=>({id,type:'rect',layerId:'base',z,transform:[1,0,0,1,z,0],geometry:{width:5,height:5},style:{}})
test('a 5000-leaf scene groups two objects, sharing unaffected leaves',()=>{
 const scene={layers:[{id:'base'}],objects:Array.from({length:5000},(_,i)=>rect(String(i),i))}
 const changed=groupObjects(scene,['0','2'],'group-grouped01')
 assert.equal(changed.scene.objects.length,5001)
 assert.equal(changed.scene.objects[0].parentId,changed.groupId)
 assert.equal(changed.scene.objects[2].parentId,changed.groupId)
 assert.equal(scene.objects[0].parentId,undefined)
 assert.equal(changed.scene.objects[4999],scene.objects[4999])
 const max={...scene,objects:[scene.objects[0],scene.objects[2],...Array(SCENE_OBJECT_LIMIT-2).fill(null)]}
 assert.equal(groupObjects(max,['0','2'],'group-grouped02')===null,true)
})

test('undo of a mixed removal and property command reinserts the old group exactly once at its original index',()=>{
 const untouched=rect('first',0),child={...rect('leaf',4),parentId:'group-a'},container={id:'group-a',type:'group'}
 const old={objects:[untouched,container,child,rect('last',7)]}
 const next=rect('leaf',4)
 const changes=[{id:'group-a',index:1,before:JSON.stringify(container),after:null},{id:'leaf',before:JSON.stringify(child),after:JSON.stringify(next)}]
 const current=projectStructuralSnapshot(old,changes)
 assert.equal(current.objects[0],untouched)
 assert.deepEqual(current.objects.map(o=>o.id),['first','leaf','last'])
 assert.equal(current.objects[1].parentId,undefined)
 assert.equal(projectStructuralSnapshot(old,[{...changes[0],index:0},changes[1]]),null)
 const history={undo:[],redo:[]}
 commitObjectChanges(history,changes)
 const undo=stepEditorSceneHistory(history,'undo',current,current)
 assert.deepEqual(undo.snapshot,old)
 assert.equal(undo.snapshot.objects[0],untouched)
 const redo=stepEditorSceneHistory(history,'redo',undo.live,undo.snapshot)
 assert.deepEqual(redo.snapshot,current)
})

test('appending a group with attached children has no full order arrays or duplicate IDs',()=>{
 const a=rect('a',0),b=rect('b',1)
 const old={objects:[a,b]}
 const c={id:'group-c',type:'group'}
 const changes=[{id:'group-c',index:2,before:null,after:JSON.stringify(c)},{id:'a',before:JSON.stringify(a),after:JSON.stringify({...a,parentId:c.id})}]
 const current=projectStructuralSnapshot(old,changes)
 assert.deepEqual(current.objects.map(o=>o.id),['a','b','group-c'])
 const h={undo:[],redo:[]}
 commitObjectChanges(h,changes)
 assert.equal(h.undo[0].collections.objects.beforeOrder,undefined)
 assert.deepEqual(stepEditorSceneHistory(h,'undo',current,current).snapshot,old)
})
