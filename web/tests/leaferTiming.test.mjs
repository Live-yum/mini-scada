import { expect, it } from 'vitest'
import { releaseFinishedTimings } from '../src/shared/scene/renderer/leaferTiming'

it('releases actual Leafer layout and render entries including endOfName', async () => {
  const { Run } = await import('@leafer/core')
  releaseFinishedTimings(Run)
  const layout = Run.start('PartLayout')
  for (let i = 0; i < 10000; i++) {
    Run.start('PartRender', true)
    Run.endOfName('PartRender', true)
  }
  expect(Object.keys(Run.idMap)).toEqual([String(layout)])
  expect(Run.nameMap[layout]).toBe('PartLayout')
  Run.end(layout)
  expect(Object.keys(Run.nameMap)).toEqual([])
  expect(Object.keys(Run.idMap)).toEqual([])
})

it('drops completed numeric keys while preserving nested timing and the original API', () => {
  let calls = 0
  const timer = {
    idMap: { 1: 123 }, nameMap: { 1: 'outer' },
    end(id, microsecond) {
      if (this !== timer || !microsecond || !this.nameMap[id]) throw Error('incorrect timing call')
      calls++
      this.nameMap[id] = this.idMap[id] = undefined
    },
  }
  releaseFinishedTimings(timer)
  const installed = timer.end
  releaseFinishedTimings(timer)
  expect(timer.end).toBe(installed)
  for (let i = 2; i <= 100001; i++) {
    timer.idMap[i] = i
    timer.nameMap[i] = 'inner'
    timer.end(i, true)
  }
  expect(calls).toBe(100000)
  expect(Object.keys(timer.idMap)).toEqual(['1'])
  expect(Object.keys(timer.nameMap)).toEqual(['1'])
  expect(timer.nameMap[1]).toBe('outer')
  timer.end(1, true)
  expect(Object.keys(timer.idMap)).toEqual([])
  expect(Object.keys(timer.nameMap)).toEqual([])
})
