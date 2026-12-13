import {createPipeFlowEvaluation} from './pipeFlow'

// A source binding selects a checked-in motion rule; it does not define
// executable code. Malformed signed flow remains distinguishable from a
// malformed boolean rule because it suppresses ambiguous inherited direction.
type SceneRecord = Record<string, unknown>
type SceneSamples = Record<string, {value:unknown;quality:string}>
export interface SignedFlowPlan {kind:'signed-flow';id:string}
export interface InvalidSignedFlowPlan {kind:'invalid-signed-flow'}
export interface BooleanEvalPlan {kind:'eval';id:string}
export type BooleanPlan = {kind:'invalid'} | BooleanEvalPlan
export type FlowPlan = BooleanPlan | SignedFlowPlan | InvalidSignedFlowPlan
const INVALID_BOOLEAN=Object.freeze({kind:'invalid' as const})
const INVALID_SIGNED=Object.freeze({kind:'invalid-signed-flow' as const})

function motionPoint(binding:SceneRecord):string|null {
  const ids=binding.pointIds, params=binding.params
  if(!Array.isArray(ids)||ids.length!==1||typeof ids[0]!=='string'||!ids[0]||
     (binding.badPolicy!==undefined&&binding.badPolicy!=='placeholder')) return null
  if(params!==undefined && (!params||typeof params!=='object'||Array.isArray(params)||Object.keys(params).length!==0))return null
  return ids[0]
}
export function compileBooleanAnimation(binding:SceneRecord):BooleanPlan {
  if(binding.op!=='bool')return INVALID_BOOLEAN
  const id=motionPoint(binding)
  return id ? {kind:'eval',id} : INVALID_BOOLEAN
}
export function compileFlowBinding(binding:SceneRecord):FlowPlan {
  if(binding.op!=='signedFlow')return compileBooleanAnimation(binding)
  const id=motionPoint(binding)
  return id ? {kind:'signed-flow',id} : INVALID_SIGNED
}
export function observeFlowBinding(evaluator:ReturnType<typeof createPipeFlowEvaluation>,plan:FlowPlan,samples:SceneSamples):void {
  if(plan.kind==='invalid'){evaluator.issue('存在未支持的流动绑定');return}
  if(plan.kind==='invalid-signed-flow'){evaluator.opaqueSignedConfig();return}
  evaluator.observe(plan.kind==='signed-flow',Object.hasOwn(samples,plan.id)?samples[plan.id]:undefined)
}
