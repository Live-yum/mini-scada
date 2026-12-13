// The comparator runs only when the operator asks to compare saved versions.
// It compares the stored editable documents, not the filtered runtime projection.
const knownObjectFields = [
  ['geometry', '几何'], ['style', '样式'], ['transform', '位置与变换'],
  ['parentId', '所属组'], ['layerId', '图层'], ['bindings', '数据绑定'],
  ['actions', '动作'], ['visible', '可见性'], ['locked', '锁定'], ['type', '类型'],
] as const
const known = new Set<string>(['id', ...knownObjectFields.map(([key]) => key)])
const documentFields = [
  ['canvas', '画布'], ['layers', '图层'], ['assets', '资源'],
  ['mode', '编辑模式'], ['schemaVersion', '格式版本'],
] as const
const docKeys = new Set<string>(['objects', ...documentFields.map(([key]) => key)])
type RecordJSON = Record<string, unknown>
type SceneComparisonRow = { id: string; kind: 'added' | 'removed' | 'changed'; fields: string[] }

function record(value: unknown): value is RecordJSON {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
function equal(a: unknown, b: unknown): boolean {
  if (a === b) return true
  if (Array.isArray(a) && Array.isArray(b)) {
    return a.length === b.length && a.every((value, i) => equal(value, b[i]))
  }
  if (!record(a) || !record(b)) return false
  const keys = Object.keys(a)
  return keys.length === Object.keys(b).length && keys.every(k => Object.hasOwn(b, k) && equal(a[k], b[k]))
}
function extraChanged(a: RecordJSON, b: RecordJSON, knownKeys: Set<string>): boolean {
  return Object.keys(a).some(k => !knownKeys.has(k) && (!Object.hasOwn(b,k) || !equal(a[k], b[k]))) ||
    Object.keys(b).some(k => !knownKeys.has(k) && !Object.hasOwn(a,k))
}
function readScene(input: unknown): { scene: RecordJSON; objects: Map<string, RecordJSON> } {
  if (!record(input) || !Array.isArray(input.objects)) throw Error('画面版本内容无效')
  const objects=new Map<string, RecordJSON>()
  for (const object of input.objects) {
    if (!record(object) || typeof object.id !== 'string' || !object.id || objects.has(object.id)) {
      throw Error('画面版本存在无效或重复的图元 ID')
    }
    objects.set(object.id, object)
  }
  return { scene: input, objects }
}
export function compareSavedScenes(published: unknown, draft: unknown) {
  const from=readScene(published), to=readScene(draft)
  const counts = {added: 0, removed: 0, changed: 0}
  const rows: SceneComparisonRow[]=[]
  function add(id: string, kind: SceneComparisonRow['kind'], fields: string[] = []) {
    counts[kind]++
    rows.push({id, kind, fields})
  }
  for (const [id, current] of to.objects) {
    const previous=from.objects.get(id)
    if (!previous) { add(id, 'added'); continue }
    const fields: string[]=knownObjectFields.filter(([key]) => !equal(previous[key], current[key])).map(([,label]) => label)
    if (extraChanged(previous, current, known)) fields.push('其他属性')
    if (fields.length) add(id, 'changed', fields)
  }
  for (const id of from.objects.keys()) if (!to.objects.has(id)) add(id, 'removed')
  const documentChanges: string[]=documentFields.filter(([key]) => !equal(from.scene[key], to.scene[key])).map(([,label]) => label)
  if (extraChanged(from.scene, to.scene, docKeys)) documentChanges.push('其他画面属性')
  // Insertion or deletion by itself is not a reorder; test the common IDs.
  const orderA=[...from.objects.keys()].filter(id => to.objects.has(id))
  const orderB=[...to.objects.keys()].filter(id => from.objects.has(id))
  if (!equal(orderA, orderB)) documentChanges.push('图元顺序')
  return {counts, rows, documentChanges}
}
