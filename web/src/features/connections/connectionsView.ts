// ConnectionsView 的可测试状态助手（F-04/F-05/F-06）。
//
// 页面刻意保持 Vue 状态很薄：URL/查询构造、分页算术、请求代际守卫与样本归属/失效规则
// 都放在这里，普通 Node 测试无需浏览器即可覆盖这些回归。
import { createRuntimeRequestGate, type RuntimeRequestGate } from '../runtime/runtimeRequests'

export const CONNECTIONS_PAGE_SIZE = 50
export const POINTS_PAGE_SIZE = 50
export const MAX_SEARCH_BYTES = 120
export const DEFAULT_POLL_INTERVAL_MS = 3000
export const DEFAULT_VALUE_TIMEOUT_MS = 5000

export interface PageInfo { page: number; pageSize: number; total: number; pageCount: number; hasPrev: boolean; hasNext: boolean; from: number; to: number }
export interface SearchTerm { ok: boolean; term: string; error: string }
export interface PageOptions { q?: string; page?: number; pageSize?: number }

// vue-router 的路由参数可能是数组；页面最终必须落在一个具体 id 上，
// 因为路由 id 是选择状态的唯一来源。
export function routeParam(value: unknown): string {
  if (Array.isArray(value)) return String(value[0] ?? '').trim()
  return typeof value === 'string' ? value.trim() : ''
}

export function parseRoutePage(value: unknown): number {
  const parsed = Number(routeParam(value))
  if (!Number.isInteger(parsed) || parsed < 1) return 1
  return Math.min(parsed, 1000000)
}

export function validateSearchTerm(value: unknown): SearchTerm {
  const term = String(value ?? '').trim()
  if (new TextEncoder().encode(term).length > MAX_SEARCH_BYTES) {
    return { ok: false, term, error: '搜索条件不能超过 120 字节' }
  }
  return { ok: true, term, error: '' }
}

function pageParams(q: string, page: number, pageSize: number): URLSearchParams {
  const params = new URLSearchParams({ page: String(page), pageSize: String(pageSize) })
  if (q) params.set('q', q)
  return params
}

export function connectionsQuery({ q = '', page = 1, pageSize = CONNECTIONS_PAGE_SIZE }: PageOptions = {}): string {
  return '/connections?' + pageParams(typeof q === 'string' ? q.trim() : '', page, pageSize).toString()
}

// 连接详情测点走共享测点 API，使服务端搜索与分页作用于连接的全部测点，而不只是前 100 个。
export function connectionPointsQuery(connectionId: string, { q = '', page = 1, pageSize = POINTS_PAGE_SIZE }: PageOptions = {}): string {
  const params = pageParams(typeof q === 'string' ? q.trim() : '', page, pageSize)
  params.set('connectionId', String(connectionId))
  return '/points?' + params.toString()
}

export function pageInfo(total: number, page: number, pageSize: number): PageInfo {
  const safeTotal = Math.max(0, Number(total) || 0)
  const safeSize = Math.max(1, Number(pageSize) || 1)
  const pageCount = Math.max(1, Math.ceil(safeTotal / safeSize))
  const current = Math.min(pageCount, Math.max(1, Number(page) || 1))
  return {
    page: current,
    pageSize: safeSize,
    total: safeTotal,
    pageCount,
    hasPrev: current > 1,
    hasNext: current < pageCount,
    from: safeTotal ? (current - 1) * safeSize + 1 : 0,
    to: Math.min(safeTotal, current * safeSize),
  }
}

// 更新的选择/请求使上一个失效并中止；current() 同时拒绝忽略 AbortSignal 的迟到完成。
export const createRequestGate: () => RuntimeRequestGate = createRuntimeRequestGate

export function isAbortError(error: unknown): boolean {
  return Boolean(error && typeof error === 'object' && (error as { name?: unknown }).name === 'AbortError')
}

// /values/latest 在翻页竞态时可能返回旧页（甚至另一连接）的条目；
// 只有点 id 属于发起请求那一页的样本才允许进入 UI。
export function ownedSamples<T extends { pointId?: string }>(items: T[] | null | undefined, pointIds: string[]): { samples: Record<string, T>; ignored: string[] } {
  const allowed = new Set<string>(Array.isArray(pointIds) ? pointIds : [])
  const samples: Record<string, T> = {}
  const ignored: string[] = []
  for (const item of Array.isArray(items) ? items : []) {
    if (!item || typeof item !== 'object' || typeof item.pointId !== 'string') continue
    if (!allowed.has(item.pointId)) { ignored.push(item.pointId); continue }
    if (samples[item.pointId]) continue
    samples[item.pointId] = item
  }
  return { samples, ignored }
}

// 读取失败/超时后，此前正常的样本不得再声称正常：保留最后数值与其时间戳，
// 便于操作员看到最后收到的内容，但把质量标记为过期。
export function markSamplesStale<T extends object>(samples: Record<string, T> | null | undefined): Record<string, T & { quality: string; stale: true }> {
  const next: Record<string, T & { quality: string; stale: true }> = {}
  for (const [pointId, sample] of Object.entries(samples || {}) as Array<[string, T]>) {
    if (!sample || typeof sample !== 'object') continue
    const previous = sample as { quality?: string; receivedTime?: string; lastGoodTime?: string }
    next[pointId] = {
      ...sample,
      quality: 'stale',
      stale: true,
      lastGoodTime: previous.lastGoodTime || (previous.quality === 'good' ? previous.receivedTime : undefined),
    } as T & { quality: string; stale: true }
  }
  return next
}

export function samePointIds(current: string[] | null | undefined, expected: string[] | null | undefined): boolean {
  const a = Array.isArray(current) ? current : []
  const b = Array.isArray(expected) ? expected : []
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false
  return true
}
