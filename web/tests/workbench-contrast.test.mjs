import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { designs } from '../src/shared/presentation/appearance'

const css = (file) => readFileSync(new URL(`../src/app/styles/${file}.css`, import.meta.url), 'utf8')
const appearance = css('appearance')
const style = css('style')
const status = css('semantic-status')

// This covers the literal palette and the declared aliases, not composite
// page surfaces: real layers, popovers and keyboard focus are browser checks.
function block(source, selector) {
  const marker = `${selector} {`
  const start = source.indexOf(marker)
  expect(start, selector).toBeGreaterThanOrEqual(0)
  return source.slice(start + marker.length).split('}')[0]
}

const declarations = (source) => Object.fromEntries([...source.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(([, key, value]) => [key, value.trim()]))

function channels(hex) {
  expect(hex).toMatch(/^#(?:[\da-f]{3}|[\da-f]{6})$/i)
  const value = hex.length === 4 ? [...hex.slice(1)].map((x) => x + x).join('') : hex.slice(1)
  return value.match(/../g).map((x) => Number.parseInt(x, 16) / 255)
}

function mix(first, second, fraction) { return first.map((value, index) => value * fraction + second[index] * (1 - fraction)) }

function resolve(tokens, key) {
  const value = tokens[key]
  expect(value, key).toBeDefined()
  const alias = /^var\((--[\w-]+)\)$/.exec(value)
  if (alias) return resolve(tokens, alias[1])
  const combination = /^color-mix\(in srgb, var\((--[\w-]+)\) (\d+)%, var\((--[\w-]+)\)\)$/.exec(value)
  if (combination) return mix(resolve(tokens, combination[1]), resolve(tokens, combination[3]), Number(combination[2]) / 100)
  return channels(value)
}

function luminance(rgb) {
  return rgb.map((channel) => channel <= .04045 ? channel / 12.92 : ((channel + .055) / 1.055) ** 2.4)
    .reduce((total, channel, index) => total + channel * [.2126, .7152, .0722][index], 0)
}

function contrast(a, b) {
  const x = luminance(a)
  const y = luminance(b)
  return (Math.max(x, y) + .05) / (Math.min(x, y) + .05)
}

const palette = (design, mode) => ({
  ...declarations(block(style, ':root')),
  ...declarations(block(status, ':root')),
  ...declarations(block(appearance, ':root[data-ui-mode]')),
  ...(mode === 'dark' ? declarations(block(appearance, ':root[data-ui-mode="dark"]')) : {}),
  ...declarations(block(appearance, `:root[data-ui-theme="${design}"][data-ui-mode="${mode}"]`)),
})

const combinations = designs.flatMap(({ id }) => ['light', 'dark'].map((mode) => [id, mode]))
describe.each(combinations)('%s %s workbench palette', (design, mode) => {
  const tokens = palette(design, mode)
  const compare = (fg, bg, limit) => {
    expect(contrast(resolve(tokens, fg), resolve(tokens, bg)), `${fg} on ${bg}`).toBeGreaterThanOrEqual(limit)
  }

  it('keeps normal text, hints and enabled action labels readable', () => {
    for (const surface of ['--c-bg', '--c-panel', '--c-panel-2', '--c-fill', '--c-primary-soft']) {
      for (const text of ['--c-text', '--c-text-2', '--c-muted']) compare(text, surface, 4.5)
    }
    for (const surface of ['--c-primary', '--c-primary-hover', '--c-primary-active']) compare('--ui-on-accent', surface, 4.5)
    compare('--ui-on-danger', '--c-bad', 4.5)
  })

  it('keeps control edges and focus visible against their adjacent surface', () => {
    for (const surface of ['--c-bg', '--c-panel', '--c-panel-2', '--c-fill', '--c-primary-soft']) {
      compare('--ui-control-edge', surface, 3)
      compare('--ui-focus', surface, 3)
    }
    for (const surface of ['--c-primary', '--c-primary-hover', '--c-primary-active']) compare('--ui-focus-on-accent', surface, 3)
    for (const surface of ['--c-top', '--c-top-2', '--c-nav', '--ui-nav-hover']) compare('--ui-focus-on-chrome', surface, 3)
  })

  it('keeps semantic status text and current-color navigation icons readable', () => {
    for (const tone of ['normal', 'info', 'warning', 'invalid', 'unavailable']) {
      compare(`--status-${tone}-ink`, `--status-${tone}-surface`, 4.5)
    }
    const opacity = Number(/opacity:\s*([\d.]+)/.exec(block(style, '.nav-icon'))?.[1] ?? 1)
    for (const [ink, surface] of [
      ['--ui-chrome-sub', '--c-nav'], ['--ui-chrome', '--ui-nav-hover'], ['--ui-on-accent', '--c-primary'],
    ]) {
      compare(ink, surface, 4.5)
      const actualBackground = resolve(tokens, surface)
      expect(contrast(mix(resolve(tokens, ink), actualBackground, opacity), actualBackground), `nav icon ${ink} on ${surface}`).toBeGreaterThanOrEqual(3)
    }
  })
})
