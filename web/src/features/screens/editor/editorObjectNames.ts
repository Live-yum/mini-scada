import { isRecord, record, typeLabel, type SceneRecord } from './editorSceneModel'

const technicalId = /^(?:[0-9a-f]{16,128}|(?:urn:uuid:)?\{?[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\}?)$/i
const labelKey = (name: string) => name.normalize('NFKC').toLowerCase()
function humanName(value: unknown, id: unknown): string {
  const name = typeof value === 'string' ? value.replace(/\s+/g, ' ').trim() : ''
  const generatedAlias = name === id && /^[a-z][a-z0-9_-]*[-_:][0-9a-f]{16,}$/i.test(name)
  return !name || generatedAlias || technicalId.test(name) ? '' : name
}
function sceneObjects(scene: unknown): SceneRecord[] {
  const values = record(scene).objects
  return Array.isArray(values) ? values.filter(isRecord).filter(o => typeof o.id === 'string' && o.id) : []
}
function defaultName(o: SceneRecord): string {
  const kind = typeLabel(o.type)
  return kind === '未知' || technicalId.test(kind) || kind === o.id ? '图元' : kind
}
// Truncate by code points so numbering cannot split a non-BMP character.
function shortened(text: string, limit: number): string {
  if (text.length <= limit) return text
  const last = text.charCodeAt(limit - 1)
  return text.slice(0, last >= 0xd800 && last <= 0xdbff ? limit - 1 : limit)
}
function makeNumbered(name: string, used: Set<string>, next: Map<string, number>): string {
  const key = labelKey(name)
  for (let n = next.get(key) ?? 2; ; n++) {
    const suffix = ' ' + n
    const candidate = shortened(name, 128 - suffix.length) + suffix
    if (used.has(labelKey(candidate))) continue
    used.add(labelKey(candidate))
    next.set(key, n + 1)
    return candidate
  }
}

// Owner names are reserved before deriving names from geometry or assigning
// duplicate suffixes. Sorting only pending labels keeps numbering independent of
// z-order/filter/tree expansion; document content and object IDs are untouched.
export function objectNames(scene: unknown): ReadonlyMap<string, string> {
  const objects = sceneObjects(scene)
  const used = new Set<string>(), next = new Map<string, number>()
  const result = new Map<string, string>()
  const ids = [...objects].sort((a,b) => String(a.id) < String(b.id) ? -1 : String(a.id) > String(b.id) ? 1 : 0)
  for (const o of ids) {
    const name = humanName(o.name, o.id)
    if (!name || used.has(labelKey(name))) continue
    used.add(labelKey(name))
    result.set(String(o.id), name)
  }
  for (const o of ids) {
    const id = String(o.id)
    if (result.has(id)) continue
    const normal = humanName(o.name, id) || shortened(humanName(record(o.geometry).text, id), 72)
    if (normal) {
      if (used.has(labelKey(normal))) result.set(id, makeNumbered(normal, used, next))
      else { used.add(labelKey(normal)); result.set(id, normal) }
    } else {
      const base = defaultName(o)
      if (!next.has(labelKey(base))) next.set(labelKey(base), 1)
      result.set(id, makeNumbered(base, used, next))
    }
  }
  return result
}

// Persist collision-free explicit renames only. Untouched imported names and
// every relationship continue to use their original stored data.
export function resolveObjectRenames(scene: unknown, proposed: ReadonlyMap<string,string>): ReadonlyMap<string,string> {
  if (!proposed.size) return proposed
  const objects = sceneObjects(scene), current = objectNames(scene)
  const used = new Set<string>()
  for (const [id,name] of current) if (!proposed.has(id)) used.add(labelKey(name))
  // Also reserve explicit duplicate authored names on untouched objects.
  for (const o of objects) {
    if (proposed.has(String(o.id))) continue
    const name=humanName(o.name,o.id)
    if (name) used.add(labelKey(name))
  }
  const result=new Map<string,string>(), next=new Map<string,number>()
  const indexed=new Map(objects.map(o=>[String(o.id),o]))
  for (const [id,value] of proposed) {
    const o=indexed.get(id)
    if (!o) continue
    const name=humanName(value,id)||current.get(id)||defaultName(o)
    if (used.has(labelKey(name))) result.set(id,makeNumbered(name,used,next))
    else {used.add(labelKey(name));result.set(id,name)}
  }
  return result
}
