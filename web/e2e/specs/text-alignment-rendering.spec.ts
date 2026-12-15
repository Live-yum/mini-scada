import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('发布画面按文字框上下对齐，并实际绘制斜体', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method: string, body: unknown) => {
    const res = await fetch(rt.baseURL + '/api/v1' + path, { method,
      headers: { Cookie: 'session=' + rt.session, Origin: rt.baseURL,
        'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf },
      body: JSON.stringify(body) })
    const json = await res.json()
    expect(res.ok, `${method} ${path}: ${res.status} ${JSON.stringify(json).slice(0, 180)}`).toBeTruthy()
    return json.data ?? json
  }
  const screen = await api('/screens', 'POST', { name: '文字对齐浏览器验收', slug: 'text-alignment-browser', mode: 'editable' })
  const shape = (id: string, x: number, align: string, italic = false) => ({
    id, type: 'text', layerId: 'main', transform: [1, 0, 0, 1, x, 20],
    geometry: { width: 150, height: 100, text: 'TEST' },
    style: { fill: '#000000', fontFamily: 'Arial', fontSize: 24, textVAlign: align, ...(italic ? { fontStyle: 'italic' } : {}) },
    bindings: [], actions: [],
  })
  const scene = { schemaVersion: 1, canvas: { width: 1100, height: 180, background: '#ffffff', fit: 'none', align: 'top-left' },
    mode: 'editable', layers: [{ id: 'main' }], assets: [], objects: [
      // Published bounds follow the objects. A white plate keeps the origin
      // and the full text test area fixed without changing any text styles.
      { id: 'plate', type: 'rect', layerId: 'main', transform: [1,0,0,1,0,0],
        geometry: { width: 1100, height: 180 }, style: { fill: '#ffffff' }, bindings: [], actions: [] },
      shape('top', 30, 'top'), shape('middle', 230, 'middle'), shape('bottom', 430, 'bottom'),
      shape('normal', 630, 'top'), shape('italic', 830, 'top', true),
      { id: 'contact', type: 'text', layerId: 'main', transform: [1, 0, 0, 1, 1000, 20],
        geometry: { width: 78, height: 29, text: '接触器通断\r\n（暂时没有）' },
        style: { fill: '#000000', fontFamily: '宋体', fontSize: 12, textAlign: 'center', textVAlign: 'top', textLineHeight: 292 / 256, textWrap: 'none' }, bindings: [], actions: [] },
    ] }
  await api(`/screens/${screen.id}/draft`, 'PUT', { expectedVersion: screen.version, scene })
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.setViewportSize({ width: 1912, height: 867 })
  await page.goto(rt.baseURL + '/#/screens/' + screen.id + '/edit')
  // The drawing surface covers the virtual viewport, including padding.
  // The sizer maps exactly to the document coordinates at the current zoom.
  const editorCanvas = page.locator('.canvas-sizer')
  await expect(editorCanvas.locator('canvas').first()).toBeVisible()
  await page.evaluate(() => document.fonts.ready)
  await page.locator('.zoom-readout').selectOption('100')
  await expect(editorCanvas).toHaveCSS('width','1100px')
  await expect(editorCanvas).toHaveCSS('height','180px')
  const editorScreenshot = await editorCanvas.screenshot()
  const editorMeasured = await page.evaluate(async (data: string) => {
    const img = new Image(); img.src = 'data:image/png;base64,' + data; await img.decode()
    const canvas = document.createElement('canvas'); canvas.width = img.width; canvas.height = img.height
    const ctx = canvas.getContext('2d')!; ctx.drawImage(img, 0, 0)
    const scale = img.width / 1100, w = Math.round(150 * scale), h = Math.round(100 * scale)
    const mask = (x: number) => {
      const pixels = ctx.getImageData(Math.round(x * scale), Math.round(20 * scale), w, h).data, result: boolean[] = []
      for (let i = 0; i < pixels.length; i += 4) result.push(pixels[i] < 100 && pixels[i+1] < 100 && pixels[i+2] < 100)
      return result
    }
    const masks = [30, 230, 430, 630, 830].map(mask)
    const top = (pixels: boolean[]) => { const i = pixels.indexOf(true); return i < 0 ? -1 : Math.floor(i / w) }
    const ink = (y: number, h: number) => {
      const data = ctx.getImageData(Math.round(1000 * scale), Math.round((20 + y) * scale), Math.round(78 * scale), Math.round(h * scale)).data
      let count = 0; for (let i = 0; i < data.length; i += 4) if (data[i] < 100 && data[i+1] < 100 && data[i+2] < 100) count++
      return count
    }
    return { scale, tops: masks.slice(0, 3).map(top), italicDifference: masks[3].filter((pixel, i) => pixel !== masks[4][i]).length,
      contactFirst: ink(0, 13), contactSecond: ink(14, 13), contactOverflow: ink(30, 10) }
  }, editorScreenshot.toString('base64'))
  expect(editorMeasured.tops[0]).toBeGreaterThanOrEqual(0)
  expect(editorMeasured.tops[1] - editorMeasured.tops[0]).toBeGreaterThan(25 * editorMeasured.scale)
  expect(editorMeasured.tops[2] - editorMeasured.tops[1]).toBeGreaterThan(25 * editorMeasured.scale)
  expect(editorMeasured.italicDifference).toBeGreaterThan(30 * editorMeasured.scale)
  expect(editorMeasured.contactFirst).toBeGreaterThan(20)
  expect(editorMeasured.contactSecond).toBeGreaterThan(20)
  expect(editorMeasured.contactOverflow, '编辑器中接触器文字不能超出表头').toBe(0)

  await api(`/screens/${screen.id}/publish`, 'POST', { expectedVersion: screen.version + 1, confirmWarnings: true })
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto(rt.baseURL + '/view/text-alignment-browser')
  await expect(page.getByRole('img', { name: '组态画面' }).locator('canvas').first()).toBeVisible()
  await page.evaluate(() => document.fonts.ready)
  const published = page.getByRole('img', {name:'组态画面'}).locator('canvas').first()
  await expect.poll(()=>published.evaluate((el: HTMLCanvasElement)=>[el.width,el.height])).toEqual([1100,180])
  const screenshot = await published.screenshot()
  const measured = await page.evaluate(async (data: string) => {
    const img = new Image(); img.src = 'data:image/png;base64,' + data; await img.decode()
    const canvas = document.createElement('canvas'); canvas.width = img.width; canvas.height = img.height
    const ctx = canvas.getContext('2d')!; ctx.drawImage(img, 0, 0)
    const mask = (x: number) => {
      const pixels = ctx.getImageData(x, 20, 150, 100).data, result: boolean[] = []
      for (let i = 0; i < pixels.length; i += 4) result.push(pixels[i] < 100 && pixels[i+1] < 100 && pixels[i+2] < 100)
      return result
    }
    const masks = [30, 230, 430, 630, 830].map(mask)
    const top = (pixels: boolean[]) => { const i = pixels.indexOf(true); return i < 0 ? -1 : Math.floor(i / 150) }
    const ink = (y: number, h: number) => {
      const data = ctx.getImageData(1000, 20 + y, 78, h).data
      let count = 0; for (let i = 0; i < data.length; i += 4) if (data[i] < 100 && data[i+1] < 100 && data[i+2] < 100) count++
      return count
    }
    return { tops: masks.slice(0, 3).map(top), italicDifference: masks[3].filter((pixel, i) => pixel !== masks[4][i]).length,
      contactFirst: ink(0, 13), contactSecond: ink(14, 13), contactOverflow: ink(30, 10) }
  }, screenshot.toString('base64'))
  expect(measured.tops[0]).toBeGreaterThanOrEqual(0)
  expect(measured.tops[1] - measured.tops[0]).toBeGreaterThan(25)
  expect(measured.tops[2] - measured.tops[1]).toBeGreaterThan(25)
  expect(measured.italicDifference).toBeGreaterThan(30)
  expect(measured.contactFirst).toBeGreaterThan(20)
  expect(measured.contactSecond).toBeGreaterThan(20)
  expect(measured.contactOverflow, '发布画面中接触器文字不能超出表头').toBe(0)
})
