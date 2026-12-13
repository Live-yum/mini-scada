// Keep the direct editor/validation entry point on the same parser and
// fail-open evaluation as the compiled published scene.
import {compileVisibilityBinding,evaluateVisibilityBinding,type VisibilityResult} from './visibilityBinding'

type SceneRecord = Record<string, unknown>
interface SceneSample { value: unknown; quality: string }
type SceneSamples = Record<string, SceneSample>
const isRecord = (value: unknown): value is SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value)

export function runtimeVisibility(binding: SceneRecord, samples: SceneSamples): VisibilityResult {
  return evaluateVisibilityBinding(compileVisibilityBinding(binding),samples)
}

// 图元的可见状态受每个祖先约束。任一相关绑定不可靠/不受支持时，宁可保持可见并告警，
// 也不把可能重要的设备藏在不确定的数据后面。
export function runtimeVisibilityChain(objects: SceneRecord[], samples: SceneSamples): VisibilityResult {
  let hidden = false
  const issues = new Set<string>()
  for (const object of objects) {
    const bindings = Array.isArray(object.bindings) ? object.bindings : []
    const visibility = bindings.filter((b): b is SceneRecord => isRecord(b) && b.property === "visible")
    if (visibility.length > 1) { issues.add("存在重复的可见性绑定"); continue }
    if (visibility.length === 1) {
      const result = runtimeVisibility(visibility[0], samples)
      if (result.issue) issues.add(result.issue)
      else if (!result.visible) hidden = true
    }
  }
  return { visible: issues.size > 0 || !hidden, issue: [...issues].join("、") }
}
