// 运行画面请求闸门与有界 JSON 请求：新操作使旧操作失效并中止；即使传输层忽略中止信号，
// 超时/取消也必须立即失败。响应体属于服务端未信任输入，对外按信封结构暴露，由调用方校验。

export { createRequestGate as createRuntimeRequestGate } from '../../shared/api/requestGate'
export type { RequestOperation as RuntimeOperation, RequestGate as RuntimeRequestGate } from '../../shared/api/requestGate'

/** 服务端 JSON 信封：data 由调用方按端点校验，error 仅用于展示错误文案。 */
export interface RuntimeJSONEnvelope {
  data?: Record<string, unknown> | null
  error?: { message?: string } | null
}

export interface RuntimeJSONResult {
  response: Response
  data: RuntimeJSONEnvelope
}

// 同时约束响应头与 JSON 解析：超时与取消即使遇到忽略 AbortSignal 的实现也必须拒绝。
export async function boundedRuntimeJSON(fetcher: typeof fetch, url: string, options: RequestInit = {}, signal?: AbortSignal, timeoutMs = 10000): Promise<RuntimeJSONResult> {
  if (signal?.aborted) throw new DOMException('请求已取消', 'AbortError')
  const controller = new AbortController()
  let timer: ReturnType<typeof setTimeout> | undefined
  let rejectAbort: (reason: unknown) => void = () => {}
  const aborted = new Promise<never>((_, reject) => { rejectAbort = reject })
  const cancel = (): void => { controller.abort(); rejectAbort(new DOMException('请求已取消', 'AbortError')) }
  signal?.addEventListener('abort', cancel, { once: true })
  const expired = new Promise<never>((_, reject) => {
    timer = setTimeout(() => { reject(new Error('运行画面请求超时')); controller.abort() }, timeoutMs)
  })
  try {
    return await Promise.race<RuntimeJSONResult>([
      (async () => {
        const response = await fetcher(url, { ...options, signal: controller.signal })
        const data = await response.json() as RuntimeJSONEnvelope
        return { response, data }
      })(),
      expired,
      aborted,
    ])
  } finally {
    clearTimeout(timer)
    signal?.removeEventListener('abort', cancel)
  }
}
