/** 可取消操作：current() 用于丢弃迟到的完成结果。 */
export interface RequestOperation {
  signal: AbortSignal
  current(): boolean
}

/** 请求闸门：begin() 开启新一代操作，cancel() 取消失效。 */
export interface RequestGate {
  begin(): RequestOperation
  cancel(): void
}

export function createRequestGate(): RequestGate {
  let generation = 0
  let active: AbortController | undefined
  function cancel(): void {
    generation++
    active?.abort()
    active = undefined
  }
  function begin(): RequestOperation {
    cancel()
    const id = generation
    const controller = new AbortController()
    active = controller
    return { signal: controller.signal, current: () => id === generation && !controller.signal.aborted }
  }
  return { begin, cancel }
}
