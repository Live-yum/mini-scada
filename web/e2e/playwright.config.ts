import { defineConfig } from '@playwright/test'

// 浏览器验收骨架（计划 §3.4：ui_*/browser_* 脚本迁 Playwright）。
// 全局编排负责构建并启动临时 server、预置管理员与已发布画面；规格只做断言。
// 运行：cd web && npx playwright test -c e2e/playwright.config.ts
const projects = [
  { name: 'chromium', use: { browserName: 'chromium' as const } },
  ...(process.env.PLAYWRIGHT_INCLUDE_EDGE === '1' ? [{ name: 'edge', use: { browserName: 'chromium' as const, channel: 'msedge' as const }, testMatch: /(?:runtime-canvas-p1|editor-canvas-p1|editor-layer-object-tree|runtime-clean|alarm-admin|alarm-active-overview|alarm-lifecycle|catalog-fan-rotor|catalog-fan-spin|catalog-parameters|editor-align-increment|editor-clipboard-increment|editor-layer-increment|editor-shortcuts|editor-reusable-templates|editor-grid-snap|editor-object-depth-delta|editor-geometry-delta|editor-group-transactions|editor-native-tool-append|editor-compact-publish-review|editor-deep-link-deferred-catalog|editor-panel-baseline|workbench-alignment|workbench-workflow-followup|workbench-channel-context|screen-manager-server-pages|editor-preview-canvas-background|editor-resource-image-append|editor-draft-publish-check|editor-canvas-settings-field-history|editor-lazy-draft-open|offline-font-and-canvas-properties)\.spec\.ts/ }] : []),
]

export default defineConfig({
  testDir: './specs',
  projects,
  globalSetup: './global-setup',
  globalTeardown: './global-teardown',
  workers: 1,
  fullyParallel: false,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  reporter: [['list']],
  use: {
    viewport: { width: 1440, height: 900 },
    deviceScaleFactor: 1,
    headless: true,
    // Optional installed Chromium for isolated CI/offline environments.
    launchOptions: { executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH || undefined },
  },
})
