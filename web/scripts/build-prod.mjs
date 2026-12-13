// 生产构建包装：把 TMP/TEMP 指向仓库内临时目录，规避 Windows 下
// esbuild 删除临时文件时的权限问题（交付环境曾出现 Access is denied）。
// 仅影响本次构建进程；构建结束尝试清理临时目录，失败不视为构建失败。
import { spawnSync } from 'node:child_process'
import { mkdirSync, rmSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const tmpDir = join(webRoot, '.tmp-build-prod')
mkdirSync(tmpDir, { recursive: true })

const vite = join(webRoot, 'node_modules', 'vite', 'bin', 'vite.js')
const result = spawnSync(process.execPath, [vite, 'build'], {
  cwd: webRoot,
  stdio: 'inherit',
  env: { ...process.env, TMP: tmpDir, TEMP: tmpDir, TMPDIR: tmpDir },
})

try {
  rmSync(tmpDir, { recursive: true, force: true })
} catch {
  // Windows 上文件可能仍被占用，留给下次构建清理。
}

if (result.error) {
  console.error('生产构建启动失败：', result.error.message)
  process.exit(1)
}
process.exit(result.status ?? 1)
