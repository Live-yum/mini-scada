import { test } from 'vitest'
import assert from 'node:assert/strict'
import { projectPropertySnapshot, commitObjectChanges, commitSceneHistory, stepSceneHistory } from '../src/features/screens/editor/editorHistory.ts'

const encode = JSON.stringify
const prop = (before, after) => ({id: before.id, before: encode(before), after: encode(after)})
const scene = (a, b) => ({
  canvas: {width: 640, height: 480}, layers: [{id: 'main'}],
  objects: [a, b], assets: [{sha256: 'opaque converter data'}],
})

test('property projection detaches changed records and does not encode untouched objects', () => {
  const a = {id: 'a', type: 'text', geometry: {text: '原文\n第二行'}, bindings: [{point: 'p'}]}
  const untouched = {id: 'b', toJSON() { throw Error('must not serialize unaffected objects') }}
  const previous = scene(a, untouched)
  const edited = {...a, geometry: {text: '改后'}}
  const next = projectPropertySnapshot(previous, [prop(a, edited)])
  assert.ok(next)
  assert.notEqual(next, previous)
  assert.notEqual(next.objects, previous.objects)
  assert.deepEqual(next.objects[0], edited)
  assert.notEqual(next.objects[0], edited)
  assert.equal(next.objects[1], untouched)
  assert.equal(next.layers, previous.layers)
  assert.equal(next.assets, previous.assets)
  next.objects[0].geometry.text = 'changed independently'
  assert.equal(a.geometry.text, '原文\n第二行')
  assert.equal(edited.geometry.text, '改后')
})

test('unknown IDs, conflicts, duplicate targets and structural edits require a full snapshot', () => {
  const a = {id: 'a', style: {fill: 'blue'}}, b = {id: 'b'}
  const previous = scene(a, b), edit = prop(a, {...a, style: {fill: 'green'}})
  for (const changes of [
    [], [{...edit, before: '{}'}], [{...edit, after: '{'}],
    [{...edit, after: '{"id":"b"}'}], [edit, edit],
    [{...edit, index: 0}], [{...edit, before: null}], [{...edit, after: null}],
    [prop({id: 'missing'}, {id: 'missing', value: 1})],
  ]) assert.equal(projectPropertySnapshot(previous, changes), null)
  assert.equal(projectPropertySnapshot(scene(a, a), [edit]), null)
  assert.equal(projectPropertySnapshot(null, [edit]), null)
})

test('sequential property edits and a structural command preserve complete undo/redo history', () => {
  const initial = scene({id: 'a', style: {size: 14}}, {id: 'b', geometry: {text: 'old'}})
  const stacks = {undo: [], redo: []}
  const changes = [
    prop(initial.objects[0], {id: 'a', style: {size: 21}}),
    prop(initial.objects[1], {id: 'b', geometry: {text: '测试'}}),
  ]
  let previous = initial
  for (const change of changes) {
    assert.equal(commitObjectChanges(stacks, [change]), '')
    previous = projectPropertySnapshot(previous, [change])
    assert.ok(previous)
  }
  const grouped = {...previous, layers: [...previous.layers, {id: 'new-layer'}]}
  const checkpoint = commitSceneHistory(stacks, encode(previous), encode(grouped)).checkpoint
  const reverse = [previous, {...initial, objects: [previous.objects[0], initial.objects[1]]}, initial]
  let current = checkpoint
  for (const expected of reverse) {
    current = stepSceneHistory(stacks, 'undo', current).snapshot
    assert.deepEqual(JSON.parse(current), expected)
  }
  for (const expected of [reverse[1], previous, grouped]) {
    current = stepSceneHistory(stacks, 'redo', current).snapshot
    assert.deepEqual(JSON.parse(current), expected)
  }
})
