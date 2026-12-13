// 有界绑定请求：即使传输层或响应体读取忽略中止信号，也保证在超时/取消后立即失败。
export function boundedBindingRequest<T>(operation: (signal: AbortSignal) => Promise<T>, controller: AbortController, timeoutMs: number): Promise<T> {
  return new Promise<T>((resolve,reject)=>{
    const signal=controller.signal
    if(signal.aborted){reject(Error('请求已取消'));return}
    let settled=false
    // 统一收敛：无论成功、失败、超时还是取消，只允许第一次结束生效并清理监听与定时器。
    const finish=(error: unknown, value?: T): void=>{
      if(settled)return
      settled=true;clearTimeout(timer);signal.removeEventListener('abort',abort)
      if(error)reject(error);else resolve(value as T)
    }
    const abort=(): void=>finish(Error('请求已取消或超时'))
    const timer=setTimeout(()=>controller.abort(),timeoutMs)
    signal.addEventListener('abort',abort,{once:true})
    // 延后一个微任务再执行操作，避免同步异常与已取消状态交叠；迟到的响应会被 settled 丢弃。
    Promise.resolve().then(()=>{if(signal.aborted)throw Error('请求已取消');return operation(signal)}).then(value=>finish(null,value),error=>finish(error || Error('请求失败')))
  })
}

/** 校验绑定保存响应：必须回显提交的画面 ID 与预期的新版本号；返回原响应。 */
export function validateBindingSave<T>(value: T, screenId: string, expectedVersion: number): T {
  // 只读断言仅用于访问字段；运行时校验顺序与错误文案保持与原实现一致。
  const response = value as { screenId?: unknown; versionId?: unknown; screenVersion?: unknown }
  if(!Number.isSafeInteger(expectedVersion) || !Number.isSafeInteger(expectedVersion+1) || !value || typeof value!=='object' || response.screenId!==screenId || typeof response.versionId!=='string' || !/^[0-9a-f]{32}$/.test(response.versionId) || response.screenVersion!==expectedVersion+1)throw Error('绑定响应无效')
  return value
}
