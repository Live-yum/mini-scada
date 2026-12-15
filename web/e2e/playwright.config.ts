import { defineConfig } from '@playwright/test'

// 浏览器验收骨架（计划 §3.4：ui_*/browser_* 脚本迁 Playwright）。
// 全局编排负责构建并启动临时 server、预置管理员与已发布画面；规格只做断言。
// 运行：cd web && npx playwright test -c e2e/playwright.config.ts
const projects = [
  {
    name: 'chromium',
    use: {
      browserName: 'chromium' as const,
      // Do not let an offline Chromium override silently replace Edge.
      launchOptions: { executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH || undefined },
    },
  },
  ...(process.env.PLAYWRIGHT_INCLUDE_EDGE === '1' ? [{
    name: 'edge',
    use: {
      browserName: 'chromium' as const,
      channel: 'msedge' as const,
      launchOptions: { executablePath: process.env.PLAYWRIGHT_EDGE_EXECUTABLE_PATH || undefined },
    },
    testMatch: [
      '**/alarm-active-overview.spec.ts',
      '**/alarm-admin.spec.ts',
      '**/appearance.spec.ts',
      '**/leafer-engine-contract.spec.ts',
      '**/candidate-mapping.spec.ts',
      '**/alarm-lifecycle.spec.ts',
      '**/catalog-fan-rotor.spec.ts',
      '**/catalog-fan-spin.spec.ts',
      '**/catalog-parameters.spec.ts',
      '**/industrial-catalog.spec.ts',
      '**/editor-align-increment.spec.ts',
      '**/editor-canvas-p1.spec.ts',
      '**/editor-drag-repaint.spec.ts',
      '**/inline-canvas-text.spec.ts',
      '**/editor-canvas-settings-field-history.spec.ts',
      '**/editor-clipboard-increment.spec.ts',
      '**/editor-compact-publish-review.spec.ts',
      '**/editor-command-transaction-budget.spec.ts',
      '**/editor-engineering-fixture.spec.ts',
      '**/editor-deep-link-deferred-catalog.spec.ts',
      '**/editor-draft-publish-check.spec.ts',
      '**/editor-draft-recovery.spec.ts',
      '**/editor-geometry-delta.spec.ts',
      '**/editor-grid-snap.spec.ts',
      '**/editor-group-transactions.spec.ts',
      '**/editor-layer-increment.spec.ts',
      '**/editor-layer-object-tree.spec.ts',
      '**/editor-lazy-draft-open.spec.ts',
      '**/editor-native-tool-append.spec.ts',
      '**/editor-object-depth-delta.spec.ts',
      '**/editor-panel-baseline.spec.ts',
      '**/editor-preview-canvas-background.spec.ts',
      '**/editor-resource-image-append.spec.ts',
      '**/editor-reusable-templates.spec.ts',
      '**/editor-shortcuts.spec.ts',
      '**/inspector-color-rules.spec.ts',
      '**/editor-workbench-compact-copy.spec.ts',
      '**/offline-font-and-canvas-properties.spec.ts',
      '**/runtime-canvas-p1.spec.ts',
      '**/runtime-clean.spec.ts',
      '**/text-alignment-rendering.spec.ts',
      '**/screen-manager-server-pages.spec.ts',
      '**/workbench-alignment.spec.ts',
      '**/workbench-channel-context.spec.ts',
      '**/workbench-points-workspace.spec.ts',
      '**/workbench-workflow-followup.spec.ts',
    ],
  }] : []),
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
  },
})
