// 基准脚本（node 直接执行）不能 import TypeScript：这里用 esbuild 把请求的场景模块
// 打包成一个临时 ESM 文件，再 dynamic import 取回模块命名空间。
//
// 多个入口会被放进同一个 bundle，保证模块实例唯一：WeakMap 编译缓存、模块级共享状态
// 与导出引用不会因为“每个模块各打包一次”而分裂。临时文件无论成功失败都会清理。
import { build } from 'esbuild'
import { mkdtemp, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const scriptsRoot = dirname(dirname(fileURLToPath(import.meta.url)))
const webRoot = resolve(scriptsRoot, '..')

// bundleImport(entry) -> 该入口的模块命名空间
// bundleImport({name: entry, ...}) -> {name: 模块命名空间}，所有入口共享同一 bundle
export async function bundleImport(entries) {
 const multiple = entries !== null && typeof entries === 'object' && !Array.isArray(entries)
 const names = multiple ? Object.keys(entries) : null
 const relPaths = multiple ? Object.values(entries) : [entries]
 // 入口路径相对 web/scripts 解析（与基准脚本里的 '../src/...' 写法一致）。
 const absolutePaths = relPaths.map(rel => resolve(scriptsRoot, rel).replace(/\\/g, '/'))
 const lines = names
  ? names.map((name, index) => 'import * as module' + index + ' from ' + JSON.stringify(absolutePaths[index]) + '; export {module' + index + ' as ' + name + '};')
  : ['import * as entry from ' + JSON.stringify(absolutePaths[0]) + '; export {entry};']
 const result = await build({
  stdin: { contents: lines.join('\n'), resolveDir: webRoot, sourcefile: 'bundle-import-entry.mjs' },
  bundle: true,
  write: false,
  platform: 'node',
  format: 'esm',
  target: 'node20',
  // 迁移期允许无扩展名导入，同时解析 .ts 与 .mjs/.js。
  resolveExtensions: ['.tsx', '.ts', '.jsx', '.js', '.mjs', '.cjs', '.css', '.json'],
  logLevel: 'silent',
 })
 const dir = await mkdtemp(join(tmpdir(), 'mini-scada-bench-bundle-'))
 const file = join(dir, 'modules.mjs')
 await writeFile(file, result.outputFiles[0].text, 'utf8')
 try {
  const namespace = await import(pathToFileURL(file).href + '?bundle=' + Date.now())
  return multiple ? namespace : namespace.entry
 } finally {
  await rm(dir, { recursive: true, force: true })
 }
}
