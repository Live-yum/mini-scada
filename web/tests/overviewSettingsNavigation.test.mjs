import { readFileSync } from 'node:fs'
import { parse, compileTemplate } from '@vue/compiler-sfc'
import { expect, test } from 'vitest'
import { NAV_SECTIONS } from '../src/app/navigation'

function template(file) {
  const source = readFileSync(new URL(file, import.meta.url), 'utf8')
  const result = parse(source)
  expect(result.errors).toEqual([])
  const compiled = compileTemplate({ source: result.descriptor.template.content, filename: file, id: file })
  expect(compiled.errors).toEqual([])
  return result.descriptor.template.content
}

test('overview has one direct entry per destination without hiding state or connection details', () => {
  const source = template('../src/features/overview/pages/OverviewView.vue')
  const direct = [...source.matchAll(/<router-link[^>]*\sto="([^"]+)"/g)].map(match => match[1])
  expect(new Set(direct).size).toBe(direct.length)
  expect(direct).toEqual(['/connections', '/points', '/settings/historian', '/settings/status', '/points/import', '/alarms', '/realtime', '/history', '/screens'])
  expect(source).toContain(`:to="'/connections/' + item.id"`)
  expect(source).toMatch(/<div class="overview-stat overview-stat-readout">\s*<span>待补传历史<\/span>/)
  expect(source).toMatch(/<div class="overview-stat overview-stat-readout">\s*<span>待处理连接<\/span>/)
  expect(source).toContain('attention.truncated')
})

test('settings overview is a refreshable summary; all dedicated routes remain in canonical navigation', () => {
  const source = template('../src/features/settings/GeneralSettings.vue')
  expect(source).toContain('系统概览')
  expect(source).toContain('@click="refresh"')
  expect(source).toContain('role="alert"')
  expect(source).not.toContain('<router-link')
  expect(source).not.toContain('<nav')
  expect(NAV_SECTIONS.find(section => section.key === 'system').items.map(item => item.route)).toEqual(
    ['general', 'historian', 'limits', 'status', 'logs', 'backup', 'security'].map(section => '/settings/' + section),
  )
})
