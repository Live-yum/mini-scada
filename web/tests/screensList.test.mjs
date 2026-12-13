import { test } from 'vitest'
import assert from 'node:assert/strict'
import {
  collectAllScreens, fetchScreenById, filterScreens, folderCreateBody, folderDropAllowed, folderLabel,
  folderPatchBody, isScreenId, mergeEditorCatalog, newScreenSlug, normalizeScreenPage, screenById, screenCreateBody, screenDetailPath,
  screenDuplicateBody, screenListQuery, screenPatchBody, screenRoute, thumbURL, upsertScreen,
} from '../src/features/screens/screensList'

const folders = [
  { id: 'f1', name: '一级', version: 1, createdMs: 1 },
  { id: 'f2', parentId: 'f1', name: '二级', version: 2, createdMs: 2 },
  { id: 'f3', parentId: 'f2', name: '三级', version: 3, createdMs: 3 },
]
const screen = (over = {}) => ({ id: 'a'.repeat(32), name: '画面 A', slug: 'screen-a', mode: 'editable', version: 1, draftVersionId: '', publishedVersionId: '', ...over })

test('thumbnail urls prefer the draft thumbnail and fall back to the runtime preview', () => {
  assert.equal(thumbURL(screen({ version: 7, draftVersionId: 'd'.repeat(32) })), '/api/v1/screens/' + 'a'.repeat(32) + '/thumbnail?v=7')
  assert.equal(thumbURL(screen({ slug: 'a b', publishedVersionId: 'p'.repeat(32) })), '/api/v1/runtime/a%20b/preview?v=' + 'p'.repeat(32))
  assert.equal(thumbURL(screen()), '/api/v1/runtime/screen-a/preview?v=')
})

test('folder labels use the name, a short id fallback and root copy', () => {
  assert.equal(folderLabel(folders, 'f2'), '二级')
  assert.equal(folderLabel(folders, 'ffffffffffffffff'), 'ffffffff')
  assert.equal(folderLabel(folders, ''), '根目录')
  assert.equal(folderLabel(folders, undefined), '根目录')
})

test('screen filtering matches names/slugs and includes folder descendants', () => {
  const screens = [screen({ folderId: 'f1' }), screen({ name: '泵站', slug: 'pump', folderId: 'f3' }), screen({ name: 'Other', slug: 'other' })]
  assert.deepEqual(filterScreens(screens, folders, '', '').length, 3)
  assert.deepEqual(filterScreens(screens, folders, '泵', '').map(s => s.slug), ['pump'])
  assert.deepEqual(filterScreens(screens, folders, 'PUMP', '').map(s => s.slug), ['pump'])
  assert.deepEqual(filterScreens(screens, folders, '', 'f1').map(s => s.slug), ['screen-a', 'pump'])
  assert.deepEqual(filterScreens(screens, folders, 'other', 'f1'), [])
  assert.deepEqual(filterScreens(screens, folders, 'other', '').map(s => s.slug), ['other'])
})

test('request bodies keep the existing fields for screens and folders', () => {
  assert.deepEqual(screenCreateBody('名', 'slug', 'f1'), { name: '名', slug: 'slug', mode: 'editable', folderId: 'f1' })
  assert.deepEqual(screenPatchBody(3, { name: 'n' }), { expectedVersion: 3, name: 'n' })
  assert.deepEqual(screenPatchBody(4, { folderId: 'f2' }), { expectedVersion: 4, folderId: 'f2' })
  assert.deepEqual(screenDuplicateBody(' 副本 ', ' copy '), { name: '副本', slug: 'copy' })
  assert.deepEqual(folderCreateBody('目录', 'f1'), { name: '目录', parentId: 'f1' })
  assert.deepEqual(folderPatchBody(2, { name: 'x' }), { expectedVersion: 2, name: 'x' })
})

test('folder drops reject self/child targets and accept valid moves', () => {
  assert.equal(folderDropAllowed(folders, 'f1', 'f2'), false)
  assert.equal(folderDropAllowed(folders, 'f1', 'f1'), false)
  assert.equal(folderDropAllowed(folders, 'f3', 'f1'), true)
  assert.equal(folderDropAllowed(folders, 'f1', ''), true)
})
// ---- D05: server-side screen pagination, stable order and ID deep links ----

const makeScreens = (count) => Array.from({ length: count }, (_, i) => ({
  id: (i + 1).toString(16).padStart(32, '0'),
  name: '画面 ' + String(i).padStart(3, '0'),
  slug: 'screen-' + i,
  mode: 'editable',
  version: 1,
  draftVersionId: '',
  publishedVersionId: '',
}))

const pageFetcher = (screens) => async ({ page, pageSize }) => {
  const start = (page - 1) * pageSize
  return { items: screens.slice(start, start + pageSize), total: screens.length, page, pageSize }
}

test('generated screen slugs are URL-safe and distinct', () => {
  const first = newScreenSlug(), second = newScreenSlug()
  assert.match(first, /^screen-[0-9a-f]{32}$/)
  assert.match(second, /^screen-[0-9a-f]{32}$/)
  assert.notEqual(first, second)
})

test('screen list query keeps bounded pagination and encodes filters', () => {
  assert.equal(screenListQuery(), '/screens?page=1&pageSize=200')
  const parsed = new URL('http://local' + screenListQuery({ page: 2, pageSize: 100, search: ' 泵站 A ', folderId: 'f 1' }))
  assert.equal(parsed.pathname, '/screens')
  assert.equal(parsed.searchParams.get('page'), '2')
  assert.equal(parsed.searchParams.get('pageSize'), '100')
  assert.equal(parsed.searchParams.get('search'), '泵站 A')
  assert.equal(parsed.searchParams.get('folderId'), 'f 1')
  const bounded = new URL('http://local' + screenListQuery({ page: 0, pageSize: 9999 }))
  assert.equal(bounded.searchParams.get('page'), '1')
  assert.equal(bounded.searchParams.get('pageSize'), '200')
  const unfiltered = new URL('http://local' + screenListQuery({ page: 1 }))
  assert.equal(unfiltered.searchParams.has('search'), false)
  assert.equal(unfiltered.searchParams.has('folderId'), false)
})

test('screen page normalization keeps the real total and drops malformed rows', () => {
  assert.deepEqual(normalizeScreenPage(undefined), { items: [], total: 0, page: 1, pageSize: 200, nextCursor: '' })
  const normalized = normalizeScreenPage({ items: [screen(), null, { id: '' }], page: 2, pageSize: 100 })
  assert.equal(normalized.items.length, 1)
  assert.equal(normalized.items[0].id, 'a'.repeat(32))
  assert.equal(normalized.total, 1)
  assert.equal(normalized.page, 2)
  assert.equal(normalized.pageSize, 100)
  assert.equal(normalizeScreenPage({ items: [screen()], total: 360, page: 1, pageSize: 9999 }).pageSize, 200)
})

test('collectAllScreens loads 0/1/200/201/360 screens and the last page', async () => {
  for (const [count, expectedCalls] of [[0, 1], [1, 1], [200, 2], [201, 3], [360, 2]]) {
    const screens = makeScreens(count)
    let calls = 0
    const fetchPage = async (query) => { calls++; return pageFetcher(screens)(query) }
    const loaded = await collectAllScreens(fetchPage, { pageSize: count === 360 ? 200 : 100 })
    assert.equal(loaded.total, count, 'total for ' + count)
    assert.equal(loaded.items.length, count, 'items for ' + count)
    assert.equal(new Set(loaded.items.map(item => item.id)).size, count, 'unique ids for ' + count)
    assert.equal(calls, expectedCalls, 'requests for ' + count)
  }
  const one = await collectAllScreens(pageFetcher(makeScreens(1)), { pageSize: 100 })
  assert.deepEqual(one.items.map(item => item.slug), ['screen-0'])
})

test('collectAllScreens preserves server order including duplicate names and the last page', async () => {
  const duplicated = [
    { ...screen(), id: '1'.repeat(32), name: '同名' },
    { ...screen(), id: '2'.repeat(32), name: '同名' },
    { ...screen(), id: '3'.repeat(32), name: 'Beta' },
    { ...screen(), id: '4'.repeat(32), name: 'alpha' },
    { ...screen(), id: '5'.repeat(32), name: '末页画面' },
  ]
  const loaded = await collectAllScreens(pageFetcher(duplicated), { pageSize: 2 })
  assert.deepEqual(loaded.items.map(item => item.id), duplicated.map(item => item.id))
  assert.equal(loaded.total, 5)
})

test('collectAllScreens retries once when a concurrent change moves the total', async () => {
  const screens = makeScreens(250)
  let calls = 0
  const fetchPage = async ({ page, pageSize }) => {
    calls++
    if (calls === 1) return { items: screens.slice(0, pageSize), total: 250, page, pageSize }
    if (calls === 2) return { items: screens.slice(pageSize, pageSize * 2), total: 251, page, pageSize }
    const start = (page - 1) * pageSize
    return { items: screens.slice(start, start + pageSize), total: 250, page, pageSize }
  }
  const loaded = await collectAllScreens(fetchPage, { pageSize: 200 })
  assert.equal(loaded.total, 250)
  assert.equal(loaded.items.length, 250)
  assert.equal(calls, 4)
})

test('collectAllScreens fails clearly when the list never becomes stable', async () => {
  let calls = 0
  const fetchPage = async ({ page, pageSize }) => {
    calls++
    return { items: makeScreens(200), total: 250 + calls, page, pageSize }
  }
  await assert.rejects(() => collectAllScreens(fetchPage, { pageSize: 200 }), /画面列表在加载过程中发生变化/)
  const ignoringPagination = async ({ page, pageSize }) => ({ items: makeScreens(200), total: 360, page, pageSize })
  await assert.rejects(() => collectAllScreens(ignoringPagination, { pageSize: 200, maxPages: 3 }), /画面列表在加载过程中发生变化/)
  const emptyBeforeTotal = async ({ page, pageSize }) => ({ items: [], total: 5, page, pageSize })
  await assert.rejects(() => collectAllScreens(emptyBeforeTotal, { pageSize: 200 }), /画面列表在加载过程中发生变化/)
})

test('screen deep links address a screen by ID instead of the current page', async () => {
  const id = 'f'.repeat(32)
  assert.equal(isScreenId(id), true)
  assert.equal(isScreenId('not-an-id'), false)
  assert.equal(isScreenId(undefined), false)
  assert.equal(screenDetailPath(id), '/screens/' + id)
  assert.equal(screenRoute('edit', id), '/screens/' + id + '/edit')
  assert.equal(screenRoute('versions', id), '/screens/' + id + '/versions')
  const target = { ...screen(), id, slug: 'deep-link', draftVersionId: 'd'.repeat(32) }
  assert.equal(screenById([screen()], id), null)
  assert.deepEqual(screenById([screen(), target], id), target)
  const fetched = await fetchScreenById(async (requested) => requested === id ? target : null, id)
  assert.equal(fetched.slug, 'deep-link')
  const appended = upsertScreen([screen()], target)
  assert.equal(appended.length, 2)
  assert.deepEqual(upsertScreen(appended, { ...target, version: 9 }).filter(item => item.id === id).map(item => item.version), [9])
  await assert.rejects(() => fetchScreenById(async () => target, 'bad'), /画面 ID 无效/)
  await assert.rejects(() => fetchScreenById(async () => null, id), /画面不存在/)
})

// ---- R5: keyset (seek) cursor continuation ----

const cursorFor = (screen) => Buffer.from(JSON.stringify({ name: screen.name, id: screen.id })).toString('base64url')
const cursorKey = (cursor) => JSON.parse(Buffer.from(cursor, 'base64url').toString('utf8'))
const byStableKey = (a, b) => {
  if (a.name !== b.name) return a.name < b.name ? -1 : 1
  return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
}

// cursorServer mimics the Go repository: stable (name, id) order, a keyset
// nextCursor on full pages and no offset drift. mutateAfterFirst runs once after
// the first response so tests can change the list between two pages.
const cursorServer = (initial, pageSize, mutateAfterFirst) => {
  const state = { screens: initial.slice().sort(byStableKey), calls: [], servedIds: [], mutated: false }
  const fetch = async (query) => {
    state.calls.push({ ...query })
    const list = state.screens.slice().sort(byStableKey)
    let start = 0
    if (query.cursor) {
      const key = cursorKey(query.cursor)
      start = list.findIndex(item => byStableKey(item, key) > 0)
      if (start < 0) start = list.length
    } else {
      start = ((query.page || 1) - 1) * pageSize
    }
    const items = list.slice(start, start + pageSize)
    const nextCursor = items.length === pageSize ? cursorFor(items[items.length - 1]) : ''
    state.servedIds.push(...items.map(item => item.id))
    const response = { items, total: list.length, page: query.page || 1, pageSize, nextCursor }
    if (!state.mutated && mutateAfterFirst) {
      state.mutated = true
      mutateAfterFirst(state.screens)
    }
    return response
  }
  return { fetch, state }
}

test('screen list query keeps cursor and page mutually exclusive', () => {
  const cursorQuery = new URL('http://local' + screenListQuery({ cursor: '  YWJj  ', pageSize: 50, search: ' 泵 ', folderId: 'f 1' }))
  assert.equal(cursorQuery.searchParams.get('cursor'), 'YWJj')
  assert.equal(cursorQuery.searchParams.get('page'), null)
  assert.equal(cursorQuery.searchParams.get('pageSize'), '50')
  assert.equal(cursorQuery.searchParams.get('search'), '泵')
  assert.equal(cursorQuery.searchParams.get('folderId'), 'f 1')
  const pageQuery = new URL('http://local' + screenListQuery({ page: 2, cursor: '' }))
  assert.equal(pageQuery.searchParams.get('page'), '2')
  assert.equal(pageQuery.searchParams.has('cursor'), false)
})

test('screen page normalization carries the opaque nextCursor', () => {
  const normalized = normalizeScreenPage({ items: [screen()], total: 1, page: 2, pageSize: 100, nextCursor: 'abc-_' })
  assert.equal(normalized.nextCursor, 'abc-_')
  assert.equal(normalizeScreenPage({ nextCursor: 42 }).nextCursor, '')
  assert.equal(normalizeScreenPage({ nextCursor: 'x'.repeat(5000) }).nextCursor, '')
})

test('collectAllScreens continues with cursors after the first page request', async () => {
  for (const count of [0, 1, 200, 201, 360]) {
    const screens = makeScreens(count)
    const size = count === 360 ? 200 : 100
    const server = cursorServer(screens, size)
    const loaded = await collectAllScreens(server.fetch, { pageSize: size })
    assert.equal(loaded.total, count, 'total for ' + count)
    assert.equal(loaded.items.length, count, 'items for ' + count)
    assert.equal(new Set(loaded.items.map(item => item.id)).size, count, 'unique ids for ' + count)
    assert.equal(server.state.calls[0].page, 1, 'first request is page based')
    assert.equal('cursor' in server.state.calls[0], false)
    for (const call of server.state.calls.slice(1)) {
      assert.equal(typeof call.cursor, 'string', 'follow-up request uses a cursor')
      assert.equal('page' in call, false, 'keyset requests do not send a page')
    }
  }
  const single = cursorServer(makeScreens(1), 100)
  await collectAllScreens(single.fetch, { pageSize: 100 })
  assert.equal(single.state.calls.length, 1)
})

test('collectAllScreens falls back to page paging for servers without cursors', async () => {
  const screens = makeScreens(250)
  const calls = []
  const fetch = async ({ page, pageSize }) => {
    calls.push({ page, pageSize })
    const start = (page - 1) * pageSize
    return { items: screens.slice(start, start + pageSize), total: screens.length, page, pageSize }
  }
  const loaded = await collectAllScreens(fetch, { pageSize: 100 })
  assert.equal(loaded.items.length, 250)
  assert.deepEqual(calls.map(call => call.page), [1, 2, 3])
  assert.equal(calls.every(call => !('cursor' in call)), true)
})

test('collectAllScreens drops the duplicate caused by a rename between cursor pages', async () => {
  const screens = makeScreens(12)
  const server = cursorServer(screens, 4, (list) => {
    // Rename an already-served row to a name after the cursor: the continuation
    // returns its id again, which the collector must dedupe instead of showing
    // the same screen twice.
    const target = list.find(item => item.slug === 'screen-1')
    // Sorts inside the final pages, so the duplicate is served while the unique
    // count is still below total (the collector must keep going).
    target.name = '画面 008.5'
  })
  const loaded = await collectAllScreens(server.fetch, { pageSize: 4 })
  assert.equal(loaded.total, 12)
  assert.equal(loaded.items.length, 12)
  const ids = loaded.items.map(item => item.id)
  assert.equal(new Set(ids).size, ids.length)
  assert.equal(server.state.servedIds.length > ids.length, true, 'the server must have served the renamed row twice')
  assert.equal(new Set(server.state.servedIds).size, 12)
})

test('collectAllScreens retries from the first page when a cursor walk sees a new total', async () => {
  const screens = makeScreens(12)
  const server = cursorServer(screens, 4, (list) => {
    // Insert a row before the cursor: the in-flight walk cannot see it and its
    // total moves, so the collector retries from page 1 with fresh cursors.
    list.push({ id: 'f'.repeat(32), name: 'aaa-new', slug: 'new-screen', mode: 'editable', version: 1, draftVersionId: '', publishedVersionId: '' })
  })
  const loaded = await collectAllScreens(server.fetch, { pageSize: 4 })
  assert.equal(loaded.total, 13)
  assert.equal(loaded.items.length, 13)
  assert.equal(new Set(loaded.items.map(item => item.id)).size, 13)
  assert.equal(new Set(server.state.servedIds).size, 13)
  assert.equal(server.state.calls.filter(call => call.page === 1).length, 2, 'the retry starts over with page=1')
})


test('late editor catalog keeps metadata for open drafts without filtering discovery', () => {
  const [a, b, c, d] = makeScreens(4)
  const saved = { ...a, version: 7, draftVersionId: 'f'.repeat(32) }
  const oldOther = { ...c, version: 2 }
  const listed = [a, { ...c, version: 3 }, d]
  const merged = mergeEditorCatalog(listed, [saved, b, oldOther], new Set([a.id, b.id]))
  assert.equal(merged[0], saved)
  assert.equal(merged[1], listed[1])
  assert.equal(merged[2], d)
  assert.equal(merged[3], b)
  assert.equal(mergeEditorCatalog(listed, [saved], new Set()), listed)
})

test('screen manager query composes paging, descendants, search and publication',()=>{
  const url=new URL(screenListQuery({page:3,pageSize:10,folderId:'a'.repeat(32),search:'工艺图',publication:'published'}),'http://localhost')
  assert.equal(url.searchParams.get('page'),'3')
  assert.equal(url.searchParams.get('pageSize'),'10')
  assert.equal(url.searchParams.get('folderId'),'a'.repeat(32))
  assert.equal(url.searchParams.get('search'),'工艺图')
  assert.equal(url.searchParams.get('publication'),'published')
  assert.equal(new URL(screenListQuery({publication:'invalid'}),'http://localhost').searchParams.has('publication'),false)
})
