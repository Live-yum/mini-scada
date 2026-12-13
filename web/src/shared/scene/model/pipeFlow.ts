export type PipeFlowDirection = -1 | 1

export const PIPE_FLOW_CYCLE = 12 // Flow styling uses [8, 4], unlike static authored dashes.

// A signed signal is authoritative over inherited legacy boolean animation.
// Missing/bad/non-finite signed evidence and conflicting directions stop flow.
export function createPipeFlowEvaluation() {
 let booleanOn = false, sawSigned = false, unreliable = false, directions = 0
 const issues = new Set<string>()
 return {
  issue: (value: string) => issues.add(value),
  opaqueSignedConfig() {
   sawSigned = unreliable = true
   issues.add('存在未支持的流动绑定')
  },
  observe(signed: boolean, sample: {value: unknown; quality: string} | undefined) {
   if (signed) sawSigned = true
   if (!sample || typeof sample !== 'object' || sample.quality !== 'good') {
    if (signed) unreliable = true
    issues.add('流动质量不可靠')
    return
   }
   const value = sample.value
   if (signed) {
    if (typeof value !== 'number' || !Number.isFinite(value)) {
     unreliable = true
     issues.add('流向绑定要求有限数值')
     return
    }
    directions |= value > 0 ? 1 : value < 0 ? 2 : 0
   } else if (typeof value !== 'boolean') issues.add('流动绑定要求布尔值')
   else if (value) booleanOn = true
  },
  result() {
   if (directions === 3) issues.add('流向信号冲突')
   const direction: PipeFlowDirection | undefined = !unreliable ? directions === 1 ? 1 : directions === 2 ? -1 : undefined : undefined
   const flow = sawSigned ? direction !== undefined : booleanOn
   return {flow, ...(direction === undefined ? {} : {direction}), issue: [...issues].join('、')}
  },
 }
}

export const PIPE_FLOW_RATE_MIN = 0.25
export const PIPE_FLOW_RATE_MAX = 4
export type PipeFlowAppearance = {rate:number;reverse:boolean}
export const DEFAULT_PIPE_FLOW_APPEARANCE:Readonly<PipeFlowAppearance> = Object.freeze({rate:1,reverse:false})

export function readPipeFlowAppearance(style:unknown):PipeFlowAppearance {
 const value=style&&typeof style==='object'&&!Array.isArray(style)?style as Record<string,unknown>:{}
 const rate=value.flowRate
 return {rate:typeof rate==='number'&&Number.isFinite(rate)&&rate>=PIPE_FLOW_RATE_MIN&&rate<=PIPE_FLOW_RATE_MAX?rate:1,
  reverse:value.flowReverse===true}
}

// Preserve both historic boolean motion and the signed flow orientation when
// no appearance is authored. Direction still comes from the qualified point;
// reverse only changes the meaning of the path's drawn vertex ordering.
export function pipeFlowMotion(appearance:PipeFlowAppearance,direction?:PipeFlowDirection):{step:number;cycle:number}{
 return {step:(direction===undefined?4:-4*direction)*appearance.rate*(appearance.reverse?-1:1),
  cycle:direction===undefined?32:PIPE_FLOW_CYCLE}
}
