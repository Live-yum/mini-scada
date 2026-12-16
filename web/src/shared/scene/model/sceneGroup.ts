import { SCENE_OBJECT_LIMIT } from './sceneLimits'
// 组合辅助函数在原父级下添加单位变换容器，子图元保留本地及世界坐标。
// 运行态 sceneModel 会逐级合成父矩阵，所以从 JSON 移动这样的组合仍能整体移动子图元；
// 编辑器只在该组合保持单位变换时开放子图元编辑。
import { composeWorldMatrix, validMatrix } from './sceneMatrix'
type SceneRecord = Record<string, unknown>

const isRecord = (value: unknown): value is SceneRecord => value !== null && typeof value === 'object' && !Array.isArray(value)
const identity = (matrix: unknown): boolean => Array.isArray(matrix) && matrix.length === 6 && matrix[0] === 1 && matrix[1] === 0 && matrix[2] === 0 && matrix[3] === 1 && matrix[4] === 0 && matrix[5] === 0
const objectsOf = (scene: SceneRecord): unknown[] => scene.objects as unknown[]
const layersOf = (scene: SceneRecord): unknown[] => scene.layers as unknown[]

// 缺省、null 和空字符串是旧文档兼容的根路径；其他非字符串不是合法父级。
function parentKey(value: unknown): string | null | undefined {
  if (value == null || value === '') return null
  return typeof value === 'string' ? value : undefined
}

// 在同一图层和直接父级下组合兄弟节点，组和叶均可。失败不改输入。
export function groupObjects(scene: unknown, ids: unknown, groupId: string): { scene: SceneRecord; groupId: string } | null {
  if (!scene || typeof scene !== 'object' || Array.isArray(scene)) return null
  const source = scene as SceneRecord
  if (!Array.isArray(source.objects) || !Array.isArray(source.layers) || source.layers.length === 0) return null
  if (typeof groupId !== 'string' || !/^group-[0-9a-z-]{8,80}$/.test(groupId)) return null
  if (!Array.isArray(ids)) return null
  if (!ids.every(id => typeof id === 'string' && id)) return null
  const wanted = new Set<string>(ids)
  if (wanted.size < 2 || wanted.size !== ids.length) return null
  const byId = new Map<string,SceneRecord>()
  for (const object of objectsOf(source)) {
    if (!isRecord(object) || typeof object.id !== 'string') continue
    // Do not rewire an ambiguous tree, even if the duplicate is not selected.
    if (byId.has(object.id)) return null
    byId.set(object.id,object)
  }
  if (byId.has(groupId)) return null
  const first = byId.get(ids[0])
  if (!first) return null
  const layerId = first.layerId
  const commonParent = parentKey(first.parentId)
  const layer = layersOf(source).find(item => isRecord(item) && item.id === layerId)
  if (commonParent === undefined || !isRecord(layer) || layer.locked === true || layer.visible === false) return null
  for (const id of wanted) {
    const object = byId.get(id)
    if (!object || object.layerId !== layerId || parentKey(object.parentId) !== commonParent || object.locked === true || !validMatrix(object.transform)) return null
  }
  const seen = new Set(wanted)
  for (let id = commonParent; id !== null;) {
    if (seen.has(id)) return null
    seen.add(id)
    const parent = byId.get(id)
    if (!parent || parent.type !== 'group' || parent.layerId !== layerId || parent.locked === true || parent.visible === false || !validMatrix(parent.transform)) return null
    const next = parentKey(parent.parentId)
    if (next === undefined) return null
    id = next
  }
  // Grouping obeys the shared Scene object ceiling. It creates one record and
  // only replaces the selected leaves, so large imported drawings do not
  // require a whole-scene JSON clone or a smaller, editor-only limit.
  const previous = objectsOf(source)
  if (previous.length >= SCENE_OBJECT_LIMIT) return null
  let maxZ = 0
  const objects = previous.map(object => {
    if (isRecord(object) && typeof object.z === 'number' && Number.isFinite(object.z) && object.z > maxZ) maxZ = object.z
    return isRecord(object) && wanted.has(String(object.id)) ? { ...object, parentId: groupId } : object
  })
  objects.push({
    id: groupId,
    ...(commonParent === null ? {} : {parentId:commonParent}),
    type: 'group',
    layerId,
    z: maxZ + 1,
    transform: [1, 0, 0, 1, 0, 0],
    geometry: { width: 0, height: 0 },
    style: {},
    bindings: [],
    actions: [],
  })
  return { scene: { ...source, objects }, groupId }
}

type UngroupPlan = { issue: string; group?: SceneRecord; children?: SceneRecord[] }

function opacityOf(object: SceneRecord): number | null {
  if (!isRecord(object.style)) return null
  const opacity = object.style.opacity
  return opacity === undefined ? 1 : typeof opacity === 'number' && Number.isFinite(opacity) && opacity >= 0 && opacity <= 1 ? opacity : null
}

// 解组是结构操作。无法保留的组合绑定/动作、未知组合样式和锁定状态必须先报错，
// 不能删掉容器后把它们悄悄丢弃。所有检查完成后才返回新文档。
function planUngroup(scene: unknown, groupId: string): UngroupPlan {
  if (!isRecord(scene) || !Array.isArray(scene.objects) || !Array.isArray(scene.layers)) return { issue: '画面结构无效' }
  const objects = scene.objects.filter(isRecord), layers = scene.layers.filter(isRecord)
  const group = objects.find(object => object.id === groupId)
  if (!group || group.type !== 'group') return { issue: '组合不存在' }
  const children = objects.filter(object => object.parentId === groupId)
  if (!children.length) return { issue: '组合没有子图元' }
  let ancestor: SceneRecord | undefined = group
  const visited = new Set<unknown>()
  while (ancestor) {
    if (visited.has(ancestor.id)) return { issue: '组合父级存在循环' }
    visited.add(ancestor.id)
    const layer = layers.find(layer => layer.id === ancestor!.layerId)
    if (!layer || !validMatrix(ancestor.transform)) return { issue: '组合图层或变换无效' }
    if (ancestor.locked === true || layer.locked === true) return { issue: '组合或父级图层已锁定，请先解锁' }
    if (layer.visible === false) return { issue: '组合或父级图层已隐藏，请先显示' }
    const parentId: unknown = ancestor.parentId
    if (parentId === undefined || parentId === null || parentId === '') break
    ancestor = objects.find(object => object.id === parentId)
    if (!ancestor || ancestor.type !== 'group') return { issue: '组合父级缺失或类型无效' }
  }
  for (const key of ['bindings', 'actions']) {
    const entries = group[key]
    if (entries != null && (!Array.isArray(entries) || entries.length > 0)) return { issue: '组合带有绑定或动作，解组会改变运行语义；请先单独处理' }
  }
  const opacity = opacityOf(group)
  if (opacity === null || (group.visible !== undefined && typeof group.visible !== 'boolean')) return { issue: '组合可见性或透明度无效' }
  if (Object.keys(group.style as SceneRecord).some(key => key !== 'opacity')) return { issue: '组合包含尚不支持解组的样式，请先核对其子图元效果' }
  const released: SceneRecord[] = []
  for (const child of children) {
    const layer = layers.find(layer => layer.id === child.layerId)
    if (!layer || child.layerId !== group.layerId) return { issue: '组合和子图元分属不同图层，无法安全解除图层继承' }
    if (child.locked === true || layer.locked === true) return { issue: '组合包含锁定图元，请先解锁' }
    const transform = composeWorldMatrix(child.transform, [group.transform])
    if (!transform) return { issue: '解组后的变换无效或超出范围' }
    const childOpacity = opacityOf(child)
    if (childOpacity === null || (child.visible !== undefined && typeof child.visible !== 'boolean')) return { issue: '子图元可见性或透明度无效' }
    const copy: SceneRecord = { ...child, transform }
    if (group.parentId !== undefined && group.parentId !== null && group.parentId !== '') copy.parentId = group.parentId
    else delete copy.parentId
    if (group.visible === false) copy.visible = false
    if (opacity !== 1) copy.style = { ...(child.style as SceneRecord), opacity: opacity * childOpacity }
    released.push(copy)
  }
  return { issue: '', group, children: released }
}

export function ungroupIssue(scene: unknown, groupId: string): string {
  return planUngroup(scene, groupId).issue
}

// 子矩阵先乘被移除的组合矩阵，再接回原祖父级；保留世界坐标、显隐、透明度、
// 对象 ID 和子对象动态。嵌套组的后代无需逐个改写，避免重复应用变换。
export function ungroupObject(scene: unknown, groupId: string): { scene: SceneRecord; childIds: string[] } | null {
  const plan = planUngroup(scene, groupId)
  if (plan.issue || !plan.children || !isRecord(scene)) return null
  const replacements = new Map(plan.children.map(child => [child.id, child]))
  const objects = objectsOf(scene).filter(object => !(isRecord(object) && object.id === groupId))
    .map(object => isRecord(object) ? replacements.get(object.id) ?? object : object)
  return { scene: { ...scene, objects }, childIds: plan.children.map(child => child.id as string) }
}

// 只有“单位变换、无父组”的 group 才允许编辑器把子图元坐标当作世界坐标处理。
export function groupParentIdentity(scene: unknown, parentId: string): boolean {
  if (!scene || typeof scene !== 'object' || !Array.isArray((scene as SceneRecord).objects) || typeof parentId !== 'string') return false
  const parent = objectsOf(scene as SceneRecord).find((object): object is SceneRecord => isRecord(object) && object.id === parentId)
  return !!parent && parent.type === 'group' && identity(parent.transform) && parent.parentId === undefined
}
