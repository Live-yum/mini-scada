import { test } from 'vitest'
import assert from 'node:assert/strict'
import {
  SCREENS_VIEW_DEFAULT, SCREENS_VIEW_KEY, SCREENS_VIEW_MODES, loadScreensViewMode, normalizeScreensViewMode,
  persistScreensViewMode, screenModeLabel, screenStatusLabels, screenUpdatedMs, screenUpdatedText,
  screensViewStorage, toggleScreensViewMode,
} from '../src/features/screens/screensViewMode'

const memoryStorage = (initial = {}) => {
  const data = new Map(Object.entries(initial))
  return { data, getItem: key => (data.has(key) ? data.get(key) : null), setItem: (key, value) => { data.set(key, String(value)) } }
}
const screen = (over = {}) => ({ id: 'a'.repeat(32), name: '画面 A', slug: 'screen-a', mode: 'editable', version: 1, draftVersionId: '', publishedVersionId: '', ...over })

test('view mode normalizes unknown values to the cards default and toggles deterministically', () => {
  assert.equal(SCREENS_VIEW_DEFAULT, 'cards')
  assert.equal(SCREENS_VIEW_KEY, 'miniscada.screens.view')
  assert.deepEqual(SCREENS_VIEW_MODES, [{ value: 'cards', label: '卡片' }, { value: 'table', label: '表格' }])
  for (const [input, expected] of [['cards', 'cards'], ['table', 'table'], ['TABLE', 'cards'], [undefined, 'cards'], [null, 'cards'], ['', 'cards'], ['grid', 'cards'], [1, 'cards'], [{}, 'cards']]) {
    assert.equal(normalizeScreensViewMode(input), expected, 'normalize ' + String(input))
  }
  assert.equal(toggleScreensViewMode('cards'), 'table')
  assert.equal(toggleScreensViewMode('table'), 'cards')
  assert.equal(toggleScreensViewMode(undefined), 'table')
})

test('view mode loads from storage, ignores corrupt values and degrades when storage is unavailable', () => {
  assert.equal(loadScreensViewMode(null), 'cards')
  assert.equal(loadScreensViewMode(memoryStorage()), 'cards')
  assert.equal(loadScreensViewMode(memoryStorage({ [SCREENS_VIEW_KEY]: 'table' })), 'table')
  assert.equal(loadScreensViewMode(memoryStorage({ [SCREENS_VIEW_KEY]: 'cards' })), 'cards')
  assert.equal(loadScreensViewMode(memoryStorage({ [SCREENS_VIEW_KEY]: 'grid' })), 'cards')
  const throwing = { getItem() { throw new Error('blocked') }, setItem() {} }
  assert.equal(loadScreensViewMode(throwing), 'cards')
  assert.equal(screensViewStorage(), null, 'no window.localStorage in the node test environment')
})

test('view mode persists the normalized value and never throws when storage fails', () => {
  const storage = memoryStorage()
  assert.equal(persistScreensViewMode('table', storage), 'table')
  assert.equal(storage.getItem(SCREENS_VIEW_KEY), 'table')
  assert.equal(persistScreensViewMode('TABLE', storage), 'cards')
  assert.equal(storage.getItem(SCREENS_VIEW_KEY), 'cards')
  assert.equal(persistScreensViewMode('table', null), 'table')
  const throwing = { getItem: () => null, setItem() { throw new Error('quota') } }
  assert.equal(persistScreensViewMode('table', throwing), 'table')
})

test('table labels reuse the card semantics for mode and draft/publish state', () => {
  assert.equal(screenModeLabel('editable'), '可编辑')
  assert.equal(screenModeLabel('appearance'), '外观')
  assert.equal(screenModeLabel('hybrid'), '混合')
  assert.equal(screenModeLabel('legacy'), 'legacy')
  assert.equal(screenModeLabel(''), '未知模式')
  assert.equal(screenModeLabel(undefined), '未知模式')
  assert.deepEqual(screenStatusLabels(screen({ draftVersionId: 'd'.repeat(32), publishedVersionId: 'p'.repeat(32) })), ['草稿', '已发布'])
  assert.deepEqual(screenStatusLabels(screen({ draftVersionId: 'd'.repeat(32) })), ['草稿', '未发布'])
  assert.deepEqual(screenStatusLabels(screen({ publishedVersionId: 'p'.repeat(32) })), ['已发布'])
  assert.deepEqual(screenStatusLabels(screen()), ['未发布'])
})

test('updated time only shows real timestamp fields and falls back to a dash', () => {
  assert.equal(screenUpdatedMs(screen()), null)
  assert.equal(screenUpdatedMs(screen({ updatedMs: 1700000000000 })), 1700000000000)
  assert.equal(screenUpdatedMs(screen({ updatedAt: '2026-12-10T00:00:00Z' })), Date.parse('2026-12-10T00:00:00Z'))
  assert.equal(screenUpdatedMs(screen({ updatedMs: 0 })), null)
  assert.equal(screenUpdatedMs(screen({ updatedMs: -1 })), null)
  assert.equal(screenUpdatedMs(screen({ updatedAt: 'not-a-time' })), null)
  assert.equal(screenUpdatedMs(screen({ updatedMs: 1700000000000, updatedAt: '2026-12-10T00:00:00Z' })), 1700000000000)
  const seen = []
  assert.equal(screenUpdatedText(screen(), ms => { seen.push(ms); return 'x' }), '—')
  assert.deepEqual(seen, [])
  assert.equal(screenUpdatedText(screen({ updatedMs: 1700000000000 }), ms => 'T' + ms), 'T1700000000000')
})
