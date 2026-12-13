import { test } from 'vitest'
import assert from 'node:assert/strict'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { build } from 'esbuild'
import { toRaw } from 'vue'
import { vueModuleURL } from './helpers/vueModuleURL.mjs'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const result = await build({
  stdin: {
    contents: `
      export { createScreensEditorContext } from './src/features/screens/screensEditorContext'
      export { useEditorDocuments } from './src/features/screens/useEditorDocuments'
      export { useScreenDraft } from './src/features/screens/useScreenDraft'
      export { useScreenPublish } from './src/features/screens/useScreenPublish'
    `,
    resolveDir: root,
    sourcefile: 'screen-write-guards.mjs',
  },
  bundle: true, write: false, format: 'esm', platform: 'node', external: ['vue'], logLevel: 'silent',
  plugins: [{ name: 'write-guard-transport-stub', setup(b) {
    b.onResolve({ filter: /^\.\.\/\.\.\/shared\/api\/client$/ }, () => ({ path: 'api', namespace: 'test-api' }))
    b.onLoad({ filter: /.*/, namespace: 'test-api' }, () => ({ contents: 'export const request=(...args)=>globalThis.__screenWriteGuardRequest(...args);' }))
  } }],
})
const code = result.outputFiles[0].text.replaceAll('from "vue"', 'from ' + JSON.stringify(vueModuleURL()))
const { createScreensEditorContext, useEditorDocuments, useScreenDraft, useScreenPublish } =
  await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))

const a = { id: 'a'.repeat(32), slug: 'screen-a', name: '画面 A', version: 2, draftVersionId: 'c'.repeat(32), publishedVersionId: '', mode: 'editable' }
const b = { id: 'b'.repeat(32), slug: 'screen-b', name: '画面 B', version: 2, draftVersionId: 'd'.repeat(32), publishedVersionId: '', mode: 'editable' }
const newDraft = 'e'.repeat(32)
const path = s => `/screens/${s.id}`
const scene = value => ({ schemaVersion: 1, canvas: { width: 1280, height: 720 }, mode: 'editable', layers: [{ id: 'main' }], assets: [], objects: [{ id: 'shape', type: 'text', geometry: { text: value } }] })
const deferred = () => {
  let resolve, reject
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail })
  return { promise, resolve, reject }
}
function setup() {
  const ctx = createScreensEditorContext()
  ctx.screens.value = [a, b]
  const draft = useScreenDraft({ ctx })
  const publish = useScreenPublish({ ctx, hasUnsavedChanges: () => false })
  draft.applyScreenScene(a, scene('A'))
  return { ctx, draft, publish }
}

test('saving a canvas-edited scene preserves preview identity and fetches only the saved screen', async () => {
  const { ctx, draft } = setup()
  const edited = scene('A edited')
  draft.editorChange(edited, '')
  const requests = []
  globalThis.__screenWriteGuardRequest = async (...args) => {
    requests.push(args)
    if (args[0] === path(a) + '/draft') return { versionId: newDraft }
    if (args[0] === path(a)) return { ...a, version: 3, draftVersionId: newDraft }
    throw Error('unexpected request: ' + args[0])
  }
  try {
    await draft.save()
    assert.equal(ctx.error.value, '')
    assert.equal(toRaw(ctx.draftPreview.value), edited, 'same scene object means the mounted editor does not reload and clear undo history')
    assert.equal(toRaw(ctx.savedScene.value), edited)
    assert.equal(ctx.draftDirty.value, false)
    assert.equal(ctx.text.value, null, 'saving does not materialize advanced JSON')
    assert.equal(ctx.selected.value.version, 3)
    assert.deepEqual(requests, [[path(a) + '/draft', 'PUT', { expectedVersion: 2, scene: edited }], [path(a)]])
  } finally { delete globalThis.__screenWriteGuardRequest }
})

test('a delayed save completion cannot change another document state', async () => {
  const { ctx, draft } = setup()
  const put = deferred()
  const requests = []
  globalThis.__screenWriteGuardRequest = async endpoint => {
    requests.push(endpoint)
    return endpoint.endsWith('/draft') ? put.promise : { ...a, version: 3, draftVersionId: newDraft }
  }
  try {
    draft.editorChange(scene('A edited'), '')
    const saving = draft.save()
    assert.equal(ctx.busy.value, true)
    const second = scene('B original')
    draft.applyScreenScene(b, second) // Simulate external selected state replacement.
    put.resolve({ versionId: newDraft })
    await saving
    assert.deepEqual(requests, [path(a) + '/draft', path(a)])
    assert.equal(ctx.selected.value.id, b.id)
    assert.equal(toRaw(ctx.savedScene.value), second)
    assert.equal(ctx.draftDirty.value, false)
    assert.equal(toRaw(ctx.draftPreview.value), second)
    assert.equal(ctx.versionStale.value, false)
    assert.equal(ctx.notice.value, '')
  } finally { delete globalThis.__screenWriteGuardRequest }
})

test('publish retries remain bound to the original target and stale approvals are dropped', async () => {
  const previousConfirm = globalThis.confirm
  for (const switchWhileWaiting of [false, true]) {
    const { ctx, draft, publish } = setup()
    const response = deferred()
    let confirmations = 0
    globalThis.confirm = () => { confirmations++; return true }
    const requests = []
    globalThis.__screenWriteGuardRequest = async (endpoint, method, body) => {
      requests.push([endpoint, method, body])
      if (method === 'POST' && !body.confirmWarnings) return response.promise
      if (method === 'POST') return {}
      return { ...a, version: 3, publishedVersionId: a.draftVersionId }
    }
    try {
      const publishing = publish.publish()
      if (switchWhileWaiting) draft.applyScreenScene(b, scene('B'))
      response.reject(Object.assign(Error('warnings'), { code: 'PUBLISH_WARNINGS' }))
      await publishing
      assert.equal(ctx.error.value, '')
      assert.equal(confirmations, switchWhileWaiting ? 0 : 1)
      assert.deepEqual(requests, switchWhileWaiting
        ? [[path(a) + '/publish', 'POST', { expectedVersion: 2 }]]
        : [[path(a) + '/publish', 'POST', { expectedVersion: 2 }], [path(a) + '/publish', 'POST', { expectedVersion: 2, confirmWarnings: true }], [path(a), undefined, undefined]])
      assert.equal(ctx.selected.value.id, switchWhileWaiting ? b.id : a.id)
    } finally { delete globalThis.__screenWriteGuardRequest; globalThis.confirm = previousConfirm }
  }
})

test('busy operation blocks tab changes, close, fetch and another execute', async () => {
  const { ctx } = setup()
  const routes = []
  const docs = useEditorDocuments({ ctx, router: { replace: next => routes.push(next), push: next => routes.push(next) } })
  const first = { ...a, scene: scene('A'), text: 'A', savedText: 'A', stale: false }
  const second = { ...b, scene: scene('B'), text: 'B', savedText: 'B', stale: false }
  docs.openDocs.value = [first, second]
  docs.activateDoc(first)
  const slow = deferred()
  const writing = ctx.execute(() => slow.promise)
  let otherOperation = false
  await ctx.execute(async () => { otherOperation = true })
  await docs.switchDoc(b.id)
  await docs.openDocById('f'.repeat(32))
  docs.closeDoc(a.id)
  assert.equal(otherOperation, false)
  assert.deepEqual(routes, [])
  assert.equal(docs.activeDocId.value, a.id)
  assert.equal(docs.openDocs.value.length, 2)
  assert.equal(ctx.busy.value, true)
  slow.resolve()
  await writing
  docs.closeDoc(a.id)
  assert.equal(docs.activeDocId.value, b.id)
  assert.equal(ctx.selected.value.id, b.id)
  assert.deepEqual(routes, [path(b) + '/edit'])
})
