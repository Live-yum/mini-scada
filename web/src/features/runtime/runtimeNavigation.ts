// 运行画面跳转的纯函数：校验版本查询参数与跳转响应，只生成站内路径。
// 响应字段来自服务端，属于不可信输入，因此对外以 unknown 接收并逐字段运行时校验。
const ID = /^[0-9a-f]{32}$/, SLUG = /^[a-z0-9][a-z0-9-]{0,79}$/

/** 从 location.search 中提取唯一且合法的目标版本；没有 version 参数时返回空串。 */
export function expectedNavigationVersion(search: unknown): string {
 const query=new URLSearchParams(typeof search==='string'?search:'')
 if(!query.has('version'))return ''
 const versions=query.getAll('version')
 if(versions.length!==1||!ID.test(versions[0]))throw Error('跳转目标版本无效')
 return versions[0]
}

/** 校验跳转响应与当前画面、对象、目标一致，并返回本地绝对路径。 */
export function navigationPath(value: unknown, sourceVersion: string, objectId: string, expectedTarget: string, trigger?:'click'|'dblclick'): string {
 // 只读类型断言仅用于访问字段，运行时仍按原顺序逐项校验（校验失败逻辑与文案不变）。
 const data = value as { versionId?: unknown; objectId?: unknown; targetScreenId?: unknown; targetVersionId?: unknown; targetSlug?: unknown; trigger?:unknown }
 if(!value||typeof value!=='object'||Array.isArray(value)||data.versionId!==sourceVersion||data.objectId!==objectId||data.targetScreenId!==expectedTarget||data.trigger!==trigger||!ID.test((data.targetScreenId as string | undefined)||'')||!ID.test((data.targetVersionId as string | undefined)||'')||!SLUG.test((data.targetSlug as string | undefined)||''))throw Error('跳转响应与当前画面不一致')
 return `/view/${data.targetSlug as string}?version=${data.targetVersionId as string}`
}
