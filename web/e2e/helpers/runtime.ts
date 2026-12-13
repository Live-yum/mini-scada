// e2e 运行时信息：global-setup 写入、规格读取、global-teardown 清理。
import { readFileSync, rmSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = dirname(fileURLToPath(import.meta.url))
export const RUNTIME_FILE = resolve(HERE, '..', '.runtime.json')

export interface E2ERuntime {
  baseURL: string
  viewURL: string
  session: string
  csrf: string
  screenId: string
  slug: string
  serverPID: number
  dataDir: string
}

export function loadRuntime(): E2ERuntime {
  return JSON.parse(readFileSync(RUNTIME_FILE, 'utf8')) as E2ERuntime
}

export function clearRuntime() {
  try { rmSync(RUNTIME_FILE, { force: true }) } catch { /* 不存在即已清理 */ }
}
