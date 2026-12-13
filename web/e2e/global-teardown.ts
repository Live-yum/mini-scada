// 全局收尾：结束 global-setup 启动的 server 并清理运行时文件。
import { clearRuntime, loadRuntime } from './helpers/runtime'

export default async function globalTeardown() {
  try {
    const runtime = loadRuntime()
    try { process.kill(runtime.serverPID) } catch { /* 进程已退出 */ }
  } catch { /* 未生成运行时信息 */ }
  clearRuntime()
}
