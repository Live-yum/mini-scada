import { test } from 'vitest'
import assert from 'node:assert/strict'
import {
  TOKEN_CLIPBOARD_DENIED_NOTICE, TOKEN_COPIED_NOTICE, TOKEN_ISSUED_NOTICE, TOKEN_REVOKE_CONFIRM,
  TOKEN_REVOKED_NOTICE, parseTokenHours, validateTokenResponse, viewTokenLink,
} from '../src/features/screens/viewTokens'

test('token expiry is limited to 1-8760 whole hours', () => {
  assert.equal(parseTokenHours(24), 24)
  assert.equal(parseTokenHours('8760'), 8760)
  for (const bad of [0, 8761, 1.5, 'x', null, undefined, NaN]) assert.throws(() => parseTokenHours(bad), { message: '有效期必须为 1–8760 小时' })
})

test('token responses require a 64 hex character secret', () => {
  assert.equal(validateTokenResponse({ id: 'x', token: 'a'.repeat(64) }), true)
  for (const bad of [null, {}, { token: 'a'.repeat(63) }, { token: 'A'.repeat(64) }, { token: 1 }]) assert.equal(validateTokenResponse(bad), false)
})

test('share links keep the view path and attach the token fragment', () => {
  assert.equal(viewTokenLink('https://host', 'screen-a', 't'.repeat(64)), 'https://host/view/screen-a#token=' + 't'.repeat(64))
  assert.equal(viewTokenLink('http://127.0.0.1:8080', 'a b', 'tok'), 'http://127.0.0.1:8080/view/a%20b#token=tok')
  assert.equal(viewTokenLink('https://host', undefined, 'tok'), 'https://host/view/#token=tok')
})

test('token notices keep the safety copy', () => {
  assert.match(TOKEN_ISSUED_NOTICE, /只显示一次/)
  assert.match(TOKEN_ISSUED_NOTICE, /重新发布或取消发布会自动撤销/)
  assert.equal(TOKEN_REVOKED_NOTICE, '令牌已撤销')
  assert.equal(TOKEN_REVOKE_CONFIRM, '撤销该令牌？已交换的会话会立即失效。')
  assert.equal(TOKEN_COPIED_NOTICE, '分享链接已复制')
  assert.match(TOKEN_CLIPBOARD_DENIED_NOTICE, /请手动复制/)
})
