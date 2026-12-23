import { test } from 'vitest'
import assert from 'node:assert/strict'
import { scenePointIDs } from '../src/features/runtime/runtimeSceneScope'
import { PUBLISHED_SCENE_POINT_LIMIT, SCENE_OBJECT_LIMIT } from '../src/shared/scene/model/sceneLimits'

const id = i => i.toString(16).padStart(32, '0')
const scene = pointIds => ({ objects: [{ bindings: [{ pointIds }] }] })

test('published subscriptions are cached per snapshot in first binding order', () => {
  const first = scene([id(2), id(1), id(2)])
  const scope = scenePointIDs(first)
  assert.deepEqual(scope, [id(2), id(1)])
  assert.ok(Object.isFrozen(scope))
  assert.equal(scenePointIDs(first), scope)
  assert.deepEqual(scenePointIDs(scene([id(3)])), [id(3)])
  assert.deepEqual(scenePointIDs({ objects: [{}] }), [])
})

test('reject malformed bindings before returning any partial subscription', () => {
  for (const value of [null, [], {}, { objects: [null] }, { objects: [{ bindings: {} }] },
    scene([]), scene([id(0), 'bad']), scene([7]), { objects: Array(SCENE_OBJECT_LIMIT + 1) }]) {
    assert.throws(() => scenePointIDs(value), /无效/)
  }
})

test('published point limit counts distinct IDs', () => {
  const ids = Array.from({ length: PUBLISHED_SCENE_POINT_LIMIT }, (_, i) => id(i))
  assert.equal(scenePointIDs(scene([...ids, id(0)])).length, ids.length)
  assert.throws(() => scenePointIDs(scene([...ids, id(ids.length)])), /过多/)
})
