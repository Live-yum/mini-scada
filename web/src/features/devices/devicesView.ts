import type { DeviceLabel } from '../../shared/api/client'

/** 设备标签列表的服务端每页条数。 */
export const DEVICES_PAGE_SIZE = 50
/** 设备下测点走共享测点 API 的服务端分页，每页条数与连接详情保持一致。 */
export const DEVICE_POINTS_PAGE_SIZE = 50
export const MAX_SEARCH_BYTES = 120

export type DeviceSort = 'label' | 'points'

export interface DevicePageOptions { q?: string; page?: number; pageSize?: number; sort?: DeviceSort }
export interface DevicePointsOptions { page?: number; pageSize?: number }
export interface PageInfo { page: number; pageSize: number; total: number; pageCount: number; hasPrev: boolean; hasNext: boolean; from: number; to: number }
export interface SearchTerm { ok: boolean; term: string; error: string }

/** 设备标签聚合适配：/points/device-labels?q=&page=&pageSize=，q 为服务端子串过滤。 */
export function devicesQuery({ q = '', page = 1, pageSize = DEVICES_PAGE_SIZE, sort = 'label' }: DevicePageOptions = {}): string {
  const params = new URLSearchParams({ page: String(page), pageSize: String(pageSize) })
  const term = typeof q === 'string' ? q.trim() : ''
  if (term) params.set('q', term)
  if (sort === 'points') params.set('sort', sort)
  return '/points/device-labels?' + params.toString()
}

/** 设备下测点：复用 GET /points 的精确 deviceLabel 过滤与服务端分页。 */
export function devicePointsQuery(label: string, { page = 1, pageSize = DEVICE_POINTS_PAGE_SIZE }: DevicePointsOptions = {}): string {
  const params = new URLSearchParams({ page: String(page), pageSize: String(pageSize), deviceLabel: String(label ?? '') })
  return '/points?' + params.toString()
}

// 与服务端 120 字节上限一致；空搜索合法，表示不过滤。
export function validateSearchTerm(value: unknown): SearchTerm {
  const term = String(value ?? '').trim()
  if (new TextEncoder().encode(term).length > MAX_SEARCH_BYTES) {
    return { ok: false, term, error: '搜索条件不能超过 120 字节' }
  }
  return { ok: true, term, error: '' }
}

/** 分页算术（与连接页显示口径一致）：页码越界时夹到有效范围，空列表仍显示第 1/1 页。 */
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

/** 在已加载设备中重新定位选中标签；刷新后标签消失时页面据此清空右侧测点。 */
export function findDevice<T extends { label: string }>(items: T[] | null | undefined, label: string): T | null {
  if (!label) return null
  return (Array.isArray(items) ? items : []).find(item => item && item.label === label) || null
}

/** 设备行摘要：右侧面板需要显示选中设备的点数、连接数与最近更新时间。 */
export function deviceSummary(item: DeviceLabel | null): string {
  if (!item) return ''
  const count = Math.max(0, Number(item.count) || 0)
  const connections = Math.max(0, Number(item.connectionCount) || 0)
  return count + ' 个测点 · ' + connections + ' 个连接'
}
