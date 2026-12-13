// 画面版本分页校验。revision 为 SQLite int64，可能超出 JS 安全整数范围，
// 因此全程保持字符串；服务端数据不可信，入参为 unknown，校验后断言返回类型。
const maxRevision = 9223372036854775807n

/** 校验单个 revision 游标为 [1, 2^63-1] 内的十进制字符串并转成 BigInt。 */
function revision(value: unknown): bigint {
  if (typeof value !== 'string' || !/^[1-9]\d{0,18}$/.test(value)) throw Error('画面版本分页数据无效')
  const number = BigInt(value)
  if (number > maxRevision) throw Error('画面版本分页数据无效')
  return number
}

export interface ScreenVersionItem { id: string; revision: string; createdMs: number; draft: boolean; published: boolean; publishedMs?:number; publisher?:string; publishNote?:string }
export interface ScreenVersionPage { screenVersion: number; items: ScreenVersionItem[]; nextBefore: string | null }

/** 校验一页画面版本列表：版本号、倒序 revision、唯一 id、时间与非负整数等；返回同一对象引用。 */
export function validateVersionPage(data: unknown, before: string | null): ScreenVersionPage {
  // 与旧实现相同的短路顺序：先拒绝空值，再校验版本号、items 数组与数量。
  if (!data) throw Error('画面版本列表格式无效')
  const page = data as { screenVersion?: unknown; items?: unknown; nextBefore?: unknown }
  if (!Number.isSafeInteger(page.screenVersion) || (page.screenVersion as number) < 1 || !Array.isArray(page.items) || page.items.length > 50) throw Error('画面版本列表格式无效')
  const items = page.items as unknown[]
  let last = before === null ? maxRevision + 1n : revision(before)
  const seen = new Set<string>()
  for (const item of items) {
    // revision 先校验：null/非对象输入会在此处抛出与旧实现一致的错误。
    const candidate = item as { id?: unknown; revision?: unknown; createdMs?: unknown; draft?: unknown; published?: unknown } | null
    const value = revision(candidate?.revision)
    // revision 已拒绝 null 输入，此处用只读断言继续读取其余字段。
    const row = candidate as { id?: unknown; revision?: unknown; createdMs?: unknown; draft?: unknown; published?: unknown }
    if (value >= last || typeof row.id !== 'string' || !/^[a-f0-9]{32}$/.test(row.id) || seen.has(row.id) || !Number.isSafeInteger(row.createdMs) || (row.createdMs as number) < 0 || typeof row.draft !== 'boolean' || typeof row.published !== 'boolean') throw Error('画面版本列表格式无效')
    seen.add(row.id)
    last = value
  }
  if (page.nextBefore !== null) {
    const next = revision(page.nextBefore)
    if (!items.length || next !== last) throw Error('画面版本分页游标无效')
  }
  return data as ScreenVersionPage
}
