import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { checkFrontendBoundaries } from '../scripts/check_frontend_boundaries.mjs'

function fixture(sources) {
  const root = mkdtempSync(join(tmpdir(), 'scada-boundaries-'))
  try {
    for (const [name, body] of Object.entries(sources)) {
      const path = join(root, 'src', name)
      mkdirSync(dirname(path), { recursive: true })
      writeFileSync(path, body)
    }
    return checkFrontendBoundaries(root).violations
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
}

describe('frontend workspace boundaries', () => {
  it('permits both sides to depend on neutral scene modules and lazily loads the admin router', () => {
    expect(fixture({
      'main.ts': "import Runtime from './features/runtime/Page.vue'; import { type Route } from './app/router'; void import('./app/router')",
      'app/router.ts': "export type Route = string; void import('@/features/screens/editor/View.vue')",
      'features/runtime/Page.vue': '<script setup lang="ts">\nimport "@/shared/scene/renderer/Canvas.vue"\n</script>',
      'features/screens/editor/View.vue': '<script setup>\nimport "@/shared/scene/renderer/Canvas.vue"\n</script>',
      'shared/scene/renderer/Canvas.vue': '<script setup lang="ts">\nimport type { Scene } from "../model/types"\n</script>',
      'shared/scene/model/types.ts': 'export type Scene = object',
    })).toEqual([])
  })

  it('detects a runtime dependency through an index barrel, including across a cycle', () => {
    expect(fixture({
      'features/runtime/Page.vue': '<script setup lang="ts">\nimport "@/components/bridge"\n</script>',
      'components/bridge/index.ts': "export * from './helper'",
      'components/bridge/helper.ts': "import './index'; export { default } from '../editor/Panel.vue?raw'",
      'components/editor/Panel.vue': '<template>editing only</template>',
    })).toContain('src/features/runtime/Page.vue:2: [runtime-to-authoring] @/components/bridge -> ' +
      'components/bridge/index.ts -> components/bridge/helper.ts -> components/editor/Panel.vue')
  })

  it('detects lazy authoring-to-runtime imports and renderer dependencies via legacy wrappers', () => {
    const problems = fixture({
      'features/screens/editor/Tool.ts': "export const open = () => import('@/features/runtime/popup')",
      'features/runtime/popup.ts': 'export const platform = 1',
      'shared/scene/renderer/Canvas.vue': '<script src="../../../components/neutral.js"></script>',
      'components/neutral.js': "import Panel from '@/components/editor/Panel.vue'",
      'components/editor/Panel.vue': '<template><span>editing only</span></template>',
    })
    expect(problems.join('\n')).toContain('[authoring-to-runtime] @/features/runtime/popup -> features/runtime/popup.ts')
    expect(problems.join('\n')).toContain('[renderer-to-workspace] ../../../components/neutral.js -> ' +
      'components/neutral.js -> components/editor/Panel.vue')
  })

  it('treats the screen workbench as authoring, even without type imports', () => {
    const problems = fixture({
      'features/runtime/Page.vue': '<script setup>import "@/components/screens/ScreenEditor.vue"</script>',
      'components/screens/ScreenEditor.vue': '<template>authoring only</template>',
    })
    expect(problems.join('\n')).toContain('[runtime-to-authoring] @/components/screens/ScreenEditor.vue')
  })

  it('keeps connection administration off published runtime modules, including through helpers', () => {
    const paths={
      'features/connections/Page.ts': "import './state'",
      'features/connections/state.ts': "export * from '../runtime/request'",
      'features/runtime/request.ts': "export * from '@/shared/api/requestGate'",
      'shared/api/requestGate.ts': 'export const gate = 1',
    }
    expect(fixture(paths).join('\n')).toContain('[connections-to-published-runtime] ./state -> features/connections/state.ts -> features/runtime/request.ts')
    paths['features/connections/state.ts']="export * from '@/shared/api/requestGate'"
    expect(fixture(paths)).toEqual([])
  })

  it('rejects a static router transitively loaded by the shared entrypoint', () => {
    const problems = fixture({
      'main.ts': "import App from './app/App.vue'",
      'app/App.vue': '<script setup lang="ts">\nexport { default } from "./router.js"\n</script>',
      'app/router.ts': 'export default {}',
    })
    expect(problems).toContain('src/main.ts:1: [view-eager-admin-router] ./app/App.vue -> app/App.vue -> app/router.ts')
  })

  it('preserves original layering checks and ignores strings and comments resembling code', () => {
    const problems = fixture({
      'shared/helper.ts': [
        '// import "@/features/runtime/popup"',
        'export const message = "import \'@/features/runtime/popup\'"',
        'type State = import("@/features/runtime/popup").State',
      ].join('\n'),
      'features/runtime/popup.ts': 'export type State = boolean',
    })
    expect(problems).toEqual([
      'src/shared/helper.ts:3: [shared-upward] @/features/runtime/popup -> features/runtime/popup.ts',
    ])
  })
})
