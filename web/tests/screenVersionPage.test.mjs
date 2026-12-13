import { test } from 'vitest'
import assert from 'node:assert/strict'
import {validateVersionPage} from '../src/features/screens/screenVersionPage'

const row = (revision, id='0123456789abcdef0123456789abcdef') => ({id,revision,createdMs:1,draft:false,published:false})
test('keeps 64-bit revision cursors precise', () => {
  const page={screenVersion:4,items:[row('9007199254740993')],nextBefore:'9007199254740993'}
  assert.equal(validateVersionPage(page,null).nextBefore,'9007199254740993')
  assert.equal(validateVersionPage({screenVersion:4,items:[row('9007199254740992')],nextBefore:null},page.nextBefore).items.length,1)
})
test('rejects lossy, duplicate, out-of-order and inconsistent cursors', () => {
  for (const page of [
    {screenVersion:1,items:[row(1)],nextBefore:null},
    {screenVersion:1,items:[row('9223372036854775808')],nextBefore:null},
    {screenVersion:1,items:[row('4')],nextBefore:'3'},
    {screenVersion:1,items:[row('4'),row('4','1123456789abcdef0123456789abcdef')],nextBefore:null},
    {screenVersion:1,items:[row('4'),row('3')],nextBefore:null},
  ]) assert.throws(()=>validateVersionPage(page,null))
  assert.throws(()=>validateVersionPage({screenVersion:1,items:[row('5')],nextBefore:null},'5'))
})
