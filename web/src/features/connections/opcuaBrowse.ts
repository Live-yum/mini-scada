// 把浏览到的 OPC UA 节点转成测点草稿的助手。映射保持确定性且可在无浏览器环境下测试；
// UI 只执行操作员明确选择后的创建请求。
const STANDARD_URI = 'http://opcfoundation.org/UA/'
const TYPES = new Set(['bool', 'int32', 'int64', 'float32', 'float64', 'text'])
const CODE = /[^A-Za-z0-9_.-]+/g

export interface PointDraftSource { namespaceUri: string; identifier: string }
export interface PointDraft {
  code: string
  name: string
  type: string
  source: PointDraftSource
  scanMs: number
  historyMode: string
  historyMs: number
}

export function sanitizePointCode(value: unknown, fallback = 'point'): string {
  const base = String(value ?? '').replace(CODE, '_').replace(/^_+|_+$/g, '').slice(0, 100)
  return base || fallback
}

export function uniquePointCode(value: unknown, used: Set<string> | string[]): string {
  const base = sanitizePointCode(value)
  const seen = used instanceof Set ? used : new Set<string>(Array.isArray(used) ? used : [])
  if (!seen.has(base)) {
    seen.add(base)
    return base
  }
  for (let i = 2; i < 10000; i++) {
    const candidate = (base.slice(0, 95) + '_' + i)
    if (!seen.has(candidate)) {
      seen.add(candidate)
      return candidate
    }
  }
  return base.slice(0, 90) + '_' + Date.now()
}

export function sourceIdentifier(nodeId: unknown): string {
  const text = typeof nodeId === 'string' ? nodeId : ''
  const match = /^ns=\d+;(.+)$/.exec(text)
  return match ? match[1] : text
}

export function pointDraftFromNode(node: unknown, type: string, used: Set<string>): PointDraft | null {
  if (!node || typeof node !== 'object') return null
  const source = node as { nodeId?: unknown; namespaceUri?: unknown; displayName?: unknown; browseName?: unknown }
  const identifier = sourceIdentifier(source.nodeId)
  const namespaceUri = typeof source.namespaceUri === 'string' && source.namespaceUri ? source.namespaceUri : STANDARD_URI
  let name = ''
  const encoder=new TextEncoder()
  let bytes=0
  for(const char of String(source.displayName || source.browseName || identifier || '').trim()){
    bytes+=encoder.encode(char).length
    if(bytes>120)break
    name+=char
  }
  if (!identifier || !name) return null
  const pointType = TYPES.has(type) ? type : 'float64'
  const code = uniquePointCode(source.browseName || source.displayName || identifier, used)
  return {
    code,
    name,
    type: pointType,
    source: { namespaceUri, identifier },
    scanMs: 1000,
    historyMode: 'off',
    historyMs: 10000,
  }
}

export function draftsFromNodes(nodes: unknown, type: string, used: Set<string> = new Set()): { drafts: PointDraft[]; skipped: string[] } {
  const drafts: PointDraft[] = []
  const skipped: string[] = []
  for (const node of Array.isArray(nodes) ? nodes : []) {
    const draft = pointDraftFromNode(node, type, used)
    if (draft) drafts.push(draft)
    else {
      const identity = node && ((node as { nodeId?: unknown }).nodeId || (node as { browseName?: unknown }).browseName)
      skipped.push((identity || 'unknown') as string)
    }
  }
  return {drafts, skipped}
}
