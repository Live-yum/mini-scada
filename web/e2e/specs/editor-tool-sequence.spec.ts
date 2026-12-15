import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

const arm = process.env.SCADA_LASSO_TRIAL
test('同一空白画面回放 2048 个套索顶点，不写入历史或草稿', async ({ page, browser }) => {
  test.skip(!arm, 'opt-in local editor probe')
  expect(['svg-reference', 'leafer']).toContain(arm)
  const rt = loadRuntime()
  expect(new URL(rt.baseURL).hostname).toBe('127.0.0.1')
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(rt.baseURL + '/api/v1' + path, {
      method, headers: { Origin: rt.baseURL, Cookie: 'session=' + rt.session,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    expect(response.ok, method + ' ' + response.status).toBe(true)
    return (await response.json()).data
  }
  const stamp = Date.now().toString(36)
  const { id, version } = await api('/screens', 'POST', { name: '套索基准' + stamp, slug: 'lasso-' + stamp, mode: 'editable' })
  const path = '/screens/' + id + '/draft'
  await api(path, 'PUT', { expectedVersion: version, scene: {
    schemaVersion: 1, mode: 'editable', canvas: { width: 640, height: 480 },
    layers: [{ id: 'main' }], assets: [], objects: [],
  } })
  const before = await api(path)
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.name))
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/screens/' + id + '/edit')
  await page.getByRole('checkbox', { name: '自动保存草稿' }).uncheck()
  await page.locator('.zoom-readout').selectOption('100')
  await page.locator('.editor-tools button').filter({hasText: '套索'}).click()
  const sheet = page.locator('.canvas-sizer')
  await expect(sheet.locator('canvas')).toHaveCount(1)
  const b = (await sheet.boundingBox())!
  expect(b.width).toBeCloseTo(640, 0)
  const clip = { x: Math.floor(b.x + 38), y: Math.floor(b.y + 40), width: 290, height: 160 }
  const snapshot = () => page.screenshot({ clip, animations: 'disabled' })
  const blank = await snapshot()

  const trace = await sheet.evaluate(async el => {
    const scroll = el.closest('.canvas-scroll')!
    const box = el.getBoundingClientRect()
    const frame = () => new Promise<number>(resolve => requestAnimationFrame(resolve))
    function send(type: string, index: number) {
      const row = Math.floor(index / 83), col = index % 83
      const x = 56 + (row % 2 ? 82 - col : col) * 3, y = 58 + row * 5
      scroll.dispatchEvent(new PointerEvent(type, {
        bubbles: true, cancelable: true, button: 0, buttons: 1, pointerId: 317, isPrimary: true,
        clientX: box.left + x, clientY: box.top + y,
      }))
    }
    send('pointerdown', 0)
    const batches: number[] = [], intervals: number[] = []
    let previous = await frame()
    for (let i = 0; i < 256; i++) {
      const start = performance.now()
      for (let j = 1; j <= 8; j++) {
        send('pointermove', i * 8 + j)
        // Allow the framework to flush each event as it would between tasks.
        await Promise.resolve()
      }
      batches.push(performance.now() - start)
      const now = await frame()
      intervals.push(now - previous)
      previous = now
    }
    await frame()
    const line = el.querySelector<SVGPolylineElement>('.canvas-lasso polyline')
    return { batches, intervals, svgVertices: line?.points.numberOfItems ?? 0,
      canvases: el.querySelectorAll('canvas').length }
  })
  expect(trace.svgVertices).toBe(arm === 'svg-reference' ? 2049 : 0)
  expect(trace.canvases).toBe(1)
  expect(trace.batches).toHaveLength(256)
  expect(trace.intervals).toHaveLength(256)
  const drawn = await snapshot()
  expect(drawn.equals(blank)).toBe(false)
  await page.locator('.canvas-scroll').evaluate(el => {
    el.dispatchEvent(new PointerEvent('pointercancel', { bubbles: true, pointerId: 317 }))
  })
  await expect.poll(async () => (await snapshot()).equals(blank)).toBe(true)
  await expect(page.getByRole('toolbar',{name:'组态编辑工具条'}).getByRole('button',{name:'撤销',exact:true})).toBeDisabled()
  expect(await api(path)).toEqual(before)
  expect(errors).toEqual([])
  console.log('[editor-lasso-trial]', JSON.stringify({ arm, browser:browser.version(), ...trace }))
})
