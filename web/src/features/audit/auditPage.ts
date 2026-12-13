// 审计分页游标校验。SQLite int64 可能超出 JS 安全整数，ID 全程保持字符串；
// 服务端返回不可信，因此入参为 unknown 并在运行时校验后断言为 AuditPage。
const maxID = 9223372036854775807n

/** 校验游标为 [1, 2^63-1] 内的十进制字符串并转成 BigInt。 */
function cursorID(value: unknown): bigint {
  if (typeof value !== 'string' || !/^[1-9]\d{0,18}$/.test(value)) throw Error('审计分页数据无效')
  const id = BigInt(value)
  if (id > maxID) throw Error('审计分页数据无效')
  return id
}

export interface AuditItem { id: string; timeMs: number; action: string; objectType: string; objectId: string; outcome: string }
export interface AuditPage { items: AuditItem[]; nextBefore: string | null }

/** 校验一页审计记录：严格倒序、无重复，nextBefore 必须与末项一致；返回同一对象引用。 */
export function validateAuditPage(data: unknown, before: string | null): AuditPage {
  // 与旧实现相同的短路顺序：先拒绝空值，再校验 items 形状。
  if (!data) throw Error('审计记录格式无效')
  const page = data as { items?: unknown; nextBefore?: unknown }
  if (!Array.isArray(page.items) || page.items.length > 50) throw Error('审计记录格式无效')
  const items = page.items as unknown[]
  let last = before === null ? maxID + 1n : cursorID(before)
  for (const item of items) {
    const id = cursorID((item as { id?: unknown } | null)?.id)
    if (id >= last) throw Error('审计分页顺序无效')
    last = id
  }
  if (page.nextBefore !== null) {
    const next = cursorID(page.nextBefore)
    if (!items.length || next !== last) throw Error('审计分页游标无效')
  }
  return data as AuditPage
}
