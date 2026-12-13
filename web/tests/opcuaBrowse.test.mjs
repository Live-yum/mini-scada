import { test } from 'vitest'
import assert from 'node:assert/strict'
import {draftsFromNodes, pointDraftFromNode, sanitizePointCode, sourceIdentifier, uniquePointCode} from '../src/features/connections/opcuaBrowse'

test('point codes are sanitized and made unique', () => {
  assert.equal(sanitizePointCode('温度 A/1'), 'A_1')
  assert.equal(sanitizePointCode('***'), 'point')
  const used = new Set(['Tag'])
  assert.equal(uniquePointCode('Tag', used), 'Tag_2')
  assert.equal(uniquePointCode('Tag', used), 'Tag_3')
  assert.equal(uniquePointCode('New', used), 'New')
})

test('namespace-qualified node ids become driver identifiers', () => {
  assert.equal(sourceIdentifier('ns=2;s=Tag'), 's=Tag')
  assert.equal(sourceIdentifier('i=2253'), 'i=2253')
  assert.equal(sourceIdentifier(''), '')
})

test('browsed nodes become point drafts with explicit type', () => {
  const used = new Set()
  const draft = pointDraftFromNode({nodeId: 'ns=2;s=Tag', namespaceUri: 'urn:x', browseName: 'Tag', displayName: '温度'}, 'float32', used)
  assert.deepEqual(draft, {code: 'Tag', name: '温度', type: 'float32', source: {namespaceUri: 'urn:x', identifier: 's=Tag'}, scanMs: 1000, historyMode: 'off', historyMs: 10000})
  assert.equal(pointDraftFromNode({nodeId: 'i=2253', browseName: 'Server'}, 'bool', used).source.namespaceUri, 'http://opcfoundation.org/UA/')
  assert.equal(pointDraftFromNode({nodeId: '', browseName: 'x'}, 'float64', used), null)
  assert.equal(pointDraftFromNode({nodeId: 'ns=2;s=x', browseName: 'x'}, 'unknown', used).type, 'float64')
})

test('draftsFromNodes reports skipped nodes', () => {
  const result = draftsFromNodes([{nodeId: 'ns=2;s=Tag', browseName: 'Tag'}, null, {browseName: 'no-id'}], 'float64')
  assert.equal(result.drafts.length, 1)
  assert.equal(result.drafts[0].code, 'Tag')
  assert.deepEqual(result.skipped.length, 2)
})
