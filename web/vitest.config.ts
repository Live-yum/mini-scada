import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath, URL } from 'node:url'

// Vitest 直接复用 Vite 的 Vue/TS 解析；现有测试按文件并行（与原 node --test 行为一致），
// 单个用例放宽到 30s（部分测试会启动真实回环 HTTP/WS 与子进程）。
export default defineConfig({
  plugins: [vue()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  test: {
    environment: 'node',
    include: ['tests/**/*.test.mjs'],
    testTimeout: 30000,
    hookTimeout: 30000,
    pool: 'forks',
  },
})
