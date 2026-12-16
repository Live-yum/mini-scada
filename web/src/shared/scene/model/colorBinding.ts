// One compiled color plan for both the property inspector and the runtime.
// Legacy two-color boolean bindings retain their no-override behavior on bad
// quality. Explicit unknown colors always win over good colors in the chain.
import {bridgeColorRead} from '../../../local-diagnostics/cohortBridge'
import {compareNumericValue,isComparisonOperator} from './visibilityBinding'

type SceneRecord = Record<string, unknown>
interface SceneSample { value: unknown; quality: string }
type SceneSamples = Record<string, SceneSample>
export interface ColorValueResult { color: string | null; issue: string; unknown?: boolean }
export interface ColorRange { min: number; max: number; color: string }
export interface ColorRangePlan { kind: 'range'; id: string; ranges: ColorRange[]; defaultColor: string; unknownColor: string }
export interface ColorComparePlan { kind: 'compare'; id: string; operator: string; value: number; trueColor: string; falseColor: string; unknownColor: string }
export interface ColorEnumPlan { kind: 'enum'; id: string; trueColor: string; falseColor: string; unknownColor: string | null }
export type ColorPlan = {kind: 'invalid'} | ColorRangePlan | ColorComparePlan | ColorEnumPlan

const validColor = (value: unknown): boolean => typeof value === 'string' && /^#[\da-f]{6}$/i.test(value)
const INVALID_COLOR = Object.freeze({kind:'invalid' as const})
const onePoint = (binding:SceneRecord) => Array.isArray(binding.pointIds) &&
  binding.pointIds.length === 1 && typeof binding.pointIds[0] === 'string' && !!binding.pointIds[0]
const placeholderPolicy = (binding:SceneRecord) => binding.badPolicy === undefined || binding.badPolicy === 'placeholder'

function rangeColorPlan(params: unknown): ColorRangePlan | null {
 if (!params || typeof params !== 'object' || Array.isArray(params)) return null
 const record = params as SceneRecord
 if (Object.keys(record).length !== 3 || !Object.hasOwn(record,'ranges') || !Object.hasOwn(record,'defaultColor') || !Object.hasOwn(record,'unknownColor') || !Array.isArray(record.ranges) || !record.ranges.length || record.ranges.length > 64 || !validColor(record.defaultColor) || !validColor(record.unknownColor)) return null
 const unknown = (record.unknownColor as string).toLowerCase()
 if (unknown === (record.defaultColor as string).toLowerCase()) return null
 const ranges: ColorRange[] = []
 for (const raw of record.ranges) {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null
  const range = raw as SceneRecord
  if (Object.keys(range).length !== 3 || !Object.hasOwn(range,'min') || !Object.hasOwn(range,'max') || !Object.hasOwn(range,'color')) return null
  if (typeof range.min !== 'number' || typeof range.max !== 'number' || !Number.isFinite(range.min) || !Number.isFinite(range.max) || Math.abs(range.min) > 1e12 || Math.abs(range.max) > 1e12) return null
  if (range.min >= range.max || !validColor(range.color) || (range.color as string).toLowerCase() === unknown) return null
  ranges.push({min:range.min, max:range.max, color:range.color as string})
 }
 return {kind:'range', id:'', ranges, defaultColor:record.defaultColor as string, unknownColor:record.unknownColor as string}
}

function compareColorPlan(params: unknown): ColorComparePlan | null {
 if (!params || typeof params !== 'object' || Array.isArray(params)) return null
 const record = params as SceneRecord
 if (Object.keys(record).length !== 5 || !Object.hasOwn(record,'operator') || !Object.hasOwn(record,'value') || !Object.hasOwn(record,'trueColor') || !Object.hasOwn(record,'falseColor') || !Object.hasOwn(record,'unknownColor')) return null
 const operator = record.operator
 if (!isComparisonOperator(operator) || typeof record.value !== 'number' || !Number.isFinite(record.value) || Math.abs(record.value) > 1e12) return null
 if (!validColor(record.trueColor) || !validColor(record.falseColor) || !validColor(record.unknownColor)) return null
 const colors = new Set([(record.trueColor as string).toLowerCase(), (record.falseColor as string).toLowerCase(), (record.unknownColor as string).toLowerCase()])
 if (colors.size !== 3) return null
 return {kind:'compare', id:'', operator, value:record.value, trueColor:record.trueColor as string, falseColor:record.falseColor as string, unknownColor:record.unknownColor as string}
}

export function compileColorBinding(binding: SceneRecord): ColorPlan {
 if (binding.property !== 'fill' && binding.property !== 'stroke') return INVALID_COLOR
 const params = binding.params
 if (!onePoint(binding) || !placeholderPolicy(binding) || !params || typeof params !== 'object' || Array.isArray(params)) return INVALID_COLOR
 const record = params as SceneRecord
 const ids = binding.pointIds as string[]
 if (binding.op === 'rangeColor') {
  const plan = rangeColorPlan(record)
  return plan ? {...plan, id:ids[0]} : INVALID_COLOR
 }
 if (binding.op === 'compare') {
  const plan = compareColorPlan(record)
  return plan ? {...plan, id:ids[0]} : INVALID_COLOR
 }
 const withUnknown = Object.hasOwn(record,'unknownColor')
 if (binding.op !== 'enumColor' || Object.keys(record).length !== (withUnknown?3:2) || !Object.hasOwn(record,'trueColor') || !Object.hasOwn(record,'falseColor') || !validColor(record.trueColor) || !validColor(record.falseColor) || (withUnknown && (!validColor(record.unknownColor) || new Set([(record.trueColor as string).toLowerCase(),(record.falseColor as string).toLowerCase(),(record.unknownColor as string).toLowerCase()]).size!==3))) return INVALID_COLOR
 return {kind:'enum', id:ids[0], trueColor:record.trueColor as string, falseColor:record.falseColor as string, unknownColor:withUnknown?(record.unknownColor as string):null}
}

export function evaluateColorBinding(plan: ColorPlan, samples: SceneSamples): ColorValueResult {
 if (plan.kind === 'invalid') return {color:null, issue:'存在未支持的颜色绑定'}
 const sample = Object.hasOwn(samples, plan.id) ? samples[plan.id] : undefined
 if (plan.kind === 'range') {
  bridgeColorRead(plan.id,sample)
  if (!sample || sample.quality !== 'good') return {color:plan.unknownColor, issue:'颜色质量不可靠', unknown:true}
  const numeric = sample.value
  if (typeof numeric !== 'number' || !Number.isFinite(numeric)) return {color:plan.unknownColor, issue:'颜色绑定要求数值', unknown:true}
  for (const range of plan.ranges) if (numeric >= range.min && numeric < range.max) return {color:range.color, issue:''}
  return {color:plan.defaultColor, issue:''}
 }
 if (plan.kind === 'compare') {
  if (!sample || sample.quality !== 'good') return {color:plan.unknownColor, issue:'颜色质量不可靠', unknown:true}
  const numeric = sample.value
  if (typeof numeric !== 'number' || !Number.isFinite(numeric)) return {color:plan.unknownColor, issue:'颜色绑定要求数值', unknown:true}
  return {color:compareNumericValue(numeric, plan.operator, plan.value) ? plan.trueColor : plan.falseColor, issue:''}
 }
 const unknown = plan.unknownColor !== null
 if (!sample || sample.quality !== 'good') return unknown ? {color:plan.unknownColor, issue:'颜色质量不可靠', unknown:true} : {color:null, issue:'颜色质量不可靠'}
  if (typeof sample.value !== 'boolean') return unknown ? {color:plan.unknownColor, issue:'颜色绑定要求布尔值', unknown:true} : {color:null, issue:'颜色绑定要求布尔值'}
 return {color:sample.value ? plan.trueColor : plan.falseColor, issue:''}
}

