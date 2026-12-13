// 只有不可变、通过版本授权的本地图片资源才会交给 Leafer 渲染。
const HASH = /^[0-9a-f]{64}$/, ID = /^[0-9a-f]{32}$/, SLUG = /^[a-z0-9][a-z0-9-]{0,79}$/
const MAX_IMAGE = 50 * 1024 * 1024, MAX_TOTAL = 128 * 1024 * 1024, MAX_IMAGES = 32
// 压缩字节数不能约束解码后的位图内存：创建 Image/对象 URL 之前先校验尺寸，
// 并对全部保留图片共享同一像素预算。
const MAX_PIXELS = 16000000, MAX_TOTAL_PIXELS = 32000000, IMAGE_TIMEOUT = 15000

// 画面资源作用域：草稿/运行态使用画面 ID 或 slug，暂存预览用暂存画面 ID（key）
// 与批次 ID（version）。
export type AssetScope = { kind: 'draft' | 'runtime' | 'stage'; key: string; version: string }

// 图片资源加载器依赖的可替换实现（测试可注入假 fetch/解码器，生产留空即用浏览器 API）。
export interface ImageAssetsOptions {
  fetcher?: (path: string, init: RequestInit) => Promise<Response>
  createURL?: (blob: Blob) => string
  revokeURL?: (url: string) => void
  decode?: (url: string, signal: AbortSignal) => Promise<unknown>
  digest?: (bytes: Uint8Array) => Promise<ArrayBuffer>
  timeoutMs?: number
}

// 生成资源 URL：作用域、版本与内容哈希任一不合法都返回空串，绝不拼接外部可控路径。
export function assetURL(scope: AssetScope | undefined, hash: string): string {
  if (!scope || !ID.test(scope.version || '') || !HASH.test(hash || '')) return ''
  if (scope.kind === 'draft' && ID.test(scope.key || '')) return `/api/v1/screens/${scope.key}/assets/${hash}?version=${scope.version}`
  if (scope.kind === 'runtime' && SLUG.test(scope.key || '')) return `/api/v1/runtime/${scope.key}/assets/${hash}?version=${scope.version}`
  if (scope.kind === 'stage' && ID.test(scope.key || '')) return `/api/v1/imports/${scope.version}/screens/${scope.key}/assets/${hash}`
  return ''
}

// 从 PNG/JPEG 头解析像素尺寸：不依赖 DOM 解码，能在创建 Image 之前拒绝超大图或伪造头。
function imagePixels(bytes: Uint8Array, type: string): number {
  const u16 = (i: number): number => bytes[i] * 256 + bytes[i + 1]
  const u32 = (i: number): number => bytes[i] * 16777216 + bytes[i + 1] * 65536 + bytes[i + 2] * 256 + bytes[i + 3]
  let width = 0, height = 0
  if (type === 'image/png') {
    if (bytes.length < 24 || ![137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82].every((v, i) => bytes[i] === v)) throw Error('invalid PNG header')
    width = u32(16); height = u32(20)
  } else if (type === 'image/jpeg') {
    if (bytes.length < 4 || bytes[0] !== 255 || bytes[1] !== 216) throw Error('invalid JPEG header')
    let i = 2
    while (i < bytes.length) {
      if (bytes[i++] !== 255) throw Error('invalid JPEG marker')
      while (i < bytes.length && bytes[i] === 255) i++
      // 越界读取等价于 undefined：与照片尾部扫描按尾随标记结束的语义一致。
      const marker: number | undefined = bytes[i]
      i++
      if (marker === 0xda || marker === 0xd9 || marker === undefined) break
      if (marker === 0x01 || (marker >= 0xd0 && marker <= 0xd8)) continue
      if (i + 2 > bytes.length) break
      const length = u16(i)
      if (length < 2 || i + length > bytes.length) break
      if ([0xc0, 0xc1, 0xc2, 0xc3, 0xc5, 0xc6, 0xc7, 0xc9, 0xca, 0xcb, 0xcd, 0xce, 0xcf].includes(marker)) {
        if (length < 8) break
        height = u16(i + 3); width = u16(i + 5); break
      }
      i += length
    }
  } else throw Error('invalid MIME')
  const pixels = width * height
  if (!width || !height || pixels > MAX_PIXELS) throw Error('image pixel limit exceeded')
  return pixels
}

// 可中止的 Promise：信号已中止时立即拒绝，否则在 Promise 完成/失败/中止时移除外层监听。
function abortable<T>(promise: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) return Promise.reject(Error('image request aborted'))
  return new Promise<T>((resolve, reject) => {
    const abort = (): void => { signal.removeEventListener('abort', abort); reject(Error('image request aborted')) }
    signal.addEventListener('abort', abort, { once: true })
    Promise.resolve(promise).then(value => { signal.removeEventListener('abort', abort); resolve(value) }, (error: unknown) => { signal.removeEventListener('abort', abort); reject(error) })
  })
}

// 有界读取响应体：优先校验 content-length，读到流中超过上限立即失败，避免无界缓冲。
async function readBounded(response: Response, limit: number, signal: AbortSignal): Promise<Uint8Array> {
  const length = response.headers.get('content-length')
  if (length !== null && (!/^\d+$/.test(length) || Number(length) > limit)) throw Error('image too large')
  if (!response.body) throw Error('stream unavailable')
  const reader = response.body.getReader(), chunks: Uint8Array[] = []
  let size = 0
  try {
    while (true) {
      const { done, value } = await abortable(reader.read(), signal)
      if (done) break
      size += value.byteLength
      if (size > limit) throw Error('image too large')
      chunks.push(value)
    }
  } catch (error) {
    void reader.cancel().catch(() => {})
    throw error
  } finally {
    try { reader.releaseLock() } catch { /* 已释放 */ }
  }
  const bytes = new Uint8Array(size)
  let offset = 0
  for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength }
  return bytes
}

// 解码对象 URL：超时或中止时以同一错误结束，并移除图片事件句柄，避免泄漏。
function decode(url: string, signal: AbortSignal): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    const img = new Image()
    let timer = 0
    const finish = (ok: boolean): void => {
      clearTimeout(timer)
      img.onload = null
      img.onerror = null
      signal.removeEventListener('abort', abort)
      if (ok) resolve()
      else reject(Error('image decode failed'))
    }
    const abort = (): void => finish(false)
    timer = setTimeout(abort, 15000)
    if (signal.aborted) { finish(false); return }
    signal.addEventListener('abort', abort, { once: true })
    img.onload = () => finish(true)
    img.onerror = () => finish(false)
    img.src = url
  })
}

// 图片资源管理器：按作用域增量加载图片，版本切换/清理时中止旧请求并撤销对象 URL，
// 任何校验失败都只标记 missing，不影响其余图片与画面渲染。
export function createImageAssets(onChange: (urls: Record<string, string>, missing: boolean, failure?: 'digest-unavailable') => void, options: ImageAssetsOptions = {}): { start: (scope: AssetScope | undefined, hashes: string[]) => Promise<void>; clear: () => void } {
  const fetcher = options.fetcher || fetch, createURL = options.createURL || ((blob: Blob) => URL.createObjectURL(blob)), revokeURL = options.revokeURL || ((url: string) => URL.revokeObjectURL(url)), decodeImage = options.decode || decode
  const subtle = globalThis.crypto?.subtle
  const digest = options.digest ?? (typeof subtle?.digest === 'function' ? (bytes: Uint8Array) => subtle.digest('SHA-256', bytes) : undefined)
  let generation = 0, controller: AbortController | undefined, urls: Record<string, string> = {}, missing = false
  const costs = new Map<string,{bytes:number;pixels:number}>()
  let scopeKey = ''
  function evict(hash:string) {
    revokeURL(urls[hash])
    delete urls[hash]
    costs.delete(hash)
  }
  function clear(): void {
    generation++
    controller?.abort()
    controller = undefined
    for (const hash of Object.keys(urls)) evict(hash)
    scopeKey = ''
    missing = false
  }
  async function start(scope: AssetScope | undefined, hashes: string[]): Promise<void> {
    const nextKey = JSON.stringify([scope?.kind,scope?.key,scope?.version])
    // Completed content-addressed decodes are reusable only in the exact same
    // authorized version. In-flight work is always superseded by a new request.
    if (nextKey !== scopeKey) clear()
    else { generation++; controller?.abort() }
    scopeKey = nextKey
    const current = generation
    controller = new AbortController()
    const signal = controller.signal
    const unique = [...new Set(hashes)], chosen = unique.slice(0, MAX_IMAGES)
    const keep = new Set(chosen)
    for (const hash of costs.keys()) if (!keep.has(hash)) evict(hash)
    missing = unique.length > chosen.length
    if (!digest) {
      // Never download or create a URL for an image this browser cannot verify.
      const needsVerification = chosen.some(hash => !!assetURL(scope, hash))
      onChange({ ...urls }, missing || costs.size < unique.length, needsVerification ? 'digest-unavailable' : undefined)
      return
    }
    onChange({ ...urls }, missing || costs.size < unique.length)
    let total = 0, totalPixels = 0
    for (const cost of costs.values()) { total += cost.bytes; totalPixels += cost.pixels }
    for (const hash of chosen) {
      if (current !== generation) return
      if (costs.has(hash)) continue
      const path = assetURL(scope, hash)
      if (!path) { missing = true; continue }
      let objectURL = ''
      const request = new AbortController(), cancel = (): void => request.abort(), timer = setTimeout(cancel, options.timeoutMs || IMAGE_TIMEOUT)
      signal.addEventListener('abort', cancel, { once: true })
      try {
        const response = await abortable(fetcher(path, { signal: request.signal, cache: 'no-store', credentials: 'same-origin', redirect: 'error' }), request.signal)
        if (current !== generation) return
        if (!response.ok) throw Error('asset unavailable')
        const type = (response.headers.get('content-type') || '').split(';')[0].trim().toLowerCase()
        if (type !== 'image/png' && type !== 'image/jpeg') throw Error('invalid MIME')
        const bytes = await readBounded(response, Math.min(MAX_IMAGE, MAX_TOTAL - total), request.signal)
        if (current !== generation) return
        const pixels = imagePixels(bytes, type)
        if (totalPixels + pixels > MAX_TOTAL_PIXELS) throw Error('image pixel budget exceeded')
        const actual = [...new Uint8Array(await abortable(digest(bytes), request.signal))].map(v => v.toString(16).padStart(2, '0')).join('')
        if (current !== generation) return
        if (actual !== hash) throw Error('hash mismatch')
        objectURL = createURL(new Blob([bytes], { type }))
        await abortable(decodeImage(objectURL, request.signal), request.signal)
        if (current !== generation) { revokeURL(objectURL); return }
        costs.set(hash,{bytes:bytes.byteLength,pixels})
        total += bytes.byteLength; totalPixels += pixels; urls[hash] = objectURL; objectURL = ''
      } catch {
        if (objectURL) revokeURL(objectURL)
        if (current !== generation) return
        missing = true
      } finally { clearTimeout(timer); signal.removeEventListener('abort', cancel) }
      onChange({ ...urls }, missing || Object.keys(urls).length < unique.length)
    }
  }
  return { start, clear }
}
