export type PublishFinding = { code: string; message: string; objectId?: string; pointId?: string }
export type SavedDraftCheck = {
  screenId: string
  name: string
  screenVersion: number
  draftVersionId: string
  warnings: PublishFinding[]
}

export function readPublishCheck(value: unknown, target: Omit<SavedDraftCheck, 'warnings'>): SavedDraftCheck {
  if (!value || typeof value !== 'object') throw new Error('无法核对发布检查结果')
  const data = value as Record<string, unknown>
  if (data.draftVersionId !== target.draftVersionId || data.screenVersion !== target.screenVersion) {
    throw new Error('画面版本已变化，请重新打开后检查')
  }
  if (!Array.isArray(data.warnings)) throw new Error('无法核对发布检查结果')
  return {
    ...target,
    warnings: data.warnings.map((entry: unknown) => {
      if (!entry || typeof entry !== 'object') throw new Error('无法核对发布检查结果')
      const row = entry as Record<string, unknown>
      if (typeof row.code !== 'string' || typeof row.message !== 'string') throw new Error('无法核对发布检查结果')
      return {
        code: row.code, message: row.message,
        objectId: typeof row.objectId === 'string' ? row.objectId : undefined,
        pointId: typeof row.pointId === 'string' ? row.pointId : undefined,
      }
    }),
  }
}

export function publishFindingLabel(code: string): string {
  if (code === 'MGP_SOURCE_REVIEW') return 'MGP 来源复核'
  if (code === 'PLACEHOLDER_OBJECT') return '占位图元'
  if (code === 'UNBOUND_OBJECT') return '未绑定图元'
  if (code === 'UNPUBLISHED_NAVIGATE_TARGET') return '跳转目标未发布'
  if (code.startsWith('ACTION_POINT_')) return '动作测点'
  if (code.includes('BINDING')) return '数据绑定'
  return code || '其他提示'
}

// These are review priorities, not permission levels. Routine static figures
// stay in the API results and still follow the server's confirmation policy.
export function publishFindingPriority(code: string): 'source' | 'review' | 'routine' {
  if (code === 'MGP_SOURCE_REVIEW') return 'source'
  if (code === 'UNBOUND_OBJECT') return 'routine'
  // Treat newly introduced codes as actionable until explicitly classified.
  return 'review'
}

export function orderPublishFindings(items: readonly PublishFinding[]): PublishFinding[] {
  const buckets: Record<ReturnType<typeof publishFindingPriority>, PublishFinding[]> = { source: [], review: [], routine: [] }
  for (const item of items) buckets[publishFindingPriority(item.code)].push(item)
  return buckets.source.concat(buckets.review, buckets.routine)
}
