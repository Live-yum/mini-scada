// 只读分享令牌面板的纯函数：参数校验、分享链接构造，以及签发/撤销/复制后的固定提示文案。
const TOKEN_HEX = /^[0-9a-f]{64}$/

// 提示文案属于对外可见的稳定性文案，保持逐字不变。
export const TOKEN_ISSUED_NOTICE: string = '令牌明文只显示一次；请立即复制链接。重新发布或取消发布会自动撤销令牌。'
export const TOKEN_REVOKED_NOTICE: string = '令牌已撤销'
export const TOKEN_REVOKE_CONFIRM: string = '撤销该令牌？已交换的会话会立即失效。'
export const TOKEN_COPIED_NOTICE: string = '分享链接已复制'
export const TOKEN_CLIPBOARD_DENIED_NOTICE: string = '浏览器未允许剪贴板，请手动复制上方链接'

/** 解析有效期小时数：必须是 1–8760 的整数，否则抛出与原实现一致的错误。 */
export function parseTokenHours(value: unknown): number {
  const hours = Number(value)
  if (!Number.isInteger(hours) || hours < 1 || hours > 8760) throw Error('有效期必须为 1–8760 小时')
  return hours
}

/** 校验签发响应包含 64 位十六进制令牌明文；成功时收窄类型供调用方读取 token。 */
export function validateTokenResponse(result: unknown): result is { id: string; token: string } {
  if (!result || typeof result !== 'object') return false
  const token = (result as { token?: unknown }).token
  return typeof token === 'string' && TOKEN_HEX.test(token)
}

/** 构造只读分享链接：slug 缺省时保留 /view/ 路径，令牌放在片段中避免进入服务端日志。 */
export function viewTokenLink(origin: string, slug: string | undefined, token: string): string {
  return `${origin}/view/${encodeURIComponent(slug || '')}#token=${token}`
}

export function linkStatus(item: {revoked:boolean;expiresMs?:number}, now:number) {
  if(item.revoked) return '已撤销'
  return item.expiresMs != null && item.expiresMs <= now ? '已过期' : '有效'
}

// The API treats an omitted expiry as unlimited. Empty or invalid input must never imply that choice.
export function linkRequest(hours: unknown, unlimited: boolean) {
  return unlimited === true ? {} : { expiresInHours: parseTokenHours(hours) }
}
