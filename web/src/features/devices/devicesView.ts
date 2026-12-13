// DevicesView 的可测试纯逻辑（设备视图，基于测点 device_label 聚合）。
//
// 设备不是独立实体：后端 GET /points/device-labels 按未归档、device_label 非空的
// 测点聚合出 {label,count,connectionCount,lastUpdatedMs}。页面只做状态编排；查询串、
// 搜索过滤、排序与分页算术都放在这里，普通 Node 测试无需浏览器即可覆盖。
import type { DeviceLabel } from '../../shared/api/client'

/** 设备列表本地每页条数（聚合列表通常很少，一次最多加载服务端允许的 200 个后本地分页）。 */
export const DEVICES_PAGE_SIZE = 50
/** 设备下测点走共享测点 API 的服务端分页，每页条数与连接详情保持一致。 */
export const DEVICE_POINTS_PAGE_SIZE = 50
/** 服务端 pageSize 上限为 200：设备标签一次性加载该上限后本地过滤/排序/分页。 */
export const DEVICE_LABEL_FETCH_LIMIT = 200
export const MAX_SEARCH_BYTES = 120

export type DeviceSort = 'label' | 'points'

export interface DevicePageOptions { q?: string; page?: number; pageSize?: number }
export interface DevicePointsOptions { page?: number; pageSize?: number }
export interface PageInfo { page: number; pageSize: number; total: number; pageCount: number; hasPrev: boolean; hasNext: boolean; from: number; to: number }
export interface SearchTerm { ok: boolean; term: string; error: string }
export interface Paginated<T> { items: T[]; info: PageInfo }

/** 设备标签聚合适配：/points/device-labels?q=&page=&pageSize=，q 为服务端子串过滤。 */
export function devicesQuery({ q = '', page = 1, pageSize = DEVICES_PAGE_SIZE }: DevicePageOptions = {}): string {
  const params = new URLSearchParams({ page: String(page), pageSize: String(pageSize) })
  const term = typeof q === 'string' ? q.trim() : ''
  if (term) params.set('q', term)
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

/** 按标签子串过滤（不区分 ASCII 大小写）；空条件返回副本，绝不修改入参。 */
export function filterDevices<T extends { label: string }>(items: T[] | null | undefined, term: unknown): T[] {
  const list = Array.isArray(items) ? items : []
  const needle = String(term ?? '').trim().toLowerCase()
  if (!needle) return list.slice()
  return list.filter(item => item && typeof item.label === 'string' && item.label.toLowerCase().includes(needle))
}

/** 设备排序：按标签（自然序）或按点位数降序；点位数相同再按标签，保证结果稳定。 */
export function sortDevices<T extends { label: string; count: number }>(items: T[] | null | undefined, sort: DeviceSort = 'label'): T[] {
  const list = Array.isArray(items) ? items.slice() : []
  const byLabel = (a: T, b: T) => a.label.localeCompare(b.label, 'zh-Hans-CN', { numeric: true })
  if (sort === 'points') return list.sort((a, b) => (Number(b.count) || 0) - (Number(a.count) || 0) || byLabel(a, b))
  return list.sort(byLabel)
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

/** 本地分页：返回当前页条目与页码信息，页码越界自动夹取而不是渲染空白页。 */
export function paginateDevices<T>(items: T[] | null | undefined, page: number, pageSize: number = DEVICES_PAGE_SIZE): Paginated<T> {
  const list = Array.isArray(items) ? items : []
  const info = pageInfo(list.length, page, pageSize)
  const start = (info.page - 1) * info.pageSize
  return { items: list.slice(start, start + info.pageSize), info }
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
