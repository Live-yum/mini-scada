import {test} from 'vitest'
import assert from 'node:assert/strict'
import {createEditorSelection} from '../src/features/screens/editor/editorSelection'
import {planEditorStructuralCommand} from '../src/features/screens/editor/editorStructuralCommand'

test('selection owns ordering and duplicates; notifications never alias canonical selection',()=>{
 let emitted=0
 const selection=createEditorSelection(()=>new Set(['a','b']),ids=>{emitted++;ids.length=0})
 selection.applySelection(['b','b','missing','a'])
 assert.deepEqual(selection.selectedIds.value,['b','a'])
 assert.equal(selection.selectedId.value,'')
 selection.applySelection(['b','a'])
 assert.equal(emitted,1)
 selection.applySelection(['a'])
 assert.equal(selection.selectedId.value,'a')
 selection.resetSelection()
 assert.deepEqual(selection.selectedIds.value,[])
 assert.equal(emitted,2)
})

test('structural planning does not serialize a shared row and rejects duplicates and invalid JSON',()=>{
 const shared={id:'shared',toJSON:()=>{throw Error('unchanged row was serialized')}}
 const old={id:'old',parentId:null},move={...old,parentId:'group'}
 const next={id:'group'}
 assert.deepEqual(planEditorStructuralCommand([old,shared],[move,shared,next]),[
  {id:'old',before:'{"id":"old","parentId":null}',after:'{"id":"old","parentId":"group"}'},
  {id:'group',index:2,before:null,after:'{"id":"group"}'},
 ])
 assert.equal(planEditorStructuralCommand([old,old],[move]),null)
 assert.equal(planEditorStructuralCommand([old],[shared]),null)
})
