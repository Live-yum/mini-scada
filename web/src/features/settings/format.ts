import { formatInZone } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'

// 系统管理分页共用的展示格式化；只做显示转换，不改变服务端返回值。
export function formatBytes(value?: number | null): string {
  if (value === undefined || value === null || !Number.isFinite(value) || value < 0) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let n = value
  let unit = 0
  while (n >= 1024 && unit < units.length - 1) { n /= 1024; unit++ }
  return `${n.toLocaleString('zh-CN', { maximumFractionDigits: unit ? 2 : 0 })} ${units[unit]}`
}

export function formatCount(value?: number | null): string {
  return typeof value === 'number' && Number.isFinite(value) ? value.toLocaleString('zh-CN') : '—'
}

// 按系统配置的 IANA 时区展示（服务端字段均为 UTC/RFC3339），不再固定北京时间；
// 读取响应式 configuredTimeZone，保存时区后已打开页面会就地重新格式化。
export function formatDate(value?: string | Date | null, timeZone?: string): string {
  if (!value) return '—'
  const parsed = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(parsed.getTime())) return '—'
  return formatInZone(parsed.getTime(), timeZone ?? configuredTimeZone.value)
}

export function formatDurationDays(ms?: number | null): string {
  if (ms === undefined || ms === null || !Number.isFinite(ms) || ms < 0) return '—'
  return `${Math.round(ms / 86400000)} 天`
}
