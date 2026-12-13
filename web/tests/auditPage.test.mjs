import { test } from 'vitest'
import assert from 'node:assert/strict'
import {validateAuditPage} from '../src/features/audit/auditPage'

test('preserves precise SQLite 64-bit cursor IDs', () => {
  const page = {items:[{id:'9223372036854775807'},{id:'9007199254740993'}],nextBefore:'9007199254740993'}
  assert.equal(validateAuditPage(page,null).nextBefore,'9007199254740993')
  assert.doesNotThrow(() => validateAuditPage({items:[{id:'9007199254740992'}],nextBefore:null}, page.nextBefore))
})
test('rejects lossy, out of range, repeated and nondecreasing cursors', () => {
  for (const page of [
    {items:[{id:9007199254740992}],nextBefore:null},
    {items:[{id:'9223372036854775808'}],nextBefore:null},
    {items:[{id:'2'},{id:'2'}],nextBefore:null},
    {items:[{id:'2'}],nextBefore:'3'},
    {items:[],nextBefore:'1'},
  ]) assert.throws(() => validateAuditPage(page,null))
  assert.throws(() => validateAuditPage({items:[{id:'2'}],nextBefore:null},'2'))
})
