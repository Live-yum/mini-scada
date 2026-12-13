// 画面/文件夹列表的纯辅助函数：标签、客户端过滤、缩略图 URL，
// 以及发给画面 API 的精确请求体。
import { canDropFolder, folderFilterIds } from './screenTree'
import type { Folder, Screen } from './types'

export function thumbURL(screen: Screen): string {
  return screen.draftVersionId
    ? `/api/v1/screens/${encodeURIComponent(screen.id)}/thumbnail?v=${screen.version}`
    : `/api/v1/runtime/${encodeURIComponent(screen.slug)}/preview?v=${encodeURIComponent(screen.publishedVersionId || '')}`
}

export function folderLabel(folders: Folder[], id?: string): string {
  return id ? (folders.find(folder => folder.id === id)?.name || id.slice(0, 8)) : '根目录'
}

export function filterScreens(screens: Screen[], folders: Folder[], query: string, filterId: string): Screen[] {
  const search = String(query || '').trim().toLowerCase()
  const ids = folderFilterIds(folders, filterId)
  return screens.filter(screen => (!ids || ids.has(screen.folderId || '')) && (!search || screen.name.toLowerCase().includes(search) || screen.slug.toLowerCase().includes(search)))
}

export function screenCreateBody(name: string, slug: string, folderId: string): Record<string, unknown> {
  return { name, slug, mode: 'editable', folderId }
}

// getRandomValues is available in ordinary HTTP contexts too, unlike
// randomUUID which browsers limit to secure contexts (apart from localhost).
export function newScreenSlug(): string {
  const bytes = globalThis.crypto.getRandomValues(new Uint8Array(16))
  return 'screen-' + Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('')
}

export function screenPatchBody(version: number, patch: Record<string, unknown>): Record<string, unknown> {
  return { expectedVersion: version, ...patch }
}

export function screenDuplicateBody(name: string, slug: string): { name: string; slug: string } {
  return { name: String(name || '').trim(), slug: String(slug || '').trim() }
}

export function folderCreateBody(name: string, parentId: string): Record<string, unknown> {
  return { name, parentId }
}

export function folderPatchBody(version: number, patch: Record<string, unknown>): Record<string, unknown> {
  return { expectedVersion: version, ...patch }
}

export function folderDropAllowed(folders: Folder[], dragId: string, targetId: string): boolean {
  return canDropFolder(folders, dragId, targetId)
}

// D05：服务端画面分页契约。列表端点 pageSize 上限 200（历史首页上限），
// 返回真实 total 并保持稳定的 (name, id) 顺序。客户端加载全部页面，
// 以便既有管理器面板继续本地过滤；深链则通过详情路由按 ID 解析画面，
// 而不是在已加载页里搜索。
export interface ScreenListQueryOptions {
  page?: number
  pageSize?: number
  search?: string
  folderId?: string
  publication?: string
  cursor?: string
}

export interface ScreenPageData {
  items: Screen[]
  total: number
  page: number
  pageSize: number
  nextCursor: string
}

export interface ScreenListPageRequest {
  page?: number
  pageSize: number
  cursor?: string
}

export const SCREEN_PAGE_SIZE: number = 200

export function screenListQuery(options: ScreenListQueryOptions = {}): string {
  const { page = 1, pageSize = SCREEN_PAGE_SIZE, search = '', folderId = '', publication = '', cursor = '' } = options
  const params = new URLSearchParams()
  const safeSize = Number.isSafeInteger(pageSize) && pageSize > 0 ? Math.min(pageSize, SCREEN_PAGE_SIZE) : SCREEN_PAGE_SIZE
  const safeCursor = typeof cursor === 'string' ? cursor.trim() : ''
  // 偏移分页与键集分页在协议上互斥：键集续页绝不会同时发送可能回退的旧页码。
  if (safeCursor) params.set('cursor', safeCursor)
  else params.set('page', String(Number.isSafeInteger(page) && page > 0 ? page : 1))
  params.set('pageSize', String(safeSize))
  const term = String(search ?? '').trim()
  if (term) params.set('search', term)
  const folder = String(folderId ?? '').trim()
  if (folder) params.set('folderId', folder)
  if (publication === 'published' || publication === 'draft') params.set('publication', publication)
  return '/screens?' + params.toString()
}

type ScreenPagePayload = { items?: unknown; total?: unknown; page?: unknown; pageSize?: unknown; nextCursor?: unknown }

export function normalizeScreenPage(data: unknown): ScreenPageData {
  const page = (data && typeof data === 'object' ? data : {}) as ScreenPagePayload
  const items = Array.isArray(page.items)
    ? (page.items as unknown[]).filter(item => item && typeof item === 'object' && typeof (item as { id?: unknown }).id === 'string' && (item as { id: string }).id) as Screen[]
    : []
  const total = Number.isSafeInteger(page.total) && (page.total as number) >= 0 ? page.total as number : items.length
  const pageNumber = Number.isSafeInteger(page.page) && (page.page as number) > 0 ? page.page as number : 1
  const reportedSize = Number.isSafeInteger(page.pageSize) && (page.pageSize as number) > 0 ? page.pageSize as number : SCREEN_PAGE_SIZE
  // 不透明的键集续页标记；只转发有界字符串，避免畸形响应无限拉长请求 URL。
  const nextCursor = typeof page.nextCursor === 'string' && page.nextCursor.length <= 4096 ? page.nextCursor : ''
  return { items, total, page: pageNumber, pageSize: Math.min(reportedSize, SCREEN_PAGE_SIZE), nextCursor }
}

export function screenById(screens: Screen[], id?: string): Screen | null {
  if (!id) return null
  const list = Array.isArray(screens) ? screens : []
  return list.find(screen => screen && screen.id === id) || null
}

export function upsertScreen(screens: Screen[], screen: Screen): Screen[] {
  const next: Screen[] = []
  let replaced = false
  for (const item of Array.isArray(screens) ? screens : []) {
    if (!item) continue
    if (item.id !== screen.id) next.push(item)
    else if (!replaced) { next.push(screen); replaced = true }
  }
  if (!replaced) next.push(screen)
  return next
}

// The optional directory may finish after a save or after another tab opens.
// A listing is only discovery; never overwrite per-tab metadata paired with
// the draft snapshot. An already opened screen absent from the scan stays open.
export function mergeEditorCatalog(listed: Screen[], current: Screen[], openIds: ReadonlySet<string>): Screen[] {
  if (openIds.size === 0) return listed
  const pinned = new Map(current.filter(row => openIds.has(row.id)).map(row => [row.id, row]))
  const items = listed.map(row => {
    const detail = pinned.get(row.id)
    pinned.delete(row.id)
    return detail ?? row
  })
  return [...items, ...pinned.values()]
}

export function isScreenId(id: unknown): boolean {
  return typeof id === 'string' && /^[0-9a-f]{32}$/.test(id)
}

export function screenDetailPath(id: string): string {
  return '/screens/' + encodeURIComponent(String(id || ''))
}

export function screenRoute(kind: 'edit' | 'versions', id: string): string {
  const encoded = encodeURIComponent(String(id || ''))
  return kind === 'versions' ? '/screens/' + encoded + '/versions' : '/screens/' + encoded + '/edit'
}

// collectAllScreens 为管理器面板加载完整列表。首个请求保持基于页码（page=1），
// 兼容旧服务与 mock；当该响应携带 nextCursor 时，其余遍历改用键集游标而不是
// LIMIT/OFFSET，这样并发新增或改名不会让后续页错位、重复或漏行。无游标的服务
// 回退到历史页码循环。请求间移动的 total 仍会从头重试一次（新的 page=1 与新游标），
// 第二次仍不稳定则给出明确错误，而不是静默截断的画面列表。
export async function collectAllScreens(fetchPage: (query: ScreenListPageRequest) => Promise<unknown>, options: { pageSize?: number; maxPages?: number; maxAttempts?: number } = {}): Promise<{ items: Screen[]; total: number }> {
  const { pageSize = SCREEN_PAGE_SIZE, maxPages = 200, maxAttempts = 2 } = options
  const size = Number.isSafeInteger(pageSize) && pageSize > 0 ? Math.min(pageSize, SCREEN_PAGE_SIZE) : SCREEN_PAGE_SIZE
  let lastError: Error | null = null
  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    const items: Screen[] = []
    const seen = new Set<string>()
    let expectedTotal: number | null = null
    let stable = true
    let mode: 'page' | 'cursor' = 'page'
    let page = 1
    let cursor = ''
    for (let requests = 1; ; requests++) {
      const data = normalizeScreenPage(await fetchPage(mode === 'cursor' ? { cursor, pageSize: size } : { page, pageSize: size }))
      if (expectedTotal === null) expectedTotal = data.total
      else if (data.total !== expectedTotal) { stable = false; break }
      for (const item of data.items) {
        if (seen.has(item.id)) continue
        seen.add(item.id)
        items.push(item)
      }
      // 空页、真实总数已覆盖、或游标页不再提供续页时停止。
      if (data.items.length === 0 || items.length >= expectedTotal) break
      if (mode === 'page') {
        if (data.nextCursor) { mode = 'cursor'; cursor = data.nextCursor; continue }
        page++
      } else {
        if (!data.nextCursor || data.nextCursor === cursor) break
        cursor = data.nextCursor
      }
      if (requests >= maxPages) { stable = false; break }
    }
    if (stable && expectedTotal !== null && items.length >= expectedTotal) return { items, total: items.length }
    lastError = new Error('画面列表在加载过程中发生变化，请刷新重试')
  }
  throw lastError || new Error('画面列表加载失败')
}

export async function fetchScreenById(fetchScreen: (id: string) => Promise<unknown>, id: string): Promise<Screen> {
  if (!isScreenId(id)) throw new Error('画面 ID 无效')
  const screen = await fetchScreen(id)
  if (!screen || typeof screen !== 'object' || (screen as { id?: unknown }).id !== id) throw new Error('画面不存在或读取结果不一致，请刷新列表')
  return screen as Screen
}
