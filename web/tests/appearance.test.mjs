import { expect, it } from 'vitest'
import { decodePreference, designs, initial, modes } from '../src/shared/presentation/appearance'
import { chartPalette } from '../src/shared/presentation/chartPalette'

it('uses only valid persisted pairs and never interprets arbitrary style text', () => {
  for (const {id: design} of designs) for (const {id: mode} of modes) {
    expect(decodePreference(design + ':' + mode)).toEqual({design, mode})
  }
  for (const invalid of [null, '', ':', ':light', 'aurora:', 'folio:DARK', 'aurora:dark:x',
    'x'.repeat(120), 'prototype:dark', '__proto__:light', 'grove:dark;display:none']) {
    expect(decodePreference(invalid)).toEqual(initial)
  }
})

it('uses a cached, non-DOM fallback for chart tests', () => {
  const palette = chartPalette.value
  expect(palette).toBe(chartPalette.value)
  expect(palette.colors[0]).toBe(palette.primary)
  expect(palette.legend.textStyle.color).toBe(palette.tooltip.textStyle.color)
  expect(palette.axis.axisLabel.color).not.toBe(palette.tooltip.backgroundColor)
})
