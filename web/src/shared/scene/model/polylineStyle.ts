import { PIPE_FLOW_CYCLE } from './pipeFlow'
// 折线渲染样式辅助函数。取值被限制在白名单内，避免场景 JSON 把任意引擎选项注入渲染。
export const ARROW_TYPES: Set<string> = new Set(['none', 'angle', 'arrow', 'triangle', 'circle', 'diamond'])

// 解析虚线样式：接受逗号分隔字符串或数组；只有 2..64 个、成对且每项为 0..1000
// 的有限数时才生效，否则返回空数组（保持历史行为）。
export function parseDashPattern(value: unknown): number[] {
  let parts: number[]
  if (typeof value === 'string') {
    if (value.trim() === '') return []
    parts = value.split(',').map(item => Number(item.trim()))
  } else if (Array.isArray(value)) {
    parts = value.map(item => Number(item))
  } else {
    return []
  }
  if (parts.length < 2 || parts.length > 64 || parts.length % 2 !== 0) return []
  if (!parts.every(item => Number.isFinite(item) && item >= 0 && item <= 1000)) return []
  return parts
}

// 端点箭头只接受白名单内的字符串；'none' 视为不设置。
export function arrowValue(value: unknown): string | undefined {
  return typeof value === 'string' && ARROW_TYPES.has(value) && value !== 'none' ? value : undefined
}

// 生成引擎可接受的折线渲染选项；flow 为真时强制流动虚线样式。
export function polylineRenderOptions(style: unknown, flow: unknown): Record<string, unknown> {
  const source: Record<string, unknown> = style && typeof style === 'object' && !Array.isArray(style) ? style as Record<string, unknown> : {}
  const options: Record<string, unknown> = {}
  const dash = parseDashPattern(source.dashPattern)
  if (dash.length) options.dashPattern = dash
  const startArrow = arrowValue(source.startArrow)
  const endArrow = arrowValue(source.endArrow)
  if (startArrow) options.startArrow = startArrow
  if (endArrow) options.endArrow = endArrow
  if (flow) {
    options.dashPattern = [8, PIPE_FLOW_CYCLE - 8]
    options.dashOffset = 0
  }
  return options
}

// Paint the continuous pipe and its flow marks under one transform and hit target.
export function pipeStrokes(props:Record<string,unknown>){
  const {points,strokeWidth,stroke,dashPattern,dashOffset,startArrow,endArrow}=props
  const base={points,strokeWidth,strokeJoin:'round',hittable:true,draggable:false}
  return [
    {...base,stroke:'#dce1e6',startArrow,endArrow},
    {...base,stroke:'#f6f8fa',strokeWidth:Number(strokeWidth)*0.55,hittable:false},
    {...base,stroke,dashPattern,dashOffset,hittable:false},
  ]
}
