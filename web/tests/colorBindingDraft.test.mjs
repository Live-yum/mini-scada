import { describe, expect, it } from 'vitest'
import { colorBindingParams, emptyColorBindingDraft, previewColorBinding } from '../src/features/screens/editor/bindings/colorBindingDraft'

const object={id:'vessel',type:'rect',bindings:[]}
const point={id:'x'.repeat(32),type:'float64'}
const input=(draft=emptyColorBindingDraft(),op='rangeColor',p=point)=>({object,point:p,property:'fill',op,paramsJSON:JSON.stringify(colorBindingParams(op,draft))})
describe('visual color binding draft and preview',()=>{
 it('uses inclusive lower and exclusive upper boundaries and distinct quality fallback',()=>{
  expect(previewColorBinding(input(),'good',0)).toEqual({color:'#008060',issue:''})
  expect(previewColorBinding(input(),'good',100)).toEqual({color:'#dbe5ea',issue:''})
  for(const quality of ['bad','uncertain','stale','unknown'])expect(previewColorBinding(input(),quality,0)).toEqual({color:'#626e78',issue:'颜色质量不可靠'})
 })
 it('never treats a blank value as zero, or coerces boolean from a numeric point',()=>{
  expect(previewColorBinding(input(),'good','')).toEqual({color:'#626e78',issue:'颜色绑定要求数值'})
  expect(()=>previewColorBinding(input(undefined,'enumColor'),'good',0)).toThrow(/布尔测点/)
  const bool=input(undefined,'enumColor',{...point,type:'bool'})
  expect(previewColorBinding(bool,'good',false)).toEqual({color:'#b42318',issue:''})
  expect(previewColorBinding(bool,'good',1)).toEqual({color:'#626e78',issue:'颜色绑定要求布尔值'})
 })
 it('strips UI row IDs, rejects overlap and blocks invalid or indistinguishable colors',()=>{
  const draft=emptyColorBindingDraft()
  draft.ranges.push({id:421,min:99,max:120,color:'#ff0000'})
  expect(colorBindingParams('rangeColor',draft).ranges[1]).toEqual({min:99,max:120,color:'#ff0000'})
  expect(()=>previewColorBinding(input(draft),'good',105)).toThrow(/不能重叠/)
  draft.ranges[1].min=100
  expect(previewColorBinding(input(draft),'good',100)).toEqual({color:'#ff0000',issue:''})
  draft.unknownColor='#ff0000'
  expect(()=>previewColorBinding(input(draft),'good',100)).toThrow(/无效/)
 })
})
