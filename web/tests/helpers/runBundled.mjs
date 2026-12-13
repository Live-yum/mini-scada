import { build } from 'esbuild'
import { mkdtemp, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

// Go 集成测试通过 node 直接运行 web/tests/runtime*PublishedRender.mjs。场景管线
// 迁移为 TypeScript 后 Node 无法直接 import，因此这里用 esbuild 把真实实现
// （可含 .ts 依赖）打包成临时 ESM 文件再执行；fixture 自身的 stdin/断言/退出码
// 语义保持不变，临时文件无论成功失败都会清理。
const testsDir = dirname(dirname(fileURLToPath(import.meta.url)))

export async function runBundled(entryRel) {
  const entry = resolve(testsDir, entryRel)
  const result = await build({
    entryPoints: [entry],
    bundle: true,
    write: false,
    platform: 'node',
    format: 'esm',
    target: 'node20',
    // 兼容无扩展名导入：同时解析 .ts 与 .mjs（迁移期共存）。
    resolveExtensions: ['.tsx', '.ts', '.jsx', '.js', '.mjs', '.cjs', '.css', '.json'],
    logLevel: 'silent',
  })
  const dir = await mkdtemp(join(tmpdir(), 'mini-scada-render-fixture-'))
  const file = join(dir, 'fixture.mjs')
  await writeFile(file, result.outputFiles[0].text, 'utf8')
  try {
    await import(pathToFileURL(file).href + '?run=' + Date.now())
  } finally {
    await rm(dir, { recursive: true, force: true })
  }
}
