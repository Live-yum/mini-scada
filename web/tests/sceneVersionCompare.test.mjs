import {test,expect} from 'vitest'
import {compareSavedScenes} from '../src/features/screens/sceneVersionCompare'

const scene=(objects,props={})=>({schemaVersion:1,canvas:{width:100},mode:'editable',layers:[{id:'main'}],assets:[],objects,...props})

test('reports editable draft details, data bindings and scene metadata',()=>{
 const old=scene([{id:'removed',type:'text'},{id:'updated',geometry:{text:'before'},bindings:[{pointIds:['a']}],style:{fills:[1,2]}},{id:'kept'}])
 const next=scene([{id:'kept'},{id:'updated',geometry:{text:'after'},bindings:[{pointIds:['b']}],style:{fills:[1,2]}},{id:'new',type:'rect'}],{canvas:{width:150},mode:'hybrid'})
 const out=compareSavedScenes(old,next)
 expect(out.counts).toEqual({added:1,removed:1,changed:1})
 expect(out.rows).toEqual([{id:'updated',kind:'changed',fields:['几何','数据绑定']},{id:'new',kind:'added',fields:[]},{id:'removed',kind:'removed',fields:[]}])
 expect(out.documentChanges).toEqual(['画布','编辑模式','图元顺序'])
})

test('objects are matched by ID; insertion alone and key reordering are not changes',()=>{
 const old=Object.freeze(scene([Object.freeze({id:'id',style:{color:'blue',opacity:.5}})]))
 const next=scene([{id:'other'},{id:'id',style:{opacity:.5,color:'blue'}}])
 expect(compareSavedScenes(old,next)).toEqual({counts:{added:1,removed:0,changed:0},rows:[{id:'other',kind:'added',fields:[]}],documentChanges:[]})
})

test('retains all rows for paging and flags unknown editable fields',()=>{
 const old=scene([{id:'x',name:'before'}],{foo:{v:1}})
 const next=scene([{id:'x',name:'after'},...Array.from({length:90},(_,i)=>({id:'n'+i}))],{foo:{v:2}})
 const out=compareSavedScenes(old,next)
 expect(out.counts).toEqual({added:90,removed:0,changed:1})
 expect(out.rows).toHaveLength(91)
 expect(out.rows[0].fields).toEqual(['其他属性'])
 expect(out.documentChanges).toEqual(['其他画面属性'])
})

test('rejects ambiguous input instead of computing a misleading diff',()=>{
 expect(()=>compareSavedScenes(scene([{id:'x'},{id:'x'}]),scene([]))).toThrow('重复')
 expect(()=>compareSavedScenes(null,scene([]))).toThrow('无效')
})
