// 统一 IANA 时区处理：服务端只保存一个 IANA 时区名（settings.timezone，默认 UTC，
// 见 internal/transport/settings.go defaultSystemSettings），历史/审计数据始终以 UTC
// 纪元/RFC3339 存储。本模块只负责“配置时区的墙上时间 <-> UTC”的换算与显示，
// 全部为纯函数：不读取浏览器本地时区、不依赖 Vue/DOM，因此可在任意 process.TZ
// 下用 Node 测试验证，并保证界面不会随浏览器所在时区漂移。

export const DEFAULT_TIMEZONE = 'UTC'

const MAX_ZONE_LENGTH = 64
const MS_PER_MINUTE = 60_000
const MS_PER_HOUR = 3_600_000

/** resolveLocalInput 对墙上时间的消歧结果：绝对瞬间 / 精确 / 回拨重复 / 前拨缺失。 */
export type LocalInputDisambiguation = 'absolute' | 'exact' | 'ambiguous' | 'nonexistent'
export interface LocalInputResolution { ms: number; adjusted: LocalInputDisambiguation }
/** 某一瞬间在指定时区下的墙上时间分量。 */
export interface ZonedParts { year: number; month: number; day: number; hour: number; minute: number; second: number }
/** 时间输入：Date、毫秒数或可被 Date.parse 解析的字符串；null/undefined 视为无效。 */
export type TimeInput = Date | number | string | null | undefined
/** 展示格式化选项：null 表示省略该部分。 */
export interface FormatZoneOptions {
  dateStyle?: 'full' | 'long' | 'medium' | 'short' | null
  timeStyle?: 'full' | 'long' | 'medium' | 'short' | null
}

type DisplayStyle = 'full' | 'long' | 'medium' | 'short' | null

// 与服务端 validateSystemSettings 的拒绝条件保持一致：空、过长、含 NUL/CR/LF/空格、
// 非 IANA 名称都视为无效，避免使用一个服务端不可能保存的值来解析或展示时间。
export function isValidTimeZone(zone: unknown): zone is string {
  if (typeof zone !== 'string' || zone.length === 0 || zone.length > MAX_ZONE_LENGTH) return false
  if (/[\u0000\u000d\u000a\u0020]/.test(zone)) return false
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: zone })
    return true
  } catch {
    return false
  }
}

// 无效或缺失的配置回退到与服务端默认值一致的 UTC，界面显示与查询仍可工作。
export function normalizeTimeZone(zone: unknown): string {
  return isValidTimeZone(zone) ? zone : DEFAULT_TIMEZONE
}

const partsFormatCache = new Map<string, Intl.DateTimeFormat>()
function partsFormat(zone: string): Intl.DateTimeFormat {
  let format = partsFormatCache.get(zone)
  if (!format) {
    format = new Intl.DateTimeFormat('en-US', {
      timeZone: zone,
      hourCycle: 'h23',
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    })
    partsFormatCache.set(zone, format)
  }
  return format
}

// 把 Date/number/可解析字符串统一成毫秒；无效返回 null，便于展示函数回退到 “—”。
export function toTimeMs(value: TimeInput): number | null {
  if (value instanceof Date) {
    const ms = value.getTime()
    return Number.isFinite(ms) ? ms : null
  }
  if (typeof value === 'number') return Number.isFinite(value) ? value : null
  if (typeof value === 'string') {
    const ms = Date.parse(value)
    return Number.isFinite(ms) ? ms : null
  }
  return null
}

// 取某一瞬间在指定时区的墙上时间分量。hourCycle=h23 保证午夜为 00 而不是 24。
export function zonedParts(value: Date | number | string, zone: string = DEFAULT_TIMEZONE): ZonedParts {
  const ms = toTimeMs(value)
  if (ms === null) throw new Error('时间无效')
  const parts = partsFormat(normalizeTimeZone(zone)).formatToParts(new Date(ms))
  const read = (type: string): number => {
    const part = parts.find(item => item.type === type)
    return part ? Number(part.value) : NaN
  }
  const year = read('year')
  const month = read('month')
  const day = read('day')
  const hour = read('hour') % 24
  const minute = read('minute')
  const second = read('second')
  if (![year, month, day, hour, minute, second].every(Number.isFinite)) throw new Error('时间无效')
  return { year, month, day, hour, minute, second }
}

function wallClockMs(parts: ZonedParts): number {
  return Date.UTC(parts.year, parts.month - 1, parts.day, parts.hour, parts.minute, parts.second)
}

function pad(value: number, width = 2): string {
  return String(value).padStart(width, '0')
}

// 指定瞬间所在时区相对 UTC 的偏移（毫秒，东区为正）。
export function zoneOffsetMs(value: Date | number | string, zone: string = DEFAULT_TIMEZONE): number {
  const ms = toTimeMs(value)
  if (ms === null) throw new Error('时间无效')
  const zoned = zonedParts(ms, zone)
  return wallClockMs(zoned) - Math.floor(ms / 1000) * 1000
}

const WALL_INPUT = /^(\d{4,6})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,9}))?)?$/
const ABSOLUTE_INPUT = /(?:[zZ]|[+-]\d{2}:?\d{2})$/

function wallMatches(ms: number, zone: string, target: ZonedParts): boolean {
  const parts = zonedParts(ms, zone)
  return parts.year === target.year && parts.month === target.month && parts.day === target.day &&
    parts.hour === target.hour && parts.minute === target.minute && parts.second === target.second
}

// 解析 datetime-local 的墙上时间（无时区后缀）：按“解析目标时区的本地时间”理解。
// 带 Z/偏移量或 Date/number 的输入按其绝对瞬间处理，因此存储格式始终是 UTC。
// DST 处理：
//  - 正常时间返回 adjusted:'exact'；
//  - 回拨造成的重复时间取较早的第一次出现（adjusted:'ambiguous'）；
//  - 前拨造成的不存在时间按前拨前偏移量解释，即顺延到间隙之后
//    （adjusted:'nonexistent'），与服务端/浏览器常见的 “compatible” 规则一致。
export function resolveLocalInput(input: Date | number | string, zone: string = DEFAULT_TIMEZONE): LocalInputResolution {
  if (input instanceof Date || typeof input === 'number') {
    const ms = toTimeMs(input)
    if (ms === null) throw new Error('时间格式无效')
    return { ms, adjusted: 'absolute' }
  }
  if (typeof input !== 'string') throw new Error('时间格式无效')
  const text = input.trim()
  if (!text) throw new Error('时间格式无效')
  if (ABSOLUTE_INPUT.test(text)) {
    const ms = Date.parse(text)
    if (!Number.isFinite(ms)) throw new Error('时间格式无效')
    return { ms, adjusted: 'absolute' }
  }
  const match = WALL_INPUT.exec(text)
  if (!match) throw new Error('时间格式无效')
  const [, yearText, monthText, dayText, hourText, minuteText, secondText = '0'] = match
  const target: ZonedParts = {
    year: Number(yearText), month: Number(monthText), day: Number(dayText),
    hour: Number(hourText), minute: Number(minuteText), second: Number(secondText),
  }
  const wall = wallClockMs(target)
  // Date.UTC 会规范化溢出（如 2 月 30 日、24:00），用往返比较拒绝不存在的日期。
  const normalized = new Date(wall)
  if (normalized.getUTCFullYear() !== target.year || normalized.getUTCMonth() + 1 !== target.month ||
    normalized.getUTCDate() !== target.day || normalized.getUTCHours() !== target.hour ||
    normalized.getUTCMinutes() !== target.minute || normalized.getUTCSeconds() !== target.second) {
    throw new Error('时间格式无效')
  }
  const resolvedZone = normalizeTimeZone(zone)
  // 墙上时间（当作 UTC）与真实瞬间最多相差 ±14h，探测 ±26h 必然跨越最近的 DST 切换，
  // 从而同时拿到切换前后的偏移量。
  const offsets = new Set<number>()
  for (const delta of [-26 * MS_PER_HOUR, -12 * MS_PER_HOUR, 0, 12 * MS_PER_HOUR, 26 * MS_PER_HOUR]) {
    offsets.add(zoneOffsetMs(wall + delta, resolvedZone))
  }
  const candidates = [...offsets].map(offset => wall - offset).sort((left, right) => left - right)
  const matches = candidates.filter(ms => wallMatches(ms, resolvedZone, target))
  if (matches.length > 0) return { ms: matches[0], adjusted: matches.length > 1 ? 'ambiguous' : 'exact' }
  const before = zoneOffsetMs(wall - 26 * MS_PER_HOUR, resolvedZone)
  return { ms: wall - before, adjusted: 'nonexistent' }
}

export function parseLocalInputToUTC(input: Date | number | string, zone: string = DEFAULT_TIMEZONE): number {
  return resolveLocalInput(input, zone).ms
}

const formatterCache = new Map<string, Intl.DateTimeFormat>()
function displayFormatter(zone: string, dateStyle: DisplayStyle, timeStyle: DisplayStyle): Intl.DateTimeFormat {
  const key = zone + '|' + (dateStyle || '') + '|' + (timeStyle || '')
  let format = formatterCache.get(key)
  if (!format) {
    const options: Intl.DateTimeFormatOptions = { timeZone: zone, hour12: false }
    if (dateStyle) options.dateStyle = dateStyle
    if (timeStyle) options.timeStyle = timeStyle
    format = new Intl.DateTimeFormat('zh-CN', options)
    formatterCache.set(key, format)
  }
  return format
}

// 按配置时区格式化瞬间；无效时间显示 “—”。options 可传 {dateStyle,timeStyle}，
// 传 null 表示省略该部分（formatTimeInZone/formatDateInZone 即基于此）。
export function formatInZone(value: TimeInput, zone: string = DEFAULT_TIMEZONE, options: FormatZoneOptions = {}): string {
  const ms = toTimeMs(value)
  if (ms === null) return '—'
  const dateStyle: DisplayStyle = options.dateStyle === undefined ? 'medium' : options.dateStyle
  const timeStyle: DisplayStyle = options.timeStyle === undefined ? 'medium' : options.timeStyle
  return displayFormatter(normalizeTimeZone(zone), dateStyle, timeStyle).format(ms)
}

export function formatDateInZone(value: TimeInput, zone: string = DEFAULT_TIMEZONE): string {
  return formatInZone(value, zone, { dateStyle: 'medium', timeStyle: null })
}

export function formatTimeInZone(value: TimeInput, zone: string = DEFAULT_TIMEZONE): string {
  return formatInZone(value, zone, { dateStyle: null, timeStyle: 'medium' })
}

const axisFormatterCache = new Map<string, Intl.DateTimeFormat>()
// 图表时间轴/缩放条用的短格式（月-日 时:分），始终按配置时区，不依赖 ECharts 的本地格式化。
export function formatAxisInZone(value: TimeInput, zone: string = DEFAULT_TIMEZONE): string {
  const ms = toTimeMs(value)
  if (ms === null) return '—'
  const resolved = normalizeTimeZone(zone)
  let format = axisFormatterCache.get(resolved)
  if (!format) {
    format = new Intl.DateTimeFormat('zh-CN', {
      timeZone: resolved, hour12: false, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
    })
    axisFormatterCache.set(resolved, format)
  }
  return format.format(ms)
}

// 生成 datetime-local 输入框的值（YYYY-MM-DDTHH:mm），按配置时区解释。
// 秒被截断，与快速范围按钮“从整分钟开始”的语义一致。
export function formatInputInZone(value: TimeInput, zone: string = DEFAULT_TIMEZONE): string {
  const ms = toTimeMs(value)
  if (ms === null) return ''
  const parts = zonedParts(ms, zone)
  return pad(parts.year, 4) + '-' + pad(parts.month) + '-' + pad(parts.day) + 'T' + pad(parts.hour) + ':' + pad(parts.minute)
}

// 时区标签：IANA 名称 + 该瞬间的 UTC 偏移，例如 Asia/Shanghai（UTC+08:00）。
// 偏移按给定瞬间计算，夏令时地区在切换前后会显示不同偏移。
export function zoneLabel(zone: unknown, at: number = Date.now()): string {
  const resolved = normalizeTimeZone(zone)
  let offset = 0
  try {
    offset = zoneOffsetMs(at, resolved)
  } catch {
    offset = 0
  }
  const sign = offset < 0 ? '-' : '+'
  const absolute = Math.abs(offset)
  const hours = Math.floor(absolute / MS_PER_HOUR)
  const minutes = Math.floor((absolute % MS_PER_HOUR) / MS_PER_MINUTE)
  return resolved + '（UTC' + sign + pad(hours) + ':' + pad(minutes) + '）'
}

// 切换配置时区时保持绝对瞬间不变：把同一个墙上时间字符串从旧时区解释后
// 在新时区重新表达，供输入框回填；解析失败时保留原字符串交还用户修正。
export function convertZoneInput(input: string, fromZone: unknown, toZone: string = DEFAULT_TIMEZONE): string {
  const resolvedFrom = normalizeTimeZone(fromZone)
  const resolvedTo = normalizeTimeZone(toZone)
  if (resolvedFrom === resolvedTo) return typeof input === 'string' ? input : ''
  return formatInputInZone(parseLocalInputToUTC(input, resolvedFrom), resolvedTo)
}
