// 把内容寻址的图片元数据插入 Scene JSON。该辅助函数是纯函数且防御式：
// 非法图片元数据或场景会被整体拒绝，而不是产出半合法的草稿。
// 上传文件本身存放在画面静态资源根目录。
import type { SceneRecord } from './editorSceneModel'

const hashPattern = /^[0-9a-f]{64}$/

export function insertImageObject(scene: unknown, meta: unknown, layerId: string = ""): { scene: SceneRecord; objectId: string } | null {
  if (!scene || typeof scene !== "object" || Array.isArray(scene)) return null
  const source = scene as SceneRecord
  if (!Array.isArray(source.objects) || !Array.isArray(source.layers) || source.layers.length === 0) return null
  if (!meta || typeof meta !== "object" || Array.isArray(meta)) return null
  const m = meta as SceneRecord
  const hash = m.hash, mime = m.mime, size = m.size, width = m.width, height = m.height
  if (typeof hash !== "string" || !hashPattern.test(hash)) return null
  if (mime !== "image/png" && mime !== "image/jpeg") return null
  if (!Number.isSafeInteger(size) || (size as number) <= 0) return null
  if (!Number.isSafeInteger(width) || !Number.isSafeInteger(height) || (width as number) <= 0 || (height as number) <= 0) return null
  if ((width as number) > 100000 || (height as number) > 100000 || (width as number) * (height as number) > 16000000) return null
  if ((source.objects as unknown[]).length >= 2000) return null
  const layers = source.layers as unknown[]
  const firstLayer = layers[0] as SceneRecord | undefined
  const selectedLayer = typeof layerId === "string" && layers.some(layer => layer && typeof layer === "object" && (layer as SceneRecord).id === layerId) ? layerId : (typeof firstLayer?.id === "string" ? firstLayer.id : "")
  if (!selectedLayer) return null
  let clone: unknown
  try { clone = JSON.parse(JSON.stringify(scene)) } catch { return null }
  if (!clone || typeof clone !== "object" || !Array.isArray((clone as SceneRecord).objects) || !Array.isArray((clone as SceneRecord).layers)) return null
  const copy = clone as SceneRecord
  if (copy.assets === undefined) copy.assets = []
  if (!Array.isArray(copy.assets) || copy.assets.length > 32) return null
  const existing = (copy.assets as unknown[]).find(asset => asset && (asset as SceneRecord).hash === hash)
  if (existing) {
    if ((existing as SceneRecord).mime !== mime || (existing as SceneRecord).kind !== "image") return null
  } else {
    (copy.assets as unknown[]).push({ hash, mime, kind: "image" })
  }
  const base = "image-" + hash.slice(0, 12)
  let objectId = base
  for (let suffix = 2; (copy.objects as unknown[]).some(object => object && (object as SceneRecord).id === objectId); suffix++) {
    if (suffix > 100) return null
    objectId = base + "-" + suffix
  }
  ;(copy.objects as unknown[]).push({
    id: objectId,
    type: "image",
    layerId: selectedLayer,
    z: (copy.objects as unknown[]).length,
    transform: [1, 0, 0, 1, 30, 30],
    geometry: { assetHash: hash, width, height },
    style: {},
    bindings: [],
    actions: [],
  })
  return { scene: copy, objectId }
}
