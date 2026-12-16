import { SCENE_OBJECT_LIMIT } from '../../../shared/scene/model/sceneLimits'
import { editableGroupSubtree, objectEditable, objectWorldMatrix, parentChain, withEditorSceneLookup } from './editorCapabilities'
import { validMatrix } from '../../../shared/scene/model/sceneMatrix'
import type { SceneRecord } from './editorSceneModel'

export const EDITOR_CLIPBOARD_FORMAT = 'mini-scada-editor-clipboard-v1'
const MAX_ITEMS = 100
const MAX_BYTES = 4 * 1024 * 1024
const isRecord = (value: unknown): value is SceneRecord => !!value && typeof value === 'object' && !Array.isArray(value)
const num = (value: unknown): number => typeof value === 'number' && Number.isFinite(value) ? value : 0
const identityValues = [1,0,0,1,0,0] as const
const identity = (value: unknown) => validMatrix(value) && value.every((n,i) => n === identityValues[i])
type Failure = { ok: false; error: string }
interface Clipboard { format: string; screenId: string; objects: SceneRecord[] }

function readClipboard(snapshot: unknown): Clipboard | null {
  if (typeof snapshot !== 'string' || !snapshot || snapshot.length > MAX_BYTES) return null
  let parsed: unknown
  try { parsed = JSON.parse(snapshot) } catch { return null }
  if (!isRecord(parsed) || parsed.format !== EDITOR_CLIPBOARD_FORMAT || typeof parsed.screenId !== 'string'
    || !Array.isArray(parsed.objects) || !parsed.objects.length || parsed.objects.length > MAX_ITEMS) return null
  const byId = new Map<string,SceneRecord>()
  for (const object of parsed.objects) {
    if (!isRecord(object) || typeof object.id !== 'string' || !object.id || byId.has(object.id)
      || !validMatrix(object.transform) || !isRecord(object.geometry) || !isRecord(object.style)
      || typeof object.layerId !== 'string' || !object.layerId || (object.parentId != null && typeof object.parentId !== 'string')
      || !['rect', 'ellipse', 'text', 'polyline', 'image','group'].includes(String(object.type))
      || (object.type==='group'&&!identity(object.transform))
      || (object.bindings != null && (!Array.isArray(object.bindings) || object.bindings.length > 0))
      || (object.actions != null && (!Array.isArray(object.actions) || object.actions.length > 0))) return null
    byId.set(object.id,object)
  }
  for(const object of byId.values()){
    let current=object
    const seen=new Set<unknown>([object.id])
    while(current.parentId!=null){
      const parent=byId.get(String(current.parentId))
      if(!parent||parent.type!=='group'||parent.layerId!==object.layerId||seen.has(parent.id))return null
      seen.add(parent.id)
      current=parent
    }
  }
  return parsed as unknown as Clipboard
}

export function editorClipboardSize(snapshot: unknown): number {
  return readClipboard(snapshot)?.objects.length ?? 0
}

// Clipboard roots are detached snapshots. Preserve links within a selected group
// as clipboard-local IDs; fold only known presentation inherited from outside it.
// A mixed unsafe selection fails as a whole, rather than silently omitting objects.
export function createEditorClipboard(scene: unknown, selectedIds: string[], screenId = ''):
  { ok: true; snapshot: string; count: number } | Failure {
  if (!isRecord(scene) || !Array.isArray(scene.objects) || !Array.isArray(scene.layers)) return { ok: false, error: '画面结构无效，无法复制' }
  const wanted = new Set(selectedIds)
  if (!wanted.size || wanted.size > MAX_ITEMS) return { ok: false, error: '每次请选择 1–100 个可编辑图元复制' }
  const selected = scene.objects.filter((object): object is SceneRecord => isRecord(object) && wanted.has(String(object.id)))
  if (selected.length !== wanted.size) return { ok: false, error: '所选图元已发生变化，请重新选择' }
  const layers = new Map(scene.layers.filter(isRecord).map((layer, index) => [layer.id, index]))
  selected.sort((a, b) => (layers.get(a.layerId) ?? 0) - (layers.get(b.layerId) ?? 0) || num(a.z) - num(b.z))
  return withEditorSceneLookup(scene, () => {
    const nested = new Map<string,SceneRecord>()
    const internal = new Set<string>()
    for(const group of selected.filter(o=>o.type==='group')){
      const tree=editableGroupSubtree(scene,group)
      if(!tree||tree.some(object=>object.pipeTopology))return {ok:false,error:'组合包含只读图元、变换或已连接管道；复制未执行'}
      for(const member of tree){
        nested.set(String(member.id),member)
        if(member!==group)internal.add(String(member.id))
      }
    }
    for(const object of selected)nested.set(String(object.id),object)
    if(nested.size>MAX_ITEMS)return {ok:false,error:'组合子树超过 100 个图元；复制未执行'}
    const ordered=[...nested.values()].sort((a,b)=>(layers.get(a.layerId)??0)-(layers.get(b.layerId)??0)||num(a.z)-num(b.z))
    const objects: SceneRecord[] = []
    for (const object of ordered) {
      if ((object.type!=='group'&&!objectEditable(scene, object))||!isRecord(object.style)) return { ok: false, error: '所选图元包含只读、锁定、组合或带动态的对象；复制未执行' }
      const ancestors = parentChain(scene, object)
      const transform = internal.has(String(object.id))?object.transform:objectWorldMatrix(scene, object)
      if (!ancestors.ok || !validMatrix(transform)) return { ok: false, error: '所选图元的父级或变换无效；复制未执行' }
      const clone = JSON.parse(JSON.stringify(object)) as SceneRecord
      clone.transform = [...transform]
      if(!internal.has(String(object.id)))delete clone.parentId
      // A pasted pipe is a free polyline, not a connection to the source device.
      delete clone.pipeTopology
      let opacity = isRecord(clone.style) && clone.style.opacity !== undefined ? clone.style.opacity : 1
      if (typeof opacity !== 'number' || !Number.isFinite(opacity) || opacity < 0 || opacity > 1) return { ok: false, error: '图元透明度无效；复制未执行' }
      let inheritedOpacity = false
      for (const parent of clone.parentId==null?ancestors.chain:[]) {
        if (['bindings', 'actions'].some(key => parent[key] != null && (!Array.isArray(parent[key]) || (parent[key] as unknown[]).length > 0))) {
          return { ok: false, error: '父组包含绑定或动作，无法安全复制为独立图元；请先处理父组动态' }
        }
        if (!isRecord(parent.style) || Object.keys(parent.style).some(key => key !== 'opacity')) return { ok: false, error: '父组包含尚不支持复制的样式；复制未执行' }
        const parentOpacity = parent.style.opacity ?? 1
        if (typeof parentOpacity !== 'number' || !Number.isFinite(parentOpacity) || parentOpacity < 0 || parentOpacity > 1) return { ok: false, error: '父组透明度无效；复制未执行' }
        if (parent.visible !== undefined && typeof parent.visible !== 'boolean') return { ok: false, error: '父组可见性无效；复制未执行' }
        opacity *= parentOpacity
        inheritedOpacity ||= parentOpacity !== 1
        if (parent.visible === false) clone.visible = false
      }
      if (inheritedOpacity) clone.style = { ...(clone.style as SceneRecord), opacity }
      objects.push(clone)
    }
    const snapshot = JSON.stringify({ format: EDITOR_CLIPBOARD_FORMAT, screenId, objects })
    if (snapshot.length > MAX_BYTES) return { ok: false, error: '选中图元超过剪贴板容量，请减少选择数量' }
    return { ok: true, snapshot, count: objects.length }
  })
}

// Target document references are checked before any object is appended. Across
// drawings, vector objects use the first editable target layer. Images must
// already be declared in the target drawing so its scoped asset URL can load them.
type IdAllocation = string[] | ((count:number)=>string[])

export function planEditorClipboardPaste(scene: unknown, snapshot: unknown, allocation: IdAllocation, screenId = '', offset = 12):
  { ok: true; objects: SceneRecord[]; objectIds: string[] } | Failure {
  const clipboard = readClipboard(snapshot)
  if (!clipboard || !isRecord(scene) || !Array.isArray(scene.objects) || !Array.isArray(scene.layers)) return { ok: false, error: '剪贴板或目标画面无效，粘贴未执行' }
  const newIds = typeof allocation === 'function' ? allocation(clipboard.objects.length) : allocation
  const allocated = new Set(newIds)
  if (newIds.length !== clipboard.objects.length || allocated.size !== newIds.length
    || newIds.some(id => typeof id !== 'string' || !id || id.length > 256)
    || scene.objects.some(object => isRecord(object) && allocated.has(String(object.id)))) return { ok: false, error: '图元 ID 冲突，粘贴未执行' }
  if (scene.objects.length + clipboard.objects.length > SCENE_OBJECT_LIMIT) return { ok: false, error: `粘贴后将超过 ${SCENE_OBJECT_LIMIT} 个图元，请减少图元数量` }
  if (!Number.isFinite(offset)) return { ok: false, error: '粘贴偏移无效' }
  const layers = scene.layers.filter((layer): layer is SceneRecord => isRecord(layer) && typeof layer.id === 'string' && !!layer.id && layer.visible !== false && layer.locked !== true)
  if (!layers.length) return { ok: false, error: '目标画面没有可编辑图层，粘贴未执行' }
  const assets = Array.isArray(scene.assets) ? scene.assets.filter(isRecord) : []
  const sameScreen = !!screenId && clipboard.screenId === screenId
  const reboundIds=new Map(clipboard.objects.map((object,index)=>[String(object.id),newIds[index]]))
  let z = scene.objects.reduce((highest: number, object) => isRecord(object) ? Math.max(highest, num(object.z)) : highest, 0)
  const objects: SceneRecord[] = []
  for (let index = 0; index < clipboard.objects.length; index++) {
    const object = clipboard.objects[index]
    if (object.type === 'image') {
      const hash = (object.geometry as SceneRecord).assetHash
      if (!assets.some(asset => asset.hash === hash && asset.kind === 'image' && ['image/png', 'image/jpeg'].includes(String(asset.mime)))) {
        return { ok: false, error: '目标画面尚未引用所复制的图片资源，请先将图片添加到目标画面后重试；粘贴未执行' }
      }
    }
    const layer = sameScreen ? layers.find(layer => layer.id === object.layerId) ?? layers[0] : layers[0]
    const transform = [...object.transform as number[]]
    // Author groups stay identity transforms, so copied descendants stay editable.
    if(object.type!=='group'){transform[4] += offset; transform[5] += offset}
    if (!validMatrix(transform)) return { ok: false, error: '粘贴后图元坐标超出范围，粘贴未执行' }
    const copy:SceneRecord = { ...object, id: newIds[index], layerId: layer.id, z: ++z, transform }
    if(object.parentId!=null)copy.parentId=reboundIds.get(String(object.parentId))
    delete copy.pipeTopology
    objects.push(copy)
  }
  return { ok: true, objects, objectIds: [...newIds] }
}

export function pasteEditorClipboard(scene: unknown, snapshot: unknown, newIds: string[], screenId = '', offset = 12):
  { ok: true; scene: SceneRecord; objectIds: string[] } | Failure {
  const plan=planEditorClipboardPaste(scene,snapshot,newIds,screenId,offset)
  if(!plan.ok)return plan
  const target=scene as SceneRecord & {objects:unknown[]}
  return {ok:true,scene:{...target,objects:[...target.objects,...plan.objects]},objectIds:plan.objectIds}
}
