// Go 集成测试入口：用 esbuild 打包 ../fixtures/runtimeColorPublishedRender.impl.mjs 后执行，
// 使实现可以依赖正在迁移为 TypeScript 的场景管线，同时保持本文件的路径与行为不变。
import { runBundled } from './helpers/runBundled.mjs'
await runBundled('./fixtures/runtimeColorPublishedRender.impl.mjs')
