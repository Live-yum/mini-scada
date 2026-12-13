// 画面管理器的文件夹树辅助函数。全部为纯函数，
// 因此循环与拖放规则无需浏览器或 API 即可测试。
type FolderNode = Record<string, unknown> & { id: string }

function isFolderNode(value: unknown): value is FolderNode {
  return !!value && typeof value === "object" && typeof (value as Record<string, unknown>).id === "string" && !!(value as Record<string, unknown>).id
}

export function buildFolderTree(folders: unknown): Array<Record<string, unknown> & { depth: number }> {
  const list: FolderNode[] = Array.isArray(folders) ? (folders as unknown[]).filter(isFolderNode) : []
  const byId = new Map<string, FolderNode>(list.map(f => [f.id, f]))
  const children = new Map<string, FolderNode[]>()
  const roots: FolderNode[] = []
  for (const folder of list) {
    const parentId = typeof folder.parentId === 'string' ? folder.parentId : ''
    if (parentId && byId.has(parentId) && parentId !== folder.id) {
      if (!children.has(parentId)) children.set(parentId, [])
      ;(children.get(parentId) as FolderNode[]).push(folder)
    } else {
      roots.push(folder)
    }
  }
  const sort = (items: FolderNode[]): FolderNode[] => items.sort((a, b) => String(a.name || '').localeCompare(String(b.name || ''), 'zh-CN'))
  sort(roots)
  for (const values of children.values()) sort(values)
  const rows: Array<Record<string, unknown> & { depth: number }> = []
  const seen = new Set<string>()
  const walk = (folder: FolderNode, depth: number): void => {
    if (!folder || seen.has(folder.id) || depth > 32) return
    seen.add(folder.id)
    rows.push({ ...folder, depth })
    for (const child of children.get(folder.id) || []) walk(child, depth + 1)
  }
  for (const root of roots) walk(root, 0)
  // 无根可达的循环仍以 depth 0 展示一次。
  for (const folder of list) if (!seen.has(folder.id)) walk(folder, 0)
  return rows
}

// Show matching folders and their ancestor chain, so nested results remain
// understandable and can still be selected. Cyclic input cannot loop forever.
export function filterFolderTree(folders: unknown, query: unknown): Array<Record<string, unknown> & { depth: number }> {
  const rows = buildFolderTree(folders)
  const needle = typeof query === 'string' ? query.trim().toLowerCase() : ''
  if (!needle) return rows
  const byId = new Map<string, Record<string, unknown> & { depth: number }>()
  for (const row of rows) if (typeof row.id === 'string') byId.set(row.id, row)
  const included = new Set<string>()
  for (const row of rows) {
    if (!String(row.name || '').toLowerCase().includes(needle)) continue
    let current: (Record<string, unknown> & { depth: number }) | undefined = row
    const seen = new Set<string>()
    while (current && typeof current.id === 'string' && !seen.has(current.id)) {
      seen.add(current.id)
      included.add(current.id)
      current = typeof current.parentId === 'string' ? byId.get(current.parentId) : undefined
    }
  }
  return rows.filter(row => typeof row.id === 'string' && included.has(row.id))
}

// Search reveals the matching ancestor path regardless of collapsed state.
// Depth comes from the cycle-safe flattened tree, rather than trusting raw
// parent references which can be missing or cyclic in imported data.
export function visibleFolderTree(folders: unknown, query: unknown, expanded: ReadonlySet<string>): Array<Record<string, unknown> & { depth: number; hasChildren: boolean; expanded: boolean }> {
  const rows = filterFolderTree(folders, query)
  const searching = typeof query === 'string' && query.trim().length > 0
  const result: Array<Record<string, unknown> & { depth: number; hasChildren: boolean; expanded: boolean }> = []
  const openAtDepth: boolean[] = []
  for (let index = 0; index < rows.length; index++) {
    const row = rows[index], depth = row.depth
    openAtDepth.length = depth
    const visible = depth === 0 || (openAtDepth.length === depth && openAtDepth.every(Boolean))
    const hasChildren = index + 1 < rows.length && rows[index + 1].depth > depth
    const isExpanded = hasChildren && (searching || (typeof row.id === 'string' && expanded.has(row.id)))
    if (visible) result.push({...row, hasChildren, expanded:isExpanded})
    openAtDepth[depth] = visible && isExpanded
  }
  return result
}

export function folderDescendants(folders: unknown, rootId: string): Set<string> {
  const result = new Set<string>()
  const queue: string[] = [rootId]
  const list: unknown[] = Array.isArray(folders) ? folders : []
  while (queue.length) {
    const id = queue.shift()
    for (const folder of list) {
      if (folder && (folder as Record<string, unknown>).parentId === id && !result.has((folder as Record<string, unknown>).id as string)) {
        result.add((folder as Record<string, unknown>).id as string)
        queue.push((folder as Record<string, unknown>).id as string)
      }
    }
    if (result.size > 10000) break
  }
  return result
}

export function canDropFolder(folders: unknown, dragId: string, targetId: string): boolean {
  if (!dragId || dragId === targetId) return false
  if (!targetId) return true
  const list: unknown[] = Array.isArray(folders) ? folders : []
  if (!list.some(folder => folder && (folder as Record<string, unknown>).id === targetId)) return false
  return !folderDescendants(list, dragId).has(targetId)
}

export function folderPath(folders: unknown, id: string): string {
  const list: unknown[] = Array.isArray(folders) ? folders : []
  const byId = new Map<unknown, Record<string, unknown>>(list
    .filter(f => f && (f as Record<string, unknown>).id)
    .map(f => [(f as Record<string, unknown>).id, f as Record<string, unknown>] as [unknown, Record<string, unknown>]))
  const names: string[] = []
  let current = byId.get(id)
  const seen = new Set<string>()
  while (current && !seen.has(current.id as string) && names.length < 32) {
    seen.add(current.id as string)
    names.unshift(String(current.name || current.id))
    current = current.parentId ? byId.get(current.parentId) : undefined
  }
  return names.join(' / ')
}

export function folderFilterIds(folders: unknown, id: string): Set<string> | null {
  if (!id) return null
  const ids = new Set<string>([id])
  for (const child of folderDescendants(folders, id)) ids.add(child)
  return ids
}
