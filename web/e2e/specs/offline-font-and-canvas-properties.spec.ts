import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('无指定字体的画布可加载随服务提供的中文后备字体', async ({ page }) => {
  const rt = loadRuntime()
  const full = '/fonts/noto-sans-sc.ttf'
  const requests:string[]=[]
  page.on('request',request=>{if(request.resourceType()==='font')requests.push(request.url())})
  const compact = page.waitForResponse(r=>r.url().includes('mini-scada-cjk') && r.url().endsWith('.woff2'))
  await page.goto(rt.viewURL)
  const response=await compact
  expect(response.status()).toBe(200)
  expect((await response.body()).length).toBeLessThan(2*1024*1024)
  const result = await page.evaluate(async () => {
    const faces = await document.fonts.load('32px "Mini SCADA CJK"', '中文')
    const canvas = document.createElement('canvas')
    canvas.width = 64; canvas.height = 48
    const ctx = canvas.getContext('2d')!
    const glyph = (text: string) => {
      ctx.clearRect(0, 0, canvas.width, canvas.height)
      ctx.font = '32px "Mini SCADA CJK"'; ctx.fillStyle = '#000'; ctx.fillText(text, 0, 35)
      return canvas.toDataURL()
    }
    return { loaded: faces.length > 0 && faces.every(face => face.status === 'loaded'), distinct: glyph('中') !== glyph('文') }
  })
  expect(result).toEqual({ loaded: true, distinct: true })
  expect(requests.filter(url=>url.endsWith(full))).toHaveLength(0)
  const fallback=page.waitForResponse(r=>r.url().endsWith(full))
  const rare=await page.evaluate(async()=>{
    const faces=await document.fonts.load('32px "Mini SCADA CJK"', '龘')
    return faces.some(face=>face.status==='loaded')
  })
  expect((await fallback).status()).toBe(200)
  expect(rare).toBe(true)
})

test('图纸属性就地编辑可撤销并阻止保存无效尺寸', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(rt.baseURL + '/api/v1' + path, { method, headers: { Origin: rt.baseURL, Cookie: 'session=' + rt.session,
      ...(body === undefined ? {} : { 'X-CSRF-Token': rt.csrf, 'Content-Type': 'application/json' }) }, body: body === undefined ? undefined : JSON.stringify(body) })
    const json = await response.json(); expect(response.ok, JSON.stringify(json)).toBe(true); return json.data
  }
  const created = await api('/screens', 'POST', { name: '画布属性验收', slug: 'inline-canvas-properties', mode: 'editable' })
  const path = '/screens/' + created.id
  await api(path + '/draft', 'PUT', { expectedVersion: created.version, scene: { schemaVersion: 1, mode: 'editable', canvas: { width: 320, height: 200, background: '#11223380' }, layers: [{ id: 'main' }], assets: [], objects: [] } })
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#' + path + '/edit')
  const inspector = page.getByRole('complementary', { name: '检查器' })
  const width = inspector.getByLabel('画布宽度')
  await expect(width).toHaveValue('320')
  await width.fill('0'); await width.blur()
  await expect(page.getByText('画布宽度需为 1–50000 的整数')).toBeVisible()
  await expect(inspector.getByLabel('画布高度')).toBeDisabled()
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect(page.getByText('图元属性输入尚未应用，请检查输入并使其失焦')).toBeVisible()
  expect((await api(path)).version).toBe(created.version + 1)
  await width.focus(); await width.press('Escape')
  await expect(width).toHaveValue('320')
  await expect(inspector.getByLabel('画布高度')).toBeEnabled()
  await width.fill('400'); await width.press('Enter')
  await expect(width).toHaveValue('400')
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await expect(width).toHaveValue('320')
  await page.getByRole('button', { name: '重做', exact: true }).click()
  await expect(width).toHaveValue('400')
  await expect(inspector.getByLabel('画面适配')).toHaveValue('contain')
  await inspector.getByLabel('画面适配').selectOption('width')
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(path)).version).toBeGreaterThan(created.version + 1)
  const draft = await api(path + '/draft')
  expect(draft.scene.canvas).toMatchObject({ width: 400, height: 200, background: '#11223380', fit: 'width' })
})
