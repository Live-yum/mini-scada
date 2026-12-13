type RecordValue = Record<string, unknown>
const record = (value: unknown): RecordValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as RecordValue : {}

export interface ImportDiagnostic {
  id: string
  batchId: string
  severity: string
  code: string
  message: string
  sourceObjectId?: string | number | null
  details?: unknown
}

export interface ImportDiagnosticPage {
  items: ImportDiagnostic[]
  count: number
  hasMore: boolean
  nextCursor: string
}

export interface DiagnosticTarget {
  ids: string[]
  notice: string
}

export function diagnosticDetails(item: ImportDiagnostic): RecordValue {
  return record(item.details)
}

export function diagnosticSourceID(item: ImportDiagnostic): string {
  const value = item.sourceObjectId ?? diagnosticDetails(item).object_id
  return typeof value === 'string' || (typeof value === 'number' && Number.isFinite(value)) ? String(value) : ''
}

export function diagnosticJSON(item: ImportDiagnostic): string {
  if (item.details === undefined || item.details === null) return '无额外参数'
  try { return JSON.stringify(item.details, null, 2) ?? '无额外参数' } catch { return '详情无法序列化，请重新读取诊断' }
}

// The original MGP ID and generated HT object ID are different namespaces.
// New imports provide precise Scene IDs and the source digest. Never infer an
// MGP target from the numerically similar HT ID, or select the first duplicate.
export function diagnosticTargets(scene: unknown, item: ImportDiagnostic): DiagnosticTarget {
  const document = record(scene), details = diagnosticDetails(item)
  const objects = Array.isArray(document.objects) ? document.objects.map(record) : []
  const marker = record(record(document.compat).mgpImport)
  const digest = typeof details.sourceSha256 === 'string' ? details.sourceSha256 : ''
  const isMGP = digest !== '' || typeof details.sourcePath === 'string' || details.sourceType !== undefined
    || item.code.startsWith('MGP_') || Object.keys(marker).length > 0
  const noTarget = (notice: string): DiagnosticTarget => ({ ids: [], notice })
  if (isMGP) {
    if (!/^[a-f0-9]{64}$/.test(digest) || typeof marker.sourceSha256 !== 'string' || !/^[a-f0-9]{64}$/.test(marker.sourceSha256)) return noTarget('缺少可核对的来源摘要，无法可靠定位')
    if (digest !== marker.sourceSha256) return noTarget('该诊断来自其他导入来源，未定位当前草稿')
    if ((details.converterVersion !== undefined || marker.converterVersion !== undefined)
      && (typeof details.converterVersion !== 'string' || !details.converterVersion || details.converterVersion !== marker.converterVersion)) return noTarget('诊断与当前草稿的转换器版本不同或缺失，无法可靠定位')
  }
  if (Object.hasOwn(details, 'targetObjectIds')) {
    const targets = details.targetObjectIds
    if (!Array.isArray(targets) || targets.some(id => typeof id !== 'string' || !id)) return noTarget('图元定位信息无效')
    const ids = [...new Set(targets as string[])]
    if (!ids.length) return noTarget('该条诊断没有可定位图元')
    const occurrences = new Map<string, number>()
    for (const object of objects) if (typeof object.id === 'string') occurrences.set(object.id, (occurrences.get(object.id) ?? 0) + 1)
    if (ids.some(id => occurrences.get(id) !== 1)) return noTarget('关联图元已缺失或重复，请核对当前草稿')
    return { ids, notice: ids.length > 1 ? `关联 ${ids.length} 个图元，请在详情中选择` : '' }
  }
  if (isMGP) return noTarget('当前诊断缺少精确图元映射，请按源路径核对')
  const sourceID = diagnosticSourceID(item)
  if (!sourceID) return noTarget('此诊断没有对象定位信息')
  const candidates = objects.filter(object => {
    const source = record(object.sourceRef)
    return source.format === 'HT' && String(source.objectId ?? '') === sourceID
  })
  if (candidates.length > 1) return noTarget('源对象编号对应多个图元，无法唯一定位')
  if (candidates.length !== 1 || typeof candidates[0].id !== 'string' || !candidates[0].id) return noTarget('当前草稿中未找到对应图元')
  return { ids: [candidates[0].id], notice: '' }
}

export function readImportDiagnostics(value: unknown): ImportDiagnosticPage | null {
  const data = record(value)
  if (!Array.isArray(data.items) || data.items.length > 200 || data.count !== data.items.length) return null
  if (typeof data.hasMore !== 'boolean' || typeof data.nextCursor !== 'string' || data.nextCursor.length > 256
    || (data.hasMore ? !data.nextCursor || !data.items.length : data.nextCursor !== '')) return null
  const result: ImportDiagnostic[] = []
  const identifiers = new Set<string>()
  for (const value of data.items) {
    const item = record(value)
    if (typeof item.id !== 'string' || !item.id || identifiers.has(item.id)
      || typeof item.batchId !== 'string' || !['info', 'warning', 'error'].includes(String(item.severity))
      || typeof item.code !== 'string' || typeof item.message !== 'string') return null
    identifiers.add(item.id)
    result.push(item as unknown as ImportDiagnostic)
  }
  return { items: result, count: result.length, hasMore: data.hasMore, nextCursor: data.nextCursor }
}
