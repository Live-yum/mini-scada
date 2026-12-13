import {test} from 'vitest'
import assert from 'node:assert/strict'
import {forkEditorDraft} from '../src/features/screens/editor/editorDraftClone'

test('native opening creates a mutable fork without stringifying the scene',()=>{
 const document={schemaVersion:1,mode:'editable',canvas:{width:5,height:6},layers:[{id:'main'}],assets:[],objects:[{id:'existing',style:{opacity:.5}}]}
 const stringify=JSON.stringify
 let fork
 try{
  JSON.stringify=function(value,...args){assert.notEqual(value,document,'editor open must not serialize the scene');return stringify(value,...args)}
  fork=forkEditorDraft(document)
 }finally{JSON.stringify=stringify}
 assert.deepEqual(fork,document)
 fork.objects[0].style.opacity=1
 assert.equal(document.objects[0].style.opacity,.5)
})

test('fallback preserves legacy JSON behavior and rejects non-document roots',()=>{
 const source={objects:[{id:'a'}],temporary:()=>0}
 assert.deepEqual(forkEditorDraft(source,null),{objects:[{id:'a'}]})
 assert.deepEqual(forkEditorDraft(source,()=>{throw Error('unavailable')}),{objects:[{id:'a'}]})
 assert.equal(forkEditorDraft(null),null)
 assert.equal(forkEditorDraft([]),null)
 assert.equal(forkEditorDraft('{ "objects":[] }'),null)
})
