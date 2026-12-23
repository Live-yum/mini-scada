import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse, compileScript} from '@vue/compiler-sfc'
import {createRenderer, nextTick} from 'vue'
import {
  COMMIT_PART_SIZE, COMMIT_RECORD_TTL_MS, IMPORT_COMMIT_STORAGE_KEY, MAX_BATCH_COMMIT, MAX_COMMIT_RECORD_SCREENS, applyCommitPart,
  commitPartSlice, commitPartTotal, commitRecordCounts, createCommitRecord, isValidBatchId, isValidVersion,
  loadStoredCommitRecord, markCommitInterrupted, normalizeStage, parseCommitRecord, prepareCommitAttempt,
  previewScreens, reconcileCommitRecord, remainingStageScreens, requireBatchChosenScreens, requireChosenScreens,
  resumableCommitScreens, resumableStageScreens, retryableCommitScreens, stageCommitScreens, stagePerScreenCommitScreens,
  storeCommitRecord, validatePerScreenCommitResponse, validateRestoredStage, validateRetryResponse,
  validateServerBatch, validateStageCancelResponse,
} from '../src/features/screens/screensImport'

const stage = (screens) => ({ id: 'a'.repeat(32), version: 2, diagnostics: [], screens })
const screen = (id, include = true, conflict = 'fail') => ({ id, sourcePath: id + '.json', name: 'n-' + id, objectCount: 1, diagnostics: [], slug: 's-' + id, include, conflict })

test('normalizeStage assigns stable slugs, includes all screens and keeps the fail conflict policy', () => {
  const input = stage([screen('1'), screen('2')])
  const result = normalizeStage(input)
  assert.deepEqual(result.screens.map(s => s.slug), ['import-1', 'import-2'])
  assert.deepEqual(result.screens.map(s => s.include), [true, true])
  assert.deepEqual(result.screens.map(s => s.conflict), ['fail', 'fail'])
  assert.equal(result.version, 2)
  assert.equal(result.id, input.id)
  assert.deepEqual(input.screens.map(s => s.slug), ['s-1', 's-2'], 'input is not mutated')
})

test('validateRestoredStage rejects malformed restore responses', () => {
  const id = 'a'.repeat(32)
  assert.equal(validateRestoredStage(stage([screen('1')]), id).screens.length, 1)
  for (const bad of [null, {}, { ...stage([screen('1')]), id: 'b'.repeat(32) }, { ...stage([]), version: 0 }, { ...stage([]), version: '1' }, { ...stage([]), screens: null }]) {
    assert.throws(() => validateRestoredStage(bad, id), { message: '暂存批次响应无效' })
  }
})

test('commit selections only include checked screens and add the conflict policy for per-screen commits', () => {
  const batch = stage([screen('1'), { ...screen('2'), include: false }, { ...screen('3'), conflict: 'rename' }])
  assert.deepEqual(stageCommitScreens(batch), [
    { id: '1', name: 'n-1', slug: 's-1' },
    { id: '3', name: 'n-3', slug: 's-3' },
  ])
  assert.deepEqual(stagePerScreenCommitScreens(batch).map(s => s.nameConflict), ['fail', 'rename'])
})

test('batch commit limits use the 100 screen API budget', () => {
  assert.equal(COMMIT_PART_SIZE, 100)
  assert.equal(MAX_BATCH_COMMIT, 100)
  assert.equal(commitPartTotal(0), 0)
  assert.equal(commitPartTotal(1), 1)
  assert.equal(commitPartTotal(100), 1)
  assert.equal(commitPartTotal(201), 3)
  assert.equal(commitPartSlice([1, 2, 3], 1).length, 3)
  assert.throws(() => requireChosenScreens([]), { message: '请至少选择一个画面' })
  assert.deepEqual(requireChosenScreens([1]), [1])
  assert.throws(() => requireBatchChosenScreens(new Array(101).fill(0)), { message: '整批提交最多 100 个画面，请使用逐画面提交（自动分批）' })
  assert.equal(requireBatchChosenScreens(new Array(100).fill(0)).length, 100)
})

test('per-screen commit validation requires the exact version bump and known statuses', () => {
  const ok = { version: 4, committed: 1, failed: 0, screens: [{ id: '1', name: 'a', slug: 'a', status: 'committed' }] }
  assert.equal(validatePerScreenCommitResponse(ok, 3), true)
  assert.equal(validatePerScreenCommitResponse(ok, 2), false)
  assert.equal(validatePerScreenCommitResponse({ ...ok, version: 3.5 }, 3), false)
  assert.equal(validatePerScreenCommitResponse({ ...ok, committed: '1' }, 3), false)
  assert.equal(validatePerScreenCommitResponse({ ...ok, screens: null }, 3), false)
  for (const status of ['failed', 'skipped']) assert.equal(validatePerScreenCommitResponse({ ...ok, screens: [{ id: '1', name: 'a', slug: 'a', status }] }, 3), true)
  assert.equal(validatePerScreenCommitResponse({ ...ok, screens: [{ id: '1', name: 'a', slug: 'a', status: 'unknown' }] }, 3), false)
})

test('cancel/retry/batch-id validation stays strict', () => {
  assert.equal(validateStageCancelResponse({ version: 5 }, 4), true)
  assert.equal(validateStageCancelResponse({ version: 4 }, 4), false)
  assert.equal(validateStageCancelResponse(null, 4), false)
  const batchId = 'c'.repeat(32)
  assert.equal(isValidBatchId(batchId), true)
  for (const bad of ['c'.repeat(31), 'C'.repeat(32), 'g'.repeat(32), 1, null]) assert.equal(isValidBatchId(bad), false)
  assert.equal(validateRetryResponse({ batchId, screenId: 'd', version: 1 }), true)
  assert.equal(validateRetryResponse({ batchId: 'nope' }), false)
  assert.equal(isValidVersion(1), true)
  assert.equal(isValidVersion(0), false)
})

test('preview fallback and remaining screens after cancelling one staged screen', () => {
  const single = { scene: {}, diagnostics: [], objectCount: 0 }
  assert.deepEqual(previewScreens({ ...single, screens: [{ path: 'a', result: single }] }, 'one.json'), [{ path: 'a', result: single }])
  assert.deepEqual(previewScreens(single, 'one.json'), [{ path: 'one.json', result: single }])
  assert.deepEqual(remainingStageScreens([{ id: '1' }, { id: '2' }], '2'), [{ id: '1' }])
})


// ---------- D07: persisted partial commit record (pure) ----------
const hexId = char => char.repeat(32)
const cBatch = hexId('a'), cScreenA = hexId('1'), cScreenB = hexId('2'), cLiveA = hexId('3'), cLiveB = hexId('4'), cVersionA = hexId('5')
const chosenScreens = () => [
  { id: cScreenA, name: '画面一', slug: 'import-1', sourcePath: 'a.json' },
  { id: cScreenB, name: '画面二', slug: 'import-2', sourcePath: 'b.json' },
]
const partOne = (record) => applyCommitPart(record, {
  version: 2, committed: 1, failed: 1, skipped: 0, final: false,
  screens: [
    { id: cScreenA, name: '画面一', slug: 'import-1', status: 'committed', screenId: cLiveA, versionId: cVersionA },
    { id: cScreenB, name: '画面二', slug: 'import-2', status: 'failed', message: '同级画面名称已存在' },
  ],
}, 1, 2, 200)
const partTwo = (record) => applyCommitPart(record, {
  version: 3, committed: 1, failed: 0, skipped: 0, final: true,
  screens: [{ id: cScreenB, name: '画面二', slug: 'import-2', status: 'committed', screenId: cLiveB }],
}, 2, 2, 300)

test('D07: per-screen parts merge into one record and the final part marks the batch committed', () => {
  const record = createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: 100 })
  assert.ok(record)
  assert.equal(record.status, 'in-progress')
  assert.deepEqual(commitRecordCounts(record.screens), { committed: 0, failed: 0, skipped: 0, pending: 2, retried: 0, cancelled: 0 })
  const first = partOne(record)
  assert.equal(first.version, 2)
  assert.equal(first.status, 'in-progress')
  assert.equal(first.serverStatus, 'staged')
  assert.deepEqual(commitRecordCounts(first.screens), { committed: 1, failed: 1, skipped: 0, pending: 0, retried: 0, cancelled: 0 })
  assert.equal(first.screens.find(screen => screen.id === cScreenB).message, '同级画面名称已存在')
  assert.equal(first.screens.find(screen => screen.id === cScreenA).screenId, cLiveA)
  const second = partTwo(first)
  assert.equal(second.version, 3)
  assert.equal(second.status, 'committed')
  assert.equal(second.serverStatus, 'committed')
  assert.deepEqual(commitRecordCounts(second.screens), { committed: 2, failed: 0, skipped: 0, pending: 0, retried: 0, cancelled: 0 })
  const skipped = applyCommitPart(createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: 100 }), {
    version: 2, final: true,
    screens: [{ id: cScreenA, status: 'committed', screenId: cLiveA }, { id: cScreenB, status: 'skipped', message: '冲突策略跳过' }],
  }, 1, 1, 200)
  assert.deepEqual(commitRecordCounts(skipped.screens), { committed: 1, failed: 0, skipped: 1, pending: 0, retried: 0, cancelled: 0 })
  assert.deepEqual(retryableCommitScreens(skipped), [], '跳过画面不自动重试，也不会重复创建')
  assert.equal(skipped.screens.find(screen => screen.id === cScreenB).message, '冲突策略跳过')
})

test('D07: an interrupted commit keeps finished parts, survives storage round-trips and only failed items are retryable', () => {
  const interrupted = markCommitInterrupted(partOne(createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: 100 })), '网络中断', 2, Date.now())
  assert.equal(interrupted.status, 'interrupted')
  assert.equal(interrupted.stale, true)
  assert.equal(interrupted.lastError, '网络中断')
  const storage = fakeStorage()
  assert.equal(storeCommitRecord(storage, interrupted), true)
  assert.ok(storage.getItem(IMPORT_COMMIT_STORAGE_KEY), '持久记录写入存储')
  const loaded = loadStoredCommitRecord(storage)
  assert.equal(loaded.batchId, cBatch)
  assert.equal(loaded.version, 2)
  assert.equal(loaded.status, 'interrupted')
  assert.equal(loaded.screens.find(screen => screen.id === cScreenB).status, 'failed')
  assert.equal(storeCommitRecord(storage, null), true)
  assert.equal(loadStoredCommitRecord(storage), null)
  for (const bad of ['not-json', '{}', JSON.stringify({ batchId: 'x', version: 1, screens: [] })]) assert.equal(parseCommitRecord(bad), null)
  const tooMany = { ...interrupted, screens: new Array(MAX_COMMIT_RECORD_SCREENS + 1).fill(interrupted.screens[0]) }
  assert.equal(parseCommitRecord(JSON.stringify(tooMany)), null)
  const longMessage = parseCommitRecord(JSON.stringify({ ...interrupted, lastError: 'x'.repeat(5000) }))
  assert.equal(longMessage.lastError.length, 500, '持久记录字段有界')
})

test('D07: stale stored commit records are cleaned up after the TTL', () => {
  const storage = fakeStorage()
  const stale = { ...partOne(createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: 100 })), updatedMs: Date.now() - COMMIT_RECORD_TTL_MS - 1000 }
  assert.equal(storeCommitRecord(storage, stale), true)
  assert.equal(loadStoredCommitRecord(storage), null)
  assert.equal(storage.getItem(IMPORT_COMMIT_STORAGE_KEY), null, '过期本机记录已清理（服务端批次/草稿不受影响）')
  const fresh = { ...partOne(createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: Date.now() })), updatedMs: Date.now() }
  assert.equal(storeCommitRecord(storage, fresh), true)
  assert.equal(loadStoredCommitRecord(storage).batchId, cBatch, '未过期记录仍可恢复')
})

test('D07: refresh reconciles the authoritative GET /imports/:id state without losing the result rows', () => {
  const interrupted = markCommitInterrupted(partOne(createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: 100 })), '网络中断', 2, Date.now())
  const committedServer = {
    id: cBatch, status: 'committed', version: 3,
    screens: [
      { id: cScreenA, status: 'committed', diagnostics: [] },
      { id: cScreenB, status: 'failed', diagnostics: [{ code: 'COMMIT_FAILED', message: '同名画面已存在' }, { code: 'OTHER', message: '忽略' }] },
    ],
  }
  assert.equal(validateServerBatch(committedServer, cBatch), true)
  assert.equal(validateServerBatch({ ...committedServer, id: hexId('9') }, cBatch), false)
  assert.equal(validateServerBatch({ ...committedServer, status: '' }, cBatch), false)
  const reconciled = reconcileCommitRecord(interrupted, committedServer, 500)
  assert.equal(reconciled.status, 'committed')
  assert.equal(reconciled.serverStatus, 'committed')
  assert.equal(reconciled.stale, false)
  assert.equal(reconciled.version, 3)
  assert.equal(reconciled.screens.find(screen => screen.id === cScreenA).status, 'committed')
  assert.equal(reconciled.screens.find(screen => screen.id === cScreenB).message, '同名画面已存在')
  assert.deepEqual(retryableCommitScreens(reconciled).map(screen => screen.id), [cScreenB], '仅失败画面可重试')
  assert.deepEqual(resumableCommitScreens(reconciled), [], '已提交批次没有可继续提交画面')
  const retried = { ...reconciled, screens: reconciled.screens.map(screen => screen.id === cScreenB ? { ...screen, status: 'retried' } : screen) }
  assert.deepEqual(retryableCommitScreens(retried), [], '重试后的画面不再重复提供重试入口')
  const cancelledServer = { ...committedServer, status: 'cancelled', screens: committedServer.screens.map(screen => ({ ...screen, status: 'cancelled', diagnostics: [] })) }
  const cancelled = reconcileCommitRecord(interrupted, cancelledServer, 700)
  assert.equal(cancelled.status, 'cancelled')
  assert.equal(cancelled.serverStatus, 'cancelled')
  assert.deepEqual(retryableCommitScreens(cancelled), [], '取消的批次没有可重试画面')
  assert.deepEqual(resumableCommitScreens(cancelled), [], '取消的批次不能继续提交')
})

test('D07: a still-staged interrupted batch resumes only the screens the server still has staged (network/version conflict)', () => {
  const record = createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: 100 })
  const interrupted = markCommitInterrupted(partOne(record), '导入批次状态或版本已变化', 2, 400)
  const stagedServer = {
    id: cBatch, status: 'staged', version: 3,
    screens: [
      { id: cScreenA, status: 'committed', diagnostics: [] },
      { id: cScreenB, status: 'staged', diagnostics: [] },
    ],
  }
  const reconciled = reconcileCommitRecord(interrupted, stagedServer, 500)
  assert.equal(reconciled.version, 3, '以服务端版本为准')
  assert.equal(reconciled.status, 'interrupted')
  assert.equal(reconciled.serverStatus, 'staged')
  assert.deepEqual(resumableCommitScreens(reconciled).map(screen => screen.id), [cScreenB])
  const restoredStage = { id: cBatch, version: 3, diagnostics: [], screens: [{ id: cScreenA, name: '画面一', slug: 'import-1', include: true, conflict: 'fail', status: 'committed' }, { id: cScreenB, name: '画面二', slug: 'import-2', include: true, conflict: 'fail', status: 'staged' }] }
  assert.deepEqual(resumableStageScreens(restoredStage, reconciled).map(screen => screen.id), [cScreenB])
  assert.deepEqual(stagePerScreenCommitScreens(restoredStage, { pendingOnly: true }).map(screen => screen.id), [cScreenB], '已成功画面不会再次提交')
  assert.equal(stagePerScreenCommitScreens(restoredStage).length, 2, '默认参数保持旧行为')
  const resumed = prepareCommitAttempt(reconciled, { batchId: cBatch, version: 3, screens: [{ id: cScreenB, name: '画面二', slug: 'import-2', sourcePath: 'b.json' }], now: 600 })
  assert.equal(resumed.version, 3)
  assert.equal(resumed.status, 'in-progress')
  assert.deepEqual(commitRecordCounts(resumed.screens), { committed: 1, failed: 0, skipped: 0, pending: 1, retried: 0, cancelled: 0 }, '已成功画面保留在记录中')
  assert.deepEqual(resumableCommitScreens(reconciled).map(screen => screen.id), [cScreenB])
})
test('D07: invalid part responses never silently corrupt the record version', () => {
  const record = createCommitRecord({ batchId: cBatch, version: 1, screens: chosenScreens(), now: 100 })
  assert.equal(validatePerScreenCommitResponse({ version: 2, committed: 1, failed: 1, screens: [{ id: cScreenA, name: 'a', slug: 'a', status: 'committed' }] }, 2), false, '版本必须恰好 +1')
  assert.equal(applyCommitPart(record, { version: 2, screens: 'bad' }, 1, 1), null)
  assert.equal(applyCommitPart(record, { version: 2, screens: [{ id: 'not-a-batch-screen', status: 'committed' }], final: false }, 1, 1).status, 'in-progress', '未知画面被忽略')
})

// ---------- D07 import workspace integration (real Screens.vue + import panel) ----------
// Mount the production page with only the API and canvas engine replaced. This
// proves the partial commit results/retry UI no longer depends on the transient
// stage object and that a page reload recovers the authoritative batch state.
const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const importVirtual = {
  'leafer-ui': 'export const Run = undefined; export class Leafer { constructor(){this.shapes=[];globalThis.__importTestDraw=this} add(s){this.shapes.push(s)} remove(s){const i=this.shapes.indexOf(s);if(i>=0)this.shapes.splice(i,1)} destroy(){} }\nclass Shape { constructor(p){Object.assign(this,p);this.handlers={}} on(k,f){this.handlers[k]=f} }\nexport class Rect extends Shape {} export class Ellipse extends Shape {} export class Text extends Shape {} export class Image extends Shape {} export class Line extends Shape {} export class Group extends Shape { children=[];add(child){this.children.push(child)} }\nexport const PointerEvent={DOWN:"down"}, DragEvent={END:"end"}',
  'vue-router': 'export function useRouter(){return globalThis.__importTestRouter}',
  'test-api': 'export function request(...args){return globalThis.__importTestRequest(...args)} export function upload(...args){return globalThis.__importTestUpload(...args)} export function download(...args){return globalThis.__importTestDownload(...args)}',
  'test-stub': 'export default {render(){return null}}',
}
const importBundle = await build({
  entryPoints: [resolve(webRoot, 'src/features/screens/pages/Screens.vue')], bundle: true, write: false, format: 'esm', platform: 'node', external: ['vue'], logLevel: 'silent',
  plugins: [elementPlusStub, { name: 'import-test', setup(b) {
    b.onResolve({ filter: /^(leafer-ui|vue-router)$/ }, args => ({ path: args.path, namespace: 'test-virtual' }))
    b.onResolve({ filter: /^(?:\.\.\/)+(?:shared\/)?api\/client$/ }, () => ({ path: 'test-api', namespace: 'test-virtual' }))
    b.onResolve({ filter: /(?:ScenePreview|ScreenVersions)\.vue$/ }, () => ({ path: 'test-stub', namespace: 'test-virtual' }))
    b.onLoad({ filter: /.*/, namespace: 'test-virtual' }, args => ({ contents: importVirtual[args.path], loader: 'js' }))
    b.onLoad({ filter: /\.vue$/ }, async args => {
      const source = await readFile(args.path, 'utf8'), descriptor = parse(source, { filename: args.path }).descriptor
      return { contents: compileScript(descriptor, { id: args.path, inlineTemplate: true }).content, loader: 'ts', resolveDir: resolve(args.path, '..') }
    })
  }}],
})
const importVueURL = vueModuleURL()
const importCode = importBundle.outputFiles[0].text.replaceAll('from "vue"', 'from ' + JSON.stringify(importVueURL))
const { default: ScreensPage } = await import('data:text/javascript;base64,' + Buffer.from(importCode).toString('base64'))

class ImportNode {
  constructor(type) { this.type = type; this.children = []; this.props = {}; this.parent = null; this.text = ''; this.style = {}; this.dataset = {}; this.value = ''; this.listeners = {}; this.tagName = type.toUpperCase() }
  get options() { return this.children.filter(child => child.type === 'option') }
  addEventListener(name, fn) { (this.listeners[name] ??= []).push(fn) }
  removeEventListener() {}
  setAttribute(name, value) { this.props[name] = value }
  removeAttribute(name) { delete this.props[name] }
}
class ImportInput extends ImportNode {}
const importRenderer = createRenderer({
  createElement(type) { return type === 'input' ? new ImportInput(type) : new ImportNode(type) },
  createText(text) { const n = new ImportNode('#text'); n.text = text; return n },
  createComment(text) { const n = new ImportNode('#comment'); n.text = text; return n },
  setText(n, text) { n.text = text }, setElementText(n, text) { n.text = text; n.children = [] },
  parentNode(n) { return n.parent }, nextSibling(n) { if (!n.parent) return null; const list = n.parent.children; return list[list.indexOf(n) + 1] || null },
  insert(n, parent, anchor) { if (n.parent) { const index = n.parent.children.indexOf(n); if (index >= 0) n.parent.children.splice(index, 1) } n.parent = parent; const index = anchor ? parent.children.indexOf(anchor) : -1; if (index < 0) parent.children.push(n); else parent.children.splice(index, 0, n) },
  remove(n) { if (n.parent) { const index = n.parent.children.indexOf(n); if (index >= 0) n.parent.children.splice(index, 1); n.parent = null } },
  patchProp(n, key, old, value) { n.props[key] = value; if (key === 'value') n.value = value; if (key === 'data-editor-key') n.dataset.editorKey = value },
})
const importSettle = async (rounds = 16) => { for (let i = 0; i < rounds; i++) { await Promise.resolve(); await nextTick() } }
function importNodes(root, match = () => true) { return [root, ...root.children.flatMap(child => importNodes(child, match))].filter(match) }
function importLabel(n) { return [n.text, ...n.children.map(importLabel)].join('') }
function importButton(root, text) { return importNodes(root).find(n => n.type === 'button' && importLabel(n) === text) }
function importClick(n) { assert.ok(n, 'control exists'); const fn = n.props.onClick; assert.equal(typeof fn, 'function'); fn({ target: n, preventDefault() {}, stopPropagation() {} }) }
function fakeStorage() {
  const map = new Map()
  return { getItem: key => map.has(key) ? map.get(key) : null, setItem: (key, value) => { map.set(key, String(value)) }, removeItem: key => { map.delete(key) }, clear: () => map.clear(), entries: () => [...map.entries()] }
}

const importBatchId = 'a'.repeat(32), importRetryBatchId = 'b'.repeat(32), importRetryScreenId = 'c'.repeat(32)
const importScreenOne = '1'.repeat(32), importScreenTwo = '2'.repeat(32), importLiveScreen = '3'.repeat(32), importLiveVersion = '4'.repeat(32), importScreenId = '5'.repeat(32)
const importFile = { name: 'sample.zip' }
const importStageResponse = () => ({
  id: importBatchId, version: 1, status: 'partial', diagnostics: [], candidateCount: 2, candidateIssueCount: 1,
  screens: [
    { id: importScreenOne, sourcePath: 'a.json', name: '画面一', objectCount: 2, diagnostics: [] },
    { id: importScreenTwo, sourcePath: 'b.json', name: '画面二', objectCount: 2, diagnostics: [] },
  ],
})
const importReportResponse = () => ({
  batch: { id: importBatchId, kind: 'zip', mode: 'editable', status: 'committed', version: 2 },
  screens: [
    { id: importScreenOne, name: '画面一', sourcePath: 'a.json', status: 'committed', candidates: 0, confirmed: 0, pending: 0 },
    { id: importScreenTwo, name: '画面二', sourcePath: 'b.json', status: 'failed', candidates: 0, confirmed: 0, pending: 0 },
  ],
  candidates: { total: 0, confirmed: 0, pending: 0 }, mappings: 0,
  diagnostics: { bySeverity: {}, byCode: [] }, unresolved: { items: [], truncated: false },
})
const importServerBatch = () => ({
  id: importBatchId, kind: 'zip', mode: 'editable', status: 'committed', version: 2, createdMs: 1,
  screens: [
    { id: importScreenOne, sourcePath: 'a.json', name: '画面一', status: 'committed', objectCount: 0, diagnostics: [] },
    { id: importScreenTwo, sourcePath: 'b.json', name: '画面二', status: 'failed', objectCount: 0, diagnostics: [{ severity: 'error', code: 'COMMIT_FAILED', message: '同级画面名称已存在' }] },
  ],
  diagnostics: [],
})
function installImportApi() {
  const storage = fakeStorage()
  const counters = { commits: 0, retries: 0, refreshes: 0 }
  const commitCalls = []
  globalThis.__importTestRequest = async (path, method = 'GET', body) => {
    if (path === '/screens' || path.startsWith('/screens?')) return { items: [{ id: importScreenId, name: 'capability', slug: 'capability', mode: 'editable', version: 1, draftVersionId: 'd'.repeat(32), publishedVersionId: '' }], total: 1, page: 1, pageSize: 200 }
    if (path === '/screens/folders') return { items: [] }
    if (path === '/imports' && method === 'GET') return { items: [] }
    if (path === '/settings') return {}
    if (/^\/imports\/[0-9a-f]{32}\/report$/.test(path)) return importReportResponse()
    if (/^\/imports\/[0-9a-f]{32}\/screens\/[0-9a-f]{32}\/candidates/.test(path)) return { items: [], more: false, offset: 0, version: 1 }
    if (path === '/imports/' + importBatchId + '/commit/per-screen' && method === 'POST') {
      counters.commits++
      commitCalls.push(JSON.parse(JSON.stringify(body)))
      return { version: body.expectedVersion + 1, committed: 1, failed: 1, skipped: 0, final: true, screens: [
        { id: importScreenOne, name: '画面一', slug: 'import-1', status: 'committed', screenId: importLiveScreen, versionId: importLiveVersion },
        { id: importScreenTwo, name: '画面二', slug: 'import-2', status: 'failed', message: '同级画面名称已存在' },
      ] }
    }
    if (path === '/imports/' + importBatchId && method === 'GET') { counters.refreshes++; return importServerBatch() }
    if (path === '/imports/' + importBatchId + '/screens/' + importScreenTwo + '/retry' && method === 'POST') { counters.retries++; return { batchId: importRetryBatchId, screenId: importRetryScreenId, version: 1 } }
    if (path === '/imports/' + importRetryBatchId && method === 'GET') return { id: importRetryBatchId, kind: 'zip', mode: 'editable', status: 'staged', version: 1, createdMs: 2, diagnostics: [], screens: [{ id: importRetryScreenId, sourcePath: 'b.json', name: '画面二', objectCount: 2, diagnostics: [] }] }
    if (path === '/imports/' + importRetryBatchId + '/commit/per-screen' && method === 'POST') return { version: body.expectedVersion + 1, committed: 1, failed: 0, skipped: 0, final: true, screens: [{ id: importRetryScreenId, name: '画面二', slug: 'import-2', status: 'committed', screenId: importLiveScreen, versionId: importLiveVersion }] }
    throw Error('unexpected request ' + method + ' ' + path)
  }
  globalThis.__importTestUpload = async path => { if (path === '/imports/stage') return importStageResponse(); if (path === '/imports/preview') return { scene: {}, diagnostics: [], objectCount: 0 }; throw Error('unexpected upload ' + path) }
  return { storage, counters, commitCalls }
}
function installImportGlobals(storage) {
  globalThis.HTMLInputElement = ImportInput
  globalThis.window = { addEventListener() {}, removeEventListener() {}, localStorage: storage }
  globalThis.localStorage = storage
  globalThis.document = { activeElement: null }
  globalThis.confirm = () => true
  globalThis.__importTestRouter = { beforeEach() { return () => {} } }
}
function cleanupImportGlobals() {
  for (const key of ['HTMLInputElement', 'window', 'localStorage', 'document', 'confirm', '__importTestRouter', '__importTestRequest', '__importTestUpload', '__importTestDraw']) delete globalThis[key]
}
async function mountScreensPage() { const host = new ImportNode('root'), app = importRenderer.createApp(ScreensPage); app.mount(host); await importSettle(20); return { host, app } }

test('D07: partial per-screen results and retry survive the cleared stage and a page reload', async () => {
  const api = installImportApi()
  installImportGlobals(api.storage)
  const first = await mountScreensPage()
  try {
    const fileInput = importNodes(first.host).find(n => n.type === 'input' && n.props.type === 'file')
    assert.ok(fileInput, '文件选择框存在')
    fileInput.props.onChange({ target: { files: [importFile] } })
    await importSettle()
    importClick(importButton(first.host, '准备导入'))
    await importSettle(20)
    assert.match(importLabel(first.host), /a\.json/, '暂存批次已展开')
    importClick(importButton(first.host, '逐画面提交（允许部分成功）'))
    await importSettle(24)
    assert.equal(api.counters.commits, 1)
    const committedText = importLabel(first.host)
    assert.match(committedText, /最近一次逐画面提交结果/, '提交结果独立于暂存预览保留')
    assert.match(committedText, /成功 1 个，失败 1 个/)
    assert.match(committedText, /同级画面名称已存在/, '失败原因可见')
    assert.match(committedText, /画面二/, '失败画面可定位')
    assert.doesNotMatch(committedText, /取消暂存/, '暂存预览已清空')
    assert.doesNotMatch(committedText, /逐画面提交（允许部分成功）/, '提交按钮随暂存消失')
    const retryButtons = () => importNodes(first.host).filter(n => n.type === 'button' && importLabel(n) === '重试')
    assert.equal(retryButtons().length, 1, '仅失败画面提供重试')

    // Reload: the persisted result record is restored and reconciled with the
    // existing GET /imports/:id endpoint instead of depending on in-memory stage.
    first.app.unmount()
    await importSettle()
    const second = await mountScreensPage()
    try {
      const recovered = importLabel(second.host)
      assert.match(recovered, /最近一次逐画面提交结果/, '刷新后恢复提交结果')
      assert.match(recovered, /同级画面名称已存在/, '刷新后恢复失败原因')
      assert.equal(api.counters.commits, 1, '刷新不会重复创建已成功画面')
      const recoveredRetry = importNodes(second.host).filter(n => n.type === 'button' && importLabel(n) === '重试')
      assert.equal(recoveredRetry.length, 1, '恢复后失败画面仍可重试')
      importClick(recoveredRetry[0])
      await importSettle(24)
      assert.equal(api.counters.retries, 1, '只重试失败画面')
      assert.equal(api.commitCalls.length, 1, '重试不会重新提交成功画面')
      assert.match(importLabel(second.host), /逐画面提交（允许部分成功）/, '重试批次已打开供检查')
      assert.match(importLabel(second.host), /已生成重试暂存批次/)
    } finally {
      second.app.unmount()
    }
  } finally {
    cleanupImportGlobals()
  }
})
