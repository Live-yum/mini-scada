import {test} from 'vitest'
import assert from 'node:assert/strict'
import {readPublishCheck,publishFindingLabel,orderPublishFindings,publishFindingPriority} from '../src/features/screens/publishChecks'

const target={screenId:'a'.repeat(32),name:'组态草稿',screenVersion:12,draftVersionId:'b'.repeat(32)}

test('read-only publish findings must belong to the exact saved draft',()=>{
 const payload={screenVersion:12,draftVersionId:target.draftVersionId,warnings:[{code:'UNBOUND_OBJECT',message:'未绑定',objectId:'id-3'}]}
 assert.deepEqual(readPublishCheck(payload,target),{...target,warnings:[{...payload.warnings[0],pointId:undefined}]})
 assert.throws(()=>readPublishCheck({...payload,screenVersion:13},target),/版本已变化/)
 assert.throws(()=>readPublishCheck({...payload,draftVersionId:'other'},target),/版本已变化/)
 assert.throws(()=>readPublishCheck({...payload,warnings:[{message:5}]},target),/无法核对/)
 assert.deepEqual(readPublishCheck({...payload,warnings:[]},target),{...target,warnings:[]})
})

test('publish finding labels share existing codes without hiding unknown findings',()=>{
 assert.equal(publishFindingLabel('UNBOUND_OBJECT'),'未绑定图元')
 assert.equal(publishFindingLabel('MGP_SOURCE_REVIEW'),'MGP 来源复核')
 assert.equal(publishFindingLabel('ACTION_POINT_MISSING'),'动作测点')
 assert.equal(publishFindingLabel('NEW_DIAGNOSTIC'),'NEW_DIAGNOSTIC')
})


test('publish check prioritizes source and unknown actionable findings without losing routine items',()=>{
 const routine=Array.from({length:1000},(_,i)=>Object.freeze({code:'UNBOUND_OBJECT',message:'未绑定',objectId:'rect-'+i}))
 const source={code:'MGP_SOURCE_REVIEW',message:'核对原始图纸'}
 const newer={code:'NEW_DIAGNOSTIC',message:'须人工查看'}
 const placeholder={code:'PLACEHOLDER_OBJECT',message:'占位',objectId:'placeholder'}
 const input=Object.freeze([...routine.slice(0,500),newer,...routine.slice(500),placeholder,source])
 const ordered=orderPublishFindings(input)
 assert.deepEqual(ordered,[source,newer,placeholder,...routine])
 assert.equal(input[0],routine[0])
 assert.equal(publishFindingPriority(newer.code),'review')
})
