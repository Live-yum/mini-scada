// Original industrial symbols made of native Scene primitives. The same
// geometry is used for the catalog preview and the inserted draft.
import type { EditorPresetPrimitive } from './editorPresets'
import {defineNativeSymbol,NATIVE_SYMBOL_DEFINITION_VERSION,type NativeSymbolDefinition} from './staticSymbolDefinition'

export type CatalogCategory = 'equipment' | 'piping' | 'instrument' | 'display' | 'hvac' | 'power' | 'basics'
export interface CatalogCommand {
  key: string
  label: string
  meta: string
  glyph: string
  kind: 'component' | 'curve' | 'arrow' | 'rect' | 'ellipse' | 'polyline' | 'text'
}
export type CatalogItem = (CatalogCommand | (NativeSymbolDefinition & { meta: string })) & { category: CatalogCategory }
export const catalogCategories: { id: CatalogCategory; label: string }[] = [
  { id: 'equipment', label: '设备与容器' },
  { id: 'piping', label: '管线与阀门' },
  { id: 'instrument', label: '仪表与测量' },
  { id: 'display', label: '状态与文本' },
  { id: 'hvac', label: '暖通设备' },
  { id: 'power', label: '配电设备' },
  { id: 'basics', label: '基础图元' },
]

const line = '#45627d', ink = '#172b3a', shell = '#eef4fa', accent = '#207cba', water = '#76c1e9'
const red = '#bf3750', inactive = '#7b8b9b'
const steelPaint = { fill: shell, stroke: line, strokeWidth: 2 }
const outline = { stroke: line, strokeWidth: 2 }
const rect = (x: number, y: number, width: number, height: number, style = steelPaint): EditorPresetPrimitive =>
  ({ type: 'rect', x, y, width, height, style })
const ellipse = (x: number, y: number, width: number, height: number, style = steelPaint): EditorPresetPrimitive =>
  ({ type: 'ellipse', x, y, width, height, style })
const horizontal = (x: number, y: number, length: number, color = line, strokeWidth = 2) =>
  path(x, y, [[0, 0], [length, 0]], { stroke: color, strokeWidth })
function path(x: number, y: number, pairs: [number, number][], style: Record<string, unknown> = outline, closed = false): EditorPresetPrimitive {
  return { type: 'polyline', x, y, points: pairs.map(([x, y]) => ({x, y})), style: { ...style }, closed }
}
// A single fourfold rotor has one selectable point binding and one true
// geometric centre, irrespective of uniform scaling in the template dialog.
function axialFanRotor():EditorPresetPrimitive {
  let quarter: [number,number][] = [[0,-7],[2,-15],[7,-27],[19,-23],[17,-15],[11,-8],[8,-3]]
  const points: [number,number][]=[]
  for(let i=0;i<4;i++){
    points.push(...quarter)
    quarter=quarter.map(([x,y])=>[-y,x])
  }
  return {...path(66,45,points,{fill:accent,stroke:line,strokeWidth:1},true),name:'风机叶轮'}
}
const label = (x: number, y: number, width: number, text: string, fontSize = 14): EditorPresetPrimitive =>
  ({ type: 'text', x, y, width, height: fontSize + 6, text, style: { fill: ink, fontSize } })
const symbol = (category: CatalogCategory, key: string, name: string, meta: string, objects: EditorPresetPrimitive[],tagged=false): CatalogItem =>
  ({ ...defineNativeSymbol({key,label:name,meta,glyph:'',kind:'gallery',objects},{version:NATIVE_SYMBOL_DEFINITION_VERSION,tagged}), category,meta })
type SymbolArguments=[category:CatalogCategory,key:string,name:string,meta:string,objects:EditorPresetPrimitive[]]
const taggedSymbol=(...args:SymbolArguments)=>symbol(...args,true)
const command = (category: CatalogCategory, key: string, name: string, meta: string, glyph: string, kind: CatalogCommand['kind']): CatalogItem =>
  ({ category, key, label: name, meta, glyph, kind })

export const industrialCatalog: CatalogItem[] = [
  taggedSymbol('equipment', 'tank', '立式储罐', '罐体、液位区、进出管和位号', [
    ellipse(26, 74, 80, 20),
    rect(26, 24, 80, 62),
    rect(30, 53, 72, 29, { fill: water, stroke: accent, strokeWidth: 1 }),
    ellipse(26, 14, 80, 20),
    horizontal(0, 38, 26), horizontal(106, 70, 30),
    label(47, 100, 90, 'T-101'),
  ]),
  taggedSymbol('equipment', 'drum', '卧式分离器', '筒体、封头、支座、接管与位号', [
    ellipse(6, 25, 32, 52), ellipse(108, 25, 32, 52),
    rect(22, 25, 102, 52), horizontal(23, 59, 99, accent, 2),
    path(47, 77, [[0, 0], [-8, 14], [10, 14], [2, 0]]),
    path(97, 77, [[0, 0], [-8, 14], [10, 14], [2, 0]]),
    path(73, 7, [[0, 0], [0, 18]]),
    label(54, 98, 95, 'V-101'),
  ]),
  taggedSymbol('equipment', 'pump', '泵', '泵体、流向、接口和位号', [
    horizontal(0, 44, 26), path(64, 30, [[0, 0], [0, -16], [43, -16]]),
    ellipse(26, 15, 58, 58),
    path(45, 30, [[0, 0], [21, 14], [0, 28]], { fill: accent, stroke: line, strokeWidth: 1 }, true),
    path(38, 68, [[0, 6], [-9, 16], [42, 16], [30, 6]]),
    label(37, 91, 84, 'P-101'),
  ]),
  taggedSymbol('equipment', 'exchanger', '换热器', '换热壳体、蛇形换热管、接口与位号', [
    rect(16, 14, 102, 59),
    path(22, 28, [[0, 0], [14, 28], [28, 0], [42, 28], [56, 0], [70, 28], [88, 0]], { stroke: red, strokeWidth: 2 }),
    horizontal(0, 30, 16), horizontal(118, 56, 16),
    label(46, 79, 82, 'E-101'),
  ]),
  taggedSymbol('piping', 'valve', '阀门', '阀体、阀杆、接口和位号', [
    horizontal(0, 30, 27), horizontal(79, 30, 27),
    path(27, 14, [[0, 0], [26, 16], [0, 32]], steelPaint, true),
    path(53, 14, [[0, 16], [26, 0], [26, 32]], steelPaint, true),
    path(53, 30, [[0, 0], [0, -20]]), horizontal(43, 10, 20),
    label(25, 51, 94, 'XV-101'),
  ]),
  symbol('piping', 'pipe', '直管', '直段和两端法兰；可修改折线点', [
    horizontal(6, 10, 122, accent, 5),
    rect(4, 3, 6, 14), rect(123, 3, 6, 14),
  ]),
  symbol('piping', 'elbow', '弯管', '折线拐角和两端法兰；可修改折线点', [
    path(8, 8, [[0, 48], [58, 48], [58, 0], [104, 0]], { stroke: accent, strokeWidth: 5 }),
    rect(4, 49, 7, 14), rect(108, 1, 7, 14),
  ]),
  taggedSymbol('instrument', 'gauge', '压力表', '表盘、刻度、指针和位号，可分别编辑', [
    ellipse(14, 0, 82, 82, { fill: '#ffffff', stroke: line, strokeWidth: 2 }),
    path(55, 41, [[0, 0], [17, -22]], { stroke: red, strokeWidth: 3 }),
    ellipse(51, 37, 8, 8, {fill: line, stroke: line, strokeWidth: 1}),
    path(26, 32, [[0, 0], [5, 2]]), path(55, 7, [[0, 0], [0, 5]]),
    path(79, 34, [[0, 0], [6, -2]]), path(55, 82, [[0, 0], [0, 12]]),
    label(34, 99, 76, 'PI-101'),
  ]),
  symbol('instrument', 'readout', '数字读数', '读数文本可绑定测点；没有模拟实时值', [
    rect(0, 0, 134, 53, { fill: '#e6f5fc', stroke: line, strokeWidth: 2 }),
    label(9, 6, 110, 'PV', 11),
    { ...label(9, 20, 82, '—', 22), style: { fill: accent, fontSize: 22 } },
    label(93, 25, 31, 'MPa', 12),
  ]),
  symbol('display', 'status', '状态灯', '灯体可配置颜色或显隐绑定，标签可修改', [
    rect(0, 0, 130, 40), ellipse(8, 10, 20, 20, { fill: inactive, stroke: line, strokeWidth: 1 }),
    label(37, 10, 87, '设备状态'),
  ]),
  command('display', 'text', '文本', '可编辑内容和字号', 'T', 'text'),
  taggedSymbol('hvac', 'fan', '轴流风机', '壳体、独立叶轮和位号；可给叶轮单独绑定旋转角度', [
    path(0, 22, [[0, 0], [34, 0], [34, 56], [0, 56]]),
    path(96, 22, [[0, 0], [34, 0], [34, 56], [0, 56]]),
    ellipse(32, 11, 68, 68),
    axialFanRotor(),
    ellipse(62, 41, 8, 8, { fill: line, stroke: line, strokeWidth: 1 }),
    label(40, 83, 100, 'FAN-101'),
  ]),
  taggedSymbol('hvac', 'damper', '风阀', '风道框和独立叶片；不包含启停动作', [
    rect(20, 16, 92, 54), horizontal(0, 43, 20), horizontal(112, 43, 20),
    ...[36, 56, 76, 96].map(x=>path(x, 22, [[-9, 0],[9, 41]], { stroke: accent, strokeWidth: 3 })),
    label(38, 79, 99, 'DMP-101'),
  ]),
  taggedSymbol('hvac', 'cooling-tower', '冷却塔', '塔体、喷淋区、水槽和位号', [
    path(13, 12, [[9, 0], [91, 0], [83, 26], [106, 59], [0, 59], [22, 26]], steelPaint, true),
    rect(8, 70, 116, 16, { fill: water, stroke: line, strokeWidth: 2 }),
    horizontal(31, 40, 70, accent), horizontal(31, 47, 70, accent),
    horizontal(0, 78, 9), horizontal(124, 78, 12),
    label(47, 91, 92, 'CT-101'),
  ]),
  taggedSymbol('power', 'switchgear', '开关柜', '柜体、分隔、指示灯和位号；仅作监视图元', [
    rect(18, 10, 94, 78),
    horizontal(19, 40, 92),
    path(65, 40, [[0, 0], [0, 48]]),
    ellipse(28, 20, 10, 10, { fill: inactive, stroke: line, strokeWidth: 1 }),
    ellipse(45, 20, 10, 10, { fill: shell, stroke: line, strokeWidth: 1 }),
    rect(85, 52, 14, 4, { fill: line, stroke: line, strokeWidth: 1 }),
    label(42, 96, 100, 'SG-101'),
  ]),
  taggedSymbol('power', 'transformer', '变压器', '双绕组、电气连线和位号', [
    horizontal(0, 45, 26), horizontal(106, 45, 26),
    ellipse(25, 22, 50, 48, { fill: '#ffffff', stroke: line, strokeWidth: 2 }),
    ellipse(57, 22, 50, 48, { fill: '#ffffff', stroke: accent, strokeWidth: 2 }),
    path(48, 27, [[0, 0],[0, 35]]), path(83, 27, [[0, 0],[0, 35]]),
    label(40, 80, 100, 'TR-101'),
  ]),
  taggedSymbol('power', 'circuit-breaker', '断路器', '断路器示意，默认断开；没有实际设备状态或命令', [
    rect(20, 15, 92, 61), horizontal(0, 46, 43), horizontal(88, 46, 45),
    ellipse(42, 42, 8, 8, { fill: line, stroke: line, strokeWidth: 1 }),
    ellipse(83, 42, 8, 8, { fill: line, stroke: line, strokeWidth: 1 }),
    path(49, 46, [[0, 0], [29, -18]], { stroke: accent, strokeWidth: 3 }),
    label(37, 83, 99, 'CB-101'),
  ]),
  command('basics', 'rect', '矩形', '基础图元', '▭', 'rect'),
  command('basics', 'ellipse', '椭圆', '基础图元', '◯', 'ellipse'),
  command('basics', 'polyline', '直线 / 折线', '可编辑点坐标', '╱', 'polyline'),
  command('basics', 'curve', '曲线', '可编辑贝塞尔控制点', '∿', 'curve'),
  command('basics', 'arrow', '箭头', '折线和箭头头部', '→', 'arrow'),
]

// Numeric bounds are shared by the display and serialization helpers.
// Include negative local vertices (e.g. fan blades) and the previous 6-unit inset.
export function catalogPreviewBounds(objects: readonly EditorPresetPrimitive[]) {
  let x1 = Infinity, y1 = Infinity, x2 = -Infinity, y2 = -Infinity
  function include(x: number, y: number) {
    x1 = Math.min(x1, x); y1 = Math.min(y1, y)
    x2 = Math.max(x2, x); y2 = Math.max(y2, y)
  }
  for (const item of objects) {
    const x = item.x ?? 0, y = item.y ?? 0
    if (item.points) {
      for (const point of item.points) include(x + point.x, y + point.y)
    } else {
      include(x, y)
      include(x + (item.width ?? 0), y + (item.height ?? 0))
    }
  }
  if (!Number.isFinite(x1)) return { x: 0, y: 0, width: 32, height: 32 }
  return { x: x1 - 6, y: y1 - 6, width: x2 - x1 + 12, height: y2 - y1 + 12 }
}

export function catalogPreviewBox(objects: EditorPresetPrimitive[]): string {
  const { x, y, width, height } = catalogPreviewBounds(objects)
  return `${x} ${y} ${width} ${height}`
}
