import { runtimeColorChain } from '../../../../shared/scene/model/runtimeBindings'
import { validateManualBinding, type ManualBindingInput } from './manualBindingValidation'

type DraftNumber = number | ''
export interface ColorRangeDraft { id: number; min: DraftNumber; max: DraftNumber; color: string }
export interface ColorBindingDraft {
 ranges: ColorRangeDraft[]
 defaultColor: string
 trueColor: string
 falseColor: string
 unknownColor: string
}
export type BindingColorOperator = 'rangeColor' | 'enumColor'
export const isColorOperator = (op: string): op is BindingColorOperator => op === 'rangeColor' || op === 'enumColor'
export const COLOR_RANGE_LIMIT = 64
export const colorQualities = ['good','uncertain','bad','stale','unknown'] as const
export type ColorQuality = typeof colorQualities[number]

export function emptyColorBindingDraft(): ColorBindingDraft {
 return {
  ranges: [{id:1,min:0,max:100,color:'#008060'}],
  defaultColor:'#dbe5ea', trueColor:'#008060', falseColor:'#b42318', unknownColor:'#626e78',
 }
}

export function colorBindingParams(op: BindingColorOperator, draft: ColorBindingDraft) {
 if(op==='enumColor')return {trueColor:draft.trueColor,falseColor:draft.falseColor,unknownColor:draft.unknownColor}
 return {ranges:draft.ranges.map(({min,max,color})=>({min,max,color})),defaultColor:draft.defaultColor,unknownColor:draft.unknownColor}
}

export function previewColorBinding(input: ManualBindingInput, quality: ColorQuality, value: unknown) {
 // Use the same whitelist as the save action, and the same evaluator as
 // published rendering. This synthetic sample never touches point acquisition.
 const rule = validateManualBinding(input)
 if(input.property!=='fill'&&input.property!=='stroke') throw Error('请选择颜色属性')
 if(!isColorOperator(rule.op))throw Error('请选择颜色规则')
 const { object, point, property } = input
 if(rule.op==='rangeColor'){
  const ranges=(rule.params as {ranges:Array<{min:number;max:number}>}).ranges
  const sorted=[...ranges].sort((a,b)=>a.min-b.min)
  if(sorted.some((range,index)=>index>0&&range.min<sorted[index-1].max))throw Error('颜色区间不能重叠')
 }
 const result=runtimeColorChain([{bindings:[{...rule,property,pointIds:[point.id]}]}],
  {[point.id]:{value,quality}},object.type,(object.geometry||{}) as Record<string,unknown>)
 const color=result.overrides[property]
 if(!color)throw Error(result.issue||'预览颜色不可用')
 return {color,issue:result.issue}
}
