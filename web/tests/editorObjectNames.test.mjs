import {describe,expect,it} from 'vitest'
import {objectNames,resolveObjectRenames} from '../src/features/screens/editor/editorObjectNames.ts'

const hash='5687fd12f8da48dab748a88620b68a8c'
const other='ccb38f7bbd17286b68356ba019431a16'

describe('operator names for published/imported objects',()=>{
 it('keeps normal names before generated names and never renders technical keys',()=>{
  const scene={objects:[
   {id:hash,type:'text',name:hash,geometry:{text:'有效值'},parentId:other,bindings:[{pointIds:['p']}],actions:[{targetId:other}]},
   {id:other,type:'group',name:'75915757-4767-12ab-aaaa-b00000000023'},
   {id:'x',type:'text',name:'有效值'},
   {id:'y',type:'group',name:'组合 1'},
   {id:'z',type:'rect',name:'有效值 2'},
   {id:'m',type:'rect',name:'泵组'},
   {id:'P-101',type:'rect',name:'P-101'},
   {id:'n',type:'ellipse',name:'泵组'},
  ]}
  const unchanged=JSON.stringify(scene)
  const names=objectNames(scene)
  expect(names.get('x')).toBe('有效值')
  expect(names.get(hash)).toBe('有效值 3')
  expect(names.get(other)).toBe('组合 2')
  expect(names.get('m')).toBe('泵组')
  expect(names.get('P-101')).toBe('P-101')
  expect(names.get('n')).toBe('泵组 2')
  expect(new Set(names.values()).size).toBe(scene.objects.length)
  expect([...names.values()].every(name=>!name.includes(hash)&&!name.includes(other))).toBe(true)
  expect(objectNames({objects:scene.objects.slice().reverse()})).toEqual(names)
  expect(JSON.stringify(scene)).toBe(unchanged)
 })
 it('uses visible labels for explicit unique renames without touching other rows or references',()=>{
  const scene={objects:[{id:'a',type:'rect',name:'PUMP'},{id:'b',type:'rect',name:'旧'},{id:'c',type:'rect',name:'PUMP 2'},{id:'d',type:'rect'}]}
  const resolved=resolveObjectRenames(scene,new Map([['b',' pump '],['d','ＰＵＭＰ']]))
  expect(resolved.get('b')).toBe('pump 3')
  expect(resolved.get('d')).toBe('ＰＵＭＰ 4')
  expect(resolveObjectRenames(scene,new Map([['d',hash]])).get('d')).toBe('矩形 1')
  expect(scene.objects[1].name).toBe('旧')
 })
})
