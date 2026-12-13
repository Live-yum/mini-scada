import { test } from 'vitest'
import assert from 'node:assert/strict'
import {
  blankSceneText, createEditorDoc, draftSnapshotMatches, editorHasUnsavedChanges, publishSnapshotMatches,
  publishWarningConfirmText, restoreSnapshotMatches, restoredDraftMatches, saveSnapshotMatches, sceneText, sameSceneJson,
  selectedHasUnsavedChanges, unpublishSnapshotMatches, updatedEditorDoc,
} from '../src/features/screens/screensDraft'

const screen = (over = {}) => ({ id: 'a'.repeat(32), name: '画面', slug: 'screen', mode: 'editable', version: 3, draftVersionId: 'd'.repeat(32), publishedVersionId: '', ...over })
const doc = (over = {}) => ({ id: screen().id, name: 'old', scene: null, text: null, savedScene: null, jsonDirty: false, dirty: false, version: 1, draftVersionId: '', publishedVersionId: '', stale: false, ...over })

test('blank scene text keeps the editable schema and stable formatting', () => {
  const parsed = JSON.parse(blankSceneText())
  assert.deepEqual(parsed, { schemaVersion: 1, canvas: { width: 1280, height: 720 }, mode: 'editable', layers: [{ id: 'main' }], assets: [], objects: [] })
  assert.equal(blankSceneText(), sceneText(parsed))
  assert.match(blankSceneText(), /\n {2}"schemaVersion": 1/)
})

test('editor docs start clean and track screen versions', () => {
  const current = screen()
  const created = createEditorDoc(current, { objects: [] })
  assert.equal(created.id, current.id)
  assert.equal(created.text, null)
  assert.equal(created.savedScene, created.scene)
  assert.equal(created.dirty, false)
  const snapshot = {text: 'x', savedScene: created.scene, scene: {a: 1}, jsonDirty: true, dirty: true, stale: true}
  const updated = updatedEditorDoc(created, screen({version: 4}), snapshot)
  assert.equal(updated.version, 4)
  assert.equal(updated.name, '画面')
  assert.equal(updated.savedScene, created.scene)
  assert.equal(updated.jsonDirty, true)
  assert.equal(updated.dirty, true)
  assert.equal(updatedEditorDoc(created, undefined, snapshot).version, 3)
})

test('a structurally equal undo is clean and unaffected branches need no JSON conversion',()=>{
  const resource = {toJSON(){throw Error('dirty check should not serialize')}}
  const initial = {objects:[{id:'a',style:{size:12}},{id:'b',resource}]}
  assert.equal(sameSceneJson(initial,initial),true)
  assert.equal(sameSceneJson(initial,{objects:[{id:'a',style:{size:12}},initial.objects[1]]}),true)
  assert.equal(sameSceneJson(initial,{objects:[{id:'a',style:{size:14}},initial.objects[1]]}),false)
  assert.equal(sameSceneJson(initial,{objects:[initial.objects[1],initial.objects[0]]}),false)
})

test('unsaved detection covers editor tabs and the manage selection', () => {
  const active = screen().id
  assert.equal(editorHasUnsavedChanges([doc()], active, false, false), false)
  assert.equal(editorHasUnsavedChanges([doc()], active, false, true), true)
  assert.equal(editorHasUnsavedChanges([doc({id:'b',dirty:true})], active, false, false), true)
  assert.equal(editorHasUnsavedChanges([doc({dirty:true})], active, false, false), false,'live active state takes precedence')
  assert.equal(editorHasUnsavedChanges([], active, true, false), true)
  assert.equal(selectedHasUnsavedChanges(screen(), true, false), true)
  assert.equal(selectedHasUnsavedChanges(null, true, true), false)
})

test('draft/publish/restore consistency predicates match the conflict checks', () => {
  const current = screen()
  assert.equal(draftSnapshotMatches({ versionId: current.draftVersionId, screenVersion: 3 }, current), true)
  assert.equal(draftSnapshotMatches({ versionId: current.draftVersionId, screenVersion: 2 }, current), false)
  assert.equal(saveSnapshotMatches(screen({ version: 4, draftVersionId: 'n'.repeat(32) }), 3, 'n'.repeat(32)), true)
  assert.equal(saveSnapshotMatches(undefined, 3, 'n'.repeat(32)), false)
  assert.equal(saveSnapshotMatches(screen({ version: 5 }), 3, current.draftVersionId), false)
  assert.equal(publishSnapshotMatches(screen({ version: 4, publishedVersionId: current.draftVersionId }), 3, current.draftVersionId), true)
  assert.equal(publishSnapshotMatches(screen({ version: 4, publishedVersionId: 'x' }), 3, current.draftVersionId), false)
  assert.equal(unpublishSnapshotMatches(screen({ version: 4, publishedVersionId: '' }), 3), true)
  assert.equal(unpublishSnapshotMatches(screen({ version: 4, publishedVersionId: 'x' }), 3), false)
  const result = { screenId: current.id, versionId: 'r'.repeat(32), screenVersion: 5 }
  assert.equal(restoreSnapshotMatches(screen({ version: 5, draftVersionId: result.versionId }), result), true)
  assert.equal(restoreSnapshotMatches(screen({ version: 6 }), result), false)
  assert.equal(restoredDraftMatches({ versionId: result.versionId, screenVersion: 5 }, result, true), true)
  assert.equal(restoredDraftMatches({ versionId: result.versionId, screenVersion: 5 }, result, false), false)
})

test('publish warnings are formatted exactly as the confirmation dialog expects', () => {
  assert.equal(publishWarningConfirmText(null), '发布前检查发现以下警告：\n（无详情）\n\n仍要发布？')
  const message = publishWarningConfirmText([
    { code: 'A', message: '缺少测点', objectId: 'o-1' },
    { code: 'B' },
    { message: '' },
    null,
  ])
  assert.match(message, /^发布前检查发现以下警告：\n/)
  assert.match(message, /· 缺少测点（图元 o-1）/)
  assert.match(message, /· B/)
  assert.match(message, /· 警告/)
  assert.match(message, /仍要发布？$/)
})

test('large publish review keeps source and located issues above routine counts', () => {
  const unbound = Array.from({ length: 5000 }, (_, i) => ({
    code: 'UNBOUND_OBJECT', message: '图元未绑定测点或动作', objectId: 'decorative-' + i,
  }))
  const text = publishWarningConfirmText([
    ...unbound, { code: 'MGP_SOURCE_REVIEW', message: 'MGP 来源需复核' },
    { code: 'PLACEHOLDER_OBJECT', message: '请检查占位图元', objectId: 'placeholder-1' },
    { code: 'ACTION_POINT_MISSING', message: '跳转点位缺失', objectId: 'link-1', pointId: 'point-1' },
  ])
  assert.match(text, /MGP 来源需复核[\s\S]*请检查占位图元（图元 placeholder-1）/)
  assert.match(text, /跳转点位缺失（图元 link-1，测点 point-1）/)
  assert.match(text, /图元未绑定测点或动作（5000 条）（如 图元 decorative-0）/)
  assert.doesNotMatch(text, /decorative-4999/)
  assert.ok(text.length < 300)
})

test('large or unexpected server details cannot bury the source review or flood the dialog', () => {
  const text = publishWarningConfirmText([
    ...Array.from({length: 20}, (_, i) => ({code: 'WARNING_' + i, message: 'X'.repeat(50_000), objectId: 'Y'.repeat(1000)})),
    {code: 'MGP_SOURCE_REVIEW', message: '来源需复核'},
    {code: 'UNBOUND_OBJECT', message: '未绑定'},
    [], {message: {}},
  ])
  assert.match(text, /^发布前检查发现以下警告：\n· 来源需复核/)
  assert.match(text, /未绑定/)
  assert.match(text, /另有 15 类警告未展开/)
  assert.ok(text.length <= 1500)
})
