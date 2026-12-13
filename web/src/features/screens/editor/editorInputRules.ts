// 属性检查器的输入规则：解析/校验一次 data-editor-key 变更，并像原内联
// change() 处理器一样修改目标对象；返回状态供组件设置错误、决定是否发布
// 撤销检查点。除修改 object 外是纯函数。
import { resizeObject, rotateObjectTo, setObjectPivotPercent } from './editorOperations'
import { arrowValue, parseDashPattern } from '../../../shared/scene/model/polylineStyle'
import { setBezierCurve } from '../../../shared/scene/model/sceneComponents'
import { setPolylinePoints } from '../../../shared/scene/model/scenePolyline'
import { editorObjectsByIds,objectPropertiesEditable, withEditorSceneLookup } from './editorCapabilities'
import { record } from './editorSceneModel'
import type { SceneRecord } from './editorSceneModel'

export interface EditorInputResult { status: 'applied' | 'invalid' | 'ignored'; error?: string }

const applied = (): EditorInputResult => ({ status: 'applied' })
const invalid = (error: string): EditorInputResult => ({ status: 'invalid', error })
const ignored = (): EditorInputResult => ({ status: 'ignored' })

// 状态：'applied'（发布检查点）| 'invalid'（显示错误）| 'ignored'
// （保持状态与之前的错误不变，与原提前返回逻辑完全一致）
export function applyEditorInput(object: SceneRecord, key: string, value: string): EditorInputResult {
  if (key === 'rotation') {
    if (value.trim() === '') return invalid('数值不能为空')
    const degrees = Number(value)
    if (!Number.isFinite(degrees) || degrees < 0 || degrees > 360) return invalid('旋转角度必须为 0–360 度')
    const rotated = rotateObjectTo(object, degrees)
    if (!rotated) return invalid('旋转失败：图元尺寸或变换无效')
    object.transform = rotated.transform
    return applied()
  }
  if (key === 'startArrow' || key === 'endArrow') {
    const arrow = arrowValue(value)
    if (value !== 'none' && !arrow) return invalid('箭头类型无效')
    if (arrow) record(object.style)[key] = arrow
    else delete record(object.style)[key]
    return applied()
  }
  if (key === 'dashPattern') {
    const parsed = parseDashPattern(value)
    if (value.trim() !== '' && !parsed.length) return invalid('虚线需为 2–64 个偶数个 0–1000 数值，逗号分隔')
    if (parsed.length) record(object.style).dashPattern = parsed
    else delete record(object.style).dashPattern
    return applied()
  }
  if (key === 'pivotX' || key === 'pivotY') {
    if (value.trim() === '') return invalid('数值不能为空')
    const percent = Number(value)
    const updated = setObjectPivotPercent(object, key === 'pivotX' ? 0 : 1, percent)
    if (!updated) return invalid('旋转中心必须为 0–100 的百分比')
    object.pivot = updated.pivot
    return applied()
  }
  if (key === 'bezier') {
    const updated = setBezierCurve(object, value)
    if (!updated) return invalid('贝塞尔控制点必须是 start/control1/control2/end 数值坐标')
    object.geometry = updated.geometry
    return applied()
  }
  if (key === 'points') {
    const updated = setPolylinePoints(object, value)
    if (!updated) return invalid('点坐标必须是 2–1000 个 {x,y} 数值')
    object.geometry = updated.geometry
    return applied()
  }
  if (key === 'textWrap') {
    if (object.type !== 'text' || !['none','normal'].includes(value)) return ignored()
    if (value === 'none') record(object.style).textWrap = 'none'
    else delete record(object.style).textWrap
    return applied()
  }
  if (key === 'fontFamily') {
    if (object.type !== 'text') return ignored()
    // Match the editor and runtime canvas allowlist: one local family name,
    // never a CSS list, resource URL, or font-loading instruction.
    if (/[\p{Cc}\p{Cf}]/u.test(value)) return invalid('字体不能包含控制字符')
    const family = value.trim()
    if (family !== '' && !/^[\p{L}\p{N} _-]{1,80}$/u.test(family)) return invalid('字体需为 1–80 个字母、数字、空格、下划线或连字符')
    const style = record(object.style)
    if (family === '') delete style.fontFamily
    else {
      style.fontFamily = family
      if (object.style !== style) object.style = style
    }
    return applied()
  }
  if (key === 'text') {
    record(object.geometry).text = value.slice(0, 1000)
    return applied()
  }
  if (key === 'fill' || key === 'stroke') {
    if (!/^#[\da-f]{6}$/i.test(value)) return ignored()
    record(object.style)[key] = value
    return applied()
  }
  // 其余都是有界数值属性（x/y/width/height/fontSize；未知键仍会通过并发布，
  // 与原处理器一致）。
  if (value.trim() === '') return invalid('数值不能为空')
  const numeric = Number(value)
  if (!Number.isFinite(numeric) || Math.abs(numeric) > 100000) return invalid('数值无效或超出范围')
  if (key === 'x') (object.transform as number[])[4] = numeric
  else if (key === 'y') (object.transform as number[])[5] = numeric
  else if (key === 'width' || key === 'height') {
    if (numeric <= 0) return invalid('宽高必须大于零')
    const geometry = record(object.geometry)
    if (Array.isArray(geometry.points)) {
      const resized = resizeObject(object,key==='width'?numeric:Number(geometry.width),key==='height'?numeric:Number(geometry.height))
      if (!resized) return invalid('图形尺寸无效')
      object.geometry = resized.geometry
    } else geometry[key] = numeric
  } else if (key === 'fontSize') {
    if (numeric < 1 || numeric > 512) return invalid('字号必须为 1–512')
    record(object.style).fontSize = numeric
  }
  return applied()
}

// A batch action is available only when every selected object is editable.
export function batchTargets(scene: unknown, ids: string[]): SceneRecord[] {
  const objects = record(scene).objects
  if (!Array.isArray(objects) || ids.length < 2) return []
  const selected = new Set(ids)
  const targets = editorObjectsByIds(scene,selected)
  return targets.length === selected.size && withEditorSceneLookup(scene, () =>
    targets.every(item => objectPropertiesEditable(scene,item))) ? targets : []
}
