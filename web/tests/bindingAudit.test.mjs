import { expect, test } from 'vitest'
import { bindingAuditStatuses, buildBindingAudit } from '../src/features/screens/editor/bindings/bindingAudit'

test('binding audit deduplicates points and distinguishes missing, unknown, bad and unchecked', () => {
  const [a,b,c,d] = ['a','b','c','d'].map(x=>x.repeat(32))
  const make = (id,pointIds) => ({id,type:'text',layerId:'main',geometry:{text:id},bindings:pointIds?[{pointIds}]:[]})
  const rows=buildBindingAudit({layers:[{id:'main',name:'工艺层'}],objects:[
    make('unbound'),make('mixed',[a,b,c,d,a]),make('malformed',['']),
    make('good',[d]), make('disabled',[a]),
  ]})
  expect(rows[1]).toMatchObject({name:'mixed',layer:'工艺层',ids:[a,b,c,d]})
  const states=new Map([
    [a,{name:'停用',enabled:false,quality:'good'}],
    [b,null],
    [c,{name:'等待采集',enabled:true,quality:'unknown'}],
  ])
  expect(bindingAuditStatuses(rows[0],states)).toEqual(['unbound'])
  expect(bindingAuditStatuses(rows[1],states)).toEqual(['quality','invalid','no-data','unchecked'])
  expect(bindingAuditStatuses(rows[2],states)).toEqual(['invalid'])
  expect(bindingAuditStatuses(rows[3],states)).toEqual(['unchecked'])
  states.set(d,{name:'运行',enabled:true,quality:'good'})
  expect(bindingAuditStatuses(rows[3],states)).toEqual(['good'])
  expect(bindingAuditStatuses(rows[4],states)).toEqual(['quality'])
})
