// 运行画面请求闸门与有界 JSON 请求：新操作使旧操作失效并中止；即使传输层忽略中止信号，
// 超时/取消也必须立即失败。响应体属于服务端未信任输入，对外按信封结构暴露，由调用方校验。

/** 可取消操作：current() 用于丢弃迟到的完成结果。 */
export interface RuntimeOperation {
  signal: AbortSignal
  current(): boolean
}

/** 请求闸门：begin() 开启新一代操作，cancel() 取消失效。 */
export interface RuntimeRequestGate {
  begin(): RuntimeOperation
  cancel(): void
}

export function createRuntimeRequestGate(): RuntimeRequestGate {
  let generation = 0
  let active: AbortController | undefined
  function cancel(): void {
    generation++
    active?.abort()
    active = undefined
  }
  function begin(): RuntimeOperation {
    cancel()
    const id = generation
    const controller = new AbortController()
    active = controller
    return { signal: controller.signal, current: () => id === generation && !controller.signal.aborted }
  }
  return { begin, cancel }
}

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
