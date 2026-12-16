import { afterEach, expect, test, vi } from 'vitest'
import { createRenderer, defineComponent } from 'vue'
import { createSettingsState } from '../src/features/settings/systemSettingsState'

const renderer = createRenderer({
  insert() {}, remove() {}, createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
  setText() {}, setElementText() {}, parentNode: () => null, nextSibling: () => null, patchProp() {},
})
let cleanup
function mount(fetch) {
  vi.stubGlobal('fetch', fetch)
  let state
  const app = renderer.createApp(defineComponent({ setup() { state = createSettingsState(); return () => null } }))
  app.mount({})
  cleanup = () => app.unmount()
  return state
}
afterEach(() => { cleanup?.(); cleanup = undefined; vi.unstubAllGlobals() })

const doc = (days) => ({ timezone: 'Asia/Shanghai', historyRetentionDays: days })
const data = (version, days, iotdb, saved) => Response.json({ data: {
  history: { status: 'unconfigured' }, disk: { status: 'unavailable' }, iotdb,
  system: { version, settings: { ...doc(days), ...(saved ? { iotdb: saved } : {}) } },
} })
const patchResponse = (version, days) => Response.json({ data: { version, settings: doc(days) } })
const active = { configured: true, source: 'runtime', host: 'old.invalid', port: 6667, username: 'mock', hasPassword: true }
const saved = { host: 'draft.invalid', port: 6667, username: 'mock', hasPassword: true }

test('a delayed GET cannot overwrite a saved version, and a later clean restore may legitimately lower it', async () => {
  let reads = 0
  let releaseOld
  let staleSignal
  const bodies = []
  const state = mount(async (_path, opts) => {
    if (opts?.method === 'PATCH') { bodies.push(JSON.parse(String(opts.body))); return patchResponse(1, 42) }
    reads++
    if (reads === 2) { staleSignal = opts?.signal; return new Promise(resolve => { releaseOld = resolve }) }
    return reads === 3 ? data(1, 42) : data(0, 365)
  })
  expect(state.configReady.value).toBe(false)
  await state.saveRetention()
  expect(bodies).toHaveLength(0)
  await state.refresh()
  expect(state.configReady.value).toBe(true)
  const old = state.refresh()
  state.historianForm.historyRetentionDays = 42
  await state.saveRetention()
  expect(staleSignal?.aborted).toBe(true)
  expect(bodies).toEqual([{ historyRetentionDays: 42, expectedVersion: 0 }])
  releaseOld(data(0, 365))
  await old
  expect(state.saved.value.version).toBe(1)
  expect(state.historianForm.historyRetentionDays).toBe(42)
  await state.refresh()
  expect(state.saved.value.version).toBe(0)
  expect(state.historianForm.historyRetentionDays).toBe(365)
})

test('conflict retains drafts separately from fresh status and explicit reload takes the new saved revision', async () => {
  let reads = 0
  let writes = 0
  const state = mount(async (_path, opts) => {
    if (opts?.method === 'PATCH') {
      writes++
      return Response.json({ error: { code: 'CONFLICT', message: '设置已被修改，请重新读取' } }, { status: 409 })
    }
    return reads++ === 0 ? data(0, 365) : data(1, 60)
  })
  await state.refresh()
  state.historianForm.historyRetentionDays = 21
  await state.saveRetention()
  expect(state.messages.historian.error).toMatch(/被修改/)
  expect(state.configurationWarning.value).toMatch(/未提交/)
  expect(state.readError.value).toBe('')
  expect(state.historianForm.historyRetentionDays).toBe(21)
  expect(state.status.value?.system?.version).toBe(1)
  await state.saveRetention()
  expect(writes).toBe(1)
  state.reloadConfiguration()
  expect(state.configurationWarning.value).toBe('')
  expect(state.historianForm.historyRetentionDays).toBe(60)
})

test('only the reported active backend can be probed; its request carries no draft values, and a 503 readback can confirm a saved-only change', async () => {
  let reads = 0
  const probes = []
  const writes = []
  const state = mount(async (path, opts) => {
    if (String(path).endsWith('/test')) {
      probes.push(JSON.parse(String(opts?.body)))
      return Response.json({ data: { kind: 'iotdb', status: 'available' } })
    }
    if (opts?.method === 'PATCH') {
      writes.push(JSON.parse(String(opts.body)))
      return Response.json({ error: {
        code: 'HISTORIAN_UNAVAILABLE', message: '历史库切换未完成，仍使用原历史库；新配置将在重启后尝试生效',
      } }, { status: 503 })
    }
    reads++
    if (reads === 1) return data(0, 365, { ...active, source: 'saved' })
    if (reads === 2) return data(0, 365, active)
    return data(1, 365, active, saved)
  })
  await state.refresh()
  await state.testDependency()
  expect(probes).toHaveLength(0)
  await state.refresh()
  state.iotdbForm.host = 'draft.invalid'
  state.iotdbForm.username = 'mock'
  await state.testDependency()
  expect(probes).toEqual([{ kind: 'iotdb' }])
  expect(state.dependencyStatus.value).toBe('历史数据库可用')
  await state.saveIoTDB()
  expect(writes).toEqual([{ iotdb: { host: 'draft.invalid', port: 6667, username: 'mock' }, expectedVersion: 0 }])
  expect(state.messages.historian.notice).toBe('')
  expect(state.messages.historian.error).toMatch(/仍使用原历史库/)
  expect(state.status.value?.system?.settings.iotdb?.host).toBe('draft.invalid')
  expect(state.status.value?.iotdb?.host).toBe('old.invalid')
  expect(state.iotdbForm.host).toBe('draft.invalid')
})
