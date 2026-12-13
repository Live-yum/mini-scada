import { test } from 'vitest'
import assert from 'node:assert/strict'
import { rotationMatrixAroundPivot, rotationPivot, rotationPivotValid } from '../src/shared/scene/model/sceneRotation'

const close = (actual, expected, eps = 1e-9) => {
  assert.equal(actual.length, expected.length)
  for (let i = 0; i < actual.length; i++) assert.ok(Math.abs(actual[i] - expected[i]) <= eps, actual[i] + ' != ' + expected[i])
}

test('missing pivot rotates about the geometry centre', () => {
  close(rotationMatrixAroundPivot(90, 100, 50), [0, 1, -1, 0, 75, -25])
  close(rotationMatrixAroundPivot(180, 100, 50), [-1, 0, 0, -1, 100, 50])
})

test('explicit corner and centre pivots are honoured', () => {
  close(rotationMatrixAroundPivot(90, 100, 50, [0, 0]), [0, 1, -1, 0, 0, 0])
  close(rotationMatrixAroundPivot(90, 100, 50, [1, 1]), [0, 1, -1, 0, 150, -50])
  close(rotationMatrixAroundPivot(90, 100, 50, [0.5, 0.5]), [0, 1, -1, 0, 75, -25])
})

test('invalid pivots fall back to the centre and report invalid', () => {
  for (const bad of [null, [], [0.2], [0.2, 2], ['0.5', 0.5], [NaN, 0.5], [0.5, Infinity]]) {
    assert.equal(rotationPivotValid(bad), false)
    assert.deepEqual(rotationPivot(bad), [0.5, 0.5])
  }
  assert.deepEqual(rotationPivot([0.25, 0.75]), [0.25, 0.75])
  assert.equal(rotationPivotValid([0.25, 0.75]), true)
})
