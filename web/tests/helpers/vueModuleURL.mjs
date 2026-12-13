import { createRequire } from 'node:module'
import { pathToFileURL } from 'node:url'

// Vitest 的模块运行器会把 import.meta 包装掉，import.meta.resolve 不可用；
// 统一用 createRequire 解析包路径，再转成 file URL，供 esbuild 打包产物里的
// "from \"vue\"" 改写为可直接 import 的绝对地址。
const require = createRequire(import.meta.url)

export function vueModuleURL() {
  return pathToFileURL(require.resolve('vue')).href
}
