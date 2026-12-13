import { test } from 'vitest'
import assert from 'node:assert/strict'
import {arrowValue, parseDashPattern, polylineRenderOptions} from '../src/shared/scene/model/polylineStyle'

test('dash patterns are bounded and even-length', () => {
  assert.deepEqual(parseDashPattern('8,4'), [8, 4])
  assert.deepEqual(parseDashPattern([1, 2, 3, 4]), [1, 2, 3, 4])
  assert.deepEqual(parseDashPattern(''), [])
  assert.deepEqual(parseDashPattern('8'), [])
  assert.deepEqual(parseDashPattern('8,4,2'), [])
  assert.deepEqual(parseDashPattern('8,-4'), [])
  assert.deepEqual(parseDashPattern('8,1001'), [])
  assert.deepEqual(parseDashPattern(null), [])
})

test('arrow types are whitelisted', () => {
  assert.equal(arrowValue('triangle'), 'triangle')
  assert.equal(arrowValue('circle'), 'circle')
  assert.equal(arrowValue('none'), undefined)
  assert.equal(arrowValue('script'), undefined)
  assert.equal(arrowValue({type: 'triangle'}), undefined)
})

test('polyline options combine dash, arrows and flow', () => {
  assert.deepEqual(polylineRenderOptions({dashPattern: [4, 2], startArrow: 'circle', endArrow: 'triangle'}, false), {dashPattern: [4, 2], startArrow: 'circle', endArrow: 'triangle'})
  assert.deepEqual(polylineRenderOptions({dashPattern: '4,2'}, true), {dashPattern: [8, 4], dashOffset: 0})
  assert.deepEqual(polylineRenderOptions(null, false), {})
})
