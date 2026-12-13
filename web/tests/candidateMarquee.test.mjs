import { test } from 'vitest'
import assert from 'node:assert/strict'
import {candidatesInMarquee, marqueeRect} from '../src/features/screens/editor/bindings/candidateHighlight'

const scene = {canvas: {width: 100, height: 50}}

test('marquee rectangles normalize and ignore tiny drags', () => {
  assert.deepEqual(marqueeRect(10, 60, 40, 20), {left: 10, top: 20, width: 30, height: 40})
  assert.equal(marqueeRect(10, 10, 10.1, 10.1), null)
  assert.equal(marqueeRect(NaN, 0, 10, 10), null)
  assert.deepEqual(marqueeRect(-5, 0, 120, 200), {left: 0, top: 0, width: 100, height: 100})
})

test('candidates inside the marquee are selected by stage position', () => {
  const candidates = [
    {id: 'a', x: 10, y: 5},
    {id: 'b', x: 90, y: 45},
    {id: 'no-pos', x: null, y: null},
    {id: 'out', x: 100001, y: 5},
  ]
  assert.deepEqual(candidatesInMarquee(candidates, scene, {left: 0, top: 0, width: 50, height: 50}), ['a'])
  assert.deepEqual(candidatesInMarquee(candidates, scene, {left: 0, top: 0, width: 100, height: 100}), ['a', 'b'])
  assert.deepEqual(candidatesInMarquee(candidates, scene, null), [])
})

// ---------- D08: bounded candidate pages and stable selection ----------
import {
  boundCandidateSelection, candidatePageScope, candidateSelectionSummary, mergeCandidateSelection, validateCandidatePage,
} from '../src/features/screens/screensImport'

const hexCandidate = index => index.toString(16).padStart(32, '0')
const pageItems = (start, count) => Array.from({length: count}, (_, index) => ({id: hexCandidate(start + index), name: '候选' + (start + index), x: (start + index) % 100, y: null, mapping: null}))
const candidatePage = (offset, count, more, version = 1) => ({offset, items: pageItems(offset, count), more, version})

test('D08: candidate page responses are bounded, versioned and validated', () => {
  assert.equal(validateCandidatePage(candidatePage(0, 100, true), 1), true)
  assert.equal(validateCandidatePage(candidatePage(100, 100, true), 1), true, '101/201 候选的第二页合法')
  assert.equal(validateCandidatePage(candidatePage(200, 1, false), 1), true, '201 候选的末页合法')
  assert.equal(validateCandidatePage(candidatePage(0, 101, true), 1), false, '单页最多 100 条')
  assert.equal(validateCandidatePage({...candidatePage(0, 1, false), more: 'yes'}, 1), false)
  assert.equal(validateCandidatePage(candidatePage(0, 1, false, 2), 1), false, '并发版本变化必须拒绝')
  assert.equal(validateCandidatePage(candidatePage(0, 1, false), 1), true)
  assert.equal(validateCandidatePage({...candidatePage(0, 1, false), offset: 10001}, 1), false, '偏移量有界')
  assert.equal(validateCandidatePage({...candidatePage(0, 2, false), items: [pageItems(0, 2)[0], pageItems(0, 2)[0]]}, 1), false, '重复候选 ID 拒绝')
  assert.equal(validateCandidatePage({...candidatePage(0, 1, false), items: [{id: 'x'.repeat(31), name: 'a', x: null, y: null}]}, 1), false)
  assert.equal(validateCandidatePage({...candidatePage(0, 1, false), items: [{id: hexCandidate(1), name: 'a', x: NaN, y: null}]}, 1), false)
  assert.equal(validateCandidatePage(null, 1), false)
})

test('D08: page scope text exposes 当前页/总数/截断 and never hides that more pages exist', () => {
  const first = candidatePageScope(0, 100, true, 201)
  assert.deepEqual({page: first.page, first: first.first, last: first.last, loaded: first.loaded, more: first.more, total: first.total}, {page: 1, first: 1, last: 100, loaded: 100, more: true, total: 201})
  assert.match(first.text, /第 1 页/)
  assert.match(first.text, /第 1–100 条/)
  assert.match(first.text, /共 201 条/)
  assert.match(first.text, /还有更多/)
  const middle = candidatePageScope(100, 100, true, 201)
  assert.equal(middle.page, 2)
  assert.equal(middle.first, 101)
  assert.equal(middle.last, 200)
  assert.match(middle.text, /第 2 页/)
  const last = candidatePageScope(200, 1, false, 201)
  assert.equal(last.page, 3)
  assert.equal(last.first, 201)
  assert.doesNotMatch(last.text, /还有更多/)
  const empty = candidatePageScope(0, 0, false, null)
  assert.equal(empty.loaded, 0)
  assert.match(empty.text, /本页无候选/)
  assert.match(empty.text, /总数未知/)
  const clamped = candidatePageScope(-5, 'x', 1, -2)
  assert.equal(clamped.offset, 0)
  assert.equal(clamped.loaded, 0)
  assert.equal(clamped.more, false)
  assert.equal(clamped.total, null)
})

test('D08: selection is kept by stable candidate id across pages instead of being refiltered to the current page', () => {
  const pageOne = pageItems(0, 100), pageTwo = pageItems(100, 100), pageThree = pageItems(200, 1)
  const selected = mergeCandidateSelection([], pageOne.map(item => item.id), pageOne)
  assert.equal(selected.length, 100)
  const withPageTwo = mergeCandidateSelection(selected, pageTwo.map(item => item.id), pageTwo)
  assert.equal(withPageTwo.length, 200, '翻页后保留第一页选择')
  const marqueeOnlyPageThree = mergeCandidateSelection(withPageTwo, [pageThree[0].id], pageThree)
  assert.equal(marqueeOnlyPageThree.length, 201, '末页框选保留前两页已选')
  const clearedPageThree = mergeCandidateSelection(marqueeOnlyPageThree, [], pageThree)
  assert.equal(clearedPageThree.length, 200, '只清空末页选择')
  assert.deepEqual(candidateSelectionSummary(clearedPageThree, pageTwo), {selected: 200, onPage: 100, offPage: 100})
  const bounded = boundCandidateSelection([...pageOne.map(item => item.id), ...pageOne.map(item => item.id), 'bad-id'], 150)
  assert.equal(bounded.length, 100, '去重、丢弃非法 ID 并受上限约束')
  assert.equal(boundCandidateSelection(new Array(2000).fill(0).map((_, index) => hexCandidate(index)), 1000).length, 1000)
})
