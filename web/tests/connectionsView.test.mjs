import { test } from 'vitest'
import assert from 'node:assert/strict'
import { useConnectionOptions } from '../src/features/connections/composables/useConnectionOptions'
import {
  CONNECTIONS_PAGE_SIZE, POINTS_PAGE_SIZE,
  routeParam, parseRoutePage, validateSearchTerm,
  connectionsQuery, connectionPointsQuery, pageInfo,
  createRequestGate, isAbortError, ownedSamples, markSamplesStale, samePointIds,
} from '../src/features/connections/connectionsView'

test('protocol switches discard protocol fields, while closing also resets identity', () => {
  const form = useConnectionOptions()
  form.connection.name = '循环水'
  form.connection.protocol = 'http'
  form.httpOptions.url = 'https://example.invalid'
  form.httpHeaders.value = '[{"name":"X-Project","value":"unit"}]'
  assert.equal(form.connectionOptions().headers.length, 1)
  form.connection.protocol = 'simulator'
  assert.deepEqual(form.connectionOptions(), {})
  form.connection.protocol = 'http'
  assert.equal(form.connection.name, '循环水')
  assert.equal(form.httpOptions.url, 'https://')
  assert.deepEqual(form.connectionOptions().headers, [])
  form.resetCreate()
  assert.equal(form.connection.name, '')
  assert.equal(form.connection.protocol, '')
  assert.throws(() => form.connectionOptions(), /请选择协议/)
})

test('connections/points requests carry server search and pagination parameters', () => {
  assert.equal(connectionsQuery(), `/connections?page=1&pageSize=${CONNECTIONS_PAGE_SIZE}`)
  const list = new URL(connectionsQuery({ q: ' 泵 A ', page: 3, pageSize: 50 }), 'http://local')
  assert.equal(list.pathname, '/connections')
  assert.equal(list.searchParams.get('q'), '泵 A')
  assert.equal(list.searchParams.get('page'), '3')
  assert.equal(list.searchParams.get('pageSize'), '50')

  const points = new URL(connectionPointsQuery('conn-1', { q: '阀', page: 2, pageSize: POINTS_PAGE_SIZE }), 'http://local')
  assert.equal(points.pathname, '/points')
  assert.equal(points.searchParams.get('connectionId'), 'conn-1')
  assert.equal(points.searchParams.get('q'), '阀')
  assert.equal(points.searchParams.get('page'), '2')
  assert.equal(points.searchParams.get('pageSize'), String(POINTS_PAGE_SIZE))
  assert.equal(points.searchParams.getAll('q').length, 1)
})

test('route ids/pages and search byte limits are normalized', () => {
  assert.equal(routeParam(['abc', 'def']), 'abc')
  assert.equal(routeParam(undefined), '')
  assert.equal(parseRoutePage('2'), 2)
  assert.equal(parseRoutePage('0'), 1)
  assert.equal(parseRoutePage('abc'), 1)
  assert.equal(parseRoutePage('-1'), 1)
  assert.deepEqual(validateSearchTerm('  泵 '), { ok: true, term: '泵', error: '' })
  assert.equal(validateSearchTerm('a'.repeat(120)).ok, true)
  const tooLong = validateSearchTerm('中'.repeat(41))
  assert.equal(tooLong.ok, false)
  assert.match(tooLong.error, /120 字节/)
})

test('pagination arithmetic exposes totals, page count and boundaries', () => {
  assert.deepEqual(pageInfo(201, 1, 50), { page: 1, pageSize: 50, total: 201, pageCount: 5, hasPrev: false, hasNext: true, from: 1, to: 50 })
  const fifth = pageInfo(201, 5, 50)
  assert.equal(fifth.hasPrev, true)
  assert.equal(fifth.hasNext, false)
  assert.equal(fifth.from, 201)
  assert.equal(fifth.to, 201)
  assert.equal(pageInfo(0, 1, 50).pageCount, 1)
  assert.equal(pageInfo(0, 1, 50).from, 0)
  assert.equal(pageInfo(101, 3, 50).page, 3)
  // A stale/deep-linked page beyond the last page is clamped, not rendered blank.
  assert.equal(pageInfo(101, 99, 50).page, 3)
})

test('a newer request aborts the previous one and late completions stay rejected', () => {
  const gate = createRequestGate()
  const first = gate.begin()
  assert.equal(first.current(), true)
  const second = gate.begin()
  assert.equal(first.signal.aborted, true)
  assert.equal(first.current(), false)
  assert.equal(second.current(), true)
  gate.cancel()
  assert.equal(second.signal.aborted, true)
  assert.equal(second.current(), false)
  assert.equal(isAbortError({ name: 'AbortError' }), true)
  assert.equal(isAbortError(new Error('failed')), false)
})

test('only samples whose point id is on the requested page are accepted', () => {
  const { samples, ignored } = ownedSamples([
    { pointId: 'p1', value: 1, quality: 'good' },
    { pointId: 'p2', value: 2, quality: 'good' },
    { pointId: 'old-page', value: 3, quality: 'good' },
    null,
    { value: 4 },
  ], ['p1', 'p2'])
  assert.deepEqual(Object.keys(samples).sort(), ['p1', 'p2'])
  assert.deepEqual(ignored, ['old-page'])
  assert.equal(samples.p2.value, 2)
  assert.equal(samePointIds(['p1', 'p2'], ['p1', 'p2']), true)
  assert.equal(samePointIds(['p1', 'p2'], ['p2', 'p1']), false)
  assert.equal(samePointIds(['p3'], ['p1']), false)
})

test('failed reads downgrade every good sample to stale while keeping last values/times', () => {
  const stale = markSamplesStale({
    p1: { pointId: 'p1', value: 42, quality: 'good', receivedTime: '2026-12-10T00:00:00Z', source: 'simulator' },
    p2: { pointId: 'p2', value: 7, quality: 'uncertain', receivedTime: '2026-12-10T00:00:01Z', lastGoodTime: '2026-12-10T00:00:01Z' },
    p3: { pointId: 'p3', value: null, quality: 'bad', receivedTime: '2026-12-10T00:00:02Z' },
  })
  assert.equal(stale.p1.quality, 'stale')
  assert.equal(stale.p1.stale, true)
  assert.equal(stale.p1.value, 42)
  assert.equal(stale.p1.lastGoodTime, '2026-12-10T00:00:00Z')
  assert.equal(stale.p2.quality, 'stale')
  assert.equal(stale.p2.value, 7)
  assert.equal(stale.p2.lastGoodTime, '2026-12-10T00:00:01Z')
  assert.equal(stale.p3.quality, 'stale')
  assert.equal(stale.p3.value, null)
  assert.deepEqual(markSamplesStale(null), {})
})
